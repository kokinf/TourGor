package service

import (
	"errors"
	"log"
	"tourgor/internal/model"

	"golang.org/x/crypto/bcrypt"
)

// RegisterClient создаёт нового клиента
func (s *Service) RegisterClient(email, fullName, password string) error {
	return s.RegisterClientWithPhone(email, fullName, password, "")
}

// RegisterClientWithPhone создаёт нового клиента с телефоном
func (s *Service) RegisterClientWithPhone(email, fullName, password, phone string) error {
	_, err := s.repo.User.ClientByEmail(email)
	if err == nil {
		return errors.New("клиент с таким email уже существует")
	}

	hash, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.DefaultCost)
	if err != nil {
		return errors.New("ошибка хеширования пароля")
	}

	return s.repo.User.CreateClientWithPhone(email, fullName, string(hash), phone)
}

// UniversalLogin аутентифицирует пользователя любой роли
func (s *Service) UniversalLogin(email, password string) (*model.User, error) {
	log.Printf("Попытка входа: %s", email)

	user, err := s.repo.User.UserByEmail(email)
	if err != nil {
		log.Printf("Пользователь не найден: %v", err)
		return nil, errors.New("неверный email или пароль")
	}

	log.Printf("Найден пользователь: %s", user.Email)
	log.Printf("Хеш из БД: %s", user.PasswordHash)
	log.Printf("Введённый пароль: %s", password) // ⚠️ Только для отладки! Удали после теста

	if err := bcrypt.CompareHashAndPassword([]byte(user.PasswordHash), []byte(password)); err != nil {
		log.Printf("Ошибка сравнения паролей: %v", err)
		return nil, errors.New("неверный email или пароль")
	}

	log.Printf("Успешный вход: %s", user.Email)
	return user, nil
}
