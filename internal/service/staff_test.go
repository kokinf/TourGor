package service

import (
	"context"
	"errors"
	"testing"
	"tourgor/internal/model"
)

// Проверяет доступ к управлению сотрудниками
func TestStaffCreationChecksActorAndRoleBeforeDatabaseAccess(t *testing.T) {
	s := &Service{}
	for _, actor := range []*model.User{nil, {Role: "client"}, {Role: "manager"}} {
		if _, err := s.CreateStaffByAdmin(context.Background(), actor, "staff@example.test", "Staff", "Long-password-123", "admin", ""); err == nil {
			t.Fatal("staff creation accepted a non-administrator")
		}
	}
	for _, role := range []string{"client", "", "ADMIN"} {
		_, err := s.CreateStaffByAdmin(context.Background(), &model.User{Role: "admin"}, "staff@example.test", "Staff", "Long-password-123", role, "")
		var validation *ValidationError
		if !errors.As(err, &validation) || validation.Fields["role"] == "" {
			t.Fatal("staff creation accepted an invalid staff role")
		}
	}
}
