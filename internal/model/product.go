package model

import (
	"encoding/json"
	"time"

	"github.com/google/uuid"
)

// Product не зависит от устаревшей цены на уровне тура
type Product struct {
	ID              uuid.UUID `json:"id"`
	Title           string    `json:"title"`
	Description     string    `json:"description"`
	Country         string    `json:"country"`
	City            string    `json:"city"`
	TourType        string    `json:"tour_type"`
	ImageURL        string    `json:"image_url"`
	Included        []string  `json:"included"`
	Excluded        []string  `json:"excluded"`
	IsActive        bool      `json:"is_active"`
	MinPriceMinor   int64     `json:"min_price_minor"`
	NextDepartureOn *string   `json:"next_departure_on"`
	Currency        string    `json:"currency"`
}
type Departure struct {
	ID              uuid.UUID `json:"id"`
	TourID          uuid.UUID `json:"tour_id"`
	StartsOn        string    `json:"starts_on"`
	EndsOn          string    `json:"ends_on"`
	Capacity        int       `json:"capacity"`
	ConfirmedPlaces int       `json:"confirmed_places"`
	AvailablePlaces int       `json:"available_places"`
	UnitPriceMinor  int64     `json:"unit_price_minor"`
	Currency        string    `json:"currency"`
	IsActive        bool      `json:"is_active"`
	Version         int64     `json:"version"`
}
type Person struct {
	ID          uuid.UUID `json:"id"`
	FullName    string    `json:"full_name"`
	BirthDate   string    `json:"birth_date"`
	Citizenship string    `json:"citizenship"`
}
type BookingSelection struct {
	DepartureID  uuid.UUID   `json:"departure_id"`
	Adults       int         `json:"adults"`
	Children     int         `json:"children"`
	PassengerIDs []uuid.UUID `json:"passenger_ids"`
}
type Quote struct {
	ID uuid.UUID `json:"id"`
	BookingSelection
	ExpiresAt       time.Time `json:"expires_at"`
	StartsOn        string    `json:"starts_on"`
	EndsOn          string    `json:"ends_on"`
	UnitPriceMinor  int64     `json:"unit_price_minor"`
	TotalPriceMinor int64     `json:"total_price_minor"`
	Currency        string    `json:"currency"`
	Travelers       int       `json:"travelers"`
	Warning         string    `json:"warning"`
}
type Reservation struct {
	ID              uuid.UUID      `json:"id"`
	PublicNumber    int64          `json:"public_number"`
	UserID          uuid.UUID      `json:"user_id"`
	DepartureID     *uuid.UUID     `json:"departure_id"`
	Status          string         `json:"status"`
	Adults          int            `json:"adults"`
	Children        int            `json:"children"`
	UnitPriceMinor  *int64         `json:"unit_price_minor"`
	TotalPriceMinor *int64         `json:"total_price_minor"`
	Currency        *string        `json:"currency"`
	TourTitle       string         `json:"tour_title"`
	StartsOn        string         `json:"starts_on"`
	EndsOn          string         `json:"ends_on"`
	IsLegacy        bool           `json:"is_legacy"`
	Version         int64          `json:"version"`
	CreatedAt       time.Time      `json:"created_at"`
	Passengers      []Person       `json:"passengers"`
	Events          []BookingEvent `json:"events"`
	ClientName      string         `json:"client_name,omitempty"`
	ClientEmail     string         `json:"client_email,omitempty"`
	ClientPhone     *string        `json:"client_phone,omitempty"`
}
type BookingEvent struct {
	ID         uuid.UUID `json:"id"`
	ActorID    uuid.UUID `json:"actor_id"`
	FromStatus *string   `json:"from_status"`
	ToStatus   string    `json:"to_status"`
	Reason     *string   `json:"reason"`
	CreatedAt  time.Time `json:"created_at"`
}
type Account struct {
	ID       uuid.UUID `json:"id"`
	Email    string    `json:"email"`
	FullName string    `json:"full_name"`
	Phone    *string   `json:"phone"`
	Role     string    `json:"role"`
	IsActive bool      `json:"is_active"`
}
type Audit struct {
	ID         uuid.UUID       `json:"id"`
	ActorID    *uuid.UUID      `json:"actor_id"`
	Action     string          `json:"action"`
	EntityType string          `json:"entity_type"`
	EntityID   *uuid.UUID      `json:"entity_id"`
	Summary    json.RawMessage `json:"summary"`
	Reason     *string         `json:"reason"`
	RequestID  *string         `json:"request_id"`
	CreatedAt  time.Time       `json:"created_at"`
}
type PrivateDocument struct {
	ID               uuid.UUID `json:"id"`
	PassengerID      uuid.UUID `json:"passenger_id"`
	DocType          string    `json:"doc_type"`
	OriginalFilename string    `json:"original_filename"`
	MIMEType         string    `json:"mime_type"`
	SizeBytes        int64     `json:"size_bytes"`
	UploadedAt       time.Time `json:"uploaded_at"`
	StorageKey       string    `json:"-"`
}
type Page struct {
	Page     int `json:"page"`
	PageSize int `json:"page_size"`
	Total    int `json:"total"`
}
type List[T any] struct {
	Items      []T  `json:"items"`
	Pagination Page `json:"pagination"`
}
