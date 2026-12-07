package service

import (
	"context"
	"io"
	"tourgor/internal/model"

	"github.com/google/uuid"
)

// ImportLegacyDocument доступна только через CLI и не открывает путь из БД
func (s *Service) ImportLegacyDocument(ctx context.Context, id, owner uuid.UUID, kind, name string, reader io.Reader) (model.PrivateDocument, error) {
	if id == uuid.Nil || owner == uuid.Nil {
		return model.PrivateDocument{}, invalid("document", "Укажите документ и подтверждённого владельца")
	}
	if kind != "passport" && kind != "international_passport" && kind != "other" {
		return model.PrivateDocument{}, invalid("doc_type", "Неизвестный тип документа")
	}
	d, err := s.repo.Product.LegacyDocument(ctx, id, owner)
	if err != nil {
		return d, err
	}
	d.DocType = kind
	d.OriginalFilename = name
	d.StorageKey = uuid.NewString()
	if err = s.repo.Product.PrepareFile(ctx, d.StorageKey); err != nil {
		return d, err
	}
	d.MIMEType, d.SizeBytes, err = s.files.Put(d.StorageKey, name, reader, s.fileLimits.MaxFileBytes)
	if err == nil {
		err = s.repo.Product.ImportLegacyDocument(ctx, owner, d, s.fileLimits.MaxDocuments)
	}
	if err != nil {
		_ = s.files.Remove(d.StorageKey)
		return d, err
	}
	return d, nil
}
