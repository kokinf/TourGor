//go:build integration

package app

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"tourgor/internal/handler"
	"tourgor/internal/repository"
	"tourgor/internal/service"
)

// создание сотрудника использует общую политику и атомарный аудит
func TestAdministratorCreatesStaffAccounts(t *testing.T) {
	db, cfg := postgresFixture(t, false)
	s := service.New(repository.New(db), 4)
	ctx := context.Background()
	if err := s.SeedDevelopment(ctx, "development", "Synthetic-password-123"); err != nil {
		t.Fatal(err)
	}
	router, err := newRouter(db, cfg)
	if err != nil {
		t.Fatal(err)
	}
	admin := &testBrowser{t: t, router: router, origin: cfg.Auth.Origin}
	admin.login("admin@synthetic.test", "Synthetic-password-123")
	creator, err := s.UniversalLogin(ctx, "admin@synthetic.test", "Synthetic-password-123")
	if err != nil {
		t.Fatal(err)
	}
	payload := func(email, role string) string {
		data, _ := json.Marshal(map[string]string{"full_name": " Synthetic Staff ", "email": email, "password": "Created-synthetic-456", "role": role})
		return string(data)
	}
	for _, role := range []string{"manager", "admin"} {
		response := admin.request("POST", "/api/v1/admin/users", payload(" Created-"+role+"@Synthetic.Test ", role), 201)
		var account handler.AccountDTO
		if err := json.Unmarshal(response.Body.Bytes(), &account); err != nil {
			t.Fatal(err)
		}
		if account.Email != "created-"+role+"@synthetic.test" || account.FullName != "Synthetic Staff" || account.Role != role || !account.IsActive {
			t.Fatal("incorrect created account")
		}
		var fields map[string]any
		_ = json.Unmarshal(response.Body.Bytes(), &fields)
		if len(fields) != 6 || strings.Contains(response.Body.String(), "Created-synthetic") {
			t.Fatal("creation response exposes private fields")
		}
		staff := &testBrowser{t: t, router: router, origin: cfg.Auth.Origin}
		staff.login(account.Email, "Created-synthetic-456")
		staff.request("GET", "/api/v1/staff/bookings", "", 200)
		admin.request("GET", "/api/v1/me", "", 200)
		var actor, requestID, summary string
		if err := db.QueryRow(`SELECT actor_id::text,request_id,summary::text FROM audit_events WHERE action='staff.created' AND entity_id=$1`, account.ID).Scan(&actor, &requestID, &summary); err != nil {
			t.Fatal(err)
		}
		if actor != creator.ID.String() || requestID == "" || strings.Contains(summary, "password") || strings.Contains(summary, "synthetic") {
			t.Fatal("staff audit attribution or secrecy failed")
		}
		var permissions int
		if err := db.QueryRow(`SELECT count(*) FROM user_permissions WHERE user_id=$1`, account.ID).Scan(&permissions); err != nil || permissions != 0 {
			t.Fatal("creation granted document permission")
		}
		admin.request("POST", "/api/v1/admin/users", payload(account.Email, role), 409)
	}
	for _, role := range []string{"manager", "client"} {
		other := &testBrowser{t: t, router: router, origin: cfg.Auth.Origin}
		other.login(role+"@synthetic.test", "Synthetic-password-123")
		other.request("POST", "/api/v1/admin/users", payload("forbidden@synthetic.test", "admin"), 403)
	}
	guest := &testBrowser{t: t, router: router, origin: cfg.Auth.Origin}
	guest.refresh()
	guest.request("POST", "/api/v1/admin/users", payload("guest@synthetic.test", "admin"), 401)
	csrf := admin.csrf
	admin.csrf = ""
	admin.request("POST", "/api/v1/admin/users", payload("csrf@synthetic.test", "admin"), 403)
	admin.csrf = csrf
	for _, body := range []string{
		payload("invalid@synthetic.test", "client"),
		strings.Replace(payload("invalid@synthetic.test", "manager"), "Created-synthetic-456", "short", 1),
		strings.Replace(payload("invalid@synthetic.test", "manager"), " Synthetic Staff ", " ", 1),
		payload("not-an-email", "manager"),
		strings.Replace(payload("invalid@synthetic.test", "manager"), "Created-synthetic-456", strings.Repeat("я", 37), 1),
	} {
		admin.request("POST", "/api/v1/admin/users", body, 422)
	}
	admin.request("POST", "/api/v1/admin/users", strings.TrimSuffix(payload("invalid@synthetic.test", "manager"), "}")+`,"is_active":true}`, 400)
	if _, err := db.Exec(`CREATE FUNCTION fail_staff_audit() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN RAISE EXCEPTION 'synthetic audit failure'; END $$; CREATE TRIGGER synthetic_staff_failure BEFORE INSERT ON audit_events FOR EACH ROW EXECUTE FUNCTION fail_staff_audit()`); err != nil {
		t.Fatal(err)
	}
	admin.request("POST", "/api/v1/admin/users", payload("rollback@synthetic.test", "admin"), 500)
	var count int
	if err := db.QueryRow(`SELECT count(*) FROM users WHERE email_normalized='rollback@synthetic.test'`).Scan(&count); err != nil || count != 0 {
		t.Fatal("audit failure left a staff account")
	}
}
