package service

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"sort"
	"strings"
	"tourgor/internal/model"
	"tourgor/internal/repository"

	"github.com/google/uuid"
)

// Проверяет состав группы и канонизирует идентификаторы
func validateSelection(selection *model.BookingSelection) error {
	if selection.DepartureID == uuid.Nil {
		return invalid("departure_id", "Выберите выезд")
	}
	if selection.Adults < 1 || selection.Adults > 10 || selection.Children < 0 || selection.Children > 9 || selection.Adults+selection.Children > 10 {
		return invalid("adults", "От 1 до 10 участников, минимум один взрослый")
	}
	if len(selection.PassengerIDs) != selection.Adults+selection.Children {
		return invalid("passenger_ids", "Выберите каждого участника")
	}
	seen := map[uuid.UUID]bool{}
	for _, id := range selection.PassengerIDs {
		if id == uuid.Nil || seen[id] {
			return invalid("passenger_ids", "Участники не должны повторяться")
		}
		seen[id] = true
	}
	selection.PassengerIDs = append([]uuid.UUID(nil), selection.PassengerIDs...)
	sort.Slice(selection.PassengerIDs, func(i, j int) bool { return selection.PassengerIDs[i].String() < selection.PassengerIDs[j].String() })
	return nil
}

// Рассчитывает условия заявки по актуальному выезду
func (s *Service) Quote(ctx context.Context, actor *model.User, input model.BookingSelection) (model.Quote, error) {
	if err := role(actor, "client"); err != nil {
		return model.Quote{}, err
	}
	if err := validateSelection(&input); err != nil {
		return model.Quote{}, err
	}
	return s.repo.Product.Quote(ctx, actor.ID, input, s.Today(), s.now().UTC())
}

// Reserve канонизирует состав участников для сравнения повторных запросов
func (s *Service) Reserve(ctx context.Context, actor *model.User, key uuid.UUID, input repository.ReservationInput, requestID string) (model.Reservation, bool, error) {
	if err := role(actor, "client"); err != nil {
		return model.Reservation{}, false, err
	}
	if err := validateSelection(&input.BookingSelection); err != nil {
		return model.Reservation{}, false, err
	}
	if !input.Accepted || input.QuoteID == uuid.Nil || key == uuid.Nil {
		return model.Reservation{}, false, invalid("accepted", "Подтвердите серверную сводку и передайте ключ операции")
	}
	raw, _ := json.Marshal(input)
	hash := sha256.Sum256(raw)
	id, replay, err := s.repo.Product.Reserve(ctx, actor.ID, key, input, hex.EncodeToString(hash[:]), s.Today(), requestID, s.now().UTC())
	if err != nil {
		return model.Reservation{}, false, err
	}
	b, err := s.repo.Product.Reservation(ctx, actor.ID, id, false)
	return b, replay, err
}

// Возвращает доступные заявки с пагинацией
func (s *Service) Reservations(ctx context.Context, actor *model.User, staff bool, f repository.BookingFilter) (model.List[model.Reservation], error) {
	roles := []string{"client"}
	if staff {
		roles = []string{"manager", "admin"}
	}
	if err := role(actor, roles...); err != nil {
		return model.List[model.Reservation]{}, err
	}
	return s.repo.Product.Reservations(ctx, actor.ID, staff, f)
}

// Возвращает заявку вместе с историей
func (s *Service) Reservation(ctx context.Context, actor *model.User, id uuid.UUID, staff bool) (model.Reservation, error) {
	roles := []string{"client"}
	if staff {
		roles = []string{"manager", "admin"}
	}
	if err := role(actor, roles...); err != nil {
		return model.Reservation{}, err
	}
	return s.repo.Product.Reservation(ctx, actor.ID, id, staff)
}

// Применяет разрешённое изменение статуса заявки
func (s *Service) Transition(ctx context.Context, actor *model.User, id uuid.UUID, target, reason, requestID string) error {
	if err := role(actor, "client", "manager", "admin"); err != nil {
		return err
	}
	if actor.Role == "client" && target != "cancelled" {
		return repository.ErrForbidden
	}
	if target != "confirmed" && target != "rejected" && target != "cancelled" {
		return invalid("status", "Недопустимый статус")
	}
	reason = strings.TrimSpace(reason)
	if (target == "rejected" || (target == "cancelled" && actor.Role != "client")) && !textLength(reason, 5, 500) {
		return invalid("reason", "Причина: 5–500 символов")
	}
	if !textLength(reason, 0, 500) {
		return invalid("reason", "Причина: до 500 символов")
	}
	return s.repo.Product.Transition(ctx, actor, id, target, reason, s.Today(), requestID)
}
