package provider

import (
	"context"
	"errors"
	"fmt"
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
	OrderID     string
	AmountKobo  int
}

type ChargeResponse struct {
	Reference string
	Status    string
	Code      string
	Message   string
}

type Provider interface {
	Charge(ctx context.Context, req ChargeRequest) (*ChargeResponse, error)
}

// MockProvider simulates Paystack-style NGN payment calls (amounts in kobo).
type MockProvider struct {
	Mode FailureMode
}

func (m *MockProvider) Charge(ctx context.Context, req ChargeRequest) (*ChargeResponse, error) {
	switch m.Mode {
	case ModeTimeout:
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
			Reference: "",
			Status:    "failed",
			Code:      "insufficient_funds",
			Message:   "card declined",
		}, fmt.Errorf("%w: insufficient_funds", ErrProviderError)
	default:
		return &ChargeResponse{
			Reference: fmt.Sprintf("PSK_%s", req.OrderID),
			Status:    "success",
		}, nil
	}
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
