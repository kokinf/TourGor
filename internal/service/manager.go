package service

func (s *Service) GetManagerBookings() ([]map[string]interface{}, error) {
	return s.repo.Booking.GetManagerBookings()
}

func (s *Service) ApproveBooking(bookingID string) error {
	return s.repo.Booking.UpdateBookingStatus(bookingID, "confirmed")
}

func (s *Service) RejectBooking(bookingID string) error {
	return s.repo.Booking.UpdateBookingStatus(bookingID, "rejected")
}

func (s *Service) CancelBooking(bookingID string) error {
	return s.repo.Booking.UpdateBookingStatus(bookingID, "cancelled")
}

func (s *Service) CreateManager(fullName, email, password string) error {
	return s.CreateManagerWithPhone(fullName, email, password, "")
}

func (s *Service) CreateManagerWithPhone(fullName, email, password, phone string) error {
	return s.repo.User.CreateManagerWithPhone(fullName, email, password, phone)
}

func (s *Service) UpdateTourPrice(tourID string, price float64) error {
	return s.repo.Tour.UpdateTourPrice(tourID, price)
}
