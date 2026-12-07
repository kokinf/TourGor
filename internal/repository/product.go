package repository

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strings"
	"tourgor/internal/model"

	"github.com/google/uuid"
	"github.com/lib/pq"
)

var ErrNotFound = errors.New("not_found")
var ErrForbidden = errors.New("forbidden")

type Conflict struct{ Code string }

// Возвращает предусмотренное описание ошибки
func (e *Conflict) Error() string { return e.Code }

type ProductRepository struct{ db *sql.DB }
type scanner interface{ Scan(...any) error }
type queryer interface {
	ExecContext(context.Context, string, ...any) (sql.Result, error)
}

// Сохраняет событие аудита в текущей транзакции
func audit(ctx context.Context, q queryer, actor uuid.UUID, action, entity string, id uuid.UUID, reason, requestID string, summary ...map[string]any) error {
	changes := map[string]any{}
	if len(summary) > 0 {
		changes = summary[0]
	}
	raw, err := json.Marshal(changes)
	if err != nil {
		return err
	}
	var actorID any
	if actor != uuid.Nil {
		actorID = actor
	}
	return required(q.ExecContext(ctx, `INSERT INTO audit_events(actor_id,action,entity_type,entity_id,reason,request_id,summary) VALUES($1,$2,$3,$4,NULLIF($5,''),NULLIF($6,''),$7)`, actorID, action, entity, id, reason, requestID, string(raw)))
}

// Проверяет число изменённых строк
func affected(result sql.Result, err error) error {
	if err != nil {
		return err
	}
	n, err := result.RowsAffected()
	if err == nil && n == 0 {
		return ErrNotFound
	}
	if err == nil && n != 1 {
		return errors.New("unexpected affected row count")
	}
	return err
}

// Отклоняет отсутствие обязательной записи
func required(result sql.Result, err error) error {
	err = affected(result, err)
	if errors.Is(err, ErrNotFound) {
		return errors.New("required database write was not applied")
	}
	return err
}

const productColumns = `t.id,t.title,t.description,t.country,COALESCE(t.city,''),t.tour_type,COALESCE(t.image_url,''),t.included,t.excluded,t.is_active`

// Читает строку тура из результата запроса
func scanProduct(row scanner) (model.Product, error) {
	var p model.Product
	var included, excluded []byte
	err := row.Scan(&p.ID, &p.Title, &p.Description, &p.Country, &p.City, &p.TourType, &p.ImageURL, &included, &excluded, &p.IsActive, &p.MinPriceMinor, &p.NextDepartureOn)
	if err == nil {
		err = json.Unmarshal(included, &p.Included)
	}
	if err == nil {
		err = json.Unmarshal(excluded, &p.Excluded)
	}
	p.Currency = "RUB"
	return p, err
}

type CatalogFilter struct {
	Q, Type, DateFrom, DateTo, Sort, Today string
	Min, Max                               *int64
	Travelers                              int
	Page, Size                             int
}

// Возвращает каталог с совместными фильтрами
func (r *ProductRepository) Catalog(ctx context.Context, f CatalogFilter, staff bool) (model.List[model.Product], error) {
	result := model.List[model.Product]{Items: []model.Product{}, Pagination: model.Page{Page: f.Page, PageSize: f.Size}}
	// Подходящие выезды определяют включение в каталог и минимальную цену
	conditions := `d.is_active AND d.starts_on>$1::date AND ($2='' OR d.starts_on>=NULLIF($2,'')::date) AND ($3='' OR d.ends_on<=NULLIF($3,'')::date) AND ($4::bigint IS NULL OR d.unit_price_minor >= $4) AND ($5::bigint IS NULL OR d.unit_price_minor <= $5) AND d.capacity-d.confirmed_places >= $6`
	from := ` FROM tours t LEFT JOIN LATERAL (SELECT min(d.unit_price_minor) price,min(d.starts_on) first_date FROM tour_departures d WHERE d.tour_id=t.id AND ` + conditions + `) matching ON true WHERE ($7 OR (t.is_active AND matching.price IS NOT NULL)) AND ($8='' OR concat_ws(' ',t.title,t.description,t.country,t.city) ILIKE '%'||$8||'%') AND ($9='' OR t.tour_type=$9)`
	args := []any{f.Today, f.DateFrom, f.DateTo, f.Min, f.Max, f.Travelers, staff, f.Q, f.Type}
	if err := r.db.QueryRowContext(ctx, "SELECT count(*)"+from, args...).Scan(&result.Pagination.Total); err != nil {
		return result, err
	}
	order := "matching.price ASC NULLS LAST,t.id"
	if f.Sort == "price_desc" {
		order = "matching.price DESC NULLS LAST,t.id"
	}
	if f.Sort == "departure_asc" {
		order = "matching.first_date ASC NULLS LAST,t.id"
	}
	rows, err := r.db.QueryContext(ctx, "SELECT "+productColumns+",COALESCE(matching.price,0),matching.first_date::text"+from+" ORDER BY "+order+" LIMIT $10 OFFSET $11", append(args, f.Size, (f.Page-1)*f.Size)...)
	if err != nil {
		return result, err
	}
	defer rows.Close()
	for rows.Next() {
		p, err := scanProduct(rows)
		if err != nil {
			return result, err
		}
		result.Items = append(result.Items, p)
	}
	return result, rows.Err()
}

// Возвращает доступный тур
func (r *ProductRepository) Product(ctx context.Context, id uuid.UUID, today string, staff bool) (model.Product, error) {
	p, err := scanProduct(r.db.QueryRowContext(ctx, `SELECT `+productColumns+`,COALESCE(matching.price,0),matching.first_date::text FROM tours t LEFT JOIN LATERAL (SELECT min(d.unit_price_minor) price,min(d.starts_on) first_date FROM tour_departures d WHERE d.tour_id=t.id AND d.is_active AND d.starts_on>$2::date) matching ON true WHERE t.id=$1 AND ($3 OR (t.is_active AND matching.price IS NOT NULL))`, id, today, staff))
	if errors.Is(err, sql.ErrNoRows) {
		err = ErrNotFound
	}
	return p, err
}

const departureColumns = `id,tour_id,starts_on::text,ends_on::text,capacity,confirmed_places,capacity-confirmed_places,unit_price_minor,currency,is_active,version`

// Возвращает выезд для редактирования
func (r *ProductRepository) DepartureForEdit(ctx context.Context, id uuid.UUID) (model.Departure, error) {
	d, err := scanDeparture(r.db.QueryRowContext(ctx, "SELECT "+departureColumns+" FROM tour_departures WHERE id=$1", id))
	if errors.Is(err, sql.ErrNoRows) {
		err = ErrNotFound
	}
	return d, err
}

// Читает строку выезда из результата запроса
func scanDeparture(row scanner) (model.Departure, error) {
	var d model.Departure
	err := row.Scan(&d.ID, &d.TourID, &d.StartsOn, &d.EndsOn, &d.Capacity, &d.ConfirmedPlaces, &d.AvailablePlaces, &d.UnitPriceMinor, &d.Currency, &d.IsActive, &d.Version)
	return d, err
}

// Возвращает выезды выбранного тура
func (r *ProductRepository) Departures(ctx context.Context, id uuid.UUID, today string, staff bool) ([]model.Departure, error) {
	items := []model.Departure{}
	rows, err := r.db.QueryContext(ctx, `SELECT `+departureColumns+` FROM tour_departures WHERE tour_id=$1 AND ($3 OR (is_active AND starts_on>$2::date AND EXISTS(SELECT 1 FROM tours WHERE id=$1 AND is_active))) ORDER BY starts_on,id`, id, today, staff)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		d, err := scanDeparture(rows)
		if err != nil {
			return nil, err
		}
		items = append(items, d)
	}
	return items, rows.Err()
}

// Создаёт или изменяет тур с проверкой ограничений
func (r *ProductRepository) SaveProduct(ctx context.Context, actor uuid.UUID, p model.Product, create bool, requestID string) (model.Product, error) {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return p, err
	}
	defer tx.Rollback()
	included, _ := json.Marshal(p.Included)
	excluded, _ := json.Marshal(p.Excluded)
	if create {
		p.ID = uuid.New()
		err = required(tx.ExecContext(ctx, `INSERT INTO tours(id,title,description,country,city,tour_type,image_url,included,excluded,is_active,price) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,0)`, p.ID, p.Title, p.Description, p.Country, p.City, p.TourType, p.ImageURL, string(included), string(excluded), p.IsActive))
	} else {
		err = affected(tx.ExecContext(ctx, `UPDATE tours SET title=$2,description=$3,country=$4,city=$5,tour_type=$6,image_url=$7,included=$8,excluded=$9,is_active=$10,updated_at=now() WHERE id=$1`, p.ID, p.Title, p.Description, p.Country, p.City, p.TourType, p.ImageURL, string(included), string(excluded), p.IsActive))
	}
	if err != nil {
		return p, err
	}
	action := "tour.updated"
	if create {
		action = "tour.created"
	}
	if err = audit(ctx, tx, actor, action, "tour", p.ID, "", requestID, map[string]any{"title": p.Title, "tour_type": p.TourType, "is_active": p.IsActive}); err != nil {
		return p, err
	}
	return p, tx.Commit()
}

// Сохраняет выезд с учётом вместимости и существующих заявок
func (r *ProductRepository) SaveDeparture(ctx context.Context, actor uuid.UUID, d model.Departure, create bool, requestID string) (model.Departure, error) {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return d, err
	}
	defer tx.Rollback()
	if create {
		d.ID = uuid.New()
		var exists bool
		err = tx.QueryRowContext(ctx, "SELECT is_active FROM tours WHERE id=$1 FOR SHARE", d.TourID).Scan(&exists)
		if errors.Is(err, sql.ErrNoRows) {
			return d, ErrNotFound
		}
		if err != nil {
			return d, err
		}
		err = required(tx.ExecContext(ctx, `INSERT INTO tour_departures(id,tour_id,starts_on,ends_on,capacity,unit_price_minor,is_active) VALUES($1,$2,$3,$4,$5,$6,$7)`, d.ID, d.TourID, d.StartsOn, d.EndsOn, d.Capacity, d.UnitPriceMinor, d.IsActive))
	} else {
		old, e := scanDeparture(tx.QueryRowContext(ctx, `SELECT `+departureColumns+` FROM tour_departures WHERE id=$1 FOR UPDATE`, d.ID))
		if errors.Is(e, sql.ErrNoRows) {
			return d, ErrNotFound
		}
		if e != nil {
			return d, e
		}
		if old.Version != d.Version {
			return d, &Conflict{"version_conflict"}
		}
		if d.TourID != old.TourID {
			return d, &Conflict{"tour_change_forbidden"}
		}
		if d.Capacity < old.ConfirmedPlaces {
			return d, &Conflict{"capacity_exceeded"}
		}
		if d.StartsOn != old.StartsOn || d.EndsOn != old.EndsOn {
			var exists bool
			if e = tx.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM bookings WHERE departure_id=$1)", d.ID).Scan(&exists); e != nil {
				return d, e
			}
			if exists {
				return d, &Conflict{"departure_has_bookings"}
			}
		}
		err = required(tx.ExecContext(ctx, `UPDATE tour_departures SET starts_on=$2,ends_on=$3,capacity=$4,unit_price_minor=$5,is_active=$6,version=version+1,updated_at=now() WHERE id=$1`, d.ID, d.StartsOn, d.EndsOn, d.Capacity, d.UnitPriceMinor, d.IsActive))
		d.ConfirmedPlaces = old.ConfirmedPlaces
		d.Version++
	}
	if err != nil {
		var constraint *pq.Error
		if errors.As(err, &constraint) && constraint.Constraint == "legacy_reconciliation_required" {
			return d, &Conflict{"legacy_reconciliation_required"}
		}
		return d, err
	}
	action := "departure.updated"
	if create {
		action = "departure.created"
		d.Version = 1
	}
	if err = audit(ctx, tx, actor, action, "departure", d.ID, "", requestID, map[string]any{"starts_on": d.StartsOn, "ends_on": d.EndsOn, "capacity": d.Capacity, "unit_price_minor": d.UnitPriceMinor, "is_active": d.IsActive}); err != nil {
		return d, err
	}
	d.Currency = "RUB"
	d.AvailablePlaces = d.Capacity - d.ConfirmedPlaces
	return d, tx.Commit()
}

// Снимает объект с публикации, сохраняя историю
func (r *ProductRepository) Archive(ctx context.Context, actor, id uuid.UUID, entity, requestID string) error {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	switch entity {
	case "tour":
		err = affected(tx.ExecContext(ctx, "UPDATE tours SET is_active=false,archived_at=now(),updated_at=now() WHERE id=$1", id))
	case "departure":
		err = affected(tx.ExecContext(ctx, "UPDATE tour_departures SET is_active=false,version=version+1,updated_at=now() WHERE id=$1", id))
	default:
		return ErrForbidden
	}
	if err != nil {
		return err
	}
	if err = audit(ctx, tx, actor, entity+".archived", entity, id, "", requestID); err != nil {
		return err
	}
	return tx.Commit()
}

// Возвращает доступных пассажиров
func (r *ProductRepository) People(ctx context.Context, owner uuid.UUID) ([]model.Person, error) {
	items := []model.Person{}
	rows, err := r.db.QueryContext(ctx, `SELECT id,full_name,COALESCE(birth_date::text,''),COALESCE(citizenship,'') FROM passengers WHERE user_id=$1 AND deleted_at IS NULL ORDER BY created_at,id`, owner)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var p model.Person
		if err = rows.Scan(&p.ID, &p.FullName, &p.BirthDate, &p.Citizenship); err != nil {
			return nil, err
		}
		items = append(items, p)
	}
	return items, rows.Err()
}

// Возвращает доступную карточку пассажира
func (r *ProductRepository) Person(ctx context.Context, owner, id uuid.UUID) (model.Person, error) {
	var p model.Person
	err := r.db.QueryRowContext(ctx, `SELECT id,full_name,COALESCE(birth_date::text,''),COALESCE(citizenship,'') FROM passengers WHERE user_id=$1 AND id=$2 AND deleted_at IS NULL`, owner, id).Scan(&p.ID, &p.FullName, &p.BirthDate, &p.Citizenship)
	if errors.Is(err, sql.ErrNoRows) {
		err = ErrNotFound
	}
	return p, err
}

// Сохраняет карточку пассажира
func (r *ProductRepository) SavePerson(ctx context.Context, owner uuid.UUID, p model.Person, create bool) (model.Person, error) {
	var err error
	if create {
		p.ID = uuid.New()
		err = required(r.db.ExecContext(ctx, `INSERT INTO passengers(id,user_id,full_name,birth_date,citizenship) VALUES($1,$2,$3,$4,$5)`, p.ID, owner, p.FullName, p.BirthDate, p.Citizenship))
	} else {
		err = affected(r.db.ExecContext(ctx, `UPDATE passengers SET full_name=$3,birth_date=$4,citizenship=$5,updated_at=now() WHERE id=$1 AND user_id=$2 AND deleted_at IS NULL`, p.ID, owner, p.FullName, p.BirthDate, p.Citizenship))
	}
	return p, err
}

// Мягко удаляет пассажира с проверкой будущих заявок
func (r *ProductRepository) DeletePerson(ctx context.Context, owner, id uuid.UUID, today string) error {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var found uuid.UUID
	err = tx.QueryRowContext(ctx, `SELECT id FROM passengers WHERE id=$1 AND user_id=$2 AND deleted_at IS NULL FOR UPDATE`, id, owner).Scan(&found)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrNotFound
	}
	if err != nil {
		return err
	}
	var used bool
	err = tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM booking_passengers bp JOIN bookings b ON b.id=bp.booking_id WHERE bp.passenger_id=$1 AND b.status IN ('pending','confirmed') AND b.travel_start>$2::date)`, id, today).Scan(&used)
	if err != nil {
		return err
	}
	if used {
		return &Conflict{"passenger_in_booking"}
	}
	rows, err := tx.QueryContext(ctx, "SELECT id FROM documents WHERE passenger_id=$1 AND state='active' ORDER BY id FOR UPDATE", id)
	if err != nil {
		return err
	}
	var documents int64
	for rows.Next() {
		var document uuid.UUID
		if err = rows.Scan(&document); err != nil {
			rows.Close()
			return err
		}
		documents++
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return err
	}
	result, err := tx.ExecContext(ctx, `INSERT INTO file_cleanup_jobs(storage_key) SELECT storage_key FROM documents WHERE passenger_id=$1 AND state='active' ON CONFLICT(storage_key) DO UPDATE SET next_attempt_at=LEAST(file_cleanup_jobs.next_attempt_at,excluded.next_attempt_at)`, id)
	if err != nil {
		return err
	}
	count, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if count != documents {
		return errors.New("incomplete passenger document cleanup jobs")
	}
	result, err = tx.ExecContext(ctx, "UPDATE documents SET state='deleted',deleted_at=now() WHERE passenger_id=$1 AND state='active'", id)
	if err != nil {
		return err
	}
	count, err = result.RowsAffected()
	if err != nil {
		return err
	}
	if count != documents {
		return errors.New("incomplete passenger document deletion")
	}
	if err = required(tx.ExecContext(ctx, "UPDATE passengers SET deleted_at=now() WHERE id=$1", id)); err != nil {
		return err
	}
	return tx.Commit()
}

// Изменяет только переданные поля профиля
func (r *ProductRepository) PatchProfile(ctx context.Context, id uuid.UUID, name, phone *string) error {
	return affected(r.db.ExecContext(ctx, `UPDATE users SET full_name=CASE WHEN $2::text IS NULL THEN full_name ELSE $2 END,phone=CASE WHEN $3::text IS NULL THEN phone ELSE NULLIF($3,'') END,updated_at=now() WHERE id=$1 AND is_active`, id, name, phone))
}

// Приводит идентификаторы к стабильному порядку
func canonicalIDs(ids []uuid.UUID) string {
	parts := make([]string, len(ids))
	for i, id := range ids {
		parts[i] = id.String()
	}
	return strings.Join(parts, ",")
}
