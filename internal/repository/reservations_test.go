package repository

import (
	"math"
	"testing"
)

// Проверяет правила обработки заявок
func TestBookingTotal(t *testing.T) {
	for _, tc := range []struct {
		unit      int64
		travelers int
		want      int64
		valid     bool
	}{
		{1, 1, 1, true},
		{10000000000, 10, 100000000000, true},
		{math.MaxInt64 / 10, 10, (math.MaxInt64 / 10) * 10, true},
		{math.MaxInt64/10 + 1, 10, 0, false},
		{0, 1, 0, false},
		{-1, 1, 0, false},
		{1, 0, 0, false},
		{1, 11, 0, false},
	} {
		got, err := bookingTotal(tc.unit, tc.travelers)
		if (err == nil) != tc.valid || got != tc.want {
			t.Errorf("bookingTotal(%d, %d) = %d, %v; want %d, valid %t", tc.unit, tc.travelers, got, err, tc.want, tc.valid)
		}
	}
}
