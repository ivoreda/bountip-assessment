package payment_test

import (
	"context"
	"os"
	"testing"
	"time"

	"github.com/bountip/task3-payments/internal/models"
	"github.com/bountip/task3-payments/internal/payment"
	"github.com/bountip/task3-payments/internal/provider"
	"github.com/bountip/task3-payments/internal/reconciliation"
	"github.com/bountip/task3-payments/internal/store"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func testStore(t *testing.T) *store.Store {
	t.Helper()
	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" {
		dsn = "postgres://payments:payments@localhost:5435/payments?sslmode=disable"
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	st, err := store.New(ctx, dsn)
	if err != nil {
		t.Skipf("postgres unavailable: %v", err)
	}
	require.NoError(t, st.Reset(ctx))
	t.Cleanup(st.Close)
	return st
}

func TestIdempotentPayment(t *testing.T) {
	st := testStore(t)
	svc := payment.New(st, &provider.MockProvider{Mode: provider.ModeSuccess})

	req := models.InitiateRequest{OrderID: "order-1", AmountKobo: 500_000, IdempotencyKey: "idem-1"} // ₦5,000

	first, err := svc.Initiate(context.Background(), req)
	require.NoError(t, err)
	assert.Equal(t, models.StatusConfirmed, first.Status)
	assert.Equal(t, models.CurrencyNGN, first.Currency)
	assert.Equal(t, "₦5000.00", first.AmountNaira)

	second, err := svc.Initiate(context.Background(), req)
	require.NoError(t, err)
	assert.Equal(t, models.StatusConfirmed, second.Status)
	assert.Equal(t, first.ProviderRef, second.ProviderRef)

	events, err := st.ListEvents(context.Background())
	require.NoError(t, err)

	confirmed := 0
	for _, e := range events {
		if e.IdempotencyKey == "idem-1" && e.Status == models.StatusConfirmed {
			confirmed++
		}
	}
	assert.Equal(t, 1, confirmed)
}

func TestTimeoutProducesPending(t *testing.T) {
	st := testStore(t)
	svc := payment.New(st, &provider.MockProvider{Mode: provider.ModeTimeout})

	result, err := svc.Initiate(context.Background(), models.InitiateRequest{
		OrderID: "order-timeout", AmountKobo: 300_000, IdempotencyKey: "idem-timeout", // ₦3,000
	})
	require.NoError(t, err)
	assert.Equal(t, models.StatusPending, result.Status)
	assert.Equal(t, models.CurrencyNGN, result.Currency)
	assert.True(t, result.RetrySafe)
	assert.Equal(t, "provider_timeout", result.FailureReason)
}

func TestTimeoutRetryRecoversWithoutDoubleCharge(t *testing.T) {
	st := testStore(t)
	// One provider instance shared across attempts: it records the charge on the
	// first (timed-out) attempt, mimicking a charge that succeeded provider-side
	// even though the response was lost.
	p := &provider.MockProvider{Mode: provider.ModeTimeout}
	svc := payment.New(st, p)

	req := models.InitiateRequest{OrderID: "order-retry", AmountKobo: 300_000, IdempotencyKey: "idem-retry"}

	first, err := svc.Initiate(context.Background(), req)
	require.NoError(t, err)
	assert.Equal(t, models.StatusPending, first.Status)

	// Retry with the same idempotency key: the service must verify provider state
	// and recover to confirmed instead of charging again.
	second, err := svc.Initiate(context.Background(), req)
	require.NoError(t, err)
	assert.Equal(t, models.StatusConfirmed, second.Status)

	// Exactly one confirmed event — no double charge.
	events, err := st.ListEvents(context.Background())
	require.NoError(t, err)
	confirmed := 0
	for _, e := range events {
		if e.OrderID == "order-retry" && e.Status == models.StatusConfirmed {
			confirmed++
		}
	}
	assert.Equal(t, 1, confirmed)
}

func TestNetworkFailureRetryStaysUnknown(t *testing.T) {
	st := testStore(t)
	// Network failure means the provider never received the charge, so a retry
	// must not fabricate a confirmation — it stays unknown until reconciled.
	p := &provider.MockProvider{Mode: provider.ModeNetworkFailure}
	svc := payment.New(st, p)

	req := models.InitiateRequest{OrderID: "order-net-retry", AmountKobo: 210_000, IdempotencyKey: "idem-net-retry"}

	first, err := svc.Initiate(context.Background(), req)
	require.NoError(t, err)
	assert.Equal(t, models.StatusUnknown, first.Status)

	second, err := svc.Initiate(context.Background(), req)
	require.NoError(t, err)
	assert.Equal(t, models.StatusUnknown, second.Status)

	events, err := st.ListEvents(context.Background())
	require.NoError(t, err)
	confirmed := 0
	for _, e := range events {
		if e.OrderID == "order-net-retry" && e.Status == models.StatusConfirmed {
			confirmed++
		}
	}
	assert.Equal(t, 0, confirmed, "a network failure must never be recorded as confirmed")
}

func TestProviderErrorProducesFailed(t *testing.T) {
	st := testStore(t)
	svc := payment.New(st, &provider.MockProvider{Mode: provider.ModeProviderError})

	result, err := svc.Initiate(context.Background(), models.InitiateRequest{
		OrderID: "order-declined", AmountKobo: 180_000, IdempotencyKey: "idem-declined", // ₦1,800
	})
	require.NoError(t, err)
	assert.Equal(t, models.StatusFailed, result.Status)
	assert.False(t, result.RetrySafe, "a declined charge must not be blindly retried")
	assert.NotEmpty(t, result.FailureReason)
}

func TestNetworkFailureProducesUnknown(t *testing.T) {
	st := testStore(t)
	svc := payment.New(st, &provider.MockProvider{Mode: provider.ModeNetworkFailure})

	result, err := svc.Initiate(context.Background(), models.InitiateRequest{
		OrderID: "order-network", AmountKobo: 210_000, IdempotencyKey: "idem-network", // ₦2,100
	})
	require.NoError(t, err)
	assert.Equal(t, models.StatusUnknown, result.Status)
	assert.True(t, result.RetrySafe, "network failure is retry-safe but needs reconciliation")
	assert.Equal(t, "network_failure", result.FailureReason)
}

func TestReconciliationDetectsDiscrepancies(t *testing.T) {
	internal := []models.PaymentEvent{
		{OrderID: "o1", Status: models.StatusPending, Currency: models.CurrencyNGN, AmountKobo: 100_000},
		{OrderID: "o2", Status: models.StatusConfirmed, Currency: models.CurrencyNGN, AmountKobo: 200_000},
		{OrderID: "o3", Status: models.StatusConfirmed, Currency: models.CurrencyNGN, AmountKobo: 150_000},
	}
	providerTxs := []models.ProviderTransaction{
		{OrderID: "o1", Status: "success", Currency: models.CurrencyNGN, AmountKobo: 100_000},
		{OrderID: "o2", Status: "failed", Currency: models.CurrencyNGN, AmountKobo: 200_000},
		{OrderID: "o4", Status: "success", Currency: models.CurrencyNGN, AmountKobo: 90_000},
	}

	disc := reconciliation.Reconcile(internal, providerTxs)
	types := map[string]bool{}
	for _, d := range disc {
		types[d.Type] = true
	}

	assert.True(t, types["provider_success_internal_mismatch"])
	assert.True(t, types["internal_confirmed_provider_failed"])
	assert.True(t, types["missing_internal_record"])
	assert.True(t, types["missing_provider_record"])
}

func TestRefund(t *testing.T) {
	st := testStore(t)
	svc := payment.New(st, &provider.MockProvider{Mode: provider.ModeSuccess})

	orderID := "order-refund-1"
	_, err := svc.Initiate(context.Background(), models.InitiateRequest{
		OrderID: orderID, AmountKobo: 250_000, IdempotencyKey: "pay-" + orderID, // ₦2,500
	})
	require.NoError(t, err)

	refund, err := svc.Refund(context.Background(), models.RefundRequest{
		OrderID: orderID, IdempotencyKey: "refund-" + orderID,
	})
	require.NoError(t, err)
	assert.Equal(t, models.StatusRefunded, refund.Status)
	assert.Equal(t, models.CurrencyNGN, refund.Currency)
	assert.Equal(t, 250_000, refund.AmountKobo)

	replay, err := svc.Refund(context.Background(), models.RefundRequest{
		OrderID: orderID, IdempotencyKey: "refund-" + orderID,
	})
	require.NoError(t, err)
	assert.Equal(t, models.StatusRefunded, replay.Status)

	events, err := st.ListEvents(context.Background())
	require.NoError(t, err)
	refunded := 0
	for _, e := range events {
		if e.OrderID == orderID && e.Status == models.StatusRefunded {
			refunded++
		}
	}
	assert.Equal(t, 1, refunded)
}
