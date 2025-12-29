package service

import (
	"errors"
	"tourgor/internal/model"
	"tourgor/internal/repository"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
)

type Service struct {
	repo *repository.Repository
}

func New(repo *repository.Repository) *Service {
	return &Service{repo: repo}
}

// Admin methods
func (s *Service) AdminLogin(email, password string) (*model.User, error) {
	return s.repo.User.AdminLogin(email, password)
}

func (s *Service) GetAdminDashboardStats() (*model.DashboardStats, error) {
	return s.repo.User.GetAdminDashboardStats()
}

// Client auth middleware
func (s *Service) ClientAuthMiddleware() gin.HandlerFunc {
	return func(c *gin.Context) {
		sessionID, err := c.Cookie("user_session")
		if err != nil {
			c.Redirect(302, "/auth")
			c.Abort()
			return
		}

		user, err := s.GetUserByID(sessionID)
		if err != nil || user.Role != "client" {
			c.Redirect(302, "/auth")
			c.Abort()
			return
		}
		c.Set("currentUser", user)
		c.Next()
	}
}

func (s *Service) GetUserByID(idStr string) (*model.User, error) {
	return s.repo.User.GetUserByID(uuid.MustParse(idStr))
}

func (s *Service) GetAllUsers() ([]model.User, error) {
	return s.repo.User.GetAllUsers()
}

func (s *Service) GetUsersByRole(role string) ([]model.User, error) {
	return s.repo.User.GetUsersByRole(role)
}

func (s *Service) DeleteUser(id string) error {
	user, err := s.GetUserByID(id)
	if err != nil {
		return errors.New("пользователь не найден")
	}

	// Дополнительная проверка: нельзя удалять админа
	if user.Role == "admin" {
		return errors.New("нельзя удалить администратора")
	}

	_, err = s.repo.User.DeleteUser(user.ID)
	return err
}

// Метод для обновления пользователя с ролью (только для админа)
func (s *Service) UpdateUserWithRole(id, fullName, email, phone, role string) error {
	return s.repo.User.UpdateUserWithRole(uuid.MustParse(id), fullName, email, phone, role)
}

func (s *Service) GetUserFromCookie(c *gin.Context) (*model.User, error) {
	sessionID, err := c.Cookie("user_session")
	if err != nil {
		return nil, err
	}
	return s.GetUserByID(sessionID)
}
