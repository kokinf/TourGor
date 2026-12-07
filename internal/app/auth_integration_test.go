//go:build integration

package app

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"tourgor/internal/config"
	"tourgor/internal/repository"
	"tourgor/internal/service"
	"tourgor/migrations"

	"github.com/google/uuid"
	"github.com/lib/pq"
)

// Проверяет защиту от недопустимой операции
func TestSessionRevocationCannotSilentlyLeaveTheTokenActive(t *testing.T) {
	for _, rotate := range []bool{false, true} {
		t.Run(map[bool]string{false: "logout", true: "login rotation"}[rotate], func(t *testing.T) {
			f := reservationSetup(t)
			ctx := context.Background()
			_, token, err := f.s.StartSession(ctx, f.client, "")
			if err != nil {
				t.Fatal(err)
			}
			if _, err = f.db.Exec(`CREATE FUNCTION skip_revocation() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN RETURN NULL; END $$; CREATE TRIGGER synthetic_skip BEFORE UPDATE ON sessions FOR EACH ROW EXECUTE FUNCTION skip_revocation()`); err != nil {
				t.Fatal(err)
			}
			if rotate {
				_, _, err = f.s.StartSession(ctx, f.client, token)
			} else {
				err = f.s.RevokeSession(ctx, token)
			}
			if err == nil {
				t.Fatal("session remained active but revocation reported success")
			}
			var sessions int
			if err = f.db.QueryRow("SELECT count(*) FROM sessions").Scan(&sessions); err != nil || sessions != 1 {
				t.Fatal("failed rotation created a second session", err)
			}
			if _, err = f.db.Exec("DROP TRIGGER synthetic_skip ON sessions"); err != nil {
				t.Fatal(err)
			}
			for range 2 {
				if err = f.s.RevokeSession(ctx, token); err != nil {
					t.Fatal("repeated revoke failed", err)
				}
			}
			if err = repository.New(f.db).Session.Revoke(ctx, make([]byte, 32), time.Now()); err != nil {
				t.Fatal("unknown token revocation failed", err)
			}
		})
	}
}

// Создаёт изолированную схему PostgreSQL для теста
func postgresFixture(t *testing.T, legacy bool) (*sql.DB, *config.Config) {
	t.Helper()
	dsn := os.Getenv("TOURGOR_TEST_DATABASE_URL")
	if dsn == "" {
		t.Fatal("integration requires an isolated TOURGOR_TEST_DATABASE_URL")
	}
	admin, err := sql.Open("postgres", dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = admin.Close() })
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	if _, err = admin.ExecContext(ctx, `CREATE EXTENSION IF NOT EXISTS "uuid-ossp" WITH SCHEMA public`); err != nil {
		t.Fatal(err)
	}
	schema := "tourgor_test_" + strings.ReplaceAll(uuid.NewString(), "-", "")
	if _, err = admin.ExecContext(ctx, "CREATE SCHEMA "+pq.QuoteIdentifier(schema)); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if _, err := admin.Exec("DROP SCHEMA " + pq.QuoteIdentifier(schema) + " CASCADE"); err != nil {
			t.Error(err)
		}
	})
	u, err := url.Parse(dsn)
	if err != nil {
		t.Fatal(err)
	}
	query := u.Query()
	query.Set("search_path", schema+",public")
	u.RawQuery = query.Encode()
	db, err := sql.Open("postgres", u.String())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	if legacy {
		initial, err := os.ReadFile(filepath.Join("..", "..", "migrations", "000001_init.up.sql"))
		if err != nil {
			t.Fatal(err)
		}
		if _, err = db.ExecContext(ctx, string(initial)); err != nil {
			t.Fatal(err)
		}
	} else if err = migrations.Apply(ctx, db, false); err != nil {
		t.Fatal(err)
	}
	t.Setenv("DB_PASSWORD", "synthetic-test-secret")
	cfg, err := config.Load(filepath.Join("..", "..", "configs", "config.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	cfg.Auth.BcryptCost = 4
	return db, cfg
}

type testBrowser struct {
	t      *testing.T
	router http.Handler
	cookie *http.Cookie
	csrf   string
	origin string
}

// Выполняет запрос с текущими заголовками и сессией
func (b *testBrowser) request(method, path, body string, want int) *httptest.ResponseRecorder {
	b.t.Helper()
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	req.Header.Set("Origin", b.origin)
	if b.cookie != nil {
		req.AddCookie(b.cookie)
	}
	if b.csrf != "" {
		req.Header.Set("X-CSRF-Token", b.csrf)
	}
	rec := httptest.NewRecorder()
	b.router.ServeHTTP(rec, req)
	if rec.Code != want {
		b.t.Fatalf("%s %s: got %d want %d", method, path, rec.Code, want)
	}
	for _, cookie := range rec.Result().Cookies() {
		if strings.Contains(cookie.Name, "tourgor_session") {
			b.cookie = cookie
		}
	}
	return rec
}

// Обновляет токен защиты тестового браузера
func (b *testBrowser) refresh() {
	b.t.Helper()
	rec := b.request("GET", "/api/v1/csrf", "", 200)
	var data struct {
		Token string `json:"csrf_token"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &data); err != nil || len(data.Token) != 43 {
		b.t.Fatal("CSRF token contract failed")
	}
	b.csrf = data.Token
}

// Выполняет вход и обновляет токен защиты
func (b *testBrowser) login(email, password string) {
	b.t.Helper()
	b.refresh()
	data, _ := json.Marshal(map[string]string{"email": email, "password": password})
	b.request("POST", "/api/v1/auth/login", string(data), 200)
	b.refresh()
}

// Проверяет правила и смену пароля
func TestAuthPostgresSessionsCSRFLogoutAndPassword(t *testing.T) {
	db, cfg := postgresFixture(t, false)
	ctx := context.Background()
	router, err := newRouter(db, cfg)
	if err != nil {
		t.Fatal(err)
	}
	b := &testBrowser{t: t, router: router, origin: cfg.Auth.Origin}
	b.request("GET", "/api/v1/me", "", 401)
	b.request("POST", "/api/v1/me/password", `{}`, 401)
	b.cookie = &http.Cookie{Name: "user_session", Value: "11111111-1111-4111-8111-111111111111"}
	b.request("GET", "/api/v1/me", "", 401)
	b.cookie = &http.Cookie{Name: "tourgor_session", Value: "11111111-1111-4111-8111-111111111111"}
	b.request("GET", "/api/v1/me", "", 401)
	b.cookie = nil
	b.refresh()
	anonymous := *b.cookie
	const password = "synthetic-password-123"
	registration := `{"full_name":"Синтетический клиент","email":"  Client@Example.test  ","password":"` + password + `"}`
	b.request("POST", "/api/v1/auth/register", registration, 201)
	b.request("POST", "/api/v1/auth/register", registration, 409)
	b.request("POST", "/api/v1/auth/register", `{"full_name":"Test User","email":"x@example.test","password":"`+password+`","role":"admin"}`, 400)
	b.csrf = ""
	b.request("POST", "/auth/login", `{}`, 403)
	b.refresh()
	b.origin = "https://evil.test"
	b.request("POST", "/auth/login", `{}`, 403)
	b.origin = cfg.Auth.Origin
	b.login("CLIENT@example.test", password)
	if b.cookie.Value == anonymous.Value || b.cookie.Name != "tourgor_session" {
		t.Fatal("login did not rotate anonymous session")
	}
	var revoked bool
	oldHash := sha256.Sum256([]byte(anonymous.Value))
	if err := db.QueryRowContext(ctx, "SELECT revoked_at IS NOT NULL FROM sessions WHERE token_hash=$1", oldHash[:]).Scan(&revoked); err != nil || !revoked {
		t.Fatal("anonymous session not revoked")
	}
	me := b.request("GET", "/api/v1/me", "", 200)
	if strings.Contains(me.Body.String(), "hash") || strings.Contains(me.Body.String(), "csrf") {
		t.Fatal("unsafe profile DTO")
	}
	var user struct {
		ID uuid.UUID `json:"id"`
	}
	if err := json.Unmarshal(me.Body.Bytes(), &user); err != nil {
		t.Fatal(err)
	}
	b.request("GET", "/admin/users", "", 403)
	var expiry time.Duration
	var created, expires time.Time
	hash := sha256.Sum256([]byte(b.cookie.Value))
	if err := db.QueryRowContext(ctx, "SELECT created_at,expires_at FROM sessions WHERE token_hash=$1", hash[:]).Scan(&created, &expires); err != nil {
		t.Fatal(err)
	}
	expiry = expires.Sub(created)
	if expiry != 24*time.Hour {
		t.Fatal("session lifetime changed")
	}
	restarted, err := newRouter(db, cfg)
	if err != nil {
		t.Fatal(err)
	}
	b.router = restarted
	b.request("GET", "/api/v1/me", "", 200)
	b.request("GET", "/logout", "", 404)
	b.request("GET", "/api/v1/me", "", 200)
	other := &testBrowser{t: t, router: router, origin: cfg.Auth.Origin}
	other.login("client@example.test", password)
	otherCookie := *other.cookie
	currentCookie := *b.cookie
	oldCSRF := b.csrf
	b.request("POST", "/api/v1/me/password", `{"current_password":"wrong-password","new_password":"changed-password-456"}`, 422)
	b.request("GET", "/api/v1/me", "", 200)
	b.request("POST", "/api/v1/me/password", `{"current_password":"`+password+`","new_password":"changed-password-456"}`, 200)
	if b.cookie.Value == currentCookie.Value {
		t.Fatal("password change did not rotate cookie")
	}
	b.refresh()
	if b.csrf == oldCSRF {
		t.Fatal("password change did not rotate CSRF")
	}
	for _, cookie := range []*http.Cookie{&currentCookie, &otherCookie} {
		guest := &testBrowser{t: t, router: router, origin: cfg.Auth.Origin, cookie: cookie}
		guest.request("GET", "/api/v1/me", "", 401)
	}
	other.refresh()
	other.request("POST", "/api/v1/auth/login", `{"email":"client@example.test","password":"`+password+`"}`, 401)
	other.login("client@example.test", "changed-password-456")
	other.csrf = oldCSRF
	other.request("POST", "/api/v1/auth/logout", "{}", 403)
	other.refresh()
	logoutCookie := *other.cookie
	other.request("POST", "/api/v1/auth/logout", "{}", 204)
	if other.cookie.MaxAge != -1 {
		t.Fatal("logout did not remove cookie")
	}
	other.cookie = &logoutCookie
	other.request("GET", "/api/v1/me", "", 401)
	if _, err = db.ExecContext(ctx, "UPDATE users SET role='manager' WHERE id=$1", user.ID); err != nil {
		t.Fatal(err)
	}
	b.request("GET", "/api/v1/me", "", 401)
	b.login("client@example.test", "changed-password-456")
	b.request("GET", "/api/v1/me", "", 200)
	if _, err = db.ExecContext(ctx, "UPDATE users SET is_active=false WHERE id=$1", user.ID); err != nil {
		t.Fatal(err)
	}
	b.request("GET", "/api/v1/me", "", 401)
	// Все устаревшие изменяющие маршруты используют общую защиту CSRF
	for _, path := range []string{"/booking", "/profile/passenger", "/manager/tour", "/admin/users", "/auth/register"} {
		guest := &testBrowser{t: t, router: router, origin: cfg.Auth.Origin}
		guest.request("POST", path, `{}`, 403)
	}
	if err := migrations.Check(ctx, db); err != nil {
		t.Fatal(err)
	}
}

// Проверяет отклонение недопустимых данных
func TestMigrationsLegacyPreserveDataAndRejectCollisions(t *testing.T) {
	db, _ := postgresFixture(t, true)
	ctx := context.Background()
	if err := migrations.Apply(ctx, db, false); err == nil {
		t.Fatal("legacy baseline silently inferred")
	}
	var before int
	if err := db.QueryRow("SELECT count(*) FROM users").Scan(&before); err != nil {
		t.Fatal(err)
	}
	if err := migrations.Apply(ctx, db, true); err != nil {
		t.Fatal(err)
	}
	if err := migrations.Apply(ctx, db, false); err != nil {
		t.Fatal(err)
	}
	var after int
	if err := db.QueryRow("SELECT count(*) FROM users").Scan(&after); err != nil || after != before {
		t.Fatal("migration changed existing users")
	}
	if _, err := db.Exec(`INSERT INTO users(email,full_name,password_hash,role) VALUES($1,'Synthetic','not-a-password-hash','client')`, "\vV@Example.tv\u00a0"); err != nil {
		t.Fatal(err)
	}
	var normalized string
	if err := db.QueryRow("SELECT email_normalized FROM users WHERE full_name='Synthetic'").Scan(&normalized); err != nil || normalized != "v@example.tv" {
		t.Fatal("Go/PostgreSQL email normalization differs")
	}
	down, err := os.ReadFile(filepath.Join("..", "..", "migrations", "000002_sessions.down.sql"))
	if err != nil {
		t.Fatal(err)
	}
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = tx.ExecContext(ctx, string(down)); err == nil {
		_, err = tx.ExecContext(ctx, "DELETE FROM schema_migrations WHERE version='000002_sessions.up.sql'")
	}
	if err != nil {
		_ = tx.Rollback()
		t.Fatal(err)
	}
	if err = tx.Commit(); err != nil {
		t.Fatal(err)
	}
	if err := db.QueryRow("SELECT count(*) FROM users").Scan(&after); err != nil || after != before+1 {
		t.Fatal("rollback lost legacy users")
	}
	if err := migrations.Check(ctx, db); err == nil {
		t.Fatal("rolled-back schema was reported ready")
	}
	if err := migrations.Apply(ctx, db, false); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec("UPDATE schema_migrations SET checksum='modified' WHERE version='000002_sessions.up.sql'"); err != nil {
		t.Fatal(err)
	}
	if err := migrations.Apply(ctx, db, false); err == nil {
		t.Fatal("applied migration change not detected")
	}
	collision, _ := postgresFixture(t, true)
	if _, err := collision.Exec(`INSERT INTO users(email,full_name,password_hash,role) VALUES('ADMIN@TOURGOR.RU','Synthetic','not-a-password-hash','client')`); err != nil {
		t.Fatal(err)
	}
	if err := migrations.Apply(ctx, collision, true); err == nil {
		t.Fatal("normalization collision was silently merged")
	}
	var exists bool
	if err := collision.QueryRow("SELECT EXISTS(SELECT 1 FROM information_schema.columns WHERE table_schema=current_schema() AND table_name='users' AND column_name='email_normalized')").Scan(&exists); err != nil || exists {
		t.Fatal("failed migration left partial schema changes")
	}
	if _, err := collision.Exec("SELECT id FROM users LIMIT 1"); err != nil {
		t.Fatal("old schema unusable after failed migration")
	}
}

// Проверяет ограничения входных данных
func TestAuthPostgresLimitsAndExpiry(t *testing.T) {
	db, cfg := postgresFixture(t, false)
	router, err := newRouter(db, cfg)
	if err != nil {
		t.Fatal(err)
	}
	b := &testBrowser{t: t, router: router, origin: cfg.Auth.Origin}
	b.refresh()
	for i := 0; i < 5; i++ {
		email := "MISSING@example.test"
		if i%2 == 0 {
			email = " missing@EXAMPLE.test "
		}
		payload, _ := json.Marshal(map[string]string{"email": email, "password": "synthetic-wrong-password"})
		b.request("POST", "/api/v1/auth/login", string(payload), 401)
	}
	limited := b.request("POST", "/api/v1/auth/login", `{"email":"missing@example.test","password":"synthetic-wrong-password"}`, 429)
	if limited.Header().Get("Retry-After") == "" {
		t.Fatal("rate limit lacks Retry-After")
	}
	router, err = newRouter(db, cfg)
	if err != nil {
		t.Fatal(err)
	}
	b.router = router
	for i := 0; i < 50; i++ {
		payload, _ := json.Marshal(map[string]string{"email": uuid.NewString() + "@example.test", "password": "synthetic-wrong-password"})
		b.request("POST", "/api/v1/auth/login", string(payload), 401)
	}
	b.request("POST", "/api/v1/auth/login", `{"email":"new@example.test","password":"synthetic-wrong-password"}`, 429)
	for range 10 {
		b.request("POST", "/api/v1/auth/register", `{}`, 422)
	}
	b.request("POST", "/api/v1/auth/register", `{}`, 429)
	router, err = newRouter(db, cfg)
	if err != nil {
		t.Fatal(err)
	}
	b.router = router
	b.request("POST", "/api/v1/auth/register", `{"full_name":"Synthetic User","email":"expiry@example.test","password":"synthetic-password-123"}`, 201)
	b.login("expiry@example.test", "synthetic-password-123")
	hash := sha256.Sum256([]byte(b.cookie.Value))
	if _, err := db.Exec(`UPDATE sessions SET created_at=now()-interval '25 hours',expires_at=now()-interval '1 hour' WHERE token_hash=$1`, hash[:]); err != nil {
		t.Fatal(err)
	}
	b.request("GET", "/api/v1/me", "", 401)
}

// Проверяет защиту от недопустимой операции
func TestAuthenticatedUsersCannotRegisterAnotherAccount(t *testing.T) {
	db, cfg := postgresFixture(t, false)
	s := service.New(repository.New(db), 4)
	if err := s.SeedDevelopment(context.Background(), "development", "Synthetic-password-123"); err != nil {
		t.Fatal(err)
	}
	router, err := newRouter(db, cfg)
	if err != nil {
		t.Fatal(err)
	}
	var before int
	if err = db.QueryRow("SELECT count(*) FROM users").Scan(&before); err != nil {
		t.Fatal(err)
	}
	for _, role := range []string{"client", "manager", "admin"} {
		b := &testBrowser{t: t, router: router, origin: cfg.Auth.Origin}
		b.login(role+"@synthetic.test", "Synthetic-password-123")
		cookie := b.cookie.Value
		for _, path := range []string{"/api/v1/auth/register", "/auth/register"} {
			rec := b.request("POST", path, `{"full_name":"Synthetic Extra","email":"extra-`+role+`@synthetic.test","password":"Synthetic-password-123"}`, 403)
			if !strings.Contains(rec.Body.String(), `"code":"forbidden"`) {
				t.Fatal("wrong authenticated registration contract")
			}
		}
		b.request("GET", "/api/v1/me", "", 200)
		if b.cookie.Value != cookie {
			t.Fatal("denied registration changed the session")
		}
	}
	var after int
	if err = db.QueryRow("SELECT count(*) FROM users").Scan(&after); err != nil || after != before {
		t.Fatal("denied registration created users")
	}
}

// Проверяет ограничения входных данных
func TestLoginLimitsTrustOnlyConfiguredProxies(t *testing.T) {
	db, cfg := postgresFixture(t, false)
	for _, test := range []struct {
		name, peer string
		proxies    []string
		split      bool
	}{
		{"default ignores spoofed forwarding", "10.42.0.1:1234", nil, false},
		{"exact trusted proxy", "10.42.0.1:1234", []string{"10.42.0.1"}, true},
		{"untrusted peer ignores forwarding", "10.42.0.2:1234", []string{"10.42.0.1"}, false},
		{"configured subnet", "10.42.0.8:1234", []string{"10.42.0.0/24"}, true},
		{"exact IPv6 proxy", "[2001:db8::1]:1234", []string{"2001:db8::1"}, true},
	} {
		t.Run(test.name, func(t *testing.T) {
			cfg.Server.TrustedProxies = test.proxies
			router, err := newRouter(db, cfg)
			if err != nil {
				t.Fatal(err)
			}
			b := &testBrowser{t: t, router: router, origin: cfg.Auth.Origin}
			b.refresh()
			login := func(forwarded string, want int) {
				req := httptest.NewRequest("POST", "/api/v1/auth/login", strings.NewReader(`{"email":"missing@proxy.test","password":"Synthetic-wrong-password"}`))
				req.RemoteAddr = test.peer
				req.Header.Set("Content-Type", "application/json")
				req.Header.Set("Origin", b.origin)
				req.Header.Set("X-CSRF-Token", b.csrf)
				req.Header.Set("X-Forwarded-For", forwarded)
				req.AddCookie(b.cookie)
				rec := httptest.NewRecorder()
				router.ServeHTTP(rec, req)
				if rec.Code != want {
					t.Fatalf("login status got %d want %d", rec.Code, want)
				}
				if want == 429 && rec.Header().Get("Retry-After") == "" {
					t.Fatal("limit missing retry interval")
				}
			}
			for range 5 {
				login("198.51.100.10", 401)
			}
			want := 429
			if test.split {
				want = 401
			}
			login("198.51.100.11", want)
			login("198.51.100.10", 429)
		})
	}
}
