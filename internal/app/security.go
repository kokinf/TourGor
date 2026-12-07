package app

import (
	"strings"
	"tourgor/internal/config"

	"github.com/gin-gonic/gin"
)

// Добавляет защитные заголовки ответа
func securityHeaders(cfg *config.Config) gin.HandlerFunc {
	images := []string{"'self'"}
	for _, host := range cfg.Server.ImageHosts {
		images = append(images, "https://"+host)
	}
	policy := "default-src 'self'; script-src 'self'; style-src 'self'; font-src 'self'; img-src " + strings.Join(images, " ") + "; connect-src 'self'; object-src 'none'; base-uri 'none'; form-action 'self'; frame-ancestors 'none'"
	return func(c *gin.Context) {
		c.Header("Content-Security-Policy", policy)
		c.Header("X-Content-Type-Options", "nosniff")
		c.Header("X-Frame-Options", "DENY")
		c.Header("Referrer-Policy", "strict-origin-when-cross-origin")
		if cfg.Auth.Environment == "production" {
			c.Header("Strict-Transport-Security", "max-age=31536000")
		}
		c.Next()
	}
}
