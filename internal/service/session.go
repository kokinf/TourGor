package service

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"errors"
	"io"
	"time"

	"tourgor/internal/model"
	"tourgor/internal/repository"

	"github.com/google/uuid"
	"golang.org/x/crypto/bcrypt"
)

var ErrUnauthenticated = errors.New("authentication required")
var ErrCurrentPassword = errors.New("current password invalid")

// Вычисляет хэш токена для хранения
func tokenHash(token string) ([]byte, error) {
	decoded, err := base64.RawURLEncoding.DecodeString(token)
	if err != nil || len(decoded) != 32 || base64.RawURLEncoding.EncodeToString(decoded) != token {
		return nil, ErrUnauthenticated
	}
	hash := sha256.Sum256([]byte(token))
	return hash[:], nil
}

// Проверяет действительность токена сессии
func (s *Service) FindSession(ctx context.Context, token string) (*model.Session, error) {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	hash, err := tokenHash(token)
	if err != nil {
		return nil, err
	}
	session, err := s.repo.Session.Find(ctx, hash, s.now().UTC())
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrUnauthenticated
	}
	return session, err
}

// Создаёт случайные секреты и задаёт абсолютный срок сессии
func (s *Service) newSession(user *model.User) (*model.Session, string, error) {
	values := make([]byte, 64)
	if _, err := io.ReadFull(s.random, values); err != nil {
		return nil, "", err
	}
	token := base64.RawURLEncoding.EncodeToString(values[:32])
	hash, _ := tokenHash(token)
	id, err := uuid.NewRandom()
	if err != nil {
		return nil, "", err
	}
	now := s.now().UTC()
	ttl := 30 * time.Minute
	if user != nil {
		ttl = 24 * time.Hour
	}
	return &model.Session{ID: id, TokenHash: hash, CSRFToken: base64.RawURLEncoding.EncodeToString(values[32:]), CreatedAt: now, ExpiresAt: now.Add(ttl), User: user}, token, nil
}

// Сохраняет новую сессию пользователя
func (s *Service) StartSession(ctx context.Context, user *model.User, previous string) (*model.Session, string, error) {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	session, token, err := s.newSession(user)
	if err != nil {
		return nil, "", err
	}
	previousHash, _ := tokenHash(previous)
	expected := ""
	if user != nil {
		expected = user.PasswordHash
	}
	err = s.repo.Session.Create(ctx, session, previousHash, expected)
	if errors.Is(err, repository.ErrCredentialsChanged) {
		err = ErrUnauthenticated
	}
	if err != nil {
		return nil, "", err
	}
	return session, token, nil
}

// Отзывает текущий токен сессии
func (s *Service) RevokeSession(ctx context.Context, token string) error {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	hash, err := tokenHash(token)
	if err != nil {
		return nil
	}
	return s.repo.Session.Revoke(ctx, hash, s.now().UTC())
}

// Меняет пароль и обновляет сессии атомарно
func (s *Service) ChangePassword(ctx context.Context, user *model.User, current, newPassword string) (*model.Session, string, error) {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	if err := validatePassword(newPassword); err != nil {
		return nil, "", &ValidationError{Fields: map[string]string{"new_password": passwordRule}}
	}
	stored, err := s.repo.User.GetUserByIDContext(ctx, user.ID)
	if err != nil {
		return nil, "", err
	}
	if bcrypt.CompareHashAndPassword([]byte(stored.PasswordHash), []byte(current)) != nil {
		return nil, "", ErrCurrentPassword
	}
	hash, err := bcrypt.GenerateFromPassword([]byte(newPassword), s.bcryptCost)
	if err != nil {
		return nil, "", err
	}
	session, token, err := s.newSession(user)
	if err != nil {
		return nil, "", err
	}
	err = s.repo.Session.ChangePassword(ctx, user.ID, stored.PasswordHash, string(hash), session)
	if errors.Is(err, repository.ErrCredentialsChanged) {
		err = ErrUnauthenticated
	}
	if err != nil {
		return nil, "", err
	}
	return session, token, nil
}
