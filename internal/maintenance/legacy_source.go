package maintenance

import (
	"errors"
	"os"
	"path/filepath"
)

var ErrLegacySource = errors.New("legacy_source_unavailable")

// Открывает проверенный источник внутри заданного каталога
func OpenLegacySource(directory, relative string) (*os.File, error) {
	if directory == "" || !filepath.IsLocal(relative) {
		return nil, ErrLegacySource
	}
	root, err := os.OpenRoot(directory)
	if err != nil {
		return nil, ErrLegacySource
	}
	defer root.Close()
	info, err := root.Lstat(relative)
	if err != nil || !info.Mode().IsRegular() {
		return nil, ErrLegacySource
	}
	file, err := root.Open(relative)
	if err != nil {
		return nil, ErrLegacySource
	}
	info, err = file.Stat()
	if err != nil || !info.Mode().IsRegular() {
		file.Close()
		return nil, ErrLegacySource
	}
	return file, nil
}
