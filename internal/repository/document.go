package repository

import (
	"database/sql"
	"tourgor/internal/model"

	"github.com/google/uuid"
)

type DocumentRepository struct {
	db *sql.DB
}

func NewDocumentRepository(db *sql.DB) *DocumentRepository {
	return &DocumentRepository{db: db}
}

func (r *DocumentRepository) CreateDocument(d model.Document) error {
	_, err := r.db.Exec(`
		INSERT INTO documents (id, passenger_id, doc_type, file_path, file_name)
		VALUES ($1, $2, $3, $4, $5)`,
		d.ID, d.PassengerID, d.DocType, d.FilePath, d.FileName)
	return err
}

func (r *DocumentRepository) GetDocumentsByPassengerID(passengerID string) ([]model.Document, error) {
	passengerIDUuid, err := uuid.Parse(passengerID)
	if err != nil {
		return nil, err
	}

	rows, err := r.db.Query(`
		SELECT id, passenger_id, doc_type, file_path, file_name, uploaded_at
		FROM documents WHERE passenger_id = $1`, passengerIDUuid)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var docs []model.Document
	for rows.Next() {
		var d model.Document
		if err := rows.Scan(&d.ID, &d.PassengerID, &d.DocType, &d.FilePath, &d.FileName, &d.UploadedAt); err != nil {
			return nil, err
		}
		docs = append(docs, d)
	}
	return docs, nil
}
