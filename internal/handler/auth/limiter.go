package auth

import (
	"crypto/sha256"
	"sync"
	"time"
)

type limitBucket struct {
	attempts int
	expires  time.Time
}
type limiter struct {
	mu      sync.Mutex
	buckets map[[32]byte]limitBucket
}

// Резервирует попытку с учётом лимита и срока окна
func (l *limiter) take(key string, maxAttempts int, window time.Duration, now time.Time) time.Duration {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.buckets == nil {
		l.buckets = make(map[[32]byte]limitBucket)
	}
	for key, b := range l.buckets {
		if !now.Before(b.expires) {
			delete(l.buckets, key)
		}
	}
	hash := sha256.Sum256([]byte(key))
	b, exists := l.buckets[hash]
	if !exists {
		if len(l.buckets) >= 10000 {
			return window
		}
		b.expires = now.Add(window)
	}
	if b.attempts >= maxAttempts {
		return b.expires.Sub(now)
	}
	b.attempts++
	l.buckets[hash] = b
	return 0
}

// Освобождает зарезервированную попытку
func (l *limiter) release(key string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	hash := sha256.Sum256([]byte(key))
	b, exists := l.buckets[hash]
	if exists && b.attempts > 0 {
		b.attempts--
		l.buckets[hash] = b
	}
}
