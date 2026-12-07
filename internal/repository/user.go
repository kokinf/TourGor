package repository

import (
	"context"
	"database/sql"
	"tourgor/internal/model"

	"github.com/google/uuid"
)

type UserRepository struct {
	db *sql.DB
}

// Создаёт репозиторий пользователей
func NewUserRepository(db *sql.DB) *UserRepository {
	return &UserRepository{db: db}
}

// Находит активного пользователя по нормализованному адресу
func (r *UserRepository) UserByEmailContext(ctx context.Context, email string) (*model.User, error) {
	u := &model.User{}
	err := r.db.QueryRowContext(ctx, `SELECT id,email,password_hash,full_name,phone,role FROM users WHERE email_normalized=$1 AND is_active`, email).Scan(&u.ID, &u.Email, &u.PasswordHash, &u.FullName, &u.Phone, &u.Role)
	if err != nil {
		return nil, err
	}
	return u, nil
}

// CreateUser сохраняет пользователя и фиксирует создание сотрудника в аудите
func (r *UserRepository) CreateUser(ctx context.Context, email, fullName, passwordHash, phone, role string, actor uuid.UUID, requestID string) (uuid.UUID, error) {
	if role != "client" {
		tx, err := r.db.BeginTx(ctx, nil)
		if err != nil {
			return uuid.Nil, err
		}
		defer tx.Rollback()
		var id uuid.UUID
		if err = tx.QueryRowContext(ctx, `INSERT INTO users(email,full_name,password_hash,phone,role) VALUES($1,$2,$3,NULLIF($4,''),$5) RETURNING id`, email, fullName, passwordHash, phone, role).Scan(&id); err != nil {
			return uuid.Nil, err
		}
		reason := "CLI bootstrap"
		if actor != uuid.Nil {
			reason = "Staff administration"
		}
		if err = audit(ctx, tx, actor, "staff.created", "user", id, reason, requestID, map[string]any{"role": role}); err != nil {
			return uuid.Nil, err
		}
		return id, tx.Commit()
	}
	var id uuid.UUID
	err := r.db.QueryRowContext(ctx, `INSERT INTO users(email,full_name,password_hash,phone,role) VALUES($1,$2,$3,NULLIF($4,''),$5) RETURNING id`, email, fullName, passwordHash, phone, role).Scan(&id)
	return id, err
}

// ResetStaffPassword меняет пароль сотрудника и отзывает его сессии
func (r *UserRepository) ResetStaffPassword(ctx context.Context, id uuid.UUID, hash string) error {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	// Триггер отзывает старые сессии в той же транзакции
	if err = affected(tx.ExecContext(ctx, `UPDATE users SET password_hash=$2,updated_at=now() WHERE id=$1 AND role IN ('admin','manager') AND is_active`, id, hash)); err != nil {
		return err
	}
	if err = checkUserSessionsRevoked(ctx, tx, id); err != nil {
		return err
	}
	if err = audit(ctx, tx, uuid.Nil, "staff.password_reset", "user", id, "CLI password reset", ""); err != nil {
		return err
	}
	return tx.Commit()
}

// Находит пользователя по идентификатору
func (r *UserRepository) GetUserByIDContext(ctx context.Context, id uuid.UUID) (*model.User, error) {
	u := &model.User{}
	err := r.db.QueryRowContext(ctx, `
		SELECT id, email, password_hash, full_name, phone, role
		FROM users WHERE id = $1`, id).
		Scan(&u.ID, &u.Email, &u.PasswordHash, &u.FullName, &u.Phone, &u.Role)
	if err == sql.ErrNoRows {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	return u, nil
}
