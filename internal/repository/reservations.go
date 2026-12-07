package repository

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"math"
	"time"
	"tourgor/internal/model"

	"github.com/google/uuid"
	"github.com/lib/pq"
)

// bookingTotal проверяет границы перед умножением, исключая переполнение суммы
func bookingTotal(unit int64, travelers int) (int64, error) {
	if unit < 1 || travelers < 1 || travelers > 10 || unit > math.MaxInt64/int64(travelers) {
		return 0, errors.New("invalid booking total")
	}
	return unit * int64(travelers), nil
}

// lockSelection блокирует выбранный выезд и проверяет участников до расчёта или создания заявки
func lockSelection(ctx context.Context, tx *sql.Tx, user uuid.UUID, selection model.BookingSelection, today string) (model.Departure, string, error) {
	d, err := scanDeparture(tx.QueryRowContext(ctx, "SELECT "+departureColumns+" FROM tour_departures WHERE id=$1 FOR SHARE", selection.DepartureID))
	if errors.Is(err, sql.ErrNoRows) {
		return d, "", ErrNotFound
	}
	if err != nil {
		return d, "", err
	}
	var title string
	var active bool
	err = tx.QueryRowContext(ctx, "SELECT title,is_active FROM tours WHERE id=$1 FOR SHARE", d.TourID).Scan(&title, &active)
	if err != nil {
		return d, title, err
	}
	if !active || !d.IsActive || d.StartsOn <= today {
		return d, title, &Conflict{"departure_unavailable"}
	}
	if d.AvailablePlaces < selection.Adults+selection.Children {
		return d, title, &Conflict{"capacity_exceeded"}
	}
	ids := []string{}
	for _, id := range selection.PassengerIDs {
		ids = append(ids, id.String())
	}
	rows, err := tx.QueryContext(ctx, `SELECT id FROM passengers WHERE id=ANY($1::uuid[]) AND user_id=$2 AND deleted_at IS NULL ORDER BY id FOR SHARE`, pq.Array(ids), user)
	if err != nil {
		return d, title, err
	}
	n := 0
	for rows.Next() {
		var id uuid.UUID
		if err = rows.Scan(&id); err != nil {
			rows.Close()
			return d, title, err
		}
		n++
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return d, title, err
	}
	if n != len(ids) {
		return d, title, ErrNotFound
	}
	return d, title, nil
}

// Рассчитывает условия заявки по актуальному выезду
func (r *ProductRepository) Quote(ctx context.Context, user uuid.UUID, selection model.BookingSelection, today string, now time.Time) (model.Quote, error) {
	q := model.Quote{ID: uuid.New(), BookingSelection: selection, ExpiresAt: now.Add(10 * time.Minute), Currency: "RUB", Travelers: selection.Adults + selection.Children, Warning: "Сводка и заявка не удерживают места. Места подтвердит менеджер."}
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return q, err
	}
	defer tx.Rollback()
	d, _, err := lockSelection(ctx, tx, user, selection, today)
	if err != nil {
		return q, err
	}
	q.UnitPriceMinor = d.UnitPriceMinor
	q.StartsOn, q.EndsOn = d.StartsOn, d.EndsOn
	q.TotalPriceMinor, err = bookingTotal(d.UnitPriceMinor, q.Travelers)
	if err != nil {
		return q, err
	}
	ids, _ := json.Marshal(selection.PassengerIDs)
	err = required(tx.ExecContext(ctx, `INSERT INTO booking_quotes(id,user_id,departure_id,adults,children,passenger_ids,unit_price_minor,expires_at,starts_on,ends_on) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10)`, q.ID, user, selection.DepartureID, selection.Adults, selection.Children, string(ids), q.UnitPriceMinor, q.ExpiresAt, q.StartsOn, q.EndsOn))
	if err != nil {
		return q, err
	}
	return q, tx.Commit()
}

type ReservationInput struct {
	model.BookingSelection
	QuoteID  uuid.UUID `json:"quote_id"`
	Accepted bool      `json:"accepted"`
}

// Reserve проверяет успешный повтор до срока сводки и сохраняет заявку атомарно
func (r *ProductRepository) Reserve(ctx context.Context, user, key uuid.UUID, input ReservationInput, hash, today, requestID string, now time.Time) (uuid.UUID, bool, error) {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return uuid.Nil, false, err
	}
	defer tx.Rollback()
	if _, err = tx.ExecContext(ctx, "SELECT pg_advisory_xact_lock(hashtextextended($1,0))", user.String()+":"+key.String()); err != nil {
		return uuid.Nil, false, err
	}
	var previousHash string
	var id uuid.UUID
	err = tx.QueryRowContext(ctx, `SELECT request_hash,resource_id FROM idempotency_keys WHERE user_id=$1 AND operation='booking.create' AND key=$2`, user, key).Scan(&previousHash, &id)
	if err == nil {
		if previousHash != hash {
			return uuid.Nil, false, &Conflict{"idempotency_conflict"}
		}
		return id, true, tx.Commit()
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return uuid.Nil, false, err
	}
	var q model.Quote
	var raw []byte
	err = tx.QueryRowContext(ctx, `SELECT departure_id,adults,children,passenger_ids,unit_price_minor,expires_at,COALESCE(starts_on::text,''),COALESCE(ends_on::text,'') FROM booking_quotes WHERE id=$1 AND user_id=$2`, input.QuoteID, user).Scan(&q.DepartureID, &q.Adults, &q.Children, &raw, &q.UnitPriceMinor, &q.ExpiresAt, &q.StartsOn, &q.EndsOn)
	if errors.Is(err, sql.ErrNoRows) {
		return uuid.Nil, false, ErrNotFound
	}
	if err != nil {
		return uuid.Nil, false, err
	}
	if err = json.Unmarshal(raw, &q.PassengerIDs); err != nil {
		return uuid.Nil, false, err
	}
	if !q.ExpiresAt.After(now) || q.StartsOn == "" || q.EndsOn == "" {
		return uuid.Nil, false, &Conflict{"quote_expired"}
	}
	if q.DepartureID != input.DepartureID || q.Adults != input.Adults || q.Children != input.Children || canonicalIDs(q.PassengerIDs) != canonicalIDs(input.PassengerIDs) {
		return uuid.Nil, false, &Conflict{"quote_mismatch"}
	}
	d, title, err := lockSelection(ctx, tx, user, input.BookingSelection, today)
	if err != nil {
		return uuid.Nil, false, err
	}
	if d.UnitPriceMinor != q.UnitPriceMinor {
		return uuid.Nil, false, &Conflict{"price_changed"}
	}
	if d.StartsOn != q.StartsOn || d.EndsOn != q.EndsOn {
		return uuid.Nil, false, &Conflict{"departure_changed"}
	}
	total, err := bookingTotal(d.UnitPriceMinor, input.Adults+input.Children)
	if err != nil {
		return uuid.Nil, false, err
	}
	id = uuid.New()
	err = required(tx.ExecContext(ctx, `INSERT INTO bookings(id,user_id,tour_id,departure_id,status,travel_start,travel_end,adults,children,unit_price_minor,total_price_minor,currency,tour_title,is_legacy) VALUES($1,$2,$3,$4,'pending',$5,$6,$7,$8,$9,$10,'RUB',$11,false)`, id, user, d.TourID, d.ID, d.StartsOn, d.EndsOn, input.Adults, input.Children, d.UnitPriceMinor, total, title))
	if err != nil {
		return uuid.Nil, false, err
	}
	ids := []string{}
	for _, p := range input.PassengerIDs {
		ids = append(ids, p.String())
	}
	result, err := tx.ExecContext(ctx, `INSERT INTO booking_passengers(booking_id,passenger_id,full_name,birth_date,citizenship) SELECT $1,id,full_name,birth_date,citizenship FROM passengers WHERE id=ANY($2::uuid[])`, id, pq.Array(ids))
	if err != nil {
		return uuid.Nil, false, err
	}
	count, err := result.RowsAffected()
	if err != nil {
		return uuid.Nil, false, err
	}
	if count != int64(len(ids)) {
		return uuid.Nil, false, errors.New("incomplete booking passenger snapshots")
	}
	if err = required(tx.ExecContext(ctx, `INSERT INTO booking_events(booking_id,actor_id,to_status,created_at) VALUES($1,$2,'pending',$3)`, id, user, now)); err != nil {
		return uuid.Nil, false, err
	}
	if err = required(tx.ExecContext(ctx, `INSERT INTO idempotency_keys(user_id,operation,key,request_hash,resource_id,created_at,expires_at) VALUES($1,'booking.create',$2,$3,$4,$5,$6)`, user, key, hash, id, now, now.Add(24*time.Hour))); err != nil {
		return uuid.Nil, false, err
	}
	if err = audit(ctx, tx, user, "booking.created", "booking", id, "", requestID); err != nil {
		return uuid.Nil, false, err
	}
	return id, false, tx.Commit()
}

const reservationColumns = `b.id,b.public_number,b.user_id,b.departure_id,b.status,b.adults,b.children,b.unit_price_minor,b.total_price_minor,b.currency,COALESCE(b.tour_title,t.title),b.travel_start::text,b.travel_end::text,b.is_legacy,b.version,b.booking_date AT TIME ZONE 'UTC'`

// Читает заявку и доступные контактные поля
func scanReservation(row scanner, withClientName bool) (model.Reservation, error) {
	var b model.Reservation
	fields := []any{&b.ID, &b.PublicNumber, &b.UserID, &b.DepartureID, &b.Status, &b.Adults, &b.Children, &b.UnitPriceMinor, &b.TotalPriceMinor, &b.Currency, &b.TourTitle, &b.StartsOn, &b.EndsOn, &b.IsLegacy, &b.Version, &b.CreatedAt}
	if withClientName {
		fields = append(fields, &b.ClientName)
	}
	err := row.Scan(fields...)
	b.Passengers = []model.Person{}
	b.Events = []model.BookingEvent{}
	return b, err
}

type BookingFilter struct {
	Q, Status, From, To string
	Page, Size          int
}

// Возвращает доступные заявки с пагинацией
func (r *ProductRepository) Reservations(ctx context.Context, user uuid.UUID, staff bool, f BookingFilter) (model.List[model.Reservation], error) {
	out := model.List[model.Reservation]{Items: []model.Reservation{}, Pagination: model.Page{Page: f.Page, PageSize: f.Size}}
	from := ` FROM bookings b JOIN tours t ON t.id=b.tour_id JOIN users u ON u.id=b.user_id WHERE ($1 OR b.user_id=$2) AND ($3='' OR b.status=$3) AND ($4='' OR concat_ws(' ',b.public_number::text,u.full_name,u.email,b.tour_title) ILIKE '%'||$4||'%') AND ($5='' OR b.travel_start>=NULLIF($5,'')::date) AND ($6='' OR b.travel_end<=NULLIF($6,'')::date)`
	args := []any{staff, user, f.Status, f.Q, f.From, f.To}
	if err := r.db.QueryRowContext(ctx, "SELECT count(*)"+from, args...).Scan(&out.Pagination.Total); err != nil {
		return out, err
	}
	columns := reservationColumns
	if staff {
		columns += ",u.full_name"
	}
	rows, err := r.db.QueryContext(ctx, "SELECT "+columns+from+" ORDER BY b.booking_date DESC,b.id LIMIT $7 OFFSET $8", append(args, f.Size, (f.Page-1)*f.Size)...)
	if err != nil {
		return out, err
	}
	defer rows.Close()
	for rows.Next() {
		b, err := scanReservation(rows, staff)
		if err != nil {
			return out, err
		}
		out.Items = append(out.Items, b)
	}
	return out, rows.Err()
}

// Возвращает заявку вместе с историей
func (r *ProductRepository) Reservation(ctx context.Context, user, id uuid.UUID, staff bool) (model.Reservation, error) {
	tx, err := r.db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true})
	if err != nil {
		return model.Reservation{}, err
	}
	defer tx.Rollback()
	b, err := scanReservation(tx.QueryRowContext(ctx, `SELECT `+reservationColumns+` FROM bookings b JOIN tours t ON t.id=b.tour_id WHERE b.id=$1 AND ($3 OR b.user_id=$2)`, id, user, staff), false)
	if errors.Is(err, sql.ErrNoRows) {
		err = ErrNotFound
	}
	if err != nil {
		return b, err
	}
	if staff {
		if err = tx.QueryRowContext(ctx, `SELECT full_name,email,phone FROM users WHERE id=$1`, b.UserID).Scan(&b.ClientName, &b.ClientEmail, &b.ClientPhone); err != nil {
			return b, err
		}
	}
	rows, err := tx.QueryContext(ctx, `SELECT passenger_id,full_name,birth_date::text,citizenship FROM booking_passengers WHERE booking_id=$1 ORDER BY passenger_id`, id)
	if err != nil {
		return b, err
	}
	for rows.Next() {
		var p model.Person
		if err = rows.Scan(&p.ID, &p.FullName, &p.BirthDate, &p.Citizenship); err != nil {
			rows.Close()
			return b, err
		}
		b.Passengers = append(b.Passengers, p)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return b, err
	}
	rows, err = tx.QueryContext(ctx, `SELECT id,actor_id,from_status,to_status,reason,created_at FROM booking_events WHERE booking_id=$1 ORDER BY created_at,id`, id)
	if err != nil {
		return b, err
	}
	defer rows.Close()
	for rows.Next() {
		var e model.BookingEvent
		if err = rows.Scan(&e.ID, &e.ActorID, &e.FromStatus, &e.ToStatus, &e.Reason, &e.CreatedAt); err != nil {
			return b, err
		}
		b.Events = append(b.Events, e)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return b, err
	}
	return b, tx.Commit()
}

// Transition меняет статус, места и событие в одной транзакции; повтор не меняет счётчики
func (r *ProductRepository) Transition(ctx context.Context, actor *model.User, id uuid.UUID, target, reason, today, requestID string) error {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	staff := actor.Role == "manager" || actor.Role == "admin"
	var departure uuid.NullUUID
	err = tx.QueryRowContext(ctx, `SELECT departure_id FROM bookings WHERE id=$1 AND ($3 OR user_id=$2)`, id, actor.ID, staff).Scan(&departure)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrNotFound
	}
	if err != nil {
		return err
	}
	// Операции с местами блокируют выезд перед заявкой
	var d model.Departure
	if departure.Valid {
		d, err = scanDeparture(tx.QueryRowContext(ctx, "SELECT "+departureColumns+" FROM tour_departures WHERE id=$1 FOR UPDATE", departure.UUID))
		if err != nil {
			return err
		}
	}
	var status, start string
	var adults, children int
	var legacy bool
	err = tx.QueryRowContext(ctx, `SELECT status,travel_start::text,adults,children,is_legacy FROM bookings WHERE id=$1 FOR UPDATE`, id).Scan(&status, &start, &adults, &children, &legacy)
	if err != nil {
		return err
	}
	if start <= today && (target == "confirmed" || target == "cancelled") {
		return &Conflict{"departure_started"}
	}
	if target == "confirmed" && legacy {
		return &Conflict{"legacy_requires_recreation"}
	}
	if status == target && (target == "confirmed" || target == "cancelled") {
		return tx.Commit()
	}
	if status != "pending" && !(status == "confirmed" && target == "cancelled") {
		return &Conflict{"invalid_transition"}
	}
	if target == "confirmed" {
		var active bool
		if err = tx.QueryRowContext(ctx, "SELECT is_active FROM tours WHERE id=$1 FOR SHARE", d.TourID).Scan(&active); err != nil {
			return err
		}
		if !active || !d.IsActive || d.StartsOn <= today {
			return &Conflict{"departure_unavailable"}
		}
		if adults+children > d.Capacity-d.ConfirmedPlaces {
			return &Conflict{"capacity_exceeded"}
		}
		if err = required(tx.ExecContext(ctx, "UPDATE tour_departures SET confirmed_places=confirmed_places+$2,version=version+1 WHERE id=$1", d.ID, adults+children)); err != nil {
			return err
		}
	}
	if target == "cancelled" && status == "confirmed" && departure.Valid {
		if err = required(tx.ExecContext(ctx, "UPDATE tour_departures SET confirmed_places=confirmed_places-$2,version=version+1 WHERE id=$1", d.ID, adults+children)); err != nil {
			return err
		}
	}
	if err = required(tx.ExecContext(ctx, "UPDATE bookings SET status=$2,version=version+1,updated_at=now() WHERE id=$1", id, target)); err != nil {
		return err
	}
	if err = required(tx.ExecContext(ctx, "INSERT INTO booking_events(booking_id,actor_id,from_status,to_status,reason) VALUES($1,$2,$3,$4,NULLIF($5,''))", id, actor.ID, status, target, reason)); err != nil {
		return err
	}
	if err = audit(ctx, tx, actor.ID, "booking."+target, "booking", id, reason, requestID); err != nil {
		return err
	}
	return tx.Commit()
}
