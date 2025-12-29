package model

import (
	"time"

	"github.com/google/uuid"
)

type Document struct {
	ID          uuid.UUID `db:"id" json:"id"`
	PassengerID uuid.UUID `db:"passenger_id" json:"passenger_id"`
	DocType     string    `db:"doc_type" json:"doc_type"`
	FilePath    string    `db:"file_path" json:"file_path"`
	FileName    string    `db:"file_name" json:"file_name"`
	UploadedAt  time.Time `db:"uploaded_at" json:"uploaded_at"`
}
