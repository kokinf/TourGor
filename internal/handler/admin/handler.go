package admin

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

func (h *Handler) AuthMiddleware() gin.HandlerFunc {
	return func(c *gin.Context) {
		sessionID, err := c.Cookie("user_session")
		if err != nil {
			c.Redirect(302, "/auth")
			c.Abort()
			return
		}

		user, err := h.service.GetUserByID(sessionID)
		if err != nil || user.Role != "admin" {
			c.Redirect(302, "/auth")
			c.Abort()
			return
		}
		c.Set("currentUser", user)
		c.Next()
	}
}

func (h *Handler) Dashboard(c *gin.Context) {
	stats, _ := h.service.GetAdminDashboardStats()
	managers, _ := h.service.ListManagers()

	c.HTML(http.StatusOK, "dashboard_adm.html", gin.H{
		"User":     c.MustGet("currentUser").(*model.User),
		"Stats":    stats,
		"Managers": managers,
	})
}

func (h *Handler) ListUsers(c *gin.Context) {
	role := c.Query("role")
	var users []model.User
	var err error

	if role == "" {
		users, err = h.service.GetAllUsers()
	} else {
		users, err = h.service.GetUsersByRole(role)
	}
	if err != nil {
		users = []model.User{}
	}

	// Фильтруем администраторов (кроме текущего)
	currentUser := c.MustGet("currentUser").(*model.User)
	var filteredUsers []model.User
	for _, user := range users {
		if user.Role != "admin" || user.ID == currentUser.ID {
			filteredUsers = append(filteredUsers, user)
		}
	}

	c.HTML(http.StatusOK, "dashboard_adm.html", gin.H{
		"View":  "users",
		"User":  currentUser,
		"Users": filteredUsers,
	})
}

func (h *Handler) CreateUser(c *gin.Context) {
	var input struct {
		Role     string `json:"role"`
		FullName string `json:"full_name"`
		Email    string `json:"email"`
		Password string `json:"password"`
		Phone    string `json:"phone"`
	}
	if err := c.ShouldBindJSON(&input); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Неверный формат данных"})
		return
	}

	if input.Role != "manager" && input.Role != "client" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Недопустимая роль"})
		return
	}

	var err error
	if input.Role == "manager" {
		if input.Phone != "" {
			err = h.service.CreateManagerWithPhone(input.FullName, input.Email, input.Password, input.Phone)
		} else {
			err = h.service.CreateManager(input.FullName, input.Email, input.Password)
		}
	} else {
		err = h.service.RegisterClientWithPhone(input.Email, input.FullName, input.Password, input.Phone)
	}

	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true})
}

func (h *Handler) GetUser(c *gin.Context) {
	userID := c.Param("id")
	user, err := h.service.GetUserByID(userID)
	if err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "Пользователь не найден"})
		return
	}
	c.JSON(http.StatusOK, user)
}

func (h *Handler) UpdateUser(c *gin.Context) {
	userID := c.Param("id")
	var input struct {
		FullName string `json:"full_name"`
		Email    string `json:"email"`
		Phone    string `json:"phone"`
		Role     string `json:"role"`
	}
	if err := c.ShouldBindJSON(&input); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Неверный формат данных"})
		return
	}

	// Получаем текущего пользователя
	currentUser, err := h.service.GetUserByID(userID)
	if err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "Пользователь не найден"})
		return
	}

	// Нельзя менять роль администратора
	if currentUser.Role == "admin" && input.Role != "admin" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Нельзя изменить роль администратора"})
		return
	}

	// Используем правильный метод для обновления с ролью
	err = h.service.UpdateUserWithRole(userID, input.FullName, input.Email, input.Phone, input.Role)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true})
}

func (h *Handler) DeleteUser(c *gin.Context) {
	userID := c.Param("id")
	err := h.service.DeleteUser(userID)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true})
}

// === Управление турами ===

func (h *Handler) ListTours(c *gin.Context) {
	tours, err := h.service.GetAllTours()
	if err != nil {
		tours = []model.Tour{}
	}

	c.HTML(http.StatusOK, "dashboard_adm.html", gin.H{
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
