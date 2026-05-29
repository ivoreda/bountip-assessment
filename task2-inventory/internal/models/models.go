package models

import "time"

type Tenant struct {
	ID              string  `json:"id"`
	ParentAccountID *string `json:"parent_account_id,omitempty"`
	Name            string  `json:"name"`
}

type StockItem struct {
	ID           string    `json:"id"`
	TenantID     string    `json:"tenant_id"`
	SKU          string    `json:"sku"`
	Name         string    `json:"name"`
	Quantity     int       `json:"quantity"`
	ReorderLevel int       `json:"reorder_level"`
	UpdatedAt    time.Time `json:"updated_at"`
}

type CreateItemRequest struct {
	SKU          string `json:"sku"`
	Name         string `json:"name"`
	Quantity     int    `json:"quantity"`
	ReorderLevel int    `json:"reorder_level"`
}

type UpdateItemRequest struct {
	Name         *string `json:"name,omitempty"`
	ReorderLevel *int    `json:"reorder_level,omitempty"`
}

type MovementType string

const (
	MovementSale    MovementType = "sale"
	MovementRestock MovementType = "restock"
	MovementWaste   MovementType = "waste"
)

type RecordMovementRequest struct {
	ItemID   string       `json:"item_id"`
	Type     MovementType `json:"type"`
	Quantity int          `json:"quantity"`
}

type AggregateStockRow struct {
	SKU           string `json:"sku"`
	Name          string `json:"name"`
	TotalQuantity int64  `json:"total_quantity"`
	LocationCount int64  `json:"location_count"`
}

type ErrorResponse struct {
	Error string `json:"error"`
}
