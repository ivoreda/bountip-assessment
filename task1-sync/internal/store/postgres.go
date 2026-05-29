package store

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/bountip/task1-sync/internal/models"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

type Store struct {
	pool *pgxpool.Pool
}

func New(ctx context.Context, databaseURL string) (*Store, error) {
	pool, err := pgxpool.New(ctx, databaseURL)
	if err != nil {
		return nil, err
	}
	s := &Store{pool: pool}
	if err := s.Migrate(ctx); err != nil {
		pool.Close()
		return nil, err
	}
	return s, nil
}

func (s *Store) Close() {
	s.pool.Close()
}

// Reset clears all sync state — for integration tests only.
func (s *Store) Reset(ctx context.Context) error {
	_, err := s.pool.Exec(ctx, `TRUNCATE inventory_items, idempotency_keys, sync_operations`)
	return err
}

// do indexing on inventory_items table

func (s *Store) Migrate(ctx context.Context) error {
	_, err := s.pool.Exec(ctx, `
		CREATE TABLE IF NOT EXISTS inventory_items (
			id TEXT NOT NULL,
			tenant_id TEXT NOT NULL,
			quantity INTEGER NOT NULL DEFAULT 0,
			version INTEGER NOT NULL DEFAULT 1,
			PRIMARY KEY (tenant_id, id)
		);

		CREATE TABLE IF NOT EXISTS idempotency_keys (
			key TEXT PRIMARY KEY,
			response JSONB NOT NULL,
			created_at TIMESTAMPTZ NOT NULL DEFAULT now()
		);

		CREATE TABLE IF NOT EXISTS sync_operations (
			id TEXT PRIMARY KEY,
			tenant_id TEXT NOT NULL,
			operation_type TEXT NOT NULL,
			item_id TEXT NOT NULL,
			delta INTEGER NOT NULL,
			outcome TEXT NOT NULL,
			created_at TIMESTAMPTZ NOT NULL DEFAULT now()
		);
	`)
	return err
}

func (s *Store) GetIdempotentResponse(ctx context.Context, key string) (*models.SyncResponse, bool, error) {
	var raw []byte
	err := s.pool.QueryRow(ctx, `SELECT response FROM idempotency_keys WHERE key = $1`, key).Scan(&raw)
	if err != nil {
		if err == pgx.ErrNoRows {
			return nil, false, nil
		}
		return nil, false, err
	}
	var resp models.SyncResponse
	if err := json.Unmarshal(raw, &resp); err != nil {
		return nil, false, err
	}
	return &resp, true, nil
}

func (s *Store) SaveIdempotentResponse(ctx context.Context, key string, resp *models.SyncResponse) error {
	raw, err := json.Marshal(resp)
	if err != nil {
		return err
	}
	_, err = s.pool.Exec(ctx, `
		INSERT INTO idempotency_keys (key, response) VALUES ($1, $2)
		ON CONFLICT (key) DO NOTHING
	`, key, raw)
	return err
}

func (s *Store) SeedItem(ctx context.Context, tenantID, itemID string, quantity, version int) error {
	_, err := s.pool.Exec(ctx, `
		INSERT INTO inventory_items (id, tenant_id, quantity, version)
		VALUES ($1, $2, $3, $4)
		ON CONFLICT (tenant_id, id) DO UPDATE SET quantity = EXCLUDED.quantity, version = EXCLUDED.version
	`, itemID, tenantID, quantity, version)
	return err
}

func (s *Store) GetItem(ctx context.Context, tenantID, itemID string) (quantity, version int, exists bool, err error) {
	err = s.pool.QueryRow(ctx, `
		SELECT quantity, version FROM inventory_items WHERE tenant_id = $1 AND id = $2
	`, tenantID, itemID).Scan(&quantity, &version)
	if err != nil {
		if err == pgx.ErrNoRows {
			return 0, 0, false, nil
		}
		return 0, 0, false, err
	}
	return quantity, version, true, nil
}

func (s *Store) ApplyOperation(ctx context.Context, tenantID string, op models.Operation) (accepted bool, reason string, err error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return false, "", err
	}
	defer tx.Rollback(ctx)

	var quantity, version int
	rowErr := tx.QueryRow(ctx, `
		SELECT quantity, version FROM inventory_items
		WHERE tenant_id = $1 AND id = $2 FOR UPDATE
	`, tenantID, op.ItemID).Scan(&quantity, &version)

	if rowErr != nil {
		if rowErr == pgx.ErrNoRows {
			// base_version 0 means "I believe this item does not exist yet" → create it.
			// Any other base_version expects an existing row, so it's a conflict.
			if op.BaseVersion != 0 {
				return false, "version_conflict", nil
			}
			quantity = 0
			version = 0
		} else {
			return false, "", rowErr
		}
	} else if op.BaseVersion != version {
		// Existing item: the client's base_version must match exactly. A mismatch
		// (including base_version 0 against an existing row) is a conflict, never a
		// silent overwrite.
		return false, "version_conflict", nil
	}

	newQty := quantity + op.Delta
	if newQty < 0 {
		return false, "insufficient_stock", nil
	}

	newVersion := version + 1
	if version == 0 {
		_, err = tx.Exec(ctx, `
			INSERT INTO inventory_items (id, tenant_id, quantity, version)
			VALUES ($1, $2, $3, $4)
		`, op.ItemID, tenantID, newQty, newVersion)
	} else {
		_, err = tx.Exec(ctx, `
			UPDATE inventory_items SET quantity = $1, version = $2
			WHERE tenant_id = $3 AND id = $4
		`, newQty, newVersion, tenantID, op.ItemID)
	}
	if err != nil {
		return false, "", err
	}

	_, err = tx.Exec(ctx, `
		INSERT INTO sync_operations (id, tenant_id, operation_type, item_id, delta, outcome)
		VALUES ($1, $2, $3, $4, $5, 'accepted')
		ON CONFLICT (id) DO NOTHING
	`, op.ID, tenantID, op.Type, op.ItemID, op.Delta)
	if err != nil {
		return false, "", err
	}

	if err := tx.Commit(ctx); err != nil {
		return false, "", err
	}
	return true, "", nil
}

func (s *Store) RecordRejected(ctx context.Context, tenantID string, op models.Operation, reason string) error {
	_, err := s.pool.Exec(ctx, `
		INSERT INTO sync_operations (id, tenant_id, operation_type, item_id, delta, outcome)
		VALUES ($1, $2, $3, $4, $5, $6)
		ON CONFLICT (id) DO NOTHING
	`, op.ID, tenantID, op.Type, op.ItemID, op.Delta, fmt.Sprintf("rejected:%s", reason))
	return err
}

func (s *Store) BuildServerState(ctx context.Context, tenantID string, itemIDs []string) (map[string]models.ItemState, error) {
	state := make(map[string]models.ItemState)
	for _, itemID := range itemIDs {
		qty, ver, exists, err := s.GetItem(ctx, tenantID, itemID)
		if err != nil {
			return nil, err
		}
		if exists {
			state[itemID] = models.ItemState{Quantity: qty, Version: ver}
		}
	}
	return state, nil
}

func (s *Store) OperationAlreadyApplied(ctx context.Context, opID string) (bool, error) {
	var exists bool
	err := s.pool.QueryRow(ctx, `
		SELECT EXISTS(SELECT 1 FROM sync_operations WHERE id = $1 AND outcome = 'accepted')
	`, opID).Scan(&exists)
	return exists, err
}
