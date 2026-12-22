package resolver

import (
	"context"

	"github.com/apito-io/engine/events"
	"github.com/apito-io/engine/models"
	"github.com/apito-io/engine/services/payment"
)

// paymentEventType maps a payment status change to an event type ("" = no event).
func paymentEventType(after *models.PaymentTransaction) string {
	if after == nil {
		return ""
	}
	switch after.Status {
	case payment.StatusSucceeded:
		return events.PaymentSucceeded
	case payment.StatusFailed, payment.StatusCanceled, payment.StatusExpired:
		return events.PaymentFailed
	}
	return ""
}

// paymentEventData is what plugins see of a payment. Customer metadata is left out.
func paymentEventData(before, after *models.PaymentTransaction) map[string]interface{} {
	data := map[string]interface{}{
		"transaction_id":  after.ID,
		"provider":        after.Provider,
		"flow":            after.Flow,
		"product_key":     after.ProductKey,
		"status":          after.Status,
		"previous_status": "",
		"amount":          firstNonEmptyString(after.VerifiedAmount, after.Amount),
		"currency":        firstNonEmptyString(after.VerifiedCurrency, after.Currency),
		"user_id":         after.UserID,
		"customer_ref":    after.CustomerRef,
		"reference":       after.ClientReference,
		"error_code":      after.ErrorCode,
		"error_message":   after.ErrorMessage,
		"completed_at":    after.CompletedAt,
	}
	if before != nil {
		data["previous_status"] = before.Status
	}
	return data
}

func firstNonEmptyString(values ...string) string {
	for _, v := range values {
		if v != "" {
			return v
		}
	}
	return ""
}

// wirePaymentEvents publishes payment.succeeded / payment.failed when a payment settles.
func (s *GraphQLServer) wirePaymentEvents() {
	payment.SetStatusListener(func(ctx context.Context, before, after *models.PaymentTransaction) {
		typ := paymentEventType(after)
		if typ == "" {
			return
		}
		e := events.New(typ, paymentEventData(before, after))
		e.ProjectID = after.ProjectID
		e.IdempotencyKey = after.ID + ":" + after.Status
		s.PublishEvent(ctx, e)
	})
}
