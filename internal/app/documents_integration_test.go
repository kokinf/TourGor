//go:build integration

package app

import (
	"bytes"
	"context"
	"errors"
	"image"
	"image/png"
	"os"
	"strings"
	"testing"
	"tourgor/internal/model"
	"tourgor/internal/repository"
	"tourgor/internal/service"
	"tourgor/internal/storage"

	"github.com/google/uuid"
)

// Проверяет права владельца данных
func TestPrivateDocumentsOwnershipAndCleanup(t *testing.T) {
	db, cfg := postgresFixture(t, false)
	ctx := context.Background()
	cfg.Storage.Root = t.TempDir()
	cfg.Storage.MaxDocuments = 1
	s := service.New(repository.New(db), 4)
	files, err := storage.New(cfg.Storage.Root)
	if err != nil {
		t.Fatal(err)
	}
	s.SetDocumentStorage(files, cfg.Storage)
	var actors []*model.User
	for _, email := range []string{"a@synthetic.test", "b@synthetic.test"} {
		if err = s.RegisterClient(ctx, email, "Synthetic Client", "Synthetic-password-123"); err != nil {
			t.Fatal(err)
		}
		actor, e := s.UniversalLogin(ctx, email, "Synthetic-password-123")
		if e != nil {
			t.Fatal(e)
		}
		actors = append(actors, actor)
	}
	person, err := s.SavePerson(ctx, actors[0], model.Person{FullName: "Synthetic Person", BirthDate: "2000-01-01", Citizenship: "Россия"}, true)
	if err != nil {
		t.Fatal(err)
	}
	var data bytes.Buffer
	_ = png.Encode(&data, image.NewRGBA(image.Rect(0, 0, 2, 2)))
	doc, err := s.UploadPrivateDocument(ctx, actors[0], person.ID, "passport", "synthetic.png", bytes.NewReader(data.Bytes()))
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err = s.DownloadPrivateDocument(ctx, actors[1], doc.ID, "", ""); !errors.Is(err, repository.ErrNotFound) {
		t.Fatalf("foreign download: %v", err)
	}
	if err = s.DeletePrivateDocument(ctx, actors[1], doc.ID); !errors.Is(err, repository.ErrNotFound) {
		t.Fatalf("foreign delete: %v", err)
	}
	_, file, err := s.DownloadPrivateDocument(ctx, actors[0], doc.ID, "", "")
	if err != nil {
		t.Fatal(err)
	}
	file.Close()
	router, err := newRouter(db, cfg)
	if err != nil {
		t.Fatal(err)
	}
	browser := &testBrowser{t: t, router: router, origin: cfg.Auth.Origin}
	browser.login("a@synthetic.test", "Synthetic-password-123")
	download := browser.request("GET", "/api/v1/documents/"+doc.ID.String()+"/download", "", 200)
	if download.Header().Get("Cache-Control") != "private, no-store" || download.Header().Get("X-Content-Type-Options") != "nosniff" || download.Header().Get("Content-Disposition") == "" {
		t.Fatal("download headers")
	}
	outsider := &testBrowser{t: t, router: router, origin: cfg.Auth.Origin}
	outsider.login("b@synthetic.test", "Synthetic-password-123")
	outsider.request("GET", "/api/v1/passengers/"+person.ID.String()+"/documents", "", 404)
	outsider.request("PATCH", "/api/v1/passengers/"+person.ID.String(), `{}`, 404)
	outsider.request("DELETE", "/api/v1/passengers/"+person.ID.String(), "", 404)
	outsider.request("GET", "/api/v1/documents/"+doc.ID.String()+"/download", "", 404)
	outsider.request("DELETE", "/api/v1/documents/"+doc.ID.String(), "", 404)
	if err = s.CreateStaff(ctx, "manager@synthetic.test", "Synthetic Manager", "Synthetic-password-123", "manager"); err != nil {
		t.Fatal(err)
	}
	manager := &testBrowser{t: t, router: router, origin: cfg.Auth.Origin}
	manager.login("manager@synthetic.test", "Synthetic-password-123")
	manager.request("GET", "/api/v1/documents/"+doc.ID.String()+"/download?reason=Synthetic+reason", "", 403)
	manager.request("PATCH", "/api/v1/admin/users/"+actors[0].ID.String(), `{"role":"admin"}`, 403)
	manager.request("POST", "/api/v1/admin/tours", `{}`, 403)
	manager.request("POST", "/api/v1/bookings", `{}`, 403)
	manager.request("GET", "/api/v1/staff/tours", "", 200)
	if err = s.CreateStaff(ctx, "admin@synthetic.test", "Synthetic Admin", "Synthetic-password-123", "admin"); err != nil {
		t.Fatal(err)
	}
	admin, e := s.UniversalLogin(ctx, "admin@synthetic.test", "Synthetic-password-123")
	if e != nil {
		t.Fatal(e)
	}
	if _, _, err = s.DownloadPrivateDocument(ctx, admin, doc.ID, "Synthetic reason", ""); !errors.Is(err, repository.ErrNotFound) {
		t.Fatal("admin gained implicit permission")
	}
	administrator := &testBrowser{t: t, router: router, origin: cfg.Auth.Origin}
	administrator.login("admin@synthetic.test", "Synthetic-password-123")
	administrator.request("GET", "/api/v1/documents/"+doc.ID.String()+"/download?reason=Synthetic+reason", "", 404)
	if err = s.DocumentPermission(ctx, admin.ID, true); err != nil {
		t.Fatal(err)
	}
	for _, reason := range []string{"", "four", strings.Repeat("x", 501)} {
		administrator.request("GET", "/api/v1/documents/"+doc.ID.String()+"/download?reason="+reason, "", 422)
	}
	_, privileged, err := s.DownloadPrivateDocument(ctx, admin, doc.ID, "Synthetic reason", "request-test")
	if err != nil {
		t.Fatal(err)
	}
	privileged.Close()
	var audits int
	if err = db.QueryRow("SELECT count(*) FROM audit_events WHERE action='document.downloaded' AND entity_id=$1", doc.ID).Scan(&audits); err != nil || audits != 1 {
		t.Fatal("missing admin download audit")
	}
	var exactAudit bool
	if err = db.QueryRow(`SELECT actor_id=$2 AND reason='Synthetic reason' AND request_id='request-test' AND created_at IS NOT NULL FROM audit_events WHERE action='document.downloaded' AND entity_id=$1`, doc.ID, admin.ID).Scan(&exactAudit); err != nil || !exactAudit {
		t.Fatal("admin download audit omitted actor/reason/time/correlation", err)
	}
	if _, err = s.UploadPrivateDocument(ctx, actors[0], person.ID, "passport", "second.png", bytes.NewReader(data.Bytes())); err == nil {
		t.Fatal("document count limit")
	}
	if err = s.DeletePrivateDocument(ctx, actors[0], doc.ID); err != nil {
		t.Fatal(err)
	}
	if _, _, err = s.DownloadPrivateDocument(ctx, actors[0], doc.ID, "", ""); !errors.Is(err, repository.ErrNotFound) {
		t.Fatal("deleted download allowed")
	}
	if err = repository.New(db).Product.CleanFiles(ctx, func(string) error { return errors.New("synthetic remove failure") }); err != nil {
		t.Fatal(err)
	}
	var attempts int
	if err = db.QueryRow("SELECT attempts FROM file_cleanup_jobs WHERE storage_key=$1", doc.StorageKey).Scan(&attempts); err != nil || attempts != 1 {
		t.Fatal("cleanup failure was not retained")
	}
	if _, err = db.Exec("UPDATE file_cleanup_jobs SET next_attempt_at=now() WHERE storage_key=$1", doc.StorageKey); err != nil {
		t.Fatal(err)
	}
	if err = s.CleanFiles(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err = files.Open(doc.StorageKey); err == nil {
		t.Fatal("cleanup did not remove file")
	}
	if _, err = files.Open(uuid.NewString()); err == nil {
		t.Fatal("unexpected file")
	}
	b := &testBrowser{t: t, router: router, origin: cfg.Auth.Origin}
	b.request("GET", "/uploads/synthetic.png", "", 404)
}

type documentRemovalFailure struct{ *storage.Documents }

// Идемпотентно удаляет файл из приватного каталога
func (documentRemovalFailure) Remove(string) error { return errors.New("synthetic removal failure") }

// Проверяет валидацию загружаемых документов
func TestUploadMetadataFailureRemovesOrQueuesThePrivateFile(t *testing.T) {
	for _, failRemoval := range []bool{false, true} {
		t.Run(map[bool]string{false: "immediate removal", true: "queued recovery"}[failRemoval], func(t *testing.T) {
			f := reservationSetup(t)
			ctx := context.Background()
			files, limits, data := legacyDocumentFiles(t, f)
			if failRemoval {
				f.s.SetDocumentStorage(documentRemovalFailure{files}, limits)
			}
			if _, err := f.db.Exec(`ALTER TABLE documents ADD CONSTRAINT synthetic_upload_failure CHECK(original_filename<>'failed.png')`); err != nil {
				t.Fatal(err)
			}
			d, err := f.s.UploadPrivateDocument(ctx, f.client, f.selection.PassengerIDs[0], "passport", "failed.png", bytes.NewReader(data))
			if err == nil {
				t.Fatal("metadata failure was ignored")
			}
			var documents, jobs int
			if err = f.db.QueryRow(`SELECT (SELECT count(*) FROM documents),(SELECT count(*) FROM file_cleanup_jobs WHERE storage_key=$1)`, d.StorageKey).Scan(&documents, &jobs); err != nil || documents != 0 || jobs != 1 {
				t.Fatal("metadata failure lost recovery job or persisted document", err)
			}
			entries, err := os.ReadDir(limits.Root)
			wantFiles := 0
			if failRemoval {
				wantFiles = 1
			}
			if err != nil || len(entries) != wantFiles {
				t.Fatal("unexpected private files after failed metadata", err)
			}
			if _, _, err = f.s.DownloadPrivateDocument(ctx, f.client, d.ID, "", ""); !errors.Is(err, repository.ErrNotFound) {
				t.Fatal("failed upload became downloadable", err)
			}
			f.s.SetDocumentStorage(files, limits)
			if _, err = f.db.Exec("UPDATE file_cleanup_jobs SET next_attempt_at=now()"); err != nil {
				t.Fatal(err)
			}
			for range 2 {
				if err = f.s.CleanFiles(ctx); err != nil {
					t.Fatal(err)
				}
			}
			entries, err = os.ReadDir(limits.Root)
			if err != nil || len(entries) != 0 {
				t.Fatal("recovery left orphan file", err)
			}
			if err = f.db.QueryRow("SELECT count(*) FROM file_cleanup_jobs").Scan(&jobs); err != nil || jobs != 0 {
				t.Fatal("recovery job did not finish", err)
			}
		})
	}
}

// Проверяет права владельца данных
func TestPassengerOwnershipAndFutureBookingDeletion(t *testing.T) {
	f := reservationSetup(t)
	ctx := context.Background()
	files, limits, data := legacyDocumentFiles(t, f)
	personID := f.selection.PassengerIDs[0]
	doc, err := f.s.UploadPrivateDocument(ctx, f.client, personID, "passport", "synthetic.png", bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	if err = f.s.RegisterClient(ctx, "other@synthetic.test", "Other synthetic client", "Synthetic-password-123"); err != nil {
		t.Fatal(err)
	}
	other, err := f.s.UniversalLogin(ctx, "other@synthetic.test", "Synthetic-password-123")
	if err != nil {
		t.Fatal(err)
	}
	p, err := f.s.Person(ctx, f.client, personID)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = f.s.Person(ctx, other, personID); !errors.Is(err, repository.ErrNotFound) {
		t.Fatal("foreign passenger was readable", err)
	}
	if _, err = f.s.SavePerson(ctx, other, p, false); !errors.Is(err, repository.ErrNotFound) {
		t.Fatal("foreign passenger was editable", err)
	}
	if err = f.s.DeletePerson(ctx, other, personID); !errors.Is(err, repository.ErrNotFound) {
		t.Fatal("foreign passenger was deletable", err)
	}
	if _, err = f.s.Quote(ctx, other, f.selection); !errors.Is(err, repository.ErrNotFound) {
		t.Fatal("foreign passenger was bookable", err)
	}
	b := f.create(t)
	for _, state := range []string{"pending", "confirmed"} {
		if state == "confirmed" {
			if err = f.s.Transition(ctx, f.staff, b.ID, state, "", "test"); err != nil {
				t.Fatal(err)
			}
		}
		if err = f.s.DeletePerson(ctx, f.client, personID); !conflictIs(err, "passenger_in_booking") {
			t.Fatalf("deleted passenger from %s booking: %v", state, err)
		}
	}
	if err = f.s.Transition(ctx, f.client, b.ID, "cancelled", "", "test"); err != nil {
		t.Fatal(err)
	}
	if err = f.s.DeletePerson(ctx, f.client, personID); err != nil {
		t.Fatal(err)
	}
	if _, err = f.s.Person(ctx, f.client, personID); !errors.Is(err, repository.ErrNotFound) {
		t.Fatal("deleted passenger remains visible", err)
	}
	if _, _, err = f.s.DownloadPrivateDocument(ctx, f.client, doc.ID, "", ""); !errors.Is(err, repository.ErrNotFound) {
		t.Fatal("deleted passenger document remains downloadable", err)
	}
	after, err := f.s.Reservation(ctx, f.client, b.ID, false)
	if err != nil || len(after.Passengers) != len(b.Passengers) || after.Passengers[0] != b.Passengers[0] {
		t.Fatal("soft deletion changed historical passenger snapshot", err)
	}
	var deleted bool
	if err = f.db.QueryRow("SELECT deleted_at IS NOT NULL FROM passengers WHERE id=$1", personID).Scan(&deleted); err != nil || !deleted {
		t.Fatal("passenger was not softly deleted", err)
	}
	if err = f.s.CleanFiles(ctx); err != nil {
		t.Fatal(err)
	}
	if file, err := files.Open(doc.StorageKey); !errors.Is(err, os.ErrNotExist) {
		if file != nil {
			file.Close()
		}
		t.Fatal("passenger document was not cleaned", err)
	}
	entries, err := os.ReadDir(limits.Root)
	if err != nil || len(entries) != 0 {
		t.Fatal("passenger removal left private file", err)
	}
}

// Проверяет правила обработки документов
func TestDocumentWritesMustAffectRequiredRows(t *testing.T) {
	for _, action := range []string{"metadata insert", "prepare insert", "prepare delete", "document delete", "passenger delete", "passenger documents", "document cleanup", "passenger cleanup"} {
		t.Run(action, func(t *testing.T) {
			f := reservationSetup(t)
			ctx := context.Background()
			_, limits, data := legacyDocumentFiles(t, f)
			var doc model.PrivateDocument
			table, operation := "documents", "INSERT"
			deletion := (strings.HasSuffix(action, " delete") && action != "prepare delete") || action == "passenger documents" || strings.HasSuffix(action, "cleanup")
			if deletion {
				var err error
				doc, err = f.s.UploadPrivateDocument(ctx, f.client, f.selection.PassengerIDs[0], "passport", "synthetic.png", bytes.NewReader(data))
				if err != nil {
					t.Fatal(err)
				}
				operation = "UPDATE"
				if action == "passenger delete" {
					table = "passengers"
				}
				if strings.HasSuffix(action, "cleanup") {
					table, operation = "file_cleanup_jobs", "INSERT"
				}
			} else if strings.HasPrefix(action, "prepare") {
				table = "file_cleanup_jobs"
				if action == "prepare delete" {
					operation = "DELETE"
				}
			}
			if _, err := f.db.Exec(`CREATE FUNCTION skip_document_write() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN RETURN NULL; END $$; CREATE TRIGGER synthetic_skip BEFORE ` + operation + ` ON ` + table + ` FOR EACH ROW EXECUTE FUNCTION skip_document_write()`); err != nil {
				t.Fatal(err)
			}
			var err error
			if action == "document delete" || action == "document cleanup" {
				err = f.s.DeletePrivateDocument(ctx, f.client, doc.ID)
			} else if strings.HasPrefix(action, "passenger") {
				err = f.s.DeletePerson(ctx, f.client, f.selection.PassengerIDs[0])
			} else {
				_, err = f.s.UploadPrivateDocument(ctx, f.client, f.selection.PassengerIDs[0], "passport", "synthetic.png", bytes.NewReader(data))
			}
			if err == nil {
				t.Fatal("skipped private write reported success")
			}
			var active int
			if err = f.db.QueryRow("SELECT count(*) FROM documents WHERE state='active'").Scan(&active); err != nil {
				t.Fatal(err)
			}
			want := 0
			if deletion {
				want = 1
				_, file, err := f.s.DownloadPrivateDocument(ctx, f.client, doc.ID, "", "")
				if err != nil {
					t.Fatal("failed deletion closed the existing document", err)
				}
				file.Close()
			}
			files, err := os.ReadDir(limits.Root)
			if err != nil || active != want || len(files) != want {
				t.Fatal("skipped private write committed metadata or orphaned a file", err)
			}
		})
	}
}
