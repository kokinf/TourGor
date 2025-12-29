package client

import (
	"net/http"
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

func (h *Handler) HomePage(c *gin.Context) {
	user, _ := h.service.GetUserFromCookie(c)
	c.HTML(http.StatusOK, "home.html", gin.H{"User": user})
}

func (h *Handler) ShowAuthPage(c *gin.Context) {
	c.HTML(http.StatusOK, "universal_auth.html", gin.H{})
}

func (h *Handler) Logout(c *gin.Context) {
	cookie := &http.Cookie{
		Name:     "user_session",
		Value:    "",
		MaxAge:   -1,
		Path:     "/",
		Domain:   "",
		Secure:   false,
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
	}
	c.Header("Set-Cookie", cookie.String())
	c.Redirect(302, "/")
}

func (h *Handler) CheckSession(c *gin.Context) {
	sessionID, err := c.Cookie("user_session")
	if err != nil {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "Не авторизован"})
		return
	}

	user, err := h.service.GetUserByID(sessionID)
	if err != nil || user.Role != "client" {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "Не авторизован"})
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"full_name": user.FullName,
		"email":     user.Email,
		"role":      user.Role,
	})
}

func (h *Handler) ClientAuthMiddleware() gin.HandlerFunc {
	return func(c *gin.Context) {
		sessionID, err := c.Cookie("user_session")
		if err != nil {
			c.Redirect(302, "/auth")
			c.Abort()
			return
		}

		user, err := h.service.GetUserByID(sessionID)
		if err != nil || user.Role != "client" {
			c.Redirect(302, "/auth")
			c.Abort()
			return
		}
		c.Set("currentUser", user)
		c.Next()
	}
}

// === Профиль и данные ===

func (h *Handler) ProfilePage(c *gin.Context) {
	user := c.MustGet("currentUser").(*model.User)

	allBookings, _ := h.service.GetBookingsByUserID(user.ID.String())

	var activeBookings, archivedBookings []model.Booking
	for _, booking := range allBookings {
		if booking.Status == "pending" || booking.Status == "confirmed" {
			activeBookings = append(activeBookings, booking)
		} else {
			archivedBookings = append(archivedBookings, booking)
		}
	}

	passengers, _ := h.service.GetPassengersByUserID(user.ID.String())

	for i := range passengers {
		docs, _ := h.service.GetDocumentsByPassengerID(passengers[i].ID.String())
		passengers[i].Documents = docs
	}

	phone := "Не указан"
	if user.Phone != nil {
		phone = *user.Phone
	}

	c.HTML(http.StatusOK, "profile.html", gin.H{
		"User":             user,
		"Phone":            phone,
		"BonusPoints":      0,
		"ActiveBookings":   activeBookings,
		"ArchivedBookings": archivedBookings,
		"Passengers":       passengers,
	})
}

// === Поиск и бронирование ===

func (h *Handler) Search(c *gin.Context) {
	var input struct {
		Query    string  `json:"query"`
		To       string  `json:"to"`
		TourType string  `json:"tour_type"`
		DateFrom string  `json:"date_from"`
		DateTo   string  `json:"date_to"`
		MinPrice float64 `json:"min_price"`
		MaxPrice float64 `json:"max_price"`
	}
	if err := c.ShouldBindJSON(&input); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Неверный формат данных"})
		return
	}

	var tours []model.Tour
	var err error

	if input.Query != "" {
		// Контекстный поиск с дополнительными фильтрами
		tours, err = h.service.SearchToursContextWithFilters(input.Query, input.TourType, input.MinPrice, input.MaxPrice)
	} else {
		// Атрибутный поиск
		tours, err = h.service.SearchTours(input.To, input.TourType, input.DateFrom, input.DateTo, input.MinPrice, input.MaxPrice)
	}

	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Ошибка поиска"})
		return
	}
	c.JSON(http.StatusOK, tours)
}

func (h *Handler) TourDetail(c *gin.Context) {
	tour, err := h.service.GetTourByID(c.Param("id"))
	if err != nil {
		c.HTML(http.StatusNotFound, "home.html", gin.H{"Error": "Тур не найден"})
		return
	}

	user, _ := h.service.GetUserFromCookie(c)
	c.HTML(http.StatusOK, "tour_detail.html", gin.H{"Tour": tour, "User": user})
}

func (h *Handler) CreateBooking(c *gin.Context) {
	user := c.MustGet("currentUser").(*model.User)

	var input struct {
		TourID      string `json:"tour_id"`
		TravelStart string `json:"travel_start"`
		TravelEnd   string `json:"travel_end"`
		Adults      int    `json:"adults"`
		Children    int    `json:"children"`
	}
	if err := c.ShouldBindJSON(&input); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Неверный формат данных"})
		return
	}

	err := h.service.CreateBooking(user.ID.String(), input.TourID, input.TravelStart, input.TravelEnd, input.Adults, input.Children)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Ошибка бронирования"})
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true})
}

// === Отмена бронирования клиентом ===

func (h *Handler) CancelBooking(c *gin.Context) {
	user := c.MustGet("currentUser").(*model.User)
	var input struct {
		BookingID string `json:"booking_id"`
	}
	if err := c.ShouldBindJSON(&input); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Неверный формат данных"})
		return
	}

	booking, err := h.service.GetBookingByID(input.BookingID)
	if err != nil || booking.UserID.String() != user.ID.String() {
		c.JSON(http.StatusForbidden, gin.H{"error": "Доступ запрещён"})
		return
	}

	err = h.service.CancelBooking(input.BookingID)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Ошибка отмены"})
		return
	}

	c.JSON(http.StatusOK, gin.H{"success": true})
}

// === Пассажиры и документы ===

func (h *Handler) AddPassenger(c *gin.Context) {
	user := c.MustGet("currentUser").(*model.User)
	var input struct {
		FullName    string `json:"full_name"`
		BirthDate   string `json:"birth_date"`
		Citizenship string `json:"citizenship"`
	}
	if err := c.ShouldBindJSON(&input); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Неверный формат данных"})
		return
	}
	err := h.service.CreatePassenger(user.ID.String(), input.FullName, input.BirthDate, input.Citizenship)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Ошибка добавления"})
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true})
}

func (h *Handler) UploadDocument(c *gin.Context) {
	user := c.MustGet("currentUser").(*model.User)

	file, err := c.FormFile("document")
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Файл не загружен"})
		return
	}

	passengerID := c.PostForm("passenger_id")
	docType := c.PostForm("doc_type")
	if passengerID == "" || docType == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Не указаны данные"})
		return
	}

	passenger, err := h.service.GetPassengerByID(passengerID)
	if err != nil || passenger.UserID.String() != user.ID.String() {
		c.JSON(http.StatusForbidden, gin.H{"error": "Доступ запрещён"})
		return
	}

	fileName := uuid.NewString() + "_" + file.Filename
	filePath := "uploads/" + fileName
	if err := c.SaveUploadedFile(file, filePath); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Ошибка сохранения"})
		return
	}

	err = h.service.UploadDocument(passengerID, docType, filePath, file.Filename)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Ошибка загрузки"})
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true})
}

func (h *Handler) DeletePassenger(c *gin.Context) {
	user := c.MustGet("currentUser").(*model.User)
	passengerID := c.Param("id")
	err := h.service.DeletePassenger(passengerID, user.ID.String())
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Ошибка удаления"})
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true})
}

func (h *Handler) UpdateProfile(c *gin.Context) {
	user := c.MustGet("currentUser").(*model.User)
	var input struct {
		FullName string `json:"full_name"`
		Phone    string `json:"phone"`
	}
	if err := c.ShouldBindJSON(&input); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Неверный формат"})
		return
	}
	err := h.service.UpdateUser(user.ID.String(), input.FullName, input.Phone)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Ошибка обновления"})
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true})
}

// === API ===

func (h *Handler) GetActiveTours(c *gin.Context) {
	tours, err := h.service.GetAllActiveTours()
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Ошибка загрузки"})
		return
	}
	c.JSON(http.StatusOK, tours)
}
