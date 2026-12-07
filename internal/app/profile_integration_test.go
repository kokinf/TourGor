//go:build integration

package app

import (
	"context"
	"errors"
	"strings"
	"testing"
	"tourgor/internal/repository"
	"tourgor/internal/service"

	"github.com/google/uuid"
)

// Проверяет тип ошибки для отсутствующего пользователя
func TestMissingUserRepositoryResultIsTyped(t *testing.T) {
	db, _ := postgresFixture(t, false)
	if _, err := repository.New(db).User.GetUserByIDContext(context.Background(), uuid.New()); !errors.Is(err, repository.ErrNotFound) {
		t.Fatalf("missing user was not distinguished from a database failure: %v", err)
	}
}

// Проверяет доступ к собственному профилю
func TestOwnProfileAllRolesAndSecurityHeaders(t *testing.T) {
	db, cfg := postgresFixture(t, false)
	ctx := context.Background()
	s := service.New(repository.New(db), 4)
	router, err := newRouter(db, cfg)
	if err != nil {
		t.Fatal(err)
	}
	for _, role := range []string{"client", "manager", "admin"} {
		email := role + "@profile.test"
		if role == "client" {
			err = s.RegisterClient(ctx, email, "Synthetic Profile", "Synthetic-password-123")
		} else {
			err = s.CreateStaff(ctx, email, "Synthetic Profile", "Synthetic-password-123", role)
		}
		if err != nil {
			t.Fatal(err)
		}
		b := &testBrowser{t: t, router: router, origin: cfg.Auth.Origin}
		b.login(email, "Synthetic-password-123")
		page := b.request("GET", "/profile", "", 200)
		if !strings.Contains(page.Body.String(), `id="passwordForm"`) {
			t.Fatal("own password unavailable")
		}
		if strings.Contains(page.Body.String(), `id="addPerson"`) != (role == "client") {
			t.Fatal("staff sees client-only forms")
		}
		if page.Header().Get("Cache-Control") != "private, no-store" || !strings.Contains(page.Header().Get("Content-Security-Policy"), "script-src 'self'") || page.Header().Get("X-Frame-Options") != "DENY" {
			t.Fatal("missing security headers")
		}
		b.request("PATCH", "/api/v1/me", `{"phone":"+70000000000"}`, 200)
		me := b.request("GET", "/api/v1/me", "", 200)
		if !strings.Contains(me.Body.String(), "Synthetic Profile") {
			t.Fatal("PATCH lost absent name")
		}
		b.request("PATCH", "/api/v1/me", `{"full_name":""}`, 422)
		b.request("PATCH", "/api/v1/me", `{"role":"admin"}`, 400)
		b.request("PATCH", "/api/v1/me", `{"phone":null}`, 400)
	}
}
