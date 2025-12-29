package model

import (
	"time"

	"github.com/google/uuid"
)

type Booking struct {
	ID          uuid.UUID `db:"id" json:"id"`
	UserID      uuid.UUID `db:"user_id" json:"user_id"`
	TourID      uuid.UUID `db:"tour_id" json:"tour_id"`
	TourTitle   string    `db:"tour_title" json:"tour_title"`
	Status      string    `db:"status" json:"status"`
	BookingDate time.Time `db:"booking_date" json:"booking_date"`
	TravelStart string    `db:"travel_start" json:"travel_start"`
	TravelEnd   string    `db:"travel_end" json:"travel_end"`
	Adults      int       `db:"adults" json:"adults"`
	Children    int       `db:"children" json:"children"`
}
