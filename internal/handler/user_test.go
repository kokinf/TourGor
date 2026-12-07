package handler

import (
	"encoding/json"
	"strings"
	"testing"

	"tourgor/internal/model"

	"github.com/google/uuid"
)

// Проверяет безопасный состав профиля
func TestPublicUserDoesNotExposeAuthenticationFields(t *testing.T) {
	user := &model.User{
		ID: uuid.New(), Email: "synthetic@example.test", FullName: "Synthetic User",
		Role: "client", PasswordHash: "synthetic-hash-marker",
	}
	data, err := json.Marshal(PublicUser(user))
	if err != nil {
		t.Fatal(err)
	}
	var fields map[string]any
	if err := json.Unmarshal(data, &fields); err != nil {
		t.Fatal(err)
	}
	if len(fields) != 5 || fields["email"] != user.Email || strings.Contains(string(data), "hash") {
		t.Fatal("public user response does not match the safe DTO contract")
	}
	data, err = json.Marshal(user)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(data), "hash") {
		t.Fatal("internal user serialization exposes the password hash")
	}
}
