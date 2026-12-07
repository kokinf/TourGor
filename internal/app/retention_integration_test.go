//go:build integration

package app

import (
	"context"
	"database/sql"
	"errors"
	"net/url"
	"os"
	"testing"
	"time"
	"tourgor/internal/model"
	"tourgor/internal/repository"
	"tourgor/internal/service"

	"github.com/google/uuid"
	"github.com/lib/pq"
)

// Проверяет сохранение действующих данных при очистке
func TestRetentionPreservesLiveReplayAndBookingHistory(t *testing.T) {
	db, _ := postgresFixture(t, false)
	ctx := context.Background()
	repo := repository.New(db)
	s := service.New(repo, 4)
	if err := s.SeedDevelopment(ctx, "development", "Synthetic-password-123"); err != nil {
		t.Fatal(err)
	}
	user, err := s.UniversalLogin(ctx, "client@synthetic.test", "Synthetic-password-123")
	if err != nil {
		t.Fatal(err)
	}
	people, err := s.People(ctx, user)
	if err != nil {
		t.Fatal(err)
	}
	var departure uuid.UUID
	if err = db.QueryRow("SELECT id FROM tour_departures ORDER BY starts_on LIMIT 1").Scan(&departure); err != nil {
		t.Fatal(err)
	}
	selection := model.BookingSelection{DepartureID: departure, Adults: 1, PassengerIDs: []uuid.UUID{people[0].ID}}
	quote, err := s.Quote(ctx, user, selection)
	if err != nil {
		t.Fatal(err)
	}
	key := uuid.New()
	input := repository.ReservationInput{BookingSelection: selection, QuoteID: quote.ID, Accepted: true}
	booking, _, err := s.Reserve(ctx, user, key, input, "test")
	if err != nil {
		t.Fatal(err)
	}
	session, _, err := s.StartSession(ctx, user, "")
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err = s.StartSession(ctx, user, ""); err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	if _, err = db.Exec("UPDATE sessions SET created_at=$2,expires_at=$3 WHERE id=$1", session.ID, now.Add(-48*time.Hour), now.Add(-24*time.Hour)); err != nil {
		t.Fatal(err)
	}
	if _, err = db.Exec("UPDATE booking_quotes SET expires_at=$2 WHERE id=$1", quote.ID, now.Add(-time.Hour)); err != nil {
		t.Fatal(err)
	}
	if _, err = db.Exec(`INSERT INTO audit_events(actor_id,action,entity_type,created_at) VALUES($1,'synthetic.old','user',$2)`, user.ID, now.AddDate(0, 0, -91)); err != nil {
		t.Fatal(err)
	}
	if _, err = db.Exec(`INSERT INTO idempotency_keys(user_id,operation,key,request_hash,resource_id,created_at,expires_at) VALUES($1,'booking.create',$2,'synthetic-old',$3,$4,$5)`, user.ID, uuid.New(), booking.ID, now.Add(-48*time.Hour), now.Add(-24*time.Hour)); err != nil {
		t.Fatal(err)
	}
	if err = repo.Product.Prune(ctx, now, 90); err != nil {
		t.Fatal(err)
	}
	var sessions, quotes, oldAudit, keys, bookings, events int
	for _, check := range []struct {
		query string
		value *int
	}{{"SELECT count(*) FROM sessions", &sessions}, {"SELECT count(*) FROM booking_quotes", &quotes}, {"SELECT count(*) FROM audit_events WHERE action='synthetic.old'", &oldAudit}, {"SELECT count(*) FROM idempotency_keys", &keys}, {"SELECT count(*) FROM bookings", &bookings}, {"SELECT count(*) FROM booking_events", &events}} {
		if err = db.QueryRow(check.query).Scan(check.value); err != nil {
			t.Fatal(err)
		}
	}
	if sessions != 1 || quotes != 0 || oldAudit != 0 || keys != 1 || bookings != 1 || events != 1 {
		t.Fatal("retention removed live data or retained expired data")
	}
	replay, ok, err := s.Reserve(ctx, user, key, input, "test")
	if err != nil || !ok || replay.ID != booking.ID {
		t.Fatalf("cleanup broke successful replay after quote removal: %v", err)
	}
	count, err := repo.Product.PendingCount(ctx)
	if err != nil || count != 1 {
		t.Fatal("pending gauge")
	}
}

// Проверяет ограничение времени операции
func TestPostgresStatementTimeout(t *testing.T) {
	dsn := os.Getenv("TOURGOR_TEST_DATABASE_URL")
	if dsn == "" {
		t.Fatal("isolated database required")
	}
	u, err := url.Parse(dsn)
	if err != nil {
		t.Fatal(err)
	}
	query := u.Query()
	query.Set("statement_timeout", "20")
	u.RawQuery = query.Encode()
	db, err := sql.Open("postgres", u.String())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	if _, err = db.ExecContext(ctx, "SELECT pg_sleep(0.1)"); err == nil {
		t.Fatal("server statement timeout not applied")
	}
	var postgresError *pq.Error
	if !errors.As(err, &postgresError) || postgresError.Code != "57014" {
		t.Fatalf("expected PostgreSQL statement cancellation, got %v", err)
	}
	if err = ctx.Err(); err != nil {
		t.Fatal("client timeout hid missing server timeout")
	}
}
