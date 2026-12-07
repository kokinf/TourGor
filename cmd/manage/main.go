package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"time"
	"tourgor/internal/config"
	"tourgor/internal/maintenance"
	"tourgor/internal/observability"
	"tourgor/internal/repository"
	"tourgor/internal/service"
	"tourgor/internal/storage"
	"tourgor/migrations"

	_ "github.com/lib/pq"
)

// Выполняет сценарий команды и возвращает ошибку
func run() error {
	path := os.Getenv("CONFIG_PATH")
	if path == "" {
		path = "configs/config.yaml"
	}
	cfg, err := config.Load(path)
	if err != nil {
		return err
	}
	if len(os.Args) == 2 && os.Args[1] == "report" {
		snapshot, err := observability.ReadSnapshot(cfg.Operations.Root)
		if err != nil {
			return err
		}
		return json.NewEncoder(os.Stdout).Encode(snapshot)
	}
	db, err := sql.Open("postgres", cfg.Database.ConnectionString())
	if err != nil {
		return err
	}
	defer db.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if err = migrations.Check(ctx, db); err != nil {
		return err
	}
	if len(os.Args) == 2 && os.Args[1] == "legacy-report" {
		report, err := service.New(repository.New(db), cfg.Auth.BcryptCost).LegacyReport(ctx)
		if err != nil {
			return err
		}
		return json.NewEncoder(os.Stdout).Encode(report)
	}
	if len(os.Args) > 1 && os.Args[1] == "seed-dev" {
		if len(os.Args) != 3 || os.Args[2] != "-password-stdin" {
			return errors.New("seed-dev requires -password-stdin")
		}
		password, err := maintenance.Password(os.Stdin)
		if err != nil {
			return err
		}
		return service.New(repository.New(db), cfg.Auth.BcryptCost).SeedDevelopment(ctx, cfg.Auth.Environment, password)
	}
	serv := service.New(repository.New(db), cfg.Auth.BcryptCost)
	if len(os.Args) > 1 && os.Args[1] == "import-legacy-document" {
		files, err := storage.New(cfg.Storage.Root)
		if err != nil {
			return err
		}
		serv.SetDocumentStorage(files, cfg.Storage)
	}
	return maintenance.Execute(ctx, serv, os.Args[1:], os.Stdin)
}

// Запускает команду и обрабатывает завершение
func main() {
	if err := run(); err != nil {
		var conflict *repository.Conflict
		if errors.As(err, &conflict) {
			fmt.Fprintf(os.Stderr, "Maintenance command failed: %s.\n", conflict.Code)
		} else if errors.Is(err, maintenance.ErrLegacySource) {
			fmt.Fprintln(os.Stderr, "Maintenance command failed: legacy_source_unavailable.")
		} else if errors.Is(err, storage.ErrFile) {
			fmt.Fprintln(os.Stderr, "Maintenance command failed: invalid_file.")
		} else if errors.Is(err, storage.ErrSize) {
			fmt.Fprintln(os.Stderr, "Maintenance command failed: file_too_large.")
		} else {
			fmt.Fprintln(os.Stderr, "Maintenance command failed; check arguments, password policy, configuration and database readiness.")
		}
		os.Exit(1)
	}
	if len(os.Args) == 2 && (os.Args[1] == "report" || os.Args[1] == "legacy-report") {
		return
	}
	fmt.Println("Maintenance command completed.")
}
