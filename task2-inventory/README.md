# Task 2 — Multi-tenant Inventory API

Inventory service for a restaurant chain. Each location is a tenant; parent accounts can query aggregate stock.

## Schema & tenant isolation

- `tenants` table with optional `parent_account_id` for location hierarchy.
- RLS on `stock_items` and `stock_movements`, filtered by `current_setting('app.tenant_id')`.
- Per-request queries run as `app_user` (a non-superuser role) via `SET LOCAL ROLE`, since the default Postgres connection role bypasses RLS.
- Cross-location aggregates use a `SECURITY DEFINER` function. The aggregate endpoint checks the caller belongs to the parent account being queried.

## Index

```sql
CREATE INDEX idx_stock_items_tenant_low_stock
  ON stock_items (tenant_id, quantity)
  WHERE quantity <= reorder_level;
```

Partial index for low-stock queries — only indexes rows at or below reorder level.

## Run locally

```bash
docker compose up -d
export DATABASE_URL="postgres://inventory:inventory@localhost:5434/inventory?sslmode=disable"
go run ./cmd/server   # :8082
```

## API

All tenant routes need `X-Tenant-ID`.

| Method | Path | Description |
|--------|------|-------------|
| POST | `/v1/tenants` | Create tenant |
| POST | `/v1/items` | Create stock item |
| PATCH | `/v1/items/{id}` | Update name / reorder level |
| POST | `/v1/movements` | Record sale, restock, or waste |
| GET | `/v1/stock` | Current levels |
| GET | `/v1/stock/aggregate` | Aggregate by SKU across locations |

`POST /v1/movements` logs structured JSON via `slog` (request_id, tenant_id, latency_ms, outcome).

## Low-stock alerts (extension)

Run a scheduled job per tenant querying `WHERE quantity <= reorder_level` (hits the partial index), publish events to a queue, dedupe by `(tenant_id, item_id, date)`, and notify via email/SMS/webhook.

## Tests

```bash
docker compose up -d
go test ./...
```
