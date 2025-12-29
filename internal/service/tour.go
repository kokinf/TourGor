package service

import (
	"tourgor/internal/model"
)

func (s *Service) SearchTours(to, tourType, dateFrom, dateTo string, minPrice, maxPrice float64) ([]model.Tour, error) {
	return s.repo.Tour.SearchTours(to, tourType, dateFrom, dateTo, minPrice, maxPrice)
}

func (s *Service) SearchToursContext(query string) ([]model.Tour, error) {
	return s.repo.Tour.SearchToursContext(query)
}

func (s *Service) SearchToursContextWithFilters(query, tourType string, minPrice, maxPrice float64) ([]model.Tour, error) {
	return s.repo.Tour.SearchToursContextWithFilters(query, tourType, minPrice, maxPrice)
}

func (s *Service) GetTourByID(id string) (*model.Tour, error) {
	return s.repo.Tour.GetTourByID(id)
}

func (s *Service) CreateBooking(userID, tourID, travelStart, travelEnd string, adults, children int) error {
	return s.repo.Booking.CreateBooking(userID, tourID, travelStart, travelEnd, adults, children)
}

func (s *Service) CreateTour(title, description, country, city, tourType string, price float64, imageURL string) error {
	tour := model.Tour{
		Title:       title,
		Description: description,
		Country:     country,
		City:        city,
		Price:       price,
		TourType:    tourType,
		ImageURL:    imageURL,
		IsActive:    true,
	}
	return s.repo.Tour.CreateTour(tour)
}

func (s *Service) UpdateTour(tourID, title, description, country, city, tourType string, price float64, imageURL string, isActive bool) error {
	return s.repo.Tour.UpdateTour(tourID, title, description, country, city, tourType, price, imageURL, isActive)
}

func (s *Service) GetAllActiveTours() ([]model.Tour, error) {
	return s.repo.Tour.GetAllActiveTours()
}

func (s *Service) GetAllTours() ([]model.Tour, error) {
	return s.repo.Tour.GetAllTours()
}

func (s *Service) GetBookingByID(bookingID string) (*model.Booking, error) {
	return s.repo.Booking.GetBookingByID(bookingID)
}
