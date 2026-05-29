package store

import (
	"context"
	"embed"
	"fmt"

	"github.com/bountip/task2-inventory/internal/models"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

//go:embed migrations/*.sql
var migrationFS embed.FS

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

func (s *Store) Migrate(ctx context.Context) error {
	sql, err := migrationFS.ReadFile("migrations/001_init.up.sql")
	if err != nil {
		return err
	}
	_, err = s.pool.Exec(ctx, string(sql))
	return err
}

func (s *Store) WithTenant(ctx context.Context, tenantID string, fn func(pgx.Tx) error) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)

	if _, err := tx.Exec(ctx, `SELECT set_config('app.tenant_id', $1, true)`, tenantID); err != nil {
		return err
	}
	// Drop to a NOBYPASSRLS role so the tenant isolation policies are enforced.
	// The superuser connection role would otherwise bypass RLS entirely.
	if _, err := tx.Exec(ctx, `SET LOCAL ROLE app_user`); err != nil {
		return err
	}
	if err := fn(tx); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

// Reset clears all tenant data — for integration tests only.
func (s *Store) Reset(ctx context.Context) error {
	_, err := s.pool.Exec(ctx, `TRUNCATE stock_movements, stock_items, tenants CASCADE`)
	return err
}

func (s *Store) CreateTenant(ctx context.Context, name string, parentID *string) (models.Tenant, error) {
	var t models.Tenant
	err := s.pool.QueryRow(ctx, `
		INSERT INTO tenants (name, parent_account_id)
		VALUES ($1, $2)
		RETURNING id, parent_account_id, name
	`, name, parentID).Scan(&t.ID, &t.ParentAccountID, &t.Name)
	return t, err
}

func (s *Store) CreateItem(ctx context.Context, tenantID string, req models.CreateItemRequest) (models.StockItem, error) {
	var item models.StockItem
	err := s.WithTenant(ctx, tenantID, func(tx pgx.Tx) error {
		return tx.QueryRow(ctx, `
			INSERT INTO stock_items (tenant_id, sku, name, quantity, reorder_level)
			VALUES ($1, $2, $3, $4, $5)
			RETURNING id, tenant_id, sku, name, quantity, reorder_level, updated_at
		`, tenantID, req.SKU, req.Name, req.Quantity, req.ReorderLevel).Scan(
			&item.ID, &item.TenantID, &item.SKU, &item.Name, &item.Quantity, &item.ReorderLevel, &item.UpdatedAt,
		)
	})
	return item, err
}

func (s *Store) UpdateItem(ctx context.Context, tenantID, itemID string, req models.UpdateItemRequest) (models.StockItem, error) {
	var item models.StockItem
	err := s.WithTenant(ctx, tenantID, func(tx pgx.Tx) error {
		if req.Name != nil {
			if _, err := tx.Exec(ctx, `UPDATE stock_items SET name = $1, updated_at = now() WHERE id = $2`, *req.Name, itemID); err != nil {
				return err
			}
		}
		if req.ReorderLevel != nil {
			if _, err := tx.Exec(ctx, `UPDATE stock_items SET reorder_level = $1, updated_at = now() WHERE id = $2`, *req.ReorderLevel, itemID); err != nil {
				return err
			}
		}
		return tx.QueryRow(ctx, `
			SELECT id, tenant_id, sku, name, quantity, reorder_level, updated_at
			FROM stock_items WHERE id = $1
		`, itemID).Scan(&item.ID, &item.TenantID, &item.SKU, &item.Name, &item.Quantity, &item.ReorderLevel, &item.UpdatedAt)
	})
	if err == pgx.ErrNoRows {
		return item, fmt.Errorf("item not found")
	}
	return item, err
}

func (s *Store) RecordMovement(ctx context.Context, tenantID string, req models.RecordMovementRequest) (models.StockItem, error) {
	var item models.StockItem
	delta := req.Quantity
	if req.Type == models.MovementSale || req.Type == models.MovementWaste {
		delta = -req.Quantity
	}

	err := s.WithTenant(ctx, tenantID, func(tx pgx.Tx) error {
		if err := tx.QueryRow(ctx, `
			SELECT quantity FROM stock_items WHERE id = $1 FOR UPDATE
		`, req.ItemID).Scan(&item.Quantity); err != nil {
			return err
		}

		newQty := item.Quantity + delta
		if newQty < 0 {
			return fmt.Errorf("insufficient stock")
		}

		if _, err := tx.Exec(ctx, `
			INSERT INTO stock_movements (tenant_id, item_id, type, quantity)
			VALUES ($1, $2, $3, $4)
		`, tenantID, req.ItemID, req.Type, req.Quantity); err != nil {
			return err
		}

		return tx.QueryRow(ctx, `
			UPDATE stock_items SET quantity = $1, updated_at = now()
			WHERE id = $2
			RETURNING id, tenant_id, sku, name, quantity, reorder_level, updated_at
		`, newQty, req.ItemID).Scan(&item.ID, &item.TenantID, &item.SKU, &item.Name, &item.Quantity, &item.ReorderLevel, &item.UpdatedAt)
	})
	return item, err
}

func (s *Store) ListStock(ctx context.Context, tenantID string) ([]models.StockItem, error) {
	var items []models.StockItem
	err := s.WithTenant(ctx, tenantID, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `
			SELECT id, tenant_id, sku, name, quantity, reorder_level, updated_at
			FROM stock_items ORDER BY sku
		`)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var item models.StockItem
			if err := rows.Scan(&item.ID, &item.TenantID, &item.SKU, &item.Name, &item.Quantity, &item.ReorderLevel, &item.UpdatedAt); err != nil {
				return err
			}
			items = append(items, item)
		}
		return rows.Err()
	})
	return items, err
}

// TenantInParentAccount reports whether tenantID is the parent account itself or
// one of its child locations. Used to authorize cross-location aggregate queries.
func (s *Store) TenantInParentAccount(ctx context.Context, tenantID, parentID string) (bool, error) {
	var ok bool
	err := s.pool.QueryRow(ctx, `
		SELECT EXISTS(
			SELECT 1 FROM tenants
			WHERE id = $1 AND (id = $2 OR parent_account_id = $2)
		)
	`, tenantID, parentID).Scan(&ok)
	return ok, err
}

func (s *Store) AggregateStock(ctx context.Context, parentAccountID string) ([]models.AggregateStockRow, error) {
	rows, err := s.pool.Query(ctx, `SELECT sku, name, total_quantity, location_count FROM aggregate_stock_by_sku($1)`, parentAccountID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var result []models.AggregateStockRow
	for rows.Next() {
		var row models.AggregateStockRow
		if err := rows.Scan(&row.SKU, &row.Name, &row.TotalQuantity, &row.LocationCount); err != nil {
			return nil, err
		}
		result = append(result, row)
	}
	return result, rows.Err()
}
