package handler

import (
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
	"tourgor/internal/config"
	"tourgor/internal/model"

	"github.com/gin-gonic/gin"
)

// Проверяет обработку multipart запросов
func TestMultipartBodyLimitUsesCaseInsensitiveMediaType(t *testing.T) {
	r := gin.New()
	r.Use(BodyLimit())
	r.POST("/upload", func(c *gin.Context) {
		if _, err := io.Copy(io.Discard, c.Request.Body); err != nil {
			c.Status(413)
			return
		}
		c.Status(204)
	})
	for _, contentType := range []string{"multipart/form-data; boundary=synthetic", "Multipart/Form-Data; boundary=synthetic"} {
		for _, chunked := range []bool{false, true} {
			req := httptest.NewRequest("POST", "/upload", strings.NewReader(strings.Repeat("x", (1<<20)+1)))
			req.Header.Set("Content-Type", contentType)
			if chunked {
				req.ContentLength = -1
			}
			rec := httptest.NewRecorder()
			r.ServeHTTP(rec, req)
			if rec.Code != 204 {
				t.Fatalf("valid multipart media type %q, chunked=%v: got%d", contentType, chunked, rec.Code)
			}
		}
	}
}

// Проверяет безопасное представление ошибки
func TestServiceErrorDoesNotExposeDiagnostics(t *testing.T) {
	rec := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(rec)
	ServiceError(ctx, errors.New("synthetic-secret-marker database diagnostics"))
	if rec.Code != 500 || !strings.Contains(rec.Body.String(), "internal_error") || strings.Contains(rec.Body.String(), "synthetic-secret-marker") {
		t.Fatal("database diagnostics exposed")
	}
}

// Проверяет отклонение недопустимых данных
func TestBindJSONRejectsMalformedAndOversizedBodies(t *testing.T) {
	r := gin.New()
	r.Use(BodyLimit())
	r.POST("/parse", func(c *gin.Context) {
		var input struct {
			Field string `json:"field"`
		}
		if BindJSON(c, &input) {
			c.Status(204)
		}
	})
	for _, test := range []struct {
		name, body, contentType string
		chunked                 bool
		want                    int
	}{
		{"valid", `{"field":"value"}`, "application/json", false, 204},
		{"null root", `null`, "application/json", false, 400},
		{"null field", `{"field":null}`, "application/json", false, 400},
		{"array root", `[]`, "application/json", false, 400},
		{"unknown field", `{"extra":"value"}`, "application/json", false, 400},
		{"trailing JSON", `{"field":"value"} {}`, "application/json", false, 400},
		{"invalid UTF8", "{\"field\":\"" + string([]byte{0xff}) + "\"}", "application/json", false, 400},
		{"content type", `{}`, "text/plain", false, 415},
		{"oversized", strings.Repeat("x", (1<<20)+1), "application/json", false, 413},
		{"chunked oversized", strings.Repeat("x", (1<<20)+1), "application/json", true, 413},
	} {
		t.Run(test.name, func(t *testing.T) {
			req := httptest.NewRequest("POST", "/parse", strings.NewReader(test.body))
			req.Header.Set("Content-Type", test.contentType)
			if test.chunked {
				req.ContentLength = -1
			}
			rec := httptest.NewRecorder()
			r.ServeHTTP(rec, req)
			if rec.Code != test.want {
				t.Fatalf("got %d want %d", rec.Code, test.want)
			}
		})
	}
}

// Проверяет защиту изменяющих запросов
func TestCSRFHeaderFormAndOrigin(t *testing.T) {
	gin.SetMode(gin.TestMode)
	guard := &SessionGuard{Config: config.AuthConfig{Origin: "http://localhost:8080", LocalHTTP: true}}
	token := strings.Repeat("a", 43)
	r := gin.New()
	r.Use(BodyLimit())
	r.Use(func(c *gin.Context) { c.Set("session", &model.Session{CSRFToken: token}) })
	r.Use(guard.CSRF())
	r.POST("/change", func(c *gin.Context) { c.Status(204) })
	for _, test := range []struct {
		name, origin, header, body, contentType string
		want                                    int
	}{
		{"missing", "http://localhost:8080", "", "", "application/json", 403},
		{"valid", "http://localhost:8080", token, "", "application/json", 204},
		{"cross site", "https://evil.test", token, "", "application/json", 403},
		{"foreign session", "http://localhost:8080", strings.Repeat("b", 43), "", "application/json", 403},
		{"form without origin", "", "", "csrf_token=" + token, "application/x-www-form-urlencoded", 204},
	} {
		t.Run(test.name, func(t *testing.T) {
			req := httptest.NewRequest("POST", "/change", strings.NewReader(test.body))
			req.Header.Set("Origin", test.origin)
			req.Header.Set("X-CSRF-Token", test.header)
			req.Header.Set("Content-Type", test.contentType)
			rec := httptest.NewRecorder()
			r.ServeHTTP(rec, req)
			if rec.Code != test.want {
				t.Fatalf("got %d want %d", rec.Code, test.want)
			}
		})
	}
}

// Проверяет состояние и защиту сессий
func TestSessionCookieCreationAndDeletionMatch(t *testing.T) {
	for _, local := range []bool{true, false} {
		guard := &SessionGuard{Config: config.AuthConfig{LocalHTTP: local}}
		created := httptest.NewRecorder()
		ctx, _ := gin.CreateTestContext(created)
		ctx.Request = httptest.NewRequest("GET", "http://localhost/", nil)
		ctx.Request.Header.Set("X-Forwarded-Proto", "http")
		now := time.Now()
		guard.SetCookie(ctx, "synthetic", &model.Session{CreatedAt: now, ExpiresAt: now.Add(24 * time.Hour)})
		deleted := httptest.NewRecorder()
		ctx, _ = gin.CreateTestContext(deleted)
		guard.SetCookie(ctx, "", nil)
		a, b := created.Result().Cookies()[0], deleted.Result().Cookies()[0]
		if a.Name != guard.CookieName() || a.Path != "/" || a.Domain != "" || !a.HttpOnly || a.Secure == local || a.SameSite != http.SameSiteLaxMode || a.MaxAge != 86400 {
			t.Fatal("invalid session cookie")
		}
		if a.Name != b.Name || a.Path != b.Path || a.Domain != b.Domain || a.Secure != b.Secure || a.HttpOnly != b.HttpOnly || a.SameSite != b.SameSite || b.MaxAge != -1 {
			t.Fatal("deletion cookie differs from creation")
		}
	}
}
