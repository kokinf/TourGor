package model

import (
	"time"

	"github.com/google/uuid"
)

type Tour struct {
	ID          uuid.UUID `db:"id" json:"id"`
	Title       string    `db:"title" json:"title"`
	Description string    `db:"description" json:"description"`
	Country     string    `db:"country" json:"country"`
	City        string    `db:"city" json:"city"`
	Price       float64   `db:"price" json:"price"`
	TourType    string    `db:"tour_type" json:"tour_type"`
	ImageURL    string    `db:"image_name" json:"image_name"`
	IsActive    bool      `db:"is_active" json:"is_active"`
	CreatedAt   time.Time `db:"created_at" json:"created_at"`
}
