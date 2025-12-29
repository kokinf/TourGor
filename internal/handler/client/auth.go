package client

import (
	"tourgor/internal/service"

	"github.com/gin-gonic/gin"
)

type AuthHandler struct {
	service *service.Service
}

func NewAuthHandler(s *service.Service) *AuthHandler {
	return &AuthHandler{service: s}
}

// Middleware для клиента
func (h *AuthHandler) ClientAuthMiddleware() gin.HandlerFunc {
	return func(c *gin.Context) {
		sessionID, err := c.Cookie("user_session")
		if err != nil {
			c.Redirect(302, "/")
			c.Abort()
			return
		}

		user, err := h.service.GetUserByID(sessionID)
		if err != nil || user.Role != "client" {
			c.Redirect(302, "/")
			c.Abort()
			return
		}
		c.Set("currentUser", user)
		c.Next()
	}
}
