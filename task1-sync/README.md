# Task 1 — Offline-first Sync Engine

Conflict-resolution sync for offline POS clients.

## Conflict strategy

Optimistic concurrency with server-wins. Each item has a `version`; clients send `base_version` from their last read. If it matches, the op is applied. If not, it's rejected with `version_conflict` and the current server state is returned.

`base_version: 0` is only valid when creating a new item. If the item already exists, that's a conflict.

Other strategies considered: last-write-wins (silent data loss on concurrent decrements), CRDTs (hard to keep inventory from going negative). Server-wins was the safest fit here.

## Idempotency

- Batch level: `Idempotency-Key` header caches the full response.
- Operation level: duplicate operation IDs are reported as `merged`, not re-applied.

## Run locally

```bash
docker compose up -d
export DATABASE_URL="postgres://sync:sync@localhost:5433/sync?sslmode=disable"
go run ./cmd/server   # :8081
go run ./cmd/client   # enqueue offline ops, then sync
```

## API

```http
POST /sync
Idempotency-Key: <batch-uuid>
Content-Type: application/json

{
  "tenant_id": "location-1",
  "operations": [{
    "id": "op-uuid",
    "type": "stock_adjusted",
    "item_id": "flour",
    "delta": -3,
    "seq": 1,
    "timestamp": "2026-05-28T10:00:00Z",
    "base_version": 1
  }]
}
```

Response: `accepted`, `rejected`, `merged`, `server_state`.

## Tests

```bash
docker compose up -d
go test ./...
```
