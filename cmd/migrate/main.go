package main

import (
	"context"
	"database/sql"
	"flag"
	"log/slog"
	"os"
	"time"

	"tourgor/internal/config"
	"tourgor/migrations"

	_ "github.com/lib/pq"
)

// Запускает команду и обрабатывает завершение
func main() {
	baseline := flag.Bool("baseline-legacy", false, "adopt the existing init schema only after backup and verified restore")
	flag.Parse()
	cfg := config.MustLoad()
	cfg.Database.QueryTimeout = 2 * time.Minute
	db, err := sql.Open("postgres", cfg.Database.ConnectionString())
	if err == nil {
		defer db.Close()
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
		defer cancel()
		err = migrations.Apply(ctx, db, *baseline)
	}
	if err != nil {
		slog.Error("migration failed; database unchanged for the failing version; inspect schema and normalized email collisions")
		os.Exit(1)
	}
	slog.Info("database migrations ready")
}
