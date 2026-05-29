package middleware

import (
	"log/slog"
	"net/http"
	"time"

	"github.com/go-chi/chi/v5/middleware"
)

// MovementLogger emits structured JSON logs for the movements endpoint.
func MovementLogger(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		ww := middleware.NewWrapResponseWriter(w, r.ProtoMajor)

		next.ServeHTTP(ww, r)

		outcome := "success"
		if ww.Status() >= 400 {
			outcome = "error"
		}

		slog.Info("stock_movement",
			"request_id", middleware.GetReqID(r.Context()),
			"tenant_id", TenantID(r.Context()),
			"latency_ms", time.Since(start).Milliseconds(),
			"outcome", outcome,
			"status", ww.Status(),
			"method", r.Method,
			"path", r.URL.Path,
		)
	})
}
