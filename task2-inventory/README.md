# Task 2 — Multi-tenant Inventory API

Scoped inventory service for a restaurant chain with tenant isolation enforced at the PostgreSQL layer.

## Schema & tenant isolation

- Each **tenant** represents a location; optional `parent_account_id` links locations to a parent account.
- **Row Level Security (RLS)** on `stock_items` and `stock_movements` filters rows by `current_setting('app.tenant_id')`.
- Each request sets `app.tenant_id` via `SET LOCAL` and then `SET LOCAL ROLE app_user`. `app_user` is a `NOBYPASSRLS` role, so the policy is actually enforced — the superuser connection role (and the table owner) would otherwise bypass RLS. Tables also use `FORCE ROW LEVEL SECURITY`. Isolation therefore holds even if application code omits a `WHERE tenant_id` filter.
- Aggregate queries use a `SECURITY DEFINER` function (owned by the superuser) to sum stock across child tenants for a parent account, intentionally bypassing per-tenant RLS. The aggregate endpoint first authorizes that the calling tenant actually belongs to (or is) the parent account it queries, so a tenant can't read another account's cross-location totals via the `X-Parent-Account-ID` header.

## Index choice

```sql
CREATE INDEX idx_stock_items_tenant_low_stock
  ON stock_items (tenant_id, quantity)
  WHERE quantity <= reorder_level;
```

This **partial index** supports efficient per-tenant low-stock scans — only rows at or below reorder level are indexed. Ideal for nightly alert jobs without scanning full inventory tables.

## Run locally

```bash
docker compose up -d
export DATABASE_URL="postgres://inventory:inventory@localhost:5434/inventory?sslmode=disable"
go run ./cmd/server   # default :8082
```

## API

All tenant-scoped routes require `X-Tenant-ID`.

| Method | Path | Description |
|--------|------|-------------|
| POST | `/v1/tenants` | Create tenant (bootstrap) |
| POST | `/v1/items` | Create stock item |
| PATCH | `/v1/items/{id}` | Update name / reorder level |
| POST | `/v1/movements` | Record sale, restock, or waste |
| GET | `/v1/stock` | Current levels for tenant |
| GET | `/v1/stock/aggregate` | Aggregate by SKU across child locations |

### Structured logging

`POST /v1/movements` emits JSON logs via `slog`:

```json
{
  "level": "INFO",
  "msg": "stock_movement",
  "request_id": "abc-123",
  "tenant_id": "uuid",
  "latency_ms": 8,
  "outcome": "success",
  "status": 200
}
```

## Extending to low-stock alerts

1. **Scheduler** — cron/worker runs hourly per tenant.
2. **Query** — use the partial index: `SELECT * FROM stock_items WHERE tenant_id = $1 AND quantity <= reorder_level`.
3. **Publish** — emit `(tenant_id, item_id, sku, quantity)` events to a queue (NATS, SQS, etc.).
4. **Dedupe** — store `(tenant_id, item_id, alert_date)` to avoid duplicate notifications.
5. **Notify** — email/SMS/webhook via notification service; escalate if still low after 24h.

## Tests

```bash
docker compose up -d
go test ./...
```

- `TestTenantIsolationAndAggregate` — tenant B cannot see tenant A's stock (RLS enforced), while the parent's `SECURITY DEFINER` aggregate sums across both locations.
- `TestRecordMovement` — a sale decrements stock atomically within the tenant context.
