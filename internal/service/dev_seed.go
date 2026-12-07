package service

import (
	"context"
	"errors"

	"golang.org/x/crypto/bcrypt"
)

// Проверяет режим и запускает создание демонстрационных данных
func (s *Service) SeedDevelopment(ctx context.Context, environment, password string) error {
	if environment != "development" {
		return errors.New("development seed is forbidden outside development")
	}
	if err := validatePassword(password); err != nil {
		return err
	}
	hash, err := bcrypt.GenerateFromPassword([]byte(password), s.bcryptCost)
	if err != nil {
		return err
	}
	return s.repo.Product.Seed(ctx, string(hash), s.now())
}
