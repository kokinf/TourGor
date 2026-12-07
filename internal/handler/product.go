package handler

import (
	"encoding/json"
	"errors"
	"strconv"
	"strings"
	"time"
	"tourgor/internal/model"
	"tourgor/internal/repository"
	"tourgor/internal/service"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
)

type ProductHandler struct {
	Service    *service.Service
	ImageHosts []string
}

// Отменяет заявку через совместимый маршрут
func (h *ProductHandler) LegacyClientCancel(c *gin.Context) {
	var input struct {
		BookingID uuid.UUID `json:"booking_id"`
	}
	if !BindJSON(c, &input) {
		return
	}
	if input.BookingID == uuid.Nil {
		Error(c, 400, "invalid_id", "Некорректная заявка", nil)
		return
	}
	reply(c, 200, gin.H{"status": "cancelled"}, h.Service.Transition(c.Request.Context(), CurrentUser(c), input.BookingID, "cancelled", "", c.GetString("request_id")))
}

// Возвращает понятное объяснение конфликта
func ConflictMessage(code string) string {
	messages := map[string]string{"legacy_reconciliation_required": "Сначала выполните сверку исторических подтверждённых заявок этого выезда через CLI", "last_admin": "Нельзя отключить или понизить последнего активного администратора", "price_changed": "Цена изменилась. Проверьте новую сводку и подтвердите её повторно", "departure_changed": "Даты выезда изменились. Проверьте новую сводку и подтвердите её повторно", "quote_expired": "Сводка истекла. Получите новую перед подтверждением", "capacity_exceeded": "Для группы недостаточно мест или вместимость меньше подтверждённых мест", "idempotency_conflict": "Этот ключ уже использован для другого запроса", "invalid_transition": "Этот переход статуса недопустим", "departure_started": "Выезд уже начался. Операция недоступна", "departure_unavailable": "Выезд недоступен для этой операции", "legacy_requires_recreation": "Историческую заявку необходимо создать заново", "passenger_in_booking": "Сначала отмените будущие заявки с этим участником", "departure_has_bookings": "Даты выезда с заявками менять нельзя", "version_conflict": "Данные изменились. Обновите страницу", "quote_mismatch": "Состав отличается от согласованной сводки", "document_limit": "Достигнут лимит документов пассажира"}
	if m := messages[code]; m != "" {
		return m
	}
	return "Состояние изменилось. Обновите данные"
}

// Разбирает идентификатор из маршрута
func idParam(c *gin.Context) (uuid.UUID, bool) {
	id, err := uuid.Parse(c.Param("id"))
	if err != nil {
		Error(c, 400, "invalid_id", "Некорректный идентификатор", nil)
		return uuid.Nil, false
	}
	return id, true
}

// Отправляет результат операции или безопасную ошибку
func reply(c *gin.Context, status int, value any, err error) {
	if err != nil {
		ServiceError(c, err)
		return
	}
	if status == 204 {
		c.Status(204)
	} else {
		c.JSON(status, value)
	}
}

// Проверяет номер и размер страницы
func pagination(c *gin.Context, def, maxSize int) (int, int, bool) {
	page, size := 1, def
	var err error
	if raw, exists := c.GetQuery("page"); exists {
		page, err = strconv.Atoi(raw)
		if err != nil || page < 1 || page > 1000000 {
			Error(c, 422, "validation_error", "Проверьте страницу", map[string]string{"page": "От 1 до 1000000"})
			return 0, 0, false
		}
	}
	if raw, exists := c.GetQuery("page_size"); exists {
		size, err = strconv.Atoi(raw)
		if err != nil || size < 1 || size > maxSize {
			Error(c, 422, "validation_error", "Проверьте размер страницы", map[string]string{"page_size": "Недопустимый размер"})
			return 0, 0, false
		}
	}
	return page, size, true
}

// Проверяет границы календарного фильтра
func dates(c *gin.Context) (string, string, bool) {
	from, to := c.Query("date_from"), c.Query("date_to")
	for _, d := range []string{from, to} {
		if d != "" {
			t, err := time.Parse("2006-01-02", d)
			if err != nil || t.Format("2006-01-02") != d {
				Error(c, 422, "validation_error", "Проверьте даты", nil)
				return "", "", false
			}
		}
	}
	if from != "" && to != "" && to < from {
		Error(c, 422, "validation_error", "Конец окна раньше начала", nil)
		return "", "", false
	}
	return from, to, true
}

// patch применяет разрешённые поля частичного изменения
func patch(c *gin.Context, current any, allowed string, out any) bool {
	var changes map[string]json.RawMessage
	if !BindJSON(c, &changes) {
		return false
	}
	if changes == nil {
		Error(c, 400, "invalid_json", "Ожидается объект", nil)
		return false
	}
	raw, _ := json.Marshal(current)
	var fields map[string]json.RawMessage
	_ = json.Unmarshal(raw, &fields)
	for key, value := range changes {
		if !strings.Contains(","+allowed+",", ","+key+",") || string(value) == "null" {
			Error(c, 400, "invalid_json", "Неизвестное поле или null: "+key, nil)
			return false
		}
		fields[key] = value
	}
	raw, _ = json.Marshal(fields)
	if err := json.Unmarshal(raw, out); err != nil {
		Error(c, 400, "invalid_json", "Неверный формат полей", nil)
		return false
	}
	return true
}

// Возвращает каталог с совместными фильтрами
func (h *ProductHandler) Catalog(c *gin.Context) {
	page, size, ok := pagination(c, 12, 48)
	if !ok {
		return
	}
	from, to, ok := dates(c)
	if !ok {
		return
	}
	f := repository.CatalogFilter{Q: strings.TrimSpace(c.Query("q")), Type: c.Query("type"), Sort: c.DefaultQuery("sort", "departure_asc"), DateFrom: from, DateTo: to, Page: page, Size: size}
	if f.Type != "" && f.Type != "beach" && f.Type != "ski" && f.Type != "excursion" {
		Error(c, 422, "validation_error", "Неизвестный тип тура", nil)
		return
	}
	if f.Sort != "price_asc" && f.Sort != "price_desc" && f.Sort != "departure_asc" {
		Error(c, 422, "validation_error", "Неизвестная сортировка", nil)
		return
	}
	for name, dest := range map[string]**int64{"min_price_minor": &f.Min, "max_price_minor": &f.Max} {
		if raw, exists := c.GetQuery(name); exists {
			v, err := strconv.ParseInt(raw, 10, 64)
			if err != nil || v < 0 || v > 10000000000 {
				Error(c, 422, "validation_error", "Проверьте цену", nil)
				return
			}
			*dest = &v
		}
	}
	if f.Min != nil && f.Max != nil && *f.Min > *f.Max {
		Error(c, 422, "validation_error", "Минимальная цена больше максимальной", nil)
		return
	}
	if raw, exists := c.GetQuery("travelers"); exists {
		v, err := strconv.Atoi(raw)
		if err != nil || v < 1 || v > 10 {
			Error(c, 422, "validation_error", "Участников: 1–10", nil)
			return
		}
		f.Travelers = v
	}
	out, err := h.Service.Catalog(c.Request.Context(), f, CurrentUser(c), strings.Contains(c.FullPath(), "/staff/"))
	reply(c, 200, publicList(out, PublicProduct), err)
}

// Возвращает доступный тур
func (h *ProductHandler) Product(c *gin.Context) {
	id, ok := idParam(c)
	if !ok {
		return
	}
	p, err := h.Service.Product(c.Request.Context(), id, CurrentUser(c), false)
	reply(c, 200, PublicProduct(p), err)
}

// Возвращает выезды выбранного тура
func (h *ProductHandler) Departures(c *gin.Context) {
	id, ok := idParam(c)
	if !ok {
		return
	}
	items, err := h.Service.Departures(c.Request.Context(), id, CurrentUser(c), strings.Contains(c.FullPath(), "/staff/"))
	reply(c, 200, gin.H{"items": publicItems(items, PublicDeparture), "pagination": PaginationDTO{Page: 1, PageSize: max(1, len(items)), Total: len(items)}}, err)
}

// Создаёт или изменяет тур с проверкой ограничений
func (h *ProductHandler) SaveProduct(c *gin.Context) {
	create := c.Request.Method == "POST"
	p := model.Product{IsActive: true}
	if !create {
		id, ok := idParam(c)
		if !ok {
			return
		}
		var err error
		p, err = h.Service.Product(c.Request.Context(), id, CurrentUser(c), true)
		if err != nil {
			ServiceError(c, err)
			return
		}
	}
	input := PublicProduct(p)
	if !patch(c, input, "title,description,country,city,tour_type,image_url,included,excluded,is_active", &input) {
		return
	}
	p, err := h.Service.SaveProduct(c.Request.Context(), CurrentUser(c), input.model(), create, c.GetString("request_id"), h.ImageHosts)
	status := 200
	if create {
		status = 201
	}
	reply(c, status, PublicProduct(p), err)
}

// Сохраняет выезд с учётом вместимости и существующих заявок
func (h *ProductHandler) SaveDeparture(c *gin.Context) {
	create := c.Request.Method == "POST"
	d := model.Departure{IsActive: true}
	if !create {
		id, ok := idParam(c)
		if !ok {
			return
		}
		var err error
		d, err = h.Service.DepartureForEdit(c.Request.Context(), CurrentUser(c), id)
		if err != nil {
			ServiceError(c, err)
			return
		}
	}
	allowed := "tour_id,starts_on,ends_on,capacity,unit_price_minor,is_active"
	if !create {
		allowed += ",version"
	}
	input := PublicDeparture(d)
	if !patch(c, input, allowed, &input) {
		return
	}
	d, err := h.Service.SaveDeparture(c.Request.Context(), CurrentUser(c), input.model(), create, c.GetString("request_id"))
	status := 200
	if create {
		status = 201
	}
	reply(c, status, PublicDeparture(d), err)
}

// Снимает объект с публикации, сохраняя историю
func (h *ProductHandler) Archive(c *gin.Context) {
	id, ok := idParam(c)
	if !ok {
		return
	}
	entity := "tour"
	if strings.Contains(c.FullPath(), "/departures/") {
		entity = "departure"
	}
	reply(c, 204, nil, h.Service.Archive(c.Request.Context(), CurrentUser(c), id, entity, c.GetString("request_id")))
}

// Изменяет только переданные поля профиля
func (h *ProductHandler) PatchProfile(c *gin.Context) {
	var input struct {
		FullName *string `json:"full_name"`
		Phone    *string `json:"phone"`
	}
	if !patch(c, input, "full_name,phone", &input) {
		return
	}
	err := h.Service.PatchProfile(c.Request.Context(), CurrentUser(c), input.FullName, input.Phone)
	if err != nil {
		ServiceError(c, err)
		return
	}
	user, err := h.Service.GetUserByID(c.Request.Context(), CurrentUser(c).ID.String())
	if err != nil {
		ServiceError(c, err)
		return
	}
	c.JSON(200, PublicUser(user))
}

// Возвращает доступных пассажиров
func (h *ProductHandler) People(c *gin.Context) {
	items, err := h.Service.People(c.Request.Context(), CurrentUser(c))
	reply(c, 200, gin.H{"items": publicItems(items, PublicPassenger), "pagination": PaginationDTO{Page: 1, PageSize: max(1, len(items)), Total: len(items)}}, err)
}

// Сохраняет карточку пассажира
func (h *ProductHandler) SavePerson(c *gin.Context) {
	create := c.Request.Method == "POST"
	var p model.Person
	if !create {
		id, ok := idParam(c)
		if !ok {
			return
		}
		var err error
		p, err = h.Service.Person(c.Request.Context(), CurrentUser(c), id)
		if err != nil {
			ServiceError(c, err)
			return
		}
	}
	input := PublicPassenger(p)
	if !patch(c, input, "full_name,birth_date,citizenship", &input) {
		return
	}
	p, err := h.Service.SavePerson(c.Request.Context(), CurrentUser(c), input.model(), create)
	status := 200
	if create {
		status = 201
	}
	reply(c, status, PublicPassenger(p), err)
}

// Мягко удаляет пассажира с проверкой будущих заявок
func (h *ProductHandler) DeletePerson(c *gin.Context) {
	id, ok := idParam(c)
	if !ok {
		return
	}
	reply(c, 204, nil, h.Service.DeletePerson(c.Request.Context(), CurrentUser(c), id))
}

// Рассчитывает условия заявки по актуальному выезду
func (h *ProductHandler) Quote(c *gin.Context) {
	var input BookingSelectionDTO
	if !BindJSON(c, &input) {
		return
	}
	q, err := h.Service.Quote(c.Request.Context(), CurrentUser(c), input.model())
	reply(c, 201, PublicQuote(q), err)
}

// Создаёт заявку с защитой от повторной операции
func (h *ProductHandler) Reserve(c *gin.Context) {
	key, err := uuid.Parse(c.GetHeader("Idempotency-Key"))
	if err != nil || key == uuid.Nil {
		Error(c, 400, "invalid_idempotency_key", "Нужен UUID Idempotency-Key", nil)
		return
	}
	var input ReservationRequest
	if !BindJSON(c, &input) {
		return
	}
	selection := input.BookingSelectionDTO.model()
	command := repository.ReservationInput{BookingSelection: selection, QuoteID: input.QuoteID, Accepted: input.Accepted}
	b, replay, err := h.Service.Reserve(c.Request.Context(), CurrentUser(c), key, command, c.GetString("request_id"))
	var conflict *repository.Conflict
	if errors.As(err, &conflict) && (conflict.Code == "price_changed" || conflict.Code == "departure_changed") {
		q, quoteErr := h.Service.Quote(c.Request.Context(), CurrentUser(c), selection)
		if quoteErr != nil {
			ServiceError(c, quoteErr)
			return
		}
		c.JSON(409, gin.H{"error": gin.H{"code": conflict.Code, "message": ConflictMessage(conflict.Code), "fields": nil, "request_id": c.GetString("request_id")}, "quote": PublicQuote(q)})
		return
	}
	status := 201
	if replay {
		status = 200
	}
	reply(c, status, PublicBooking(b, false), err)
}

// Возвращает доступные заявки с пагинацией
func (h *ProductHandler) Reservations(c *gin.Context) {
	staff := strings.Contains(c.FullPath(), "/staff/")
	def, max := 12, 48
	if staff {
		def, max = 20, 100
	}
	page, size, ok := pagination(c, def, max)
	if !ok {
		return
	}
	from, to, ok := dates(c)
	if !ok {
		return
	}
	status := c.Query("status")
	if status != "" && status != "pending" && status != "confirmed" && status != "rejected" && status != "cancelled" {
		Error(c, 422, "validation_error", "Неизвестный статус", nil)
		return
	}
	out, err := h.Service.Reservations(c.Request.Context(), CurrentUser(c), staff, repository.BookingFilter{Q: c.Query("q"), Status: status, From: from, To: to, Page: page, Size: size})
	reply(c, 200, publicList(out, func(b model.Reservation) BookingDTO { return PublicBooking(b, staff) }), err)
}

// Возвращает заявку вместе с историей
func (h *ProductHandler) Reservation(c *gin.Context) {
	id, ok := idParam(c)
	if !ok {
		return
	}
	b, err := h.Service.Reservation(c.Request.Context(), CurrentUser(c), id, strings.Contains(c.FullPath(), "/staff/"))
	reply(c, 200, PublicBooking(b, strings.Contains(c.FullPath(), "/staff/")), err)
}

// Применяет разрешённое изменение статуса заявки
func (h *ProductHandler) Transition(c *gin.Context) {
	id, ok := idParam(c)
	if !ok {
		return
	}
	var input struct {
		Reason string `json:"reason"`
	}
	if !BindJSON(c, &input) {
		return
	}
	target := "cancelled"
	if strings.HasSuffix(c.FullPath(), "/confirm") {
		target = "confirmed"
	}
	if strings.HasSuffix(c.FullPath(), "/reject") {
		target = "rejected"
	}
	err := h.Service.Transition(c.Request.Context(), CurrentUser(c), id, target, input.Reason, c.GetString("request_id"))
	if err != nil {
		ServiceError(c, err)
		return
	}
	h.Reservation(c)
}

// Устаревшие маршруты сотрудников используют общие транзакции и проверку прав
func (h *ProductHandler) LegacyTransition(c *gin.Context) {
	id, ok := idParam(c)
	if !ok {
		return
	}
	var input struct {
		Reason string `json:"reason"`
	}
	if c.Request.ContentLength != 0 && !BindJSON(c, &input) {
		return
	}
	target := "cancelled"
	if strings.HasSuffix(c.FullPath(), "/approve") {
		target = "confirmed"
	}
	if strings.HasSuffix(c.FullPath(), "/reject") {
		target = "rejected"
	}
	err := h.Service.Transition(c.Request.Context(), CurrentUser(c), id, target, input.Reason, c.GetString("request_id"))
	reply(c, 200, gin.H{"status": target}, err)
}

// Возвращает список пользователей с поиском
func (h *ProductHandler) Accounts(c *gin.Context) {
	page, size, ok := pagination(c, 20, 100)
	if !ok {
		return
	}
	out, err := h.Service.Accounts(c.Request.Context(), CurrentUser(c), c.Query("q"), page, size)
	reply(c, 200, publicList(out, PublicAccount), err)
}

// Возвращает список только клиентских аккаунтов.
func (h *ProductHandler) Clients(c *gin.Context) {
	page, size, ok := pagination(c, 20, 100)
	if !ok {
		return
	}
	out, err := h.Service.Clients(c.Request.Context(), CurrentUser(c), c.Query("q"), page, size)
	reply(c, 200, publicList(out, PublicAccount), err)
}

// Изменяет профиль и активность только клиентского аккаунта.
func (h *ProductHandler) UpdateClient(c *gin.Context) {
	id, ok := idParam(c)
	if !ok {
		return
	}
	var input struct {
		FullName *string `json:"full_name"`
		Phone    *string `json:"phone"`
		IsActive *bool   `json:"is_active"`
	}
	if !BindJSON(c, &input) {
		return
	}
	reply(c, 204, nil, h.Service.UpdateClient(c.Request.Context(), CurrentUser(c), id, input.FullName, input.Phone, input.IsActive, c.GetString("request_id")))
}

// Создаёт учётную запись сотрудника
func (h *ProductHandler) CreateAccount(c *gin.Context) {
	var input struct {
		FullName string `json:"full_name"`
		Email    string `json:"email"`
		Password string `json:"password"`
		Role     string `json:"role"`
	}
	if !BindJSON(c, &input) {
		return
	}
	account, err := h.Service.CreateStaffByAdmin(c.Request.Context(), CurrentUser(c), input.Email, input.FullName, input.Password, input.Role, c.GetString("request_id"))
	reply(c, 201, PublicAccount(account), err)
}

// Изменяет доступ с защитой последнего администратора
func (h *ProductHandler) ChangeAccount(c *gin.Context) {
	id, ok := idParam(c)
	if !ok {
		return
	}
	var input struct {
		Role     *string `json:"role"`
		IsActive *bool   `json:"is_active"`
	}
	if !BindJSON(c, &input) {
		return
	}
	reply(c, 204, nil, h.Service.ChangeAccount(c.Request.Context(), CurrentUser(c), id, input.Role, input.IsActive, c.GetString("request_id")))
}

// Возвращает журнал действий с фильтрами
func (h *ProductHandler) Audit(c *gin.Context) {
	page, size, ok := pagination(c, 20, 100)
	if !ok {
		return
	}
	out, err := h.Service.Audit(c.Request.Context(), CurrentUser(c), c.Query("action"), page, size)
	reply(c, 200, publicList(out, PublicAudit), err)
}

// Регистрирует маршруты приложения
func (h *ProductHandler) Routes(r *gin.Engine) {
	r.GET("/api/v1/tours", h.Catalog)
	r.GET("/api/v1/tours/:id", h.Product)
	r.GET("/api/v1/tours/:id/departures", h.Departures)
	me := r.Group("/api/v1", RequireRoles("client", "manager", "admin"))
	me.PATCH("/me", h.PatchProfile)
	client := r.Group("/api/v1", RequireRoles("client"))
	client.GET("/passengers", h.People)
	client.POST("/passengers", h.SavePerson)
	client.PATCH("/passengers/:id", h.SavePerson)
	client.DELETE("/passengers/:id", h.DeletePerson)
	client.POST("/booking-quotes", h.Quote)
	client.GET("/bookings", h.Reservations)
	client.POST("/bookings", h.Reserve)
	client.GET("/bookings/:id", h.Reservation)
	client.POST("/bookings/:id/cancel", h.Transition)
	staff := r.Group("/api/v1/staff", RequireRoles("manager", "admin"))
	staff.GET("/tours", h.Catalog)
	staff.GET("/tours/:id/departures", h.Departures)
	staff.POST("/tours", h.SaveProduct)
	staff.PATCH("/tours/:id", h.SaveProduct)
	staff.POST("/departures", h.SaveDeparture)
	staff.PATCH("/departures/:id", h.SaveDeparture)
	staff.GET("/clients", h.Clients)
	staff.PATCH("/clients/:id", h.UpdateClient)
	staff.GET("/bookings", h.Reservations)
	staff.GET("/bookings/:id", h.Reservation)
	staff.POST("/bookings/:id/confirm", h.Transition)
	staff.POST("/bookings/:id/reject", h.Transition)
	staff.POST("/bookings/:id/cancel", h.Transition)
	admin := r.Group("/api/v1/admin", RequireRoles("admin"))
	admin.POST("/tours", h.SaveProduct)
	admin.PATCH("/tours/:id", h.SaveProduct)
	admin.POST("/tours/:id/archive", h.Archive)
	admin.POST("/departures", h.SaveDeparture)
	admin.PATCH("/departures/:id", h.SaveDeparture)
	admin.POST("/departures/:id/archive", h.Archive)
	admin.GET("/users", h.Accounts)
	admin.POST("/users", h.CreateAccount)
	admin.PATCH("/users/:id", h.ChangeAccount)
	admin.GET("/audit", h.Audit)
}
