package service

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"
	"tourgor/internal/model"
)

// Проверяет отсутствие секретов в публичных данных
func TestSessionSecretsAreNotSerializable(t *testing.T) {
	data, err := json.Marshal(model.Session{TokenHash: []byte("synthetic-secret-marker"), CSRFToken: "synthetic-secret-marker"})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(data), "TokenHash") || strings.Contains(string(data), "CSRFToken") || strings.Contains(string(data), "synthetic-secret-marker") {
		t.Fatal("session secrets exposed")
	}
}

// Проверяет состояние и защиту сессий
func TestNewSessionEntropyHashAndAbsoluteExpiry(t *testing.T) {
	s := New(nil, 4)
	now := time.Date(2026, 12, 3, 12, 0, 0, 0, time.UTC)
	s.now = func() time.Time { return now }
	seen := map[string]bool{}
	for _, user := range []*model.User{nil, {Role: "client"}} {
		for i := 0; i < 20; i++ {
			session, token, err := s.newSession(user)
			if err != nil {
				t.Fatal(err)
			}
			decoded, err := base64.RawURLEncoding.DecodeString(token)
			if err != nil || len(decoded) != 32 || len(session.CSRFToken) != 43 {
				t.Fatal("invalid token entropy")
			}
			if seen[token] || seen[session.CSRFToken] || token == session.CSRFToken {
				t.Fatal("token reused")
			}
			seen[token] = true
			seen[session.CSRFToken] = true
			hash, _ := tokenHash(token)
			if !bytes.Equal(hash, session.TokenHash) || bytes.Equal(decoded, hash) {
				t.Fatal("session does not store a separate hash")
			}
			ttl := 30 * time.Minute
			if user != nil {
				ttl = 24 * time.Hour
			}
			if session.CreatedAt != now || session.ExpiresAt != now.Add(ttl) {
				t.Fatal("session lifetime differs from AUTH-05/07")
			}
		}
	}
	for _, bad := range []string{"", "11111111-1111-4111-8111-111111111111", "not-a-token", base64.RawURLEncoding.EncodeToString(make([]byte, 31))} {
		if _, err := tokenHash(bad); !errors.Is(err, ErrUnauthenticated) {
			t.Fatal("malformed token accepted")
		}
	}
}

// Проверяет состояние и защиту сессий
func TestNewSessionFailsClosedOnEntropyFailure(t *testing.T) {
	s := New(nil, 4)
	s.random = bytes.NewReader(nil)
	if session, token, err := s.newSession(nil); err == nil || session != nil || token != "" {
		t.Fatal("entropy failure ignored")
	}
}

// Проверяет правила и смену пароля
func TestPasswordLimits(t *testing.T) {
	for _, test := range []struct {
		name, password string
		valid          bool
	}{
		{"short", "12345678901", false}, {"minimum", "123456789012", true},
		{"72 bytes", string(bytes.Repeat([]byte("x"), 72)), true}, {"73 bytes", string(bytes.Repeat([]byte("x"), 73)), false},
		{"unicode 72 bytes", string(bytes.Repeat([]byte("я"), 36)), true}, {"unicode 74 bytes", string(bytes.Repeat([]byte("я"), 37)), false},
		{"invalid UTF8", string(bytes.Repeat([]byte{0xff}, 12)), false},
	} {
		t.Run(test.name, func(t *testing.T) {
			if (validatePassword(test.password) == nil) != test.valid {
				t.Fatal("incorrect UTF-8 bcrypt boundary")
			}
		})
	}
}

// Проверяет правила и смену пароля
func TestPasswordChangeValidationNamesTheNewPassword(t *testing.T) {
	s := New(nil, 4)
	_, _, err := s.ChangePassword(context.Background(), &model.User{}, "synthetic-current", "short")
	var validation *ValidationError
	if !errors.As(err, &validation) || validation.Fields["new_password"] == "" {
		t.Fatal("password form error is not bound to new_password")
	}
}
