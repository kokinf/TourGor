package service

import (
	"testing"
	"time"
	"tourgor/internal/model"

	"github.com/google/uuid"
)

// Проверяет валидацию состава группы
func TestSelectionTrustBoundary(t *testing.T) {
	id := uuid.New()
	passenger := uuid.New()
	for _, input := range []model.BookingSelection{
		{DepartureID: id, Adults: 0},
		{DepartureID: id, Adults: 10, Children: 1},
		{DepartureID: id, Adults: 2, PassengerIDs: []uuid.UUID{passenger, passenger}},
		{DepartureID: id, Adults: 1, PassengerIDs: []uuid.UUID{uuid.Nil}},
		{DepartureID: id, Adults: 2, PassengerIDs: []uuid.UUID{passenger}},
	} {
		if validateSelection(&input) == nil {
			t.Fatalf("accepted invalid selection: %+v", input)
		}
	}
	valid := model.BookingSelection{DepartureID: id, Adults: 1, PassengerIDs: []uuid.UUID{passenger}}
	if err := validateSelection(&valid); err != nil {
		t.Fatal(err)
	}
}

// Проверяет правила работы с пассажирами
func TestSelectionDoesNotMutateSharedPassengerOrder(t *testing.T) {
	ids := []uuid.UUID{uuid.MustParse("ffffffff-ffff-4fff-8fff-ffffffffffff"), uuid.MustParse("00000000-0000-4000-8000-000000000001")}
	input := model.BookingSelection{DepartureID: uuid.New(), Adults: 2, PassengerIDs: ids}
	first := ids[0]
	if err := validateSelection(&input); err != nil {
		t.Fatal(err)
	}
	if ids[0] != first {
		t.Fatal("validation changed the caller's shared slice")
	}
	if input.PassengerIDs[0] != ids[1] {
		t.Fatal("canonical passenger order was not retained")
	}
}

// Проверяет проверку календарных значений
func TestCalendarAndNameValidation(t *testing.T) {
	if validDate("2027-02-29") || validDate("2027-1-01") || !validDate("2028-02-29") {
		t.Fatal("calendar validation")
	}
	if textLength("   ", 2, 120) || !textLength("Иван", 2, 120) {
		t.Fatal("name validation")
	}
}

// Проверяет проверку календарных значений
func TestTodayUsesMoscowCalendarAtUTCMidnightBoundary(t *testing.T) {
	s := New(nil, 4)
	for _, tc := range []struct{ instant, want string }{
		{"2026-12-05T20:59:59Z", "2026-12-05"},
		{"2026-12-05T21:00:00Z", "2026-12-06"},
	} {
		now, err := time.Parse(time.RFC3339, tc.instant)
		if err != nil {
			t.Fatal(err)
		}
		s.now = func() time.Time { return now }
		if got := s.Today(); got != tc.want {
			t.Errorf("Today at %s = %s; want %s", tc.instant, got, tc.want)
		}
	}
}
