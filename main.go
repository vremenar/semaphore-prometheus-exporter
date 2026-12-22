package main

import (
	"context"
	"embed"
	"errors"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/prometheus/client_golang/prometheus/promhttp"
)

//go:embed static/index.html
var staticFiles embed.FS

func securityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("X-Frame-Options", "DENY")
		next.ServeHTTP(w, r)
	})
}

func newMux(client *SemaphoreClient, cache *Cache, indexHTML []byte) http.Handler {
	mux := http.NewServeMux()
	mux.Handle("/metrics", promhttp.Handler())
	mux.HandleFunc("/healthz", healthzHandler(client, cache))
	mux.HandleFunc("GET /{$}", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		if _, err := w.Write(indexHTML); err != nil {
			slog.Warn("Failed to write index.html response", "error", err)
		}
	})
	return securityHeaders(mux)
}

func main() {
	setupLogger()

	cfg, err := LoadConfig()
	if err != nil {
		slog.Error("Configuration error", "error", err)
		os.Exit(1)
	}

	indexHTML, err := staticFiles.ReadFile("static/index.html")
	if err != nil {
		slog.Error("Failed to read embedded index.html", "error", err)
		os.Exit(1)
	}

	slog.Info("Starting Semaphore Prometheus Exporter",
		"version", Version,
		"semaphore_url", cfg.SemaphoreURL,
		"listen_address", cfg.ListenAddress,
		"scrape_interval", cfg.ScrapeInterval.String(),
		"cache_file", cfg.CacheFile,
		"max_events", cfg.MaxEvents,
	)

	client := NewSemaphoreClient(cfg)
	cache := NewCache(cfg.CacheFile)
	collector := NewCollector(cfg, client, cache)

	if err := collector.Register(); err != nil {
		slog.Error("Failed to register collector", "error", err)
		os.Exit(1)
	}

	slog.Info("Performing initial data fetch")
	if err := collector.FetchAndCache(); err != nil {
		slog.Warn("Initial fetch failed", "error", err)
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	go func() {
		ticker := time.NewTicker(cfg.ScrapeInterval)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				slog.Info("Fetching data from Semaphore UI")
				if err := collector.FetchAndCache(); err != nil {
					slog.Error("Error fetching data", "error", err)
				} else {
					slog.Info("Data fetched and cached successfully")
				}
			}
		}
	}()

	srv := &http.Server{
		Addr:              cfg.ListenAddress,
		Handler:           newMux(client, cache, indexHTML),
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       15 * time.Second,
		WriteTimeout:      30 * time.Second,
		IdleTimeout:       60 * time.Second,
	}

	go func() {
		<-ctx.Done()
		slog.Info("Shutting down HTTP server")
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if err := srv.Shutdown(shutdownCtx); err != nil {
			slog.Error("HTTP server shutdown error", "error", err)
		}
	}()

	slog.Info("Listening", "address", cfg.ListenAddress)
	if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
		slog.Error("HTTP server error", "error", err)
		os.Exit(1)
	}
}
