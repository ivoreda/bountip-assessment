package sync_test

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"
	"time"

	"github.com/bountip/task1-sync/internal/models"
	"github.com/bountip/task1-sync/internal/store"
	syncHandler "github.com/bountip/task1-sync/internal/sync"
	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func testStore(t *testing.T) *store.Store {
	t.Helper()
	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" {
		dsn = "postgres://sync:sync@localhost:5433/sync?sslmode=disable"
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

func postSync(t *testing.T, handler *syncHandler.Handler, idempotencyKey string, req models.SyncRequest) models.SyncResponse {
	t.Helper()
	body, err := json.Marshal(req)
	require.NoError(t, err)

	httpReq := httptest.NewRequest(http.MethodPost, "/sync", bytes.NewReader(body))
	httpReq.Header.Set("Content-Type", "application/json")
	httpReq.Header.Set("Idempotency-Key", idempotencyKey)

	rec := httptest.NewRecorder()
	handler.Sync(rec, httpReq)
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())

	var resp models.SyncResponse
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &resp))
	return resp
}

func TestCleanSync(t *testing.T) {
	st := testStore(t)
	ctx := context.Background()

	tenantID := "tenant-clean"
	itemID := "item-flour"
	require.NoError(t, st.SeedItem(ctx, tenantID, itemID, 20, 1))

	handler := syncHandler.NewHandler(st)

	op := models.Operation{
		ID:          uuid.NewString(),
		Type:        models.OpStockAdjusted,
		ItemID:      itemID,
		Delta:       -5,
		Timestamp:   time.Now().UTC(),
		BaseVersion: 1,
	}

	resp := postSync(t, handler, uuid.NewString(), models.SyncRequest{
		TenantID:   tenantID,
		Operations: []models.Operation{op},
	})

	assert.Len(t, resp.Accepted, 1)
	assert.Empty(t, resp.Rejected)
	assert.Equal(t, 15, resp.ServerState[itemID].Quantity)
	assert.Equal(t, 2, resp.ServerState[itemID].Version)

	// Idempotent replay returns same outcome without double mutation
	replayKey := uuid.NewString()
	first := postSync(t, handler, replayKey, models.SyncRequest{
		TenantID: tenantID,
		Operations: []models.Operation{{
			ID:          uuid.NewString(),
			Type:        models.OpItemSold,
			ItemID:      itemID,
			Delta:       -2,
			Timestamp:   time.Now().UTC(),
			BaseVersion: 2,
		}},
	})
	second := postSync(t, handler, replayKey, models.SyncRequest{
		TenantID: tenantID,
		Operations: []models.Operation{{
			ID:          uuid.NewString(),
			Type:        models.OpItemSold,
			ItemID:      itemID,
			Delta:       -2,
			Timestamp:   time.Now().UTC(),
			BaseVersion: 2,
		}},
	})
	assert.Equal(t, first.ServerState[itemID].Quantity, second.ServerState[itemID].Quantity)
	assert.Equal(t, first.ServerState[itemID].Version, second.ServerState[itemID].Version)
}

func TestConflictSync(t *testing.T) {
	st := testStore(t)
	ctx := context.Background()

	tenantID := "tenant-conflict"
	itemID := "item-sugar"
	require.NoError(t, st.SeedItem(ctx, tenantID, itemID, 10, 1))

	handler := syncHandler.NewHandler(st)

	clientA := models.Operation{
		ID:          uuid.NewString(),
		Type:        models.OpStockAdjusted,
		ItemID:      itemID,
		Delta:       -3,
		Timestamp:   time.Now().UTC(),
		BaseVersion: 1,
	}
	clientB := models.Operation{
		ID:          uuid.NewString(),
		Type:        models.OpStockAdjusted,
		ItemID:      itemID,
		Delta:       -4,
		Timestamp:   time.Now().UTC(),
		BaseVersion: 1,
	}

	respB := postSync(t, handler, uuid.NewString(), models.SyncRequest{
		TenantID:   tenantID,
		Operations: []models.Operation{clientB},
	})
	require.Len(t, respB.Accepted, 1)
	assert.Equal(t, 6, respB.ServerState[itemID].Quantity)

	respA := postSync(t, handler, uuid.NewString(), models.SyncRequest{
		TenantID:   tenantID,
		Operations: []models.Operation{clientA},
	})
	require.Empty(t, respA.Accepted)
	require.Len(t, respA.Rejected, 1)
	assert.Equal(t, "version_conflict", respA.Rejected[0].Reason)
	assert.Equal(t, 2, respA.ServerState[itemID].Version)
	assert.Equal(t, 6, respA.ServerState[itemID].Quantity)
}

func TestMergedSync(t *testing.T) {
	st := testStore(t)
	ctx := context.Background()

	tenantID := "tenant-merged"
	itemID := "item-butter"
	require.NoError(t, st.SeedItem(ctx, tenantID, itemID, 10, 1))

	handler := syncHandler.NewHandler(st)

	op := models.Operation{
		ID:          "fixed-op-id",
		Type:        models.OpStockAdjusted,
		ItemID:      itemID,
		Delta:       -2,
		Timestamp:   time.Now().UTC(),
		BaseVersion: 1,
	}

	first := postSync(t, handler, uuid.NewString(), models.SyncRequest{
		TenantID:   tenantID,
		Operations: []models.Operation{op},
	})
	require.Len(t, first.Accepted, 1)
	assert.Empty(t, first.Merged)

	// Same operation ID in a new batch — already integrated, reported as merged.
	second := postSync(t, handler, uuid.NewString(), models.SyncRequest{
		TenantID:   tenantID,
		Operations: []models.Operation{op},
	})
	assert.Empty(t, second.Accepted)
	require.Len(t, second.Merged, 1)
	assert.Equal(t, 8, second.ServerState[itemID].Quantity)
}
