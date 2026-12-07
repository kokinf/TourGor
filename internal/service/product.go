package service

import (
	"context"
	"net/url"
	"path"
	"strings"
	"time"
	"tourgor/internal/model"
	"tourgor/internal/repository"
	"unicode/utf8"

	"github.com/google/uuid"
)

// Возвращает текущий календарный день Москвы
func (s *Service) Today() string {
	location, _ := time.LoadLocation("Europe/Moscow")
	if location == nil {
		location = time.FixedZone("MSK", 3*3600)
	}
	return s.now().In(location).Format("2006-01-02")
}

// Проверяет разрешённую роль актора
func role(actor *model.User, roles ...string) error {
	if actor == nil {
		return ErrUnauthenticated
	}
	for _, r := range roles {
		if actor.Role == r {
			return nil
		}
	}
	return repository.ErrForbidden
}

// Формирует ошибку конкретного поля
func invalid(field, message string) error {
	return &ValidationError{Fields: map[string]string{field: message}}
}

// Проверяет длину текста в символах
func textLength(value string, min, max int) bool {
	return utf8.ValidString(value) && utf8.RuneCountInString(strings.TrimSpace(value)) >= min && utf8.RuneCountInString(value) <= max
}

// Проверяет календарный формат даты
func validDate(value string) bool {
	date, err := time.Parse("2006-01-02", value)
	return err == nil && date.Format("2006-01-02") == value
}

// Возвращает каталог с совместными фильтрами
func (s *Service) Catalog(ctx context.Context, f repository.CatalogFilter, actor *model.User, staff bool) (model.List[model.Product], error) {
	if staff {
		if err := role(actor, "manager", "admin"); err != nil {
			return model.List[model.Product]{}, err
		}
	}
	f.Today = s.Today()
	return s.repo.Product.Catalog(ctx, f, staff)
}

// Возвращает доступный тур
func (s *Service) Product(ctx context.Context, id uuid.UUID, actor *model.User, staff bool) (model.Product, error) {
	if staff {
		if err := role(actor, "manager", "admin"); err != nil {
			return model.Product{}, err
		}
	}
	return s.repo.Product.Product(ctx, id, s.Today(), staff)
}

// Возвращает выезды выбранного тура
func (s *Service) Departures(ctx context.Context, id uuid.UUID, actor *model.User, staff bool) ([]model.Departure, error) {
	if staff {
		if err := role(actor, "manager", "admin"); err != nil {
			return nil, err
		}
	}
	if _, err := s.Product(ctx, id, actor, staff); err != nil {
		return nil, err
	}
	return s.repo.Product.Departures(ctx, id, s.Today(), staff)
}

// Создаёт или изменяет тур с проверкой ограничений
func (s *Service) SaveProduct(ctx context.Context, actor *model.User, p model.Product, create bool, requestID string, allowedImages []string) (model.Product, error) {
	if err := role(actor, "manager", "admin"); err != nil {
		return p, err
	}
	for field, value := range map[string]string{"title": p.Title, "description": p.Description, "country": p.Country} {
		max := 200
		if field == "description" {
			max = 20000
		}
		if !textLength(value, 2, max) {
			return p, invalid(field, "Укажите текст допустимой длины")
		}
	}
	if !textLength(p.City, 0, 120) {
		return p, invalid("city", "До 120 символов")
	}
	if p.TourType != "beach" && p.TourType != "excursion" && p.TourType != "ski" {
		return p, invalid("tour_type", "Выберите тип тура")
	}
	if p.ImageURL != "" {
		u, err := url.Parse(p.ImageURL)
		valid := err == nil && u.User == nil && u.Fragment == ""
		if valid && u.IsAbs() {
			valid = u.Scheme == "https" && u.Port() == ""
			found := false
			for _, host := range allowedImages {
				if strings.EqualFold(u.Hostname(), host) {
					found = true
				}
			}
			valid = valid && found
		} else if valid {
			valid = u.Host == "" && strings.HasPrefix(p.ImageURL, "/static/") && path.Clean(u.Path) == u.Path && !strings.Contains(u.Path, "\\")
		}
		if !valid {
			return p, invalid("image_url", "Выберите локальный ресурс или разрешённый HTTPS-домен")
		}
	}
	if p.Included == nil {
		p.Included = []string{}
	}
	if p.Excluded == nil {
		p.Excluded = []string{}
	}
	for _, list := range [][]string{p.Included, p.Excluded} {
		if len(list) > 50 {
			return p, invalid("included", "Не более 50 пунктов")
		}
		for _, item := range list {
			if !textLength(item, 1, 500) {
				return p, invalid("included", "Пункт: 1–500 символов")
			}
		}
	}
	return s.repo.Product.SaveProduct(ctx, actor.ID, p, create, requestID)
}

// Сохраняет выезд с учётом вместимости и существующих заявок
func (s *Service) SaveDeparture(ctx context.Context, actor *model.User, d model.Departure, create bool, requestID string) (model.Departure, error) {
	if err := role(actor, "manager", "admin"); err != nil {
		return d, err
	}
	if d.TourID == uuid.Nil {
		return d, invalid("tour_id", "Укажите тур")
	}
	if !validDate(d.StartsOn) || !validDate(d.EndsOn) || d.EndsOn < d.StartsOn {
		return d, invalid("ends_on", "Проверьте даты выезда")
	}
	if create && d.StartsOn <= s.Today() {
		return d, invalid("starts_on", "Выберите будущую дату")
	}
	if d.UnitPriceMinor < 1 || d.UnitPriceMinor > 10000000000 {
		return d, invalid("unit_price_minor", "Цена: 1–10000000000 копеек")
	}
	if d.Capacity < 0 || d.Capacity > 1000000 {
		return d, invalid("capacity", "Вместимость: 0–1000000")
	}
	return s.repo.Product.SaveDeparture(ctx, actor.ID, d, create, requestID)
}

// Возвращает выезд для редактирования
func (s *Service) DepartureForEdit(ctx context.Context, actor *model.User, id uuid.UUID) (model.Departure, error) {
	if err := role(actor, "manager", "admin"); err != nil {
		return model.Departure{}, err
	}
	return s.repo.Product.DepartureForEdit(ctx, id)
}

// Снимает объект с публикации, сохраняя историю
func (s *Service) Archive(ctx context.Context, actor *model.User, id uuid.UUID, entity, requestID string) error {
	if err := role(actor, "admin"); err != nil {
		return err
	}
	return s.repo.Product.Archive(ctx, actor.ID, id, entity, requestID)
}

// Возвращает доступных пассажиров
func (s *Service) People(ctx context.Context, actor *model.User) ([]model.Person, error) {
	if err := role(actor, "client"); err != nil {
		return nil, err
	}
	return s.repo.Product.People(ctx, actor.ID)
}

// Сохраняет карточку пассажира
func (s *Service) SavePerson(ctx context.Context, actor *model.User, p model.Person, create bool) (model.Person, error) {
	if err := role(actor, "client"); err != nil {
		return p, err
	}
	if !textLength(p.FullName, 2, 120) {
		return p, invalid("full_name", "Имя: 2–120 символов")
	}
	if !validDate(p.BirthDate) || p.BirthDate > s.Today() {
		return p, invalid("birth_date", "Укажите дату рождения не в будущем")
	}
	if !textLength(p.Citizenship, 1, 80) {
		return p, invalid("citizenship", "Гражданство: 1–80 символов")
	}
	p.FullName = strings.TrimSpace(p.FullName)
	p.Citizenship = strings.TrimSpace(p.Citizenship)
	return s.repo.Product.SavePerson(ctx, actor.ID, p, create)
}

// Возвращает доступную карточку пассажира
func (s *Service) Person(ctx context.Context, actor *model.User, id uuid.UUID) (model.Person, error) {
	if err := role(actor, "client"); err != nil {
		return model.Person{}, err
	}
	return s.repo.Product.Person(ctx, actor.ID, id)
}

// Мягко удаляет пассажира с проверкой будущих заявок
func (s *Service) DeletePerson(ctx context.Context, actor *model.User, id uuid.UUID) error {
	if err := role(actor, "client"); err != nil {
		return err
	}
	return s.repo.Product.DeletePerson(ctx, actor.ID, id, s.Today())
}

// Изменяет только переданные поля профиля
func (s *Service) PatchProfile(ctx context.Context, actor *model.User, name, phone *string) error {
	if err := role(actor, "client", "manager", "admin"); err != nil {
		return err
	}
	if err := validateProfile(name, phone); err != nil {
		return err
	}
	return s.repo.Product.PatchProfile(ctx, actor.ID, name, phone)
}

func validateProfile(name, phone *string) error {
	if name != nil {
		*name = strings.TrimSpace(*name)
		if !textLength(*name, 2, 120) {
			return invalid("full_name", "Имя: 2–120 символов")
		}
	}
	if phone != nil {
		*phone = strings.TrimSpace(*phone)
		if !textLength(*phone, 0, 40) {
			return invalid("phone", "Телефон: до 40 символов")
		}
	}
	return nil
}

// Возвращает только клиентские аккаунты для сотрудников.
func (s *Service) Clients(ctx context.Context, actor *model.User, q string, page, size int) (model.List[model.Account], error) {
	if err := role(actor, "manager", "admin"); err != nil {
		return model.List[model.Account]{}, err
	}
	return s.repo.Product.Accounts(ctx, q, page, size, true)
}

// Проверяет поля клиента, не разрешая менять его роль или credentials.
func (s *Service) UpdateClient(ctx context.Context, actor *model.User, id uuid.UUID, name, phone *string, active *bool, requestID string) error {
	if err := role(actor, "manager", "admin"); err != nil {
		return err
	}
	if err := validateProfile(name, phone); err != nil {
		return err
	}
	return s.repo.Product.UpdateClient(ctx, actor.ID, id, name, phone, active, requestID)
}

// Возвращает список пользователей с поиском
func (s *Service) Accounts(ctx context.Context, actor *model.User, q string, page, size int) (model.List[model.Account], error) {
	if err := role(actor, "admin"); err != nil {
		return model.List[model.Account]{}, err
	}
	return s.repo.Product.Accounts(ctx, q, page, size, false)
}

// Изменяет доступ с защитой последнего администратора
func (s *Service) ChangeAccount(ctx context.Context, actor *model.User, id uuid.UUID, newRole *string, active *bool, requestID string) error {
	if err := role(actor, "admin"); err != nil {
		return err
	}
	if newRole != nil && *newRole != "admin" && *newRole != "manager" && *newRole != "client" {
		return invalid("role", "Неизвестная роль")
	}
	return s.repo.Product.ChangeAccount(ctx, actor.ID, id, newRole, active, requestID)
}

// Возвращает журнал действий с фильтрами
func (s *Service) Audit(ctx context.Context, actor *model.User, action string, page, size int) (model.List[model.Audit], error) {
	if err := role(actor, "admin"); err != nil {
		return model.List[model.Audit]{}, err
	}
	return s.repo.Product.Audit(ctx, action, page, size)
}

// Создаёт сотрудника через обслуживающий сценарий
func (s *Service) CreateStaff(ctx context.Context, email, name, password, staffRole string) error {
	_, err := s.createStaff(ctx, uuid.Nil, "", email, name, password, staffRole)
	return err
}

// Проверяет администратора и создаёт сотрудника с аудитом
func (s *Service) CreateStaffByAdmin(ctx context.Context, actor *model.User, email, name, password, staffRole, requestID string) (model.Account, error) {
	if err := role(actor, "admin"); err != nil {
		return model.Account{}, err
	}
	return s.createStaff(ctx, actor.ID, requestID, email, name, password, staffRole)
}

// Ограничивает допустимые роли сотрудника
func (s *Service) createStaff(ctx context.Context, actor uuid.UUID, requestID, email, name, password, staffRole string) (model.Account, error) {
	if staffRole != "admin" && staffRole != "manager" {
		return model.Account{}, invalid("role", "Выберите менеджера или администратора")
	}
	return s.createAccount(ctx, email, name, password, "", staffRole, actor, requestID)
}

// Изменяет отдельное разрешение чтения документов
func (s *Service) DocumentPermission(ctx context.Context, user uuid.UUID, grant bool) error {
	return s.repo.Product.Permission(ctx, user, grant)
}
