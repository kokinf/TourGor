// Отдельный генератор нагрузки не запускается внутри приложения
package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"sync"
	"time"
)

type sample struct {
	Route      string `json:"route"`
	Case       int    `json:"case"`
	Status     int    `json:"status"`
	RequestID  string `json:"request_id"`
	DurationNS int64  `json:"client_duration_ns"`
	Failure    string `json:"failure,omitempty"`
}
type result struct {
	Requests     int     `json:"requests"`
	Failures     int     `json:"failures"`
	ServerErrors int     `json:"server_errors"`
	P95MS        float64 `json:"client_p95_ms"`
}

// Вычисляет процентиль по упорядоченным измерениям
func percentile(values []int64) float64 {
	if len(values) == 0 {
		return 0
	}
	sort.Slice(values, func(i, j int) bool { return values[i] < values[j] })
	return float64(values[(95*len(values)+99)/100-1]) / 1e6
}

// Создаёт авторизованную сессию для проверки нагрузки
func authenticate(client *http.Client, base, password string) error {
	var token struct {
		Token string `json:"csrf_token"`
	}
	res, err := client.Get(base + "/api/v1/csrf")
	if err != nil {
		return errors.New("cannot obtain synthetic CSRF")
	}
	err = json.NewDecoder(io.LimitReader(res.Body, 1<<20)).Decode(&token)
	res.Body.Close()
	if err != nil || res.StatusCode != 200 || token.Token == "" {
		return errors.New("synthetic CSRF unavailable")
	}
	raw, err := json.Marshal(map[string]string{"email": "load.manager@synthetic.test", "password": password})
	if err != nil {
		return err
	}
	req, err := http.NewRequest("POST", base+"/api/v1/auth/login", bytes.NewReader(raw))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Origin", "http://localhost:18089")
	req.Header.Set("X-CSRF-Token", token.Token)
	res, err = client.Do(req)
	if err != nil {
		return errors.New("synthetic manager login failed")
	}
	res.Body.Close()
	if res.StatusCode != 200 {
		return fmt.Errorf("synthetic manager login failed: %d", res.StatusCode)
	}
	return nil
}

// Подготавливает набор запросов для нагрузки
func workload(now time.Time) map[string][]string {
	return map[string][]string{
		"/api/v1/tours": {
			"?sort=price_asc&page=1&page_size=12",
			"?type=excursion&sort=departure_asc&travelers=2&page=2&page_size=12",
			"?q=" + url.QueryEscape("маршрут") + "&min_price_minor=100000&max_price_minor=5000000&sort=price_desc&page=3&page_size=12",
			"?date_from=" + now.AddDate(0, 0, 30).Format("2006-01-02") + "&date_to=" + now.AddDate(0, 0, 365).Format("2006-01-02") + "&travelers=5&sort=departure_asc&page=4&page_size=12",
		},
		"/api/v1/staff/bookings": {
			"?page=1&page_size=20",
			"?status=pending&page=2&page_size=20",
			"?status=confirmed&q=" + url.QueryEscape("Синтетический") + "&page=3&page_size=20",
			"?date_from=" + now.AddDate(0, 0, 30).Format("2006-01-02") + "&date_to=" + now.AddDate(0, 0, 365).Format("2006-01-02") + "&page=4&page_size=20",
		},
	}
}

// Выполняет ограниченную фазу нагрузки и собирает результаты
func phase(client *http.Client, base string, cases map[string][]string, clients int, duration time.Duration, output *json.Encoder) (map[string]result, error) {
	ctx, cancel := context.WithTimeout(context.Background(), duration)
	defer cancel()
	samples := make(chan sample, clients*2)
	var wg sync.WaitGroup
	for worker := 0; worker < clients; worker++ {
		wg.Add(1)
		go func(worker int) {
			defer wg.Done()
			route := "/api/v1/tours"
			if worker%2 != 0 {
				route = "/api/v1/staff/bookings"
			}
			for n := worker; ctx.Err() == nil; n++ {
				item := sample{Route: route, Case: n % len(cases[route])}
				req, err := http.NewRequest("GET", base+route+cases[route][item.Case], nil)
				if err != nil {
					item.Failure = "request"
					samples <- item
					return
				}
				started := time.Now()
				res, err := client.Do(req)
				if err != nil {
					item.Failure = "transport"
				} else {
					item.Status = res.StatusCode
					item.RequestID = res.Header.Get("X-Request-ID")
					var body struct {
						Items      []json.RawMessage `json:"items"`
						Pagination struct {
							Total int `json:"total"`
							Page  int `json:"page"`
						} `json:"pagination"`
					}
					err = json.NewDecoder(io.LimitReader(res.Body, 1<<20)).Decode(&body)
					res.Body.Close()
					if item.Status != 200 {
						item.Failure = "status"
					} else if err != nil || body.Items == nil || len(body.Items) == 0 || body.Pagination.Total <= 0 || body.Pagination.Page < 1 || item.RequestID == "" {
						item.Failure = "contract"
					}
				}
				item.DurationNS = time.Since(started).Nanoseconds()
				samples <- item
			}
		}(worker)
	}
	go func() { wg.Wait(); close(samples) }()
	stats := map[string]result{}
	durations := map[string][]int64{}
	var writeError error
	for item := range samples {
		if output != nil && writeError == nil {
			if err := output.Encode(item); err != nil {
				writeError = err
				cancel()
			}
		}
		r := stats[item.Route]
		r.Requests++
		if item.Failure != "" {
			r.Failures++
		}
		if item.Status >= 500 {
			r.ServerErrors++
		}
		stats[item.Route] = r
		durations[item.Route] = append(durations[item.Route], item.DurationNS)
	}
	for route, r := range stats {
		r.P95MS = percentile(durations[route])
		stats[route] = r
	}
	return stats, writeError
}

// Выполняет сценарий команды и возвращает ошибку
func run() error {
	duration := flag.Duration("duration", 5*time.Minute, "measured duration")
	warmup := flag.Duration("warmup", 30*time.Second, "unmeasured warmup")
	clients := flag.Int("clients", 20, "closed-loop concurrent clients, equally split between routes")
	out := flag.String("out", "", "new output directory")
	flag.Parse()
	if *duration <= 0 || *warmup < 0 || *clients < 2 || *clients > 100 || *clients%2 != 0 || *out == "" {
		return errors.New("invalid load options")
	}
	base := os.Getenv("LOAD_BASE_URL")
	u, err := url.Parse(base)
	if err != nil || u.Scheme != "http" || (u.Hostname() != "app" && u.Hostname() != "localhost" && u.Hostname() != "127.0.0.1") || u.User != nil || u.Path != "" || u.RawQuery != "" || u.Fragment != "" {
		return errors.New("LOAD_BASE_URL must point to the dedicated local fixture")
	}
	password := os.Getenv("LOAD_PASSWORD")
	if password == "" {
		return errors.New("LOAD_PASSWORD required")
	}
	if err = os.Mkdir(*out, 0700); err != nil {
		return errors.New("load output directory must be new")
	}
	file, err := os.OpenFile(filepath.Join(*out, "requests.jsonl"), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	defer file.Close()
	jar, err := cookiejar.New(nil)
	if err != nil {
		return err
	}
	transport := &http.Transport{MaxIdleConns: *clients, MaxIdleConnsPerHost: *clients, MaxConnsPerHost: *clients}
	defer transport.CloseIdleConnections()
	client := &http.Client{Jar: jar, Transport: transport, Timeout: 10 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	if err = authenticate(client, base, password); err != nil {
		return err
	}
	cases := workload(time.Now().UTC().Add(3 * time.Hour))
	fmt.Println("Warmup started; authentication excluded")
	if *warmup > 0 {
		if _, err = phase(client, base, cases, *clients, *warmup, nil); err != nil {
			return err
		}
	}
	started := time.Now().UTC()
	fmt.Println("Measured phase started")
	stats, err := phase(client, base, cases, *clients, *duration, json.NewEncoder(file))
	if err != nil {
		return err
	}
	if err = file.Sync(); err != nil {
		return err
	}
	summary := map[string]any{"started_at": started, "completed_at": time.Now().UTC(), "duration_seconds": duration.Seconds(), "warmup_seconds": warmup.Seconds(), "clients": *clients, "routes": stats, "workload": cases, "server_timing": "join request_id with private server logs; client timings alone do not prove NFR-02"}
	data, err := json.MarshalIndent(summary, "", "  ")
	if err != nil {
		return err
	}
	if err = os.WriteFile(filepath.Join(*out, "client-summary.json"), data, 0600); err != nil {
		return err
	}
	fmt.Println(string(data))
	for _, r := range stats {
		if r.Failures != 0 {
			return errors.New("load produced transport, HTTP or contract failures")
		}
	}
	return nil
}

// Запускает команду и обрабатывает завершение
func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
