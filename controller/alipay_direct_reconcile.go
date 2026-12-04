package controller

import (
	"context"
	"errors"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/logger"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/service/alipaydirect"
)

const alipayDirectCheckTimeout = 20 * time.Second

func reconcileAlipayDirectOrder(ctx context.Context, tradeNo string, now time.Time, providerTradeNo string) error {
	// A callback may have recorded payment after the query was claimed.
	order, err := model.GetAlipayDirectOrder(tradeNo)
	if err != nil {
		return err
	}
	if order.Status == model.AlipayDirectStatusPaid && order.RefundFen == 0 {
		return model.DeliverAlipayDirectOrder(order.TradeNo)
	}
	if (order.Status != model.AlipayDirectStatusPending && order.Status != model.AlipayDirectStatusClosed) || order.RefundFen > 0 {
		return nil
	}
	client, err := alipayClientForOrder(order)
	if err != nil {
		return err
	}
	// Give signed checkout expirations time to take effect at the gateway before
	// accepting a signed not-found result as evidence that a payment cannot start.
	expired := now.Unix() >= order.ExpiresAt+120
	var payment alipaydirect.Payment
	if providerTradeNo != "" {
		payment, err = client.QueryByTradeNo(ctx, providerTradeNo)
	} else {
		payment, err = client.Query(ctx, order.TradeNo)
	}
	if errors.Is(err, alipaydirect.ErrTradeNotExist) && providerTradeNo == "" {
		if expired && order.Status == model.AlipayDirectStatusPending {
			return model.CloseAlipayDirectOrder(order.TradeNo)
		}
		return nil
	}
	if err != nil {
		return err
	}
	if payment.Status != alipaydirect.StatusWaiting || !expired || order.Status != model.AlipayDirectStatusPending {
		return applyAlipayDirectEvidence(order, payment, model.PaymentReceiptSourceVerifiedQuery)
	}
	if err = applyAlipayDirectEvidence(order, payment, model.PaymentReceiptSourceVerifiedQuery); err != nil {
		return err
	}
	if err = client.Close(ctx, order.TradeNo); err == nil {
		return model.CloseAlipayDirectOrder(order.TradeNo)
	}
	// Closing can lose a race to payment. Query again before changing the local order.
	payment, queryErr := client.Query(ctx, order.TradeNo)
	if queryErr == nil && payment.Status != alipaydirect.StatusWaiting && (providerTradeNo == "" || payment.TradeNo == providerTradeNo) {
		return applyAlipayDirectEvidence(order, payment, model.PaymentReceiptSourceVerifiedQuery)
	}
	return err
}

func StartAlipayDirectReconciliation() {
	if !common.IsMasterNode {
		return
	}
	go func() {
		ticker := time.NewTicker(20 * time.Second)
		defer ticker.Stop()
		for range ticker.C {
			if !model.PaymentCredentialKeyConfigured() {
				continue
			}
			now := time.Now()
			orders, err := model.ListAlipayDirectOrdersForReconciliation(now.Unix(), 30)
			if err != nil {
				logger.LogWarn(context.Background(), common.LogText("Alipay order reconciliation list unavailable"))
				continue
			}
			for _, order := range orders {
				now := time.Now()
				claimed, err := model.ScheduleAlipayDirectOrderCheck(&order, now.Unix(), now.Add(time.Minute).Unix())
				if err != nil || !claimed {
					continue
				}
				ctx, cancel := context.WithDeadline(context.Background(), now.Add(alipayDirectCheckTimeout))
				err = reconcileAlipayDirectOrder(ctx, order.TradeNo, now, "")
				cancel()
				if err != nil {
					logger.LogWarn(context.Background(), common.LogText("Alipay order reconciliation pending trade_no=%s", order.TradeNo))
					if now.Unix() >= order.ExpiresAt+int64((30*time.Minute).Seconds()) && !order.NeedsReview {
						if flagErr := model.MarkAlipayDirectOrderNeedsReview(order.TradeNo); flagErr != nil {
							logger.LogWarn(context.Background(), common.LogText("Alipay order review flag unavailable trade_no=%s", order.TradeNo))
						}
					}
				}
			}
		}
	}()
}
