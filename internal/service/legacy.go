package service

import (
	"context"
	"sort"
	"strings"
	"tourgor/internal/repository"

	"github.com/google/uuid"
)

// Собирает отчёт о несверенных исторических данных
func (s *Service) LegacyReport(ctx context.Context) (repository.LegacyReport, error) {
	return s.repo.Product.LegacyReport(ctx, s.Today(), s.now())
}

// ReconcileLegacyBooking доступна только через CLI после сверки состава оператором
func (s *Service) ReconcileLegacyBooking(ctx context.Context, booking, departure uuid.UUID, ids []uuid.UUID, reason string) error {
	reason = strings.TrimSpace(reason)
	if booking == uuid.Nil || departure == uuid.Nil || !textLength(reason, 5, 500) || len(ids) < 1 || len(ids) > 10 {
		return invalid("reconciliation", "Укажите заявку, выезд, 1–10 пассажиров и причину 5–500 символов")
	}
	seen := map[uuid.UUID]bool{}
	for _, id := range ids {
		if id == uuid.Nil || seen[id] {
			return invalid("passenger_ids", "Укажите уникальных пассажиров")
		}
		seen[id] = true
	}
	ids = append([]uuid.UUID(nil), ids...)
	sort.Slice(ids, func(i, j int) bool { return ids[i].String() < ids[j].String() })
	return s.repo.Product.ReconcileLegacyBooking(ctx, booking, departure, ids, reason, s.Today())
}
