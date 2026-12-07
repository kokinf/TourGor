package main

import (
	"context"
	"log/slog"
	"os"
	"os/signal"
	"syscall"
	"tourgor/internal/app"
	"tourgor/internal/config"
	"tourgor/internal/observability"
)

// Запускает команду и обрабатывает завершение
func main() {
	cfg := config.MustLoad()
	logs, err := observability.NewLog(cfg.Operations.Root, cfg.Operations.RequestLogDays)
	if err != nil {
		os.Stderr.WriteString("Cannot open private operations log\n")
		os.Exit(1)
	}
	defer logs.Close()
	slog.SetDefault(slog.New(slog.NewJSONHandler(logs, nil)))
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := app.Run(ctx, cfg); err != nil {
		slog.Error("server stopped", "error", err)
		os.Exit(1)
	}
}
