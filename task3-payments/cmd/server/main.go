package main

import (
	"context"
	"encoding/json"
	"log"
	"net/http"
	"os"
	"time"

	"github.com/bountip/task3-payments/internal/models"
	"github.com/bountip/task3-payments/internal/payment"
	"github.com/bountip/task3-payments/internal/provider"
	"github.com/bountip/task3-payments/internal/store"
	"github.com/go-chi/chi/v5"
	"github.com/go-chi/chi/v5/middleware"
)

func main() {
	databaseURL := envOr("DATABASE_URL", "postgres://payments:payments@localhost:5435/payments?sslmode=disable")
	port := envOr("PORT", "8083")

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	st, err := store.New(ctx, databaseURL)
	if err != nil {
		log.Fatalf("connect database: %v", err)
	}
	defer st.Close()

	mode := provider.FailureMode(envOr("PROVIDER_MODE", "success"))
	svc := payment.New(st, &provider.MockProvider{Mode: mode})

	r := chi.NewRouter()
	r.Use(middleware.RequestID)
	r.Use(middleware.Recoverer)

	r.Post("/v1/payments", func(w http.ResponseWriter, r *http.Request) {
		var req models.InitiateRequest
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			http.Error(w, "invalid body", http.StatusBadRequest)
			return
		}
		if key := r.Header.Get("Idempotency-Key"); key != "" {
			req.IdempotencyKey = key
		}
		result, err := svc.Initiate(r.Context(), req)
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(result)
	})

	r.Post("/v1/payments/{order_id}/refund", func(w http.ResponseWriter, r *http.Request) {
		orderID := chi.URLParam(r, "order_id")
		var req models.RefundRequest
		_ = json.NewDecoder(r.Body).Decode(&req)
		req.OrderID = orderID
		if key := r.Header.Get("Idempotency-Key"); key != "" {
			req.IdempotencyKey = key
		}
		result, err := svc.Refund(r.Context(), req)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(result)
	})

	r.Get("/health", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("ok"))
	})

	log.Printf("task3-payments listening on :%s (provider_mode=%s)", port, mode)
	if err := http.ListenAndServe(":"+port, r); err != nil {
		log.Fatal(err)
	}
}

func envOr(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}
