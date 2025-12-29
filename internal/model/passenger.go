package model

import (
	"time"

	"github.com/google/uuid"
)

type Passenger struct {
	ID          uuid.UUID  `db:"id" json:"id"`
	UserID      uuid.UUID  `db:"user_id" json:"user_id"`
	FullName    string     `db:"full_name" json:"full_name"`
	BirthDate   string     `db:"birth_date" json:"birth_date"`
	Citizenship string     `db:"citizenship" json:"citizenship"`
	CreatedAt   time.Time  `db:"created_at" json:"created_at"`
	Documents   []Document `json:"documents,omitempty"`
}
