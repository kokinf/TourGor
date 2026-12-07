package app

import (
	"bytes"
	"context"
	"io"
	"log"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"tourgor/internal/config"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/lib/pq"
	"gopkg.in/yaml.v3"
)

// Проверяет соответствие схемы API исходникам
func TestOpenAPIRoutesAndReferences(t *testing.T) {
	t.Setenv("DB_PASSWORD", "synthetic-test-secret")
	cfg, err := config.Load(filepath.Join("..", "..", "configs", "config.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	r, err := newRouter(nil, cfg)
	if err != nil {
		t.Fatal(err)
	}
	routes := map[string]bool{}
	for _, route := range r.Routes() {
		routes[route.Method+" "+route.Path] = true
	}
	data, err := os.ReadFile(filepath.Join("..", "..", "docs", "openapi.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	var spec map[string]any
	if err := yaml.Unmarshal(data, &spec); err != nil {
		t.Fatal(err)
	}
	if spec["openapi"] != "3.1.0" {
		t.Fatal("unexpected OpenAPI version")
	}
	paths, ok := spec["paths"].(map[string]any)
	if !ok || len(paths) == 0 {
		t.Fatal("missing documented API paths")
	}
	documented := map[string]bool{}
	operationIDs := map[string]bool{}
	for path, value := range paths {
		methods, ok := value.(map[string]any)
		if !ok {
			t.Fatal("invalid path item")
		}
		for method := range methods {
			key := strings.ToUpper(method) + " /api/v1" + strings.ReplaceAll(path, "{id}", ":id")
			documented[key] = true
			operation := methods[method].(map[string]any)
			operationID, _ := operation["operationId"].(string)
			if operationID == "" || operationIDs[operationID] {
				t.Errorf("missing or duplicate operationId: %s %s", method, path)
			}
			operationIDs[operationID] = true
			if !routes[key] {
				t.Errorf("documented route missing: %s %s", method, path)
			}
		}
	}
	for key := range routes {
		if strings.Contains(key, " /api/v1/") && !documented[key] {
			t.Errorf("undocumented target API operation: %s", key)
		}
	}
	var check func(any)
	check = func(node any) {
		switch value := node.(type) {
		case map[string]any:
			if ref, ok := value["$ref"].(string); ok {
				if !strings.HasPrefix(ref, "#/") {
					t.Errorf("unexpected external reference: %s", ref)
					return
				}
				var target any = spec
				for _, part := range strings.Split(strings.TrimPrefix(ref, "#/"), "/") {
					mapping, ok := target.(map[string]any)
					if !ok {
						t.Errorf("invalid reference: %s", ref)
						return
					}
					target, ok = mapping[part]
					if !ok {
						t.Errorf("unresolved reference: %s", ref)
						return
					}
				}
			}
			for _, child := range value {
				check(child)
			}
		case []any:
			for _, child := range value {
				check(child)
			}
		}
	}
	check(spec)
}

// Проверяет экранирование строки подключения
func TestConnStringPreservesSpecialCharacters(t *testing.T) {
	cfg := config.DatabaseConfig{
		Host: "::1", Port: "5432", User: "user name", Password: "a b'@&?\\secret",
		Name: "database name", SSLMode: "require", ConnectTimeout: time.Second,
		QueryTimeout: 75 * time.Millisecond,
	}
	dsn := cfg.ConnectionString()
	parsed, err := url.Parse(dsn)
	if err != nil {
		t.Fatal("invalid database URL")
	}
	if parsed.Query().Get("statement_timeout") != "75" {
		t.Fatal("database statement timeout missing")
	}
	password, _ := parsed.User.Password()
	if password != cfg.Password || parsed.User.Username() != cfg.User || parsed.Hostname() != cfg.Host || parsed.Path != "/"+cfg.Name {
		t.Fatal("database credentials or address changed during encoding")
	}
	if _, err := pq.NewConnector(dsn); err != nil {
		t.Fatal("encoded connection string rejected by PostgreSQL driver")
	}
	cfg.Host = "/var/run/postgresql"
	parsed, err = url.Parse(cfg.ConnectionString())
	if err != nil || parsed.Query().Get("host") != cfg.Host || parsed.Query().Get("port") != "5432" {
		t.Fatal("Unix socket configuration is not preserved")
	}
	if _, err := pq.NewConnector(cfg.ConnectionString()); err != nil {
		t.Fatal("Unix socket connection string rejected")
	}
}

// Проверяет параметры и обработку cookie
func TestRouterLivenessAndInvalidCookie(t *testing.T) {
	t.Setenv("DB_PASSWORD", "synthetic-test-secret")
	cfg, err := config.Load(filepath.Join("..", "..", "configs", "config.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	r, err := newRouter(nil, cfg)
	if err != nil {
		t.Fatal(err)
	}
	for _, test := range []struct {
		path string
		want int
	}{
		{"/health/live", http.StatusOK},
		{"/check-session", http.StatusUnauthorized},
		{"/static/css/client.css", http.StatusOK},
		{"/static/css/style.css", http.StatusNotFound},
		{"/operations/metrics.json", http.StatusNotFound},
	} {
		t.Run(test.path, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodGet, test.path, nil)
			req.AddCookie(&http.Cookie{Name: "user_session", Value: "not-a-uuid"})
			rec := httptest.NewRecorder()
			r.ServeHTTP(rec, req)
			if rec.Code != test.want {
				t.Fatalf("got %d, want %d", rec.Code, test.want)
			}
			if _, err := uuid.Parse(rec.Header().Get("X-Request-ID")); err != nil {
				t.Fatal("missing valid request ID")
			}
		})
	}
}

// журналы и обработчик паники не раскрывают запрос
func TestRequestLogsAndRecoveryDoNotExposeSecrets(t *testing.T) {
	t.Setenv("DB_PASSWORD", "synthetic-test-secret")
	cfg, err := config.Load(filepath.Join("..", "..", "configs", "config.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	var output bytes.Buffer
	previous := slog.Default()
	previousWriter, previousFlags := log.Writer(), log.Flags()
	slog.SetDefault(slog.New(slog.NewJSONHandler(&output, nil)))
	t.Cleanup(func() {
		slog.SetDefault(previous)
		log.SetOutput(previousWriter)
		log.SetFlags(previousFlags)
	})
	r, err := newRouter(nil, cfg)
	if err != nil {
		t.Fatal(err)
	}
	r.GET("/panic-test", func(c *gin.Context) { panic("panic-secret-marker") })
	req := httptest.NewRequest(http.MethodGet, "/panic-test?secret=query-secret-marker", strings.NewReader("body-secret-marker"))
	req.Header.Set("Cookie", "session=cookie-secret-marker")
	req.Header.Set("Authorization", "Bearer auth-secret-marker")
	req.Header.Set("X-Request-ID", "incoming-secret-marker")
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, req)
	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("panic response status = %d", rec.Code)
	}
	if strings.Contains(output.String()+rec.Body.String(), "secret-marker") {
		t.Fatal("secret appeared in logs or response")
	}
	if !strings.Contains(output.String(), rec.Header().Get("X-Request-ID")) || !strings.Contains(rec.Body.String(), "internal_error") {
		t.Fatal("missing request correlation or safe error response")
	}
}

// Проверяет ограничение времени операции
func TestServeClosesConnectionsAfterShutdownDeadline(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	started, disconnected := make(chan struct{}), make(chan struct{})
	srv := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		close(started)
		<-r.Context().Done()
		close(disconnected)
	})}
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	t.Cleanup(func() { _ = srv.Close() })
	result := make(chan error, 1)
	go func() { result <- serve(ctx, srv, listener, 50*time.Millisecond) }()
	requestDone := make(chan struct{})
	go func() {
		defer close(requestDone)
		client := &http.Client{Timeout: 3 * time.Second}
		res, err := client.Get("http://" + listener.Addr().String())
		if err == nil {
			_ = res.Body.Close()
		}
	}()
	select {
	case <-started:
	case <-time.After(3 * time.Second):
		t.Fatal("request did not start")
	}
	cancel()
	select {
	case err := <-result:
		if err == nil {
			t.Fatal("shutdown deadline was silently ignored")
		}
	case <-time.After(3 * time.Second):
		t.Fatal("shutdown was not bounded")
	}
	select {
	case <-disconnected:
	case <-time.After(3 * time.Second):
		t.Fatal("active connection was not closed")
	}
	<-requestDone
}

// Проверяет корректное завершение HTTP сервера
func TestServeDrainsActiveRequestOnCancellation(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	started, release := make(chan struct{}), make(chan struct{})
	srv := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		close(started)
		select {
		case <-release:
			_, _ = io.WriteString(w, "completed")
		case <-r.Context().Done():
		}
	})}
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	t.Cleanup(func() { _ = srv.Close() })
	result := make(chan error, 1)
	go func() { result <- serve(ctx, srv, listener, time.Second) }()
	response := make(chan string, 1)
	go func() {
		client := &http.Client{Timeout: 3 * time.Second}
		res, err := client.Get("http://" + listener.Addr().String())
		if err != nil {
			response <- err.Error()
			return
		}
		defer res.Body.Close()
		body, err := io.ReadAll(res.Body)
		if err != nil {
			response <- "read failed"
			return
		}
		response <- string(body)
	}()
	select {
	case <-started:
	case body := <-response:
		t.Fatalf("request failed before handler: %s", body)
	case err := <-result:
		t.Fatalf("server stopped before request: %v", err)
	case <-time.After(3 * time.Second):
		t.Fatal("request did not start")
	}
	cancel()
	close(release)
	if body := <-response; body != "completed" {
		t.Fatalf("active request was not drained: %s", body)
	}
	select {
	case err := <-result:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("server did not stop")
	}
}
