package service

import (
	"context"
	"io"
	"os"
	"tourgor/internal/config"
	"tourgor/internal/model"

	"github.com/google/uuid"
)

type DocumentStorage interface {
	Put(string, string, io.Reader, int64) (string, int64, error)
	Open(string) (*os.File, error)
	Remove(string) error
}

// Подключает приватное хранилище и ограничения
func (s *Service) SetDocumentStorage(files DocumentStorage, limits config.StorageConfig) {
	s.files = files
	s.fileLimits = limits
}

// Возвращает документы доступного пассажира
func (s *Service) Documents(ctx context.Context, actor *model.User, person uuid.UUID) ([]model.PrivateDocument, error) {
	if err := role(actor, "client"); err != nil {
		return nil, err
	}
	return s.repo.Product.Documents(ctx, actor.ID, person)
}

// UploadPrivateDocument проверяет и сохраняет приватный документ
func (s *Service) UploadPrivateDocument(ctx context.Context, actor *model.User, person uuid.UUID, docType, name string, reader io.Reader) (model.PrivateDocument, error) {
	d := model.PrivateDocument{ID: uuid.New(), PassengerID: person, DocType: docType, OriginalFilename: name, UploadedAt: s.now().UTC(), StorageKey: uuid.NewString()}
	if err := role(actor, "client"); err != nil {
		return d, err
	}
	if docType != "passport" && docType != "international_passport" && docType != "other" {
		return d, invalid("doc_type", "Неизвестный тип документа")
	}
	if _, err := s.repo.Product.Person(ctx, actor.ID, person); err != nil {
		return d, err
	}
	if err := s.repo.Product.PrepareFile(ctx, d.StorageKey); err != nil {
		return d, err
	}
	mime, size, err := s.files.Put(d.StorageKey, name, reader, s.fileLimits.MaxFileBytes)
	if err != nil {
		_ = s.files.Remove(d.StorageKey)
		return d, err
	}
	d.MIMEType = mime
	d.SizeBytes = size
	if err = s.repo.Product.SaveDocument(ctx, actor.ID, d, s.fileLimits.MaxDocuments); err != nil {
		_ = s.files.Remove(d.StorageKey)
		return d, err
	}
	return d, nil
}

// DownloadPrivateDocument проверяет доступ и открывает приватный документ
func (s *Service) DownloadPrivateDocument(ctx context.Context, actor *model.User, id uuid.UUID, reason, requestID string) (model.PrivateDocument, *os.File, error) {
	if err := role(actor, "client", "admin"); err != nil {
		return model.PrivateDocument{}, nil, err
	}
	if actor.Role == "admin" && !textLength(reason, 5, 500) {
		return model.PrivateDocument{}, nil, invalid("reason", "Причина: 5–500 символов")
	}
	d, err := s.repo.Product.DownloadDocument(ctx, actor, id, reason, requestID)
	if err != nil {
		return d, nil, err
	}
	file, err := s.files.Open(d.StorageKey)
	return d, file, err
}

// Закрывает доступ к документу владельца
func (s *Service) DeletePrivateDocument(ctx context.Context, actor *model.User, id uuid.UUID) error {
	if err := role(actor, "client"); err != nil {
		return err
	}
	return s.repo.Product.DeleteDocument(ctx, actor.ID, id)
}

// Выполняет ожидающие задачи очистки файлов
func (s *Service) CleanFiles(ctx context.Context) error {
	return s.repo.Product.CleanFiles(ctx, s.files.Remove)
}
