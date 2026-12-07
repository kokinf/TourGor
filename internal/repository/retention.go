package repository

import (
	"context"
	"errors"
	"time"
)

// Удаляет только допустимые устаревшие служебные данные
func (r *ProductRepository) Prune(ctx context.Context, now time.Time, auditDays int) error {
	queries := []struct {
		sql    string
		cutoff time.Time
	}{{`DELETE FROM audit_events WHERE id IN (SELECT id FROM audit_events WHERE created_at<$1 ORDER BY created_at LIMIT 5000 FOR UPDATE SKIP LOCKED)`, now.AddDate(0, 0, -auditDays)}, {`DELETE FROM sessions WHERE id IN (SELECT id FROM sessions WHERE expires_at<=$1 ORDER BY expires_at LIMIT 5000 FOR UPDATE SKIP LOCKED)`, now}, {`DELETE FROM booking_quotes WHERE id IN (SELECT id FROM booking_quotes WHERE expires_at<=$1 ORDER BY expires_at LIMIT 5000 FOR UPDATE SKIP LOCKED)`, now}, {`DELETE FROM idempotency_keys WHERE (user_id,operation,key) IN (SELECT user_id,operation,key FROM idempotency_keys WHERE expires_at<=$1 ORDER BY expires_at LIMIT 5000 FOR UPDATE SKIP LOCKED)`, now}}
	for _, query := range queries {
		result, err := r.db.ExecContext(ctx, query.sql, query.cutoff)
		if err != nil {
			return err
		}
		count, err := result.RowsAffected()
		if err != nil {
			return err
		}
		if count < 0 || count > 5000 {
			return errors.New("unexpected retention row count")
		}
	}
	return nil
}

// Возвращает количество ожидающих заявок
func (r *ProductRepository) PendingCount(ctx context.Context) (int64, error) {
	var count int64
	err := r.db.QueryRowContext(ctx, "SELECT count(*) FROM bookings WHERE status='pending'").Scan(&count)
	return count, err
}
