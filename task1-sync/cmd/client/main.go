package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"time"

	"github.com/bountip/task1-sync/internal/models"
	"github.com/bountip/task1-sync/internal/queue"
	"github.com/google/uuid"
)

// Simulates an offline POS client: enqueue mutations locally, then sync when online.
func main() {
	syncURL := envOr("SYNC_URL", "http://localhost:8081/sync")
	tenantID := envOr("TENANT_ID", "location-1")
	dbPath := envOr("QUEUE_DB", "pos-client.db")
	itemID := envOr("ITEM_ID", "flour")

	q, err := queue.Open(dbPath)
	if err != nil {
		log.Fatalf("open queue: %v", err)
	}
	defer q.Close()

	fmt.Println("=== POS Client — offline queue demo ===")
	fmt.Printf("Queue DB: %s\n", dbPath)

	// Simulate offline sales while disconnected from the server.
	offlineOps := []models.Operation{
		{
			ID:          uuid.NewString(),
			Type:        models.OpItemSold,
			ItemID:      itemID,
			Delta:       -2,
			Timestamp:   time.Now().UTC(),
			BaseVersion: 1,
		},
		{
			ID:          uuid.NewString(),
			Type:        models.OpStockAdjusted,
			ItemID:      itemID,
			Delta:       -1,
			Timestamp:   time.Now().UTC(),
			BaseVersion: 1,
		},
	}

	for _, op := range offlineOps {
		if err := q.Enqueue(op); err != nil {
			log.Fatalf("enqueue: %v", err)
		}
		fmt.Printf("  queued offline: %s %s delta=%d seq=%d\n", op.Type, op.ItemID, op.Delta, op.Seq)
	}

	batch, err := q.PendingBatch(100)
	if err != nil {
		log.Fatalf("pending batch: %v", err)
	}
	if len(batch) == 0 {
		fmt.Println("Nothing to sync.")
		return
	}

	fmt.Printf("\nReconnecting — syncing %d operation(s) to %s\n", len(batch), syncURL)

	batchKey := uuid.NewString()
	resp, err := syncBatch(syncURL, batchKey, tenantID, batch)
	if err != nil {
		log.Fatalf("sync failed: %v", err)
	}

	raw, _ := json.MarshalIndent(resp, "", "  ")
	fmt.Printf("\nSync response:\n%s\n", raw)

	var syncedIDs []string
	for _, op := range resp.Accepted {
		syncedIDs = append(syncedIDs, op.ID)
	}
	for _, op := range resp.Merged {
		syncedIDs = append(syncedIDs, op.ID)
	}
	if len(syncedIDs) > 0 {
		if err := q.MarkSynced(syncedIDs); err != nil {
			log.Fatalf("mark synced: %v", err)
		}
		fmt.Printf("\nMarked %d operation(s) as synced locally.\n", len(syncedIDs))
	}
	if len(resp.Rejected) > 0 {
		fmt.Println("\nRejected operations remain in the local queue for manual reconciliation.")
		for _, r := range resp.Rejected {
			fmt.Printf("  - %s: %s (reason: %s)\n", r.Operation.ID, r.Operation.Type, r.Reason)
		}
	}

	fmt.Printf("\nTip: seed server item first if needed — POST /sync with base_version 0 creates new items.\n")
	fmt.Printf("     Idempotency-Key for this batch: %s (replay returns cached response)\n", batchKey)
}

func syncBatch(url, idempotencyKey, tenantID string, ops []models.Operation) (*models.SyncResponse, error) {
	body, err := json.Marshal(models.SyncRequest{TenantID: tenantID, Operations: ops})
	if err != nil {
		return nil, err
	}

	req, err := http.NewRequest(http.MethodPost, url, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Idempotency-Key", idempotencyKey)

	client := &http.Client{Timeout: 10 * time.Second}
	res, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()

	respBody, err := io.ReadAll(res.Body)
	if err != nil {
		return nil, err
	}
	if res.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("status %d: %s", res.StatusCode, string(respBody))
	}

	var syncResp models.SyncResponse
	if err := json.Unmarshal(respBody, &syncResp); err != nil {
		return nil, err
	}
	return &syncResp, nil
}

func envOr(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}
