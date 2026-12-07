package service

import (
	"context"
	"crypto/rand"
	"errors"
	"io"
	"time"
	"tourgor/internal/config"
	"tourgor/internal/model"
	"tourgor/internal/repository"

	"github.com/google/uuid"
)

type Service struct {
	repo       *repository.Repository
	bcryptCost int
	now        func() time.Time
	random     io.Reader
	files      DocumentStorage
	fileLimits config.StorageConfig
}

// Создаёт экземпляр с переданными зависимостями
func New(repo *repository.Repository, bcryptCost int) *Service {
	return &Service{repo: repo, bcryptCost: bcryptCost, now: time.Now, random: rand.Reader}
}

// Проверяет идентификатор и загружает пользователя
func (s *Service) GetUserByID(ctx context.Context, idStr string) (*model.User, error) {
	id, err := uuid.Parse(idStr)
	if err != nil {
		return nil, errors.New("некорректный ID пользователя")
	}
	return s.repo.User.GetUserByIDContext(ctx, id)
}
