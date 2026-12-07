package maintenance

import (
	"context"
	"strings"
	"testing"
)

// Проверяет правила и смену пароля
func TestPasswordInputPreservesSpacesAndBounds(t *testing.T) {
	value, err := Password(strings.NewReader("  Synthetic-password-123  \r\n"))
	if err != nil || value != "  Synthetic-password-123  " {
		t.Fatal("password was trimmed")
	}
	for _, value := range []string{strings.Repeat("x", 1025), "one\ntwo"} {
		if _, err = Password(strings.NewReader(value)); err == nil {
			t.Fatal("invalid password transport")
		}
	}
}

// Проверяет отклонение недопустимых данных
func TestCLIRejectsPasswordArgumentAndInvalidPermissionID(t *testing.T) {
	for _, args := range [][]string{{"create-staff", "-password", "secret-marker"}, {"reset-staff-password", "-user-id", "invalid", "-password-stdin"}, {"reset-staff-password", "-user-id", "00000000-0000-4000-8000-000000000001", "-password", "secret-marker"}, {"grant-documents", "-user-id", "invalid"}, {"reconcile-booking", "-booking-id", "invalid"}, {"reconcile-booking", "-booking-id", "00000000-0000-4000-8000-000000000001", "-departure-id", "invalid"}, {"import-legacy-document", "-document-id", "invalid"}, {"unknown"}} {
		if err := Execute(context.Background(), nil, args, strings.NewReader("")); err == nil {
			t.Fatal("invalid CLI accepted")
		}
	}
}
