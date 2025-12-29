package repository

import "database/sql"

type Repository struct {
	User      *UserRepository
	Tour      *TourRepository
	Booking   *BookingRepository
	Passenger *PassengerRepository
	Document  *DocumentRepository
}

func New(db *sql.DB) *Repository {
	return &Repository{
		User:      NewUserRepository(db),
		Tour:      NewTourRepository(db),
		Booking:   NewBookingRepository(db),
		Passenger: NewPassengerRepository(db),
		Document:  NewDocumentRepository(db),
	}
}
