package handler

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
	"time"
	"tourgor/internal/model"
)

// Проверяет состав публичных представлений
func TestPublicDTOsDoNotContainPersistenceTypes(t *testing.T) {
	for _, value := range []any{ProductDTO{}, DepartureDTO{}, PassengerDTO{}, BookingSelectionDTO{}, ReservationRequest{}, QuoteDTO{}, BookingDTO{}, BookingEventDTO{}, AccountDTO{}, AuditDTO{}, DocumentDTO{}, PaginationDTO{}, ListDTO[ProductDTO]{}, UserResponse{}} {
		t.Run(reflect.TypeOf(value).Name(), func(t *testing.T) {
			visited := map[reflect.Type]bool{}
			var check func(reflect.Type)
			check = func(typ reflect.Type) {
				if visited[typ] {
					return
				}
				visited[typ] = true
				if strings.HasPrefix(typ.PkgPath(), "tourgor/internal/model") || strings.HasPrefix(typ.PkgPath(), "tourgor/internal/repository") {
					t.Errorf("public DTO depends on persistence type %s", typ)
					return
				}
				switch typ.Kind() {
				case reflect.Pointer, reflect.Slice, reflect.Array:
					check(typ.Elem())
				case reflect.Struct:
					for i := 0; i < typ.NumField(); i++ {
						field := typ.Field(i)
						if field.IsExported() {
							check(field.Type)
						}
					}
				}
			}
			check(reflect.TypeOf(value))
		})
	}
}

// Проверяет состав публичных представлений
func TestPublicDTOPrivacyAndEmptyCollections(t *testing.T) {
	phone := "synthetic-phone-marker"
	internal := model.Reservation{IsLegacy: true, ClientName: "synthetic-contact-marker", ClientEmail: "synthetic-email-marker", ClientPhone: &phone}
	client, err := json.Marshal(PublicBooking(internal, false))
	if err != nil {
		t.Fatal(err)
	}
	var booking map[string]any
	if err = json.Unmarshal(client, &booking); err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"client_name", "client_email", "client_phone"} {
		if _, exists := booking[key]; exists {
			t.Errorf("client booking exposes %s", key)
		}
	}
	for _, key := range []string{"unit_price_minor", "total_price_minor", "currency", "departure_id"} {
		if booking[key] != nil {
			t.Errorf("legacy %s must remain null", key)
		}
	}
	for _, key := range []string{"passengers", "events"} {
		if items, ok := booking[key].([]any); !ok || len(items) != 0 {
			t.Errorf("%s must be an empty array, got %v", key, booking[key])
		}
	}
	staff := PublicBooking(internal, true)
	if staff.ClientName != internal.ClientName || staff.ClientEmail != internal.ClientEmail || staff.ClientPhone == nil || *staff.ClientPhone != phone {
		t.Fatal("staff contact details lost")
	}
	document, err := json.Marshal(PublicDocument(model.PrivateDocument{StorageKey: "synthetic-private-path-marker"}))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(document), "synthetic-private-path-marker") || strings.Contains(string(document), "storage") {
		t.Fatal("private storage metadata exposed")
	}
	list, err := json.Marshal(publicList(model.List[model.Product]{}, PublicProduct))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(list), `"items":[]`) {
		t.Fatal("empty list must not be null")
	}
	product := PublicProduct(model.Product{})
	if product.Included == nil || product.Excluded == nil {
		t.Fatal("product collections must not be null")
	}
}

// Проверяет состав публичных представлений
func TestPublicDTOTimestampsAreUTC(t *testing.T) {
	local := time.Date(2026, 12, 4, 15, 0, 0, 123000000, time.FixedZone("synthetic-msk", 3*60*60))
	booking := PublicBooking(model.Reservation{CreatedAt: local, Events: []model.BookingEvent{{CreatedAt: local}}}, false)
	for name, value := range map[string]time.Time{"quote": PublicQuote(model.Quote{ExpiresAt: local}).ExpiresAt, "booking": booking.CreatedAt, "event": booking.Events[0].CreatedAt, "audit": PublicAudit(model.Audit{CreatedAt: local}).CreatedAt, "document": PublicDocument(model.PrivateDocument{UploadedAt: local}).UploadedAt} {
		if !value.Equal(local) || value.Location() != time.UTC {
			t.Errorf("%s changed the instant or retained a non-UTC location: %s", name, value)
		}
		encoded, err := json.Marshal(value)
		if err != nil || !strings.HasSuffix(string(encoded), `Z"`) {
			t.Errorf("%s is not RFC3339 UTC: %s (%v)", name, encoded, err)
		}
	}
}
