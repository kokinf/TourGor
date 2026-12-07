package repository

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"time"
	"tourgor/internal/model"

	"github.com/google/uuid"
	"github.com/lib/pq"
)

type LegacyIssue struct {
	Entity string    `json:"entity"`
	ID     uuid.UUID `json:"id"`
	Code   string    `json:"code"`
}
type LegacyReport struct {
	GeneratedAt time.Time     `json:"generated_at"`
	Issues      []LegacyIssue `json:"issues"`
}

// Собирает отчёт о несверенных исторических данных
func (r *ProductRepository) LegacyReport(ctx context.Context, today string, now time.Time) (LegacyReport, error) {
	out := LegacyReport{GeneratedAt: now.UTC(), Issues: []LegacyIssue{}}
	rows, err := r.db.QueryContext(ctx, `SELECT entity,id,code FROM (
 SELECT 'booking' AS entity,b.id,'legacy_reconciliation_required' AS code FROM bookings b
 WHERE b.is_legacy AND b.status='confirmed' AND b.travel_start>$1::date
 AND NOT EXISTS(SELECT 1 FROM legacy_booking_reconciliations r WHERE r.booking_id=b.id AND r.departure_id=b.departure_id)
 UNION ALL
 SELECT 'departure',d.id,'confirmed_places_mismatch' FROM tour_departures d
 WHERE d.confirmed_places<>(SELECT COALESCE(sum(b.adults::bigint+b.children),0) FROM bookings b WHERE b.departure_id=d.id AND b.status='confirmed')
 UNION ALL
 SELECT 'document',id,'legacy_document_unavailable' FROM documents WHERE state='unavailable' AND storage_key IS NULL
 UNION ALL
 SELECT 'user',id,'legacy_demo_admin_disabled' FROM users WHERE email_normalized='admin@tourgor.ru' AND NOT is_active
 ) issues ORDER BY entity,id,code`, today)
	if err != nil {
		return out, err
	}
	defer rows.Close()
	for rows.Next() {
		var issue LegacyIssue
		if err = rows.Scan(&issue.Entity, &issue.ID, &issue.Code); err != nil {
			return out, err
		}
		out.Issues = append(out.Issues, issue)
	}
	return out, rows.Err()
}

// Связывает проверенную старую заявку с выездом
func (r *ProductRepository) ReconcileLegacyBooking(ctx context.Context, booking, departure uuid.UUID, ids []uuid.UUID, reason, today string) error {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	// Как при подтверждении и отмене: сначала выезд, затем заявка и пассажиры по UUID
	d, err := scanDeparture(tx.QueryRowContext(ctx, "SELECT "+departureColumns+" FROM tour_departures WHERE id=$1 FOR UPDATE", departure))
	if errors.Is(err, sql.ErrNoRows) {
		return ErrNotFound
	}
	if err != nil {
		return err
	}
	var owner, tour uuid.UUID
	var oldDeparture uuid.NullUUID
	var status, start, end string
	var legacy bool
	var adults, children int
	err = tx.QueryRowContext(ctx, `SELECT user_id,tour_id,departure_id,status,travel_start::text,travel_end::text,is_legacy,adults,children FROM bookings WHERE id=$1 FOR UPDATE`, booking).Scan(&owner, &tour, &oldDeparture, &status, &start, &end, &legacy, &adults, &children)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrNotFound
	}
	if err != nil {
		return err
	}
	var previousDeparture uuid.UUID
	var previousIDs []byte
	err = tx.QueryRowContext(ctx, `SELECT departure_id,passenger_ids FROM legacy_booking_reconciliations WHERE booking_id=$1`, booking).Scan(&previousDeparture, &previousIDs)
	if err == nil {
		var previous []uuid.UUID
		if err = json.Unmarshal(previousIDs, &previous); err != nil {
			return err
		}
		if previousDeparture != departure || canonicalIDs(previous) != canonicalIDs(ids) {
			return &Conflict{"legacy_reconciliation_conflict"}
		}
		return tx.Commit()
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	if !legacy || status != "confirmed" || start <= today || d.StartsOn <= today || tour != d.TourID || start != d.StartsOn || end != d.EndsOn || (oldDeparture.Valid && oldDeparture.UUID != departure) {
		return &Conflict{"legacy_reconciliation_conflict"}
	}
	if adults < 1 || adults > 10 || children < 0 || children > 9 || adults+children > 10 || len(ids) != adults+children {
		return &Conflict{"legacy_passenger_mismatch"}
	}
	stringsIDs := make([]string, len(ids))
	for i, id := range ids {
		stringsIDs[i] = id.String()
	}
	rows, err := tx.QueryContext(ctx, `SELECT id,full_name,birth_date::text,citizenship FROM passengers WHERE id=ANY($1::uuid[]) AND user_id=$2 AND deleted_at IS NULL
 AND char_length(trim(full_name)) BETWEEN 2 AND 120 AND birth_date<=$3::date AND char_length(trim(citizenship)) BETWEEN 1 AND 80 ORDER BY id FOR SHARE`, pq.Array(stringsIDs), owner, today)
	if err != nil {
		return err
	}
	people := []model.Person{}
	for rows.Next() {
		var p model.Person
		if err = rows.Scan(&p.ID, &p.FullName, &p.BirthDate, &p.Citizenship); err != nil {
			rows.Close()
			return err
		}
		people = append(people, p)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return err
	}
	if len(people) != len(ids) {
		return &Conflict{"legacy_passenger_mismatch"}
	}
	var snapshotIDs []uuid.UUID
	rows, err = tx.QueryContext(ctx, `SELECT passenger_id FROM booking_passengers WHERE booking_id=$1 ORDER BY passenger_id`, booking)
	if err != nil {
		return err
	}
	for rows.Next() {
		var id uuid.UUID
		if err = rows.Scan(&id); err != nil {
			rows.Close()
			return err
		}
		snapshotIDs = append(snapshotIDs, id)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return err
	}
	if len(snapshotIDs) > 0 && canonicalIDs(snapshotIDs) != canonicalIDs(ids) {
		return &Conflict{"legacy_passenger_mismatch"}
	}
	var expected int64
	var invalid int
	if err = tx.QueryRowContext(ctx, `SELECT COALESCE(sum(adults::bigint+children),0),count(*) FILTER(WHERE adults NOT BETWEEN 1 AND 10 OR children NOT BETWEEN 0 AND 9 OR adults+children>10 OR tour_id<>$3 OR travel_start<>$4::date OR travel_end<>$5::date) FROM bookings WHERE departure_id=$1 AND status='confirmed' AND id<>$2`, departure, booking, d.TourID, d.StartsOn, d.EndsOn).Scan(&expected, &invalid); err != nil {
		return err
	}
	if invalid > 0 {
		return &Conflict{"legacy_reconciliation_conflict"}
	}
	expected += int64(adults + children)
	if expected < 0 || expected > int64(d.Capacity) {
		return &Conflict{"capacity_exceeded"}
	}
	if len(snapshotIDs) == 0 {
		for _, p := range people {
			if err = required(tx.ExecContext(ctx, `INSERT INTO booking_passengers(booking_id,passenger_id,full_name,birth_date,citizenship) VALUES($1,$2,$3,$4,$5)`, booking, p.ID, p.FullName, p.BirthDate, p.Citizenship)); err != nil {
				return err
			}
		}
	}
	if err = required(tx.ExecContext(ctx, `UPDATE bookings SET departure_id=$2,version=version+1,updated_at=now() WHERE id=$1`, booking, departure)); err != nil {
		return err
	}
	if err = required(tx.ExecContext(ctx, `UPDATE tour_departures SET confirmed_places=$2,version=version+1,updated_at=now() WHERE id=$1`, departure, expected)); err != nil {
		return err
	}
	raw, err := json.Marshal(ids)
	if err != nil {
		return err
	}
	if err = required(tx.ExecContext(ctx, `INSERT INTO legacy_booking_reconciliations(booking_id,departure_id,passenger_ids,reason) VALUES($1,$2,$3,$4)`, booking, departure, string(raw), reason)); err != nil {
		return err
	}
	if err = audit(ctx, tx, uuid.Nil, "migration.booking_reconciled", "booking", booking, reason, "", map[string]any{"departure_id": departure, "previous_confirmed_places": d.ConfirmedPlaces, "confirmed_places": expected, "passenger_snapshot_source": "operator_verified_current_passengers"}); err != nil {
		return err
	}
	return tx.Commit()
}
