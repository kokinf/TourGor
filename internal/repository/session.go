package repository

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"tourgor/internal/model"

	"github.com/google/uuid"
)

var ErrCredentialsChanged = errors.New("credentials changed")

type SessionRepository struct{ db *sql.DB }

// Проверяет фактический отзыв старых сессий
func checkUserSessionsRevoked(ctx context.Context, tx *sql.Tx, user uuid.UUID) error {
	var remaining bool
	if err := tx.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM sessions WHERE user_id=$1 AND revoked_at IS NULL)", user).Scan(&remaining); err != nil {
		return err
	}
	if remaining {
		return errors.New("user session revocation incomplete")
	}
	return nil
}

type sessionWriter interface {
	ExecContext(context.Context, string, ...any) (sql.Result, error)
	QueryRowContext(context.Context, string, ...any) *sql.Row
}

// Отзывает сессию и проверяет результат изменения
func revokeSession(ctx context.Context, db sessionWriter, hash []byte, now time.Time) error {
	result, err := db.ExecContext(ctx, "UPDATE sessions SET revoked_at=$2 WHERE token_hash=$1 AND revoked_at IS NULL", hash, now)
	if err != nil {
		return err
	}
	count, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if count == 1 {
		return nil
	}
	if count != 0 {
		return errors.New("unexpected session row count")
	}
	var active bool
	if err = db.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM sessions WHERE token_hash=$1 AND revoked_at IS NULL)", hash).Scan(&active); err != nil {
		return err
	}
	if active {
		return errors.New("session revocation incomplete")
	}
	return nil
}

// Находит действующую сессию по хэшу токена
func (r *SessionRepository) Find(ctx context.Context, hash []byte, now time.Time) (*model.Session, error) {
	s := &model.Session{}
	var id uuid.NullUUID
	var email, fullName, phone, role sql.NullString
	err := r.db.QueryRowContext(ctx, `SELECT s.id,s.csrf_token,s.created_at,s.expires_at,u.id,u.email,u.full_name,u.phone,u.role
        FROM sessions s LEFT JOIN users u ON u.id=s.user_id
        WHERE s.token_hash=$1 AND s.revoked_at IS NULL AND s.expires_at>$2 AND (s.user_id IS NULL OR u.is_active)`, hash, now).
		Scan(&s.ID, &s.CSRFToken, &s.CreatedAt, &s.ExpiresAt, &id, &email, &fullName, &phone, &role)
	if err != nil {
		return nil, err
	}
	s.TokenHash = hash
	if id.Valid {
		s.User = &model.User{ID: id.UUID, Email: email.String, FullName: fullName.String, Role: role.String}
		if phone.Valid {
			s.User.Phone = &phone.String
		}
	}
	return s, nil
}

// Сохраняет новую сессию
func (r *SessionRepository) Create(ctx context.Context, s *model.Session, previousHash []byte, expectedPasswordHash string) error {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var userID any
	if s.User != nil {
		var hash string
		err = tx.QueryRowContext(ctx, "SELECT password_hash FROM users WHERE id=$1 AND is_active FOR SHARE", s.User.ID).Scan(&hash)
		if errors.Is(err, sql.ErrNoRows) || (err == nil && hash != expectedPasswordHash) {
			return ErrCredentialsChanged
		}
		if err != nil {
			return err
		}
		userID = s.User.ID
	}
	if len(previousHash) > 0 {
		if err = revokeSession(ctx, tx, previousHash, s.CreatedAt); err != nil {
			return err
		}
	}
	err = required(tx.ExecContext(ctx, `INSERT INTO sessions(id,token_hash,user_id,csrf_token,created_at,expires_at) VALUES($1,$2,$3,$4,$5,$6)`, s.ID, s.TokenHash, userID, s.CSRFToken, s.CreatedAt, s.ExpiresAt))
	if err != nil {
		return err
	}
	return tx.Commit()
}

// Отзывает сессию без повторного изменения состояния
func (r *SessionRepository) Revoke(ctx context.Context, hash []byte, now time.Time) error {
	return revokeSession(ctx, r.db, hash, now)
}

// Меняет пароль и обновляет сессии атомарно
func (r *SessionRepository) ChangePassword(ctx context.Context, userID uuid.UUID, oldHash, newHash string, s *model.Session) error {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var current string
	err = tx.QueryRowContext(ctx, "SELECT password_hash FROM users WHERE id=$1 AND is_active FOR UPDATE", userID).Scan(&current)
	if errors.Is(err, sql.ErrNoRows) || (err == nil && current != oldHash) {
		return ErrCredentialsChanged
	}
	if err != nil {
		return err
	}
	// Триггер отзывает старые сессии под той же блокировкой пользователя
	if err = required(tx.ExecContext(ctx, "UPDATE users SET password_hash=$2 WHERE id=$1", userID, newHash)); err != nil {
		return err
	}
	if err = checkUserSessionsRevoked(ctx, tx, userID); err != nil {
		return err
	}
	err = required(tx.ExecContext(ctx, `INSERT INTO sessions(id,token_hash,user_id,csrf_token,created_at,expires_at) VALUES($1,$2,$3,$4,$5,$6)`, s.ID, s.TokenHash, userID, s.CSRFToken, s.CreatedAt, s.ExpiresAt))
	if err != nil {
		return err
	}
	return tx.Commit()
}
