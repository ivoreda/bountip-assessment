package sync

import (
	"encoding/json"
	"net/http"

	"github.com/bountip/task1-sync/internal/models"
	"github.com/bountip/task1-sync/internal/store"
)

type Handler struct {
	store    *store.Store
	resolver *Resolver
}

func NewHandler(s *store.Store) *Handler {
	return &Handler{
		store:    s,
		resolver: NewResolver(s),
	}
}

func (h *Handler) Sync(w http.ResponseWriter, r *http.Request) {
	idempotencyKey := r.Header.Get("Idempotency-Key")
	if idempotencyKey == "" {
		http.Error(w, "Idempotency-Key header required", http.StatusBadRequest)
		return
	}

	if cached, found, err := h.store.GetIdempotentResponse(r.Context(), idempotencyKey); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	} else if found {
		writeJSON(w, http.StatusOK, cached)
		return
	}

	var req models.SyncRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, "invalid request body", http.StatusBadRequest)
		return
	}
	if req.TenantID == "" {
		http.Error(w, "tenant_id required", http.StatusBadRequest)
		return
	}
	if len(req.Operations) == 0 {
		http.Error(w, "operations required", http.StatusBadRequest)
		return
	}

	resp, err := h.resolver.ProcessBatch(r.Context(), req.TenantID, req.Operations)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}

	if err := h.store.SaveIdempotentResponse(r.Context(), idempotencyKey, resp); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}

	writeJSON(w, http.StatusOK, resp)
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}
