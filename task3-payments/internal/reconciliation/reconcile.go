package reconciliation

import (
	"fmt"

	"github.com/bountip/task3-payments/internal/models"
)

// Reconcile compares internal payment events against provider-side transactions (NGN/kobo).
func Reconcile(internal []models.PaymentEvent, provider []models.ProviderTransaction) []models.Discrepancy {
	latestInternal := latestStatusByOrder(internal)
	providerByOrder := mapProvider(provider)

	var discrepancies []models.Discrepancy

	for orderID, prov := range providerByOrder {
		internalStatus, ok := latestInternal[orderID]
		if !ok {
			discrepancies = append(discrepancies, models.Discrepancy{
				Type:           "missing_internal_record",
				OrderID:        orderID,
				InternalStatus: "none",
				ProviderStatus: prov.Status,
				Details:        fmt.Sprintf("provider shows %s but no internal record", prov.Status),
			})
			continue
		}

		if prov.Status == "success" && internalStatus != models.StatusConfirmed {
			discrepancies = append(discrepancies, models.Discrepancy{
				Type:           "provider_success_internal_mismatch",
				OrderID:        orderID,
				InternalStatus: string(internalStatus),
				ProviderStatus: prov.Status,
				Details:        "provider charged successfully but internal log is not confirmed",
			})
		}
		if prov.Status == "failed" && internalStatus == models.StatusConfirmed {
			discrepancies = append(discrepancies, models.Discrepancy{
				Type:           "internal_confirmed_provider_failed",
				OrderID:        orderID,
				InternalStatus: string(internalStatus),
				ProviderStatus: prov.Status,
				Details:        "internal shows confirmed but provider reports failure",
			})
		}

		internalAmount := amountForOrder(internal, orderID)
		if internalAmount > 0 && prov.AmountKobo > 0 && internalAmount != prov.AmountKobo {
			discrepancies = append(discrepancies, models.Discrepancy{
				Type:           "amount_mismatch",
				OrderID:        orderID,
				InternalStatus: string(internalStatus),
				ProviderStatus: prov.Status,
				Details: fmt.Sprintf("internal=%d kobo (%s) provider=%d kobo (NGN)",
					internalAmount, models.FormatNaira(internalAmount), prov.AmountKobo),
			})
		}
	}

	for orderID, status := range latestInternal {
		if _, ok := providerByOrder[orderID]; !ok && status == models.StatusConfirmed {
			discrepancies = append(discrepancies, models.Discrepancy{
				Type:           "missing_provider_record",
				OrderID:        orderID,
				InternalStatus: string(status),
				ProviderStatus: "none",
				Details:        "internal confirmed but provider has no matching transaction",
			})
		}
	}

	return discrepancies
}

func latestStatusByOrder(events []models.PaymentEvent) map[string]models.PaymentStatus {
	result := make(map[string]models.PaymentStatus)
	for _, e := range events {
		result[e.OrderID] = e.Status
	}
	return result
}

func amountForOrder(events []models.PaymentEvent, orderID string) int {
	for i := len(events) - 1; i >= 0; i-- {
		if events[i].OrderID == orderID {
			return events[i].AmountKobo
		}
	}
	return 0
}

func mapProvider(txs []models.ProviderTransaction) map[string]models.ProviderTransaction {
	m := make(map[string]models.ProviderTransaction)
	for _, tx := range txs {
		m[tx.OrderID] = tx
	}
	return m
}
