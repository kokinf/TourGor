package main

import (
	"testing"
	"time"
)

// Проверяет вычисление процентиля
func TestNearestRankPercentile(t *testing.T) {
	values := make([]int64, 20)
	for i := range values {
		values[i] = int64(20-i) * 1000000
	}
	if got := percentile(values); got != 19 {
		t.Fatalf("p95=%v want 19", got)
	}
	if percentile(nil) != 0 {
		t.Fatal("empty percentile")
	}
}

// Проверяет состав запросов нагрузки
func TestWorkloadExercisesBothRoutes(t *testing.T) {
	cases := workload(time.Date(2026, 12, 3, 0, 0, 0, 0, time.UTC))
	if len(cases) != 2 || len(cases["/api/v1/tours"]) != 4 || len(cases["/api/v1/staff/bookings"]) != 4 {
		t.Fatal("incomplete workload")
	}
}
