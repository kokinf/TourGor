package service

import (
	"context"
	"database/sql"
	"errors"
	"net/mail"
	"strings"
	"time"
	"tourgor/internal/model"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/lib/pq"
	"golang.org/x/crypto/bcrypt"
)

// RegisterClient регистрирует клиента без передачи роли из запроса
func (s *Service) RegisterClient(ctx context.Context, email, fullName, password string) error {
	_, err := s.createAccount(ctx, email, fullName, password, "", "client", uuid.Nil, "")
	return err
}

var ErrEmailTaken = errors.New("email_taken")

const passwordRule = "Пароль: минимум 12 символов, максимум 72 байта UTF-8"

type ValidationError struct{ Fields map[string]string }

// Возвращает предусмотренное описание ошибки
func (e *ValidationError) Error() string { return "Проверьте поля формы" }

// Удаляет внешние пробелы и нормализует регистр адреса
func NormalizeEmail(email string) string { return strings.ToLower(strings.TrimSpace(email)) }

// validatePassword проверяет длину и кодировку пароля
func validatePassword(password string) error {
	if !utf8.ValidString(password) || utf8.RuneCountInString(password) < 12 || len(password) > 72 {
		return &ValidationError{Fields: map[string]string{"password": passwordRule}}
	}
	return nil
}

// ResetStaffPassword проверяет и меняет пароль сотрудника
func (s *Service) ResetStaffPassword(ctx context.Context, id uuid.UUID, password string) error {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	if id == uuid.Nil {
		return &ValidationError{Fields: map[string]string{"user_id": "Укажите сотрудника"}}
	}
	if err := validatePassword(password); err != nil {
		return err
	}
	hash, err := bcrypt.GenerateFromPassword([]byte(password), s.bcryptCost)
	if err != nil {
		return err
	}
	return s.repo.User.ResetStaffPassword(ctx, id, string(hash))
}

// Проверяет данные и создаёт учётную запись
func (s *Service) createAccount(ctx context.Context, email, fullName, password, phone, role string, actor uuid.UUID, requestID string) (model.Account, error) {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	email = NormalizeEmail(email)
	fullName = strings.TrimSpace(fullName)
	fields := map[string]string{}
	address, err := mail.ParseAddress(email)
	if err != nil || address.Address != email || len(email) > 254 {
		fields["email"] = "Укажите корректный email до 254 символов"
	}
	if !utf8.ValidString(fullName) || utf8.RuneCountInString(fullName) < 2 || utf8.RuneCountInString(fullName) > 120 {
		fields["full_name"] = "Имя: от 2 до 120 символов"
	}
	if len(fields) > 0 {
		return model.Account{}, &ValidationError{Fields: fields}
	}
	if err := validatePassword(password); err != nil {
		return model.Account{}, err
	}
	hash, err := bcrypt.GenerateFromPassword([]byte(password), s.bcryptCost)
	if err != nil {
		return model.Account{}, err
	}
	id, err := s.repo.User.CreateUser(ctx, email, fullName, string(hash), phone, role, actor, requestID)
	var pgErr *pq.Error
	if errors.As(err, &pgErr) && pgErr.Code == "23505" && (pgErr.Constraint == "users_email_key" || pgErr.Constraint == "users_email_normalized_key") {
		return model.Account{}, ErrEmailTaken
	}
	if err != nil {
		return model.Account{}, err
	}
	account := model.Account{ID: id, Email: email, FullName: fullName, Role: role, IsActive: true}
	if phone != "" {
		account.Phone = &phone
	}
	return account, nil
}

// Проверяет пароль активного пользователя любой роли
func (s *Service) UniversalLogin(ctx context.Context, email, password string) (*model.User, error) {
	if len(password) > 72 || !utf8.ValidString(password) {
		return nil, ErrUnauthenticated
	}

	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	user, err := s.repo.User.UserByEmailContext(ctx, NormalizeEmail(email))
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrUnauthenticated
		}
		return nil, err
	}

	if err := bcrypt.CompareHashAndPassword([]byte(user.PasswordHash), []byte(password)); err != nil {
		return nil, ErrUnauthenticated
	}

	return user, nil
}
