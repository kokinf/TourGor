//go:build integration

package app

import (
	"bytes"
	"context"
	"errors"
	"image"
	"image/png"
	"io"
	"os"
	"sync"
	"testing"
	"time"
	"tourgor/internal/config"
	"tourgor/internal/repository"
	"tourgor/internal/storage"

	"github.com/google/uuid"
)

// Подготавливает старую запись документа для проверки
func legacyDocument(t *testing.T, f *reservationFixture) uuid.UUID {
	t.Helper()
	var id uuid.UUID
	if err := f.db.QueryRow(`INSERT INTO documents(passenger_id,doc_type,file_path,file_name,uploaded_at) VALUES($1,'old_type','../../must-never-be-opened','old-name.pdf','2001-02-03 04:05:06') RETURNING id`, f.selection.PassengerIDs[0]).Scan(&id); err != nil {
		t.Fatal(err)
	}
	return id
}

// Подготавливает проверяемые исходные файлы
func legacyDocumentFiles(t *testing.T, f *reservationFixture) (*storage.Documents, config.StorageConfig, []byte) {
	t.Helper()
	limits := config.StorageConfig{Root: t.TempDir(), MaxFileBytes: 10 << 20, MaxDocuments: 10}
	files, err := storage.New(limits.Root)
	if err != nil {
		t.Fatal(err)
	}
	f.s.SetDocumentStorage(files, limits)
	var data bytes.Buffer
	if err = png.Encode(&data, image.NewRGBA(image.Rect(0, 0, 2, 2))); err != nil {
		t.Fatal(err)
	}
	return files, limits, data.Bytes()
}

// Проверяет правила обработки документов
func TestLegacyDocumentImportPreservesOwnerBytesAndTimestamp(t *testing.T) {
	f := reservationSetup(t)
	ctx := context.Background()
	id := legacyDocument(t, f)
	_, limits, data := legacyDocumentFiles(t, f)
	if _, err := f.s.ImportLegacyDocument(ctx, id, f.staff.ID, "passport", "synthetic.png", bytes.NewReader(data)); !errors.Is(err, repository.ErrNotFound) {
		t.Fatal("wrong owner accepted", err)
	}
	entries, err := os.ReadDir(limits.Root)
	if err != nil || len(entries) != 0 {
		t.Fatal("wrong owner wrote private file", err)
	}
	d, err := f.s.ImportLegacyDocument(ctx, id, f.client.ID, "passport", "synthetic.png", bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	if d.SizeBytes != int64(len(data)) || d.MIMEType != "image/png" || !d.UploadedAt.Equal(time.Date(2001, 2, 3, 4, 5, 6, 0, time.UTC)) {
		t.Fatal("legacy metadata not preserved/verified")
	}
	_, file, err := f.s.DownloadPrivateDocument(ctx, f.client, id, "", "")
	if err != nil {
		t.Fatal(err)
	}
	actual, err := io.ReadAll(file)
	file.Close()
	if err != nil || !bytes.Equal(actual, data) {
		t.Fatal("imported bytes differ")
	}
	if _, _, err = f.s.DownloadPrivateDocument(ctx, f.staff, id, "", ""); err == nil {
		t.Fatal("staff acquired private access")
	}
	var active bool
	var count int
	if err = f.db.QueryRow(`SELECT state='active' AND file_path IS NULL AND file_name IS NULL,(SELECT count(*) FROM audit_events WHERE entity_id=$1 AND action='migration.document_imported') FROM documents WHERE id=$1`, id).Scan(&active, &count); err != nil || !active || count != 1 {
		t.Fatal("legacy activation/audit incomplete", err)
	}
	if _, err = f.s.ImportLegacyDocument(ctx, id, f.client.ID, "passport", "synthetic.png", bytes.NewReader(data)); !errors.Is(err, repository.ErrNotFound) {
		t.Fatal("repeat overwrote imported document", err)
	}
	entries, err = os.ReadDir(limits.Root)
	if err != nil || len(entries) != 1 {
		t.Fatal("repeat created duplicate file", err)
	}
	report, err := f.s.LegacyReport(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, issue := range report.Issues {
		if issue.ID == id {
			t.Fatal("successful import still reported unavailable")
		}
	}
}

// Проверяет правила обработки документов
func TestLegacyDocumentInvalidSourceAndAuditFailureStayUnavailable(t *testing.T) {
	f := reservationSetup(t)
	ctx := context.Background()
	id := legacyDocument(t, f)
	files, limits, data := legacyDocumentFiles(t, f)
	for _, input := range []struct {
		name string
		data []byte
	}{
		{"../escape.png", data}, {"synthetic.html", []byte("<html>synthetic</html>")}, {"synthetic.png", []byte{}}, {"synthetic.png", []byte("damaged")},
	} {
		if _, err := f.s.ImportLegacyDocument(ctx, id, f.client.ID, "passport", input.name, bytes.NewReader(input.data)); !errors.Is(err, storage.ErrFile) {
			t.Fatal("invalid legacy file accepted", err)
		}
	}
	limits.MaxFileBytes = 1
	f.s.SetDocumentStorage(files, limits)
	if _, err := f.s.ImportLegacyDocument(ctx, id, f.client.ID, "passport", "synthetic.png", bytes.NewReader(data)); !errors.Is(err, storage.ErrSize) {
		t.Fatal("legacy size limit ignored", err)
	}
	limits.MaxFileBytes = 10 << 20
	f.s.SetDocumentStorage(files, limits)
	if _, err := f.db.Exec(`ALTER TABLE audit_events ADD CONSTRAINT synthetic_import_failure CHECK(action<>'migration.document_imported')`); err != nil {
		t.Fatal(err)
	}
	d, err := f.s.ImportLegacyDocument(ctx, id, f.client.ID, "passport", "synthetic.png", bytes.NewReader(data))
	if err == nil {
		t.Fatal("audit failure ignored")
	}
	if file, err := files.Open(d.StorageKey); !errors.Is(err, os.ErrNotExist) {
		if file != nil {
			file.Close()
		}
		t.Fatal("failed import left private copy", err)
	}
	var unavailable bool
	if err = f.db.QueryRow(`SELECT state='unavailable' AND storage_key IS NULL AND file_path='../../must-never-be-opened' FROM documents WHERE id=$1`, id).Scan(&unavailable); err != nil || !unavailable {
		t.Fatal("failed import activated/changed old metadata", err)
	}
	if _, _, err = f.s.DownloadPrivateDocument(ctx, f.client, id, "", ""); !errors.Is(err, repository.ErrNotFound) {
		t.Fatal("failed import downloadable", err)
	}
	if _, err = f.db.Exec(`UPDATE file_cleanup_jobs SET next_attempt_at=now()`); err != nil {
		t.Fatal(err)
	}
	if err = f.s.CleanFiles(ctx); err != nil {
		t.Fatal(err)
	}
	if err = f.s.CleanFiles(ctx); err != nil {
		t.Fatal("cleanup retry failed", err)
	}
	entries, err := os.ReadDir(limits.Root)
	if err != nil || len(entries) != 0 {
		t.Fatal("failed imports left orphan files", err)
	}
}

// Проверяет корректность конкурентных операций
func TestConcurrentLegacyDocumentImportsRespectPassengerLimit(t *testing.T) {
	f := reservationSetup(t)
	ctx := context.Background()
	first := legacyDocument(t, f)
	second := legacyDocument(t, f)
	_, limits, data := legacyDocumentFiles(t, f)
	limits.MaxDocuments = 1
	files, err := storage.New(limits.Root)
	if err != nil {
		t.Fatal(err)
	}
	f.s.SetDocumentStorage(files, limits)
	results := make(chan error, 2)
	var wg sync.WaitGroup
	for _, id := range []uuid.UUID{first, second} {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := f.s.ImportLegacyDocument(ctx, id, f.client.ID, "passport", "synthetic.png", bytes.NewReader(data))
			results <- err
		}()
	}
	wg.Wait()
	close(results)
	success, limited := 0, 0
	for err := range results {
		if err == nil {
			success++
		} else if conflictCode(err, "document_limit") {
			limited++
		} else {
			t.Fatal(err)
		}
	}
	if success != 1 || limited != 1 {
		t.Fatal("concurrent import exceeded active document limit", success, limited)
	}
	entries, err := os.ReadDir(limits.Root)
	if err != nil || len(entries) != 1 {
		t.Fatal("failed concurrent import left duplicate file", err)
	}
}

// Проверяет корректность конкурентных операций
func TestConcurrentLegacyDocumentRepeatCreatesOnePrivateCopy(t *testing.T) {
	f := reservationSetup(t)
	ctx := context.Background()
	id := legacyDocument(t, f)
	_, limits, data := legacyDocumentFiles(t, f)
	results := make(chan error, 2)
	var wg sync.WaitGroup
	for range 2 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := f.s.ImportLegacyDocument(ctx, id, f.client.ID, "passport", "synthetic.png", bytes.NewReader(data))
			results <- err
		}()
	}
	wg.Wait()
	close(results)
	success, already := 0, 0
	for err := range results {
		if err == nil {
			success++
		} else if errors.Is(err, repository.ErrNotFound) || conflictCode(err, "legacy_document_already_imported") {
			already++
		} else {
			t.Fatal(err)
		}
	}
	if success != 1 || already != 1 {
		t.Fatal("same document imported twice", success, already)
	}
	entries, err := os.ReadDir(limits.Root)
	if err != nil || len(entries) != 1 {
		t.Fatal("same-document race left duplicate files", err)
	}
	var audit int
	if err = f.db.QueryRow(`SELECT count(*) FROM audit_events WHERE entity_id=$1 AND action='migration.document_imported'`, id).Scan(&audit); err != nil || audit != 1 {
		t.Fatal("same-document race duplicated audit", err)
	}
}
