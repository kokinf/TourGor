package maintenance

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"testing"
)

// Проверяет защиту от недопустимой операции
func TestLegacySourceCannotEscapeDeclaredRoot(t *testing.T) {
	root := t.TempDir()
	outside := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "synthetic.png"), []byte("synthetic"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(outside, "private.txt"), []byte("outside marker"), 0600); err != nil {
		t.Fatal(err)
	}
	file, err := OpenLegacySource(root, "synthetic.png")
	if err != nil {
		t.Fatal(err)
	}
	data, err := io.ReadAll(file)
	file.Close()
	if err != nil || string(data) != "synthetic" {
		t.Fatal("regular source unreadable")
	}
	for _, name := range []string{"", "../private.txt", filepath.Join(outside, "private.txt"), "missing.png", "."} {
		if file, err := OpenLegacySource(root, name); !errors.Is(err, ErrLegacySource) {
			if file != nil {
				file.Close()
			}
			t.Fatal("unsafe/missing source accepted", name)
		}
	}
	if err = os.Symlink(filepath.Join(outside, "private.txt"), filepath.Join(root, "escape.png")); err != nil {
		t.Log("symlink creation unavailable on this host")
		return
	}
	if file, err := OpenLegacySource(root, "escape.png"); !errors.Is(err, ErrLegacySource) {
		if file != nil {
			file.Close()
		}
		t.Fatal("symlink source accepted")
	}
}
