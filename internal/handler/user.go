package handler

import (
	"tourgor/internal/model"

	"github.com/google/uuid"
)

type UserResponse struct {
	ID       uuid.UUID `json:"id"`
	Email    string    `json:"email"`
	FullName string    `json:"full_name"`
	Phone    *string   `json:"phone"`
	Role     string    `json:"role"`
}

// Возвращает профиль без данных аутентификации
func PublicUser(user *model.User) UserResponse {
	return UserResponse{
		ID: user.ID, Email: user.Email, FullName: user.FullName, Phone: user.Phone, Role: user.Role,
	}
}
