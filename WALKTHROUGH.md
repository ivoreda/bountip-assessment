# Bountip Assessment — Full Walkthrough

Use this guide to understand the codebase, run each task hands-on, and answer interview questions about design decisions.

---

## 1. Big picture

This repo implements **three independent backend prototypes** for the Bake Platform assessment. They are **not wired together in code** — each has its own Postgres database and HTTP server — but in a **real production system** they would connect like this:

```mermaid
flowchart TB
    subgraph pos [POS / Desktop Client]
        LocalQueue[SQLite offline queue]
    end

    subgraph task1 [Task 1 — Sync Engine :8081]
        SyncAPI[POST /sync]
        SyncDB[(Postgres inventory state)]
    end

    subgraph task2 [Task 2 — Inventory API :8082]
        InvAPI[REST /v1/*]
        InvDB[(Postgres + RLS)]
    end

    subgraph task3 [Task 3 — Payments :8083]
        PayAPI[POST /v1/payments]
        PayDB[(Payment event log)]
        MockPSP[Mock Paystack]
    end

    LocalQueue -->|"batch + Idempotency-Key"| SyncAPI
    SyncAPI --> SyncDB

    InvAPI --> InvDB

    PayAPI --> MockPSP
    PayAPI --> PayDB

    SyncDB -.->|"conceptually same domain"| InvDB
    InvDB -.->|"sale triggers payment"| PayAPI
```

**Key idea:** Task 1 handles **offline → online sync** with conflict resolution. Task 2 is the **authoritative multi-tenant inventory service**. Task 3 ensures **payments are safe and auditable**. In production, a sale at the POS would: (1) queue locally, (2) sync stock changes, (3) call the payment layer — all with idempotency at each step.

---

## 2. Repository map

```
bountip-assessment/
├── WALKTHROUGH.md          ← you are here
├── README.md               ← submission summary
├── Makefile                ← make task1-run, task1-client, etc.
├── postman/                ← importable API collection
│
├── task1-sync/             ← Offline sync (port 8081, Postgres 5433)
│   ├── cmd/server/         ← HTTP sync server
│   ├── cmd/client/         ← Simulated offline POS client
│   └── internal/
│       ├── queue/          ← SQLite local queue
│       ├── sync/           ← Handler + conflict resolver
│       ├── store/          ← Postgres server state
│       └── models/
│
├── task2-inventory/        ← Multi-tenant API (port 8082, Postgres 5434)
│   ├── cmd/server/
│   └── internal/
│       ├── handler/        ← REST handlers
│       ├── middleware/     ← Tenant context + structured logging
│       ├── store/          ← Postgres + RLS
│       └── models/
│
└── task3-payments/         ← Payment layer (port 8083, Postgres 5435)
    ├── cmd/server/         ← HTTP payment API
    ├── cmd/demo/           ← CLI demo of all failure modes
    └── internal/
        ├── payment/        ← Orchestration (initiate + refund)
        ├── provider/       ← Mock Paystack
        ├── reconciliation/ ← Compare internal vs provider logs
        └── store/
```

---

## 3. Task 1 — Offline-first sync engine

### What problem it solves

A restaurant POS loses internet. Staff keep selling items. When connectivity returns, queued mutations must sync to the server **without losing data** or **silently overwriting** another client's changes.

### Core files

| File | Role |
|------|------|
| `internal/queue/queue.go` | SQLite queue on the "client" — assigns `seq` numbers, tracks `synced` flag |
| `internal/sync/handler.go` | `POST /sync` — idempotency check, delegates to resolver |
| `internal/sync/resolver.go` | Applies each operation; classifies as accepted / rejected / merged |
| `internal/store/postgres.go` | Server truth: `inventory_items` (quantity + version), idempotency cache, audit log |

### Request flow (step by step)

1. **Offline:** POS calls `queue.Enqueue(op)` → stored in SQLite with monotonic `seq`.
2. **Online:** Client reads `PendingBatch()`, POSTs to `/sync` with `Idempotency-Key`.
3. **Handler** checks if that batch key was seen before → return cached JSON if yes.
4. **Resolver** loops each operation:
   - Already applied (same op `id`)? → **`merged`** (idempotent at operation level)
   - Version matches? → apply delta, increment version → **`accepted`**
   - Version stale? → **`rejected`** with `version_conflict`
   - Would go negative? → **`rejected`** with `insufficient_stock`
5. Response includes `server_state` so the client can update its local cache.

### Conflict strategy: server-wins (optimistic concurrency)

Each item has a `version`. The client sends `base_version` (what it read before editing).

- **Match** → apply change, bump version.
- **Mismatch** → reject; client must fetch fresh state and reconcile manually.

**Why not last-write-wins?** Two clients both decrement stock from the same version — LWW would lose a sale.

**Why not CRDT?** Inventory can't go negative; CRDTs merge well for counters but not bounded stock.

**Why not merge conflicts?** For stock, "merge" often means silent data loss. Explicit rejection is safer.

### Idempotency (two levels)

| Level | Mechanism | Purpose |
|-------|-----------|---------|
| Batch | `Idempotency-Key` header → cached full response in Postgres | Safe HTTP retry of entire batch |
| Operation | Unique op `id` in `sync_operations` table | Same op in a new batch → `merged`, not double-applied |

### Hands-on: run Task 1

```bash
# Terminal 1 — database + server
make task1-up
make task1-run

# Terminal 2 — seed server state (via curl or test helper)
# Create item "flour" with quantity 20, version 1 using sync:
curl -X POST http://localhost:8081/sync \
  -H "Content-Type: application/json" \
  -H "Idempotency-Key: seed-batch-1" \
  -d '{
    "tenant_id": "location-1",
    "operations": [{
      "id": "seed-op-1",
      "type": "stock_adjusted",
      "item_id": "flour",
      "delta": 20,
      "seq": 1,
      "timestamp": "2026-05-28T10:00:00Z",
      "base_version": 0
    }]
  }'

# Terminal 3 — simulated offline client
make task1-client
# Uses pos-client.db, queues 2 ops, syncs, marks accepted+merged as synced
```

### Tests to know

- `TestCleanSync` — happy path + batch idempotency replay
- `TestConflictSync` — client B wins, client A gets `version_conflict`
- `TestMergedSync` — same op ID resubmitted → `merged`, quantity unchanged

---

## 4. Task 2 — Multi-tenant inventory API

### What problem it solves

A restaurant **chain** has many **locations** (tenants). Each location manages its own stock. HQ (parent account) needs **aggregate** views across locations. Tenants must never see each other's data.

### Core files

| File | Role |
|------|------|
| `internal/store/migrations/001_init.up.sql` | Schema, RLS policies, partial index, aggregate function |
| `internal/middleware/tenant.go` | Reads `X-Tenant-ID`, stores in Go context |
| `internal/store/postgres.go` | `WithTenant()` sets `app.tenant_id` in Postgres session |
| `internal/handler/handler.go` | REST endpoints |
| `internal/middleware/logging.go` | Structured JSON logs on movements |

### Tenant isolation (data layer, not just app layer)

```sql
ALTER TABLE stock_items ENABLE ROW LEVEL SECURITY;
CREATE POLICY stock_items_tenant_isolation ON stock_items
  USING (tenant_id = current_setting('app.tenant_id', true)::uuid);
```

Every tenant-scoped query runs inside a transaction that executes:

```sql
SELECT set_config('app.tenant_id', $tenant_id, true);
```

Even if a developer forgets `WHERE tenant_id = ?` in a query, **Postgres blocks cross-tenant reads**.

Aggregate queries use a `SECURITY DEFINER` function `aggregate_stock_by_sku(parent)` to sum across child tenants — only callable with an explicit parent ID.

### API endpoints

| Method | Path | Header | Purpose |
|--------|------|--------|---------|
| POST | `/v1/tenants` | — | Bootstrap tenant |
| POST | `/v1/items` | `X-Tenant-ID` | Create stock item |
| PATCH | `/v1/items/{id}` | `X-Tenant-ID` | Update name / reorder level |
| POST | `/v1/movements` | `X-Tenant-ID` | sale / restock / waste |
| GET | `/v1/stock` | `X-Tenant-ID` | List items for location |
| GET | `/v1/stock/aggregate` | `X-Tenant-ID`, optional `X-Parent-Account-ID` | Sum by SKU |

### Partial index (low-stock scans)

```sql
CREATE INDEX idx_stock_items_tenant_low_stock
  ON stock_items (tenant_id, quantity)
  WHERE quantity <= reorder_level;
```

Only rows at or below reorder level are indexed → fast nightly alert job without full table scan.

### Hands-on: run Task 2

```bash
make task2-up
make task2-run

# 1. Create parent
curl -X POST http://localhost:8082/v1/tenants \
  -H "Content-Type: application/json" \
  -d '{"name": "HQ"}'
# Save returned "id" as PARENT_ID

# 2. Create location
curl -X POST http://localhost:8082/v1/tenants \
  -H "Content-Type: application/json" \
  -d "{\"name\": \"Lagos\", \"parent_account_id\": \"$PARENT_ID\"}"
# Save returned "id" as TENANT_ID

# 3. Create item
curl -X POST http://localhost:8082/v1/items \
  -H "Content-Type: application/json" \
  -H "X-Tenant-ID: $TENANT_ID" \
  -d '{"sku": "FLOUR-1KG", "name": "Flour", "quantity": 20, "reorder_level": 5}'

# 4. Record sale (watch server logs for JSON structured output)
curl -X POST http://localhost:8082/v1/movements \
  -H "Content-Type: application/json" \
  -H "X-Tenant-ID: $TENANT_ID" \
  -d '{"item_id": "<ITEM_ID>", "type": "sale", "quantity": 3}'
```

Or use the Postman collection — it auto-saves IDs between requests.

---

## 5. Task 3 — Payment reliability layer

### What problem it solves

Payment APIs fail (timeout, network, declined card). Retries can **double-charge**. Finance needs an **audit trail** and **reconciliation** against the provider (Paystack).

### Currency — Nigerian Naira (NGN)

All amounts are stored and transmitted in **kobo** (100 kobo = ₦1 Naira), matching Paystack's API convention. API responses also include `currency: "NGN"` and a formatted `amount_naira` field (e.g. `"₦4500.00"`).

### Core files

| File | Role |
|------|------|
| `internal/payment/service.go` | `Initiate()` and `Refund()` orchestration |
| `internal/provider/mock.go` | Simulates success, timeout, provider error, network failure |
| `internal/store/postgres.go` | Append-only `payment_events` log |
| `internal/reconciliation/reconcile.go` | Diff internal log vs provider export |
| `cmd/demo/main.go` | Runs all scenarios + prints reconciliation report |

### Payment state machine

```mermaid
stateDiagram-v2
    [*] --> initiated: Initiate()
    initiated --> confirmed: provider success
    initiated --> failed: provider error / declined
    initiated --> pending: timeout
    initiated --> unknown: network failure
    confirmed --> refunded: Refund()
    pending --> confirmed: safe retry with same key
    unknown --> confirmed: safe retry + reconciliation
```

### Failure modes (distinct outcomes)

| Mock mode | Result status | `retry_safe` | Meaning |
|-----------|---------------|--------------|---------|
| `success` | `confirmed` | false | Charge succeeded |
| `timeout` | `pending` | true | Unknown if charged — retry with same idempotency key |
| `provider_error` | `failed` | false | Declined — do not blindly retry |
| `network_failure` | `unknown` | true | No response — retry + reconcile |

### Idempotency

Before calling the provider, the service checks for a **terminal** event (`confirmed`, `failed`, `refunded`) with the same idempotency key. If found, returns cached result — **no second provider call**.

### Event log (source of truth)

Every state transition is appended to `payment_events`:

```
initiated → confirmed   (happy path)
initiated → pending     (timeout)
initiated → failed      (declined)
initiated → unknown     (network)
confirmed → refunded    (refund)
```

Finance reconciles by comparing this log to Paystack's daily export via `Reconcile()`.

### Reconciliation discrepancies detected

- Provider shows success, internal shows pending/failed
- Internal confirmed, provider has no record
- Amount mismatch
- Provider record with no internal record ("ghost" charge)

### Hands-on: run Task 3

```bash
make task3-up

# CLI demo (recommended first) — all failure modes + refund + reconciliation
make task3-demo

# HTTP server
make task3-run

# Pay
curl -X POST http://localhost:8083/v1/payments \
  -H "Content-Type: application/json" \
  -H "Idempotency-Key: order-001" \
  -d '{"order_id": "order-001", "amount_kobo": 450000}'

# Refund (must be confirmed first)
curl -X POST http://localhost:8083/v1/payments/order-001/refund \
  -H "Content-Type: application/json" \
  -H "Idempotency-Key: refund-order-001" \
  -d '{"reason": "customer_request"}'

# Test timeout mode — restart server with:
PROVIDER_MODE=timeout make task3-run
```

---

## 6. How the tasks connect (conceptual production flow)

Imagine a single sale at a Lagos POS:

1. **Offline (Task 1 client)**  
   Cashier sells 2 loaves → `queue.Enqueue({ type: item_sold, item_id: flour, delta: -2 })`

2. **Sync (Task 1 server)**  
   On reconnect → `POST /sync` → stock decremented with version check

3. **Inventory service (Task 2)**  
   In production, sync would write through the inventory API instead of a separate sync store. `POST /v1/movements { type: sale }` atomically updates quantity + audit trail.

4. **Payment (Task 3)**  
   Order total calculated → `POST /v1/payments` with idempotency key = order ID. If timeout → status `pending`, retry safely. Nightly job runs `Reconcile()` against Paystack export.

5. **Observability (Task 2 pattern)**  
   Structured logs on movements (`request_id`, `tenant_id`, `latency_ms`, `outcome`) feed Datadog/Grafana.

---

## 7. Interview Q&A cheat sheet

### General

**Q: Why three separate modules instead of one monolith?**  
A: Assessment scope and time-boxing. Each task demonstrates a distinct skill (distributed sync, multi-tenancy, payments). Production would be separate microservices or bounded contexts in one repo.

**Q: Why Go + Postgres?**  
A: Matches the JD stack; Postgres gives RLS for tenant isolation, ACID for payments, and JSONB for idempotency caches.

---

### Task 1

**Q: Why server-wins instead of last-write-wins?**  
A: LWW silently drops concurrent stock decrements. Server-wins surfaces conflicts so the client can reconcile.

**Q: What's the difference between accepted and merged?**  
A: `accepted` = newly applied this sync. `merged` = operation ID was already integrated in a prior sync (operation-level idempotency).

**Q: How does batch idempotency work?**  
A: `Idempotency-Key` maps to a cached JSON response in Postgres. Replay returns the exact same diff without re-processing.

**Q: What would you add for production?**  
A: Vector clocks or per-device sequence streams, dead-letter queue for rejected ops, WebSocket push of server state, compression for large batches.

---

### Task 2

**Q: Why RLS instead of just filtering in Go?**  
A: Defense in depth — a bug or SQL injection can't leak cross-tenant data. Isolation is enforced by the database.

**Q: Why a partial index?**  
A: Low-stock alerts only care about `quantity <= reorder_level`. Partial index keeps it small and fast for the alert cron job.

**Q: How would you add low-stock alerts?**  
A: Scheduled worker queries the partial index per tenant, publishes to a queue (SQS/NATS), dedupes with `(tenant_id, item_id, alert_date)`, sends notifications.

**Q: How is auth handled?**  
A: Simplified to `X-Tenant-ID` for the assessment. Production: JWT with tenant claim, mapped to Postgres session variable in middleware.

---

### Task 3

**Q: How do you prevent double-charging?**  
A: Idempotency key checked before provider call. Terminal states (confirmed/failed/refunded) are cached and returned on retry.

**Q: Why `pending` vs `unknown`?**  
A: Both are retry-safe. `pending` = explicit timeout (we sent the request). `unknown` = network failed before response (may not have reached provider). Both require reconciliation but semantics differ for ops.

**Q: What is the event log for?**  
A: Append-only audit trail — source of truth for finance. Reconciliation compares it to provider exports to find discrepancies.

**Q: Why mock provider instead of Paystack?**  
A: Assessment requires no live API keys. Mock injects deterministic failures for testing.

---

## 8. Recommended study order (30–45 min)

1. Read root `README.md` (5 min)
2. Run `make task1-up && make task1-run`, then `make task1-client` (10 min)
3. Read `task1-sync/internal/sync/resolver.go` while re-running client (5 min)
4. Import Postman, run Task 2 flow end-to-end (10 min)
5. Run `make task3-demo`, read output, skim `payment/service.go` (10 min)
6. Run `make test-all` and read test names as documentation (5 min)

---

## 9. Quick command reference

```bash
make task1-up task2-up task3-up    # start all databases
make task1-run                   # sync server :8081
make task1-client                  # offline POS demo
make task2-run                   # inventory API :8082
make task3-run                   # payments API :8083
make task3-demo                  # payment CLI demo
make test-all                    # run all tests
```

---

## 10. Files worth reading before an interview

| Priority | File | Why |
|----------|------|-----|
| 1 | `task1-sync/internal/sync/resolver.go` | Conflict resolution logic |
| 2 | `task2-inventory/internal/store/migrations/001_init.up.sql` | RLS + index design |
| 3 | `task3-payments/internal/payment/service.go` | Payment orchestration + refund |
| 4 | `task3-payments/internal/reconciliation/reconcile.go` | Reconciliation rules |
| 5 | `task1-sync/cmd/client/main.go` | End-to-end offline → online story |
| 6 | `task2-inventory/internal/middleware/logging.go` | Observability pattern |

Good luck — you should be able to explain **what** each task does, **why** each design choice was made, and **how** they'd connect in production.
