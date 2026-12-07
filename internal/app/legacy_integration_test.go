//go:build integration

package app

import (
	"context"
	"errors"
	"sync"
	"testing"

	"tourgor/internal/repository"
	"tourgor/migrations"

	"github.com/google/uuid"
	"github.com/lib/pq"
)

// Создаёт историческую заявку для проверки
func legacyBooking(t *testing.T, f *reservationFixture, places int, mapped bool) uuid.UUID {
	t.Helper()
	var id uuid.UUID
	var departure any
	if mapped {
		departure = f.departure.ID
	}
	err := f.db.QueryRow(`INSERT INTO bookings(user_id,tour_id,departure_id,status,travel_start,travel_end,adults,children)
 VALUES($1,$2,$3,'confirmed',$4,$5,$6,0) RETURNING id`, f.client.ID, f.departure.TourID, departure, f.departure.StartsOn, f.departure.EndsOn, places).Scan(&id)
	if err != nil {
		t.Fatal(err)
	}
	return id
}

// Проверяет применение миграций и сохранность данных
func TestLegacyMigrationBlocksPublicationUntilVerifiedReconciliation(t *testing.T) {
	f := reservationSetup(t)
	ctx := context.Background()
	id := legacyBooking(t, f, 1, false)
	// Воспроизводим переход миграций с уже активным выездом
	_, err := f.db.Exec(`DROP TRIGGER departure_legacy_publication ON tour_departures;
 DROP FUNCTION guard_legacy_departure_publication(); DROP FUNCTION legacy_departure_unresolved(uuid,date,date);
 DROP TABLE legacy_booking_reconciliations; DROP INDEX booking_legacy_review;
 DELETE FROM schema_migrations WHERE version='000006_legacy_reconciliation.up.sql'`)
	if err != nil {
		t.Fatal(err)
	}
	if err = migrations.Apply(ctx, f.db, false); err != nil {
		t.Fatal(err)
	}
	var active bool
	var count int
	if err = f.db.QueryRow(`SELECT is_active FROM tour_departures WHERE id=$1`, f.departure.ID).Scan(&active); err != nil || active {
		t.Fatal("upgrade did not stop affected departure")
	}
	if err = f.db.QueryRow(`SELECT count(*) FROM bookings WHERE id=$1 AND is_legacy AND status='confirmed' AND unit_price_minor IS NULL AND total_price_minor IS NULL`, id).Scan(&count); err != nil || count != 1 {
		t.Fatal("upgrade changed historical booking/price")
	}
	if err = f.db.QueryRow(`SELECT count(*) FROM audit_events WHERE entity_id=$1 AND action='migration.departure_blocked'`, f.departure.ID).Scan(&count); err != nil || count != 1 {
		t.Fatal("publication block lacks audit")
	}
	_, err = f.db.Exec(`UPDATE tour_departures SET is_active=true WHERE id=$1`, f.departure.ID)
	var constraint *pq.Error
	if !errors.As(err, &constraint) || constraint.Constraint != "legacy_reconciliation_required" {
		t.Fatal("SQL can bypass publication gate", err)
	}
	admin, err := f.s.UniversalLogin(ctx, "admin@synthetic.test", "Synthetic-password-123")
	if err != nil {
		t.Fatal(err)
	}
	d, err := f.s.DepartureForEdit(ctx, admin, f.departure.ID)
	if err != nil {
		t.Fatal(err)
	}
	d.IsActive = true
	if _, err = f.s.SaveDeparture(ctx, admin, d, false, "test"); !conflictCode(err, "legacy_reconciliation_required") {
		t.Fatal("service did not expose publication conflict", err)
	}
	report, err := f.s.LegacyReport(ctx)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, issue := range report.Issues {
		if issue.ID == id && issue.Code == "legacy_reconciliation_required" {
			found = true
		}
	}
	if !found {
		t.Fatal("missing actionable booking report")
	}
	if err = f.s.ReconcileLegacyBooking(ctx, id, d.ID, f.selection.PassengerIDs, "Verified synthetic passenger and dates"); err != nil {
		t.Fatal(err)
	}
	if err = f.s.ReconcileLegacyBooking(ctx, id, d.ID, f.selection.PassengerIDs, "Repeated synthetic verification"); err != nil {
		t.Fatal(err)
	}
	if err = f.db.QueryRow(`SELECT confirmed_places FROM tour_departures WHERE id=$1`, d.ID).Scan(&count); err != nil || count != 1 {
		t.Fatal("reconciliation counted places twice")
	}
	if err = f.db.QueryRow(`SELECT count(*) FROM audit_events WHERE entity_id=$1 AND action='migration.booking_reconciled'`, id).Scan(&count); err != nil || count != 1 {
		t.Fatal("repeated reconciliation duplicated audit")
	}
	d, err = f.s.DepartureForEdit(ctx, admin, d.ID)
	if err != nil {
		t.Fatal(err)
	}
	d.IsActive = true
	if _, err = f.s.SaveDeparture(ctx, admin, d, false, "test"); err != nil {
		t.Fatal("verified departure cannot publish", err)
	}
	b, err := f.s.Reservation(ctx, f.client, id, false)
	if err != nil || !b.IsLegacy || b.TotalPriceMinor != nil || len(b.Passengers) != 1 {
		t.Fatal("legacy snapshots/price incorrect", err)
	}
	if err = f.s.Transition(ctx, f.staff, id, "confirmed", "", "test"); !conflictCode(err, "legacy_requires_recreation") {
		t.Fatal("legacy confirm must remain forbidden", err)
	}
	if err = f.s.Transition(ctx, f.client, id, "cancelled", "", "test"); err != nil {
		t.Fatal(err)
	}
	if err = f.s.Transition(ctx, f.client, id, "cancelled", "", "test"); err != nil {
		t.Fatal(err)
	}
	if err = f.db.QueryRow(`SELECT confirmed_places FROM tour_departures WHERE id=$1`, d.ID).Scan(&count); err != nil || count != 0 {
		t.Fatal("mapped legacy cancel did not return places exactly once")
	}
	// Повтор сверки после отмены не должен снова занимать места
	if err = f.s.ReconcileLegacyBooking(ctx, id, d.ID, f.selection.PassengerIDs, "Repeated synthetic verification"); err != nil {
		t.Fatal(err)
	}
	if err = f.db.QueryRow(`SELECT confirmed_places FROM tour_departures WHERE id=$1`, d.ID).Scan(&count); err != nil || count != 0 {
		t.Fatal("CLI retry revived cancelled places")
	}
}

// Проверяет код возвращённого конфликта
func conflictCode(err error, code string) bool {
	var c *repository.Conflict
	return errors.As(err, &c) && c.Code == code
}

// Проверяет права владельца данных
func TestLegacyReconciliationOwnershipCapacityAndUnmappedCancellation(t *testing.T) {
	f := reservationSetup(t)
	ctx := context.Background()
	first := legacyBooking(t, f, 1, false)
	second := legacyBooking(t, f, 1, false)
	if _, err := f.db.Exec(`UPDATE tour_departures SET is_active=false,capacity=1 WHERE id=$1`, f.departure.ID); err != nil {
		t.Fatal(err)
	}
	// Пассажир сотрудника не принадлежит клиенту
	var foreign uuid.UUID
	if err := f.db.QueryRow(`INSERT INTO passengers(user_id,full_name,birth_date,citizenship) VALUES($1,'Synthetic foreign','2000-01-01','Россия') RETURNING id`, f.staff.ID).Scan(&foreign); err != nil {
		t.Fatal(err)
	}
	if err := f.s.ReconcileLegacyBooking(ctx, first, f.departure.ID, []uuid.UUID{foreign}, "Verified synthetic ownership"); !conflictCode(err, "legacy_passenger_mismatch") {
		t.Fatal("foreign passenger accepted", err)
	}
	results := make(chan error, 2)
	var wg sync.WaitGroup
	for _, id := range []uuid.UUID{first, second} {
		wg.Add(1)
		go func() {
			defer wg.Done()
			results <- f.s.ReconcileLegacyBooking(ctx, id, f.departure.ID, f.selection.PassengerIDs, "Verified synthetic passenger and dates")
		}()
	}
	wg.Wait()
	close(results)
	success, capacity := 0, 0
	for err := range results {
		if err == nil {
			success++
		} else if conflictCode(err, "capacity_exceeded") {
			capacity++
		} else {
			t.Fatal(err)
		}
	}
	if success != 1 || capacity != 1 {
		t.Fatal("legacy last-place race", success, capacity)
	}
	var unmapped uuid.UUID
	if err := f.db.QueryRow(`SELECT id FROM bookings WHERE id IN($1,$2) AND departure_id IS NULL`, first, second).Scan(&unmapped); err != nil {
		t.Fatal(err)
	}
	if err := f.s.Transition(ctx, f.client, unmapped, "cancelled", "", "test"); err != nil {
		t.Fatal(err)
	}
	var places int
	if err := f.db.QueryRow(`SELECT confirmed_places FROM tour_departures WHERE id=$1`, f.departure.ID).Scan(&places); err != nil || places != 1 {
		t.Fatal("unmapped cancellation touched unrelated places")
	}
}

// Проверяет откат при ошибке
func TestLegacyReconciliationAuditFailureRollsBack(t *testing.T) {
	f := reservationSetup(t)
	ctx := context.Background()
	id := legacyBooking(t, f, 1, false)
	if _, err := f.db.Exec(`ALTER TABLE audit_events ADD CONSTRAINT synthetic_audit_failure CHECK(action<>'migration.booking_reconciled')`); err != nil {
		t.Fatal(err)
	}
	if err := f.s.ReconcileLegacyBooking(ctx, id, f.departure.ID, f.selection.PassengerIDs, "Verified synthetic passenger and dates"); err == nil {
		t.Fatal("audit failure ignored")
	}
	var places, snapshots, ledger int
	var mapped bool
	if err := f.db.QueryRow(`SELECT departure_id IS NOT NULL,(SELECT confirmed_places FROM tour_departures WHERE id=$2),(SELECT count(*) FROM booking_passengers WHERE booking_id=$1),(SELECT count(*) FROM legacy_booking_reconciliations WHERE booking_id=$1) FROM bookings WHERE id=$1`, id, f.departure.ID).Scan(&mapped, &places, &snapshots, &ledger); err != nil || mapped || places != 0 || snapshots != 0 || ledger != 0 {
		t.Fatal("reconciliation partially committed", err)
	}
}

// Проверяет правила обработки заявок
func TestLegacyMappedBookingReconcilesCounterAndPreservesSnapshots(t *testing.T) {
	f := reservationSetup(t)
	ctx := context.Background()
	id := legacyBooking(t, f, 2, true)
	people, err := f.s.People(ctx, f.client)
	if err != nil || len(people) != 2 {
		t.Fatal("synthetic people missing", err)
	}
	for _, person := range people {
		if _, err = f.db.Exec(`INSERT INTO booking_passengers(booking_id,passenger_id,full_name,birth_date,citizenship) VALUES($1,$2,'Verified historical name','1999-01-01','Historical citizenship')`, id, person.ID); err != nil {
			t.Fatal(err)
		}
	}
	ids := []uuid.UUID{people[1].ID, people[0].ID}
	before := append([]uuid.UUID(nil), ids...)
	if err = f.s.ReconcileLegacyBooking(ctx, id, f.departure.ID, ids, "Verified existing historical snapshots"); err != nil {
		t.Fatal(err)
	}
	if ids[0] != before[0] || ids[1] != before[1] {
		t.Fatal("CLI changed caller passenger order")
	}
	if err = f.s.ReconcileLegacyBooking(ctx, id, f.departure.ID, []uuid.UUID{ids[1], ids[0]}, "Repeat in alternate passenger order"); err != nil {
		t.Fatal("canonical repeat failed", err)
	}
	var places, snapshots, events int
	if err = f.db.QueryRow(`SELECT (SELECT confirmed_places FROM tour_departures WHERE id=$2),(SELECT count(*) FROM booking_passengers WHERE booking_id=$1 AND full_name='Verified historical name' AND birth_date='1999-01-01'),(SELECT count(*) FROM booking_events WHERE booking_id=$1)`, id, f.departure.ID).Scan(&places, &snapshots, &events); err != nil || places != 2 || snapshots != 2 || events != 0 {
		t.Fatal("counter repair overwrote snapshots or fabricated status event", err)
	}
	if err = f.s.ReconcileLegacyBooking(ctx, id, f.departure.ID, []uuid.UUID{ids[0], ids[0]}, "Duplicate synthetic passenger list"); err == nil {
		t.Fatal("duplicate passenger accepted")
	}
}
