package model

import (
	"crypto/sha256"
	"errors"
	"fmt"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/logger"
	"github.com/shopspring/decimal"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// AlipayDirectPaymentFact is produced only from authenticated provider
// evidence. AmountFen is the verified order total, not merchant proceeds.
type AlipayDirectPaymentFact struct {
	AppId           string
	SellerId        string
	Sandbox         bool
	AmountFen       int64
	ProviderTradeNo string
	PaidAt          int64
	Source          string
	EventID         string
	ReceiptAmount   string
	BuyerPayAmount  string
}

func (fact *AlipayDirectPaymentFact) validate(order *AlipayDirectOrder) (string, error) {
	if fact.AppId != order.AppId || fact.SellerId != order.SellerId || fact.Sandbox != order.Sandbox ||
		fact.AmountFen != order.AmountFen || !validAlipayNumericID(fact.ProviderTradeNo, 64) || len(fact.EventID) > 255 ||
		(fact.Source != PaymentReceiptSourceVerifiedCallback && fact.Source != PaymentReceiptSourceVerifiedQuery) {
		return "", ErrAlipayDirectInvalidFact
	}
	if order.ProviderTradeNo != "" && order.ProviderTradeNo != fact.ProviderTradeNo {
		return "", ErrAlipayDirectConflict
	}
	for _, field := range []*string{&fact.ReceiptAmount, &fact.BuyerPayAmount} {
		if *field == "" {
			continue
		}
		if len(*field) > 32 {
			return "", ErrAlipayDirectInvalidFact
		}
		value, err := decimal.NewFromString(*field)
		if err != nil || value.Exponent() < -2 || value.Exponent() > 0 || value.IsNegative() || value.GreaterThan(alipayDirectYuan(order.AmountFen)) {
			return "", ErrAlipayDirectInvalidFact
		}
		*field = value.String()
	}
	return fmt.Sprintf("%x", sha256.Sum256(fmt.Appendf(nil, "%t:%s", order.Sandbox, fact.ProviderTradeNo))), nil
}

func ensureAlipayDirectProviderTrade(tx *gorm.DB, order *AlipayDirectOrder, key string) error {
	var existing AlipayDirectOrder
	err := tx.Select("id").Take(&existing, "provider_trade_key = ?", key).Error
	if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
		return err
	}
	if err == nil && existing.Id != order.Id {
		return ErrAlipayDirectConflict
	}
	// The unique index also rejects simultaneous claims on different sellers.
	return nil
}

// RecordAlipayDirectPayment commits the verified financial fact and receipt before
// attempting delivery. A wallet ceiling, policy error or missing plan entitlement
// cannot roll back the paid fact.
func RecordAlipayDirectPayment(tradeNo string, fact AlipayDirectPaymentFact) error {
	return DB.Transaction(func(tx *gorm.DB) error {
		order, err := lockAlipayDirectOrder(tx, tradeNo)
		if err != nil {
			return err
		}
		key, err := fact.validate(order)
		now := common.GetTimestamp()
		if err != nil {
			return err
		}
		if fact.PaidAt == 0 {
			if !order.Sandbox || fact.Source != PaymentReceiptSourceVerifiedQuery {
				return ErrAlipayDirectInvalidFact
			}
		} else if fact.PaidAt < order.CreatedAt || fact.PaidAt > now+300 {
			return ErrAlipayDirectInvalidFact
		}
		// Callback and query may describe different instants for the same
		// payment. Keep the first committed time after binding the same trade.
		if order.PaidAt != 0 && fact.PaidAt != 0 && order.PaidAt != fact.PaidAt && order.PaymentSource == fact.Source {
			return ErrAlipayDirectConflict
		}
		if err = ensureAlipayDirectProviderTrade(tx, order, key); err != nil {
			return err
		}
		updates := make(map[string]any)
		if !order.HasVerifiedPayment() {
			order.PaidAt, order.PaymentSource, order.PaymentEventId = fact.PaidAt, fact.Source, fact.EventID
			updates = map[string]any{"paid_at": fact.PaidAt, "payment_source": fact.Source, "payment_event_id": fact.EventID,
				"provider_trade_no": fact.ProviderTradeNo, "provider_trade_key": key, "status": AlipayDirectStatusPaid,
				"needs_review": order.RefundFen > 0 || order.ClosedAt > 0, "next_check_at": 0}
			if order.Sandbox && fact.PaidAt == 0 {
				updates["paid_verified_at"] = now
			}
		} else if order.Sandbox && order.PaidAt == 0 && fact.PaidAt > 0 {
			// Preserve the first evidence and delivery status when a later
			// notification supplies the previously unknown provider timestamp.
			updates["paid_at"] = fact.PaidAt
		}
		// Post-refund queries can show current balances. They never fill the
		// original receipt or overwrite the first verified amounts.
		if order.RefundFen == 0 {
			if order.ReceiptAmount == "" && fact.ReceiptAmount != "" {
				order.ReceiptAmount, updates["receipt_amount"] = fact.ReceiptAmount, fact.ReceiptAmount
			}
			if order.BuyerPayAmount == "" && fact.BuyerPayAmount != "" {
				order.BuyerPayAmount, updates["buyer_pay_amount"] = fact.BuyerPayAmount, fact.BuyerPayAmount
			}
		}
		if len(updates) == 0 {
			return nil
		}
		if err = tx.Model(order).Updates(updates).Error; err != nil || order.Sandbox {
			return err
		}
		if order.Kind == AlipayDirectKindWallet {
			// Annual policy publication captures a stable receipt watermark.
			if _, err = readAnnualLevelEpoch(lockForUpdate(tx)); err != nil {
				return err
			}
		}
		receipt := PaymentReceipt{TradeNo: order.TradeNo, OrderKind: order.Kind, UserID: order.UserId, PaymentProvider: PaymentProviderAlipayDirect,
			PaymentMethod: alipayDirectMethod, Currency: "CNY", Amount: order.ReceiptAmount, PaidOrderAmount: alipayDirectYuan(order.AmountFen).String(),
			BuyerPayAmount: order.BuyerPayAmount, Source: order.PaymentSource, EventID: order.PaymentEventId, PaidAt: order.PaidAt, VerifiedAt: now}
		if err := tx.Clauses(clause.OnConflict{Columns: []clause.Column{{Name: "trade_no"}}, DoNothing: true}).Create(&receipt).Error; err != nil {
			return err
		}
		var existing PaymentReceipt
		if err = tx.Take(&existing, "trade_no = ?", order.TradeNo).Error; err != nil {
			return err
		}
		if existing.UserID != receipt.UserID || existing.OrderKind != receipt.OrderKind || existing.PaymentProvider != receipt.PaymentProvider ||
			existing.Currency != receipt.Currency || existing.PaidAt != receipt.PaidAt || existing.PaidOrderAmount != receipt.PaidOrderAmount {
			return ErrAlipayDirectConflict
		}
		receiptUpdates := map[string]any{"buyer_pay_amount": order.BuyerPayAmount}
		if existing.Amount == "" && order.ReceiptAmount != "" {
			receiptUpdates["amount"] = order.ReceiptAmount
			receiptUpdates["source"], receiptUpdates["event_id"] = fact.Source, fact.EventID
		}
		return tx.Model(&existing).Updates(receiptUpdates).Error
	}, annualLevelWriteOptions())
}

// RecordAlipayDirectRefund retains the greatest signed cumulative refund without
// changing successful payment or delivery history. Delivery and external-wallet
// correction are separate operations requiring their own accounting evidence.
func RecordAlipayDirectRefund(tradeNo string, fact AlipayDirectPaymentFact, refundFen int64) error {
	return DB.Transaction(func(tx *gorm.DB) error {
		order, err := lockAlipayDirectOrder(tx, tradeNo)
		if err != nil {
			return err
		}
		key, err := fact.validate(order)
		if err != nil {
			return err
		}
		if refundFen <= 0 || refundFen > order.AmountFen {
			return ErrAlipayDirectInvalidFact
		}
		if err = ensureAlipayDirectProviderTrade(tx, order, key); err != nil {
			return err
		}
		if refundFen <= order.RefundFen {
			return nil
		}
		return tx.Model(order).Updates(map[string]any{"provider_trade_no": fact.ProviderTradeNo, "provider_trade_key": key,
			"refund_fen": refundFen, "refund_source": fact.Source, "refund_event_id": fact.EventID,
			"refund_verified_at": common.GetTimestamp(), "needs_review": true}).Error
	}, annualLevelWriteOptions())
}

func DeliverAlipayDirectOrder(tradeNo string) error {
	var delivered bool
	var order *AlipayDirectOrder
	var topUp TopUp
	var subResult subscriptionOrderCompletion
	err := DB.Transaction(func(tx *gorm.DB) error {
		var err error
		order, err = lockAlipayDirectOrder(tx, tradeNo)
		if err != nil {
			return err
		}
		if order.Status != AlipayDirectStatusDelivered {
			if order.Status != AlipayDirectStatusPaid || !order.HasVerifiedPayment() || order.RefundFen > 0 {
				return ErrAlipayDirectConflict
			}
			delivered = true
		}
		if !order.Sandbox {
			switch order.Kind {
			case AlipayDirectKindWallet:
				if err = lockForUpdate(tx).Take(&topUp, "trade_no = ? AND payment_provider = ? AND user_id = ?", tradeNo, PaymentProviderAlipayDirect, order.UserId).Error; err != nil {
					return err
				}
				if delivered {
					if err = deliverAlipayDirectWallet(tx, order, &topUp); err != nil {
						return err
					}
				}
			case AlipayDirectKindSubscription:
				if delivered {
					var subscription SubscriptionOrder
					if err = lockForUpdate(tx).Take(&subscription, "trade_no = ? AND payment_provider = ? AND user_id = ? AND plan_id = ?", tradeNo, PaymentProviderAlipayDirect, order.UserId, order.PlanId).Error; err != nil {
						return err
					}
					if subscription.Status != common.TopUpStatusPending && subscription.Status != common.TopUpStatusExpired {
						return ErrAlipayDirectConflict
					}
					var plan SubscriptionPlan
					if err = common.UnmarshalJsonStr(order.PlanSnapshot, &plan); err != nil || plan.Id != order.PlanId {
						return ErrAlipayDirectInvalidOrder
					}
					subResult, err = finishSubscriptionOrderWithTx(tx, &subscription, &plan, common.GetTimestamp(), "", "", order.RewardQuota)
					if err != nil {
						return err
					}
				}
			default:
				return ErrAlipayDirectInvalidOrder
			}
		}
		if !delivered {
			return nil
		}
		return tx.Model(order).Updates(map[string]any{"status": AlipayDirectStatusDelivered, "delivered_at": common.GetTimestamp(), "needs_review": order.ClosedAt > 0}).Error
	}, annualLevelWriteOptions())
	if err != nil || order.Sandbox {
		return err
	}
	if topUp.Id > 0 {
		syncCreditUserQuotaCache(topUp.UserId, fmt.Sprintf("topup:%d", topUp.Id), "Alipay direct top-up")
		if delivered {
			RecordTopupLog(topUp.UserId, common.NewMessage("Online top-up succeeded, amount added: {{quota}}, payment amount: {{amount}}", map[string]any{"quota": logger.FormatQuota(order.WalletQuota), "amount": alipayDirectYuan(order.AmountFen).StringFixed(2)}), "", topUp.PaymentMethod, PaymentProviderAlipayDirect)
		}
	}
	subResult.afterCommit()
	return nil
}

func deliverAlipayDirectWallet(tx *gorm.DB, order *AlipayDirectOrder, topUp *TopUp) error {
	if topUp.Status != common.TopUpStatusPending && topUp.Status != common.TopUpStatusExpired {
		return ErrAlipayDirectConflict
	}
	inviterID, annualStartedAt, err := lockWalletRechargeParticipantsWithTx(tx, *topUp, false)
	if err != nil {
		return err
	}
	topUp.CompleteTime, topUp.Status = common.GetTimestamp(), common.TopUpStatusSuccess
	if err = tx.Save(topUp).Error; err != nil {
		return err
	}
	return creditTopUpWithCacheSync(tx, topUp, order.WalletQuota, inviterID, annualStartedAt, nil)
}
