package repository

import (
	"database/sql"
	"strconv"
	"strings"
	"tourgor/internal/model"

	"github.com/google/uuid"
)

type TourRepository struct {
	db *sql.DB
}

func NewTourRepository(db *sql.DB) *TourRepository {
	return &TourRepository{db: db}
}

func (r *TourRepository) SearchTours(to, tourType, dateFrom, dateTo string, minPrice, maxPrice float64) ([]model.Tour, error) {
	query := `SELECT id, title, description, country, city, price, tour_type, image_url FROM tours WHERE is_active = true`
	var args []interface{}
	conditions := []string{}

	if to != "" {
		conditions = append(conditions, "title ILIKE $"+strconv.Itoa(len(args)+1))
		args = append(args, "%"+to+"%")
	}

	if tourType != "" {
		conditions = append(conditions, "tour_type = $"+strconv.Itoa(len(args)+1))
		args = append(args, tourType)
	}

	if minPrice > 0 {
		conditions = append(conditions, "price >= $"+strconv.Itoa(len(args)+1))
		args = append(args, minPrice)
	}

	if maxPrice > 0 && maxPrice < 200000 {
		conditions = append(conditions, "price <= $"+strconv.Itoa(len(args)+1))
		args = append(args, maxPrice)
	}

	if len(conditions) > 0 {
		query += " AND " + strings.Join(conditions, " AND ")
	}

	query += " ORDER BY price ASC"

	rows, err := r.db.Query(query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var tours []model.Tour
	for rows.Next() {
		var t model.Tour
		if err := rows.Scan(&t.ID, &t.Title, &t.Description, &t.Country, &t.City, &t.Price, &t.TourType, &t.ImageURL); err != nil {
			return nil, err
		}
		tours = append(tours, t)
	}
	return tours, nil
}

func (r *TourRepository) SearchToursContext(query string) ([]model.Tour, error) {
	searchQuery := "%" + query + "%"
	rows, err := r.db.Query(`
		SELECT id, title, description, country, city, price, tour_type, image_url 
		FROM tours 
		WHERE is_active = true 
		AND (title ILIKE $1 OR description ILIKE $1 OR country ILIKE $1 OR city ILIKE $1)
		ORDER BY price ASC`, searchQuery)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var tours []model.Tour
	for rows.Next() {
		var t model.Tour
		if err := rows.Scan(&t.ID, &t.Title, &t.Description, &t.Country, &t.City, &t.Price, &t.TourType, &t.ImageURL); err != nil {
			return nil, err
		}
		tours = append(tours, t)
	}
	return tours, nil
}

func (r *TourRepository) SearchToursContextWithFilters(query, tourType string, minPrice, maxPrice float64) ([]model.Tour, error) {
	searchQuery := "%" + query + "%"

	querySQL := `
		SELECT id, title, description, country, city, price, tour_type, image_url 
		FROM tours 
		WHERE is_active = true 
		AND (title ILIKE $1 OR description ILIKE $1 OR country ILIKE $1 OR city ILIKE $1)`

	var args []interface{}
	args = append(args, searchQuery)
	conditions := []string{}
	argIndex := 2

	if tourType != "" {
		conditions = append(conditions, "tour_type = $"+strconv.Itoa(argIndex))
		args = append(args, tourType)
		argIndex++
	}

	if minPrice > 0 {
		conditions = append(conditions, "price >= $"+strconv.Itoa(argIndex))
		args = append(args, minPrice)
		argIndex++
	}

	if maxPrice > 0 && maxPrice < 200000 {
		conditions = append(conditions, "price <= $"+strconv.Itoa(argIndex))
		args = append(args, maxPrice)
		argIndex++
	}

	if len(conditions) > 0 {
		querySQL += " AND " + strings.Join(conditions, " AND ")
	}

	querySQL += " ORDER BY price ASC"

	rows, err := r.db.Query(querySQL, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var tours []model.Tour
	for rows.Next() {
		var t model.Tour
		if err := rows.Scan(&t.ID, &t.Title, &t.Description, &t.Country, &t.City, &t.Price, &t.TourType, &t.ImageURL); err != nil {
			return nil, err
		}
		tours = append(tours, t)
	}
	return tours, nil
}

func (r *TourRepository) GetTourByID(id string) (*model.Tour, error) {
	idUuid, err := uuid.Parse(id)
	if err != nil {
		return nil, err
	}

	t := &model.Tour{}
	err = r.db.QueryRow(`
		SELECT id, title, description, country, city, price, tour_type, image_url, created_at, is_active
		FROM tours WHERE id = $1`, idUuid).
		Scan(&t.ID, &t.Title, &t.Description, &t.Country, &t.City, &t.Price, &t.TourType, &t.ImageURL, &t.CreatedAt, &t.IsActive)
	if err != nil {
		return nil, err
	}
	return t, nil
}

func (r *TourRepository) CreateTour(t model.Tour) error {
	_, err := r.db.Exec(`
		INSERT INTO tours (id, title, description, country, city, price, tour_type, image_url, is_active)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9)`,
		t.ID, t.Title, t.Description, t.Country, t.City, t.Price, t.TourType, t.ImageURL, t.IsActive)
	return err
}

func (r *TourRepository) UpdateTourPrice(tourID string, price float64) error {
	_, err := r.db.Exec("UPDATE tours SET price = $1 WHERE id = $2", price, tourID)
	return err
}

func (r *TourRepository) UpdateTour(tourID, title, description, country, city, tourType string, price float64, imageURL string, isActive bool) error {
	_, err := r.db.Exec(`
		UPDATE tours SET title = $1, description = $2, country = $3, city = $4, 
		tour_type = $5, price = $6, image_url = $7, is_active = $8 WHERE id = $9`,
		title, description, country, city, tourType, price, imageURL, isActive, tourID)
	return err
}

func (r *TourRepository) GetAllTours() ([]model.Tour, error) {
	rows, err := r.db.Query(`
        SELECT id, title, description, country, city, price, tour_type, image_url, is_active
        FROM tours ORDER BY created_at DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var tours []model.Tour
	for rows.Next() {
		var t model.Tour
		if err := rows.Scan(&t.ID, &t.Title, &t.Description, &t.Country, &t.City, &t.Price, &t.TourType, &t.ImageURL, &t.IsActive); err != nil {
			return nil, err
		}
		tours = append(tours, t)
	}
	return tours, nil
}

func (r *TourRepository) GetAllActiveTours() ([]model.Tour, error) {
	rows, err := r.db.Query(`
        SELECT id, title, description, country, city, price, tour_type, image_url
        FROM tours WHERE is_active = true
        ORDER BY created_at DESC
    `)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var tours []model.Tour
	for rows.Next() {
		var t model.Tour
		if err := rows.Scan(&t.ID, &t.Title, &t.Description, &t.Country, &t.City, &t.Price, &t.TourType, &t.ImageURL); err != nil {
			return nil, err
		}
		tours = append(tours, t)
	}
	return tours, nil
}
