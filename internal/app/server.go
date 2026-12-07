package app

import (
	"context"
	"errors"
	"log/slog"
	"net"
	"net/http"
	"time"
	"tourgor/internal/observability"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
)

// Обслуживает запросы и завершает активные соединения при остановке
func serve(ctx context.Context, srv *http.Server, listener net.Listener, timeout time.Duration) error {
	finished := make(chan error, 1)
	go func() { finished <- srv.Serve(listener) }()
	slog.Info("server listening", "address", listener.Addr().String())
	select {
	case err := <-finished:
		if errors.Is(err, http.ErrServerClosed) {
			return nil
		}
		return errors.New("HTTP server failed")
	case <-ctx.Done():
		shutdownCtx, cancel := context.WithTimeout(context.Background(), timeout)
		defer cancel()
		err := srv.Shutdown(shutdownCtx)
		if err != nil {
			if closeErr := srv.Close(); closeErr != nil {
				return errors.New("HTTP shutdown and forced close failed")
			}
		}
		serveErr := <-finished
		if err != nil {
			return errors.New("HTTP shutdown exceeded deadline; active connections closed")
		}
		if serveErr != nil && !errors.Is(serveErr, http.ErrServerClosed) {
			return errors.New("HTTP server failed during shutdown")
		}
		return nil
	}
}

// Учитывает результат и длительность запроса
func recordMetrics(recorder *observability.Recorder) gin.HandlerFunc {
	return func(c *gin.Context) {
		started := time.Now()
		c.Next()
		recorder.Observe(c.Request.Method, c.FullPath(), c.Writer.Status(), time.Since(started))
	}
}

// Ограничивает время обработки запроса
func requestDeadline(timeout time.Duration) gin.HandlerFunc {
	return func(c *gin.Context) {
		ctx, cancel := context.WithTimeout(c.Request.Context(), timeout)
		defer cancel()
		c.Request = c.Request.WithContext(ctx)
		c.Next()
	}
}

// Записывает безопасные сведения о запросе
func requestLog() gin.HandlerFunc {
	return func(c *gin.Context) {
		started := time.Now()
		requestID := uuid.NewString()
		c.Set("request_id", requestID)
		c.Header("X-Request-ID", requestID)
		c.Next()
		slog.Info("http request", "request_id", requestID, "method", c.Request.Method,
			"route", c.FullPath(), "status", c.Writer.Status(), "duration", time.Since(started))
	}
}
