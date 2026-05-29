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
	Verify(ctx context.Context, idempotencyKey string) (*ChargeResponse, error)
}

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
	if existing, ok := m.lookup(req.IdempotencyKey); ok {
		return existing, nil
	}

	switch m.Mode {
	case ModeTimeout:
		success := &ChargeResponse{Reference: fmt.Sprintf("PSK_%s", req.OrderID), Status: "success"}
		m.record(req.IdempotencyKey, success)
		select {
		case <-ctx.Done():
			return nil, fmt.Errorf("%w: %v", ErrTimeout, ctx.Err())
		case <-time.After(5 * time.Second):
			return nil, ErrTimeout
		}
	case ModeNetworkFailure:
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
