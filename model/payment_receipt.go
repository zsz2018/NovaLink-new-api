package model

import (
	"errors"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/shopspring/decimal"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

const (
	PaymentReceiptSourceVerifiedCallback = "verified_callback"
	PaymentReceiptSourceVerifiedQuery    = "verified_query"
)

// PaymentReceipt stores facts from authenticated successful payment evidence.
// Amount is in the currency's major unit, never wallet quota.
// A missing currency remains empty: even a signed amount does not establish it.
// Existing order fields are deliberately left intact.
type PaymentReceipt struct {
	ID              int64  `json:"id" gorm:"primaryKey"`
	TradeNo         string `json:"trade_no" gorm:"type:varchar(255);uniqueIndex"`
	OrderKind       string `json:"order_kind" gorm:"type:varchar(32)"`
	UserID          int    `json:"user_id" gorm:"index"`
	PaymentProvider string `json:"payment_provider" gorm:"type:varchar(50)"`
	PaymentMethod   string `json:"payment_method" gorm:"type:varchar(50)"`
	Amount          string `json:"amount" gorm:"type:varchar(64)"`
	PaidOrderAmount string `json:"paid_order_amount,omitempty" gorm:"type:varchar(64)"`
	BuyerPayAmount  string `json:"buyer_pay_amount,omitempty" gorm:"type:varchar(64)"`
	Currency        string `json:"currency" gorm:"type:varchar(16)"`
	Source          string `json:"source" gorm:"type:varchar(128)"`
	EventID         string `json:"event_id" gorm:"type:varchar(255)"`
	PaidAt          int64  `json:"paid_at" gorm:"index"`
	VerifiedAt      int64  `json:"verified_at"`
}

// VerifiedPayment is supplied only after a provider's signature and successful
// payment status have been checked. Nil means no reliable receipt evidence.
type VerifiedPayment struct {
	Amount   string
	Currency string
	Source   string
	EventID  string
}

// PaymentFromMinorUnits preserves currency exponents rather than assuming that
// every payment currency has two decimal places. Unknown units stay unknown.
func PaymentFromMinorUnits(amount, currency, provider, source, eventID string) *VerifiedPayment {
	currency = strings.ToUpper(strings.TrimSpace(currency))
	if len(amount) > 64 {
		return nil
	}
	value, err := decimal.NewFromString(amount)
	if err != nil || value.Exponent() < -12 || value.Exponent() > 15 || value.IsNegative() || !value.Equal(value.Truncate(0)) {
		return nil
	}
	var exponent int32
	switch provider {
	case PaymentProviderStripe:
		switch currency {
		case "BIF", "CLP", "DJF", "GNF", "JPY", "KMF", "KRW", "MGA", "PYG", "RWF", "VND", "VUV", "XAF", "XOF", "XPF":
			exponent = 0
		case "USD", "EUR", "GBP", "CNY", "HKD", "AUD", "CAD", "CHF", "SGD", "NZD", "SEK", "NOK", "DKK", "PLN", "CZK", "HUF", "RON", "BGN", "BRL", "MXN", "INR", "THB", "MYR", "PHP", "IDR", "TWD", "ILS", "ZAR", "AED", "SAR", "ISK", "UGX":
			exponent = 2
		default:
			return nil
		}
	case PaymentProviderCreem:
		// Creem order.amount_paid is documented in cents. Only currencies
		// supported with that unit are admitted; product.price is not a receipt.
		switch currency {
		case "USD", "EUR", "GBP":
			exponent = 2
		default:
			return nil
		}
	default:
		return nil
	}
	return &VerifiedPayment{Amount: value.Shift(-exponent).String(), Currency: currency, Source: source, EventID: eventID}
}

func paymentCompletedAt(completedAt int64) int64 {
	if completedAt > 0 {
		return completedAt
	}
	return common.GetTimestamp()
}

func recordPaymentReceiptWithTx(tx *gorm.DB, tradeNo, kind string, userID int, provider, method string, paidAt int64, payments []*VerifiedPayment) error {
	if len(payments) == 0 || payments[0] == nil {
		return nil
	}
	payment := payments[0]
	currency := strings.ToUpper(strings.TrimSpace(payment.Currency))
	if len(payment.Amount) > 64 {
		return errors.New("invalid verified payment receipt")
	}
	amount, err := decimal.NewFromString(payment.Amount)
	if err != nil || amount.Exponent() < -12 || amount.Exponent() > 15 || amount.IsNegative() || amount.GreaterThan(decimal.NewFromInt(1_000_000_000_000_000)) || len(currency) > 16 || payment.Source == "" || len(payment.Source) > 128 || len(payment.EventID) > 255 || provider == PaymentProviderBalance {
		return errors.New("invalid verified payment receipt")
	}
	for _, char := range currency {
		if char < 'A' || char > 'Z' {
			return errors.New("invalid verified payment currency")
		}
	}
	receipt := PaymentReceipt{TradeNo: tradeNo, OrderKind: kind, UserID: userID, PaymentProvider: provider, PaymentMethod: method,
		Amount: amount.String(), Currency: currency, Source: payment.Source, EventID: payment.EventID, PaidAt: paidAt, VerifiedAt: common.GetTimestamp()}
	if err = tx.Clauses(clause.OnConflict{DoNothing: true}).Create(&receipt).Error; err != nil {
		return err
	}
	var existing PaymentReceipt
	if err = tx.Where("trade_no = ?", tradeNo).First(&existing).Error; err != nil {
		return err
	}
	if existing.UserID != userID || existing.OrderKind != kind || existing.PaymentProvider != provider || existing.Amount != receipt.Amount || existing.Currency != currency {
		return errors.New("conflicting verified payment receipt")
	}
	return nil
}

// The wallet callback holds the top-up row. Serialize receipt insertion with
// annual activation and policy publication, which capture receipt watermarks.
func recordWalletPaymentReceiptWithTx(tx *gorm.DB, topUp TopUp, method string, paidAt int64, payments []*VerifiedPayment) (int, int64, error) {
	lateReceipt := topUp.Status == common.TopUpStatusSuccess
	if lateReceipt && (len(payments) == 0 || payments[0] == nil) {
		return 0, 0, nil
	}
	inviterID, annualStartedAt, err := lockWalletRechargeParticipantsWithTx(tx, topUp, lateReceipt)
	if err != nil {
		return 0, 0, err
	}
	if err := recordPaymentReceiptWithTx(tx, topUp.TradeNo, "wallet", topUp.UserId, topUp.PaymentProvider, method, paidAt, payments); err != nil {
		return 0, 0, err
	}
	if lateReceipt {
		return inviterID, annualStartedAt, recordUserReferralPurchaseWithTx(tx, topUp, 0, false, annualStartedAt)
	}
	return inviterID, annualStartedAt, nil
}

// verifiedWalletReceipt restricts financial corrections and referral principal
// to supported successful external credits with authentic positive evidence.
func verifiedWalletReceipt(tx *gorm.DB, topUp TopUp) (PaymentReceipt, error) {
	var receipt PaymentReceipt
	if topUp.Status != common.TopUpStatusSuccess || topUp.CompleteTime <= 0 || topUp.CompleteTime < topUp.CreateTime {
		return receipt, gorm.ErrRecordNotFound
	}
	switch topUp.PaymentProvider {
	case PaymentProviderEpay, PaymentProviderStripe, PaymentProviderCreem, PaymentProviderWaffo, PaymentProviderWaffoPancake, PaymentProviderAlipayDirect:
	default:
		return receipt, gorm.ErrRecordNotFound
	}
	if err := tx.Where("trade_no = ?", topUp.TradeNo).First(&receipt).Error; err != nil {
		return receipt, err
	}
	if !receipt.hasVerifiedPositivePayment() || receipt.UserID != topUp.UserId || receipt.PaymentProvider != topUp.PaymentProvider || receipt.OrderKind != "wallet" || receipt.Source == "" || receipt.VerifiedAt <= 0 || receipt.PaidAt < topUp.CreateTime {
		return PaymentReceipt{}, gorm.ErrRecordNotFound
	}
	return receipt, nil
}

func (r PaymentReceipt) hasVerifiedPositivePayment() bool {
	amount := r.Amount
	if r.PaymentProvider == PaymentProviderAlipayDirect {
		if r.Source != PaymentReceiptSourceVerifiedCallback && r.Source != PaymentReceiptSourceVerifiedQuery || r.Currency != "CNY" {
			return false
		}
		amount = r.PaidOrderAmount
	}
	value, err := decimal.NewFromString(amount)
	return err == nil && value.IsPositive()
}
