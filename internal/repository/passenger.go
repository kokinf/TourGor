package repository

import (
	"database/sql"
	"errors"
	"tourgor/internal/model"

	"github.com/google/uuid"
)

type PassengerRepository struct {
	db *sql.DB
}

func NewPassengerRepository(db *sql.DB) *PassengerRepository {
	return &PassengerRepository{db: db}
}

func (r *PassengerRepository) CreatePassenger(p model.Passenger) error {
	_, err := r.db.Exec(`
		INSERT INTO passengers (id, user_id, full_name, birth_date, citizenship)
		VALUES ($1, $2, $3, $4, $5)`,
		p.ID, p.UserID, p.FullName, p.BirthDate, p.Citizenship)
	return err
}

func (r *PassengerRepository) GetPassengersByUserID(userID string) ([]model.Passenger, error) {
	userIDUuid, err := uuid.Parse(userID)
	if err != nil {
		return nil, errors.New("неверный ID пользователя")
	}

	rows, err := r.db.Query(`
		SELECT id, user_id, full_name, birth_date, citizenship, created_at
		FROM passengers WHERE user_id = $1 ORDER BY created_at DESC`, userIDUuid)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var passengers []model.Passenger
	for rows.Next() {
		var p model.Passenger
		if err := rows.Scan(&p.ID, &p.UserID, &p.FullName, &p.BirthDate, &p.Citizenship, &p.CreatedAt); err != nil {
			return nil, err
		}
		passengers = append(passengers, p)
	}
	return passengers, nil
}

func (r *PassengerRepository) GetPassengerByID(id string) (*model.Passenger, error) {
	idUuid, err := uuid.Parse(id)
	if err != nil {
		return nil, errors.New("неверный ID пассажира")
	}

	p := &model.Passenger{}
	err = r.db.QueryRow(`
		SELECT id, user_id, full_name, birth_date, citizenship, created_at
		FROM passengers WHERE id = $1`, idUuid).
		Scan(&p.ID, &p.UserID, &p.FullName, &p.BirthDate, &p.Citizenship, &p.CreatedAt)
	if err == sql.ErrNoRows {
		return nil, errors.New("пассажир не найден")
	}
	if err != nil {
		return nil, err
	}
	return p, nil
}

func (r *PassengerRepository) DeletePassenger(id uuid.UUID) error {
	_, err := r.db.Exec("DELETE FROM passengers WHERE id = $1", id)
	return err
}
