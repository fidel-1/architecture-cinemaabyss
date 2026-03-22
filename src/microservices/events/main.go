package main

import (
	"context"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/segmentio/kafka-go"
)

var (
	brokers []string
	writers map[string]*kafka.Writer
)

func getEnv(key, fallback string) string {
	if value, exists := os.LookupEnv(key); exists {
		return value
	}
	return fallback
}

// initWriters создает продюсеров при старте приложения (Жемчужина: избегаем connection thrashing)
func initWriters(topics []string) {
	writers = make(map[string]*kafka.Writer)
	for _, t := range topics {
		writers[t] = &kafka.Writer{
			Addr:     kafka.TCP(brokers...),
			Topic:    t,
			Balancer: &kafka.LeastBytes{},
		}
	}
}

// produceHandler обрабатывает входящие HTTP-запросы и пушит события в Kafka
func produceHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}

	// Ожидаем пути вида /api/events/{type}, например /api/events/movie
	parts := strings.Split(r.URL.Path, "/")
	if len(parts) < 4 {
		http.Error(w, "Invalid path format", http.StatusBadRequest)
		return
	}
	
	eventType := parts[3] // "movie", "user", "payment"
	topic := eventType + "-events"

	writer, exists := writers[topic]
	if !exists {
		http.Error(w, fmt.Sprintf("Topic %s is not supported", topic), http.StatusBadRequest)
		return
	}

	body, err := io.ReadAll(r.Body)
	if err != nil {
		http.Error(w, "Failed to read request body", http.StatusInternalServerError)
		return
	}
	defer r.Body.Close()

	msg := kafka.Message{
		Key:   []byte(fmt.Sprintf("%d", time.Now().UnixNano())),
		Value: body,
	}

	err = writer.WriteMessages(r.Context(), msg)
	if err != nil {
		log.Printf("[ERROR] Failed to write message to %s: %v", topic, err)
		http.Error(w, "Failed to produce event", http.StatusInternalServerError)
		return
	}

	log.Printf("[PRODUCER] Successfully produced event to %s", topic)
	w.WriteHeader(http.StatusCreated)
	w.Write([]byte(`{"status":"success"}`))
}

// startConsumer запускает фоновое чтение из топика (Pub/Sub Consumer)
func startConsumer(topic string) {
	reader := kafka.NewReader(kafka.ReaderConfig{
		Brokers:  brokers,
		GroupID:  "cinema-events-cg",
		Topic:    topic,
		MinBytes: 10e3, // 10KB
		MaxBytes: 10e6, // 10MB
	})

	log.Printf("[CONSUMER] Listening to topic: %s", topic)

	for {
		m, err := reader.ReadMessage(context.Background())
		if err != nil {
			log.Printf("[ERROR] Consumer failed on %s: %v", topic, err)
			time.Sleep(time.Second * 5)
			continue
		}
		// Логируем сообщение в stdout (MVP / Стекляшка)
		log.Printf("[CONSUMER] Topic: %s | Partition: %d | Offset: %d | Value: %s", m.Topic, m.Partition, m.Offset, string(m.Value))
	}
}

func main() {
	port := getEnv("PORT", "8082")
	brokerStr := getEnv("KAFKA_BROKERS", "localhost:9092")
	brokers = strings.Split(brokerStr, ",")

	topics := []string{"movie-events", "user-events", "payment-events"}
	initWriters(topics)

	for _, t := range topics {
		go startConsumer(t)
	}

	mux := http.NewServeMux()
	mux.HandleFunc("/health", func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusOK) })
	mux.HandleFunc("/api/events/health", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		w.Write([]byte(`{"status":true}`))
	})
	mux.HandleFunc("/api/events/", produceHandler)

	log.Printf("Starting Events MVP Service on port %s", port)
	if err := http.ListenAndServe(":"+port, mux); err != nil { log.Fatalf("Server died: %v", err) }
}