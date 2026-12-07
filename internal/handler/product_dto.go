package handler

import (
	"encoding/json"
	"time"
	"tourgor/internal/model"

	"github.com/google/uuid"
)

// Публичные DTO отделены от моделей хранения
type ProductDTO struct {
	ID              uuid.UUID `json:"id"`
	Title           string    `json:"title"`
	Description     string    `json:"description"`
	Country         string    `json:"country"`
	City            string    `json:"city"`
	TourType        string    `json:"tour_type"`
	ImageURL        string    `json:"image_url"`
	Included        []string  `json:"included"`
	Excluded        []string  `json:"excluded"`
	IsActive        bool      `json:"is_active"`
	MinPriceMinor   int64     `json:"min_price_minor"`
	NextDepartureOn *string   `json:"next_departure_on"`
	Currency        string    `json:"currency"`
}
type DepartureDTO struct {
	ID              uuid.UUID `json:"id"`
	TourID          uuid.UUID `json:"tour_id"`
	StartsOn        string    `json:"starts_on"`
	EndsOn          string    `json:"ends_on"`
	Capacity        int       `json:"capacity"`
	ConfirmedPlaces int       `json:"confirmed_places"`
	AvailablePlaces int       `json:"available_places"`
	UnitPriceMinor  int64     `json:"unit_price_minor"`
	Currency        string    `json:"currency"`
	IsActive        bool      `json:"is_active"`
	Version         int64     `json:"version"`
}
type PassengerDTO struct {
	ID          uuid.UUID `json:"id"`
	FullName    string    `json:"full_name"`
	BirthDate   string    `json:"birth_date"`
	Citizenship string    `json:"citizenship"`
}
type BookingSelectionDTO struct {
	DepartureID  uuid.UUID   `json:"departure_id"`
	Adults       int         `json:"adults"`
	Children     int         `json:"children"`
	PassengerIDs []uuid.UUID `json:"passenger_ids"`
}
type QuoteDTO struct {
	ID uuid.UUID `json:"id"`
	BookingSelectionDTO
	ExpiresAt       time.Time `json:"expires_at"`
	StartsOn        string    `json:"starts_on"`
	EndsOn          string    `json:"ends_on"`
	UnitPriceMinor  int64     `json:"unit_price_minor"`
	TotalPriceMinor int64     `json:"total_price_minor"`
	Currency        string    `json:"currency"`
	Travelers       int       `json:"travelers"`
	Warning         string    `json:"warning"`
}
type BookingDTO struct {
	ID              uuid.UUID         `json:"id"`
	PublicNumber    int64             `json:"public_number"`
	UserID          uuid.UUID         `json:"user_id"`
	DepartureID     *uuid.UUID        `json:"departure_id"`
	Status          string            `json:"status"`
	Adults          int               `json:"adults"`
	Children        int               `json:"children"`
	UnitPriceMinor  *int64            `json:"unit_price_minor"`
	TotalPriceMinor *int64            `json:"total_price_minor"`
	Currency        *string           `json:"currency"`
	TourTitle       string            `json:"tour_title"`
	StartsOn        string            `json:"starts_on"`
	EndsOn          string            `json:"ends_on"`
	IsLegacy        bool              `json:"is_legacy"`
	Version         int64             `json:"version"`
	CreatedAt       time.Time         `json:"created_at"`
	Passengers      []PassengerDTO    `json:"passengers"`
	Events          []BookingEventDTO `json:"events"`
	ClientName      string            `json:"client_name,omitempty"`
	ClientEmail     string            `json:"client_email,omitempty"`
	ClientPhone     *string           `json:"client_phone,omitempty"`
}
type BookingEventDTO struct {
	ID         uuid.UUID `json:"id"`
	ActorID    uuid.UUID `json:"actor_id"`
	FromStatus *string   `json:"from_status"`
	ToStatus   string    `json:"to_status"`
	Reason     *string   `json:"reason"`
	CreatedAt  time.Time `json:"created_at"`
}
type AccountDTO struct {
	ID       uuid.UUID `json:"id"`
	Email    string    `json:"email"`
	FullName string    `json:"full_name"`
	Phone    *string   `json:"phone"`
	Role     string    `json:"role"`
	IsActive bool      `json:"is_active"`
}
type AuditDTO struct {
	ID         uuid.UUID       `json:"id"`
	ActorID    *uuid.UUID      `json:"actor_id"`
	Action     string          `json:"action"`
	EntityType string          `json:"entity_type"`
	EntityID   *uuid.UUID      `json:"entity_id"`
	Summary    json.RawMessage `json:"summary"`
	Reason     *string         `json:"reason"`
	RequestID  *string         `json:"request_id"`
	CreatedAt  time.Time       `json:"created_at"`
}
type DocumentDTO struct {
	ID               uuid.UUID `json:"id"`
	PassengerID      uuid.UUID `json:"passenger_id"`
	DocType          string    `json:"doc_type"`
	OriginalFilename string    `json:"original_filename"`
	MIMEType         string    `json:"mime_type"`
	SizeBytes        int64     `json:"size_bytes"`
	UploadedAt       time.Time `json:"uploaded_at"`
}
type PaginationDTO struct {
	Page     int `json:"page"`
	PageSize int `json:"page_size"`
	Total    int `json:"total"`
}
type ListDTO[T any] struct {
	Items      []T           `json:"items"`
	Pagination PaginationDTO `json:"pagination"`
}

type ReservationRequest struct {
	BookingSelectionDTO
	QuoteID  uuid.UUID `json:"quote_id"`
	Accepted bool      `json:"accepted"`
}

// Преобразует публичные поля во внутреннюю модель
func (s BookingSelectionDTO) model() model.BookingSelection {
	return model.BookingSelection{DepartureID: s.DepartureID, Adults: s.Adults, Children: s.Children, PassengerIDs: s.PassengerIDs}
}

// Формирует публичное представление тура
func PublicProduct(p model.Product) ProductDTO {
	return ProductDTO{ID: p.ID, Title: p.Title, Description: p.Description, Country: p.Country, City: p.City, TourType: p.TourType, ImageURL: p.ImageURL, Included: append([]string{}, p.Included...), Excluded: append([]string{}, p.Excluded...), IsActive: p.IsActive, MinPriceMinor: p.MinPriceMinor, NextDepartureOn: p.NextDepartureOn, Currency: p.Currency}
}

// Преобразует публичные поля во внутреннюю модель
func (p ProductDTO) model() model.Product {
	return model.Product{ID: p.ID, Title: p.Title, Description: p.Description, Country: p.Country, City: p.City, TourType: p.TourType, ImageURL: p.ImageURL, Included: p.Included, Excluded: p.Excluded, IsActive: p.IsActive, MinPriceMinor: p.MinPriceMinor, NextDepartureOn: p.NextDepartureOn, Currency: p.Currency}
}

// Формирует публичное представление выезда
func PublicDeparture(d model.Departure) DepartureDTO {
	return DepartureDTO{ID: d.ID, TourID: d.TourID, StartsOn: d.StartsOn, EndsOn: d.EndsOn, Capacity: d.Capacity, ConfirmedPlaces: d.ConfirmedPlaces, AvailablePlaces: d.AvailablePlaces, UnitPriceMinor: d.UnitPriceMinor, Currency: d.Currency, IsActive: d.IsActive, Version: d.Version}
}

// Преобразует публичные поля во внутреннюю модель
func (d DepartureDTO) model() model.Departure {
	return model.Departure{ID: d.ID, TourID: d.TourID, StartsOn: d.StartsOn, EndsOn: d.EndsOn, Capacity: d.Capacity, ConfirmedPlaces: d.ConfirmedPlaces, AvailablePlaces: d.AvailablePlaces, UnitPriceMinor: d.UnitPriceMinor, Currency: d.Currency, IsActive: d.IsActive, Version: d.Version}
}

// Формирует публичное представление пассажира
func PublicPassenger(p model.Person) PassengerDTO {
	return PassengerDTO{ID: p.ID, FullName: p.FullName, BirthDate: p.BirthDate, Citizenship: p.Citizenship}
}

// Преобразует публичные поля во внутреннюю модель
func (p PassengerDTO) model() model.Person {
	return model.Person{ID: p.ID, FullName: p.FullName, BirthDate: p.BirthDate, Citizenship: p.Citizenship}
}

// Формирует ответ серверного расчёта
func PublicQuote(q model.Quote) QuoteDTO {
	return QuoteDTO{ID: q.ID, BookingSelectionDTO: BookingSelectionDTO{DepartureID: q.DepartureID, Adults: q.Adults, Children: q.Children, PassengerIDs: append([]uuid.UUID{}, q.PassengerIDs...)}, ExpiresAt: q.ExpiresAt.UTC(), StartsOn: q.StartsOn, EndsOn: q.EndsOn, UnitPriceMinor: q.UnitPriceMinor, TotalPriceMinor: q.TotalPriceMinor, Currency: q.Currency, Travelers: q.Travelers, Warning: q.Warning}
}

// Формирует заявку с учётом прав сотрудника
func PublicBooking(b model.Reservation, staff bool) BookingDTO {
	out := BookingDTO{ID: b.ID, PublicNumber: b.PublicNumber, UserID: b.UserID, DepartureID: b.DepartureID, Status: b.Status, Adults: b.Adults, Children: b.Children, UnitPriceMinor: b.UnitPriceMinor, TotalPriceMinor: b.TotalPriceMinor, Currency: b.Currency, TourTitle: b.TourTitle, StartsOn: b.StartsOn, EndsOn: b.EndsOn, IsLegacy: b.IsLegacy, Version: b.Version, CreatedAt: b.CreatedAt.UTC(), Passengers: publicItems(b.Passengers, PublicPassenger), Events: publicItems(b.Events, PublicBookingEvent)}
	if staff {
		out.ClientName = b.ClientName
		out.ClientEmail = b.ClientEmail
		out.ClientPhone = b.ClientPhone
	}
	return out
}

// Формирует публичную запись истории заявки
func PublicBookingEvent(e model.BookingEvent) BookingEventDTO {
	return BookingEventDTO{ID: e.ID, ActorID: e.ActorID, FromStatus: e.FromStatus, ToStatus: e.ToStatus, Reason: e.Reason, CreatedAt: e.CreatedAt.UTC()}
}

// Формирует представление пользователя без секретов
func PublicAccount(u model.Account) AccountDTO {
	return AccountDTO{ID: u.ID, Email: u.Email, FullName: u.FullName, Phone: u.Phone, Role: u.Role, IsActive: u.IsActive}
}

// Формирует ответ журнала действий
func PublicAudit(a model.Audit) AuditDTO {
	return AuditDTO{ID: a.ID, ActorID: a.ActorID, Action: a.Action, EntityType: a.EntityType, EntityID: a.EntityID, Summary: a.Summary, Reason: a.Reason, RequestID: a.RequestID, CreatedAt: a.CreatedAt.UTC()}
}

// Формирует метаданные без приватного пути
func PublicDocument(d model.PrivateDocument) DocumentDTO {
	return DocumentDTO{ID: d.ID, PassengerID: d.PassengerID, DocType: d.DocType, OriginalFilename: d.OriginalFilename, MIMEType: d.MIMEType, SizeBytes: d.SizeBytes, UploadedAt: d.UploadedAt.UTC()}
}

// Преобразует элементы списка в публичные представления
func publicItems[M, D any](items []M, convert func(M) D) []D {
	out := make([]D, len(items))
	for i, item := range items {
		out[i] = convert(item)
	}
	return out
}

// Преобразует список, сохраняя пагинацию
func publicList[M, D any](list model.List[M], convert func(M) D) ListDTO[D] {
	return ListDTO[D]{Items: publicItems(list.Items, convert), Pagination: PaginationDTO{Page: list.Pagination.Page, PageSize: list.Pagination.PageSize, Total: list.Pagination.Total}}
}
