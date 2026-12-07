package observability

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

type DailyLog struct {
	mu     sync.Mutex
	root   string
	days   int
	now    func() time.Time
	file   *os.File
	date   string
	closed bool
}

// Открывает защищённый журнал приложения
func NewLog(root string, days int) (*DailyLog, error) {
	if days < 1 {
		return nil, errors.New("invalid log retention")
	}
	if err := os.MkdirAll(root, 0700); err != nil {
		return nil, err
	}
	return &DailyLog{root: root, days: days, now: time.Now}, nil
}

// Записывает данные в текущий файл журнала
func (l *DailyLog) Write(data []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.closed {
		return 0, os.ErrClosed
	}
	date := l.now().UTC().Format("2006-01-02")
	if date != l.date {
		if l.file != nil {
			if err := l.file.Close(); err != nil {
				return 0, err
			}
			l.file = nil
			l.date = ""
		}
		file, err := os.OpenFile(filepath.Join(l.root, "tourgor-"+date+".jsonl"), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0600)
		if err != nil {
			return 0, err
		}
		l.file = file
		l.date = date
	}
	return l.file.Write(data)
}

// Удаляет только допустимые устаревшие служебные данные
func (l *DailyLog) Prune() error {
	l.mu.Lock()
	defer l.mu.Unlock()
	entries, err := os.ReadDir(l.root)
	if err != nil {
		return err
	}
	cutoff := l.now().UTC().AddDate(0, 0, -l.days+1).Format("2006-01-02")
	for _, entry := range entries {
		if entry.Type()&os.ModeSymlink != 0 || entry.IsDir() {
			continue
		}
		name := entry.Name()
		if !strings.HasPrefix(name, "tourgor-") || !strings.HasSuffix(name, ".jsonl") {
			continue
		}
		date := strings.TrimSuffix(strings.TrimPrefix(name, "tourgor-"), ".jsonl")
		parsed, e := time.Parse("2006-01-02", date)
		if e != nil || parsed.Format("2006-01-02") != date || date >= cutoff {
			continue
		}
		if err = os.Remove(filepath.Join(l.root, name)); err != nil {
			return err
		}
	}
	return nil
}

// Освобождает используемый ресурс
func (l *DailyLog) Close() error {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.closed = true
	if l.file != nil {
		return l.file.Close()
	}
	return nil
}

var _ io.WriteCloser = (*DailyLog)(nil)
