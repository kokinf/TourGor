package app

import (
	"database/sql"
	"log"
	"os"
	"path/filepath"

	"tourgor/internal/config"
	"tourgor/internal/handler/admin"
	"tourgor/internal/handler/auth"
	"tourgor/internal/handler/client"
	"tourgor/internal/handler/manager"
	"tourgor/internal/repository"
	"tourgor/internal/service"

	"github.com/gin-contrib/cors"
	"github.com/gin-gonic/gin"
	_ "github.com/lib/pq"
)

func Run(cfg *config.Config) {
	connStr := connString(cfg.Database)
	db, err := sql.Open("postgres", connStr)
	if err != nil {
		log.Fatal("❌ failed to connect DB: ", err)
	}
	defer db.Close()

	if err := db.Ping(); err != nil {
		log.Fatal("❌ failed to ping DB: ", err)
	}
	log.Println("✅ Connected to PostgreSQL")

	repo := repository.New(db)
	serv := service.New(repo)

	clientHandlers := client.NewHandler(serv)
	authHandlers := auth.NewHandler(serv)
	adminHandlers := admin.NewHandler(serv)
	managerHandlers := manager.NewHandler(serv)

	r := gin.Default()

	// CORS — для корректной работы AJAX с куками
	r.Use(cors.New(cors.Config{
		AllowOrigins:     []string{"http://localhost:8080"},
		AllowMethods:     []string{"GET", "POST", "PUT", "DELETE", "OPTIONS"},
		AllowHeaders:     []string{"Origin", "Content-Type", "Authorization"},
		ExposeHeaders:    []string{"Set-Cookie"},
		AllowCredentials: true,
	}))

	// === Временное отключение CSRF для разработки ===
	// В продакшене обязательно включить CSRF-защиту!
	r.Use(func(c *gin.Context) {
		// Эмулируем наличие CSRF токена для всех запросов
		c.Set("csrf_token", "dev-csrf-token-12345")
		c.Next()
	})

	exePath, err := os.Executable()
	if err != nil {
		log.Fatal("❌ Cannot get executable path:", err)
	}
	appDir := filepath.Dir(exePath)
	templatesPattern := filepath.Join(appDir, "web", "templates", "**", "*.html")
	r.LoadHTMLGlob(templatesPattern)

	// Статические файлы
	r.Static("/static", filepath.Join(appDir, "web", "static"))

	// Загрузки
	uploadPath := filepath.Join(appDir, "uploads")
	if _, err := os.Stat(uploadPath); os.IsNotExist(err) {
		os.MkdirAll(uploadPath, 0755)
	}
	r.Static("/uploads", uploadPath)

	// === Универсальная страница аутентификации ===
	r.GET("/auth", clientHandlers.ShowAuthPage)
	r.POST("/auth/login", authHandlers.Login)
	r.POST("/auth/register", authHandlers.Register)
	r.GET("/logout", clientHandlers.Logout)

	// === Главная страница ===
	r.GET("/", clientHandlers.HomePage)

	// === Клиентские маршруты ===
	clientGroup := r.Group("/")
	clientGroup.Use(clientHandlers.ClientAuthMiddleware())
	{
		clientGroup.GET("/profile", clientHandlers.ProfilePage)
		clientGroup.POST("/booking", clientHandlers.CreateBooking)
		clientGroup.POST("/profile/booking/cancel", clientHandlers.CancelBooking)
		clientGroup.POST("/profile/passenger", clientHandlers.AddPassenger)
		clientGroup.POST("/profile/document", clientHandlers.UploadDocument)
		clientGroup.DELETE("/profile/passenger/:id", clientHandlers.DeletePassenger)
		clientGroup.PUT("/profile/user", clientHandlers.UpdateProfile)
	}

	// === Общие API ===
	r.GET("/tour/:id", clientHandlers.TourDetail)
	r.POST("/search", clientHandlers.Search)
	r.GET("/check-session", clientHandlers.CheckSession)
	r.GET("/api/tours/active", clientHandlers.GetActiveTours)

	// === Админка ===
	adminGroup := r.Group("/admin")
	adminGroup.Use(adminHandlers.AuthMiddleware())
	{
		adminGroup.GET("/dashboard", adminHandlers.Dashboard)
		adminGroup.GET("/users", adminHandlers.ListUsers)
		adminGroup.POST("/users", adminHandlers.CreateUser)
		adminGroup.GET("/users/:id", adminHandlers.GetUser)
		adminGroup.PUT("/users/:id", adminHandlers.UpdateUser)
		adminGroup.DELETE("/users/:id", adminHandlers.DeleteUser)

		// Управление бронированиями
		adminGroup.GET("/bookings", managerHandlers.GetBookingsAsAdmin)
		adminGroup.POST("/booking/:id/approve", managerHandlers.ApproveBooking)
		adminGroup.POST("/booking/:id/reject", managerHandlers.RejectBooking)
		adminGroup.POST("/booking/:id/cancel", managerHandlers.CancelBooking)

		// Управление турами
		adminGroup.GET("/tours", adminHandlers.ListTours)
		adminGroup.POST("/tour", adminHandlers.CreateTour)
		adminGroup.GET("/tour/:id", adminHandlers.GetTour)
		adminGroup.PUT("/tour/:id", adminHandlers.UpdateTour)
	}

	// === Менеджер ===
	managerGroup := r.Group("/manager")
	managerGroup.Use(managerHandlers.AuthMiddleware())
	{
		// Корневой маршрут - перенаправление на клиентов
		managerGroup.GET("/", func(c *gin.Context) {
			c.Redirect(302, "/manager/clients")
		})

		// Управление клиентами
		managerGroup.GET("/clients", managerHandlers.ListClients)
		managerGroup.POST("/client", managerHandlers.CreateClient)
		managerGroup.GET("/client/:id", managerHandlers.GetClient)
		managerGroup.PUT("/client/:id", managerHandlers.UpdateClient)

		// Управление бронированиями
		managerGroup.GET("/bookings", managerHandlers.GetBookings)
		managerGroup.POST("/booking/:id/approve", managerHandlers.ApproveBooking)
		managerGroup.POST("/booking/:id/reject", managerHandlers.RejectBooking)
		managerGroup.POST("/booking/:id/cancel", managerHandlers.CancelBooking)

		// Управление турами
		managerGroup.GET("/tours", managerHandlers.ListTours)
		managerGroup.POST("/tour", managerHandlers.CreateTour)
		managerGroup.GET("/tour/:id", managerHandlers.GetTour)
		managerGroup.PUT("/tour/:id", managerHandlers.UpdateTour)
	}

	serverAddr := ":" + cfg.Server.Port
	log.Printf("🚀 Server started on http://localhost%s", serverAddr)
	log.Fatal(r.Run(serverAddr))
}

func connString(dbCfg config.DatabaseConfig) string {
	return "host=" + dbCfg.Host +
		" port=" + dbCfg.Port +
		" user=" + dbCfg.User +
		" password=" + dbCfg.Password +
		" dbname=" + dbCfg.Name +
		" sslmode=" + dbCfg.SSLMode
}
