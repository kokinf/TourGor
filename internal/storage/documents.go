package storage

import (
	"bytes"
	"errors"
	"image"
	_ "image/jpeg"
	_ "image/png"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/google/uuid"
	"github.com/pdfcpu/pdfcpu/pkg/api"
	pdfmodel "github.com/pdfcpu/pdfcpu/pkg/pdfcpu/model"
)

var ErrFile = errors.New("invalid_file")
var ErrSize = errors.New("file_too_large")

type Documents struct{ path string }

// Настраивает библиотеку перед использованием
func init() { pdfmodel.ConfigPath = "disable" }

// Создаёт экземпляр с переданными зависимостями
func New(path string) (*Documents, error) {
	if err := os.MkdirAll(path, 0700); err != nil {
		return nil, err
	}
	return &Documents{path: path}, nil
}

// Открывает корневой каталог приватного хранилища
func (s *Documents) openRoot() (*os.Root, error) { return os.OpenRoot(s.path) }

// Проверяет канонический идентификатор файла
func keyOK(key string) bool { id, err := uuid.Parse(key); return err == nil && id.String() == key }

// Открывает ресурс с проверкой допустимости
func (s *Documents) Open(key string) (*os.File, error) {
	if !keyOK(key) {
		return nil, ErrFile
	}
	root, err := s.openRoot()
	if err != nil {
		return nil, err
	}
	defer root.Close()
	return root.Open(key)
}

// Идемпотентно удаляет файл из приватного каталога
func (s *Documents) Remove(key string) error {
	if !keyOK(key) {
		return ErrFile
	}
	root, err := s.openRoot()
	if err != nil {
		return err
	}
	defer root.Close()
	for _, name := range []string{key, ".tmp_" + key} {
		if err := root.Remove(name); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
	}
	return nil
}

// Put проверяет ограниченный временный файл перед переносом в приватное хранилище
func (s *Documents) Put(key, name string, input io.Reader, limit int64) (string, int64, error) {
	if !keyOK(key) || !validName(name) {
		return "", 0, ErrFile
	}
	root, err := s.openRoot()
	if err != nil {
		return "", 0, err
	}
	defer root.Close()
	file, err := root.OpenFile(".tmp_"+key, os.O_CREATE|os.O_EXCL|os.O_RDWR, 0600)
	if err != nil {
		return "", 0, err
	}
	defer file.Close()
	count, err := io.Copy(file, io.LimitReader(input, limit+1))
	if err != nil {
		return "", 0, err
	}
	if count > limit {
		return "", 0, ErrSize
	}
	if count == 0 {
		return "", 0, ErrFile
	}
	if _, err = file.Seek(0, 0); err != nil {
		return "", 0, err
	}
	data, err := io.ReadAll(file)
	if err != nil {
		return "", 0, err
	}
	mime, err := Validate(name, data)
	if err != nil {
		return "", 0, err
	}
	if err = file.Sync(); err != nil {
		return "", 0, err
	}
	if err = file.Close(); err != nil {
		return "", 0, err
	}
	if err = os.Rename(filepath.Join(s.path, ".tmp_"+key), filepath.Join(s.path, key)); err != nil {
		return "", 0, err
	}
	return mime, count, nil
}

// Проверяет безопасное имя документа
func validName(name string) bool {
	return len(name) > 0 && len(name) <= 240 && filepath.Base(name) == name && !strings.ContainsAny(name, "/\\\x00\r\n") && name != "." && name != ".."
}

// Проверяет допустимость входных данных
func Validate(name string, data []byte) (mime string, err error) {
	if !validName(name) {
		return "", ErrFile
	}
	ext := strings.ToLower(filepath.Ext(name))
	if ext == ".pdf" {
		if !bytes.HasPrefix(data, []byte("%PDF-")) || !bytes.HasSuffix(bytes.TrimSpace(data), []byte("%%EOF")) {
			return "", ErrFile
		}
		conf := pdfmodel.NewDefaultConfiguration()
		conf.ValidationMode = pdfmodel.ValidationStrict
		conf.Offline = true
		if err = api.Validate(bytes.NewReader(data), conf); err != nil {
			return "", ErrFile
		}
		return "application/pdf", nil
	}
	if ext != ".png" && ext != ".jpg" && ext != ".jpeg" {
		return "", ErrFile
	}
	config, format, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil || config.Width < 1 || config.Height < 1 || int64(config.Width)*int64(config.Height) > 25000000 {
		return "", ErrFile
	}
	if (ext == ".png" && format != "png") || (ext != ".png" && format != "jpeg") {
		return "", ErrFile
	}
	if _, _, err = image.Decode(bytes.NewReader(data)); err != nil {
		return "", ErrFile
	}
	if format == "jpeg" {
		if !bytes.HasSuffix(data, []byte{0xff, 0xd9}) {
			return "", ErrFile
		}
		return "image/jpeg", nil
	}
	if !bytes.HasSuffix(data, []byte{0, 0, 0, 0, 'I', 'E', 'N', 'D', 0xae, 0x42, 0x60, 0x82}) {
		return "", ErrFile
	}
	return "image/png", nil
}
