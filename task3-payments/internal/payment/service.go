package payment

import (
	"context"
	"fmt"
	"time"

	"github.com/bountip/task3-payments/internal/models"
	"github.com/bountip/task3-payments/internal/provider"
	"github.com/bountip/task3-payments/internal/store"
	"github.com/google/uuid"
)

type Service struct {
	store    *store.Store
	provider provider.Provider
	timeout  time.Duration
}

func New(st *store.Store, p provider.Provider) *Service {
	return &Service{store: st, provider: p, timeout: 2 * time.Second}
}

func (s *Service) Initiate(ctx context.Context, req models.InitiateRequest) (*models.PaymentResult, error) {
	key := req.IdempotencyKey
	if key == "" {
		key = req.OrderID
	}
	if key == "" {
		return nil, fmt.Errorf("idempotency key or order_id required")
	}
	if req.AmountKobo <= 0 {
		return nil, fmt.Errorf("amount_kobo must be positive")
	}

	// A terminal result is already recorded for this key → return it, never re-charge.
	existing, err := s.store.LatestTerminalByIdempotencyKey(ctx, key)
	if err != nil {
		return nil, err
	}
	if existing != nil {
		return eventToResult(existing), nil
	}

	// A prior non-terminal attempt (pending/unknown) may have actually reached the
	// provider. Verify the provider-side status before charging again so that a
	// retry after a timeout or network failure cannot double-charge the order.
	prior, err := s.store.LatestByIdempotencyKey(ctx, key)
	if err != nil {
		return nil, err
	}
	if prior != nil {
		if v, verr := s.provider.Verify(ctx, key); verr == nil && v != nil && v.Status == "success" {
			if err := s.store.AppendEvent(ctx, newEvent(req.OrderID, key, models.StatusConfirmed, req.AmountKobo, v.Reference, "")); err != nil {
				return nil, err
			}
			return buildResult(req.OrderID, key, models.StatusConfirmed, req.AmountKobo, v.Reference, "", false), nil
		}
	}

	if err := s.store.AppendEvent(ctx, newEvent(req.OrderID, key, models.StatusInitiated, req.AmountKobo, "", "")); err != nil {
		return nil, err
	}

	chargeCtx, cancel := context.WithTimeout(ctx, s.timeout)
	defer cancel()

	resp, err := s.provider.Charge(chargeCtx, provider.ChargeRequest{
		OrderID:        req.OrderID,
		AmountKobo:     req.AmountKobo,
		IdempotencyKey: key,
	})

	if err != nil {
		return s.handleFailure(ctx, req, key, err)
	}

	if resp.Status == "failed" {
		if err := s.store.AppendEvent(ctx, newEvent(req.OrderID, key, models.StatusFailed, req.AmountKobo, "", resp.Message)); err != nil {
			return nil, err
		}
		return buildResult(req.OrderID, key, models.StatusFailed, req.AmountKobo, "", resp.Message, false), nil
	}

	if err := s.store.AppendEvent(ctx, newEvent(req.OrderID, key, models.StatusConfirmed, req.AmountKobo, resp.Reference, "")); err != nil {
		return nil, err
	}

	return buildResult(req.OrderID, key, models.StatusConfirmed, req.AmountKobo, resp.Reference, "", false), nil
}

func (s *Service) handleFailure(ctx context.Context, req models.InitiateRequest, key string, err error) (*models.PaymentResult, error) {
	switch {
	case provider.IsTimeout(err):
		if aerr := s.store.AppendEvent(ctx, newEvent(req.OrderID, key, models.StatusPending, req.AmountKobo, "", "provider_timeout")); aerr != nil {
			return nil, aerr
		}
		return buildResult(req.OrderID, key, models.StatusPending, req.AmountKobo, "", "provider_timeout", true), nil
	case provider.IsNetwork(err):
		if aerr := s.store.AppendEvent(ctx, newEvent(req.OrderID, key, models.StatusUnknown, req.AmountKobo, "", "network_failure")); aerr != nil {
			return nil, aerr
		}
		return buildResult(req.OrderID, key, models.StatusUnknown, req.AmountKobo, "", "network_failure", true), nil
	case provider.IsProviderError(err):
		if aerr := s.store.AppendEvent(ctx, newEvent(req.OrderID, key, models.StatusFailed, req.AmountKobo, "", err.Error())); aerr != nil {
			return nil, aerr
		}
		return buildResult(req.OrderID, key, models.StatusFailed, req.AmountKobo, "", err.Error(), false), nil
	default:
		return nil, err
	}
}

func (s *Service) Refund(ctx context.Context, req models.RefundRequest) (*models.PaymentResult, error) {
	if req.OrderID == "" {
		return nil, fmt.Errorf("order_id required")
	}

	key := req.IdempotencyKey
	if key == "" {
		key = "refund-" + req.OrderID
	}

	if existing, err := s.store.LatestTerminalByIdempotencyKey(ctx, key); err != nil {
		return nil, err
	} else if existing != nil && existing.Status == models.StatusRefunded {
		return eventToResult(existing), nil
	}

	latest, err := s.store.LatestByOrder(ctx, req.OrderID)
	if err != nil {
		return nil, err
	}
	if latest != nil && latest.Status == models.StatusRefunded {
		return eventToResult(latest), nil
	}

	confirmed, err := s.store.ConfirmedByOrder(ctx, req.OrderID)
	if err != nil {
		return nil, err
	}
	if confirmed == nil {
		return nil, fmt.Errorf("no confirmed payment for order %s", req.OrderID)
	}

	reason := req.Reason
	if reason == "" {
		reason = "customer_request"
	}

	if err := s.store.AppendEvent(ctx, newEvent(req.OrderID, key, models.StatusRefunded, confirmed.AmountKobo, confirmed.ProviderRef, reason)); err != nil {
		return nil, err
	}

	return buildResult(req.OrderID, key, models.StatusRefunded, confirmed.AmountKobo, confirmed.ProviderRef, reason, false), nil
}

func newEvent(orderID, key string, status models.PaymentStatus, amountKobo int, providerRef, failureReason string) models.PaymentEvent {
	return models.PaymentEvent{
		ID:             uuid.NewString(),
		OrderID:        orderID,
		IdempotencyKey: key,
		Status:         status,
		Currency:       models.CurrencyNGN,
		AmountKobo:     amountKobo,
		ProviderRef:    providerRef,
		FailureReason:  failureReason,
		CreatedAt:      time.Now().UTC(),
	}
}

func buildResult(orderID, key string, status models.PaymentStatus, amountKobo int, providerRef, failureReason string, retrySafe bool) *models.PaymentResult {
	return &models.PaymentResult{
		OrderID:        orderID,
		IdempotencyKey: key,
		Status:         status,
		Currency:       models.CurrencyNGN,
		AmountKobo:     amountKobo,
		AmountNaira:    models.FormatNaira(amountKobo),
		ProviderRef:    providerRef,
		FailureReason:  failureReason,
		RetrySafe:      retrySafe,
	}
}

func eventToResult(e *models.PaymentEvent) *models.PaymentResult {
	retrySafe := e.Status == models.StatusPending || e.Status == models.StatusUnknown
	currency := e.Currency
	if currency == "" {
		currency = models.CurrencyNGN
	}
	return &models.PaymentResult{
		OrderID:        e.OrderID,
		IdempotencyKey: e.IdempotencyKey,
		Status:         e.Status,
		Currency:       currency,
		AmountKobo:     e.AmountKobo,
		AmountNaira:    models.FormatNaira(e.AmountKobo),
		ProviderRef:    e.ProviderRef,
		FailureReason:  e.FailureReason,
		RetrySafe:      retrySafe,
	}
}
