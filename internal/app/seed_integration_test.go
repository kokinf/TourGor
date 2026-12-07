//go:build integration

package app

import (
	"context"
	"testing"
	"tourgor/internal/repository"
	"tourgor/internal/service"
	"tourgor/migrations"
)

// Проверяет применение миграций и сохранность данных
func TestFreshMigrationsCreateSchemaWithoutDemoData(t *testing.T) {
	db, _ := postgresFixture(t, false)
	for _, table := range []string{"users", "tours", "bookings", "passengers", "documents", "tour_departures"} {
		var count int
		if err := db.QueryRow("SELECT count(*) FROM " + table).Scan(&count); err != nil {
			t.Fatal(err)
		}
		if count != 0 {
			t.Errorf("schema migration implicitly seeded %s: %d rows", table, count)
		}
	}
	if err := migrations.Check(context.Background(), db); err != nil {
		t.Fatal(err)
	}
	if err := migrations.Apply(context.Background(), db, false); err != nil {
		t.Fatal(err)
	}
	var baseline string
	if err := db.QueryRow("SELECT version FROM schema_migrations WHERE version LIKE '000001_%'").Scan(&baseline); err != nil || baseline != "000001_schema.up.sql" {
		t.Fatalf("fresh baseline is not explicit: %s %v", baseline, err)
	}
	if _, err := db.Exec("INSERT INTO schema_migrations(version,checksum) VALUES('000001_init.up.sql','synthetic')"); err != nil {
		t.Fatal(err)
	}
	if err := migrations.Check(context.Background(), db); err == nil {
		t.Fatal("conflicting baselines reported ready")
	}
	if err := migrations.Apply(context.Background(), db, false); err == nil {
		t.Fatal("conflicting baselines accepted")
	}
}

// Проверяет атомарность изменений
func TestExplicitDevSeedIsAtomicAndProductionForbidden(t *testing.T) {
	db, _ := postgresFixture(t, false)
	ctx := context.Background()
	s := service.New(repository.New(db), 4)
	if err := s.SeedDevelopment(ctx, "production", "Synthetic-password-123"); err == nil {
		t.Fatal("production seed accepted")
	}
	if err := s.SeedDevelopment(ctx, "development", "Synthetic-password-123"); err != nil {
		t.Fatal(err)
	}
	for _, role := range []string{"admin", "manager", "client"} {
		user, err := s.UniversalLogin(ctx, role+"@synthetic.test", "Synthetic-password-123")
		if err != nil || user.Role != role {
			t.Fatalf("seed role %s", role)
		}
	}
	if err := s.SeedDevelopment(ctx, "development", "Other-password-123"); err == nil {
		t.Fatal("seed overwrote accounts")
	}
	if _, err := s.UniversalLogin(ctx, "client@synthetic.test", "Synthetic-password-123"); err != nil {
		t.Fatal("seed changed existing credentials")
	}
	var count int
	if err := db.QueryRow("SELECT count(*) FROM tour_departures").Scan(&count); err != nil || count != 6 {
		t.Fatal("partial or duplicated departures")
	}
	if err := db.QueryRow("SELECT count(*) FROM tours").Scan(&count); err != nil || count != 3 {
		t.Fatal("implicit historical seed remained in fresh database")
	}
}
