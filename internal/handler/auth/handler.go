package auth

import (
	"errors"
	"math"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
	"tourgor/internal/handler"
	"tourgor/internal/service"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
)

type Handler struct {
	service  *service.Service
	sessions *handler.SessionGuard
	limits   limiter
	now      func() time.Time
}

// Создаёт обработчик аутентификации
func NewHandler(s *service.Service, sessions *handler.SessionGuard) *Handler {
	return &Handler{service: s, sessions: sessions, now: time.Now}
}

// Возвращает ответ об ограничении попыток
func (h *Handler) limited(c *gin.Context, wait time.Duration) bool {
	if wait <= 0 {
		return false
	}
	c.Header("Retry-After", strconv.Itoa(max(1, int(math.Ceil(wait.Seconds())))))
	handler.Error(c, 429, "rate_limited", "Слишком много попыток. Повторите позже", nil)
	return true
}

// Проверяет учётные данные и начинает новую сессию
func (h *Handler) Login(c *gin.Context) {
	c.Header("Cache-Control", "private, no-store")
	if h.limited(c, h.limits.take("login-ip:"+c.ClientIP(), 50, 15*time.Minute, h.now())) {
		return
	}
	var input struct {
		Email    string `json:"email"`
		Password string `json:"password"`
		ReturnTo string `json:"return_to"`
	}
	if !handler.BindJSON(c, &input) {
		return
	}
	key := "login-pair:" + c.ClientIP() + ":" + service.NormalizeEmail(input.Email)
	if h.limited(c, h.limits.take(key, 5, 15*time.Minute, h.now())) {
		return
	}
	user, err := h.service.UniversalLogin(c.Request.Context(), input.Email, input.Password)
	if !errors.Is(err, service.ErrUnauthenticated) {
		h.limits.release(key)
	}
	if err != nil {
		handler.ServiceError(c, err)
		return
	}
	session, token, err := h.service.StartSession(c.Request.Context(), user, h.sessions.Token(c))
	if err != nil {
		handler.ServiceError(c, err)
		return
	}
	h.sessions.SetCookie(c, token, session)
	target := "/"
	if user.Role == "admin" {
		target = "/admin/dashboard"
	} else if user.Role == "manager" {
		target = "/manager"
	}
	if safeReturnTo(input.ReturnTo) {
		target = input.ReturnTo
	}
	c.JSON(200, gin.H{"user": handler.PublicUser(user), "role": user.Role, "full_name": user.FullName, "redirect": target})
}

// Проверяет внутренний адрес возврата
func safeReturnTo(target string) bool {
	if target == "" || strings.ContainsAny(target, "\\\r\n") {
		return false
	}
	u, err := url.Parse(target)
	if err != nil || u.IsAbs() || u.Host != "" || strings.HasPrefix(u.Path, "//") {
		return false
	}
	switch u.Path {
	case "/", "/tours", "/profile":
		return true
	}
	if strings.HasPrefix(u.Path, "/tour/") {
		_, err := uuid.Parse(strings.TrimPrefix(u.Path, "/tour/"))
		return err == nil
	}
	return false
}

// Создаёт клиентскую учётную запись
func (h *Handler) Register(c *gin.Context) {
	if handler.CurrentUser(c) != nil {
		handler.Error(c, 403, "forbidden", "Для регистрации нового клиента сначала выйдите из кабинета", nil)
		return
	}

	if h.limited(c, h.limits.take("register:"+c.ClientIP(), 10, time.Hour, h.now())) {
		return
	}
	var input struct {
		FullName string `json:"full_name"`
		Email    string `json:"email"`
		Password string `json:"password"`
	}
	if !handler.BindJSON(c, &input) {
		return
	}
	if err := h.service.RegisterClient(c.Request.Context(), input.Email, input.FullName, input.Password); err != nil {
		handler.ServiceError(c, err)
		return
	}
	c.JSON(201, gin.H{"success": true, "message": "Регистрация завершена. Войдите в аккаунт.", "redirect": "/auth"})
}

// Отзывает сессию и удаляет cookie
func (h *Handler) Logout(c *gin.Context) {
	if err := h.service.RevokeSession(c.Request.Context(), h.sessions.Token(c)); err != nil {
		handler.ServiceError(c, err)
		return
	}
	h.sessions.SetCookie(c, "", nil)
	c.Header("Cache-Control", "private, no-store")
	if strings.Contains(c.GetHeader("Accept"), "application/json") || strings.HasPrefix(c.Request.URL.Path, "/api/") {
		c.Status(http.StatusNoContent)
	} else {
		c.Redirect(http.StatusSeeOther, "/")
	}
}

// Возвращает профиль текущего пользователя
func (h *Handler) Me(c *gin.Context) {
	c.Header("Cache-Control", "private, no-store")
	c.JSON(200, handler.PublicUser(handler.CurrentUser(c)))
}

// Меняет пароль и обновляет сессии атомарно
func (h *Handler) ChangePassword(c *gin.Context) {
	var input struct {
		Current string `json:"current_password"`
		New     string `json:"new_password"`
	}
	if !handler.BindJSON(c, &input) {
		return
	}
	session, token, err := h.service.ChangePassword(c.Request.Context(), handler.CurrentUser(c), input.Current, input.New)
	if err != nil {
		handler.ServiceError(c, err)
		return
	}
	h.sessions.SetCookie(c, token, session)
	c.Header("Cache-Control", "private, no-store")
	c.JSON(200, gin.H{"success": true})
}
