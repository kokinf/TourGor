package manager

import (
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"tourgor/internal/model"
	"tourgor/internal/service"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
)

type Handler struct {
	service *service.Service
}

func NewHandler(s *service.Service) *Handler {
	return &Handler{service: s}
}

// AuthMiddleware — разрешает менеджеру и админу
func (h *Handler) AuthMiddleware() gin.HandlerFunc {
	return func(c *gin.Context) {
		sessionID, err := c.Cookie("user_session")
		if err != nil {
			c.Redirect(302, "/auth")
			c.Abort()
			return
		}

		user, err := h.service.GetUserByID(sessionID)
		if err != nil || (user.Role != "manager" && user.Role != "admin") {
			c.Redirect(302, "/auth")
			c.Abort()
			return
		}
		c.Set("currentUser", user)
		c.Next()
	}
}

// === Управление клиентами ===

func (h *Handler) ListClients(c *gin.Context) {
	clients, err := h.service.GetUsersByRole("client")
	if err != nil {
		clients = []model.User{}
	}

	c.HTML(http.StatusOK, "dashboard_men.html", gin.H{
		"View":    "clients",
		"User":    c.MustGet("currentUser").(*model.User),
		"Clients": clients,
	})
}

func (h *Handler) CreateClient(c *gin.Context) {
	var input struct {
		FullName string `json:"full_name"`
		Email    string `json:"email"`
		Password string `json:"password"`
		Phone    string `json:"phone"`
	}
	if err := c.ShouldBindJSON(&input); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Неверный формат данных"})
		return
	}

	err := h.service.RegisterClientWithPhone(input.Email, input.FullName, input.Password, input.Phone)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true})
}

func (h *Handler) GetClient(c *gin.Context) {
	clientID := c.Param("id")
	client, err := h.service.GetUserByID(clientID)
	if err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "Клиент не найден"})
		return
	}
	// Убедимся, что это клиент
	if client.Role != "client" {
		c.JSON(http.StatusNotFound, gin.H{"error": "Пользователь не является клиентом"})
		return
	}
	c.JSON(http.StatusOK, client)
}

func (h *Handler) UpdateClient(c *gin.Context) {
	clientID := c.Param("id")
	var input struct {
		FullName string `json:"full_name"`
		Email    string `json:"email"`
		Phone    string `json:"phone"`
	}
	if err := c.ShouldBindJSON(&input); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Неверный формат данных"})
		return
	}

	// Получаем текущего клиента для проверки
	currentClient, err := h.service.GetUserByID(clientID)
	if err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "Клиент не найден"})
		return
	}
	if currentClient.Role != "client" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Пользователь не является клиентом"})
		return
	}

	// Обновляем только имя и телефон (без email для безопасности)
	err = h.service.UpdateUser(clientID, input.FullName, input.Phone)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true})
}

// === Управление бронированиями ===

func (h *Handler) GetBookings(c *gin.Context) {
	bookings, err := h.service.GetManagerBookings()
	if err != nil {
		bookings = []map[string]interface{}{}
	}

	c.HTML(http.StatusOK, "dashboard_men.html", gin.H{
		"View":     "bookings",
		"User":     c.MustGet("currentUser").(*model.User),
		"Bookings": bookings,
	})
}

// For admin dashboard
func (h *Handler) GetBookingsAsAdmin(c *gin.Context) {
	bookings, err := h.service.GetManagerBookings()
	if err != nil {
		bookings = []map[string]interface{}{}
	}

	c.HTML(http.StatusOK, "dashboard_adm.html", gin.H{
		"View":     "bookings",
		"User":     c.MustGet("currentUser").(*model.User),
		"Bookings": bookings,
	})
}

// === Управление турами ===

func (h *Handler) ListTours(c *gin.Context) {
	tours, err := h.service.GetAllTours()
	if err != nil {
		tours = []model.Tour{}
	}

	c.HTML(http.StatusOK, "dashboard_men.html", gin.H{
		"View":  "tours",
		"User":  c.MustGet("currentUser").(*model.User),
		"Tours": tours,
	})
}

func (h *Handler) CreateTour(c *gin.Context) {
	// Парсим форму
	title := c.PostForm("title")
	description := c.PostForm("description")
	country := c.PostForm("country")
	city := c.PostForm("city")
	priceStr := c.PostForm("price")
	tourType := c.PostForm("tour_type")

	// Проверяем обязательные поля
	if title == "" || description == "" || country == "" || priceStr == "" || tourType == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Все обязательные поля должны быть заполнены"})
		return
	}

	// Преобразуем цену
	price, err := strconv.ParseFloat(priceStr, 64)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Неверный формат цены"})
		return
	}

	// Проверяем, есть ли файл
	file, err := c.FormFile("image")
	var imageURL string = ""

	if err == nil {
		// Создаем папку uploads, если её нет
		if _, err := os.Stat("uploads"); os.IsNotExist(err) {
			os.Mkdir("uploads", 0755)
		}

		// Генерируем уникальное имя файла
		filename := uuid.New().String() + filepath.Ext(file.Filename)
		filePath := filepath.Join("uploads", filename)
		fileUrl := "/uploads/" + filename

		// Сохраняем файл
		if err := c.SaveUploadedFile(file, filePath); err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "Ошибка сохранения файла"})
			return
		}

		imageURL = fileUrl
	}

	err = h.service.CreateTour(title, description, country, city, tourType, price, imageURL)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Ошибка создания тура"})
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true})
}

func (h *Handler) GetTour(c *gin.Context) {
	tourID := c.Param("id")
	tour, err := h.service.GetTourByID(tourID)
	if err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "Тур не найден"})
		return
	}
	c.JSON(http.StatusOK, tour)
}

func (h *Handler) UpdateTour(c *gin.Context) {
	tourID := c.Param("id")

	// Получаем текущий тур
	currentTour, err := h.service.GetTourByID(tourID)
	if err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "Тур не найден"})
		return
	}

	// Парсим форму
	title := c.PostForm("title")
	description := c.PostForm("description")
	country := c.PostForm("country")
	city := c.PostForm("city")
	priceStr := c.PostForm("price")
	tourType := c.PostForm("tour_type")
	isActiveStr := c.PostForm("is_active")

	// Проверяем обязательные поля
	if title == "" || description == "" || country == "" || priceStr == "" || tourType == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Все обязательные поля должны быть заполнены"})
		return
	}

	// Преобразуем цену
	price, err := strconv.ParseFloat(priceStr, 64)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Неверный формат цены"})
		return
	}

	// Преобразуем активность
	isActive := false
	if isActiveStr == "true" {
		isActive = true
	}

	// Проверяем, есть ли файл
	file, err := c.FormFile("image")
	var imageURL string = currentTour.ImageURL

	if err == nil {
		// Создаем папку uploads, если её нет
		if _, err := os.Stat("uploads"); os.IsNotExist(err) {
			os.Mkdir("uploads", 0755)
		}

		// Генерируем уникальное имя файла
		filename := uuid.New().String() + filepath.Ext(file.Filename)
		filePath := filepath.Join("uploads", filename)
		fileUrl := "/uploads/" + filename

		// Сохраняем файл
		if err := c.SaveUploadedFile(file, filePath); err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "Ошибка сохранения файла"})
			return
		}

		imageURL = fileUrl
	}

	// Обновляем тур
	err = h.service.UpdateTour(tourID, title, description, country, city, tourType, price, imageURL, isActive)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Ошибка обновления тура"})
		return
	}

	c.JSON(http.StatusOK, gin.H{"success": true})
}

// === Все действия — общие для менеджера и админа ===

func (h *Handler) ApproveBooking(c *gin.Context) {
	bookingID := c.Param("id")
	err := h.service.ApproveBooking(bookingID)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Ошибка одобрения бронирования"})
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true})
}

func (h *Handler) RejectBooking(c *gin.Context) {
	bookingID := c.Param("id")
	err := h.service.RejectBooking(bookingID)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Ошибка отклонения бронирования"})
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true})
}

func (h *Handler) CancelBooking(c *gin.Context) {
	bookingID := c.Param("id")
	err := h.service.CancelBooking(bookingID)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Ошибка отмены бронирования"})
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true})
}
