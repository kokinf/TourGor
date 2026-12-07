package app

import (
	"context"
	"net/http/httptest"
	"testing"
	"time"
	"tourgor/internal/observability"

	"github.com/gin-gonic/gin"
)

// Проверяет ограничение времени операции
func TestRequestContextDeadlineAndLowCardinalityMetrics(t *testing.T) {
	recorder := observability.NewRecorder()
	router := gin.New()
	router.Use(recordMetrics(recorder), requestDeadline(time.Millisecond))
	router.GET("/objects/:id", func(c *gin.Context) {
		<-c.Request.Context().Done()
		if c.Request.Context().Err() != context.DeadlineExceeded {
			t.Error("missing deadline")
		}
		c.Status(503)
	})
	router.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest("GET", "/objects/private-marker", nil))
	snapshot := recorder.Snapshot(nil, false)
	if len(snapshot.Routes) != 1 || snapshot.Routes[0].Route != "/objects/:id" || snapshot.Errors5xx != 1 {
		t.Fatal("raw path or missing metrics")
	}
}
