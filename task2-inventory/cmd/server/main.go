package main

import (
	"context"
	"log"
	"log/slog"
	"net/http"
	"os"
	"time"

	"github.com/bountip/task2-inventory/internal/handler"
	"github.com/bountip/task2-inventory/internal/middleware"
	"github.com/bountip/task2-inventory/internal/store"
	"github.com/go-chi/chi/v5"
	chimw "github.com/go-chi/chi/v5/middleware"
)

func main() {
	slog.SetDefault(slog.New(slog.NewJSONHandler(os.Stdout, nil)))

	databaseURL := envOr("DATABASE_URL", "postgres://inventory:inventory@localhost:5434/inventory?sslmode=disable")
	port := envOr("PORT", "8082")

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	st, err := store.New(ctx, databaseURL)
	if err != nil {
		log.Fatalf("connect database: %v", err)
	}
	defer st.Close()

	h := handler.New(st)

	r := chi.NewRouter()
	r.Use(chimw.RequestID)
	r.Use(chimw.RealIP)
	r.Use(chimw.Recoverer)

	r.Post("/v1/tenants", h.CreateTenant)

	r.Route("/v1", func(r chi.Router) {
		r.Use(middleware.Tenant)
		r.Post("/items", h.CreateItem)
		r.Patch("/items/{id}", h.UpdateItem)
		r.With(middleware.MovementLogger).Post("/movements", h.RecordMovement)
		r.Get("/stock", h.ListStock)
		r.Get("/stock/aggregate", h.AggregateStock)
	})

	r.Get("/health", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("ok"))
	})

	log.Printf("task2-inventory listening on :%s", port)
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
