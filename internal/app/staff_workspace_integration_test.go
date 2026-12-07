//go:build integration

package app

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"
	"tourgor/internal/handler"
	"tourgor/internal/model"
	"tourgor/internal/repository"
	"tourgor/internal/service"
)

func TestStaffWorkspaceAndClientEditing(t *testing.T) {
	db, cfg := postgresFixture(t, false)
	s := service.New(repository.New(db), 4)
	if err := s.SeedDevelopment(context.Background(), "development", "Synthetic-password-123"); err != nil {
		t.Fatal(err)
	}
	router, err := newRouter(db, cfg)
	if err != nil {
		t.Fatal(err)
	}
	browsers := map[string]*testBrowser{}
	accounts := map[string]handler.UserResponse{}
	for _, role := range []string{"client", "manager", "admin"} {
		b := &testBrowser{t: t, router: router, origin: cfg.Auth.Origin}
		b.login(role+"@synthetic.test", "Synthetic-password-123")
		browsers[role] = b
		var accountsValue handler.UserResponse
		if err := json.Unmarshal(b.request("GET", "/api/v1/me", "", 200).Body.Bytes(), &accountsValue); err != nil {
			t.Fatal(err)
		}
		accounts[role] = accountsValue
		if role == "client" {
			b.request("GET", "/tours", "", 200)
			continue
		}
		for _, path := range []string{"/", "/tours", "/auth", "/tour/" + accounts[role].ID.String()} {
			response := b.request("GET", path, "", 303)
			if response.Header().Get("Location") != "/manager" {
				t.Fatal("staff returned to public catalogue", path)
			}
		}
		profile := b.request("GET", "/profile", "", 200).Body.String()
		if strings.Contains(profile, `href="/tours"`) || strings.Contains(profile, `href="/"`) {
			t.Fatal("staff profile contains public catalogue navigation")
		}
	}
	manager, client := browsers["manager"], browsers["client"]
	manager.request("GET", "/manager/tours", "", 200)
	manager.request("GET", "/manager/clients", "", 200)
	var clients model.List[handler.AccountDTO]
	if err := json.Unmarshal(manager.request("GET", "/api/v1/staff/clients", "", 200).Body.Bytes(), &clients); err != nil {
		t.Fatal(err)
	}
	if len(clients.Items) != 1 || clients.Pagination.Total != 1 || clients.Items[0].Role != "client" {
		t.Fatal("client list exposes staff accounts", clients)
	}
	var search model.List[handler.AccountDTO]
	if err := json.Unmarshal(manager.request("GET", "/api/v1/staff/clients?q=admin", "", 200).Body.Bytes(), &search); err != nil || search.Pagination.Total != 0 {
		t.Fatal("client search exposes staff", err)
	}
	clientPath := "/api/v1/staff/clients/" + accounts["client"].ID.String()
	manager.request("PATCH", clientPath, `{"full_name":" Updated Client ","phone":" +7 900 000-00-00 "}`, 204)
	var name, phone, role string
	if err := db.QueryRow(`SELECT full_name,phone,role FROM users WHERE id=$1`, accounts["client"].ID).Scan(&name, &phone, &role); err != nil || name != "Updated Client" || phone != "+7 900 000-00-00" || role != "client" {
		t.Fatal("client profile update failed", err)
	}
	manager.request("PATCH", clientPath, `{"phone":""}`, 204)
	manager.request("PATCH", clientPath, `{"full_name":""}`, 422)
	manager.request("PATCH", clientPath, `{"role":"admin"}`, 400)
	manager.request("PATCH", clientPath, `{"email":"changed@synthetic.test"}`, 400)
	manager.request("PATCH", clientPath, `{"password":"Changed-password-123"}`, 400)
	for _, role := range []string{"manager", "admin"} {
		manager.request("PATCH", "/api/v1/staff/clients/"+accounts[role].ID.String(), `{"is_active":false}`, 404)
	}
	client.request("GET", "/api/v1/staff/clients", "", 403)
	client.request("PATCH", clientPath, `{"is_active":false}`, 403)
	manager.request("GET", "/api/v1/admin/users", "", 403)
	manager.request("POST", "/api/v1/admin/users", `{}`, 403)
	manager.request("GET", "/api/v1/admin/audit", "", 403)
	csrf := manager.csrf
	manager.csrf = ""
	manager.request("PATCH", clientPath, `{"is_active":false}`, 403)
	manager.csrf = csrf

	manager.request("PATCH", clientPath, `{"is_active":false}`, 204)
	client.request("GET", "/api/v1/me", "", 401)
	manager.request("PATCH", clientPath, `{"is_active":true}`, 204)
	client.login("client@synthetic.test", "Synthetic-password-123")
	if _, err := db.Exec(`CREATE FUNCTION fail_client_audit() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN IF NEW.action='client.updated' THEN RAISE EXCEPTION 'synthetic audit failure'; END IF; RETURN NEW; END $$; CREATE TRIGGER synthetic_client_failure BEFORE INSERT ON audit_events FOR EACH ROW EXECUTE FUNCTION fail_client_audit()`); err != nil {
		t.Fatal(err)
	}
	manager.request("PATCH", clientPath, `{"full_name":"Must Roll Back","is_active":false}`, 500)
	client.request("GET", "/api/v1/me", "", 200)
	if err := db.QueryRow(`SELECT full_name FROM users WHERE id=$1`, accounts["client"].ID).Scan(&name); err != nil || name != "Updated Client" {
		t.Fatal("failed audit changed client", err)
	}
	if _, err := db.Exec("DROP TRIGGER synthetic_client_failure ON audit_events"); err != nil {
		t.Fatal(err)
	}

	var product handler.ProductDTO
	response := manager.request("POST", "/api/v1/staff/tours", `{"title":"Manager trip","description":"Synthetic manager trip","country":"Россия","tour_type":"excursion","is_active":true}`, 201)
	if err := json.Unmarshal(response.Body.Bytes(), &product); err != nil {
		t.Fatal(err)
	}
	manager.request("PATCH", "/api/v1/staff/tours/"+product.ID.String(), `{"title":"Updated manager trip"}`, 200)
	date := time.Now().AddDate(0, 0, 30).Format("2006-01-02")
	var departure handler.DepartureDTO
	response = manager.request("POST", "/api/v1/staff/departures", fmt.Sprintf(`{"tour_id":%q,"starts_on":%q,"ends_on":%q,"capacity":2,"unit_price_minor":1990000,"is_active":true}`, product.ID, date, date), 201)
	if err := json.Unmarshal(response.Body.Bytes(), &departure); err != nil {
		t.Fatal(err)
	}
	manager.request("PATCH", "/api/v1/staff/departures/"+departure.ID.String(), fmt.Sprintf(`{"capacity":3,"unit_price_minor":2000000,"version":%d}`, departure.Version), 200)
	client.request("POST", "/api/v1/staff/tours", `{}`, 403)
	client.request("PATCH", "/api/v1/staff/tours/"+product.ID.String(), `{}`, 403)
	client.request("POST", "/api/v1/staff/departures", `{}`, 403)
	client.request("PATCH", "/api/v1/staff/departures/"+departure.ID.String(), `{}`, 403)
}
