package handler

import (
	"encoding/json"
	"errors"
	"net/http"
	"strings"

	"github.com/bountip/task2-inventory/internal/middleware"
	"github.com/bountip/task2-inventory/internal/models"
	"github.com/bountip/task2-inventory/internal/store"
	"github.com/go-chi/chi/v5"
)

type Handler struct {
	store *store.Store
}

func New(s *store.Store) *Handler {
	return &Handler{store: s}
}

func (h *Handler) CreateItem(w http.ResponseWriter, r *http.Request) {
	var req models.CreateItemRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request body")
		return
	}
	if req.SKU == "" || req.Name == "" {
		writeError(w, http.StatusBadRequest, "sku and name required")
		return
	}

	item, err := h.store.CreateItem(r.Context(), middleware.TenantID(r.Context()), req)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusCreated, item)
}

func (h *Handler) UpdateItem(w http.ResponseWriter, r *http.Request) {
	itemID := chi.URLParam(r, "id")
	var req models.UpdateItemRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request body")
		return
	}

	item, err := h.store.UpdateItem(r.Context(), middleware.TenantID(r.Context()), itemID, req)
	if err != nil {
		if strings.Contains(err.Error(), "not found") {
			writeError(w, http.StatusNotFound, err.Error())
			return
		}
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, item)
}

func (h *Handler) RecordMovement(w http.ResponseWriter, r *http.Request) {
	var req models.RecordMovementRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request body")
		return
	}
	if req.ItemID == "" || req.Quantity <= 0 {
		writeError(w, http.StatusBadRequest, "item_id and positive quantity required")
		return
	}
	switch req.Type {
	case models.MovementSale, models.MovementRestock, models.MovementWaste:
	default:
		writeError(w, http.StatusBadRequest, "type must be sale, restock, or waste")
		return
	}

	item, err := h.store.RecordMovement(r.Context(), middleware.TenantID(r.Context()), req)
	if err != nil {
		if errors.Is(err, errors.New("insufficient stock")) || strings.Contains(err.Error(), "insufficient stock") {
			writeError(w, http.StatusConflict, err.Error())
			return
		}
		if err.Error() == "no rows in result set" {
			writeError(w, http.StatusNotFound, "item not found")
			return
		}
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, item)
}

func (h *Handler) ListStock(w http.ResponseWriter, r *http.Request) {
	items, err := h.store.ListStock(r.Context(), middleware.TenantID(r.Context()))
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if items == nil {
		items = []models.StockItem{}
	}
	writeJSON(w, http.StatusOK, items)
}

func (h *Handler) AggregateStock(w http.ResponseWriter, r *http.Request) {
	tenantID := middleware.TenantID(r.Context())
	parentID := r.Header.Get("X-Parent-Account-ID")
	if parentID == "" {
		parentID = tenantID
	}

	// Authorize: the caller may only aggregate over a parent account it belongs to.
	// Otherwise any tenant could read another account's cross-location totals.
	authorized, err := h.store.TenantInParentAccount(r.Context(), tenantID, parentID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if !authorized {
		writeError(w, http.StatusForbidden, "tenant not authorized for this parent account")
		return
	}

	rows, err := h.store.AggregateStock(r.Context(), parentID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if rows == nil {
		rows = []models.AggregateStockRow{}
	}
	writeJSON(w, http.StatusOK, rows)
}

func (h *Handler) CreateTenant(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Name            string  `json:"name"`
		ParentAccountID *string `json:"parent_account_id"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request body")
		return
	}
	tenant, err := h.store.CreateTenant(r.Context(), req.Name, req.ParentAccountID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusCreated, tenant)
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeError(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, models.ErrorResponse{Error: msg})
}
