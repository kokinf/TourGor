package handler

import (
	"errors"

	"mime"
	"net/http"
	"tourgor/internal/config"
	"tourgor/internal/service"
	"tourgor/internal/storage"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
)

type DocumentHandler struct {
	Service *service.Service
	Limits  config.StorageConfig
}

// Возвращает список доступных документов
func (h *DocumentHandler) List(c *gin.Context) {
	id, ok := idParam(c)
	if !ok {
		return
	}
	items, err := h.Service.Documents(c.Request.Context(), CurrentUser(c), id)
	reply(c, 200, gin.H{"items": publicItems(items, PublicDocument), "pagination": PaginationDTO{Page: 1, PageSize: max(h.Limits.MaxDocuments, len(items)), Total: len(items)}, "limits": h.LimitsDTO()}, err)
}

// Возвращает ограничения загрузки для интерфейса
func (h *DocumentHandler) LimitsDTO() gin.H {
	return gin.H{"max_file_bytes": h.Limits.MaxFileBytes, "max_documents": h.Limits.MaxDocuments}
}

// Обрабатывает загрузку приватного документа
func (h *DocumentHandler) Upload(c *gin.Context) {
	var id uuid.UUID
	var ok bool
	if c.Param("id") != "" {
		id, ok = idParam(c)
		if !ok {
			return
		}
	} else {
		var err error
		id, err = uuid.Parse(c.PostForm("passenger_id"))
		if err != nil {
			Error(c, 400, "invalid_id", "Некорректный пассажир", nil)
			return
		}
	}
	if err := c.Request.ParseMultipartForm(1 << 20); err != nil {
		var large *http.MaxBytesError
		if errors.As(err, &large) {
			Error(c, 413, "body_too_large", "Превышен размер файла", nil)
		} else {
			Error(c, 400, "invalid_multipart", "Не удалось прочитать форму", nil)
		}
		return
	}
	if c.Request.MultipartForm != nil {
		defer c.Request.MultipartForm.RemoveAll()
	}
	header, err := c.FormFile("document")
	if err != nil {
		Error(c, 422, "validation_error", "Выберите файл", nil)
		return
	}
	if header.Size > h.Limits.MaxFileBytes {
		Error(c, 413, "file_too_large", "Превышен размер файла", nil)
		return
	}
	file, err := header.Open()
	if err != nil {
		ServiceError(c, err)
		return
	}
	defer file.Close()
	_, parameters, _ := mime.ParseMediaType(header.Header.Get("Content-Disposition"))
	d, err := h.Service.UploadPrivateDocument(c.Request.Context(), CurrentUser(c), id, c.PostForm("doc_type"), parameters["filename"], file)
	if errors.Is(err, storage.ErrFile) {
		Error(c, 415, "invalid_file", "Нужен неповреждённый PDF, JPEG или PNG с корректным именем файла", nil)
		return
	}
	if errors.Is(err, storage.ErrSize) {
		Error(c, 413, "file_too_large", "Превышен размер файла", nil)
		return
	}
	reply(c, 201, PublicDocument(d), err)
}

// Проверяет доступ и выдаёт документ вложением
func (h *DocumentHandler) Download(c *gin.Context) {
	id, ok := idParam(c)
	if !ok {
		return
	}
	d, file, err := h.Service.DownloadPrivateDocument(c.Request.Context(), CurrentUser(c), id, c.Query("reason"), c.GetString("request_id"))
	if err != nil {
		ServiceError(c, err)
		return
	}
	defer file.Close()
	c.Header("Cache-Control", "private, no-store")
	c.Header("X-Content-Type-Options", "nosniff")
	c.Header("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": d.OriginalFilename}))
	c.DataFromReader(200, d.SizeBytes, d.MIMEType, file, nil)
}

// Закрывает доступ к удалённому документу
func (h *DocumentHandler) Delete(c *gin.Context) {
	id, ok := idParam(c)
	if !ok {
		return
	}
	reply(c, 204, nil, h.Service.DeletePrivateDocument(c.Request.Context(), CurrentUser(c), id))
}
