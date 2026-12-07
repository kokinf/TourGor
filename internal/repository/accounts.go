package repository

import (
	"context"
	"database/sql"
	"errors"
	"tourgor/internal/model"

	"github.com/google/uuid"
)

// Возвращает список пользователей с поиском
func (r *ProductRepository) Accounts(ctx context.Context, q string, page, size int, clientsOnly bool) (model.List[model.Account], error) {
	out := model.List[model.Account]{Items: []model.Account{}, Pagination: model.Page{Page: page, PageSize: size}}
	where := ` FROM users WHERE concat_ws(' ',email,full_name) ILIKE '%'||$1||'%'`
	if clientsOnly {
		where += ` AND role='client'`
	}
	if err := r.db.QueryRowContext(ctx, "SELECT count(*)"+where, q).Scan(&out.Pagination.Total); err != nil {
		return out, err
	}
	rows, err := r.db.QueryContext(ctx, `SELECT id,email,full_name,phone,role,is_active`+where+` ORDER BY created_at DESC,id LIMIT $2 OFFSET $3`, q, size, (page-1)*size)
	if err != nil {
		return out, err
	}
	defer rows.Close()
	for rows.Next() {
		var u model.Account
		if err = rows.Scan(&u.ID, &u.Email, &u.FullName, &u.Phone, &u.Role, &u.IsActive); err != nil {
			return out, err
		}
		out.Items = append(out.Items, u)
	}
	return out, rows.Err()
}

// Изменяет только клиента, удерживая блокировку роли до записи и аудита.
func (r *ProductRepository) UpdateClient(ctx context.Context, actor, id uuid.UUID, name, phone *string, active *bool, requestID string) error {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var oldName, oldPhone string
	var oldActive bool
	err = tx.QueryRowContext(ctx, `SELECT full_name,COALESCE(phone,''),is_active FROM users WHERE id=$1 AND role='client' FOR UPDATE`, id).Scan(&oldName, &oldPhone, &oldActive)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrNotFound
	}
	if err != nil {
		return err
	}
	if err = required(tx.ExecContext(ctx, `UPDATE users SET full_name=COALESCE($2,full_name),phone=CASE WHEN $3::text IS NULL THEN phone ELSE NULLIF($3,'') END,is_active=COALESCE($4,is_active),updated_at=now() WHERE id=$1 AND role='client'`, id, name, phone, active)); err != nil {
		return err
	}
	if active != nil && *active != oldActive {
		if err = checkUserSessionsRevoked(ctx, tx, id); err != nil {
			return err
		}
	}
	if err = audit(ctx, tx, actor, "client.updated", "user", id, "", requestID, map[string]any{"name_changed": name != nil && *name != oldName, "phone_changed": phone != nil && *phone != oldPhone, "access_changed": active != nil && *active != oldActive}); err != nil {
		return err
	}
	return tx.Commit()
}

// ChangeAccount сериализует изменения доступа, чтобы сохранить последнего активного администратора
func (r *ProductRepository) ChangeAccount(ctx context.Context, actor, id uuid.UUID, role *string, active *bool, requestID string) error {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	// Изменения ролей и блокировок сериализуются до блокировки пользователя
	if _, err = tx.ExecContext(ctx, "SELECT pg_advisory_xact_lock(745189002)"); err != nil {
		return err
	}
	var oldRole string
	var oldActive bool
	err = tx.QueryRowContext(ctx, "SELECT role,is_active FROM users WHERE id=$1 FOR UPDATE", id).Scan(&oldRole, &oldActive)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrNotFound
	}
	if err != nil {
		return err
	}
	nextRole := oldRole
	nextActive := oldActive
	if role != nil {
		nextRole = *role
	}
	if active != nil {
		nextActive = *active
	}
	if oldRole == "admin" && oldActive && (nextRole != "admin" || !nextActive) {
		var n int
		if err = tx.QueryRowContext(ctx, "SELECT count(*) FROM users WHERE role='admin' AND is_active").Scan(&n); err != nil {
			return err
		}
		if n <= 1 {
			return &Conflict{"last_admin"}
		}
	}
	if err = required(tx.ExecContext(ctx, "UPDATE users SET role=$2,is_active=$3,updated_at=now() WHERE id=$1", id, nextRole, nextActive)); err != nil {
		return err
	}
	if nextRole != oldRole || nextActive != oldActive {
		if err = checkUserSessionsRevoked(ctx, tx, id); err != nil {
			return err
		}
	}
	if nextRole != "admin" {
		var remaining bool
		if err = tx.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM user_permissions WHERE user_id=$1)", id).Scan(&remaining); err != nil {
			return err
		}
		if remaining {
			return errors.New("document permission revocation incomplete")
		}
	}
	if err = audit(ctx, tx, actor, "user.access_changed", "user", id, "", requestID, map[string]any{"old_role": oldRole, "role": nextRole, "was_active": oldActive, "is_active": nextActive}); err != nil {
		return err
	}
	return tx.Commit()
}

// Изменяет отдельное разрешение администратора
func (r *ProductRepository) Permission(ctx context.Context, user uuid.UUID, grant bool) error {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var role string
	if err = tx.QueryRowContext(ctx, "SELECT role FROM users WHERE id=$1 AND is_active FOR UPDATE", user).Scan(&role); err != nil {
		return err
	}
	if role != "admin" {
		return ErrForbidden
	}
	var result sql.Result
	if grant {
		result, err = tx.ExecContext(ctx, "INSERT INTO user_permissions(user_id,permission) VALUES($1,'documents.read_all') ON CONFLICT DO NOTHING", user)
	} else {
		result, err = tx.ExecContext(ctx, "DELETE FROM user_permissions WHERE user_id=$1 AND permission='documents.read_all'", user)
	}
	if err != nil {
		return err
	}
	count, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if count < 0 || count > 1 {
		return errors.New("unexpected permission row count")
	}
	var present bool
	if err = tx.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM user_permissions WHERE user_id=$1 AND permission='documents.read_all')", user).Scan(&present); err != nil {
		return err
	}
	if present != grant {
		return errors.New("permission change incomplete")
	}
	action := "permission.revoked"
	if grant {
		action = "permission.granted"
	}
	if err = audit(ctx, tx, uuid.Nil, action, "user", user, "CLI documents.read_all", ""); err != nil {
		return err
	}
	return tx.Commit()
}

// Возвращает журнал действий с фильтрами
func (r *ProductRepository) Audit(ctx context.Context, action string, page, size int) (model.List[model.Audit], error) {
	out := model.List[model.Audit]{Items: []model.Audit{}, Pagination: model.Page{Page: page, PageSize: size}}
	if err := r.db.QueryRowContext(ctx, `SELECT count(*) FROM audit_events WHERE ($1='' OR action=$1)`, action).Scan(&out.Pagination.Total); err != nil {
		return out, err
	}
	rows, err := r.db.QueryContext(ctx, `SELECT id,actor_id,action,entity_type,entity_id,summary,reason,request_id,created_at FROM audit_events WHERE ($1='' OR action=$1) ORDER BY created_at DESC,id LIMIT $2 OFFSET $3`, action, size, (page-1)*size)
	if err != nil {
		return out, err
	}
	defer rows.Close()
	for rows.Next() {
		var a model.Audit
		if err = rows.Scan(&a.ID, &a.ActorID, &a.Action, &a.EntityType, &a.EntityID, &a.Summary, &a.Reason, &a.RequestID, &a.CreatedAt); err != nil {
			return out, err
		}
		out.Items = append(out.Items, a)
	}
	return out, rows.Err()
}
