package app

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"tourgor/internal/handler"

	"gopkg.in/yaml.v3"
)

// Проверяет соответствие схемы API исходникам
func TestOpenAPIResponseDTOProperties(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join("..", "..", "docs", "openapi.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	var doc map[string]any
	if err = yaml.Unmarshal(raw, &doc); err != nil {
		t.Fatal(err)
	}
	schemas := doc["components"].(map[string]any)["schemas"].(map[string]any)
	for name, value := range map[string]any{"Product": handler.ProductDTO{}, "Departure": handler.DepartureDTO{}, "Passenger": handler.PassengerDTO{}, "Quote": handler.QuoteDTO{}, "Booking": handler.BookingDTO{}, "BookingEvent": handler.BookingEventDTO{}, "Document": handler.DocumentDTO{}, "Account": handler.AccountDTO{}, "Audit": handler.AuditDTO{}, "User": handler.UserResponse{}} {
		t.Run(name, func(t *testing.T) {
			data, err := json.Marshal(value)
			if err != nil {
				t.Fatal(err)
			}
			var fields map[string]any
			_ = json.Unmarshal(data, &fields)
			schema := schemas[name].(map[string]any)
			properties := schema["properties"].(map[string]any)
			for field := range fields {
				if _, exists := properties[field]; !exists {
					t.Errorf("response property not documented: %s", field)
				}
			}
			for _, required := range schema["required"].([]any) {
				if _, exists := fields[required.(string)]; !exists {
					t.Errorf("required property absent in DTO: %s", required)
				}
			}
		})
	}
}
