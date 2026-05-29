package models

import (
	"fmt"
	"time"
)

// CurrencyNGN is the ISO 4217 code for Nigerian Naira.
const CurrencyNGN = "NGN"

// KoboPerNaira is the number of kobo in one Naira (Paystack-compatible subunit).
const KoboPerNaira = 100

type PaymentStatus string

const (
	StatusInitiated PaymentStatus = "initiated"
	StatusConfirmed PaymentStatus = "confirmed"
	StatusFailed    PaymentStatus = "failed"
	StatusRefunded  PaymentStatus = "refunded"
	StatusPending   PaymentStatus = "pending"
	StatusUnknown   PaymentStatus = "unknown"
)

// InitiateRequest starts a payment. AmountKobo is in kobo (100 kobo = ₦1).
type InitiateRequest struct {
	OrderID        string `json:"order_id"`
	AmountKobo     int    `json:"amount_kobo"`
	IdempotencyKey string `json:"idempotency_key"`
}

type RefundRequest struct {
	OrderID        string `json:"order_id"`
	IdempotencyKey string `json:"idempotency_key"`
	Reason         string `json:"reason,omitempty"`
}

type PaymentResult struct {
	OrderID        string        `json:"order_id"`
	IdempotencyKey string        `json:"idempotency_key"`
	Status         PaymentStatus `json:"status"`
	Currency       string        `json:"currency"`
	AmountKobo     int           `json:"amount_kobo"`
	AmountNaira    string        `json:"amount_naira"`
	ProviderRef    string        `json:"provider_ref,omitempty"`
	FailureReason  string        `json:"failure_reason,omitempty"`
	RetrySafe      bool          `json:"retry_safe"`
}

type PaymentEvent struct {
	ID             string        `json:"id"`
	OrderID        string        `json:"order_id"`
	IdempotencyKey string        `json:"idempotency_key"`
	Status         PaymentStatus `json:"status"`
	Currency       string        `json:"currency"`
	AmountKobo     int           `json:"amount_kobo"`
	ProviderRef    string        `json:"provider_ref,omitempty"`
	FailureReason  string        `json:"failure_reason,omitempty"`
	CreatedAt      time.Time     `json:"created_at"`
}

type ProviderTransaction struct {
	Reference   string `json:"reference"`
	OrderID     string `json:"order_id"`
	Currency    string `json:"currency"`
	AmountKobo  int    `json:"amount_kobo"`
	Status      string `json:"status"` // success | failed
}

type Discrepancy struct {
	Type           string `json:"type"`
	OrderID        string `json:"order_id"`
	InternalStatus string `json:"internal_status"`
	ProviderStatus string `json:"provider_status"`
	Details        string `json:"details"`
}

// FormatNaira renders kobo as a Naira string, e.g. 450000 → "4500.00".
func FormatNaira(kobo int) string {
	sign := ""
	if kobo < 0 {
		sign = "-"
		kobo = -kobo
	}
	return fmt.Sprintf("%s₦%d.%02d", sign, kobo/KoboPerNaira, kobo%KoboPerNaira)
}
