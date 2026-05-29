# Bountip Fullstack Platform Assessment

Go + PostgreSQL implementation of the three backend tasks from the Bake Platform assessment.

## Prerequisites

- Go 1.22+
- Docker & Docker Compose

## Quick start

```bash
make task1-up task2-up task3-up
make test-all
```

## Tasks

| Directory | Description | Port |
|-----------|-------------|------|
| [task1-sync](./task1-sync) | Offline-first sync engine | 8081 |
| [task2-inventory](./task2-inventory) | Multi-tenant inventory API | 8082 |
| [task3-payments](./task3-payments) | Payment reliability layer | 8083 |

```bash
make task1-run    # sync server
make task2-run    # inventory API
make task3-run    # payments API
make task3-demo   # payment scenarios (CLI)
make task1-client # offline queue → sync demo
```

Each task has its own Postgres instance (ports 5433–5435). See the README in each directory for API details.

## Postman

Import `postman/Bountip-Assessment.postman_collection.json` and `postman/Bountip-Assessment.postman_environment.json`. Start the servers first, then run the Task 2 requests in order (create tenant → create item → movements, etc.).

## Assumptions & tradeoffs

- Each task is a separate module with its own database to keep the scope manageable.
- Task 1 uses optimistic concurrency (server-wins). Clients send `base_version`; mismatches are rejected, not merged silently.
- Task 2 uses Postgres RLS with a dedicated `app_user` role so policies are actually enforced. Tenant is passed via `X-Tenant-ID` header — production would use JWT claims.
- Task 3 uses a mock Paystack-style provider (amounts in kobo). Retries check provider state before charging again to avoid double-charges after timeouts.

## One thing I would improve given more time

Wire the three services together behind a single API gateway and add distributed tracing (OpenTelemetry) so a single order can be followed from POS sync through stock decrement to payment confirmation.
