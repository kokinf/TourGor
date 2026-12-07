package repository

import (
	"context"
	"database/sql"
	"errors"
	"tourgor/internal/model"

	"github.com/google/uuid"
)

// Возвращает метаданные старого документа для сверки
func (r *ProductRepository) LegacyDocument(ctx context.Context, id, owner uuid.UUID) (model.PrivateDocument, error) {
	var d model.PrivateDocument
	err := r.db.QueryRowContext(ctx, `SELECT d.id,d.passenger_id,d.uploaded_at AT TIME ZONE 'UTC'
 FROM documents d JOIN passengers p ON p.id=d.passenger_id JOIN users u ON u.id=p.user_id
 WHERE d.id=$1 AND p.user_id=$2 AND u.role='client' AND p.deleted_at IS NULL
 AND d.state='unavailable' AND d.storage_key IS NULL AND d.file_path IS NOT NULL AND d.uploaded_at IS NOT NULL`, id, owner).Scan(&d.ID, &d.PassengerID, &d.UploadedAt)
	if errors.Is(err, sql.ErrNoRows) {
		err = ErrNotFound
	}
	return d, err
}

// Переносит проверенный файл в приватное хранилище
func (r *ProductRepository) ImportLegacyDocument(ctx context.Context, owner uuid.UUID, d model.PrivateDocument, limit int) error {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var person uuid.UUID
	err = tx.QueryRowContext(ctx, `SELECT p.id FROM passengers p JOIN users u ON u.id=p.user_id WHERE p.id=$1 AND p.user_id=$2 AND p.deleted_at IS NULL AND u.role='client' FOR UPDATE OF p`, d.PassengerID, owner).Scan(&person)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrNotFound
	}
	if err != nil {
		return err
	}
	var state string
	var key sql.NullString
	err = tx.QueryRowContext(ctx, `SELECT state,storage_key FROM documents WHERE id=$1 AND passenger_id=$2 AND file_path IS NOT NULL FOR UPDATE`, d.ID, person).Scan(&state, &key)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrNotFound
	}
	if err != nil {
		return err
	}
	if state != "unavailable" || key.Valid {
		return &Conflict{"legacy_document_already_imported"}
	}
	var count int
	if err = tx.QueryRowContext(ctx, `SELECT count(*) FROM documents WHERE passenger_id=$1 AND state='active'`, person).Scan(&count); err != nil {
		return err
	}
	if count >= limit {
		return &Conflict{"document_limit"}
	}
	if err = required(tx.ExecContext(ctx, `UPDATE documents SET doc_type=$2,storage_key=$3,original_filename=$4,mime_type=$5,size_bytes=$6,state='active',file_path=NULL,file_name=NULL WHERE id=$1`, d.ID, d.DocType, d.StorageKey, d.OriginalFilename, d.MIMEType, d.SizeBytes)); err != nil {
		return err
	}
	if err = required(tx.ExecContext(ctx, `DELETE FROM file_cleanup_jobs WHERE storage_key=$1`, d.StorageKey)); err != nil {
		return err
	}
	if err = audit(ctx, tx, uuid.Nil, "migration.document_imported", "document", d.ID, "CLI verified legacy file owner/type/content", "", map[string]any{"owner_id": owner, "passenger_id": person, "size_bytes": d.SizeBytes, "mime_type": d.MIMEType}); err != nil {
		return err
	}
	return tx.Commit()
}
