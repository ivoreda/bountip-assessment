package provider

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"
)

var (
	ErrTimeout       = errors.New("provider timeout")
	ErrNetwork       = errors.New("network failure")
	ErrProviderError = errors.New("provider error")
)

type FailureMode string

const (
	ModeSuccess        FailureMode = "success"
	ModeTimeout        FailureMode = "timeout"
	ModeProviderError  FailureMode = "provider_error"
	ModeNetworkFailure FailureMode = "network_failure"
)

type ChargeRequest struct {
	OrderID        string
	AmountKobo     int
	IdempotencyKey string
}

type ChargeResponse struct {
	Reference string
	Status    string
	Code      string
	Message   string
}

type Provider interface {
	Charge(ctx context.Context, req ChargeRequest) (*ChargeResponse, error)
	// Verify returns the authoritative provider-side status for an idempotency key.
	// It lets the caller recover from a timeout or network failure without
	// re-charging, since the original charge may have actually gone through.
	Verify(ctx context.Context, idempotencyKey string) (*ChargeResponse, error)
}

// MockProvider simulates Paystack-style NGN payment calls (amounts in kobo).
// It is idempotent on the request's IdempotencyKey: a key that has already been
// charged on the provider side is never charged a second time.
type MockProvider struct {
	Mode FailureMode

	mu      sync.Mutex
	charged map[string]*ChargeResponse
}

func (m *MockProvider) record(key string, resp *ChargeResponse) {
	if key == "" {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.charged == nil {
		m.charged = make(map[string]*ChargeResponse)
	}
	m.charged[key] = resp
}

func (m *MockProvider) lookup(key string) (*ChargeResponse, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	resp, ok := m.charged[key]
	return resp, ok
}

func (m *MockProvider) Charge(ctx context.Context, req ChargeRequest) (*ChargeResponse, error) {
	// Provider-side idempotency: a previously charged key returns the same result
	// instead of charging again, regardless of the configured failure mode.
	if existing, ok := m.lookup(req.IdempotencyKey); ok {
		return existing, nil
	}

	switch m.Mode {
	case ModeTimeout:
		// The provider received and processed the charge, but the response is lost
		// to a timeout. This is the dangerous case a naive retry double-charges, so
		// we record the success even though the caller sees only a timeout.
		success := &ChargeResponse{Reference: fmt.Sprintf("PSK_%s", req.OrderID), Status: "success"}
		m.record(req.IdempotencyKey, success)
		select {
		case <-ctx.Done():
			return nil, fmt.Errorf("%w: %v", ErrTimeout, ctx.Err())
		case <-time.After(5 * time.Second):
			return nil, ErrTimeout
		}
	case ModeNetworkFailure:
		// The request never reached the provider — nothing was charged.
		return nil, fmt.Errorf("%w: connection reset", ErrNetwork)
	case ModeProviderError:
		return &ChargeResponse{
			Status:  "failed",
			Code:    "insufficient_funds",
			Message: "card declined",
		}, fmt.Errorf("%w: insufficient_funds", ErrProviderError)
	default:
		success := &ChargeResponse{Reference: fmt.Sprintf("PSK_%s", req.OrderID), Status: "success"}
		m.record(req.IdempotencyKey, success)
		return success, nil
	}
}

func (m *MockProvider) Verify(ctx context.Context, idempotencyKey string) (*ChargeResponse, error) {
	if resp, ok := m.lookup(idempotencyKey); ok {
		return resp, nil
	}
	return &ChargeResponse{Status: "not_found"}, nil
}

func IsTimeout(err error) bool {
	return errors.Is(err, ErrTimeout) || errors.Is(err, context.DeadlineExceeded)
}

func IsNetwork(err error) bool {
	return errors.Is(err, ErrNetwork)
}

func IsProviderError(err error) bool {
	return errors.Is(err, ErrProviderError)
}
