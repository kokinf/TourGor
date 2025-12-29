package repository

import (
	"database/sql"
	"errors"
	"tourgor/internal/model"

	"github.com/google/uuid"
)

type BookingRepository struct {
	db *sql.DB
}

func NewBookingRepository(db *sql.DB) *BookingRepository {
	return &BookingRepository{db: db}
}

func (r *BookingRepository) GetBookingsByUserID(userIDStr string) ([]model.Booking, error) {
	userID, err := uuid.Parse(userIDStr)
	if err != nil {
		return nil, err
	}

	rows, err := r.db.Query(`
		SELECT b.id, b.tour_id, t.title as tour_title, b.status, b.travel_start, b.travel_end
		FROM bookings b
		JOIN tours t ON b.tour_id = t.id
		WHERE b.user_id = $1`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var bookings []model.Booking
	for rows.Next() {
		var b model.Booking
		if err := rows.Scan(&b.ID, &b.TourID, &b.TourTitle, &b.Status, &b.TravelStart, &b.TravelEnd); err != nil {
			return nil, err
		}
		bookings = append(bookings, b)
	}
	return bookings, nil
}

func (r *BookingRepository) CreateBooking(userID, tourID, travelStart, travelEnd string, adults, children int) error {
	userUUID, err := uuid.Parse(userID)
	if err != nil {
		return err
	}
	tourUUID, err := uuid.Parse(tourID)
	if err != nil {
		return err
	}

	_, err = r.db.Exec(`
		INSERT INTO bookings (user_id, tour_id, status, travel_start, travel_end, adults, children)
		VALUES ($1, $2, 'pending', $3, $4, $5, $6)`,
		userUUID, tourUUID, travelStart, travelEnd, adults, children)
	return err
}

func (r *BookingRepository) GetManagerBookings() ([]map[string]interface{}, error) {
	query := `
		SELECT b.id, u.email as user_email, t.title as tour_title, 
		       b.travel_start, b.travel_end, b.status
		FROM bookings b
		JOIN users u ON b.user_id = u.id
		JOIN tours t ON b.tour_id = t.id
		ORDER BY b.booking_date DESC
	`

	rows, err := r.db.Query(query)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var bookings []map[string]interface{}
	for rows.Next() {
		var id, userEmail, tourTitle, travelStart, travelEnd, status string

		if err := rows.Scan(&id, &userEmail, &tourTitle, &travelStart, &travelEnd, &status); err != nil {
			return nil, err
		}

		bookings = append(bookings, map[string]interface{}{
			"ID":          id,
			"UserEmail":   userEmail,
			"TourTitle":   tourTitle,
			"TravelStart": travelStart,
			"TravelEnd":   travelEnd,
			"Status":      status,
		})
	}
	return bookings, nil
}

func (r *BookingRepository) UpdateBookingStatus(bookingID, status string) error {
	_, err := r.db.Exec("UPDATE bookings SET status = $1 WHERE id = $2", status, bookingID)
	return err
}

func (r *BookingRepository) GetBookingByID(bookingID string) (*model.Booking, error) {
	bookingIDUuid, err := uuid.Parse(bookingID)
	if err != nil {
		return nil, errors.New("неверный ID бронирования")
	}

	b := &model.Booking{}
	err = r.db.QueryRow(`
		SELECT id, user_id, tour_id, status, travel_start, travel_end, adults, children
		FROM bookings 
		WHERE id = $1`, bookingIDUuid).
		Scan(&b.ID, &b.UserID, &b.TourID, &b.Status, &b.TravelStart, &b.TravelEnd, &b.Adults, &b.Children)
	if err == sql.ErrNoRows {
		return nil, errors.New("бронирование не найдено")
	}
	if err != nil {
		return nil, err
	}

	// Получаем название тура для полноты данных
	var tourTitle string
	err = r.db.QueryRow(`
		SELECT title FROM tours WHERE id = $1`, b.TourID).
		Scan(&tourTitle)
	if err != nil {
		tourTitle = "Неизвестный тур"
	}
	b.TourTitle = tourTitle

	return b, nil
}
