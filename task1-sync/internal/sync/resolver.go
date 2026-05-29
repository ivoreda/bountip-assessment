package sync

import (
	"context"

	"github.com/bountip/task1-sync/internal/models"
	"github.com/bountip/task1-sync/internal/store"
)

// Resolver applies operations using optimistic concurrency with server-wins on version mismatch.
type Resolver struct {
	store *store.Store
}

func NewResolver(s *store.Store) *Resolver {
	return &Resolver{store: s}
}

func (r *Resolver) ProcessBatch(ctx context.Context, tenantID string, ops []models.Operation) (*models.SyncResponse, error) {
	resp := &models.SyncResponse{
		Accepted:    []models.Operation{},
		Rejected:    []models.RejectedOperation{},
		Merged:      []models.Operation{},
		ServerState: map[string]models.ItemState{},
	}

	itemIDs := uniqueItemIDs(ops)

	for _, op := range ops {
		alreadyApplied, err := r.store.OperationAlreadyApplied(ctx, op.ID)
		if err != nil {
			return nil, err
		}
		if alreadyApplied {
			// Operation was integrated in a prior sync — idempotent merge, not a new apply.
			resp.Merged = append(resp.Merged, op)
			continue
		}

		accepted, reason, err := r.store.ApplyOperation(ctx, tenantID, op)
		if err != nil {
			return nil, err
		}
		if accepted {
			resp.Accepted = append(resp.Accepted, op)
		} else {
			_ = r.store.RecordRejected(ctx, tenantID, op, reason)
			resp.Rejected = append(resp.Rejected, models.RejectedOperation{
				Operation: op,
				Reason:    reason,
			})
		}
	}

	state, err := r.store.BuildServerState(ctx, tenantID, itemIDs)
	if err != nil {
		return nil, err
	}
	resp.ServerState = state
	return resp, nil
}

func uniqueItemIDs(ops []models.Operation) []string {
	seen := make(map[string]struct{})
	var ids []string
	for _, op := range ops {
		if _, ok := seen[op.ItemID]; !ok {
			seen[op.ItemID] = struct{}{}
			ids = append(ids, op.ItemID)
		}
	}
	return ids
}
