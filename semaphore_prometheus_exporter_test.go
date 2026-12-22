package main

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promhttp"
)

func init() {
	// Discard log output during tests to keep test output clean
	slog.SetDefault(slog.New(slog.NewJSONHandler(io.Discard, nil)))
}

// ─────────────────────────────────────────────
// Config tests
// ─────────────────────────────────────────────

func TestLoadConfig_Defaults(t *testing.T) {
	t.Setenv("SEMAPHORE_API_TOKEN", "test-token")
	t.Setenv("SEMAPHORE_URL", "http://semaphore:3000")
	t.Setenv("CACHE_FILE", filepath.Join(t.TempDir(), "cache.json"))

	cfg, err := LoadConfig()
	if err != nil {
		t.Fatalf("unexpected LoadConfig error: %v", err)
	}

	if cfg.SemaphoreURL != "http://semaphore:3000" {
		t.Errorf("expected SemaphoreURL=http://semaphore:3000, got %s", cfg.SemaphoreURL)
	}
	if cfg.ListenAddress != ":9090" {
		t.Errorf("expected ListenAddress=:9090, got %s", cfg.ListenAddress)
	}
	if cfg.ScrapeInterval != 30*time.Minute {
		t.Errorf("expected ScrapeInterval=30m, got %s", cfg.ScrapeInterval)
	}
	if cfg.MaxEvents != 100 {
		t.Errorf("expected MaxEvents=100, got %d", cfg.MaxEvents)
	}
	if cfg.HTTPTimeout != 30*time.Second {
		t.Errorf("expected HTTPTimeout=30s, got %s", cfg.HTTPTimeout)
	}
}

func TestLoadConfig_OverrideFromEnv(t *testing.T) {
	t.Setenv("SEMAPHORE_API_TOKEN", "my-token")
	t.Setenv("SEMAPHORE_URL", "https://custom:8080")
	t.Setenv("SCRAPE_INTERVAL", "5m")
	t.Setenv("MAX_EVENTS", "50")
	t.Setenv("HTTP_TIMEOUT", "10s")
	t.Setenv("INSECURE_SKIP_VERIFY", "true")
	t.Setenv("LISTEN_ADDRESS", ":8888")
	t.Setenv("CACHE_FILE", filepath.Join(t.TempDir(), "cache.json"))

	cfg, err := LoadConfig()
	if err != nil {
		t.Fatalf("unexpected LoadConfig error: %v", err)
	}

	if cfg.APIToken != "my-token" {
		t.Errorf("expected APIToken=my-token, got %s", cfg.APIToken)
	}
	if cfg.SemaphoreURL != "https://custom:8080" {
		t.Errorf("expected SemaphoreURL=https://custom:8080, got %s", cfg.SemaphoreURL)
	}
	if cfg.ScrapeInterval != 5*time.Minute {
		t.Errorf("expected ScrapeInterval=5m, got %s", cfg.ScrapeInterval)
	}
	if cfg.MaxEvents != 50 {
		t.Errorf("expected MaxEvents=50, got %d", cfg.MaxEvents)
	}
	if cfg.HTTPTimeout != 10*time.Second {
		t.Errorf("expected HTTPTimeout=10s, got %s", cfg.HTTPTimeout)
	}
	if !cfg.InsecureSkipVerify {
		t.Errorf("expected InsecureSkipVerify=true")
	}
	if cfg.ListenAddress != ":8888" {
		t.Errorf("expected ListenAddress=:8888, got %s", cfg.ListenAddress)
	}
}

func TestLoadConfig_InvalidDuration_UsesDefault(t *testing.T) {
	t.Setenv("SEMAPHORE_API_TOKEN", "tok")
	t.Setenv("SCRAPE_INTERVAL", "not-a-duration")
	t.Setenv("CACHE_FILE", filepath.Join(t.TempDir(), "cache.json"))

	cfg, err := LoadConfig()
	if err != nil {
		t.Fatalf("unexpected LoadConfig error: %v", err)
	}
	if cfg.ScrapeInterval != 30*time.Minute {
		t.Errorf("expected fallback 30m, got %s", cfg.ScrapeInterval)
	}
}

func TestLoadConfig_InvalidInt_UsesDefault(t *testing.T) {
	t.Setenv("SEMAPHORE_API_TOKEN", "tok")
	t.Setenv("MAX_EVENTS", "banana")
	t.Setenv("CACHE_FILE", filepath.Join(t.TempDir(), "cache.json"))

	cfg, err := LoadConfig()
	if err != nil {
		t.Fatalf("unexpected LoadConfig error: %v", err)
	}
	if cfg.MaxEvents != 100 {
		t.Errorf("expected fallback 100, got %d", cfg.MaxEvents)
	}
}

// ─────────────────────────────────────────────
// Cache tests
// ─────────────────────────────────────────────

func tempCacheFile(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	return filepath.Join(dir, "cache.json")
}

func TestCache_SetAndGet(t *testing.T) {
	c := NewCache(tempCacheFile(t))

	now := time.Now().UTC().Truncate(time.Second)
	data := &CachedData{
		Projects: []Project{{ID: 1, Name: "Alpha"}},
		Events:   []Event{{Description: "test event", Created: now}},
	}
	c.Set(data)

	got := c.Get()
	if len(got.Projects) != 1 {
		t.Fatalf("expected 1 project, got %d", len(got.Projects))
	}
	if got.Projects[0].Name != "Alpha" {
		t.Errorf("expected project name Alpha, got %s", got.Projects[0].Name)
	}
	if len(got.Events) != 1 {
		t.Fatalf("expected 1 event, got %d", len(got.Events))
	}
}

func TestCache_PersistAndReload(t *testing.T) {
	path := tempCacheFile(t)

	c1 := NewCache(path)
	c1.Set(&CachedData{
		Projects: []Project{{ID: 42, Name: "Persisted"}},
	})

	// Create a new cache instance pointing at the same file — it should load from disk
	c2 := NewCache(path)
	got := c2.Get()

	if len(got.Projects) != 1 {
		t.Fatalf("expected 1 project after reload, got %d", len(got.Projects))
	}
	if got.Projects[0].ID != 42 {
		t.Errorf("expected project ID 42, got %d", got.Projects[0].ID)
	}
}

func TestCache_EmptyOnMissingFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "nonexistent.json")
	c := NewCache(path)
	got := c.Get()
	if got == nil {
		t.Error("expected non-nil CachedData for empty cache")
	}
}

func TestCache_Age(t *testing.T) {
	c := NewCache(tempCacheFile(t))

	// Before any Set, Age returns 0
	if c.Age() != 0 {
		t.Errorf("expected age 0 before first set, got %s", c.Age())
	}

	c.Set(&CachedData{})

	time.Sleep(10 * time.Millisecond)
	age := c.Age()
	if age <= 0 {
		t.Errorf("expected positive age after Set, got %s", age)
	}
}

func TestCache_LastUpdatedIsSet(t *testing.T) {
	c := NewCache(tempCacheFile(t))
	before := time.Now()
	c.Set(&CachedData{})
	after := time.Now()

	got := c.Get()
	if got.LastUpdated.Before(before) || got.LastUpdated.After(after) {
		t.Errorf("LastUpdated %s is not between %s and %s", got.LastUpdated, before, after)
	}
}

// ─────────────────────────────────────────────
// Semaphore client tests (against mock HTTP server)
// ─────────────────────────────────────────────

func newTestServer(t *testing.T, handler http.HandlerFunc) (*httptest.Server, *Config) {
	t.Helper()
	srv := httptest.NewServer(handler)
	t.Cleanup(srv.Close)

	cfg := &Config{
		SemaphoreURL: srv.URL,
		APIToken:     "test-token",
		HTTPTimeout:  5 * time.Second,
	}
	return srv, cfg
}

func TestClient_GetProjects(t *testing.T) {
	projects := []Project{
		{ID: 1, Name: "Project Alpha"},
		{ID: 2, Name: "Project Beta"},
	}

	_, cfg := newTestServer(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/projects" {
			t.Errorf("unexpected path: %s", r.URL.Path)
		}
		if r.Header.Get("Authorization") != "Bearer test-token" {
			t.Errorf("missing or wrong Authorization header: %s", r.Header.Get("Authorization"))
		}
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(projects)
	})

	client := NewSemaphoreClient(cfg)
	got, err := client.GetProjects()
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(got) != 2 {
		t.Fatalf("expected 2 projects, got %d", len(got))
	}
	if got[0].Name != "Project Alpha" {
		t.Errorf("expected 'Project Alpha', got %s", got[0].Name)
	}
}

func TestClient_GetTasks(t *testing.T) {
	now := time.Now()
	tasks := []Task{
		{ID: 10, ProjectID: 1, Status: "success", Created: now},
		{ID: 11, ProjectID: 1, Status: "error", Created: now},
	}

	_, cfg := newTestServer(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/project/1/tasks" {
			t.Errorf("unexpected path: %s", r.URL.Path)
		}
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(tasks)
	})

	client := NewSemaphoreClient(cfg)
	got, err := client.GetTasks(1)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(got) != 2 {
		t.Fatalf("expected 2 tasks, got %d", len(got))
	}
	if got[1].Status != "error" {
		t.Errorf("expected status 'error', got %s", got[1].Status)
	}
}

func TestClient_GetEvents_ClientSideTruncation(t *testing.T) {
	// Simulate Semaphore returning more events than requested (API ignores ?limit)
	allEvents := make([]Event, 10)
	for i := range allEvents {
		allEvents[i] = Event{
			Description: "event " + strconv.Itoa(i),
			ObjectType:  "task",
			Created:     time.Now(),
		}
	}

	_, cfg := newTestServer(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/events" {
			t.Errorf("unexpected path: %s", r.URL.Path)
		}
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(allEvents)
	})

	client := NewSemaphoreClient(cfg)

	// Request limit of 5 — client must truncate the 10-item API response
	got, err := client.GetEvents(5)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(got) != 5 {
		t.Fatalf("expected 5 events after client-side truncation, got %d", len(got))
	}
	if got[0].Description != "event 0" {
		t.Errorf("expected first event 'event 0', got %s", got[0].Description)
	}
}

func TestClient_GetEvents_LimitHigherThanAvailable(t *testing.T) {
	// When limit > available events, return all without panic
	events := []Event{
		{Description: "only event", ObjectType: "task", Created: time.Now()},
	}

	_, cfg := newTestServer(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(events)
	})

	client := NewSemaphoreClient(cfg)
	got, err := client.GetEvents(100)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(got) != 1 {
		t.Fatalf("expected 1 event, got %d", len(got))
	}
	if got[0].ObjectType != "task" {
		t.Errorf("expected ObjectType 'task', got %s", got[0].ObjectType)
	}
}



func TestClient_GetTemplates(t *testing.T) {
	templates := []Template{
		{ID: 1, ProjectID: 1, Name: "Deploy App",    Playbook: "deploy.yml",  Type: "Task"},
		{ID: 2, ProjectID: 1, Name: "Run Tests",     Playbook: "test.yml",    Type: "Task"},
		{ID: 3, ProjectID: 1, Name: "Build Image",   Playbook: "build.yml",   Type: "Build"},
	}

	_, cfg := newTestServer(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/project/1/templates" {
			t.Errorf("unexpected path: %s", r.URL.Path)
		}
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(templates)
	})

	client := NewSemaphoreClient(cfg)
	got, err := client.GetTemplates(1)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(got) != 3 {
		t.Fatalf("expected 3 templates, got %d", len(got))
	}
	if got[0].Name != "Deploy App" {
		t.Errorf("expected first template name 'Deploy App', got %s", got[0].Name)
	}
	if got[0].Playbook != "deploy.yml" {
		t.Errorf("expected playbook 'deploy.yml', got %s", got[0].Playbook)
	}
	if got[2].Type != "Build" {
		t.Errorf("expected type 'Build', got %s", got[2].Type)
	}
}

func TestClient_GetTemplates_Empty(t *testing.T) {
	_, cfg := newTestServer(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode([]Template{})
	})

	client := NewSemaphoreClient(cfg)
	got, err := client.GetTemplates(99)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(got) != 0 {
		t.Fatalf("expected 0 templates, got %d", len(got))
	}
}

func TestClient_GetSchedules(t *testing.T) {
	schedules := []Schedule{
		{ID: 1, ProjectID: 1, TemplateID: 5, CronFormat: "0 * * * *", Name: "Hourly",    Active: true,  DeleteAfterRun: false},
		{ID: 2, ProjectID: 1, TemplateID: 6, CronFormat: "0 0 * * *", Name: "Nightly",   Active: false, DeleteAfterRun: true},
	}

	_, cfg := newTestServer(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/project/1/schedules" {
			t.Errorf("unexpected path: %s", r.URL.Path)
		}
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(schedules)
	})

	client := NewSemaphoreClient(cfg)
	got, err := client.GetSchedules(1)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(got) != 2 {
		t.Fatalf("expected 2 schedules, got %d", len(got))
	}
	if got[0].CronFormat != "0 * * * *" {
		t.Errorf("expected cron '0 * * * *', got %s", got[0].CronFormat)
	}
	if got[0].Name != "Hourly" {
		t.Errorf("expected first schedule name 'Hourly', got %s", got[0].Name)
	}
	if !got[0].Active {
		t.Errorf("expected first schedule to be active")
	}
	if got[1].Active {
		t.Errorf("expected second schedule to be inactive")
	}
	if !got[1].DeleteAfterRun {
		t.Errorf("expected second schedule to have delete_after_run=true")
	}
}

func TestClient_GetUsers(t *testing.T) {
	users := []User{
		{ID: 1, Name: "Admin User", Username: "admin", Admin: true},
		{ID: 2, Name: "Regular User", Username: "user", Admin: false},
	}

	_, cfg := newTestServer(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(users)
	})

	client := NewSemaphoreClient(cfg)
	got, err := client.GetUsers()
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(got) != 2 {
		t.Fatalf("expected 2 users, got %d", len(got))
	}
	if !got[0].Admin {
		t.Errorf("expected first user to be admin")
	}
}

func TestClient_NonOKStatus(t *testing.T) {
	_, cfg := newTestServer(t, func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
	})

	client := NewSemaphoreClient(cfg)
	_, err := client.GetProjects()
	if err == nil {
		t.Error("expected error on 401 response, got nil")
	}
}

func TestClient_InvalidJSON(t *testing.T) {
	_, cfg := newTestServer(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Write([]byte("not valid json{{"))
	})

	client := NewSemaphoreClient(cfg)
	_, err := client.GetProjects()
	if err == nil {
		t.Error("expected error on invalid JSON, got nil")
	}
}

// ─────────────────────────────────────────────
// Collector / FetchAndCache integration test
// ─────────────────────────────────────────────

func newMockSemaphoreServer(t *testing.T) *httptest.Server {
	t.Helper()

	projects := []Project{{ID: 1, Name: "Test Project"}}
	tasks := []Task{{ID: 5, ProjectID: 1, TemplateID: 3, Status: "success", Created: time.Now()}}
	templates := []Template{{ID: 3, ProjectID: 1, Name: "Deploy"}}
	schedules := []Schedule{{ID: 1, ProjectID: 1, TemplateID: 3, CronFormat: "0 * * * *", Name: "Hourly deploy", Active: true, DeleteAfterRun: false}}
	events := []Event{{Description: "deployed", ObjectType: "task", Created: time.Now()}}
	users := []User{{ID: 1, Name: "Admin", Username: "admin", Admin: true}}

	mux := http.NewServeMux()
	mux.HandleFunc("/api/projects", func(w http.ResponseWriter, r *http.Request) {
		json.NewEncoder(w).Encode(projects)
	})
	mux.HandleFunc("/api/project/1/tasks", func(w http.ResponseWriter, r *http.Request) {
		json.NewEncoder(w).Encode(tasks)
	})
	mux.HandleFunc("/api/project/1/templates", func(w http.ResponseWriter, r *http.Request) {
		json.NewEncoder(w).Encode(templates)
	})
	mux.HandleFunc("/api/project/1/schedules", func(w http.ResponseWriter, r *http.Request) {
		json.NewEncoder(w).Encode(schedules)
	})
	mux.HandleFunc("/api/events", func(w http.ResponseWriter, r *http.Request) {
		json.NewEncoder(w).Encode(events)
	})
	mux.HandleFunc("/api/users", func(w http.ResponseWriter, r *http.Request) {
		json.NewEncoder(w).Encode(users)
	})
	mux.HandleFunc("/api/user", func(w http.ResponseWriter, r *http.Request) {
		json.NewEncoder(w).Encode(users[0])
	})

	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return srv
}

func TestCollector_FetchAndCache(t *testing.T) {
	srv := newMockSemaphoreServer(t)

	cfg := &Config{
		SemaphoreURL: srv.URL,
		APIToken:     "test-token",
		HTTPTimeout:  5 * time.Second,
		MaxEvents:    50,
		CacheFile:    filepath.Join(t.TempDir(), "cache.json"),
	}

	client := NewSemaphoreClient(cfg)
	cache := NewCache(cfg.CacheFile)
	collector := NewCollector(cfg, client, cache)

	if err := collector.FetchAndCache(); err != nil {
		t.Fatalf("FetchAndCache failed: %v", err)
	}

	data := cache.Get()

	if len(data.Projects) != 1 {
		t.Errorf("expected 1 project, got %d", len(data.Projects))
	}
	if len(data.Tasks) != 1 {
		t.Errorf("expected 1 task, got %d", len(data.Tasks))
	}
	if len(data.Templates) != 1 {
		t.Errorf("expected 1 template, got %d", len(data.Templates))
	}
	if data.Templates[0].Name != "Deploy" {
		t.Errorf("expected template name 'Deploy', got %s", data.Templates[0].Name)
	}
	if data.Templates[0].ProjectID != 1 {
		t.Errorf("expected template ProjectID 1, got %d", data.Templates[0].ProjectID)
	}
	if len(data.Schedules) != 1 {
		t.Errorf("expected 1 schedule, got %d", len(data.Schedules))
	}
	if len(data.Events) != 1 {
		t.Errorf("expected 1 event, got %d", len(data.Events))
	}
	if len(data.Users) != 1 {
		t.Errorf("expected 1 user, got %d", len(data.Users))
	}
}

func TestHealthzEndpoint_Healthy(t *testing.T) {
	srv := newMockSemaphoreServer(t)

	cfg := &Config{
		SemaphoreURL: srv.URL,
		APIToken:     "test-token",
		HTTPTimeout:  5 * time.Second,
		MaxEvents:    10,
		CacheFile:    filepath.Join(t.TempDir(), "cache.json"),
	}

	client := NewSemaphoreClient(cfg)
	cache := NewCache(cfg.CacheFile)

	// Pre-populate cache so cache check passes
	collector := NewCollector(cfg, client, cache)
	if err := collector.FetchAndCache(); err != nil {
		t.Fatalf("FetchAndCache failed: %v", err)
	}

	req := httptest.NewRequest(http.MethodGet, "/healthz", nil)
	rec := httptest.NewRecorder()
	healthzHandler(client, cache).ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Errorf("expected 200, got %d — body: %s", rec.Code, rec.Body.String())
	}

	var resp healthStatus
	if err := json.NewDecoder(rec.Body).Decode(&resp); err != nil {
		t.Fatalf("failed to decode response: %v", err)
	}
	if resp.Status != "ok" {
		t.Errorf("expected overall status 'ok', got %q", resp.Status)
	}
	for name, check := range resp.Checks {
		if check.Status != "ok" {
			t.Errorf("check %q expected 'ok', got %q: %s", name, check.Status, check.Message)
		}
	}
	if resp.Version == "" {
		t.Error("expected version to be set in health response")
	}
}

func TestHealthzEndpoint_Unhealthy(t *testing.T) {
	// Point to a server that immediately closes connections
	_, cfg := newTestServer(t, func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
	})

	cache := NewCache(filepath.Join(t.TempDir(), "cache.json"))
	client := NewSemaphoreClient(cfg)

	req := httptest.NewRequest(http.MethodGet, "/healthz", nil)
	rec := httptest.NewRecorder()
	healthzHandler(client, cache).ServeHTTP(rec, req)

	if rec.Code != http.StatusServiceUnavailable {
		t.Errorf("expected 503, got %d", rec.Code)
	}

	var resp healthStatus
	if err := json.NewDecoder(rec.Body).Decode(&resp); err != nil {
		t.Fatalf("failed to decode response: %v", err)
	}
	if resp.Status != "fail" {
		t.Errorf("expected overall status 'fail', got %q", resp.Status)
	}
}

func TestIndexEndpoint(t *testing.T) {
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		data, err := staticFiles.ReadFile("static/index.html")
		if err != nil {
			http.Error(w, "index.html not found", http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Write(data)
	})

	req := httptest.NewRequest(http.MethodGet, "/", nil)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Errorf("expected 200 from /, got %d", rec.Code)
	}

	body := rec.Body.String()

	if ct := rec.Header().Get("Content-Type"); ct != "text/html; charset=utf-8" {
		t.Errorf("expected Content-Type text/html; charset=utf-8, got %q", ct)
	}
	if !containsStr(body, "Semaphore Prometheus Exporter") {
		t.Error("expected index page to contain 'Semaphore Prometheus Exporter'")
	}
	if !containsStr(body, "/metrics") {
		t.Error("expected index page to contain link to /metrics")
	}
	if !containsStr(body, "/healthz") {
		t.Error("expected index page to contain link to /healthz")
	}
	if !containsStr(body, "https://github.com/vremenar/semaphore-prometheus-exporter") {
		t.Error("expected index page to contain GitHub link")
	}
}

// ─────────────────────────────────────────────
// Collector metric emission tests
// ─────────────────────────────────────────────

func newTestCollector(t *testing.T) (*Collector, *Cache) {
	t.Helper()
	srv := newMockSemaphoreServer(t)

	cfg := &Config{
		SemaphoreURL: srv.URL,
		APIToken:     "test-token",
		HTTPTimeout:  5 * time.Second,
		MaxEvents:    10,
		CacheFile:    filepath.Join(t.TempDir(), "cache.json"),
	}
	client := NewSemaphoreClient(cfg)
	cache := NewCache(cfg.CacheFile)
	collector := NewCollector(cfg, client, cache)

	if err := collector.FetchAndCache(); err != nil {
		t.Fatalf("FetchAndCache failed: %v", err)
	}
	return collector, cache
}

// collectMetrics drains the Collect channel and returns all emitted metrics.
func collectMetrics(t *testing.T, c *Collector) []string {
	t.Helper()
	reg := prometheus.NewPedanticRegistry()
	if err := reg.Register(c); err != nil {
		t.Fatalf("failed to register collector: %v", err)
	}
	mfs, err := reg.Gather()
	if err != nil {
		t.Fatalf("failed to gather metrics: %v", err)
	}
	var names []string
	for _, mf := range mfs {
		names = append(names, mf.GetName())
	}
	return names
}

func TestCollector_Collect_EmitsCreatedTimestamp(t *testing.T) {
	collector, _ := newTestCollector(t)

	reg := prometheus.NewPedanticRegistry()
	if err := reg.Register(collector); err != nil {
		t.Fatalf("register: %v", err)
	}

	mfs, err := reg.Gather()
	if err != nil {
		t.Fatalf("gather: %v", err)
	}

	found := false
	for _, mf := range mfs {
		if mf.GetName() != "semaphore_task_created_timestamp_seconds" {
			continue
		}
		found = true
		if len(mf.GetMetric()) == 0 {
			t.Fatal("semaphore_task_created_timestamp_seconds has no metric samples")
		}
		m := mf.GetMetric()[0]
		val := m.GetGauge().GetValue()
		if val <= 0 {
			t.Errorf("expected positive unix timestamp, got %f", val)
		}
		// Check that template_name label is present and resolved
		labelMap := make(map[string]string)
		for _, lp := range m.GetLabel() {
			labelMap[lp.GetName()] = lp.GetValue()
		}
		if _, ok := labelMap["template_name"]; !ok {
			t.Error("expected label template_name to be present")
		}
		if labelMap["template_name"] != "Deploy" {
			t.Errorf("expected template_name=Deploy, got %q", labelMap["template_name"])
		}
		if labelMap["status"] != "success" {
			t.Errorf("expected status=success, got %q", labelMap["status"])
		}
	}

	if !found {
		t.Error("metric semaphore_task_created_timestamp_seconds was not emitted")
	}
}

func TestCollector_Collect_TaskDurationHasTemplateName(t *testing.T) {
	collector, _ := newTestCollector(t)

	reg := prometheus.NewPedanticRegistry()
	if err := reg.Register(collector); err != nil {
		t.Fatalf("register: %v", err)
	}
	mfs, err := reg.Gather()
	if err != nil {
		t.Fatalf("gather: %v", err)
	}

	for _, mf := range mfs {
		if mf.GetName() != "semaphore_task_duration_seconds" {
			continue
		}
		if len(mf.GetMetric()) == 0 {
			t.Fatal("semaphore_task_duration_seconds has no metric samples")
		}
		labelMap := make(map[string]string)
		for _, lp := range mf.GetMetric()[0].GetLabel() {
			labelMap[lp.GetName()] = lp.GetValue()
		}
		if _, ok := labelMap["template_name"]; !ok {
			t.Error("expected label template_name on semaphore_task_duration_seconds")
		}
		return
	}
	t.Error("metric semaphore_task_duration_seconds was not emitted")
}

func TestCollector_Collect_TaskInfoHasTemplateName(t *testing.T) {
	collector, _ := newTestCollector(t)

	reg := prometheus.NewPedanticRegistry()
	if err := reg.Register(collector); err != nil {
		t.Fatalf("register: %v", err)
	}
	mfs, err := reg.Gather()
	if err != nil {
		t.Fatalf("gather: %v", err)
	}

	for _, mf := range mfs {
		if mf.GetName() != "semaphore_task_info" {
			continue
		}
		if len(mf.GetMetric()) == 0 {
			t.Fatal("semaphore_task_info has no metric samples")
		}
		labelMap := make(map[string]string)
		for _, lp := range mf.GetMetric()[0].GetLabel() {
			labelMap[lp.GetName()] = lp.GetValue()
		}
		if _, ok := labelMap["template_name"]; !ok {
			t.Error("expected label template_name on semaphore_task_info")
		}
		if labelMap["template_name"] != "Deploy" {
			t.Errorf("expected template_name=Deploy, got %q", labelMap["template_name"])
		}
		return
	}
	t.Error("metric semaphore_task_info was not emitted")
}

func TestCollector_Collect_AllExpectedMetrics(t *testing.T) {
	collector, _ := newTestCollector(t)
	names := collectMetrics(t, collector)

	expected := []string{
		"semaphore_up",
		"semaphore_cache_age_seconds",
		"semaphore_cache_last_update_timestamp_seconds",
		"semaphore_project_info",
		"semaphore_project_max_parallel_tasks",
		"semaphore_task_info",
		"semaphore_task_duration_seconds",
		"semaphore_task_status_total",
		"semaphore_task_created_timestamp_seconds",
		"semaphore_event_info",
		"semaphore_template_info",
		"semaphore_template_count",
		"semaphore_schedule_info",
		"semaphore_schedule_count",
		"semaphore_user_info",
		"semaphore_user_count",
	}

	nameSet := make(map[string]bool, len(names))
	for _, n := range names {
		nameSet[n] = true
	}
	for _, want := range expected {
		if !nameSet[want] {
			t.Errorf("expected metric %q to be emitted, but it was not", want)
		}
	}
}

func containsStr(s, substr string) bool {
	for i := 0; i <= len(s)-len(substr); i++ {
		if s[i:i+len(substr)] == substr {
			return true
		}
	}
	return false
}


// ─────────────────────────────────────────────
// Version tests
// ─────────────────────────────────────────────

func TestVersion_NotEmpty(t *testing.T) {
	if Version == "" {
		t.Error("expected Version to be non-empty")
	}
}

func TestVersion_Format(t *testing.T) {
	// Version must follow semver: MAJOR.MINOR.PATCH (e.g. 1.0.0, 2.3.11)
	parts := strings.Split(Version, ".")
	if len(parts) != 3 {
		t.Errorf("expected version in MAJOR.MINOR.PATCH format, got %q", Version)
		return
	}
	for _, part := range parts {
		if _, err := strconv.Atoi(part); err != nil {
			t.Errorf("version part %q is not a number in version %q", part, Version)
		}
	}
}

// ─────────────────────────────────────────────
// Helper: env variable tests
// ─────────────────────────────────────────────

func TestGetEnv_ReturnsValue(t *testing.T) {
	key := "TEST_GET_ENV_KEY_" + strconv.Itoa(int(time.Now().UnixNano()))
	os.Setenv(key, "hello")
	defer os.Unsetenv(key)

	if v := getEnv(key, "fallback"); v != "hello" {
		t.Errorf("expected 'hello', got '%s'", v)
	}
}

func TestGetEnv_ReturnsFallback(t *testing.T) {
	key := "TEST_GET_ENV_MISSING_" + strconv.Itoa(int(time.Now().UnixNano()))
	os.Unsetenv(key)

	if v := getEnv(key, "default"); v != "default" {
		t.Errorf("expected 'default', got '%s'", v)
	}
}

// ─────────────────────────────────────────────
// Additional QA/UAT & Edge-Case Tests
// ─────────────────────────────────────────────

func TestLoadConfig_MissingToken_ReturnsError(t *testing.T) {
	t.Setenv("SEMAPHORE_API_TOKEN", "")
	t.Setenv("CACHE_FILE", filepath.Join(t.TempDir(), "cache.json"))

	cfg, err := LoadConfig()
	if err == nil {
		t.Fatal("expected error when SEMAPHORE_API_TOKEN is empty, got nil")
	}
	if cfg != nil {
		t.Errorf("expected nil config on error, got %+v", cfg)
	}
}

func TestLoadConfig_NegativeMaxEvents_UsesDefault(t *testing.T) {
	t.Setenv("SEMAPHORE_API_TOKEN", "tok")
	t.Setenv("MAX_EVENTS", "-5")
	t.Setenv("CACHE_FILE", filepath.Join(t.TempDir(), "cache.json"))

	cfg, err := LoadConfig()
	if err != nil {
		t.Fatalf("unexpected LoadConfig error: %v", err)
	}
	if cfg.MaxEvents != 100 {
		t.Errorf("expected fallback MaxEvents=100 for negative input, got %d", cfg.MaxEvents)
	}
}

func TestClient_GetEvents_NonPositiveLimit(t *testing.T) {
	called := false
	_, cfg := newTestServer(t, func(w http.ResponseWriter, r *http.Request) {
		called = true
		w.WriteHeader(http.StatusOK)
	})
	client := NewSemaphoreClient(cfg)

	for _, limit := range []int{0, -1, -100} {
		events, err := client.GetEvents(limit)
		if err != nil {
			t.Fatalf("GetEvents(%d) returned unexpected error: %v", limit, err)
		}
		if len(events) != 0 {
			t.Errorf("GetEvents(%d) expected empty slice, got %d", limit, len(events))
		}
	}
	if called {
		t.Error("expected no HTTP call when limit <= 0")
	}
}

func TestCollector_FetchAndCache_PartialFailureStillFetchesTemplatesAndSchedules(t *testing.T) {
	_, cfg := newTestServer(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/projects":
			json.NewEncoder(w).Encode([]Project{{ID: 1, Name: "P1"}})
		case "/api/project/1/tasks":
			w.WriteHeader(http.StatusInternalServerError)
		case "/api/project/1/templates":
			json.NewEncoder(w).Encode([]Template{{ID: 10, ProjectID: 1, Name: "Deploy"}})
		case "/api/project/1/schedules":
			json.NewEncoder(w).Encode([]Schedule{{ID: 20, ProjectID: 1, TemplateID: 10, Name: "Nightly", Active: true}})
		case "/api/events":
			json.NewEncoder(w).Encode([]Event{})
		case "/api/users":
			w.WriteHeader(http.StatusForbidden)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	})
	cfg.CacheFile = tempCacheFile(t)
	cfg.MaxEvents = 10

	client := NewSemaphoreClient(cfg)
	cache := NewCache(cfg.CacheFile)
	collector := NewCollector(cfg, client, cache)

	if err := collector.FetchAndCache(); err != nil {
		t.Fatalf("FetchAndCache should succeed on partial project/user failures: %v", err)
	}

	got := cache.Get()
	if len(got.Templates) != 1 || got.Templates[0].Name != "Deploy" {
		t.Errorf("expected 1 template despite tasks failure, got %+v", got.Templates)
	}
	if len(got.Schedules) != 1 || got.Schedules[0].Name != "Nightly" {
		t.Errorf("expected 1 schedule despite tasks failure, got %+v", got.Schedules)
	}
	if len(got.Users) != 0 {
		t.Errorf("expected 0 users on 403 forbidden, got %d", len(got.Users))
	}
}

func TestNewMux_RootAndNotFound(t *testing.T) {
	_, cfg := newTestServer(t, func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	})
	client := NewSemaphoreClient(cfg)
	cache := NewCache(tempCacheFile(t))
	indexHTML := []byte("<html><body>ok</body></html>")
	mux := newMux(client, cache, indexHTML)

	// Expected: GET / returns 200
	reqRoot := httptest.NewRequest(http.MethodGet, "/", nil)
	recRoot := httptest.NewRecorder()
	mux.ServeHTTP(recRoot, reqRoot)
	if recRoot.Code != http.StatusOK {
		t.Errorf("GET / expected 200, got %d", recRoot.Code)
	}

	// False-positive guard: unknown path must return 404, not 200
	reqUnknown := httptest.NewRequest(http.MethodGet, "/does-not-exist", nil)
	recUnknown := httptest.NewRecorder()
	mux.ServeHTTP(recUnknown, reqUnknown)
	if recUnknown.Code != http.StatusNotFound {
		t.Errorf("GET /does-not-exist expected 404, got %d", recUnknown.Code)
	}
}

func TestECSHandler_LoggingAndSafety(t *testing.T) {
	var buf bytes.Buffer
	h := newECSHandler(&buf, slog.LevelInfo)
	logger := slog.New(h).With("project_id", "7")

	// False-positive guard: debug must not be enabled at info level
	if h.Enabled(context.Background(), slog.LevelDebug) {
		t.Error("expected debug level to be disabled when handler level is info")
	}
	// False-negative guard: warn must be enabled at info level
	if !h.Enabled(context.Background(), slog.LevelWarn) {
		t.Error("expected warn level to be enabled when handler level is info")
	}

	// Unexpected input: non-map "http" attribute before "http.status" must not panic
	logger.Info("request handled",
		"http", "non-map-value",
		"http.status", 200,
		"duration", 150*time.Millisecond,
		"url", "http://localhost:3000/api/projects",
		"task_id", "42",
	)

	var entry map[string]any
	if err := json.Unmarshal(buf.Bytes(), &entry); err != nil {
		t.Fatalf("expected valid ECS JSON log line, got error %v: %s", err, buf.String())
	}
	if entry["message"] != "request handled" {
		t.Errorf("expected message 'request handled', got %v", entry["message"])
	}
	labels, ok := entry["labels"].(map[string]any)
	if !ok || labels["project_id"] != "7" || labels["task_id"] != "42" {
		t.Errorf("expected ECS labels with project_id=7 and task_id=42, got %v", entry["labels"])
	}
}

// ─────────────────────────────────────────────
// Security Hardening Tests
// ─────────────────────────────────────────────

func TestLoadConfig_URLValidation(t *testing.T) {
	// Unexpected / invalid URLs must fail
	for _, badURL := range []string{"ftp://semaphore:3000", "not-a-url", "http://"} {
		t.Setenv("SEMAPHORE_API_TOKEN", "tok")
		t.Setenv("SEMAPHORE_URL", badURL)
		t.Setenv("CACHE_FILE", filepath.Join(t.TempDir(), "cache.json"))

		if _, err := LoadConfig(); err == nil {
			t.Errorf("expected error for invalid SEMAPHORE_URL %q, got nil", badURL)
		}
	}

	// Expected: valid https URL with trailing slash is normalized
	t.Setenv("SEMAPHORE_API_TOKEN", "tok")
	t.Setenv("SEMAPHORE_URL", "https://semaphore.example.com/")
	t.Setenv("CACHE_FILE", filepath.Join(t.TempDir(), "cache.json"))

	cfg, err := LoadConfig()
	if err != nil {
		t.Fatalf("unexpected error for valid https URL: %v", err)
	}
	if cfg.SemaphoreURL != "https://semaphore.example.com" {
		t.Errorf("expected trailing slash trimmed, got %q", cfg.SemaphoreURL)
	}
}

func TestCollector_UserEmailRedaction(t *testing.T) {
	scrape := func(expose bool) string {
		cfg := &Config{ExposeUserEmail: expose}
		cache := NewCache(tempCacheFile(t))
		cache.Set(&CachedData{
			Users: []User{{ID: 1, Name: "Alice", Username: "alice", Email: "alice@example.com"}},
		})
		col := NewCollector(cfg, NewSemaphoreClient(cfg), cache)
		reg := prometheus.NewRegistry()
		reg.MustRegister(col)

		rec := httptest.NewRecorder()
		promhttp.HandlerFor(reg, promhttp.HandlerOpts{}).ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/metrics", nil))
		return rec.Body.String()
	}

	// False-positive guard: email must NOT appear when ExposeUserEmail is false
	bodyRedacted := scrape(false)
	if strings.Contains(bodyRedacted, "alice@example.com") {
		t.Error("expected user email to be redacted when ExposeUserEmail is false")
	}

	// False-negative guard: email MUST appear when ExposeUserEmail is true
	bodyExposed := scrape(true)
	if !strings.Contains(bodyExposed, `email="alice@example.com"`) {
		t.Errorf("expected user email to be exposed when ExposeUserEmail is true, got:\n%s", bodyExposed)
	}
}

func TestHealthzEndpoint_DoesNotLeakInternalURL(t *testing.T) {
	cfg := &Config{
		SemaphoreURL: "http://127.0.0.1:1", // unreachable
		APIToken:     "secret-token",
		HTTPTimeout:  1 * time.Second,
	}
	client := NewSemaphoreClient(cfg)
	cache := NewCache(tempCacheFile(t))

	req := httptest.NewRequest(http.MethodGet, "/healthz", nil)
	rec := httptest.NewRecorder()
	healthzHandler(client, cache).ServeHTTP(rec, req)

	if rec.Code != http.StatusServiceUnavailable {
		t.Errorf("expected 503, got %d", rec.Code)
	}
	if strings.Contains(rec.Body.String(), "127.0.0.1:1") {
		t.Errorf("healthz response leaked internal SemaphoreURL: %s", rec.Body.String())
	}
}

func TestNewMux_SecurityHeaders(t *testing.T) {
	_, cfg := newTestServer(t, func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	})
	mux := newMux(NewSemaphoreClient(cfg), NewCache(tempCacheFile(t)), []byte("<html></html>"))

	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/", nil))

	if got := rec.Header().Get("X-Content-Type-Options"); got != "nosniff" {
		t.Errorf("expected X-Content-Type-Options=nosniff, got %q", got)
	}
	if got := rec.Header().Get("X-Frame-Options"); got != "DENY" {
		t.Errorf("expected X-Frame-Options=DENY, got %q", got)
	}
}

func TestClient_TLSMinVersion(t *testing.T) {
	client := NewSemaphoreClient(&Config{
		SemaphoreURL:       "https://semaphore.example.com",
		HTTPTimeout:        5 * time.Second,
		InsecureSkipVerify: true,
	})
	tr, ok := client.httpClient.Transport.(*http.Transport)
	if !ok || tr.TLSClientConfig == nil {
		t.Fatal("expected *http.Transport with non-nil TLSClientConfig")
	}
	if tr.TLSClientConfig.MinVersion < tls.VersionTLS12 {
		t.Errorf("expected TLS MinVersion >= TLS 1.2, got %d", tr.TLSClientConfig.MinVersion)
	}
}

// ─────────────────────────────────────────────
// Comprehensive Coverage Tests (All Features)
// ─────────────────────────────────────────────

func TestLoadConfig_InvalidBool_UsesDefault(t *testing.T) {
	t.Setenv("SEMAPHORE_API_TOKEN", "tok")
	t.Setenv("INSECURE_SKIP_VERIFY", "maybe")
	t.Setenv("EXPOSE_USER_EMAIL", "nope")
	t.Setenv("CACHE_FILE", filepath.Join(t.TempDir(), "cache.json"))

	cfg, err := LoadConfig()
	if err != nil {
		t.Fatalf("unexpected LoadConfig error: %v", err)
	}
	// False-positive guard: invalid bool strings must not enable booleans
	if cfg.InsecureSkipVerify {
		t.Error("expected InsecureSkipVerify=false for invalid bool string")
	}
	if cfg.ExposeUserEmail {
		t.Error("expected ExposeUserEmail=false for invalid bool string")
	}
}

func TestCache_CorruptFileAndSaveFailure(t *testing.T) {
	corruptPath := tempCacheFile(t)
	if err := os.WriteFile(corruptPath, []byte("{not-valid-json"), 0600); err != nil {
		t.Fatalf("failed to write corrupt cache file: %v", err)
	}

	// Unexpected input: corrupt cache file must not panic and must yield empty cache
	c := NewCache(corruptPath)
	if got := c.Get(); !got.LastUpdated.IsZero() {
		t.Errorf("expected empty cache on corrupt file, got LastUpdated=%v", got.LastUpdated)
	}

	// Unexpected: saveToDisk to nonexistent directory still updates in-memory cache
	badPath := filepath.Join(t.TempDir(), "missing-dir", "sub", "cache.json")
	cBad := NewCache(badPath)
	cBad.Set(&CachedData{Projects: []Project{{ID: 99, Name: "InMemory"}}})
	if got := cBad.Get(); len(got.Projects) != 1 || got.Projects[0].Name != "InMemory" {
		t.Errorf("expected in-memory cache to be updated even if disk save fails, got %+v", got.Projects)
	}
}

func TestClient_GetUserAndEventsError(t *testing.T) {
	_, cfg := newTestServer(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/user":
			w.Header().Set("Content-Type", "application/json")
			json.NewEncoder(w).Encode(User{ID: 5, Username: "ops", Admin: true})
		case "/api/events":
			w.WriteHeader(http.StatusInternalServerError)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	})
	client := NewSemaphoreClient(cfg)

	user, err := client.GetUser()
	if err != nil {
		t.Fatalf("GetUser failed: %v", err)
	}
	if user.ID != 5 || user.Username != "ops" {
		t.Errorf("unexpected user: %+v", user)
	}

	if _, err := client.GetEvents(10); err == nil {
		t.Error("expected error when /api/events returns 500, got nil")
	}
}

func TestCollector_RegisterAndDuplicate(t *testing.T) {
	cfg := &Config{SemaphoreURL: "http://localhost:3000", HTTPTimeout: time.Second}
	col := NewCollector(cfg, NewSemaphoreClient(cfg), NewCache(tempCacheFile(t)))

	if err := col.Register(); err != nil {
		t.Fatalf("expected initial Register() to succeed: %v", err)
	}
	t.Cleanup(func() {
		prometheus.Unregister(col)
	})

	// False-positive guard: registering the same collector twice must fail
	if err := col.Register(); err == nil {
		t.Error("expected duplicate Register() to return an error, got nil")
	}
}

func TestCollector_FetchAndCache_ProjectsErrorAndSubErrors(t *testing.T) {
	// Case 1: GetProjects fails -> FetchAndCache returns error
	_, errCfg := newTestServer(t, func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusBadGateway)
	})
	errCol := NewCollector(errCfg, NewSemaphoreClient(errCfg), NewCache(tempCacheFile(t)))
	if err := errCol.FetchAndCache(); err == nil {
		t.Error("expected FetchAndCache to fail when GetProjects fails")
	}

	// Case 2: Templates, Schedules, and Events fail -> FetchAndCache still succeeds
	_, partialCfg := newTestServer(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/projects":
			json.NewEncoder(w).Encode([]Project{{ID: 1, Name: "P1"}})
		case "/api/project/1/tasks":
			json.NewEncoder(w).Encode([]Task{{ID: 2, ProjectID: 1, Status: "running", Created: time.Now()}})
		default:
			w.WriteHeader(http.StatusInternalServerError)
		}
	})
	partialCfg.MaxEvents = 10
	partialCache := NewCache(tempCacheFile(t))
	partialCol := NewCollector(partialCfg, NewSemaphoreClient(partialCfg), partialCache)

	if err := partialCol.FetchAndCache(); err != nil {
		t.Fatalf("expected FetchAndCache to succeed despite sub-endpoint errors: %v", err)
	}
	if got := partialCache.Get(); len(got.Tasks) != 1 {
		t.Errorf("expected 1 cached task, got %d", len(got.Tasks))
	}
}

func TestCollector_Collect_EmptyCacheAndNilEventIDsAndRunningTask(t *testing.T) {
	cfg := &Config{}
	cache := NewCache(tempCacheFile(t))
	col := NewCollector(cfg, NewSemaphoreClient(cfg), cache)
	reg := prometheus.NewRegistry()
	reg.MustRegister(col)

	// Empty cache -> semaphore_up 0
	recEmpty := httptest.NewRecorder()
	promhttp.HandlerFor(reg, promhttp.HandlerOpts{}).ServeHTTP(recEmpty, httptest.NewRequest(http.MethodGet, "/metrics", nil))
	if !strings.Contains(recEmpty.Body.String(), "semaphore_up 0") {
		t.Errorf("expected semaphore_up 0 on empty cache, got:\n%s", recEmpty.Body.String())
	}

	// Running task (End == nil -> -1) + Event with nil pointer IDs
	now := time.Now().UTC()
	cache.Set(&CachedData{
		Tasks: []Task{{ID: 7, ProjectID: 1, TemplateID: 2, Status: "running", Start: &now, End: nil, Created: now}},
		Events: []Event{{ObjectType: "user", Description: "login", Created: now}},
	})
	recPop := httptest.NewRecorder()
	promhttp.HandlerFor(reg, promhttp.HandlerOpts{}).ServeHTTP(recPop, httptest.NewRequest(http.MethodGet, "/metrics", nil))
	body := recPop.Body.String()
	if !strings.Contains(body, "semaphore_up 1") {
		t.Errorf("expected semaphore_up 1 on populated cache, got:\n%s", body)
	}
	if !strings.Contains(body, `semaphore_task_duration_seconds{project_id="1",status="running",task_id="7",template_id="2",template_name=""} -1`) {
		t.Errorf("expected running task duration -1, got:\n%s", body)
	}
	if !strings.Contains(body, `object_id=""`) || !strings.Contains(body, `user_id=""`) {
		t.Errorf("expected empty string labels for nil event IDs, got:\n%s", body)
	}
}

func TestHealthzEndpoint_EmptyUserReturns503(t *testing.T) {
	_, cfg := newTestServer(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Write([]byte(`{"id":0}`))
	})
	cache := NewCache(tempCacheFile(t))
	cache.Set(&CachedData{})

	rec := httptest.NewRecorder()
	healthzHandler(NewSemaphoreClient(cfg), cache).ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/healthz", nil))
	if rec.Code != http.StatusServiceUnavailable {
		t.Errorf("expected 503 when API returns user ID 0, got %d", rec.Code)
	}
	var resp healthStatus
	if err := json.NewDecoder(rec.Body).Decode(&resp); err != nil {
		t.Fatalf("failed to decode healthz response: %v", err)
	}
	if resp.Checks["api_key_valid"].Status != "fail" {
		t.Errorf("expected api_key_valid=fail, got %q", resp.Checks["api_key_valid"].Status)
	}
}

func TestLogger_SetupAndAllLevelsAndWithGroup(t *testing.T) {
	orig := slog.Default()
	t.Cleanup(func() {
		slog.SetDefault(orig)
	})

	for _, lvl := range []string{"debug", "warn", "error", "info", "unknown"} {
		t.Setenv("LOG_LEVEL", lvl)
		setupLogger()
	}

	var buf bytes.Buffer
	h := newECSHandler(&buf, slog.LevelDebug).WithGroup("ignored")
	logger := slog.New(h)

	logger.Debug("dbg")
	logger.Info("inf", "error", "boom")
	logger.Warn("wrn")
	logger.Error("err")

	out := buf.String()
	for _, want := range []string{`"level":"debug"`, `"level":"info"`, `"level":"warn"`, `"level":"error"`, `"message":"boom"`} {
		if !strings.Contains(out, want) {
			t.Errorf("expected log output to contain %s, got:\n%s", want, out)
		}
	}
}
