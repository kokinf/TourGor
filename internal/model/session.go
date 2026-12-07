package model

import (
	"github.com/google/uuid"
	"time"
)

type Session struct {
	ID        uuid.UUID
	TokenHash []byte `json:"-"`
	CSRFToken string `json:"-"`
	CreatedAt time.Time
	ExpiresAt time.Time
	User      *User
}
