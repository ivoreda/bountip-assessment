package handler_test

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"
	"time"

	"github.com/bountip/task2-inventory/internal/handler"
	"github.com/bountip/task2-inventory/internal/middleware"
	"github.com/bountip/task2-inventory/internal/models"
	"github.com/bountip/task2-inventory/internal/store"
	"github.com/go-chi/chi/v5"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func testStore(t *testing.T) *store.Store {
	t.Helper()
	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" {
		dsn = "postgres://inventory:inventory@localhost:5434/inventory?sslmode=disable"
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	st, err := store.New(ctx, dsn)
	if err != nil {
		t.Skipf("postgres unavailable: %v", err)
	}
	require.NoError(t, st.Reset(ctx))
	t.Cleanup(st.Close)
	return st
}

func TestTenantIsolationAndAggregate(t *testing.T) {
	st := testStore(t)
	ctx := context.Background()
	h := handler.New(st)

	parent, err := st.CreateTenant(ctx, "HQ", nil)
	require.NoError(t, err)

	locA, err := st.CreateTenant(ctx, "Lagos", &parent.ID)
	require.NoError(t, err)
	locB, err := st.CreateTenant(ctx, "Abuja", &parent.ID)
	require.NoError(t, err)

	itemA, err := st.CreateItem(ctx, locA.ID, models.CreateItemRequest{SKU: "FLOUR-1KG", Name: "Flour 1kg", Quantity: 10, ReorderLevel: 5})
	require.NoError(t, err)
	_, err = st.CreateItem(ctx, locB.ID, models.CreateItemRequest{SKU: "FLOUR-1KG", Name: "Flour 1kg", Quantity: 7, ReorderLevel: 5})
	require.NoError(t, err)

	// Tenant B cannot see tenant A stock via API
	router := chi.NewRouter()
	router.Route("/v1", func(r chi.Router) {
		r.Use(middleware.Tenant)
		r.Get("/stock", h.ListStock)
		r.Get("/stock/aggregate", h.AggregateStock)
	})

	req := httptest.NewRequest(http.MethodGet, "/v1/stock", nil)
	req.Header.Set("X-Tenant-ID", locB.ID)
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	require.Equal(t, http.StatusOK, rec.Code)

	var stock []models.StockItem
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &stock))
	assert.Len(t, stock, 1)
	assert.NotEqual(t, itemA.ID, stock[0].ID)

	aggReq := httptest.NewRequest(http.MethodGet, "/v1/stock/aggregate", nil)
	aggReq.Header.Set("X-Tenant-ID", locA.ID)
	aggReq.Header.Set("X-Parent-Account-ID", parent.ID)
	aggRec := httptest.NewRecorder()
	router.ServeHTTP(aggRec, aggReq)
	require.Equal(t, http.StatusOK, aggRec.Code)

	var agg []models.AggregateStockRow
	require.NoError(t, json.Unmarshal(aggRec.Body.Bytes(), &agg))
	require.Len(t, agg, 1)
	assert.Equal(t, int64(17), agg[0].TotalQuantity)
	assert.Equal(t, int64(2), agg[0].LocationCount)
}

func TestRecordMovement(t *testing.T) {
	st := testStore(t)
	ctx := context.Background()
	h := handler.New(st)

	tenant, err := st.CreateTenant(ctx, "Test Location", nil)
	require.NoError(t, err)

	item, err := st.CreateItem(ctx, tenant.ID, models.CreateItemRequest{SKU: "SUGAR", Name: "Sugar", Quantity: 20, ReorderLevel: 3})
	require.NoError(t, err)

	router := chi.NewRouter()
	router.Route("/v1", func(r chi.Router) {
		r.Use(middleware.Tenant)
		r.With(middleware.MovementLogger).Post("/movements", h.RecordMovement)
	})

	body, _ := json.Marshal(models.RecordMovementRequest{
		ItemID:   item.ID,
		Type:     models.MovementSale,
		Quantity: 5,
	})
	req := httptest.NewRequest(http.MethodPost, "/v1/movements", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Tenant-ID", tenant.ID)
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	require.Equal(t, http.StatusOK, rec.Code)

	var updated models.StockItem
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &updated))
	assert.Equal(t, 15, updated.Quantity)
}
