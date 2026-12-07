package main

import (
	"strings"
	"testing"

	"tourgor/internal/model"

	"github.com/google/uuid"
)

// Проверяет отклонение недопустимых данных
func TestSmokeRejectsInvalidModesBeforeContactingRuntime(t *testing.T) {
	t.Setenv("SMOKE_BASE_URL", "http://127.0.0.1:1")
	t.Setenv("SMOKE_PASSWORD", "Synthetic-password-123")
	for _, item := range []struct{ restart, document, booking, hash, want string }{
		{restart: "production-app", want: "restart is restricted"},
		{booking: uuid.NewString(), want: "requires document ID"},
		{document: uuid.NewString(), hash: "synthetic", want: "requires document ID"},
	} {
		t.Setenv("SMOKE_RESTART_CONTAINER", item.restart)
		t.Setenv("SMOKE_DOCUMENT_ID", item.document)
		t.Setenv("SMOKE_BOOKING_ID", item.booking)
		t.Setenv("SMOKE_BOOKING_SHA256", item.hash)
		if err := run(); err == nil || !strings.Contains(err.Error(), item.want) {
			t.Fatalf("invalid smoke mode was not rejected before HTTP: %v", err)
		}
	}
}

// Проверяет отказ при недопустимых условиях
func TestSmokeRefusesRemoteCredentialDestinations(t *testing.T) {
	for _, base := range []string{"", "https://example.org", "http://example.org", "http://localhost@evil.test", "http://localhost/path", "http://localhost?token=secret", "http://localhost#fragment"} {
		if _, err := newSmokeSession(base, ""); err == nil {
			t.Errorf("unsafe smoke destination accepted: %s", base)
		}
	}
	if _, err := newSmokeSession("http://127.0.0.1:18087", ""); err != nil {
		t.Fatal(err)
	}
}

// Проверяет проверку режима сквозного сценария
func TestSmokeHistoryRequiresDistinctRealTransitions(t *testing.T) {
	price, currency := int64(100), "RUB"
	b := model.Reservation{ID: uuid.New(), Status: "cancelled", UnitPriceMinor: &price, TotalPriceMinor: &price, Currency: &currency, Passengers: []model.Person{{ID: uuid.New()}}}
	for _, status := range []string{"pending", "confirmed", "cancelled"} {
		b.Events = append(b.Events, model.BookingEvent{ID: uuid.New(), ActorID: uuid.New(), ToStatus: status})
	}
	if err := bookingHistory(b); err != nil {
		t.Fatal(err)
	}
	b.Events[2].ID = b.Events[1].ID
	if err := bookingHistory(b); err == nil {
		t.Fatal("duplicate history accepted")
	}
	b.Events[2].ID = uuid.New()
	b.Events[1].ToStatus = "pending"
	if err := bookingHistory(b); err == nil {
		t.Fatal("missing confirmation accepted")
	}
}
