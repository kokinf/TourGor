package observability

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

// Проверяет ротацию только принадлежащих приложению журналов
func TestDailyLogRotationOnlyDeletesOwnedExpiredFiles(t *testing.T) {
	root := t.TempDir()
	clock := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	log, err := NewLog(root, 14)
	if err != nil {
		t.Fatal(err)
	}
	defer log.Close()
	log.now = func() time.Time { return clock }
	if _, err = log.Write([]byte("{}\n")); err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(root, "unrelated.txt"), []byte("keep"), 0600); err != nil {
		t.Fatal(err)
	}
	clock = clock.AddDate(0, 0, 14)
	if _, err = log.Write([]byte("{}\n")); err != nil {
		t.Fatal(err)
	}
	if err = log.Prune(); err != nil {
		t.Fatal(err)
	}
	if _, err = os.Stat(filepath.Join(root, "tourgor-2026-01-01.jsonl")); !os.IsNotExist(err) {
		t.Fatal("expired log retained")
	}
	if _, err = os.Stat(filepath.Join(root, "tourgor-2026-01-15.jsonl")); err != nil {
		t.Fatal(err)
	}
	if _, err = os.Stat(filepath.Join(root, "unrelated.txt")); err != nil {
		t.Fatal("foreign file removed")
	}
}

// Проверяет корректность конкурентных операций
func TestConcurrentMetricsSnapshotAndSafeBackupProjection(t *testing.T) {
	r := NewRecorder()
	var wg sync.WaitGroup
	for range 10 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for range 100 {
				r.Observe("GET", "/tour/:id", 503, 10*time.Millisecond)
			}
		}()
	}
	wg.Wait()
	pending := int64(3)
	snapshot := r.Snapshot(&pending, true)
	if snapshot.Requests != 1000 || snapshot.Errors5xx != 1000 || len(snapshot.Routes) != 1 || snapshot.Routes[0].Buckets[2] != 1000 {
		t.Fatal("lost metric updates")
	}
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "last-backup.json"), []byte(`{"ok":true,"completed_at":"2026-01-01T00:00:00Z","password":"secret-marker","storage_path":"private-marker"}`), 0600); err != nil {
		t.Fatal(err)
	}
	if err := WriteSnapshot(root, snapshot); err != nil {
		t.Fatal(err)
	}
	read, err := ReadSnapshot(root)
	if err != nil || read.Backup == nil || !read.Backup.OK || read.PendingBookings == nil || *read.PendingBookings != 3 {
		t.Fatal("missing operational state")
	}
	data, _ := json.Marshal(read)
	if strings.Contains(string(data), "secret-marker") || strings.Contains(string(data), "private-marker") {
		t.Fatal("backup metadata leaked")
	}
}
