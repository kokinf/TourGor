package storage

import (
	"bytes"
	"errors"
	"fmt"
	"image"
	"image/png"
	"os"
	"testing"

	"github.com/google/uuid"
)

// Проверяет проверку и очистку приватных файлов
func TestPrivateStorageValidationAndCleanup(t *testing.T) {
	var pngData bytes.Buffer
	if err := png.Encode(&pngData, image.NewRGBA(image.Rect(0, 0, 2, 2))); err != nil {
		t.Fatal(err)
	}
	store, err := New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	key := uuid.NewString()
	mime, count, err := store.Put(key, "synthetic.png", bytes.NewReader(pngData.Bytes()), 1024)
	if err != nil || mime != "image/png" || count == 0 {
		t.Fatal(mime, count, err)
	}
	file, err := store.Open(key)
	if err != nil {
		t.Fatal(err)
	}
	file.Close()
	for _, name := range []string{"../x.png", "a\\x.png", "x.html", "x.pdf", "x.jpg"} {
		if _, err = Validate(name, pngData.Bytes()); !errors.Is(err, ErrFile) {
			t.Fatalf("accepted %s", name)
		}
	}
	if _, err = Validate("x.png", []byte("<html>script</html>")); !errors.Is(err, ErrFile) {
		t.Fatal("accepted HTML")
	}
	if _, err = Validate("x.png", pngData.Bytes()[:20]); !errors.Is(err, ErrFile) {
		t.Fatal("accepted corrupt PNG")
	}
	if _, _, err = store.Put(uuid.NewString(), "large.png", bytes.NewReader(pngData.Bytes()), 1); !errors.Is(err, ErrSize) {
		t.Fatal("size limit")
	}
	for range 2 {
		if err = store.Remove(key); err != nil {
			t.Fatal(err)
		}
	}
	if _, err = store.Open(key); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("file remained")
	}
	if _, err = store.Open("../outside"); !errors.Is(err, ErrFile) {
		t.Fatal("accepted storage traversal")
	}
}

// Проверяет проверку демонстрационного PDF
func TestSyntheticPDFValidation(t *testing.T) {
	var data bytes.Buffer
	data.WriteString("%PDF-1.4\n")
	offsets := []int{0}
	for i, body := range []string{"<< /Type /Catalog /Pages 2 0 R >>", "<< /Type /Pages /Kids [3 0 R] /Count 1 >>", "<< /Type /Page /Parent 2 0 R /MediaBox [0 0 100 100] /Resources << >> >>"} {
		offsets = append(offsets, data.Len())
		fmt.Fprintf(&data, "%d 0 obj\n%s\nendobj\n", i+1, body)
	}
	xref := data.Len()
	data.WriteString("xref\n0 4\n0000000000 65535 f \n")
	for _, offset := range offsets[1:] {
		fmt.Fprintf(&data, "%010d 00000 n \n", offset)
	}
	fmt.Fprintf(&data, "trailer\n<< /Size 4 /Root 1 0 R >>\nstartxref\n%d\n%%%%EOF\n", xref)
	if mime, err := Validate("synthetic.pdf", data.Bytes()); err != nil || mime != "application/pdf" {
		t.Fatalf("valid synthetic PDF: %s %v", mime, err)
	}
	if _, err := Validate("corrupt.pdf", []byte("%PDF-1.4\nnot-a-document\n%%EOF")); !errors.Is(err, ErrFile) {
		t.Fatal("accepted corrupt PDF")
	}
}
