//go:build integration

package app

import (
	"context"
	"database/sql"
	"errors"
	"reflect"
	"sync"
	"testing"
	"time"
	"tourgor/internal/model"
	"tourgor/internal/repository"
	"tourgor/internal/service"
	"tourgor/migrations"

	"github.com/google/uuid"
	"github.com/lib/pq"
)

type reservationFixture struct {
	db            *sql.DB
	s             *service.Service
	client, staff *model.User
	selection     model.BookingSelection
	departure     model.Departure
}

// Подготавливает данные для сценариев заявок
func reservationSetup(t *testing.T) *reservationFixture {
	t.Helper()
	db, _ := postgresFixture(t, false)
	ctx := context.Background()
	s := service.New(repository.New(db), 4)
	if err := s.SeedDevelopment(ctx, "development", "Synthetic-password-123"); err != nil {
		t.Fatal(err)
	}
	client, err := s.UniversalLogin(ctx, "client@synthetic.test", "Synthetic-password-123")
	if err != nil {
		t.Fatal(err)
	}
	staff, err := s.UniversalLogin(ctx, "manager@synthetic.test", "Synthetic-password-123")
	if err != nil {
		t.Fatal(err)
	}
	people, err := s.People(ctx, client)
	if err != nil {
		t.Fatal(err)
	}
	var departure model.Departure
	if err = db.QueryRow("SELECT id,tour_id,starts_on::text,ends_on::text FROM tour_departures ORDER BY starts_on,id LIMIT 1").Scan(&departure.ID, &departure.TourID, &departure.StartsOn, &departure.EndsOn); err != nil {
		t.Fatal(err)
	}
	return &reservationFixture{db: db, s: s, client: client, staff: staff, selection: model.BookingSelection{DepartureID: departure.ID, Adults: 1, PassengerIDs: []uuid.UUID{people[0].ID}}, departure: departure}
}

// Формирует согласованный запрос заявки для теста
func (f *reservationFixture) input(t *testing.T) repository.ReservationInput {
	t.Helper()
	q, err := f.s.Quote(context.Background(), f.client, f.selection)
	if err != nil {
		t.Fatal(err)
	}
	return repository.ReservationInput{BookingSelection: f.selection, QuoteID: q.ID, Accepted: true}
}

// Создаёт тестовую заявку и проверяет результат
func (f *reservationFixture) create(t *testing.T) model.Reservation {
	t.Helper()
	b, _, err := f.s.Reserve(context.Background(), f.client, uuid.New(), f.input(t), "test")
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// Сопоставляет ошибку с ожидаемым конфликтом
func conflictIs(err error, code string) bool {
	var c *repository.Conflict
	return errors.As(err, &c) && c.Code == code
}

// Проверяет отклонение недопустимых данных
func TestBookingDatabaseRejectsMissingMoney(t *testing.T) {
	f := reservationSetup(t)
	for _, missing := range []string{"unit_price_minor", "total_price_minor", "currency"} {
		t.Run(missing, func(t *testing.T) {
			var unit, total, currency any = int64(12345), int64(12345), "RUB"
			switch missing {
			case "unit_price_minor":
				unit = nil
			case "total_price_minor":
				total = nil
			case "currency":
				currency = nil
			}
			_, err := f.db.Exec(`INSERT INTO bookings(user_id,tour_id,departure_id,status,travel_start,travel_end,tour_title,is_legacy,unit_price_minor,total_price_minor,currency) VALUES($1,$2,$3,'pending',$4,$5,'Synthetic',false,$6,$7,$8)`, f.client.ID, f.departure.TourID, f.departure.ID, f.departure.StartsOn, f.departure.EndsOn, unit, total, currency)
			var pg *pq.Error
			if !errors.As(err, &pg) || pg.Code != "23514" {
				t.Fatalf("non-legacy booking without %s must fail DB constraint; got %v", missing, err)
			}
		})
	}
}

// Проверяет отказ при недопустимых условиях
func TestMoneyMigrationRefusesIncompleteSnapshots(t *testing.T) {
	f := reservationSetup(t)
	b := f.create(t)
	if _, err := f.db.Exec(`ALTER TABLE bookings DROP CONSTRAINT booking_snapshots;
	 ALTER TABLE bookings ADD CONSTRAINT booking_snapshots CHECK(is_legacy OR (departure_id IS NOT NULL AND unit_price_minor BETWEEN 1 AND 10000000000 AND total_price_minor=unit_price_minor*(adults+children) AND currency='RUB' AND tour_title IS NOT NULL));
	 DELETE FROM schema_migrations WHERE version='000005_booking_money.up.sql'`); err != nil {
		t.Fatal(err)
	}
	if _, err := f.db.Exec("UPDATE bookings SET total_price_minor=NULL WHERE id=$1", b.ID); err != nil {
		t.Fatal(err)
	}
	if err := migrations.Apply(context.Background(), f.db, false); err == nil {
		t.Fatal("migration silently accepted incomplete snapshot")
	}
	var applied bool
	var total sql.NullInt64
	if err := f.db.QueryRow("SELECT EXISTS(SELECT 1 FROM schema_migrations WHERE version='000005_booking_money.up.sql'),total_price_minor FROM bookings WHERE id=$1", b.ID).Scan(&applied, &total); err != nil {
		t.Fatal(err)
	}
	if applied || total.Valid {
		t.Fatal("failed migration changed ledger or invented historical money")
	}
	// Восстанавливаем известное тестовое значение, не вычисляя историческую цену из текущей
	if _, err := f.db.Exec("UPDATE bookings SET total_price_minor=$2 WHERE id=$1", b.ID, b.TotalPriceMinor); err != nil {
		t.Fatal(err)
	}
	if err := migrations.Apply(context.Background(), f.db, false); err != nil {
		t.Fatal(err)
	}
	if err := migrations.Check(context.Background(), f.db); err != nil {
		t.Fatal(err)
	}
}

// Проверяет откат при ошибке
func TestBookingEventFailureRollsBackTransaction(t *testing.T) {
	f := reservationSetup(t)
	ctx := context.Background()
	b := f.create(t)
	// Ошибка PostgreSQL после изменения мест и статуса должна откатить всю операцию
	if _, err := f.db.Exec(`CREATE FUNCTION fail_booking_event() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN RAISE EXCEPTION 'synthetic event failure'; END $$;
	 CREATE TRIGGER synthetic_event_failure BEFORE INSERT ON booking_events FOR EACH ROW EXECUTE FUNCTION fail_booking_event()`); err != nil {
		t.Fatal(err)
	}
	assertState := func(status string, wantPlaces, wantEvents int) {
		t.Helper()
		var gotStatus string
		var places, events int
		if err := f.db.QueryRow(`SELECT b.status,d.confirmed_places,(SELECT count(*) FROM booking_events WHERE booking_id=b.id) FROM bookings b JOIN tour_departures d ON d.id=b.departure_id WHERE b.id=$1`, b.ID).Scan(&gotStatus, &places, &events); err != nil {
			t.Fatal(err)
		}
		if gotStatus != status || places != wantPlaces || events != wantEvents {
			t.Fatalf("partial transaction: status=%s places=%d events=%d", gotStatus, places, events)
		}
	}
	if err := f.s.Transition(ctx, f.staff, b.ID, "confirmed", "", "test"); err == nil {
		t.Fatal("injected event failure was ignored")
	}
	assertState("pending", 0, 1)
	key, input := uuid.New(), f.input(t)
	if _, _, err := f.s.Reserve(ctx, f.client, key, input, "test"); err == nil {
		t.Fatal("injected create failure was ignored")
	}
	var bookings, people, keys int
	if err := f.db.QueryRow(`SELECT (SELECT count(*) FROM bookings),(SELECT count(*) FROM booking_passengers),(SELECT count(*) FROM idempotency_keys WHERE key=$1)`, key).Scan(&bookings, &people, &keys); err != nil {
		t.Fatal(err)
	}
	if bookings != 1 || people != 1 || keys != 0 {
		t.Fatal("failed create left a partial booking, passenger snapshot or key")
	}
	if _, err := f.db.Exec("ALTER TABLE booking_events DISABLE TRIGGER synthetic_event_failure"); err != nil {
		t.Fatal(err)
	}
	if err := f.s.Transition(ctx, f.staff, b.ID, "confirmed", "", "test"); err != nil {
		t.Fatal(err)
	}
	if _, err := f.db.Exec("ALTER TABLE booking_events ENABLE TRIGGER synthetic_event_failure"); err != nil {
		t.Fatal(err)
	}
	if err := f.s.Transition(ctx, f.client, b.ID, "cancelled", "", "test"); err == nil {
		t.Fatal("injected cancel failure was ignored")
	}
	assertState("confirmed", 1, 2)
	if _, err := f.db.Exec("DROP TRIGGER synthetic_event_failure ON booking_events"); err != nil {
		t.Fatal(err)
	}
	if _, replay, err := f.s.Reserve(ctx, f.client, key, input, "test"); err != nil || replay {
		t.Fatalf("failed operation poisoned retry key: replay=%v err=%v", replay, err)
	}
}

// Проверяет корректность конкурентных операций
func TestConcurrentConfirmCancelAndRepeats(t *testing.T) {
	f := reservationSetup(t)
	ctx := context.Background()
	for round := 0; round < 12; round++ {
		b := f.create(t)
		start := make(chan struct{})
		results := make(chan error, 2)
		var wg sync.WaitGroup
		for _, action := range []string{"confirmed", "cancelled"} {
			wg.Add(1)
			go func(action string) {
				defer wg.Done()
				<-start
				actor := f.staff
				if action == "cancelled" {
					actor = f.client
				}
				results <- f.s.Transition(ctx, actor, b.ID, action, "", "test")
			}(action)
		}
		close(start)
		wg.Wait()
		close(results)
		for err := range results {
			if err != nil && !conflictIs(err, "invalid_transition") {
				t.Fatal(err)
			}
		}
		actual, err := f.s.Reservation(ctx, f.client, b.ID, false)
		if err != nil || actual.Status != "cancelled" {
			t.Fatal("confirm/cancel did not serialize to cancellation")
		}
		if len(actual.Events) < 2 || len(actual.Events) > 3 {
			t.Fatal("incorrect transition history")
		}
		if err = f.s.Transition(ctx, f.client, b.ID, "cancelled", "", "test"); err != nil {
			t.Fatal(err)
		}
		var places int
		if err = f.db.QueryRow("SELECT confirmed_places FROM tour_departures WHERE id=$1", f.departure.ID).Scan(&places); err != nil || places != 0 {
			t.Fatal("place leak or double return")
		}
	}
	b := f.create(t)
	start := make(chan struct{})
	results := make(chan error, 2)
	for range 2 {
		go func() { <-start; results <- f.s.Transition(ctx, f.staff, b.ID, "confirmed", "", "test") }()
	}
	close(start)
	for range 2 {
		if err := <-results; err != nil {
			t.Fatal(err)
		}
	}
	var events, places int
	if err := f.db.QueryRow("SELECT count(*) FROM booking_events WHERE booking_id=$1 AND to_status='confirmed'", b.ID).Scan(&events); err != nil {
		t.Fatal(err)
	}
	if err := f.db.QueryRow("SELECT confirmed_places FROM tour_departures WHERE id=$1", f.departure.ID).Scan(&places); err != nil {
		t.Fatal(err)
	}
	if events != 1 || places != 1 {
		t.Fatal("duplicate confirm counted places/event twice")
	}
}

// Проверяет корректность конкурентных операций
func TestConcurrentIdempotencyAndQuoteConflicts(t *testing.T) {
	f := reservationSetup(t)
	ctx := context.Background()
	people, err := f.s.People(ctx, f.client)
	if err != nil {
		t.Fatal(err)
	}
	f.selection.Adults = 2
	f.selection.PassengerIDs = []uuid.UUID{people[1].ID, people[0].ID}
	input := f.input(t)
	key := uuid.New()
	type result struct {
		booking model.Reservation
		err     error
	}
	results := make(chan result, 8)
	start := make(chan struct{})
	for range 8 {
		go func() {
			<-start
			b, _, err := f.s.Reserve(ctx, f.client, key, input, "test")
			results <- result{b, err}
		}()
	}
	close(start)
	id := uuid.Nil
	for range 8 {
		r := <-results
		if r.err != nil {
			t.Fatal(r.err)
		}
		if id == uuid.Nil {
			id = r.booking.ID
		}
		if id != r.booking.ID {
			t.Fatal("same key created multiple bookings")
		}
	}
	var count int
	if err := f.db.QueryRow("SELECT count(*) FROM bookings").Scan(&count); err != nil || count != 1 {
		t.Fatal("concurrent duplicate persisted")
	}
	other := f.input(t)
	if _, _, err := f.s.Reserve(ctx, f.client, key, other, "test"); !conflictIs(err, "idempotency_conflict") {
		t.Fatalf("different payload: %v", err)
	}
	if _, err := f.db.Exec("UPDATE booking_quotes SET expires_at=now()-interval '1 minute' WHERE id=$1", input.QuoteID); err != nil {
		t.Fatal(err)
	}
	if _, replay, err := f.s.Reserve(ctx, f.client, key, input, "test"); err != nil || !replay {
		t.Fatal("successful key was checked after quote expiry")
	}
	if _, _, err := f.s.Reserve(ctx, f.client, uuid.New(), input, "test"); !conflictIs(err, "quote_expired") {
		t.Fatalf("expired new operation: %v", err)
	}
	changed := f.input(t)
	if _, err := f.db.Exec("UPDATE tour_departures SET unit_price_minor=unit_price_minor+100 WHERE id=$1", f.departure.ID); err != nil {
		t.Fatal(err)
	}
	if _, _, err := f.s.Reserve(ctx, f.client, uuid.New(), changed, "test"); !conflictIs(err, "price_changed") {
		t.Fatalf("changed price: %v", err)
	}
}

// Проверяет правила переходов статуса
func TestStatusOperationsAtDepartureStart(t *testing.T) {
	f := reservationSetup(t)
	ctx := context.Background()
	b := f.create(t)
	if err := f.s.Transition(ctx, f.staff, b.ID, "confirmed", "", "test"); err != nil {
		t.Fatal(err)
	}
	repo := repository.New(f.db).Product
	for _, target := range []string{"confirmed", "cancelled"} {
		if err := repo.Transition(ctx, f.staff, b.ID, target, "Synthetic reason", f.departure.StartsOn, "test"); !conflictIs(err, "departure_started") {
			t.Errorf("operation %s after start: %v", target, err)
		}
	}
	pending := f.create(t)
	if err := repo.Transition(ctx, f.staff, pending.ID, "rejected", "Synthetic reason", f.departure.StartsOn, "test"); err != nil {
		t.Errorf("rejection after start is allowed by transition table: %v", err)
	}
}

// Проверяет правила обработки заявок
func TestBookingReadKeepsStatusAndEventsInOneSnapshot(t *testing.T) {
	f := reservationSetup(t)
	b := f.create(t)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	const gate = 811001
	blocker, err := f.db.Conn(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer blocker.Close()
	if _, err = blocker.ExecContext(ctx, "SELECT pg_advisory_lock($1)", gate); err != nil {
		t.Fatal(err)
	}
	defer blocker.ExecContext(context.Background(), "SELECT pg_advisory_unlock($1)", gate)
	// Блокируем запрос пассажиров после чтения строки заявки
	if _, err = f.db.Exec(`ALTER TABLE booking_passengers RENAME TO booking_passenger_source;
 CREATE FUNCTION wait_snapshot_passenger(value text) RETURNS text LANGUAGE plpgsql AS $$ BEGIN PERFORM pg_advisory_xact_lock(811001); RETURN value; END $$;
 CREATE VIEW booking_passengers AS SELECT booking_id,passenger_id,wait_snapshot_passenger(full_name) AS full_name,birth_date,citizenship FROM booking_passenger_source`); err != nil {
		t.Fatal(err)
	}
	type result struct {
		booking model.Reservation
		err     error
	}
	done := make(chan result, 1)
	go func() { value, err := f.s.Reservation(ctx, f.client, b.ID, false); done <- result{value, err} }()
	waiting := false
	for until := time.Now().Add(3 * time.Second); time.Now().Before(until); {
		if err = f.db.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM pg_locks WHERE locktype='advisory' AND objid=$1::oid AND NOT granted)", gate).Scan(&waiting); err != nil {
			t.Fatal(err)
		}
		if waiting {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	if !waiting {
		t.Fatal("reader did not reach the passenger-query gate")
	}
	if err = f.s.Transition(ctx, f.staff, b.ID, "confirmed", "", "test"); err != nil {
		t.Fatal(err)
	}
	if _, err = blocker.ExecContext(ctx, "SELECT pg_advisory_unlock($1)", gate); err != nil {
		t.Fatal(err)
	}
	got := <-done
	if got.err != nil {
		t.Fatal(got.err)
	}
	if got.booking.Status != "pending" || len(got.booking.Events) != 1 || got.booking.Events[0].ToStatus != "pending" {
		t.Fatal("one response mixed the old booking status with newer transition events")
	}
	latest, err := f.s.Reservation(ctx, f.client, b.ID, false)
	if err != nil || latest.Status != "confirmed" || len(latest.Events) != 2 {
		t.Fatal("a later read did not see the committed confirmation")
	}
}

// Проверяет правила обработки заявок
func TestMaximumBookingMoneyAndImmutableSnapshots(t *testing.T) {
	f := reservationSetup(t)
	ctx := context.Background()
	admin, err := f.s.UniversalLogin(ctx, "admin@synthetic.test", "Synthetic-password-123")
	if err != nil {
		t.Fatal(err)
	}
	people, err := f.s.People(ctx, f.client)
	if err != nil {
		t.Fatal(err)
	}
	for len(people) < 10 {
		person, err := f.s.SavePerson(ctx, f.client, model.Person{FullName: "Synthetic maximum group", BirthDate: "2000-01-01", Citizenship: "Россия"}, true)
		if err != nil {
			t.Fatal(err)
		}
		people = append(people, person)
	}
	f.selection.Adults, f.selection.Children = 1, 9
	f.selection.PassengerIDs = nil
	for _, person := range people {
		f.selection.PassengerIDs = append(f.selection.PassengerIDs, person.ID)
	}
	d, err := f.s.DepartureForEdit(ctx, admin, f.departure.ID)
	if err != nil {
		t.Fatal(err)
	}
	d.UnitPriceMinor, d.Capacity = 10000000000, 10
	d, err = f.s.SaveDeparture(ctx, admin, d, false, "test")
	if err != nil {
		t.Fatal(err)
	}
	q, err := f.s.Quote(ctx, f.client, f.selection)
	if err != nil || q.TotalPriceMinor != 100000000000 || q.UnitPriceMinor != d.UnitPriceMinor || q.ExpiresAt.Sub(time.Now()) < 9*time.Minute {
		t.Fatalf("maximum quote: total=%d, err=%v", q.TotalPriceMinor, err)
	}
	b, _, err := f.s.Reserve(ctx, f.client, uuid.New(), repository.ReservationInput{BookingSelection: f.selection, QuoteID: q.ID, Accepted: true}, "test")
	if err != nil {
		t.Fatal(err)
	}
	if b.TotalPriceMinor == nil || *b.TotalPriceMinor != q.TotalPriceMinor || len(b.Passengers) != 10 {
		t.Fatal("maximum booking lost integer total or passengers")
	}
	d.UnitPriceMinor = 1
	if _, err = f.s.SaveDeparture(ctx, admin, d, false, "test"); err != nil {
		t.Fatal(err)
	}
	p, err := f.s.Product(ctx, d.TourID, admin, true)
	if err != nil {
		t.Fatal(err)
	}
	p.Title = "Changed synthetic tour title"
	if _, err = f.s.SaveProduct(ctx, admin, p, false, "test", nil); err != nil {
		t.Fatal(err)
	}
	people[0].FullName = "Changed synthetic passenger"
	if _, err = f.s.SavePerson(ctx, f.client, people[0], false); err != nil {
		t.Fatal(err)
	}
	for _, target := range []string{"confirmed", "cancelled"} {
		if err = f.s.Transition(ctx, f.staff, b.ID, target, "Synthetic cancellation", "test"); err != nil {
			t.Fatal(err)
		}
		after, err := f.s.Reservation(ctx, f.client, b.ID, false)
		if err != nil {
			t.Fatal(err)
		}
		if after.UserID != b.UserID || !reflect.DeepEqual(after.DepartureID, b.DepartureID) || after.StartsOn != b.StartsOn || after.EndsOn != b.EndsOn || after.TourTitle != b.TourTitle || !reflect.DeepEqual(after.UnitPriceMinor, b.UnitPriceMinor) || !reflect.DeepEqual(after.TotalPriceMinor, b.TotalPriceMinor) || !reflect.DeepEqual(after.Currency, b.Currency) || !reflect.DeepEqual(after.Passengers, b.Passengers) {
			t.Fatal("catalogue/passenger edits or status transition rewrote booking snapshots")
		}
	}
}

// Проверяет условия и срок серверного расчёта
func TestQuoteAndPendingDoNotHoldPlacesAndSubmissionRechecksAvailability(t *testing.T) {
	f := reservationSetup(t)
	ctx := context.Background()
	if _, err := f.db.Exec("UPDATE tour_departures SET capacity=1 WHERE id=$1", f.departure.ID); err != nil {
		t.Fatal(err)
	}
	input := f.input(t)
	b := f.create(t)
	// Новая сводка доступна, пока неподтверждённая заявка не удерживает единственное место
	if _, err := f.s.Quote(ctx, f.client, f.selection); err != nil {
		t.Fatal(err)
	}
	if err := f.s.Transition(ctx, f.staff, b.ID, "confirmed", "", "test"); err != nil {
		t.Fatal(err)
	}
	if _, err := f.s.Quote(ctx, f.client, f.selection); !conflictIs(err, "capacity_exceeded") {
		t.Fatalf("quote after last-seat confirmation: %v", err)
	}
	if _, _, err := f.s.Reserve(ctx, f.client, uuid.New(), input, "test"); !conflictIs(err, "capacity_exceeded") {
		t.Fatalf("submission reused stale capacity: %v", err)
	}
	if err := f.s.Transition(ctx, f.client, b.ID, "cancelled", "", "test"); err != nil {
		t.Fatal(err)
	}
	if _, err := f.db.Exec("UPDATE tour_departures SET is_active=false WHERE id=$1", f.departure.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := f.s.Quote(ctx, f.client, f.selection); !conflictIs(err, "departure_unavailable") {
		t.Fatalf("quote for archived departure: %v", err)
	}
	if _, _, err := f.s.Reserve(ctx, f.client, uuid.New(), input, "test"); !conflictIs(err, "departure_unavailable") {
		t.Fatalf("submission for archived departure: %v", err)
	}
	var count int
	if err := f.db.QueryRow("SELECT count(*) FROM bookings").Scan(&count); err != nil || count != 1 {
		t.Fatal("failed availability checks created a booking")
	}
}

// Проверяет защиту от недопустимой операции
func TestRejectedAndCancelledBookingsCannotBeReopened(t *testing.T) {
	f := reservationSetup(t)
	ctx := context.Background()
	for _, target := range []string{"rejected", "cancelled"} {
		b := f.create(t)
		if err := f.s.Transition(ctx, f.staff, b.ID, target, "Verified synthetic reason", "test"); err != nil {
			t.Fatal(err)
		}
		if err := f.s.Transition(ctx, f.staff, b.ID, "confirmed", "", "test"); !conflictIs(err, "invalid_transition") {
			t.Fatalf("reopened %s: %v", target, err)
		}
		after, err := f.s.Reservation(ctx, f.client, b.ID, false)
		if err != nil || after.Status != target || len(after.Events) != 2 || after.Events[1].ActorID != f.staff.ID || after.Events[1].Reason == nil || *after.Events[1].Reason != "Verified synthetic reason" {
			t.Fatalf("invalid final state/history for %s: %v", target, err)
		}
	}
}

// Проверяет условия и срок серверного расчёта
func TestDepartureDateChangeRequiresRenewedQuoteConsent(t *testing.T) {
	f := reservationSetup(t)
	ctx := context.Background()
	input := f.input(t)
	admin, err := f.s.UniversalLogin(ctx, "admin@synthetic.test", "Synthetic-password-123")
	if err != nil {
		t.Fatal(err)
	}
	d, err := f.s.DepartureForEdit(ctx, admin, f.departure.ID)
	if err != nil {
		t.Fatal(err)
	}
	start, err := time.Parse("2006-01-02", d.StartsOn)
	if err != nil {
		t.Fatal(err)
	}
	end, err := time.Parse("2006-01-02", d.EndsOn)
	if err != nil {
		t.Fatal(err)
	}
	d.StartsOn, d.EndsOn = start.AddDate(0, 0, 1).Format("2006-01-02"), end.AddDate(0, 0, 1).Format("2006-01-02")
	if _, err = f.s.SaveDeparture(ctx, admin, d, false, "test"); err != nil {
		t.Fatal(err)
	}
	if _, _, err = f.s.Reserve(ctx, f.client, uuid.New(), input, "test"); !conflictIs(err, "departure_changed") {
		t.Fatalf("old quote silently accepted changed departure dates: %v", err)
	}
	var count int
	if err = f.db.QueryRow("SELECT count(*) FROM bookings").Scan(&count); err != nil || count != 0 {
		t.Fatal("changed departure created a booking before renewed consent", err)
	}
	q, err := f.s.Quote(ctx, f.client, f.selection)
	if err != nil || q.StartsOn != d.StartsOn || q.EndsOn != d.EndsOn {
		t.Fatal("renewed quote did not contain current dates", err)
	}
	input.QuoteID = q.ID
	b, _, err := f.s.Reserve(ctx, f.client, uuid.New(), input, "test")
	if err != nil || b.StartsOn != q.StartsOn || b.EndsOn != q.EndsOn {
		t.Fatal("renewed consent did not save quoted dates", err)
	}
}

// Проверяет применение миграций и сохранность данных
func TestQuoteDateMigrationInvalidatesUnknownDatesButPreservesSuccessfulReplay(t *testing.T) {
	f := reservationSetup(t)
	ctx := context.Background()
	input, key := f.input(t), uuid.New()
	b, _, err := f.s.Reserve(ctx, f.client, key, input, "test")
	if err != nil {
		t.Fatal(err)
	}
	// Восстанавливаем схему с уже успешной сводкой и ключом
	if _, err = f.db.Exec(`ALTER TABLE booking_quotes DROP COLUMN starts_on,DROP COLUMN ends_on;DELETE FROM schema_migrations WHERE version='000007_quote_dates.up.sql'`); err != nil {
		t.Fatal(err)
	}
	if err = migrations.Check(ctx, f.db); err == nil {
		t.Fatal("new binary accepted pre-date-snapshot schema")
	}
	for range 2 {
		if err = migrations.Apply(ctx, f.db, false); err != nil {
			t.Fatal(err)
		}
	}
	if _, _, err = f.s.Reserve(ctx, f.client, uuid.New(), input, "test"); !conflictIs(err, "quote_expired") {
		t.Fatal("migration fabricated dates for an old quote", err)
	}
	replay, repeated, err := f.s.Reserve(ctx, f.client, key, input, "test")
	if err != nil || !repeated || replay.ID != b.ID {
		t.Fatal("migration broke successful idempotency replay", err)
	}
	if _, err = f.db.Exec("UPDATE booking_quotes SET starts_on='2027-01-01' WHERE id=$1", input.QuoteID); err == nil {
		t.Fatal("DB accepted a partial date snapshot")
	}
	q, err := f.s.Quote(ctx, f.client, f.selection)
	if err != nil || q.StartsOn == "" || q.EndsOn == "" {
		t.Fatal("new quote after upgrade has no dates", err)
	}
}

// Проверяет отклонение недопустимых данных
func TestBookingRejectsSilentlySkippedDatabaseWrites(t *testing.T) {
	for _, table := range []string{"bookings", "tour_departures", "booking_passengers", "booking_events", "idempotency_keys", "audit_events"} {
		t.Run(table, func(t *testing.T) {
			f := reservationSetup(t)
			ctx := context.Background()
			input := f.input(t)
			var booking model.Reservation
			operation := "INSERT"
			if table == "bookings" || table == "tour_departures" {
				booking = f.create(t)
				operation = "UPDATE"
			}
			if _, err := f.db.Exec(`CREATE FUNCTION skip_write() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN RETURN NULL; END $$; CREATE TRIGGER synthetic_skip BEFORE ` + operation + ` ON ` + table + ` FOR EACH ROW EXECUTE FUNCTION skip_write()`); err != nil {
				t.Fatal(err)
			}
			var err error
			if operation == "UPDATE" {
				err = f.s.Transition(ctx, f.staff, booking.ID, "confirmed", "", "test")
			} else {
				_, _, err = f.s.Reserve(ctx, f.client, uuid.New(), input, "test")
			}
			if err == nil {
				t.Fatal("database skipped a required write but operation reported success")
			}
			if errors.Is(err, repository.ErrNotFound) {
				t.Fatal("database write failure was mistaken for a missing object")
			}
			var bookings, events, keys, people, places int
			if err = f.db.QueryRow(`SELECT (SELECT count(*) FROM bookings),(SELECT count(*) FROM booking_events),(SELECT count(*) FROM idempotency_keys),(SELECT count(*) FROM booking_passengers),(SELECT sum(confirmed_places) FROM tour_departures)`).Scan(&bookings, &events, &keys, &people, &places); err != nil {
				t.Fatal(err)
			}
			want := 0
			if operation == "UPDATE" {
				want = 1
			}
			if bookings != want || events != want || keys != want || people != want || places != 0 {
				t.Fatalf("skipped write committed partial state: %d bookings,%d events,%d keys,%d people,%d places", bookings, events, keys, people, places)
			}
		})
	}
}

// Проверяет применение миграций и сохранность данных
func TestMigrationMustRecordVersionBeforeCommittingDDL(t *testing.T) {
	f := reservationSetup(t)
	ctx := context.Background()
	if _, err := f.db.Exec(`ALTER TABLE booking_quotes DROP COLUMN starts_on,DROP COLUMN ends_on;DELETE FROM schema_migrations WHERE version='000007_quote_dates.up.sql';CREATE FUNCTION skip_migration_version() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN RETURN NULL; END $$;CREATE TRIGGER synthetic_skip BEFORE INSERT ON schema_migrations FOR EACH ROW EXECUTE FUNCTION skip_migration_version()`); err != nil {
		t.Fatal(err)
	}
	if err := migrations.Apply(ctx, f.db, false); err == nil {
		t.Fatal("migration committed DDL without recording its version")
	}
	var columns, versions int
	if err := f.db.QueryRow(`SELECT (SELECT count(*) FROM information_schema.columns WHERE table_schema=current_schema() AND table_name='booking_quotes' AND column_name IN ('starts_on','ends_on')),(SELECT count(*) FROM schema_migrations WHERE version='000007_quote_dates.up.sql')`).Scan(&columns, &versions); err != nil || columns != 0 || versions != 0 {
		t.Fatal("failed ledger write left a partial migration", err)
	}
	if _, err := f.db.Exec("DROP TRIGGER synthetic_skip ON schema_migrations"); err != nil {
		t.Fatal(err)
	}
	if err := migrations.Apply(ctx, f.db, false); err != nil {
		t.Fatal("migration retry failed", err)
	}
	if err := migrations.Check(ctx, f.db); err != nil {
		t.Fatal(err)
	}
}
