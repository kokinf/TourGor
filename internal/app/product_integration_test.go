//go:build integration

package app

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"
	"tourgor/internal/model"
	"tourgor/internal/repository"
	"tourgor/internal/service"

	"github.com/google/uuid"
)

// проверяем настоящие транзакции учёта мест
func TestProductBookingTransactions(t *testing.T) {
	db, cfg := postgresFixture(t, false)
	ctx := context.Background()
	s := service.New(repository.New(db), 4)
	if err := s.CreateStaff(ctx, "staff@synthetic.test", "Synthetic Staff", "Synthetic-password-123", "admin"); err != nil {
		t.Fatal(err)
	}
	if err := s.RegisterClient(ctx, "client@synthetic.test", "Synthetic Client", "Synthetic-password-123"); err != nil {
		t.Fatal(err)
	}
	admin, err := s.UniversalLogin(ctx, "staff@synthetic.test", "Synthetic-password-123")
	if err != nil {
		t.Fatal(err)
	}
	client, err := s.UniversalLogin(ctx, "client@synthetic.test", "Synthetic-password-123")
	if err != nil {
		t.Fatal(err)
	}
	product, err := s.SaveProduct(ctx, admin, model.Product{Title: "Synthetic trip", Description: "Synthetic description", Country: "Россия", TourType: "excursion", IsActive: true}, true, "test", nil)
	if err != nil {
		t.Fatal(err)
	}
	date := time.Now().AddDate(0, 0, 10).Format("2006-01-02")
	departure, err := s.SaveDeparture(ctx, admin, model.Departure{TourID: product.ID, StartsOn: date, EndsOn: date, Capacity: 1, UnitPriceMinor: 12345, IsActive: true}, true, "test")
	if err != nil {
		t.Fatal(err)
	}
	person, err := s.SavePerson(ctx, client, model.Person{FullName: "Synthetic Person", BirthDate: "2000-01-01", Citizenship: "Россия"}, true)
	if err != nil {
		t.Fatal(err)
	}
	selection := model.BookingSelection{DepartureID: departure.ID, Adults: 1, PassengerIDs: []uuid.UUID{person.ID}}
	quote, err := s.Quote(ctx, client, selection)
	if err != nil {
		t.Fatal(err)
	}
	if quote.TotalPriceMinor != 12345 {
		t.Fatal("wrong integer total")
	}
	input := repository.ReservationInput{BookingSelection: selection, QuoteID: quote.ID, Accepted: true}
	key := uuid.New()
	first, replay, err := s.Reserve(ctx, client, key, input, "test")
	if err != nil || replay {
		t.Fatalf("create: %v", err)
	}
	again, replay, err := s.Reserve(ctx, client, key, input, "test")
	if err != nil || !replay || again.ID != first.ID {
		t.Fatalf("replay: %v", err)
	}
	second, _, err := s.Reserve(ctx, client, uuid.New(), input, "test")
	if err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	results := make(chan error, 2)
	for _, id := range []uuid.UUID{first.ID, second.ID} {
		wg.Add(1)
		go func(id uuid.UUID) { defer wg.Done(); results <- s.Transition(ctx, admin, id, "confirmed", "", "test") }(id)
	}
	wg.Wait()
	close(results)
	success, conflicts := 0, 0
	for err := range results {
		if err == nil {
			success++
		} else {
			var conflict *repository.Conflict
			if errors.As(err, &conflict) && conflict.Code == "capacity_exceeded" {
				conflicts++
			} else {
				t.Fatal(err)
			}
		}
	}
	if success != 1 || conflicts != 1 {
		t.Fatal("capacity race invariant")
	}
	var winner uuid.UUID
	if err = db.QueryRow("SELECT id FROM bookings WHERE departure_id=$1 AND status='confirmed'", departure.ID).Scan(&winner); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err = s.Transition(ctx, admin, winner, "confirmed", "", "test"); err != nil {
			t.Fatal(err)
		}
	}
	for range 2 {
		if err = s.Transition(ctx, client, winner, "cancelled", "", "test"); err != nil {
			t.Fatal(err)
		}
	}
	var places, events int
	if err = db.QueryRow("SELECT confirmed_places FROM tour_departures WHERE id=$1", departure.ID).Scan(&places); err != nil {
		t.Fatal(err)
	}
	if places != 0 {
		t.Fatal("places returned more than once")
	}
	if err = db.QueryRow("SELECT count(*) FROM booking_events WHERE booking_id=$1", winner).Scan(&events); err != nil {
		t.Fatal(err)
	}
	if events != 3 {
		t.Fatalf("duplicate transitions: %d", events)
	}
	// старые маршруты не обходят роли и учёт мест
	router, err := newRouter(db, cfg)
	if err != nil {
		t.Fatal(err)
	}
	browser := &testBrowser{t: t, router: router, origin: cfg.Auth.Origin}
	browser.login("staff@synthetic.test", "Synthetic-password-123")
	browser.request("POST", "/admin/booking/"+winner.String()+"/approve", `{}`, 409)
	if err = s.CreateStaff(ctx, "manager@synthetic.test", "Synthetic Manager", "Synthetic-password-123", "manager"); err != nil {
		t.Fatal(err)
	}
	browser.login("manager@synthetic.test", "Synthetic-password-123")
	for _, path := range []string{"/manager/client", "/manager/tour"} {
		browser.request("POST", path, `{}`, 403)
	}
	browser.request("PUT", "/manager/client/"+client.ID.String(), `{}`, 403)
	browser.request("PUT", "/manager/tour/"+product.ID.String(), `{}`, 403)
	browser.request("GET", "/manager", ``, 200)
	browser.request("GET", "/api/v1/staff/bookings", ``, 200)
	var pendingID uuid.UUID
	if err = db.QueryRow("SELECT id FROM bookings WHERE departure_id=$1 AND status='pending'", departure.ID).Scan(&pendingID); err != nil {
		t.Fatal(err)
	}
	browser.request("POST", "/manager/booking/"+pendingID.String()+"/reject", `{}`, 422)
	browser.request("POST", "/manager/booking/"+pendingID.String()+"/reject", `{"reason":"Synthetic rejection"}`, 200)
	phone := "+70000000000"
	if err = s.PatchProfile(ctx, client, nil, &phone); err != nil {
		t.Fatal(err)
	}
	var name string
	if err = db.QueryRow("SELECT full_name FROM users WHERE id=$1", client.ID).Scan(&name); err != nil || name != "Synthetic Client" {
		t.Fatal("PATCH cleared absent name")
	}
	inactive := false
	err = s.ChangeAccount(ctx, admin, admin.ID, nil, &inactive, "test")
	var conflict *repository.Conflict
	if !errors.As(err, &conflict) || conflict.Code != "last_admin" {
		t.Fatalf("last administrator: %v", err)
	}
}

// Проверяет правила обработки заявок
func TestArchivePreservesHistoryAndDepartureEditsRespectBookings(t *testing.T) {
	f := reservationSetup(t)
	ctx := context.Background()
	admin, err := f.s.UniversalLogin(ctx, "admin@synthetic.test", "Synthetic-password-123")
	if err != nil {
		t.Fatal(err)
	}
	b := f.create(t)
	if err = f.s.Transition(ctx, f.staff, b.ID, "confirmed", "", "test"); err != nil {
		t.Fatal(err)
	}
	d, err := f.s.DepartureForEdit(ctx, admin, f.departure.ID)
	if err != nil {
		t.Fatal(err)
	}
	tooSmall := d
	tooSmall.Capacity = 0
	if _, err = f.s.SaveDeparture(ctx, admin, tooSmall, false, "test"); !conflictIs(err, "capacity_exceeded") {
		t.Fatal("capacity went below occupied places", err)
	}
	changedDates := d
	end, err := time.Parse("2006-01-02", d.EndsOn)
	if err != nil {
		t.Fatal(err)
	}
	changedDates.EndsOn = end.AddDate(0, 0, 1).Format("2006-01-02")
	if _, err = f.s.SaveDeparture(ctx, admin, changedDates, false, "test"); !conflictIs(err, "departure_has_bookings") {
		t.Fatal("dates changed after booking", err)
	}
	d.UnitPriceMinor++
	if _, err = f.s.SaveDeparture(ctx, admin, d, false, "test"); err != nil {
		t.Fatal(err)
	}
	if err = f.s.Archive(ctx, admin, d.ID, "departure", "test"); err != nil {
		t.Fatal(err)
	}
	if err = f.s.Archive(ctx, admin, d.TourID, "tour", "test"); err != nil {
		t.Fatal(err)
	}
	if _, err = f.s.Product(ctx, d.TourID, nil, false); !errors.Is(err, repository.ErrNotFound) {
		t.Fatal("archived tour remains public", err)
	}
	if _, err = f.s.Quote(ctx, f.client, f.selection); !conflictIs(err, "departure_unavailable") {
		t.Fatal("archived departure remains bookable", err)
	}
	after, err := f.s.Reservation(ctx, f.client, b.ID, false)
	if err != nil || after.Status != "confirmed" || len(after.Events) != 2 || *after.UnitPriceMinor != *b.UnitPriceMinor || *after.TotalPriceMinor != *b.TotalPriceMinor || after.EndsOn != b.EndsOn {
		t.Fatal("archive/edits changed booking history", err)
	}
	d, err = f.s.DepartureForEdit(ctx, admin, d.ID)
	if err != nil || d.IsActive || d.ConfirmedPlaces != 1 {
		t.Fatal("archive lost occupied places or departure", err)
	}
	if err = f.s.Transition(ctx, f.client, b.ID, "cancelled", "", "test"); err != nil {
		t.Fatal("archived booking could not be cancelled", err)
	}
	d, err = f.s.DepartureForEdit(ctx, admin, d.ID)
	if err != nil || d.ConfirmedPlaces != 0 {
		t.Fatal("archive prevented exact-once seat return", err)
	}
	var auditEvents int
	if err = f.db.QueryRow("SELECT count(*) FROM audit_events WHERE action IN ('tour.archived','departure.archived') AND actor_id=$1", admin.ID).Scan(&auditEvents); err != nil || auditEvents != 2 {
		t.Fatal("archive audit missing", err)
	}
}

// Проверяет поиск и данные каталога
func TestCatalogImageURLsAreValidatedAndStoredWithoutFetching(t *testing.T) {
	f := reservationSetup(t)
	ctx := context.Background()
	admin, err := f.s.UniversalLogin(ctx, "admin@synthetic.test", "Synthetic-password-123")
	if err != nil {
		t.Fatal(err)
	}
	p := model.Product{Title: "Synthetic image contract", Description: "Synthetic catalogue image validation", Country: "Россия", TourType: "beach", IsActive: true}
	for _, image := range []string{"http://images.synthetic.test/a.jpg", "https://other.synthetic.test/a.jpg", "https://images.synthetic.test:8443/a.jpg", "https://user:pass@images.synthetic.test/a.jpg", "//images.synthetic.test/a.jpg", "/uploads/a.jpg", "/static/../secret.jpg", "/static/%2e%2e/secret.jpg", "javascript:alert(1)"} {
		p.ImageURL = image
		var validation *service.ValidationError
		if _, err = f.s.SaveProduct(ctx, admin, p, true, "test", []string{"images.synthetic.test"}); !errors.As(err, &validation) {
			t.Fatalf("unsafe image accepted: %s (%v)", image, err)
		}
	}
	for _, image := range []string{"", "/static/images/tour-placeholder.svg", "https://images.synthetic.test/a.jpg"} {
		p.ImageURL = image
		created, err := f.s.SaveProduct(ctx, admin, p, true, "test", []string{"images.synthetic.test"})
		if err != nil {
			t.Fatal(err)
		}
		stored, err := f.s.Product(ctx, created.ID, admin, true)
		if err != nil || stored.ImageURL != image {
			t.Fatal("image_url contract was not preserved", err)
		}
	}
}
