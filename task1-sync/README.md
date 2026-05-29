# Task 1 — Offline-first Sync Engine

A prototype conflict-resolution sync system for offline POS clients.

## Design decisions

### Conflict strategy: optimistic concurrency + server-wins

Each inventory item carries a monotonic `version`. Clients include `base_version` (the version they read before mutating). On sync:

- If `base_version` matches the server version, the operation is applied and version increments.
- If versions differ, the operation is **rejected** with `version_conflict` and the current server state is returned.
- `base_version: 0` means "I expect this item not to exist yet" → it creates the item. If a row already exists, that is treated as a conflict (never a silent overwrite of an existing item).

**Tradeoffs:**

| Strategy | Pros | Cons |
|----------|------|------|
| Last-write-wins | Simple | Silent data loss on concurrent stock decrements |
| CRDT | Strong eventual consistency | Hard to model bounded inventory (can't go negative) |
| Server-wins (chosen) | No silent overwrites; clear client retry path | Client must reconcile rejected ops manually |

### Idempotency

`Idempotency-Key` header (batch UUID) is stored with the full sync response. Replaying the same batch returns the cached diff without re-applying mutations. Individual operations are also deduplicated by operation `id`.

### Client queue

SQLite-backed local queue assigns monotonic sequence numbers and timestamps. Pending (unsynced) operations are batched and sent to `POST /sync`.

## Run locally

```bash
# Start Postgres
docker compose up -d

# Run server (default :8081)
export DATABASE_URL="postgres://sync:sync@localhost:5433/sync?sslmode=disable"
go run ./cmd/server

# Simulated offline POS client (server must be running; seed item first — see WALKTHROUGH.md)
go run ./cmd/client
```

## Sync endpoint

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

Response includes `accepted`, `rejected`, `merged`, and `server_state`.

| Bucket | Meaning |
|--------|---------|
| `accepted` | Newly applied this sync |
| `merged` | Operation ID already integrated in a prior sync |
| `rejected` | Version conflict or insufficient stock |

## Tests

```bash
docker compose up -d
go test ./...
```

- `TestCleanSync` — batch applied, quantities updated, idempotent replay safe
- `TestConflictSync` — two clients with stale versions; second rejected, no silent overwrite
- `TestMergedSync` — same operation ID resubmitted → merged, quantity unchanged
- Queue tests (`internal/queue`) — sequence numbers are monotonic, timestamps default, `MarkSynced` removes from the pending batch, and `PendingBatch` respects its limit

> Integration tests truncate server state on setup (`store.Reset`) so re-runs are deterministic.

## Example client queue usage

```go
q, _ := queue.Open("pos-client.db")
_ = q.Enqueue(models.Operation{ID: uuid.NewString(), Type: models.OpItemSold, ItemID: "flour", Delta: -1, BaseVersion: 1})
batch, _ := q.PendingBatch(100)
// POST batch to /sync, then q.MarkSynced(acceptedIDs)
```
