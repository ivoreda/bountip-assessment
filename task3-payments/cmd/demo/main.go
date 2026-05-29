package main

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"os"
	"time"

	"github.com/bountip/task3-payments/internal/models"
	"github.com/bountip/task3-payments/internal/payment"
	"github.com/bountip/task3-payments/internal/provider"
	"github.com/bountip/task3-payments/internal/reconciliation"
	"github.com/bountip/task3-payments/internal/store"
)

func main() {
	databaseURL := envOr("DATABASE_URL", "postgres://payments:payments@localhost:5435/payments?sslmode=disable")

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	st, err := store.New(ctx, databaseURL)
	if err != nil {
		log.Fatalf("database: %v", err)
	}
	defer st.Close()

	fmt.Println("=== Payment Reliability Demo (NGN) ===")
	fmt.Println("All amounts in kobo — 100 kobo = ₦1 Naira (Paystack-compatible)")

	scenarios := []struct {
		name string
		mode provider.FailureMode
		req  models.InitiateRequest
	}{
		{"success", provider.ModeSuccess, models.InitiateRequest{OrderID: "demo-success", AmountKobo: 450_000, IdempotencyKey: "demo-success-key"}},       // ₦4,500
		{"timeout", provider.ModeTimeout, models.InitiateRequest{OrderID: "demo-timeout", AmountKobo: 320_000, IdempotencyKey: "demo-timeout-key"}},     // ₦3,200
		{"provider_error", provider.ModeProviderError, models.InitiateRequest{OrderID: "demo-error", AmountKobo: 180_000, IdempotencyKey: "demo-error-key"}}, // ₦1,800
		{"network_failure", provider.ModeNetworkFailure, models.InitiateRequest{OrderID: "demo-network", AmountKobo: 210_000, IdempotencyKey: "demo-network-key"}}, // ₦2,100
	}

	for _, sc := range scenarios {
		svc := payment.New(st, &provider.MockProvider{Mode: sc.mode})
		result, err := svc.Initiate(context.Background(), sc.req)
		if err != nil {
			fmt.Printf("[%s] error: %v\n", sc.name, err)
			continue
		}
		raw, _ := json.MarshalIndent(result, "", "  ")
		fmt.Printf("\n[%s] %s\n%s\n", sc.name, models.FormatNaira(sc.req.AmountKobo), string(raw))
	}

	svc := payment.New(st, &provider.MockProvider{Mode: provider.ModeSuccess})
	retry, _ := svc.Initiate(context.Background(), models.InitiateRequest{
		OrderID: "demo-success", AmountKobo: 450_000, IdempotencyKey: "demo-success-key",
	})
	fmt.Printf("\n[idempotent_retry] status=%s %s provider_ref=%s\n", retry.Status, retry.AmountNaira, retry.ProviderRef)

	refund, _ := svc.Refund(context.Background(), models.RefundRequest{
		OrderID: "demo-success", IdempotencyKey: "refund-demo-success",
	})
	fmt.Printf("\n[refund] status=%s %s reason=%s\n", refund.Status, refund.AmountNaira, refund.FailureReason)

	events, _ := st.ListEvents(context.Background())
	providerTxs := []models.ProviderTransaction{
		{OrderID: "demo-success", Status: "success", Currency: models.CurrencyNGN, AmountKobo: 450_000},
		{OrderID: "demo-timeout", Status: "success", Currency: models.CurrencyNGN, AmountKobo: 320_000},
		{OrderID: "ghost-order", Status: "success", Currency: models.CurrencyNGN, AmountKobo: 99_900},
	}

	disc := reconciliation.Reconcile(events, providerTxs)
	fmt.Println("\n=== Reconciliation Report (NGN) ===")
	for _, d := range disc {
		fmt.Printf("- [%s] order=%s internal=%s provider=%s: %s\n",
			d.Type, d.OrderID, d.InternalStatus, d.ProviderStatus, d.Details)
	}
}

func envOr(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}
