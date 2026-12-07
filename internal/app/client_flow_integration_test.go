//go:build integration

package app

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
	"tourgor/internal/model"
	"tourgor/internal/repository"
	"tourgor/internal/service"

	"github.com/google/uuid"
)

// Проверяет сквозной клиентский сценарий заявки
func TestClientSearchQuoteSubmitConfirmCancelAPI(t *testing.T) {
	db, cfg := postgresFixture(t, false)
	ctx := context.Background()
	s := service.New(repository.New(db), 4)
	for _, r := range []string{"manager", "admin"} {
		if err := s.CreateStaff(ctx, r+"@synthetic.test", "Synthetic Staff", "Synthetic-password-123", r); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.RegisterClient(ctx, "client@synthetic.test", "Synthetic Client", "Synthetic-password-123"); err != nil {
		t.Fatal(err)
	}
	admin, err := s.UniversalLogin(ctx, "admin@synthetic.test", "Synthetic-password-123")
	if err != nil {
		t.Fatal(err)
	}
	client, err := s.UniversalLogin(ctx, "client@synthetic.test", "Synthetic-password-123")
	if err != nil {
		t.Fatal(err)
	}
	p, err := s.SaveProduct(ctx, admin, model.Product{Title: "Synthetic trip", Description: "Synthetic description", Country: "Россия", TourType: "excursion", IsActive: true}, true, "test", nil)
	if err != nil {
		t.Fatal(err)
	}
	date := time.Now().AddDate(0, 0, 10).Format("2006-01-02")
	d, err := s.SaveDeparture(ctx, admin, model.Departure{TourID: p.ID, StartsOn: date, EndsOn: date, Capacity: 2, UnitPriceMinor: 23456789, IsActive: true}, true, "test")
	if err != nil {
		t.Fatal(err)
	}
	person, err := s.SavePerson(ctx, client, model.Person{FullName: "Synthetic Person", BirthDate: "2000-01-01", Citizenship: "Россия"}, true)
	if err != nil {
		t.Fatal(err)
	}
	router, err := newRouter(db, cfg)
	if err != nil {
		t.Fatal(err)
	}
	b := &testBrowser{t: t, router: router, origin: cfg.Auth.Origin}
	result := b.request("GET", "/api/v1/tours?q=Synthetic&type=excursion&date_from="+date+"&date_to="+date+"&max_price_minor=20000000&travelers=1", "", 200)
	var items model.List[model.Product]
	if err = json.Unmarshal(result.Body.Bytes(), &items); err != nil || len(items.Items) != 0 {
		t.Fatal("narrow price")
	}
	result = b.request("GET", "/api/v1/tours?q=Synthetic&type=excursion&date_from="+date+"&date_to="+date+"&max_price_minor=30000000&travelers=1", "", 200)
	if err = json.Unmarshal(result.Body.Bytes(), &items); err != nil || len(items.Items) != 1 || items.Items[0].MinPriceMinor != 23456789 {
		t.Fatal("widened price must restore matching result")
	}
	b.request("GET", "/tours", "", 200)
	b.request("GET", "/tour/"+p.ID.String(), "", 200)
	b.login("client@synthetic.test", "Synthetic-password-123")
	selection := model.BookingSelection{DepartureID: d.ID, Adults: 1, PassengerIDs: []uuid.UUID{person.ID}}
	raw, _ := json.Marshal(selection)
	result = b.request("POST", "/api/v1/booking-quotes", string(raw), 201)
	var quote model.Quote
	if err = json.Unmarshal(result.Body.Bytes(), &quote); err != nil {
		t.Fatal(err)
	}
	input := repository.ReservationInput{BookingSelection: selection, QuoteID: quote.ID, Accepted: true}
	raw, _ = json.Marshal(input)
	key := uuid.NewString()
	submit := func(path string, want int) model.Reservation {
		req := httptest.NewRequest("POST", path, strings.NewReader(string(raw)))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Accept", "application/json")
		req.Header.Set("Origin", cfg.Auth.Origin)
		req.Header.Set("X-CSRF-Token", b.csrf)
		req.Header.Set("Idempotency-Key", key)
		req.AddCookie(b.cookie)
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		if rec.Code != want {
			t.Fatalf("submit %d: %s", rec.Code, rec.Body.String())
		}
		var booking model.Reservation
		if err = json.Unmarshal(rec.Body.Bytes(), &booking); err != nil {
			t.Fatal(err)
		}
		return booking
	}
	validRequest := append([]byte(nil), raw...)
	for _, field := range []string{"user_id", "price", "total", "status"} {
		var forged map[string]any
		if err = json.Unmarshal(validRequest, &forged); err != nil {
			t.Fatal(err)
		}
		forged[field] = "synthetic-untrusted-value"
		raw, err = json.Marshal(forged)
		if err != nil {
			t.Fatal(err)
		}
		submit("/api/v1/bookings", 400)
	}
	raw = validRequest
	booking := submit("/api/v1/bookings", 201)
	again := submit("/booking", 200)
	if again.ID != booking.ID {
		t.Fatal("legacy create bypasses idempotency")
	}
	staff := &testBrowser{t: t, router: router, origin: cfg.Auth.Origin}
	editor := &testBrowser{t: t, router: router, origin: cfg.Auth.Origin}
	editor.login("admin@synthetic.test", "Synthetic-password-123")
	updated := editor.request("PATCH", "/api/v1/admin/departures/"+d.ID.String(), `{"capacity":3}`, 200)
	var changed model.Departure
	if err = json.Unmarshal(updated.Body.Bytes(), &changed); err != nil || changed.Capacity != 3 || changed.UnitPriceMinor != d.UnitPriceMinor || changed.StartsOn != d.StartsOn {
		t.Fatal("partial departure patch lost absent fields")
	}
	editor.request("PATCH", "/api/v1/admin/departures/"+d.ID.String(), `{"confirmed_places":99}`, 400)
	editor.request("PATCH", "/api/v1/admin/departures/"+d.ID.String(), `{"version":1,"capacity":4}`, 409)
	staff.login("manager@synthetic.test", "Synthetic-password-123")
	queue := staff.request("GET", "/api/v1/staff/bookings", "", 200)
	var staffItems model.List[model.Reservation]
	if err = json.Unmarshal(queue.Body.Bytes(), &staffItems); err != nil || len(staffItems.Items) != 1 || staffItems.Items[0].ClientName != client.FullName {
		t.Fatal("staff queue omits client name")
	}
	own := b.request("GET", "/api/v1/bookings", "", 200)
	if strings.Contains(own.Body.String(), `"client_name"`) {
		t.Fatal("staff field leaked into client list")
	}

	for _, field := range []string{"user_id", "departure_id", "unit_price_minor", "total_price_minor", "passenger_ids", "starts_on", "status"} {
		staff.request("POST", "/api/v1/staff/bookings/"+booking.ID.String()+"/confirm", `{"`+field+`":"synthetic-untrusted-value"}`, 400)
	}
	unchanged, err := s.Reservation(ctx, client, booking.ID, false)
	if err != nil || unchanged.Status != "pending" || len(unchanged.Events) != 1 {
		t.Fatal("rejected status payload changed booking")
	}
	staff.request("POST", "/api/v1/staff/bookings/"+booking.ID.String()+"/confirm", `{}`, 200)
	b.request("GET", "/api/v1/bookings/"+booking.ID.String(), "", 200)
	b.request("POST", "/profile/booking/cancel", `{"booking_id":"`+booking.ID.String()+`"}`, 200)
	var places int
	if err = db.QueryRow("SELECT confirmed_places FROM tour_departures WHERE id=$1", d.ID).Scan(&places); err != nil || places != 0 {
		t.Fatal("legacy cancellation bypasses place accounting")
	}
}

// дата карточки и минимальная цена берутся из подходящих выездов
func TestCatalogNextDepartureMatchesAllFilters(t *testing.T) {
	db, cfg := postgresFixture(t, false)
	ctx := context.Background()
	s := service.New(repository.New(db), 4)
	if err := s.SeedDevelopment(ctx, "development", "Synthetic-password-123"); err != nil {
		t.Fatal(err)
	}
	admin, err := s.UniversalLogin(ctx, "admin@synthetic.test", "Synthetic-password-123")
	if err != nil {
		t.Fatal(err)
	}
	p, err := s.SaveProduct(ctx, admin, model.Product{Title: "Nearest departure test", Description: "Synthetic catalogue date selection", Country: "Россия", TourType: "excursion", IsActive: true}, true, "test", nil)
	if err != nil {
		t.Fatal(err)
	}
	today, err := time.Parse("2006-01-02", s.Today())
	if err != nil {
		t.Fatal(err)
	}
	day := func(n int) string { return today.AddDate(0, 0, n).Format("2006-01-02") }
	for _, d := range []struct {
		start, end, capacity int
		price                int64
		active               bool
	}{
		{1, 1, 5, 1500, true},  // Before date_from
		{2, 2, 5, 900, true},   // Below min_price
		{2, 2, 5, 6000, true},  // Above max_price
		{2, 2, 1, 2000, true},  // Too few places for the group
		{3, 3, 5, 3000, false}, // Inactive departure
		{4, 12, 5, 3000, true}, // Ends after date_to
		{5, 6, 5, 4000, true},  // Nearest matching date, not the cheapest
		{7, 7, 5, 1500, true},  // Cheapest matching price, later date
	} {
		_, err = s.SaveDeparture(ctx, admin, model.Departure{TourID: p.ID, StartsOn: day(d.start), EndsOn: day(d.end), Capacity: d.capacity, UnitPriceMinor: d.price, IsActive: d.active}, true, "test")
		if err != nil {
			t.Fatal(err)
		}
	}
	router, err := newRouter(db, cfg)
	if err != nil {
		t.Fatal(err)
	}
	b := &testBrowser{t: t, router: router, origin: cfg.Auth.Origin}
	response := b.request("GET", "/api/v1/tours?q=Nearest&type=excursion&date_from="+day(2)+"&date_to="+day(8)+"&min_price_minor=1000&max_price_minor=5000&travelers=2&sort=departure_asc", "", 200)
	var result struct {
		Items []struct {
			ID              string  `json:"id"`
			NextDepartureOn *string `json:"next_departure_on"`
			MinPriceMinor   int64   `json:"min_price_minor"`
		}
	}
	if err = json.Unmarshal(response.Body.Bytes(), &result); err != nil {
		t.Fatal(err)
	}
	if len(result.Items) != 1 || result.Items[0].NextDepartureOn == nil || *result.Items[0].NextDepartureOn != day(5) || result.Items[0].MinPriceMinor != 1500 {
		t.Fatal("nearest matching departure and price must use all filters independently")
	}
	detail := b.request("GET", "/api/v1/tours/"+p.ID.String(), "", 200)
	var product struct {
		NextDepartureOn *string `json:"next_departure_on"`
	}
	if err = json.Unmarshal(detail.Body.Bytes(), &product); err != nil || product.NextDepartureOn == nil || *product.NextDepartureOn != day(1) {
		t.Fatal("tour detail must expose its nearest active future departure")
	}
	b.login("admin@synthetic.test", "Synthetic-password-123")
	b.request("PATCH", "/api/v1/admin/tours/"+p.ID.String(), `{"next_departure_on":"2030-01-01"}`, 400)
	staff := b.request("GET", "/api/v1/staff/tours?q=Nearest&max_price_minor=500", "", 200)
	if err = json.Unmarshal(staff.Body.Bytes(), &result); err != nil || len(result.Items) != 1 || result.Items[0].NextDepartureOn != nil || result.Items[0].MinPriceMinor != 0 {
		t.Fatal("staff catalogue without a matching departure must not invent a date or price")
	}
}
