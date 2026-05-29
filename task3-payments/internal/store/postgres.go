package store

import (
	"context"

	"github.com/bountip/task3-payments/internal/models"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

type Store struct {
	pool *pgxpool.Pool
}

func New(ctx context.Context, databaseURL string) (*Store, error) {
	pool, err := pgxpool.New(ctx, databaseURL)
	if err != nil {
		return nil, err
	}
	s := &Store{pool: pool}
	if err := s.Migrate(ctx); err != nil {
		pool.Close()
		return nil, err
	}
	return s, nil
}

func (s *Store) Close() {
	s.pool.Close()
}

// Reset clears payment events — for integration tests only.
func (s *Store) Reset(ctx context.Context) error {
	_, err := s.pool.Exec(ctx, `TRUNCATE payment_events`)
	return err
}

func (s *Store) Migrate(ctx context.Context) error {
	_, err := s.pool.Exec(ctx, `
		CREATE EXTENSION IF NOT EXISTS "pgcrypto";
		CREATE TABLE IF NOT EXISTS payment_events (
			id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
			order_id TEXT NOT NULL,
			idempotency_key TEXT NOT NULL,
			status TEXT NOT NULL,
			currency TEXT NOT NULL DEFAULT 'NGN',
			provider_ref TEXT,
			amount_kobo INT NOT NULL,
			failure_reason TEXT,
			created_at TIMESTAMPTZ NOT NULL DEFAULT now()
		);
		CREATE INDEX IF NOT EXISTS idx_payment_idempotency ON payment_events(idempotency_key, created_at DESC);
		CREATE INDEX IF NOT EXISTS idx_payment_order ON payment_events(order_id, created_at DESC);
	`)
	if err != nil {
		return err
	}
	// Upgrade legacy column name from earlier iterations of this assessment.
	_, _ = s.pool.Exec(ctx, `
		DO $$ BEGIN
			ALTER TABLE payment_events RENAME COLUMN amount_cents TO amount_kobo;
		EXCEPTION WHEN undefined_column THEN NULL;
		END $$;
	`)
	_, _ = s.pool.Exec(ctx, `
		ALTER TABLE payment_events ADD COLUMN IF NOT EXISTS currency TEXT NOT NULL DEFAULT 'NGN';
	`)
	return nil
}

func (s *Store) AppendEvent(ctx context.Context, event models.PaymentEvent) error {
	currency := event.Currency
	if currency == "" {
		currency = models.CurrencyNGN
	}
	_, err := s.pool.Exec(ctx, `
		INSERT INTO payment_events (order_id, idempotency_key, status, currency, provider_ref, amount_kobo, failure_reason, created_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, COALESCE($8, now()))
	`, event.OrderID, event.IdempotencyKey, event.Status, currency, event.ProviderRef, event.AmountKobo, event.FailureReason, event.CreatedAt)
	return err
}

func (s *Store) LatestTerminalByIdempotencyKey(ctx context.Context, key string) (*models.PaymentEvent, error) {
	var e models.PaymentEvent
	err := s.pool.QueryRow(ctx, `
		SELECT id::text, order_id, idempotency_key, status, currency, COALESCE(provider_ref, ''), amount_kobo, COALESCE(failure_reason, ''), created_at
		FROM payment_events
		WHERE idempotency_key = $1 AND status IN ('confirmed', 'failed', 'refunded')
		ORDER BY created_at DESC LIMIT 1
	`, key).Scan(&e.ID, &e.OrderID, &e.IdempotencyKey, &e.Status, &e.Currency, &e.ProviderRef, &e.AmountKobo, &e.FailureReason, &e.CreatedAt)
	if err == pgx.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &e, nil
}

func (s *Store) LatestByIdempotencyKey(ctx context.Context, key string) (*models.PaymentEvent, error) {
	var e models.PaymentEvent
	err := s.pool.QueryRow(ctx, `
		SELECT id::text, order_id, idempotency_key, status, currency, COALESCE(provider_ref, ''), amount_kobo, COALESCE(failure_reason, ''), created_at
		FROM payment_events WHERE idempotency_key = $1
		ORDER BY created_at DESC LIMIT 1
	`, key).Scan(&e.ID, &e.OrderID, &e.IdempotencyKey, &e.Status, &e.Currency, &e.ProviderRef, &e.AmountKobo, &e.FailureReason, &e.CreatedAt)
	if err == pgx.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &e, nil
}

func (s *Store) ListEvents(ctx context.Context) ([]models.PaymentEvent, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT id::text, order_id, idempotency_key, status, currency, COALESCE(provider_ref, ''), amount_kobo, COALESCE(failure_reason, ''), created_at
		FROM payment_events ORDER BY created_at ASC
	`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var events []models.PaymentEvent
	for rows.Next() {
		var e models.PaymentEvent
		if err := rows.Scan(&e.ID, &e.OrderID, &e.IdempotencyKey, &e.Status, &e.Currency, &e.ProviderRef, &e.AmountKobo, &e.FailureReason, &e.CreatedAt); err != nil {
			return nil, err
		}
		events = append(events, e)
	}
	return events, rows.Err()
}

func (s *Store) LatestByOrder(ctx context.Context, orderID string) (*models.PaymentEvent, error) {
	var e models.PaymentEvent
	err := s.pool.QueryRow(ctx, `
		SELECT id::text, order_id, idempotency_key, status, currency, COALESCE(provider_ref, ''), amount_kobo, COALESCE(failure_reason, ''), created_at
		FROM payment_events WHERE order_id = $1
		ORDER BY created_at DESC LIMIT 1
	`, orderID).Scan(&e.ID, &e.OrderID, &e.IdempotencyKey, &e.Status, &e.Currency, &e.ProviderRef, &e.AmountKobo, &e.FailureReason, &e.CreatedAt)
	if err == pgx.ErrNoRows {
		return nil, nil
	}
	return &e, err
}

func (s *Store) ConfirmedByOrder(ctx context.Context, orderID string) (*models.PaymentEvent, error) {
	var e models.PaymentEvent
	err := s.pool.QueryRow(ctx, `
		SELECT id::text, order_id, idempotency_key, status, currency, COALESCE(provider_ref, ''), amount_kobo, COALESCE(failure_reason, ''), created_at
		FROM payment_events WHERE order_id = $1 AND status = 'confirmed'
		ORDER BY created_at DESC LIMIT 1
	`, orderID).Scan(&e.ID, &e.OrderID, &e.IdempotencyKey, &e.Status, &e.Currency, &e.ProviderRef, &e.AmountKobo, &e.FailureReason, &e.CreatedAt)
	if err == pgx.ErrNoRows {
		return nil, nil
	}
	return &e, err
}
