package main

import (
	"log"
	"math/rand"
	"net/http"
	"net/http/httputil"
	"net/url"
	"os"
	"strconv"
)

// Config хранит настройки API Gateway
type Config struct {
	Port                   string
	MonolithURL            string
	MoviesURL              string
	EventsURL              string
	GradualMigration       bool
	MoviesMigrationPercent int
}

func loadConfig() Config {
	percent, _ := strconv.Atoi(getEnv("MOVIES_MIGRATION_PERCENT", "0"))
	gradual, _ := strconv.ParseBool(getEnv("GRADUAL_MIGRATION", "false"))

	return Config{
		Port:                   getEnv("PORT", "8000"),
		MonolithURL:            getEnv("MONOLITH_URL", "http://localhost:8080"),
		MoviesURL:              getEnv("MOVIES_SERVICE_URL", "http://localhost:8081"),
		EventsURL:              getEnv("EVENTS_SERVICE_URL", "http://localhost:8082"),
		GradualMigration:       gradual,
		MoviesMigrationPercent: percent,
	}
}

func getEnv(key, fallback string) string {
	if value, exists := os.LookupEnv(key); exists {
		return value
	}
	return fallback
}

func createProxy(target string) *httputil.ReverseProxy {
	parsedURL, err := url.Parse(target)
	if err != nil {
		log.Fatalf("Invalid target URL: %v", err)
	}
	return httputil.NewSingleHostReverseProxy(parsedURL)
}

func main() {
	cfg := loadConfig()

	monolithProxy := createProxy(cfg.MonolithURL)
	moviesProxy := createProxy(cfg.MoviesURL)
	eventsProxy := createProxy(cfg.EventsURL)

	mux := http.NewServeMux()

	// Healthcheck
	mux.HandleFunc("/health", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		w.Write([]byte("Strangler Fig Proxy is healthy"))
	})

	// Events Service Routing
	mux.HandleFunc("/api/events/", func(w http.ResponseWriter, r *http.Request) {
		eventsProxy.ServeHTTP(w, r)
	})

	// Strangler Fig Splitter (Movies Domain)
	moviesHandler := func(w http.ResponseWriter, r *http.Request) {
		if cfg.GradualMigration {
			// Генерируем число от 0 до 99
			if rand.Intn(100) < cfg.MoviesMigrationPercent {
				log.Printf("[Strangler] Routing to New Movies Service: %s", r.URL.Path)
				moviesProxy.ServeHTTP(w, r)
				return
			}
		}
		log.Printf("[Strangler] Routing to Monolith (Legacy): %s", r.URL.Path)
		monolithProxy.ServeHTTP(w, r)
	}
	mux.HandleFunc("/api/movies", moviesHandler)
	mux.HandleFunc("/api/movies/", moviesHandler)

	// Fallback для всего остального трафика (Legacy Monolith)
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		monolithProxy.ServeHTTP(w, r)
	})

	log.Printf("Starting API Gateway on port %s [Gradual: %v, Percent: %d%%]", cfg.Port, cfg.GradualMigration, cfg.MoviesMigrationPercent)
	if err := http.ListenAndServe(":"+cfg.Port, mux); err != nil {
		log.Fatalf("Server failed: %v", err)
	}
}
