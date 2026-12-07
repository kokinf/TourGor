//go:build integration

package app

import (
	"bytes"
	"context"
	"image"
	"image/png"
	"mime/multipart"
	"net/http/httptest"
	"net/textproto"
	"os"
	"strings"
	"testing"
	"tourgor/internal/repository"
	"tourgor/internal/service"
)

// проверяем разбор multipart и валидацию хранилища
func TestUploadHTTPRejectsUnsafeNamesAndHonorsMultipartLimits(t *testing.T) {
	db, cfg := postgresFixture(t, false)
	ctx := context.Background()
	cfg.Storage.Root = t.TempDir()
	s := service.New(repository.New(db), 4)
	if err := s.SeedDevelopment(ctx, "development", "Synthetic-password-123"); err != nil {
		t.Fatal(err)
	}
	client, err := s.UniversalLogin(ctx, "client@synthetic.test", "Synthetic-password-123")
	if err != nil {
		t.Fatal(err)
	}
	people, err := s.People(ctx, client)
	if err != nil {
		t.Fatal(err)
	}
	router, err := newRouter(db, cfg)
	if err != nil {
		t.Fatal(err)
	}
	b := &testBrowser{t: t, router: router, origin: cfg.Auth.Origin}
	b.login("client@synthetic.test", "Synthetic-password-123")
	var small, large bytes.Buffer
	if err = png.Encode(&small, image.NewRGBA(image.Rect(0, 0, 2, 2))); err != nil {
		t.Fatal(err)
	}
	noisy := image.NewRGBA(image.Rect(0, 0, 1024, 1024))
	state := uint32(123456789)
	for i := 0; i < len(noisy.Pix); i += 4 {
		state ^= state << 13
		state ^= state >> 17
		state ^= state << 5
		noisy.Pix[i] = byte(state)
		noisy.Pix[i+1] = byte(state >> 8)
		noisy.Pix[i+2] = byte(state >> 16)
		noisy.Pix[i+3] = 255
	}
	if err = png.Encode(&large, noisy); err != nil || large.Len() <= 1<<20 {
		t.Fatal("large valid PNG fixture missing", err)
	}
	active := 0
	for _, path := range []string{"/api/v1/passengers/" + people[0].ID.String() + "/documents", "/profile/document"} {
		for _, test := range []struct {
			name, disposition string
			data              []byte
			want              int
			upper             bool
		}{
			{"parent path", `form-data; name="document"; filename="../escape.png"`, small.Bytes(), 415, false},
			{"Windows path", `form-data; name="document"; filename="C:\\private\\escape.png"`, small.Bytes(), 415, false},
			{"extended filename path", `form-data; name="document"; filename*=UTF-8''..%2Fescape.png`, small.Bytes(), 415, false},
			{"HTML", `form-data; name="document"; filename="synthetic.html"`, []byte("<html>synthetic</html>"), 415, false},
			{"damaged", `form-data; name="document"; filename="synthetic.png"`, []byte("damaged"), 415, false},
			{"zero", `form-data; name="document"; filename="synthetic.png"`, nil, 415, false},
			{"oversized", `form-data; name="document"; filename="synthetic.png"`, make([]byte, (10<<20)+1), 413, false},
			{"valid", `form-data; name="document"; filename="synthetic.png"`, small.Bytes(), 201, false},
			{"case insensitive multipart", `form-data; name="document"; filename="large.png"`, large.Bytes(), 201, true},
		} {
			t.Run(path+"/"+test.name, func(t *testing.T) {
				var body bytes.Buffer
				writer := multipart.NewWriter(&body)
				if err := writer.WriteField("passenger_id", people[0].ID.String()); err != nil {
					t.Fatal(err)
				}
				if err := writer.WriteField("doc_type", "passport"); err != nil {
					t.Fatal(err)
				}
				header := textproto.MIMEHeader{"Content-Disposition": {test.disposition}, "Content-Type": {"image/png"}}
				part, err := writer.CreatePart(header)
				if err != nil {
					t.Fatal(err)
				}
				if _, err = part.Write(test.data); err != nil {
					t.Fatal(err)
				}
				if err = writer.Close(); err != nil {
					t.Fatal(err)
				}
				req := httptest.NewRequest("POST", path, &body)
				contentType := writer.FormDataContentType()
				if test.upper {
					contentType = strings.Replace(contentType, "multipart/form-data", "Multipart/Form-Data", 1)
				}
				req.Header.Set("Content-Type", contentType)
				req.Header.Set("Origin", cfg.Auth.Origin)
				req.Header.Set("X-CSRF-Token", b.csrf)
				req.AddCookie(b.cookie)
				rec := httptest.NewRecorder()
				router.ServeHTTP(rec, req)
				if rec.Code != test.want {
					t.Fatalf("status=%d want=%d", rec.Code, test.want)
				}
				if test.want == 201 {
					active++
				}
				var stored int
				if err = db.QueryRow(`SELECT count(*) FROM documents WHERE state='active'`).Scan(&stored); err != nil || stored != active {
					t.Fatal("rejected multipart changed active metadata", err)
				}
				entries, err := os.ReadDir(cfg.Storage.Root)
				if err != nil || len(entries) != active {
					t.Fatal("rejected multipart left a file", err)
				}
			})
		}
	}
}
