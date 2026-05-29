package queue_test

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/bountip/task1-sync/internal/models"
	"github.com/bountip/task1-sync/internal/queue"
	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func newQueue(t *testing.T) *queue.Queue {
	t.Helper()
	path := filepath.Join(t.TempDir(), "queue.db")
	q, err := queue.Open(path)
	require.NoError(t, err)
	t.Cleanup(func() { _ = q.Close() })
	return q
}

func TestEnqueueAssignsMonotonicSequence(t *testing.T) {
	q := newQueue(t)

	for i := 0; i < 3; i++ {
		require.NoError(t, q.Enqueue(models.Operation{
			ID:     uuid.NewString(),
			Type:   models.OpItemSold,
			ItemID: "flour",
			Delta:  -1,
		}))
	}

	batch, err := q.PendingBatch(10)
	require.NoError(t, err)
	require.Len(t, batch, 3)

	// Sequence numbers must be strictly increasing in enqueue order.
	assert.Equal(t, int64(1), batch[0].Seq)
	assert.Equal(t, int64(2), batch[1].Seq)
	assert.Equal(t, int64(3), batch[2].Seq)
}

func TestEnqueueDefaultsTimestamp(t *testing.T) {
	q := newQueue(t)

	require.NoError(t, q.Enqueue(models.Operation{
		ID:     uuid.NewString(),
		Type:   models.OpStockAdjusted,
		ItemID: "sugar",
		Delta:  -2,
	}))

	batch, err := q.PendingBatch(10)
	require.NoError(t, err)
	require.Len(t, batch, 1)
	assert.False(t, batch[0].Timestamp.IsZero(), "timestamp should be set automatically")
	assert.WithinDuration(t, time.Now().UTC(), batch[0].Timestamp, time.Minute)
}

func TestMarkSyncedRemovesFromPending(t *testing.T) {
	q := newQueue(t)

	syncedID := uuid.NewString()
	require.NoError(t, q.Enqueue(models.Operation{ID: syncedID, Type: models.OpItemSold, ItemID: "flour", Delta: -1}))
	require.NoError(t, q.Enqueue(models.Operation{ID: uuid.NewString(), Type: models.OpItemSold, ItemID: "flour", Delta: -1}))

	require.NoError(t, q.MarkSynced([]string{syncedID}))

	batch, err := q.PendingBatch(10)
	require.NoError(t, err)
	require.Len(t, batch, 1, "synced operation should no longer be pending")
	assert.NotEqual(t, syncedID, batch[0].ID)
}

func TestPendingBatchRespectsLimit(t *testing.T) {
	q := newQueue(t)

	for i := 0; i < 5; i++ {
		require.NoError(t, q.Enqueue(models.Operation{
			ID:     uuid.NewString(),
			Type:   models.OpOrderPlaced,
			ItemID: "bread",
			Delta:  -1,
		}))
	}

	batch, err := q.PendingBatch(2)
	require.NoError(t, err)
	assert.Len(t, batch, 2, "batch should respect the limit")
}
