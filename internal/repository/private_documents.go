package repository

import (
	"context"
	"database/sql"
	"errors"
	"tourgor/internal/model"

	"github.com/google/uuid"
)

const docColumns = `d.id,d.passenger_id,d.doc_type,d.original_filename,d.mime_type,d.size_bytes,d.uploaded_at AT TIME ZONE 'UTC',d.storage_key`

// Читает строку метаданных документа
func scanDocument(row scanner) (model.PrivateDocument, error) {
	var d model.PrivateDocument
	err := row.Scan(&d.ID, &d.PassengerID, &d.DocType, &d.OriginalFilename, &d.MIMEType, &d.SizeBytes, &d.UploadedAt, &d.StorageKey)
	return d, err
}

// Возвращает документы доступного пассажира
func (r *ProductRepository) Documents(ctx context.Context, user, person uuid.UUID) ([]model.PrivateDocument, error) {
	if _, err := r.Person(ctx, user, person); err != nil {
		return nil, err
	}
	out := []model.PrivateDocument{}
	rows, err := r.db.QueryContext(ctx, `SELECT `+docColumns+` FROM documents d WHERE passenger_id=$1 AND state='active' ORDER BY uploaded_at,id`, person)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		d, err := scanDocument(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, d)
	}
	return out, rows.Err()
}

// Регистрирует очистку до записи файла
func (r *ProductRepository) PrepareFile(ctx context.Context, key string) error {
	return required(r.db.ExecContext(ctx, `INSERT INTO file_cleanup_jobs(storage_key,next_attempt_at) VALUES($1,now()+interval '1 hour')`, key))
}

// Сохраняет метаданные с проверкой владельца и лимита
func (r *ProductRepository) SaveDocument(ctx context.Context, user uuid.UUID, d model.PrivateDocument, limit int) error {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var id uuid.UUID
	err = tx.QueryRowContext(ctx, "SELECT id FROM passengers WHERE id=$1 AND user_id=$2 AND deleted_at IS NULL FOR UPDATE", d.PassengerID, user).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrNotFound
	}
	if err != nil {
		return err
	}
	var count int
	if err = tx.QueryRowContext(ctx, "SELECT count(*) FROM documents WHERE passenger_id=$1 AND state='active'", id).Scan(&count); err != nil {
		return err
	}
	if count >= limit {
		return &Conflict{"document_limit"}
	}
	if err = required(tx.ExecContext(ctx, `INSERT INTO documents(id,passenger_id,doc_type,storage_key,original_filename,mime_type,size_bytes,state,uploaded_at) VALUES($1,$2,$3,$4,$5,$6,$7,'active',$8)`, d.ID, d.PassengerID, d.DocType, d.StorageKey, d.OriginalFilename, d.MIMEType, d.SizeBytes, d.UploadedAt)); err != nil {
		return err
	}
	if err = required(tx.ExecContext(ctx, "DELETE FROM file_cleanup_jobs WHERE storage_key=$1", d.StorageKey)); err != nil {
		return err
	}
	return tx.Commit()
}

// Проверяет право скачивания и фиксирует доступ администратор
func (r *ProductRepository) DownloadDocument(ctx context.Context, actor *model.User, id uuid.UUID, reason, requestID string) (model.PrivateDocument, error) {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return model.PrivateDocument{}, err
	}
	defer tx.Rollback()
	d, err := scanDocument(tx.QueryRowContext(ctx, `SELECT `+docColumns+` FROM documents d JOIN passengers p ON p.id=d.passenger_id WHERE d.id=$1 AND d.state='active' AND p.deleted_at IS NULL AND (($2='client' AND p.user_id=$3) OR ($2='admin' AND EXISTS(SELECT 1 FROM user_permissions WHERE user_id=$3 AND permission='documents.read_all'))) FOR SHARE OF d,p`, id, actor.Role, actor.ID))
	if errors.Is(err, sql.ErrNoRows) {
		err = ErrNotFound
	}
	if err != nil {
		return d, err
	}
	if actor.Role == "admin" {
		if err = audit(ctx, tx, actor.ID, "document.downloaded", "document", id, reason, requestID); err != nil {
			return d, err
		}
	}
	return d, tx.Commit()
}

// Закрывает скачивание и назначает физическую очистку
func (r *ProductRepository) DeleteDocument(ctx context.Context, user, id uuid.UUID) error {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var key string
	err = tx.QueryRowContext(ctx, `SELECT d.storage_key FROM documents d JOIN passengers p ON p.id=d.passenger_id WHERE d.id=$1 AND p.user_id=$2 AND p.deleted_at IS NULL AND d.state='active' FOR UPDATE OF d`, id, user).Scan(&key)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrNotFound
	}
	if err != nil {
		return err
	}
	if err = required(tx.ExecContext(ctx, "UPDATE documents SET state='deleted',deleted_at=now() WHERE id=$1", id)); err != nil {
		return err
	}
	if err = required(tx.ExecContext(ctx, "INSERT INTO file_cleanup_jobs(storage_key) VALUES($1) ON CONFLICT(storage_key) DO UPDATE SET next_attempt_at=LEAST(file_cleanup_jobs.next_attempt_at,excluded.next_attempt_at)", key)); err != nil {
		return err
	}
	return tx.Commit()
}

// CleanFiles повторяет удаление файлов и завершает задачу только после успешной очистки
func (r *ProductRepository) CleanFiles(ctx context.Context, remove func(string) error) error {
	for range 100 {
		tx, err := r.db.BeginTx(ctx, nil)
		if err != nil {
			return err
		}
		var key string
		err = tx.QueryRowContext(ctx, "SELECT storage_key FROM file_cleanup_jobs WHERE next_attempt_at<=now() ORDER BY next_attempt_at FOR UPDATE SKIP LOCKED LIMIT 1").Scan(&key)
		if errors.Is(err, sql.ErrNoRows) {
			tx.Rollback()
			return nil
		}
		if err != nil {
			tx.Rollback()
			return err
		}
		if err = remove(key); err != nil {
			err = required(tx.ExecContext(ctx, "UPDATE file_cleanup_jobs SET attempts=attempts+1,next_attempt_at=now()+interval '5 minutes',last_error_code='remove_failed' WHERE storage_key=$1", key))
		} else {
			err = required(tx.ExecContext(ctx, "DELETE FROM file_cleanup_jobs WHERE storage_key=$1", key))
		}
		if err != nil {
			tx.Rollback()
			return err
		}
		if err = tx.Commit(); err != nil {
			return err
		}
	}
	return nil
}
