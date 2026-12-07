package app

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"html/template"
	"io"
	"log/slog"
	"net"
	"net/http"
	"path/filepath"
	"time"
	"tourgor/internal/observability"
	"tourgor/internal/storage"

	"tourgor/internal/config"
	"tourgor/internal/handler"

	"tourgor/internal/handler/auth"

	"tourgor/internal/repository"
	"tourgor/internal/service"
	"tourgor/migrations"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	_ "github.com/lib/pq"
)

// Собирает зависимости и запускает приложение
func Run(ctx context.Context, cfg *config.Config) error {
	if err := cfg.Validate(); err != nil {
		return err
	}
	connStr := cfg.Database.ConnectionString()
	db, err := sql.Open("postgres", connStr)
	if err != nil {
		return errors.New("cannot open database")
	}
	defer db.Close()

	db.SetMaxOpenConns(cfg.Database.MaxOpenConns)
	db.SetMaxIdleConns(cfg.Database.MaxIdleConns)
	db.SetConnMaxLifetime(cfg.Database.ConnMaxLifetime)
	pingCtx, cancel := context.WithTimeout(ctx, cfg.Database.ConnectTimeout)
	err = db.PingContext(pingCtx)
	cancel()
	if err != nil {
		return errors.New("database is unavailable; check database settings and readiness")
	}
	migrationCtx, migrationCancel := context.WithTimeout(ctx, cfg.Database.ConnectTimeout)
	err = migrations.Check(migrationCtx, db)
	migrationCancel()
	if err != nil {
		return err
	}
	recorder := observability.NewRecorder()
	r, err := newRouterWithMetrics(db, cfg, recorder)
	if err != nil {
		return err
	}
	files, err := storage.New(cfg.Storage.Root)
	if err != nil {
		return errors.New("cannot open private storage")
	}
	cleanup := service.New(repository.New(db), cfg.Auth.BcryptCost)
	cleanup.SetDocumentStorage(files, cfg.Storage)
	operations := repository.New(db).Product
	requestLogs, err := observability.NewLog(cfg.Operations.Root, cfg.Operations.RequestLogDays)
	if err != nil {
		return errors.New("cannot open operations directory")
	}
	defer requestLogs.Close()
	cleanupCtx, stopCleanup := context.WithCancel(ctx)
	done := make(chan struct{})
	go func() {
		defer close(done)
		timer := time.NewTicker(time.Minute)
		defer timer.Stop()
		for {
			jobCtx, cancel := context.WithTimeout(cleanupCtx, 30*time.Second)
			if err := cleanup.CleanFiles(jobCtx); err != nil && cleanupCtx.Err() == nil {
				slog.Error("document cleanup failed")
			}
			if err := operations.Prune(jobCtx, time.Now().UTC(), cfg.Operations.AuditDays); err != nil && cleanupCtx.Err() == nil {
				slog.Error("retention cleanup failed")
			}
			if err := requestLogs.Prune(); err != nil {
				slog.Error("request log cleanup failed")
			}
			count, queryErr := operations.PendingCount(jobCtx)
			var pending *int64
			if queryErr == nil {
				pending = &count
			}
			if err := observability.WriteSnapshot(cfg.Operations.Root, recorder.Snapshot(pending, queryErr == nil)); err != nil {
				slog.Error("metrics snapshot failed")
			}
			cancel()
			select {
			case <-cleanupCtx.Done():
				return
			case <-timer.C:
			}
		}
	}()
	defer func() { stopCleanup(); <-done }()
	srv := &http.Server{
		Addr: net.JoinHostPort(cfg.Server.Host, cfg.Server.Port), Handler: r,
		ReadHeaderTimeout: cfg.Server.ReadHeaderTimeout, ReadTimeout: cfg.Server.ReadTimeout,
		WriteTimeout: cfg.Server.WriteTimeout, IdleTimeout: cfg.Server.IdleTimeout,
	}
	listener, err := net.Listen("tcp", srv.Addr)
	if err != nil {
		return errors.New("cannot listen on configured server address")
	}
	return serve(ctx, srv, listener, cfg.Server.ShutdownTimeout)
}

// Создаёт маршрутизатор приложения
func newRouter(db *sql.DB, cfg *config.Config) (*gin.Engine, error) {
	return newRouterWithMetrics(db, cfg, observability.NewRecorder())
}

// Подключает маршруты, защиту и сбор метрик
func newRouterWithMetrics(db *sql.DB, cfg *config.Config, recorder *observability.Recorder) (*gin.Engine, error) {
	repo := repository.New(db)
	serv := service.New(repo, cfg.Auth.BcryptCost)
	files, err := storage.New(cfg.Storage.Root)
	if err != nil {
		return nil, errors.New("cannot open private storage")
	}
	serv.SetDocumentStorage(files, cfg.Storage)
	guard := &handler.SessionGuard{Service: serv, Config: cfg.Auth}

	documentHandlers := &handler.DocumentHandler{Service: serv, Limits: cfg.Storage}
	authHandlers := auth.NewHandler(serv, guard)

	productHandlers := &handler.ProductHandler{Service: serv, ImageHosts: cfg.Server.ImageHosts}

	gin.SetMode(gin.ReleaseMode)
	r := gin.New()
	if err := r.SetTrustedProxies(cfg.Server.TrustedProxies); err != nil {
		return nil, fmt.Errorf("configure trusted proxies: %w", err)
	}
	r.Use(requestLog(), securityHeaders(cfg), recordMetrics(recorder), requestDeadline(cfg.Server.WriteTimeout))
	r.Use(gin.CustomRecoveryWithWriter(io.Discard, func(c *gin.Context, recovered any) {
		slog.Error("request panic", "request_id", c.GetString("request_id"))
		handler.Error(c, http.StatusInternalServerError, "internal_error", "Внутренняя ошибка сервера", nil)
	}))

	r.Use(handler.BodyLimit(), guard.Load(), guard.CSRF())

	staffHome := func(c *gin.Context) {
		if user := handler.CurrentUser(c); user != nil && (user.Role == "manager" || user.Role == "admin") {
			c.Redirect(http.StatusSeeOther, "/manager")
			c.Abort()
		}
	}

	templatesPattern := filepath.Join(cfg.Server.WebDir, "templates", "**", "*.html")
	templates, err := template.ParseGlob(templatesPattern)
	if err != nil {
		return nil, errors.New("cannot load HTML templates; check server.web_dir")
	}
	r.SetHTMLTemplate(templates)

	// Статические файлы
	r.Static("/static", filepath.Join(cfg.Server.WebDir, "static"))

	r.GET("/health/live", func(c *gin.Context) {
		c.JSON(http.StatusOK, gin.H{"status": "alive"})
	})

	r.GET("/health/ready", func(c *gin.Context) {
		checkCtx, cancel := context.WithTimeout(c.Request.Context(), 2*time.Second)
		defer cancel()
		if db == nil {
			handler.Error(c, 503, "not_ready", "Сервис не готов", nil)
			return
		}
		if err := db.PingContext(checkCtx); err != nil {
			handler.Error(c, 503, "not_ready", "Сервис не готов", nil)
			return
		}
		if err := migrations.Check(checkCtx, db); err != nil {
			handler.Error(c, 503, "not_ready", "Сервис не готов", nil)
			return
		}
		c.JSON(200, gin.H{"status": "ready"})
	})
	// Универсальная страница аутентификации
	r.GET("/auth", staffHome, func(c *gin.Context) { c.HTML(200, "auth_page.html", gin.H{"User": handler.CurrentUser(c)}) })
	r.POST("/auth/login", authHandlers.Login)
	r.POST("/auth/register", authHandlers.Register)
	r.POST("/logout", handler.RequireRoles("client", "manager", "admin"), authHandlers.Logout)
	r.GET("/api/v1/csrf", guard.CSRFToken)
	r.POST("/api/v1/auth/login", authHandlers.Login)
	r.POST("/api/v1/auth/register", authHandlers.Register)
	r.POST("/api/v1/auth/logout", handler.RequireRoles("client", "manager", "admin"), authHandlers.Logout)
	r.GET("/api/v1/me", handler.RequireRoles("client", "manager", "admin"), authHandlers.Me)
	r.POST("/api/v1/me/password", handler.RequireRoles("client", "manager", "admin"), authHandlers.ChangePassword)

	// Главная страница
	catalogPage := func(c *gin.Context) { c.HTML(200, "catalog.html", gin.H{"User": handler.CurrentUser(c)}) }
	r.GET("/", staffHome, catalogPage)
	r.GET("/tours", staffHome, catalogPage)

	// Клиентские маршруты
	r.GET("/profile", handler.RequireRoles("client", "manager", "admin"), func(c *gin.Context) { c.HTML(200, "account.html", gin.H{"User": handler.CurrentUser(c)}) })
	clientGroup := r.Group("/")
	clientGroup.Use(handler.RequireRoles("client"))
	{

		clientGroup.POST("/booking", productHandlers.Reserve)
		clientGroup.POST("/profile/booking/cancel", productHandlers.LegacyClientCancel)
		clientGroup.POST("/profile/passenger", productHandlers.SavePerson)
		clientGroup.POST("/profile/document", documentHandlers.Upload)
		clientGroup.DELETE("/profile/passenger/:id", productHandlers.DeletePerson)
		clientGroup.PUT("/profile/user", productHandlers.PatchProfile)
	}

	// Общие API
	r.GET("/tour/:id", staffHome, func(c *gin.Context) {
		id, err := uuid.Parse(c.Param("id"))
		if err != nil {
			handler.Error(c, 400, "invalid_id", "Некорректный идентификатор", nil)
			return
		}
		c.HTML(200, "product_detail.html", gin.H{"User": handler.CurrentUser(c), "TourID": id.String()})
	})

	r.GET("/check-session", func(c *gin.Context) {
		if handler.CurrentUser(c) == nil {
			handler.Error(c, 401, "unauthenticated", "Требуется вход", nil)
			return
		}
		authHandlers.Me(c)
	})

	// Экраны администратора используют API с проверкой роли
	adminPage := func(c *gin.Context) { c.HTML(200, "workspace.html", gin.H{"User": handler.CurrentUser(c)}) }
	r.GET("/admin", handler.RequireRoles("admin"), adminPage)
	adminGroup := r.Group("/admin", handler.RequireRoles("admin"))
	for _, path := range []string{"/", "/dashboard", "/users", "/tours", "/audit"} {
		adminGroup.GET(path, adminPage)
	}
	adminGroup.GET("/bookings", func(c *gin.Context) { c.Redirect(303, "/manager") })
	adminGroup.PUT("/users/:id", productHandlers.ChangeAccount)
	removed := func(c *gin.Context) {
		handler.Error(c, 410, "endpoint_removed", "Используйте целевой API; создание сотрудников доступно через CLI", nil)
	}
	adminGroup.POST("/users", removed)
	adminGroup.DELETE("/users/:id", removed)
	adminGroup.GET("/users/:id", removed)
	adminGroup.POST("/tour", removed)
	adminGroup.GET("/tour/:id", removed)
	adminGroup.PUT("/tour/:id", removed)
	adminGroup.POST("/booking/:id/approve", productHandlers.LegacyTransition)
	adminGroup.POST("/booking/:id/reject", productHandlers.LegacyTransition)
	adminGroup.POST("/booking/:id/cancel", productHandlers.LegacyTransition)

	// Менеджер: общая очередь и служебный каталог, без управления клиентами
	managerPage := func(c *gin.Context) { c.HTML(200, "staff_queue.html", gin.H{"User": handler.CurrentUser(c)}) }
	r.GET("/manager", handler.RequireRoles("manager", "admin"), managerPage)
	managerGroup := r.Group("/manager", handler.RequireRoles("manager", "admin"))
	managerGroup.GET("/", managerPage)
	managerGroup.GET("/bookings", managerPage)
	managerGroup.GET("/tours", adminPage)
	managerGroup.GET("/clients", adminPage)
	forbidden := func(c *gin.Context) { handler.Error(c, 403, "forbidden", "Недостаточно прав", nil) }
	managerGroup.POST("/client", forbidden)
	managerGroup.GET("/client/:id", forbidden)
	managerGroup.PUT("/client/:id", forbidden)
	managerGroup.POST("/tour", forbidden)
	managerGroup.GET("/tour/:id", forbidden)
	managerGroup.PUT("/tour/:id", forbidden)
	managerGroup.POST("/booking/:id/approve", productHandlers.LegacyTransition)
	managerGroup.POST("/booking/:id/reject", productHandlers.LegacyTransition)
	managerGroup.POST("/booking/:id/cancel", productHandlers.LegacyTransition)

	productHandlers.Routes(r)
	docs := r.Group("/api/v1", handler.RequireRoles("client"))
	docs.GET("/passengers/:id/documents", documentHandlers.List)
	docs.POST("/passengers/:id/documents", documentHandlers.Upload)
	docs.DELETE("/documents/:id", documentHandlers.Delete)
	r.GET("/api/v1/documents/:id/download", handler.RequireRoles("client", "admin"), documentHandlers.Download)
	return r, nil
}
