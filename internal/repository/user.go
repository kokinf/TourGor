package repository

import (
	"database/sql"
	"errors"
	"tourgor/internal/model"

	"github.com/google/uuid"
	"golang.org/x/crypto/bcrypt"
)

type UserRepository struct {
	db *sql.DB
}

func NewUserRepository(db *sql.DB) *UserRepository {
	return &UserRepository{db: db}
}

func (r *UserRepository) UserByEmail(email string) (*model.User, error) {
	u := &model.User{}
	err := r.db.QueryRow(`
		SELECT id, email, password_hash, full_name, phone, role
		FROM users WHERE email = $1`, email).
		Scan(&u.ID, &u.Email, &u.PasswordHash, &u.FullName, &u.Phone, &u.Role)
	if err == sql.ErrNoRows {
		return nil, err
	}
	return u, err
}

func (r *UserRepository) ClientByEmail(email string) (*model.User, error) {
	u := &model.User{}
	err := r.db.QueryRow(`
		SELECT id, email, password_hash, full_name, phone, role
		FROM users WHERE email = $1 AND role = 'client'`, email).
		Scan(&u.ID, &u.Email, &u.PasswordHash, &u.FullName, &u.Phone, &u.Role)
	if err == sql.ErrNoRows {
		return nil, errors.New("клиент не найден")
	}
	return u, nil
}

func (r *UserRepository) AdminLogin(email, password string) (*model.User, error) {
	user, err := r.UserByEmail(email)
	if err != nil {
		return nil, errors.New("неверный email или пароль")
	}
	if user.Role != "admin" {
		return nil, errors.New("доступ только для администратора")
	}
	if err := bcrypt.CompareHashAndPassword([]byte(user.PasswordHash), []byte(password)); err != nil {
		return nil, errors.New("неверный email или пароль")
	}
	return user, nil
}

func (r *UserRepository) GetUserByID(id uuid.UUID) (*model.User, error) {
	u := &model.User{}
	err := r.db.QueryRow(`
		SELECT id, email, password_hash, full_name, phone, role
		FROM users WHERE id = $1`, id).
		Scan(&u.ID, &u.Email, &u.PasswordHash, &u.FullName, &u.Phone, &u.Role)
	if err == sql.ErrNoRows {
		return nil, errors.New("пользователь не найден")
	}
	return u, nil
}

func (r *UserRepository) CreateClient(email, fullName, passwordHash string) error {
	_, err := r.db.Exec(`
		INSERT INTO users (email, full_name, password_hash, role)
		VALUES ($1, $2, $3, 'client')`, email, fullName, passwordHash)
	return err
}

func (r *UserRepository) CreateManager(fullName, email, password string) error {
	hash, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.DefaultCost)
	if err != nil {
		return err
	}
	_, err = r.db.Exec(`
		INSERT INTO users (email, full_name, password_hash, role)
		VALUES ($1, $2, $3, 'manager')`, email, fullName, string(hash))
	return err
}

func (r *UserRepository) ListManagers() ([]model.User, error) {
	rows, err := r.db.Query("SELECT id, email, full_name, phone FROM users WHERE role = 'manager'")
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var users []model.User
	for rows.Next() {
		var u model.User
		if err := rows.Scan(&u.ID, &u.Email, &u.FullName, &u.Phone); err != nil {
			return nil, err
		}
		users = append(users, u)
	}
	return users, nil
}

func (r *UserRepository) UpdateUser(id uuid.UUID, fullName, phone string) error {
	_, err := r.db.Exec(`
		UPDATE users SET full_name = $1, phone = $2 WHERE id = $3`,
		fullName, phone, id)
	return err
}

func (r *UserRepository) UpdateUserWithRole(id uuid.UUID, fullName, email, phone, role string) error {
	_, err := r.db.Exec(`
		UPDATE users SET full_name = $1, email = $2, phone = $3, role = $4 WHERE id = $5`,
		fullName, email, phone, role, id)
	return err
}

func (r *UserRepository) GetAdminDashboardStats() (*model.DashboardStats, error) {
	stats := &model.DashboardStats{}

	err := r.db.QueryRow("SELECT COUNT(*) FROM tours WHERE is_active = true").Scan(&stats.ActiveTours)
	if err != nil {
		return nil, err
	}

	err = r.db.QueryRow("SELECT COUNT(*) FROM bookings").Scan(&stats.TotalBookings)
	if err != nil {
		return nil, err
	}

	err = r.db.QueryRow("SELECT COUNT(*) FROM users WHERE role = 'manager'").Scan(&stats.ManagerCount)
	if err != nil {
		return nil, err
	}

	return stats, nil
}

func (r *UserRepository) GetAllUsers() ([]model.User, error) {
	rows, err := r.db.Query("SELECT id, email, full_name, phone, role FROM users ORDER BY created_at DESC")
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var users []model.User
	for rows.Next() {
		var u model.User
		if err := rows.Scan(&u.ID, &u.Email, &u.FullName, &u.Phone, &u.Role); err != nil {
			return nil, err
		}
		users = append(users, u)
	}
	return users, nil
}

func (r *UserRepository) GetUsersByRole(role string) ([]model.User, error) {
	rows, err := r.db.Query("SELECT id, email, full_name, phone, role FROM users WHERE role = $1 ORDER BY created_at DESC", role)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var users []model.User
	for rows.Next() {
		var u model.User
		if err := rows.Scan(&u.ID, &u.Email, &u.FullName, &u.Phone, &u.Role); err != nil {
			return nil, err
		}
		users = append(users, u)
	}
	return users, nil
}

func (r *UserRepository) DeleteUser(id uuid.UUID) (int64, error) {
	result, err := r.db.Exec("DELETE FROM users WHERE id = $1", id)
	if err != nil {
		return 0, err
	}
	return result.RowsAffected()
}

// Добавьте эти методы в internal/repository/user.go

func (r *UserRepository) CreateClientWithPhone(email, fullName, passwordHash, phone string) error {
	var phonePtr *string
	if phone != "" {
		phonePtr = &phone
	}

	_, err := r.db.Exec(`
		INSERT INTO users (email, full_name, password_hash, phone, role)
		VALUES ($1, $2, $3, $4, 'client')`, email, fullName, passwordHash, phonePtr)
	return err
}

func (r *UserRepository) CreateManagerWithPhone(fullName, email, password, phone string) error {
	hash, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.DefaultCost)
	if err != nil {
		return err
	}

	var phonePtr *string
	if phone != "" {
		phonePtr = &phone
	}

	_, err = r.db.Exec(`
		INSERT INTO users (email, full_name, password_hash, phone, role)
		VALUES ($1, $2, $3, $4, 'manager')`, email, fullName, string(hash), phonePtr)
	return err
}
