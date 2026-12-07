// Сквозная проверка использует синтетические данные только на локальном адресе
package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/png"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"os"
	"os/exec"
	"strings"
	"time"

	"tourgor/internal/model"

	"github.com/google/uuid"
)

type smokeSession struct {
	base, origin, csrf string
	client             *http.Client
}

// Создаёт HTTP-клиент для локального проверочного стенда
func newSmokeSession(base, origin string) (*smokeSession, error) {
	u, err := url.Parse(base)
	if err != nil || u.Scheme != "http" || (u.Hostname() != "localhost" && u.Hostname() != "127.0.0.1" && u.Hostname() != "::1") || u.User != nil || u.RawQuery != "" || u.Fragment != "" || (u.Path != "" && u.Path != "/") {
		return nil, errors.New("SMOKE_BASE_URL must be an HTTP loopback origin for a synthetic fixture")
	}
	if origin == "" {
		origin = strings.TrimSuffix(base, "/")
	}
	jar, err := cookiejar.New(nil)
	if err != nil {
		return nil, err
	}
	return &smokeSession{base: strings.TrimSuffix(base, "/"), origin: origin, client: &http.Client{Jar: jar, Timeout: 10 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}}, nil
}

// Выполняет запрос с текущими заголовками и сессией
func (s *smokeSession) request(method, path, contentType string, body io.Reader, key string) (*http.Response, error) {
	req, err := http.NewRequest(method, s.base+path, body)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Origin", s.origin)
	req.Header.Set("Accept", "application/json")
	req.Header.Set("Content-Type", contentType)
	req.Header.Set("X-CSRF-Token", s.csrf)
	if key != "" {
		req.Header.Set("Idempotency-Key", key)
	}
	return s.client.Do(req)
}

// Отправляет JSON и проверяет ожидаемый ответ
func (s *smokeSession) json(method, path string, input, output any, want int, key string) error {
	var body io.Reader
	if input != nil {
		data, err := json.Marshal(input)
		if err != nil {
			return err
		}
		body = bytes.NewReader(data)
	}
	res, err := s.request(method, path, "application/json", body, key)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	if res.StatusCode != want || !strings.HasPrefix(res.Header.Get("Content-Type"), "application/json") {
		return fmt.Errorf("smoke endpoint failed: %s %s got %d want %d", method, path, res.StatusCode, want)
	}
	if output == nil {
		return nil
	}
	return json.NewDecoder(io.LimitReader(res.Body, 1<<20)).Decode(output)
}

// Выполняет вход и обновляет токен защиты
func (s *smokeSession) login(email, password string) error {
	var token struct {
		Token string `json:"csrf_token"`
	}
	if err := s.json("GET", "/api/v1/csrf", nil, &token, 200, ""); err != nil {
		return err
	}
	s.csrf = token.Token
	if err := s.json("POST", "/api/v1/auth/login", map[string]string{"email": email, "password": password}, nil, 200, ""); err != nil {
		return err
	}
	if err := s.json("GET", "/api/v1/csrf", nil, &token, 200, ""); err != nil {
		return err
	}
	s.csrf = token.Token
	return nil
}

// Ожидает готовность приложения с ограничением времени
func (s *smokeSession) ready() error {
	deadline := time.Now().Add(30 * time.Second)
	for {
		if err := s.json("GET", "/health/ready", nil, nil, 200, ""); err == nil {
			return nil
		}
		if time.Now().After(deadline) {
			return errors.New("runtime did not become ready within startup deadline")
		}
		time.Sleep(250 * time.Millisecond)
	}
}

// Проверяет последовательность событий заявки
func bookingHistory(b model.Reservation) error {
	if b.ID == uuid.Nil || b.Status != "cancelled" || b.IsLegacy || b.UnitPriceMinor == nil || b.TotalPriceMinor == nil || b.Currency == nil || *b.Currency != "RUB" || len(b.Passengers) != 1 || len(b.Events) != 3 {
		return errors.New("booking snapshot/status/history is incomplete")
	}
	for i, status := range []string{"pending", "confirmed", "cancelled"} {
		if b.Events[i].ToStatus != status || b.Events[i].ActorID == uuid.Nil || b.Events[i].ID == uuid.Nil {
			return errors.New("booking history differs")
		}
		for j := 0; j < i; j++ {
			if b.Events[j].ID == b.Events[i].ID {
				return errors.New("duplicate booking event")
			}
		}
	}
	return nil
}

// Проверяет полный сценарий заявки и возврат мест
func bookingFlow(client *smokeSession, password string, tour model.Product) (model.Reservation, error) {
	var departures model.List[model.Departure]
	path := "/api/v1/tours/" + tour.ID.String() + "/departures"
	if err := client.json("GET", path, nil, &departures, 200, ""); err != nil {
		return model.Reservation{}, err
	}
	if len(departures.Items) == 0 || departures.Items[0].AvailablePlaces < 1 {
		return model.Reservation{}, errors.New("synthetic departure missing")
	}
	d := departures.Items[0]
	var people model.List[model.Person]
	if err := client.json("GET", "/api/v1/passengers", nil, &people, 200, ""); err != nil {
		return model.Reservation{}, err
	}
	if len(people.Items) == 0 {
		return model.Reservation{}, errors.New("synthetic passengers missing")
	}
	input := map[string]any{"departure_id": d.ID, "adults": 1, "children": 0, "passenger_ids": []uuid.UUID{people.Items[0].ID}}
	var quote model.Quote
	if err := client.json("POST", "/api/v1/booking-quotes", input, &quote, 201, ""); err != nil {
		return model.Reservation{}, err
	}
	if quote.ID == uuid.Nil || quote.UnitPriceMinor != d.UnitPriceMinor || quote.TotalPriceMinor != d.UnitPriceMinor || quote.Currency != "RUB" {
		return model.Reservation{}, errors.New("quote money differs from departure")
	}
	input["quote_id"] = quote.ID
	input["accepted"] = true
	key := uuid.NewString()
	var b, replay model.Reservation
	if err := client.json("POST", "/api/v1/bookings", input, &b, 201, key); err != nil {
		return b, err
	}
	if b.ID == uuid.Nil || b.Status != "pending" || len(b.Events) != 1 {
		return b, errors.New("new booking is not pending")
	}
	if err := client.json("POST", "/api/v1/bookings", input, &replay, 200, key); err != nil {
		return b, err
	}
	if replay.ID != b.ID {
		return b, errors.New("idempotent repeat created a new booking")
	}
	manager, err := newSmokeSession(client.base, client.origin)
	if err != nil {
		return b, err
	}
	if err = manager.login("manager@synthetic.test", password); err != nil {
		return b, err
	}
	var queue model.List[model.Reservation]
	if err = manager.json("GET", fmt.Sprintf("/api/v1/staff/bookings?q=%d&status=pending", b.PublicNumber), nil, &queue, 200, ""); err != nil {
		return b, err
	}
	if len(queue.Items) != 1 || queue.Items[0].ID != b.ID {
		return b, errors.New("booking missing from staff queue")
	}
	if err = manager.json("POST", "/api/v1/staff/bookings/"+b.ID.String()+"/confirm", map[string]string{}, nil, 200, ""); err != nil {
		return b, err
	}
	if err = client.json("GET", "/api/v1/bookings/"+b.ID.String(), nil, &b, 200, ""); err != nil {
		return b, err
	}
	if b.Status != "confirmed" || len(b.Events) != 2 {
		return b, errors.New("client did not see confirmed booking/history")
	}
	for range 2 {
		if err = client.json("POST", "/api/v1/bookings/"+b.ID.String()+"/cancel", map[string]string{}, &b, 200, ""); err != nil {
			return b, err
		}
	}
	if err = bookingHistory(b); err != nil {
		return b, err
	}
	if *b.UnitPriceMinor != quote.UnitPriceMinor || *b.TotalPriceMinor != quote.TotalPriceMinor || b.StartsOn != d.StartsOn || b.EndsOn != d.EndsOn || b.Passengers[0].ID != people.Items[0].ID {
		return b, errors.New("booking snapshot differs from agreed quote")
	}
	if err = client.json("GET", path, nil, &departures, 200, ""); err != nil {
		return b, err
	}
	found := false
	for _, after := range departures.Items {
		if after.ID == d.ID {
			found = true
			if after.AvailablePlaces != d.AvailablePlaces {
				return b, errors.New("cancel leaked/doubled returned places")
			}
		}
	}
	if !found {
		return b, errors.New("departure disappeared after cancellation")
	}
	admin, err := newSmokeSession(client.base, client.origin)
	if err != nil {
		return b, err
	}
	if err = admin.login("admin@synthetic.test", password); err != nil {
		return b, err
	}
	if err = admin.json("GET", "/api/v1/admin/users", nil, nil, 200, ""); err != nil {
		return b, err
	}
	if err = manager.json("GET", "/api/v1/admin/users", nil, nil, 403, ""); err != nil {
		return b, err
	}
	return b, nil
}

// Выполняет сценарий команды и возвращает ошибку
func run() error {
	client, err := newSmokeSession(os.Getenv("SMOKE_BASE_URL"), os.Getenv("SMOKE_ORIGIN"))
	if err != nil {
		return err
	}
	password := os.Getenv("SMOKE_PASSWORD")
	if password == "" {
		return errors.New("SMOKE_PASSWORD required")
	}
	restartContainer := os.Getenv("SMOKE_RESTART_CONTAINER")
	if restartContainer != "" && restartContainer != "tourgor-ci-smoke-app-1" && restartContainer != "tourgor-runtime-smoke-app-1" {
		return errors.New("restart is restricted to the named disposable smoke containers")
	}
	document := os.Getenv("SMOKE_DOCUMENT_ID")
	bookingID := os.Getenv("SMOKE_BOOKING_ID")
	if (document == "" && bookingID != "") || (bookingID == "" && os.Getenv("SMOKE_BOOKING_SHA256") != "") {
		return errors.New("saved booking verification requires document ID and booking ID")
	}
	if err = client.ready(); err != nil {
		return err
	}
	if err = client.json("GET", "/api/v1/me", nil, nil, 401, ""); err != nil {
		return err
	}
	var tours model.List[model.Product]
	if document == "" {
		if err = client.json("GET", "/api/v1/tours?q="+url.QueryEscape("Казань")+"&type=excursion&sort=price_asc&page=1&page_size=12", nil, &tours, 200, ""); err != nil {
			return err
		}
		if len(tours.Items) != 1 {
			return errors.New("synthetic search did not return Kazan")
		}
	}
	if err = client.login("client@synthetic.test", password); err != nil {
		return err
	}
	var booking model.Reservation
	if document == "" {
		booking, err = bookingFlow(client, password, tours.Items[0])
		if err != nil {
			return err
		}
		bookingID = booking.ID.String()
	} else if bookingID != "" {
		id, parseErr := uuid.Parse(bookingID)
		if parseErr != nil || id == uuid.Nil {
			return errors.New("invalid saved smoke booking ID")
		}
		if err = client.json("GET", "/api/v1/bookings/"+id.String(), nil, &booking, 200, ""); err != nil {
			return err
		}
		if err = bookingHistory(booking); err != nil {
			return err
		}
	}
	var snapshotHash string
	if bookingID != "" {
		raw, err := json.Marshal(booking)
		if err != nil {
			return err
		}
		sum := sha256.Sum256(raw)
		snapshotHash = hex.EncodeToString(sum[:])
		if expected := os.Getenv("SMOKE_BOOKING_SHA256"); expected != "" && expected != snapshotHash {
			return errors.New("booking snapshot/history changed after restart/restore")
		}
	}
	var expected bytes.Buffer
	if err = png.Encode(&expected, image.NewRGBA(image.Rect(0, 0, 2, 2))); err != nil {
		return err
	}
	if document == "" {
		var people model.List[model.Person]
		if err = client.json("GET", "/api/v1/passengers", nil, &people, 200, ""); err != nil {
			return err
		}
		if len(people.Items) == 0 {
			return errors.New("seed passengers missing")
		}
		var body bytes.Buffer
		form := multipart.NewWriter(&body)
		if err = form.WriteField("doc_type", "other"); err != nil {
			return err
		}
		part, err := form.CreateFormFile("document", "synthetic-smoke.png")
		if err != nil {
			return err
		}
		if _, err = part.Write(expected.Bytes()); err != nil {
			return err
		}
		if err = form.Close(); err != nil {
			return err
		}
		res, err := client.request("POST", "/api/v1/passengers/"+people.Items[0].ID.String()+"/documents", form.FormDataContentType(), &body, "")
		if err != nil {
			return err
		}
		var doc struct {
			ID uuid.UUID `json:"id"`
		}
		err = json.NewDecoder(io.LimitReader(res.Body, 1<<20)).Decode(&doc)
		res.Body.Close()
		if res.StatusCode != 201 || err != nil || doc.ID == uuid.Nil {
			return errors.New("synthetic upload failed")
		}
		document = doc.ID.String()
	}
	id, err := uuid.Parse(document)
	if err != nil || id == uuid.Nil {
		return errors.New("invalid saved smoke document ID")
	}
	if restartContainer != "" {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		err := exec.CommandContext(ctx, "docker", "restart", restartContainer).Run()
		cancel()
		if err != nil {
			return errors.New("synthetic runtime restart failed")
		}
		if err = client.ready(); err != nil {
			return err
		}
		// Сохраняем cookie: новый вход скрыл бы потерю сессии
		if err = client.json("GET", "/api/v1/me", nil, nil, 200, ""); err != nil {
			return err
		}
		if bookingID != "" {
			var restored model.Reservation
			if err = client.json("GET", "/api/v1/bookings/"+bookingID, nil, &restored, 200, ""); err != nil {
				return err
			}
			raw, err := json.Marshal(restored)
			if err != nil {
				return err
			}
			sum := sha256.Sum256(raw)
			if hex.EncodeToString(sum[:]) != snapshotHash {
				return errors.New("booking snapshot/history changed after restart")
			}
		}
	}
	res, err := client.request("GET", "/api/v1/documents/"+id.String()+"/download", "", nil, "")
	if err != nil {
		return err
	}
	defer res.Body.Close()
	data, err := io.ReadAll(io.LimitReader(res.Body, 1<<20))
	if err != nil || res.StatusCode != 200 || !bytes.Equal(data, expected.Bytes()) || res.Header.Get("Cache-Control") != "private, no-store" || res.Header.Get("X-Content-Type-Options") != "nosniff" || !strings.HasPrefix(res.Header.Get("Content-Disposition"), "attachment;") {
		return errors.New("private download differs after restart/restore")
	}
	anonymous, err := newSmokeSession(client.base, client.origin)
	if err != nil {
		return err
	}
	if err = anonymous.json("GET", "/api/v1/documents/"+id.String()+"/download", nil, nil, 401, ""); err != nil {
		return err
	}
	return json.NewEncoder(os.Stdout).Encode(map[string]any{"ok": true, "document_id": document, "bytes": len(data), "booking_id": bookingID, "booking_sha256": snapshotHash})
}

// Запускает команду и обрабатывает завершение
func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
