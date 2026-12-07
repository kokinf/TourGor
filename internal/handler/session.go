package handler

import (
	"bytes"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"

	"tourgor/internal/config"
	"tourgor/internal/model"
	"tourgor/internal/repository"
	"tourgor/internal/service"

	"github.com/gin-gonic/gin"
)

type SessionGuard struct {
	Service *service.Service
	Config  config.AuthConfig
}

// Возвращает предусмотренное описание ошибки
func Error(c *gin.Context, status int, code, message string, fields map[string]string) {
	c.AbortWithStatusJSON(status, gin.H{"error": gin.H{"code": code, "message": message, "fields": fields, "request_id": c.GetString("request_id")}})
}

// Преобразует ошибку сервиса в безопасный ответ
func ServiceError(c *gin.Context, err error) {
	var validation *service.ValidationError
	switch {
	case errors.As(err, &validation):
		Error(c, 422, "validation_error", validation.Error(), validation.Fields)
	case errors.Is(err, service.ErrEmailTaken):
		Error(c, 409, "email_taken", "Этот email уже используется", nil)
	case errors.Is(err, service.ErrCurrentPassword):
		Error(c, 422, "validation_error", "Проверьте текущий пароль", map[string]string{"current_password": "Неверный текущий пароль"})
	case errors.Is(err, service.ErrUnauthenticated):
		Error(c, 401, "unauthenticated", "Неверный email или пароль", nil)
	case errors.Is(err, repository.ErrNotFound):
		Error(c, 404, "not_found", "Объект не найден", nil)
	case errors.Is(err, repository.ErrForbidden):
		Error(c, 403, "forbidden", "Недостаточно прав", nil)
	default:
		var conflict *repository.Conflict
		if errors.As(err, &conflict) {
			Error(c, 409, conflict.Code, ConflictMessage(conflict.Code), nil)
			return
		}
		Error(c, 500, "internal_error", "Не удалось выполнить операцию", nil)
	}
}

// Извлекает пользователя текущего запроса
func CurrentUser(c *gin.Context) *model.User {
	user, _ := c.Get("currentUser")
	u, _ := user.(*model.User)
	return u
}

// Извлекает текущую сессию из контекста
func CurrentSession(c *gin.Context) *model.Session {
	value, _ := c.Get("session")
	s, _ := value.(*model.Session)
	return s
}

// Выбирает имя cookie для режима приложения
func (g *SessionGuard) CookieName() string {
	if g.Config.LocalHTTP {
		return "tourgor_session"
	}
	return "__Host-tourgor_session"
}

// Извлекает токен сессии из запроса
func (g *SessionGuard) Token(c *gin.Context) string {
	token, _ := c.Cookie(g.CookieName())
	return token
}

// Устанавливает или удаляет cookie с одинаковыми параметрами
func (g *SessionGuard) SetCookie(c *gin.Context, token string, session *model.Session) {
	cookie := &http.Cookie{Name: g.CookieName(), Value: token, Path: "/", Secure: !g.Config.LocalHTTP, HttpOnly: true, SameSite: http.SameSiteLaxMode, MaxAge: -1, Expires: time.Unix(1, 0)}
	if session != nil {
		cookie.MaxAge = int(session.ExpiresAt.Sub(session.CreatedAt).Seconds())
		cookie.Expires = session.ExpiresAt
	}
	http.SetCookie(c.Writer, cookie)
}

// Load загружает сессию и пользователя для запроса
func (g *SessionGuard) Load() gin.HandlerFunc {
	return func(c *gin.Context) {
		if strings.HasPrefix(c.Request.URL.Path, "/static/") || strings.HasPrefix(c.Request.URL.Path, "/health/") {
			c.Next()
			return
		}
		token := g.Token(c)
		if token != "" {
			session, err := g.Service.FindSession(c.Request.Context(), token)
			if err != nil && !errors.Is(err, service.ErrUnauthenticated) {
				Error(c, 503, "service_unavailable", "Сервис временно недоступен", nil)
				return
			}
			if err == nil {
				c.Set("session", session)
				if session.User != nil {
					c.Header("Cache-Control", "private, no-store")
					c.Set("currentUser", session.User)
				}
			}
		}
		c.Next()
	}
}

// CSRF проверяет токен и источник изменяющего запроса
func (g *SessionGuard) CSRF() gin.HandlerFunc {
	return func(c *gin.Context) {
		if c.Request.Method == http.MethodGet || c.Request.Method == http.MethodHead || c.Request.Method == http.MethodOptions {
			c.Next()
			return
		}
		session := CurrentSession(c)
		path := c.Request.URL.Path
		if strings.HasPrefix(path, "/api/v1/") && path != "/api/v1/auth/login" && path != "/api/v1/auth/register" && (session == nil || session.User == nil) {
			Error(c, 401, "unauthenticated", "Требуется вход", nil)
			return
		}
		origin := c.GetHeader("Origin")
		if (origin != "" && origin != g.Config.Origin) || c.GetHeader("Sec-Fetch-Site") == "cross-site" {
			Error(c, 403, "csrf_invalid", "Недопустимый источник запроса", nil)
			return
		}
		token := c.GetHeader("X-CSRF-Token")
		if token == "" {
			contentType, _, _ := mime.ParseMediaType(c.GetHeader("Content-Type"))
			if contentType == "application/x-www-form-urlencoded" || contentType == "multipart/form-data" {
				token = c.PostForm("csrf_token")
			}
		}
		if session == nil || len(token) != 43 || subtle.ConstantTimeCompare([]byte(token), []byte(session.CSRFToken)) != 1 {
			Error(c, 403, "csrf_invalid", "Обновите страницу и повторите действие", nil)
			return
		}
		c.Next()
	}
}

// Выдаёт токен текущей сессии
func (g *SessionGuard) CSRFToken(c *gin.Context) {
	c.Header("Cache-Control", "private, no-store")
	session := CurrentSession(c)
	if session == nil {
		var token string
		var err error
		session, token, err = g.Service.StartSession(c.Request.Context(), nil, g.Token(c))
		if err != nil {
			Error(c, 503, "service_unavailable", "Сервис временно недоступен", nil)
			return
		}
		g.SetCookie(c, token, session)
	}
	c.JSON(http.StatusOK, gin.H{"csrf_token": session.CSRFToken})
}

// Проверяет разрешённую роль пользователя
func RequireRoles(roles ...string) gin.HandlerFunc {
	return func(c *gin.Context) {
		user := CurrentUser(c)
		if user == nil {
			if c.Request.Method == http.MethodGet && !strings.HasPrefix(c.Request.URL.Path, "/api/") && !strings.Contains(c.GetHeader("Accept"), "application/json") {
				c.Redirect(http.StatusSeeOther, "/auth")
				c.Abort()
				return
			}
			Error(c, 401, "unauthenticated", "Требуется вход", nil)
			return
		}
		for _, role := range roles {
			if user.Role == role {
				c.Next()
				return
			}
		}
		Error(c, 403, "forbidden", "Недостаточно прав", nil)
	}
}

// Ограничивает размер тела до его разбора
func BodyLimit() gin.HandlerFunc {
	return func(c *gin.Context) {
		limit := int64(1 << 20)
		contentType, _, _ := mime.ParseMediaType(c.GetHeader("Content-Type"))
		if contentType == "multipart/form-data" {
			limit = 11 << 20
		}
		if c.Request.ContentLength > limit {
			Error(c, 413, "body_too_large", "Превышен допустимый размер запроса", nil)
			return
		}
		c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, limit)
		c.Next()
	}
}

// BindJSON проверяет и разбирает JSON запроса
func BindJSON(c *gin.Context, value any) bool {
	contentType, _, _ := mime.ParseMediaType(c.GetHeader("Content-Type"))
	if contentType != "application/json" {
		Error(c, 415, "unsupported_media_type", "Ожидается JSON", nil)
		return false
	}
	data, readErr := io.ReadAll(c.Request.Body)
	if readErr != nil {
		var limit *http.MaxBytesError
		if errors.As(readErr, &limit) {
			Error(c, 413, "body_too_large", "Превышен допустимый размер запроса", nil)
		} else {
			Error(c, 400, "invalid_json", "Не удалось прочитать JSON", nil)
		}
		return false
	}
	if !utf8.Valid(data) {
		Error(c, 400, "invalid_json", "JSON должен быть в UTF-8", nil)
		return false
	}
	if trimmed := bytes.TrimSpace(data); len(trimmed) == 0 || trimmed[0] != '{' {
		Error(c, 400, "invalid_json", "Ожидается JSON-объект", nil)
		return false
	}
	decoder := json.NewDecoder(bytes.NewReader(data))
	var fields map[string]json.RawMessage
	if json.Unmarshal(data, &fields) == nil {
		for _, raw := range fields {
			if bytes.Equal(bytes.TrimSpace(raw), []byte("null")) {
				Error(c, 400, "invalid_json", "Поля запроса не принимают null; используйте пустую строку для очистки телефона", nil)
				return false
			}
		}
	}
	decoder.DisallowUnknownFields()
	err := decoder.Decode(value)
	if err == nil {
		var extra any
		if trailing := decoder.Decode(&extra); !errors.Is(trailing, io.EOF) {
			err = errors.New("trailing JSON")
		}
	}
	if err != nil {
		Error(c, 400, "invalid_json", "Неверный формат JSON", nil)
		return false
	}
	return true
}
