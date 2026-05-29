package models

import "time"

const (
	OpItemSold       = "item_sold"
	OpStockAdjusted  = "stock_adjusted"
	OpOrderPlaced    = "order_placed"
)

type Operation struct {
	ID        string    `json:"id"`
	Type      string    `json:"type"`
	ItemID    string    `json:"item_id"`
	Delta     int       `json:"delta"`
	Seq       int64     `json:"seq"`
	Timestamp time.Time `json:"timestamp"`
	BaseVersion int     `json:"base_version"`
}

type SyncRequest struct {
	TenantID   string      `json:"tenant_id"`
	Operations []Operation `json:"operations"`
}

type RejectedOperation struct {
	Operation Operation `json:"operation"`
	Reason    string    `json:"reason"`
}

type ItemState struct {
	Quantity int `json:"quantity"`
	Version  int `json:"version"`
}

type SyncResponse struct {
	Accepted    []Operation         `json:"accepted"`
	Rejected    []RejectedOperation `json:"rejected"`
	Merged      []Operation         `json:"merged"`
	ServerState map[string]ItemState `json:"server_state"`
}
