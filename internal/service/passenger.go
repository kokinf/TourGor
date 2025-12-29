package service

import (
	"errors"
	"tourgor/internal/model"

	"github.com/google/uuid"
)

func (s *Service) CreatePassenger(userID, fullName, birthDate, citizenship string) error {
	userIDUuid, err := uuid.Parse(userID)
	if err != nil {
		return err
	}

	passenger := model.Passenger{
		ID:          uuid.New(),
		UserID:      userIDUuid,
		FullName:    fullName,
		BirthDate:   birthDate,
		Citizenship: citizenship,
	}

	return s.repo.Passenger.CreatePassenger(passenger)
}

func (s *Service) GetPassengersByUserID(userID string) ([]model.Passenger, error) {
	return s.repo.Passenger.GetPassengersByUserID(userID)
}

func (s *Service) GetPassengerByID(id string) (*model.Passenger, error) {
	return s.repo.Passenger.GetPassengerByID(id)
}

func (s *Service) DeletePassenger(id, userID string) error {
	passenger, err := s.repo.Passenger.GetPassengerByID(id)
	if err != nil {
		return err
	}
	if passenger.UserID.String() != userID {
		return errors.New("доступ запрещён")
	}

	return s.repo.Passenger.DeletePassenger(passenger.ID)
}

func (s *Service) UploadDocument(passengerID, docType, filePath, fileName string) error {
	passengerIDUuid, err := uuid.Parse(passengerID)
	if err != nil {
		return err
	}

	doc := model.Document{
		ID:          uuid.New(),
		PassengerID: passengerIDUuid,
		DocType:     docType,
		FilePath:    filePath,
		FileName:    fileName,
	}

	return s.repo.Document.CreateDocument(doc)
}

func (s *Service) GetDocumentsByPassengerID(passengerID string) ([]model.Document, error) {
	return s.repo.Document.GetDocumentsByPassengerID(passengerID)
}

func (s *Service) GetBookingsByUserID(userID string) ([]model.Booking, error) {
	return s.repo.Booking.GetBookingsByUserID(userID)
}

func (s *Service) UpdateUser(userID, fullName, phone string) error {
	return s.repo.User.UpdateUser(uuid.MustParse(userID), fullName, phone)
}

// Этот метод используется только для получения списка менеджеров для дашборда
func (s *Service) ListManagers() ([]model.User, error) {
	return s.repo.User.ListManagers()
}
