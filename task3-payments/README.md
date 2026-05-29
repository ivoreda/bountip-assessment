# Task 3 — Payment Reliability Layer

Safe payment processing wrapper with idempotency, failure handling, audit log, and reconciliation.

## Currency — Nigerian Naira (NGN)

All monetary amounts use **kobo**, the subunit of the Naira (100 kobo = ₦1). This matches [Paystack](https://paystack.com/docs/api/) and other Nigerian payment providers.

| Field | Example | Meaning |
|-------|---------|---------|
| `amount_kobo` | `450000` | ₦4,500.00 |
| `currency` | `NGN` | Nigerian Naira (always) |
| `amount_naira` | `₦4500.00` | Human-readable display in responses |

## Features

- **Idempotent initiation** — same `Idempotency-Key` / `order_id` never double-charges. Two layers:
  - Terminal results (`confirmed` / `failed` / `refunded`) short-circuit immediately.
  - The idempotency key is passed to the provider, which is itself idempotent on that key.
- **Verify-before-recharge** — a retry after a `pending` (timeout) or `unknown` (network) attempt does **not** blindly re-charge. The service calls `provider.Verify(key)` first: if the provider confirms the charge already went through (the classic "timed out but actually succeeded" case), it records `confirmed` instead of charging again. See `TestTimeoutRetryRecoversWithoutDoubleCharge`.
- **Failure modes** with distinct outcomes:
  - Provider timeout → `pending` (retry-safe; recovered via verify)
  - Provider error (e.g. insufficient funds) → `failed` (not retry-safe)
  - Network failure → `unknown` (retry-safe; request never reached provider, so a retry is safe and stays `unknown` until reconciled)
- **Durable event log** — `initiated`, `confirmed`, `failed`, `refunded`, `pending`, `unknown` events in Postgres. Audit-log write failures are **propagated, never swallowed**, so the reconciliation source of truth can't silently drift.
- **Reconciliation** — compares internal log vs provider transactions

## Run locally

```bash
docker compose up -d
export DATABASE_URL="postgres://payments:payments@localhost:5435/payments?sslmode=disable"

# Runnable demo (all failure modes + reconciliation report)
go run ./cmd/demo

# HTTP server (optional)
PROVIDER_MODE=success go run ./cmd/server   # :8083
```

## API

```http
POST /v1/payments
Idempotency-Key: order-123
Content-Type: application/json

{ "order_id": "order-123", "amount_kobo": 450000 }
```

Response includes `currency`, `amount_kobo`, and `amount_naira` (e.g. `"₦4500.00"`).

## Tests

```bash
docker compose up -d
go test ./...
```

- `TestIdempotentPayment` — retry returns cached confirmed result, single charge in log
- `TestTimeoutProducesPending` — timeout → pending + retry_safe
- `TestTimeoutRetryRecoversWithoutDoubleCharge` — retry after a timeout verifies provider state and recovers to confirmed with exactly one charge
- `TestNetworkFailureRetryStaysUnknown` — retry after a network failure never fabricates a confirmation
- `TestProviderErrorProducesFailed` — declined charge → failed, not retry-safe, with a failure reason
- `TestNetworkFailureProducesUnknown` — network failure → unknown + retry_safe, flagged for reconciliation
- `TestReconciliationDetectsDiscrepancies` — mismatches identified
- `TestRefund` — refund after confirmed payment, idempotent replay

> Integration tests truncate the event log on setup (`store.Reset`) so re-runs are deterministic.

## Refund

```http
POST /v1/payments/{order_id}/refund
Idempotency-Key: refund-order-123
Content-Type: application/json

{ "reason": "customer_request" }
```

Appends a `refunded` event to the audit log. Requires a prior `confirmed` payment for the order.

## Mock provider modes

Set via `MockProvider.Mode` or `PROVIDER_MODE` env on server:

| Mode | Outcome |
|------|---------|
| `success` | confirmed |
| `timeout` | pending |
| `provider_error` | failed |
| `network_failure` | unknown |
