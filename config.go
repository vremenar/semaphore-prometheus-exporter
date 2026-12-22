package main

import (
	"fmt"
	"log/slog"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// Config holds all application configuration
type Config struct {
	// Semaphore connection
	SemaphoreURL string
	APIToken     string

	// HTTP server
	ListenAddress string

	// Scraping
	ScrapeInterval time.Duration
	MaxEvents      int

	// Cache
	CacheFile string

	// Timeouts
	HTTPTimeout time.Duration

	// TLS
	InsecureSkipVerify bool

	// Privacy / Metrics
	ExposeUserEmail bool
}

// LoadConfig reads configuration from environment variables with sensible defaults.
func LoadConfig() (*Config, error) {
	token := os.Getenv("SEMAPHORE_API_TOKEN")
	if token == "" {
		return nil, fmt.Errorf("required environment variable SEMAPHORE_API_TOKEN is not set")
	}

	rawURL := strings.TrimRight(getEnv("SEMAPHORE_URL", "http://localhost:3000"), "/")
	parsedURL, err := url.Parse(rawURL)
	if err != nil || (parsedURL.Scheme != "http" && parsedURL.Scheme != "https") || parsedURL.Host == "" {
		return nil, fmt.Errorf("invalid SEMAPHORE_URL %q: must be a valid http or https URL", rawURL)
	}

	maxEvents := getInt("MAX_EVENTS", 100)
	if maxEvents < 0 {
		slog.Warn("Negative MAX_EVENTS value, using default", "value", maxEvents, "default", 100)
		maxEvents = 100
	}

	cfg := &Config{
		SemaphoreURL:       rawURL,
		APIToken:           token,
		ListenAddress:      getEnv("LISTEN_ADDRESS", ":9090"),
		ScrapeInterval:     getDuration("SCRAPE_INTERVAL", 30*time.Minute),
		MaxEvents:          maxEvents,
		CacheFile:          getEnv("CACHE_FILE", "/opt/semaphore-prometheus-exporter/data/cache.json"),
		HTTPTimeout:        getDuration("HTTP_TIMEOUT", 30*time.Second),
		InsecureSkipVerify: getBool("INSECURE_SKIP_VERIFY", false),
		ExposeUserEmail:    getBool("EXPOSE_USER_EMAIL", false),
	}

	// Ensure cache directory exists
	dir := filepath.Dir(cfg.CacheFile)
	if err := os.MkdirAll(dir, 0750); err != nil {
		return nil, fmt.Errorf("creating cache directory %s: %w", dir, err)
	}

	return cfg, nil
}

func getEnv(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}

func getInt(key string, fallback int) int {
	if v := os.Getenv(key); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil {
			slog.Warn("Invalid integer value, using default", "key", key, "value", v, "default", fallback)
			return fallback
		}
		return n
	}
	return fallback
}

func getDuration(key string, fallback time.Duration) time.Duration {
	if v := os.Getenv(key); v != "" {
		d, err := time.ParseDuration(v)
		if err != nil {
			slog.Warn("Invalid duration value, using default", "key", key, "value", v, "default", fallback)
			return fallback
		}
		return d
	}
	return fallback
}

func getBool(key string, fallback bool) bool {
	if v := os.Getenv(key); v != "" {
		b, err := strconv.ParseBool(v)
		if err != nil {
			slog.Warn("Invalid bool value, using default", "key", key, "value", v, "default", fallback)
			return fallback
		}
		return b
	}
	return fallback
}
