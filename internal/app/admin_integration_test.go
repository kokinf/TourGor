//go:build integration

package app

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"sync"
	"testing"
	"tourgor/internal/maintenance"
	"tourgor/internal/repository"
	"tourgor/internal/service"
)

// Проверяет атомарность изменений
func TestStaffPasswordResetRevokesSessionsAndIsAtomic(t *testing.T) {
	db, cfg := postgresFixture(t, false)
	ctx := context.Background()
	s := service.New(repository.New(db), 4)
	if err := s.SeedDevelopment(ctx, "development", "Synthetic-password-123"); err != nil {
		t.Fatal(err)
	}
	staff, err := s.UniversalLogin(ctx, "admin@synthetic.test", "Synthetic-password-123")
	if err != nil {
		t.Fatal(err)
	}
	router, err := newRouter(db, cfg)
	if err != nil {
		t.Fatal(err)
	}
	first := &testBrowser{t: t, router: router, origin: cfg.Auth.Origin}
	second := &testBrowser{t: t, router: router, origin: cfg.Auth.Origin}
	first.login(staff.Email, "Synthetic-password-123")
	second.login(staff.Email, "Synthetic-password-123")
	reset := func(id string, password string) error {
		return maintenance.Execute(ctx, s, []string{"reset-staff-password", "-user-id", id, "-password-stdin"}, strings.NewReader(password+"\n"))
	}
	if err := reset(staff.ID.String(), "short"); err == nil {
		t.Fatal("reset bypassed password policy")
	}
	if _, err := db.Exec(`CREATE FUNCTION fail_reset_audit() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN RAISE EXCEPTION 'synthetic audit failure'; END $$;
	 CREATE TRIGGER synthetic_reset_failure BEFORE INSERT ON audit_events FOR EACH ROW EXECUTE FUNCTION fail_reset_audit()`); err != nil {
		t.Fatal(err)
	}
	if err := reset(staff.ID.String(), "Reset-synthetic-456"); err == nil {
		t.Fatal("audit failure was ignored")
	}
	first.request("GET", "/api/v1/me", "", 200)
	if _, err := s.UniversalLogin(ctx, staff.Email, "Synthetic-password-123"); err != nil {
		t.Fatal("failed reset changed password")
	}
	if _, err := db.Exec("DROP TRIGGER synthetic_reset_failure ON audit_events"); err != nil {
		t.Fatal(err)
	}
	if err := reset(staff.ID.String(), "Reset-synthetic-456"); err != nil {
		t.Fatal(err)
	}
	first.request("GET", "/api/v1/me", "", 401)
	second.request("GET", "/api/v1/me", "", 401)
	if _, err := s.UniversalLogin(ctx, staff.Email, "Synthetic-password-123"); !errors.Is(err, service.ErrUnauthenticated) {
		t.Fatal("old password accepted after reset")
	}
	first.login(staff.Email, "Reset-synthetic-456")
	var events, live int
	var actor sql.NullString
	var summary string
	if err := db.QueryRow(`SELECT count(*) FROM sessions WHERE user_id=$1 AND revoked_at IS NULL`, staff.ID).Scan(&live); err != nil || live != 1 {
		t.Fatal("CLI reset issued a session or left old sessions alive")
	}
	if err := db.QueryRow(`SELECT actor_id::text,summary::text FROM audit_events WHERE action='staff.password_reset' AND entity_id=$1`, staff.ID).Scan(&actor, &summary); err != nil || actor.Valid || strings.Contains(summary, "synthetic") || strings.Contains(summary, "hash") {
		t.Fatal("reset audit contains a fake actor or secret")
	}
	if err := db.QueryRow(`SELECT count(*) FROM audit_events WHERE action='staff.password_reset'`).Scan(&events); err != nil || events != 1 {
		t.Fatal("reset audit was not atomic")
	}
	client, err := s.UniversalLogin(ctx, "client@synthetic.test", "Synthetic-password-123")
	if err != nil {
		t.Fatal(err)
	}
	if err := reset(client.ID.String(), "Reset-synthetic-456"); !errors.Is(err, repository.ErrNotFound) {
		t.Fatal("staff reset changed a client account")
	}
	if _, err := db.Exec("UPDATE users SET is_active=false WHERE id=$1", staff.ID); err != nil {
		t.Fatal(err)
	}
	if err := reset(staff.ID.String(), "Another-synthetic-789"); !errors.Is(err, repository.ErrNotFound) {
		t.Fatal("reset bypassed disabled account")
	}
}

// Проверяет валидацию обслуживающих команд
func TestStaffCLIAndLastAdministratorAPI(t *testing.T) {
	db, cfg := postgresFixture(t, false)
	ctx := context.Background()
	s := service.New(repository.New(db), 4)
	create := func(email string) {
		t.Helper()
		if err := maintenance.Execute(ctx, s, []string{"create-staff", "-email", email, "-name", "Synthetic Staff", "-role", "admin", "-password-stdin"}, strings.NewReader("Synthetic-password-123\n")); err != nil {
			t.Fatal(err)
		}
	}
	create("first@synthetic.test")
	first, err := s.UniversalLogin(ctx, "first@synthetic.test", "Synthetic-password-123")
	if err != nil {
		t.Fatal(err)
	}
	router, err := newRouter(db, cfg)
	if err != nil {
		t.Fatal(err)
	}
	browser := &testBrowser{t: t, router: router, origin: cfg.Auth.Origin}
	browser.login("first@synthetic.test", "Synthetic-password-123")
	browser.request("GET", "/admin", "", 200)
	browser.request("DELETE", "/admin/users/"+first.ID.String(), `{}`, 410)
	browser.request("PUT", "/admin/users/"+first.ID.String(), `{"role":"client"}`, 409)
	browser.request("POST", "/admin/users", `{}`, 410)
	for _, command := range []string{"grant-documents", "revoke-documents", "grant-documents"} {
		if err = maintenance.Execute(ctx, s, []string{command, "-user-id", first.ID.String()}, strings.NewReader("")); err != nil {
			t.Fatal(err)
		}
	}
	var cliEvents, attributedToUser int
	if err = db.QueryRow(`SELECT count(*),count(actor_id) FROM audit_events WHERE entity_id=$1 AND action IN ('staff.created','permission.granted','permission.revoked')`, first.ID).Scan(&cliEvents, &attributedToUser); err != nil || cliEvents != 4 || attributedToUser != 0 {
		t.Fatalf("CLI operations were attributed to an application user: events=%d attributed=%d err=%v", cliEvents, attributedToUser, err)
	}
	create("second@synthetic.test")
	second, err := s.UniversalLogin(ctx, "second@synthetic.test", "Synthetic-password-123")
	if err != nil {
		t.Fatal(err)
	}
	manager := "manager"
	if err = s.ChangeAccount(ctx, second, first.ID, &manager, nil, "test"); err != nil {
		t.Fatal(err)
	}
	browser.request("GET", "/api/v1/me", "", 401)
	var permissions int
	if err = db.QueryRow("SELECT count(*) FROM user_permissions WHERE user_id=$1", first.ID).Scan(&permissions); err != nil || permissions != 0 {
		t.Fatal("role change retained document permission")
	}
	admin := "admin"
	if err = s.ChangeAccount(ctx, second, first.ID, &admin, nil, "test"); err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	results := make(chan error, 2)
	wg.Add(2)
	go func() { defer wg.Done(); results <- s.ChangeAccount(ctx, first, first.ID, &manager, nil, "test") }()
	go func() { defer wg.Done(); results <- s.ChangeAccount(ctx, second, second.ID, &manager, nil, "test") }()
	wg.Wait()
	close(results)
	success, conflict := 0, 0
	for err := range results {
		if err == nil {
			success++
		} else {
			var c *repository.Conflict
			if !errors.As(err, &c) || c.Code != "last_admin" {
				t.Fatal(err)
			}
			conflict++
		}
	}
	if success != 1 || conflict != 1 {
		t.Fatal("last-admin concurrency invariant")
	}
	var admins int
	if err = db.QueryRow("SELECT count(*) FROM users WHERE role='admin' AND is_active").Scan(&admins); err != nil || admins != 1 {
		t.Fatal("no active admin remains")
	}
}

// Проверяет защиту от недопустимой операции
func TestRequiredUserUpdateCannotReportSuccessWhenSkipped(t *testing.T) {
	for _, action := range []string{"password", "role"} {
		t.Run(action, func(t *testing.T) {
			f := reservationSetup(t)
			ctx := context.Background()
			_, oldToken, err := f.s.StartSession(ctx, f.client, "")
			if err != nil {
				t.Fatal(err)
			}
			if _, err = f.db.Exec(`CREATE FUNCTION skip_user_write() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN RETURN NULL; END $$; CREATE TRIGGER synthetic_skip BEFORE UPDATE ON users FOR EACH ROW EXECUTE FUNCTION skip_user_write()`); err != nil {
				t.Fatal(err)
			}
			if action == "password" {
				_, _, err = f.s.ChangePassword(ctx, f.client, "Synthetic-password-123", "Changed-synthetic-456")
			} else {
				admin, e := f.s.UniversalLogin(ctx, "admin@synthetic.test", "Synthetic-password-123")
				if e != nil {
					t.Fatal(e)
				}
				role := "manager"
				err = f.s.ChangeAccount(ctx, admin, f.client.ID, &role, nil, "test")
			}
			if err == nil {
				t.Fatal("skipped user update reported success")
			}
			if _, err = f.s.FindSession(ctx, oldToken); err != nil {
				t.Fatal("failed update revoked the original session", err)
			}
			u, err := f.s.UniversalLogin(ctx, "client@synthetic.test", "Synthetic-password-123")
			if err != nil || u.Role != "client" {
				t.Fatal("failed update changed credentials/role", err)
			}
			var sessions, events int
			if err = f.db.QueryRow(`SELECT (SELECT count(*) FROM sessions),(SELECT count(*) FROM audit_events WHERE action='user.access_changed')`).Scan(&sessions, &events); err != nil || sessions != 1 || events != 0 {
				t.Fatal("failed update committed a replacement session or audit", err)
			}
		})
	}
}

// Проверяет защиту от недопустимой операции
func TestPermissionChangeCannotSilentlySkipRequiredState(t *testing.T) {
	for _, grant := range []bool{false, true} {
		t.Run(map[bool]string{false: "revoke", true: "grant"}[grant], func(t *testing.T) {
			f := reservationSetup(t)
			ctx := context.Background()
			admin, err := f.s.UniversalLogin(ctx, "admin@synthetic.test", "Synthetic-password-123")
			if err != nil {
				t.Fatal(err)
			}
			operation := "INSERT"
			if !grant {
				operation = "DELETE"
				if err = f.s.DocumentPermission(ctx, admin.ID, true); err != nil {
					t.Fatal(err)
				}
			}
			if _, err = f.db.Exec(`CREATE FUNCTION skip_permission() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN RETURN NULL; END $$; CREATE TRIGGER synthetic_skip BEFORE ` + operation + ` ON user_permissions FOR EACH ROW EXECUTE FUNCTION skip_permission()`); err != nil {
				t.Fatal(err)
			}
			if err = f.s.DocumentPermission(ctx, admin.ID, grant); err == nil {
				t.Fatal("skipped permission mutation reported success")
			}
			if _, err = f.db.Exec("DROP TRIGGER synthetic_skip ON user_permissions"); err != nil {
				t.Fatal(err)
			}
			for _, next := range []bool{true, true, false, false} {
				if err = f.s.DocumentPermission(ctx, admin.ID, next); err != nil {
					t.Fatal("idempotent permission operation failed", err)
				}
			}
		})
	}
}

// Проверяет откат при ошибке
func TestUserChangesRollBackWhenOldSessionsCannotBeRevoked(t *testing.T) {
	for _, action := range []string{"password", "role", "reset"} {
		t.Run(action, func(t *testing.T) {
			f := reservationSetup(t)
			ctx := context.Background()
			_, token, err := f.s.StartSession(ctx, f.staff, "")
			if err != nil {
				t.Fatal(err)
			}
			if _, err = f.db.Exec(`CREATE FUNCTION skip_old_session() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN RETURN NULL; END $$; CREATE TRIGGER synthetic_skip BEFORE UPDATE ON sessions FOR EACH ROW EXECUTE FUNCTION skip_old_session()`); err != nil {
				t.Fatal(err)
			}
			switch action {
			case "password":
				_, _, err = f.s.ChangePassword(ctx, f.staff, "Synthetic-password-123", "Changed-synthetic-456")
			case "reset":
				err = f.s.ResetStaffPassword(ctx, f.staff.ID, "Changed-synthetic-456")
			case "role":
				admin, e := f.s.UniversalLogin(ctx, "admin@synthetic.test", "Synthetic-password-123")
				if e != nil {
					t.Fatal(e)
				}
				role := "client"
				err = f.s.ChangeAccount(ctx, admin, f.staff.ID, &role, nil, "test")
			}
			if err == nil {
				t.Fatal("user mutation succeeded although old session stayed active")
			}
			u, err := f.s.UniversalLogin(ctx, "manager@synthetic.test", "Synthetic-password-123")
			if err != nil || u.Role != "manager" {
				t.Fatal("failed revocation committed user change", err)
			}
			if _, err = f.s.FindSession(ctx, token); err != nil {
				t.Fatal("rollback lost the original session", err)
			}
		})
	}
}

// Проверяет откат при ошибке
func TestAdminRoleChangeRollsBackWhenDocumentPermissionCannotBeRevoked(t *testing.T) {
	f := reservationSetup(t)
	ctx := context.Background()
	admin, err := f.s.UniversalLogin(ctx, "admin@synthetic.test", "Synthetic-password-123")
	if err != nil {
		t.Fatal(err)
	}
	role := "admin"
	if err = f.s.ChangeAccount(ctx, admin, f.client.ID, &role, nil, "test"); err != nil {
		t.Fatal(err)
	}
	if err = f.s.DocumentPermission(ctx, f.client.ID, true); err != nil {
		t.Fatal(err)
	}
	if _, err = f.db.Exec(`CREATE FUNCTION skip_role_permission() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN RETURN NULL; END $$; CREATE TRIGGER synthetic_skip BEFORE DELETE ON user_permissions FOR EACH ROW EXECUTE FUNCTION skip_role_permission()`); err != nil {
		t.Fatal(err)
	}
	role = "manager"
	if err = f.s.ChangeAccount(ctx, admin, f.client.ID, &role, nil, "test"); err == nil {
		t.Fatal("role changed while privileged permission survived")
	}
	u, err := f.s.UniversalLogin(ctx, "client@synthetic.test", "Synthetic-password-123")
	if err != nil || u.Role != "admin" {
		t.Fatal("failed permission revocation committed the role", err)
	}
}
