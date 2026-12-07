package auth

import (
	"fmt"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// Проверяет ограничение числа попыток
func TestLimiterConcurrencyExpiryAndRelease(t *testing.T) {
	var l limiter
	now := time.Now()
	var allowed atomic.Int32
	var wg sync.WaitGroup
	for range 20 {
		wg.Go(func() {
			if l.take("pair", 5, 15*time.Minute, now) == 0 {
				allowed.Add(1)
			}
		})
	}
	wg.Wait()
	if allowed.Load() != 5 {
		t.Fatal("concurrent requests bypassed limit")
	}
	l.release("pair")
	if l.take("pair", 5, 15*time.Minute, now) != 0 {
		t.Fatal("successful login did not release its reservation")
	}
	if l.take("pair", 5, 15*time.Minute, now.Add(15*time.Minute)) != 0 {
		t.Fatal("expired bucket not reset")
	}
	for i := range 10001 {
		l.take(fmt.Sprint("ip:", i), 1, time.Hour, now)
	}
	if len(l.buckets) > 10000 {
		t.Fatal("limiter memory is unbounded")
	}
}

// Проверяет допустимость адреса возврата
func TestSafeReturnTo(t *testing.T) {
	for _, path := range []string{"https://evil.test", "//evil.test", "/\\evil.test", "/%2f%2fevil.test", "javascript:alert(1)", "/admin/users", "/tour/not-a-uuid"} {
		if safeReturnTo(path) {
			t.Fatalf("unsafe return accepted: %s", path)
		}
	}
	for _, path := range []string{"/", "/profile", "/tours?q=test", "/tour/11111111-1111-4111-8111-111111111111?adults=2"} {
		if !safeReturnTo(path) {
			t.Fatalf("internal return rejected: %s", path)
		}
	}
}
