# Task 3 — Payment Reliability Layer

Idempotent payment processing with failure handling, audit log, and reconciliation.

## Currency

Amounts are in kobo (100 kobo = ₦1), matching Paystack conventions. Responses include `currency`, `amount_kobo`, and `amount_naira`.

## Behaviour

- **Idempotency**: same `Idempotency-Key` won't charge twice. Terminal states (`confirmed`/`failed`/`refunded`) short-circuit; the key is also passed to the provider.
- **Retries**: after a timeout or network failure, the service calls `provider.Verify(key)` before charging again.
- **Failure modes**:
  - Timeout → `pending` (retry-safe)
  - Provider error → `failed`
  - Network failure → `unknown` (retry-safe, needs reconciliation)
- **Event log**: append-only `payment_events` table (initiated, confirmed, failed, pending, unknown, refunded).
- **Reconciliation**: compares internal log against provider transactions.

## Run locally

```bash
docker compose up -d
export DATABASE_URL="postgres://payments:payments@localhost:5435/payments?sslmode=disable"

go run ./cmd/demo     # all failure modes + reconciliation
go run ./cmd/server   # :8083
```

## API

```http
POST /v1/payments
Idempotency-Key: order-123
Content-Type: application/json

{ "order_id": "order-123", "amount_kobo": 450000 }
```

```http
POST /v1/payments/{order_id}/refund
Idempotency-Key: refund-order-123

{ "reason": "customer_request" }
```

## Mock provider modes

Set via `PROVIDER_MODE` env on the server: `success`, `timeout`, `provider_error`, `network_failure`.

## Tests

```bash
docker compose up -d
go test ./...
```
