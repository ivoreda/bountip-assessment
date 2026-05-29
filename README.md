# Bountip Fullstack Platform Assessment

Technical assessment submission for the **Fullstack Software Engineer — Bake Platform** role at Bountip Technologies.

Three standalone Go + PostgreSQL tasks demonstrating distributed systems design, multi-tenant API patterns, and payment correctness.

**New to the codebase?** Start with [WALKTHROUGH.md](./WALKTHROUGH.md) — a full guide to architecture, hands-on demos, and interview Q&A.

## Prerequisites

- Go 1.22+
- Docker & Docker Compose

## Quick start

```bash
# Run all tests (starts Postgres containers first)
make task1-up task2-up task3-up
make test-all
```

## Postman

Import the API collection and local environment from [`postman/`](./postman/):

1. **Postman → Import →** `postman/Bountip-Assessment.postman_collection.json`
2. **Import environment →** `postman/Bountip-Assessment.postman_environment.json`
3. Start all three servers (`make task1-run`, `make task2-run`, `make task3-run`)
4. Run **Task 2** requests in order (Create Parent Tenant → Create Location → Create Item → …) — IDs auto-save to variables

## Tasks

| Directory | Description | Port |
|-----------|-------------|------|
| [task1-sync](./task1-sync) | Offline-first sync engine with conflict resolution | 8081 |
| [task2-inventory](./task2-inventory) | Multi-tenant inventory API with RLS | 8082 |
| [task3-payments](./task3-payments) | Payment reliability layer with reconciliation | 8083 |

### Task 1 — Offline-first sync engine

```bash
make task1-up
make task1-run
# or: cd task1-sync && go test ./...
```

See [task1-sync/README.md](./task1-sync/README.md) for conflict strategy, idempotency design, and API contract.

### Task 2 — Multi-tenant inventory API

```bash
make task2-up
make task2-run
# or: cd task2-inventory && go test ./...
```

See [task2-inventory/README.md](./task2-inventory/README.md) for schema, RLS isolation, index rationale, and low-stock alert extension.

### Task 3 — Payment reliability layer

```bash
make task3-up
make task3-demo
# or: cd task3-payments && go test ./...
```

See [task3-payments/README.md](./task3-payments/README.md) for failure modes and reconciliation.

## Assumptions & tradeoffs

- **Standalone modules** — each task is independently runnable with its own Postgres instance (ports 5433–5435) to keep scope manageable in 1–2 days.
- **Task 1 conflict strategy** — optimistic concurrency with server-wins on version mismatch. A client's `base_version` must match the server's current version exactly (a `base_version` of 0 means "I expect this item not to exist yet"); any mismatch is rejected rather than silently overwritten. Rejected ops are returned explicitly for client-side reconciliation.
- **Task 2 tenant auth** — simplified to `X-Tenant-ID` header for the assessment; production would use JWT claims mapped to tenant context.
- **Task 2 RLS** — enforced via Postgres session variables under a dedicated `NOBYPASSRLS` role; aggregate queries use a `SECURITY DEFINER` function to cross tenant boundaries, and the aggregate endpoint authorizes that the caller actually belongs to the parent account it queries.
- **Task 3 provider** — mock Paystack-style NGN payments (amounts in kobo). Confirmed/failed/refunded are terminal; pending/unknown are retry-safe. Retries verify provider-side state before re-charging (the mock provider is idempotent on the idempotency key), so a timed-out-but-actually-charged order recovers to `confirmed` rather than double-charging.

## One thing I would improve given more time

Add **OpenTelemetry tracing** across all three services with correlated `request_id` / `trace_id` propagation. The sync engine, inventory API, and payment layer would share a trace context so operators could follow an order from POS sync → stock decrement → payment confirmation in a single waterfall view, with structured logs linked to spans in a collector like Grafana Tempo or Datadog.
