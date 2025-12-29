package auth

import (
	"net/http"
	"tourgor/internal/service"

	"github.com/gin-gonic/gin"
)

type Handler struct {
	service *service.Service
}

func NewHandler(s *service.Service) *Handler {
	return &Handler{service: s}
}

// Универсальный вход
func (h *Handler) Login(c *gin.Context) {
	var input struct {
		Email    string `json:"email"`
		Password string `json:"password"`
	}
	if err := c.ShouldBindJSON(&input); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Неверный формат данных"})
		return
	}

	// Используем UniversalLogin из сервиса
	user, err := h.service.UniversalLogin(input.Email, input.Password)
	if err != nil {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "Неверный email или пароль"})
		return
	}

	// Устанавливаем сессию
	c.SetCookie("user_session", user.ID.String(), 3600, "/", "", false, true)

	// Перенаправляем в зависимости от роли
	switch user.Role {
	case "admin":
		c.JSON(http.StatusOK, gin.H{
			"role":      user.Role,
			"full_name": user.FullName,
			"redirect":  "/admin/dashboard",
		})
	case "manager":
		c.JSON(http.StatusOK, gin.H{
			"role":      user.Role,
			"full_name": user.FullName,
			"redirect":  "/manager",
		})
	case "client":
		c.JSON(http.StatusOK, gin.H{
			"role":      user.Role,
			"full_name": user.FullName,
			"redirect":  "/",
		})
	default:
		c.JSON(http.StatusOK, gin.H{
			"role":      user.Role,
			"full_name": user.FullName,
			"redirect":  "/",
		})
	}
}

// Регистрация
func (h *Handler) Register(c *gin.Context) {
	var input struct {
		FullName string `json:"full_name"`
		Email    string `json:"email"`
		Password string `json:"password"`
	}
	if err := c.ShouldBindJSON(&input); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Неверный формат данных"})
		return
	}

	err := h.service.RegisterClient(input.Email, input.FullName, input.Password)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"success":  true,
		"message":  "Регистрация успешна!",
		"redirect": "/",
	})
}
