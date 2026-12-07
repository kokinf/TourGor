package observability

import (
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"sort"
	"sync"
	"time"

	"github.com/google/uuid"
)

type Route struct {
	Method     string   `json:"method"`
	Route      string   `json:"route"`
	Requests   uint64   `json:"requests"`
	Errors5xx  uint64   `json:"errors_5xx"`
	DurationMS float64  `json:"duration_ms_sum"`
	Buckets    []uint64 `json:"duration_buckets"`
}
type Recorder struct {
	mu     sync.Mutex
	since  time.Time
	routes map[string]*Route
}

var bounds = []int64{1, 5, 10, 25, 50, 100, 250, 500, 1000, 5000}

// Создаёт сборщик метрик
func NewRecorder() *Recorder { return &Recorder{since: time.Now().UTC(), routes: map[string]*Route{}} }

// Учитывает результат запроса без персональных данных
func (r *Recorder) Observe(method, path string, status int, duration time.Duration) {
	if path == "" {
		path = "(unmatched)"
	}
	if method != "GET" && method != "POST" && method != "PATCH" && method != "PUT" && method != "DELETE" && method != "HEAD" && method != "OPTIONS" {
		method = "OTHER"
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	key := method + " " + path
	metric := r.routes[key]
	if metric == nil {
		metric = &Route{Method: method, Route: path, Buckets: make([]uint64, len(bounds)+1)}
		r.routes[key] = metric
	}
	metric.Requests++
	if status >= 500 {
		metric.Errors5xx++
	}
	metric.DurationMS += float64(duration) / float64(time.Millisecond)
	bucket := len(bounds)
	for i, limit := range bounds {
		if duration <= time.Duration(limit)*time.Millisecond {
			bucket = i
			break
		}
	}
	metric.Buckets[bucket]++
}

type Snapshot struct {
	Since           time.Time     `json:"since"`
	SampledAt       time.Time     `json:"sampled_at"`
	Requests        uint64        `json:"requests"`
	Errors5xx       uint64        `json:"errors_5xx"`
	Routes          []Route       `json:"routes"`
	BucketUpperMS   []int64       `json:"bucket_upper_ms"`
	PendingBookings *int64        `json:"pending_bookings"`
	DatabaseReady   bool          `json:"database_ready"`
	Backup          *BackupStatus `json:"backup"`
}
type BackupStatus struct {
	OK          bool      `json:"ok"`
	CompletedAt time.Time `json:"completed_at"`
	ErrorCode   string    `json:"error_code,omitempty"`
}

// Создаёт согласованный снимок метрик
func (r *Recorder) Snapshot(pending *int64, ready bool) Snapshot {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := Snapshot{Since: r.since, SampledAt: time.Now().UTC(), Routes: []Route{}, BucketUpperMS: append([]int64{}, bounds...), PendingBookings: pending, DatabaseReady: ready}
	for _, value := range r.routes {
		metric := *value
		metric.Buckets = append([]uint64{}, metric.Buckets...)
		out.Routes = append(out.Routes, metric)
		out.Requests += metric.Requests
		out.Errors5xx += metric.Errors5xx
	}
	sort.Slice(out.Routes, func(i, j int) bool {
		return out.Routes[i].Method+out.Routes[i].Route < out.Routes[j].Method+out.Routes[j].Route
	})
	return out
}

// Сохраняет безопасный снимок метрик
func WriteSnapshot(root string, snapshot Snapshot) error {
	if err := os.MkdirAll(root, 0700); err != nil {
		return err
	}
	file, err := os.Open(filepath.Join(root, "last-backup.json"))
	if err == nil {
		var status BackupStatus
		err = json.NewDecoder(io.LimitReader(file, 16384)).Decode(&status)
		file.Close()
		if err == nil && !status.CompletedAt.IsZero() {
			snapshot.Backup = &status
		}
	}
	data, err := json.Marshal(snapshot)
	if err != nil {
		return err
	}
	temp := filepath.Join(root, ".metrics-"+uuid.NewString())
	if err = os.WriteFile(temp, data, 0600); err != nil {
		return err
	}
	defer os.Remove(temp)
	return os.Rename(temp, filepath.Join(root, "metrics.json"))
}

// Читает последний сохранённый снимок метрик
func ReadSnapshot(root string) (Snapshot, error) {
	var snapshot Snapshot
	file, err := os.Open(filepath.Join(root, "metrics.json"))
	if err != nil {
		return snapshot, errors.New("metrics snapshot is unavailable")
	}
	defer file.Close()
	err = json.NewDecoder(io.LimitReader(file, 1<<20)).Decode(&snapshot)
	return snapshot, err
}
