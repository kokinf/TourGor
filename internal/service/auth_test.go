package service

import (
	"bytes"
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"io"
	"log"
	"strings"
	"testing"

	"tourgor/internal/repository"

	"golang.org/x/crypto/bcrypt"
)

// проверяем вход без записи тестовых учётных данных в журналы
func TestUniversalLoginDoesNotLogSecrets(t *testing.T) {
	const password = "synthetic-secret-marker"
	hash, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.MinCost)
	if err != nil {
		t.Fatal(err)
	}
	db := sql.OpenDB(authConnector{hash: string(hash)})
	t.Cleanup(func() { _ = db.Close() })
	s := New(&repository.Repository{User: repository.NewUserRepository(db)}, bcrypt.MinCost)
	var output bytes.Buffer
	previous := log.Writer()
	log.SetOutput(&output)
	t.Cleanup(func() { log.SetOutput(previous) })
	for _, test := range []struct {
		name, password string
		wantError      bool
	}{
		{"valid", password, false},
		{"wrong password", "wrong-secret-marker", true},
	} {
		t.Run(test.name, func(t *testing.T) {
			_, err := s.UniversalLogin(context.Background(), "synthetic@example.test", test.password)
			if (err != nil) != test.wantError {
				t.Fatalf("login error = %v, wantError = %v", err, test.wantError)
			}
			for _, secret := range []string{password, test.password, string(hash)} {
				if strings.Contains(output.String(), secret) {
					t.Error("authentication wrote a secret to the log")
				}
			}
		})
	}
}

// Проверяет отклонение недопустимых данных
func TestGetUserByIDRejectsMalformedUUID(t *testing.T) {
	s := New(nil, bcrypt.MinCost)
	if _, err := s.GetUserByID(context.Background(), "not-a-uuid"); err == nil {
		t.Fatal("malformed user ID accepted")
	}
}

// Проверяет получение пользователя и обработку ошибок
func TestGetUserByIDPropagatesDatabaseFailure(t *testing.T) {
	want := errors.New("synthetic database failure")
	db := sql.OpenDB(authConnector{queryErr: want})
	t.Cleanup(func() { _ = db.Close() })
	s := New(&repository.Repository{User: repository.NewUserRepository(db)}, bcrypt.MinCost)
	user, err := s.GetUserByID(context.Background(), "11111111-1111-4111-8111-111111111111")
	if user != nil || !errors.Is(err, want) {
		t.Fatal("database failure became a successful user lookup")
	}
}

// Проверяет получение пользователя и обработку ошибок
func TestGetUserByIDPropagatesCancellation(t *testing.T) {
	db := sql.OpenDB(authConnector{})
	t.Cleanup(func() { _ = db.Close() })
	s := New(&repository.Repository{User: repository.NewUserRepository(db)}, bcrypt.MinCost)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	user, err := s.GetUserByID(ctx, "11111111-1111-4111-8111-111111111111")
	if user != nil || !errors.Is(err, context.Canceled) {
		t.Fatal("user lookup discarded request cancellation")
	}
}

type authConnector struct {
	hash     string
	queryErr error
}

// Создаёт тестовое подключение к базе
func (c authConnector) Connect(context.Context) (driver.Conn, error) {
	return authConn{hash: c.hash, queryErr: c.queryErr}, nil
}

// Возвращает тестовый драйвер базы
func (c authConnector) Driver() driver.Driver { return authDriver{} }

type authDriver struct{}

// Открывает ресурс с проверкой допустимости
func (authDriver) Open(string) (driver.Conn, error) { return nil, errors.New("use connector") }

type authConn struct {
	hash     string
	queryErr error
}

// Подготавливает запрос тестового драйвера
func (authConn) Prepare(string) (driver.Stmt, error) { return nil, errors.New("not supported") }

// Начинает транзакцию тестового драйвера
func (authConn) Begin() (driver.Tx, error) { return nil, errors.New("not supported") }

// Освобождает используемый ресурс
func (authConn) Close() error { return nil }

// Возвращает управляемый результат тестового запроса
func (c authConn) QueryContext(context.Context, string, []driver.NamedValue) (driver.Rows, error) {
	if c.queryErr != nil {
		return nil, c.queryErr
	}
	return &authRows{hash: c.hash}, nil
}

type authRows struct {
	hash string
	done bool
}

// Возвращает имена столбцов тестового результата
func (*authRows) Columns() []string {
	return []string{"id", "email", "password_hash", "full_name", "phone", "role"}
}

// Освобождает используемый ресурс
func (*authRows) Close() error { return nil }

// Читает следующую строку тестового результата
func (r *authRows) Next(values []driver.Value) error {
	if r.done {
		return io.EOF
	}
	copy(values, []driver.Value{
		"11111111-1111-4111-8111-111111111111", "synthetic@example.test", r.hash, "Synthetic User", nil, "client",
	})
	r.done = true
	return nil
}

// Проверяет отклонение недопустимых данных
func TestLoginRejectsOverlongPasswordWithoutBcryptTruncation(t *testing.T) {
	for _, test := range []struct{ name, password, suffix string }{
		{"ASCII", strings.Repeat("x", 72), "x"},
		{"Unicode", strings.Repeat("я", 36), "я"},
	} {
		t.Run(test.name, func(t *testing.T) {
			hash, err := bcrypt.GenerateFromPassword([]byte(test.password), bcrypt.MinCost)
			if err != nil {
				t.Fatal(err)
			}
			db := sql.OpenDB(authConnector{hash: string(hash)})
			t.Cleanup(func() { _ = db.Close() })
			s := New(&repository.Repository{User: repository.NewUserRepository(db)}, bcrypt.MinCost)
			if _, err = s.UniversalLogin(context.Background(), "synthetic@example.test", test.password); err != nil {
				t.Fatal("72-byte password rejected")
			}
			user, err := s.UniversalLogin(context.Background(), "synthetic@example.test", test.password+test.suffix)
			if user != nil || !errors.Is(err, ErrUnauthenticated) {
				t.Fatal("overlong password authenticated using its 72-byte prefix")
			}
		})
	}
}
