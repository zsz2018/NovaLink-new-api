package model

import (
	"errors"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/shopspring/decimal"
)

var ErrUserReferralConflict = errors.New("referral operation changed or request ID was reused; reload before retrying")

const (
	UserWithdrawalPending   = "pending"
	UserWithdrawalPaying    = "paying"
	UserWithdrawalPaid      = "paid"
	UserWithdrawalCancelled = "cancelled"
	UserWithdrawalRejected  = "rejected"
	UserReferralPending     = "pending"
	UserReferralAvailable   = "available"
	UserReferralReversed    = "reversed"

	UserReferralModeOff          = "off"
	UserReferralBasisPurchase    = "purchase"
	UserReferralBasisConsumption = "consumption"
	UserReferralContribution     = "contribution"
)

type UserReferralConfig struct {
	Mode              string `json:"mode,omitempty"`
	Enabled           bool   `json:"enabled"`
	EffectiveFrom     int64  `json:"effective_from"`
	ModeEffectiveFrom int64  `json:"mode_effective_from,omitempty"`
}

type UserWithdrawalConfig struct {
	Enabled           bool  `json:"enabled"`
	MinQuota          int   `json:"min_quota"`
	MaxQuota          int   `json:"max_quota"`
	AmountOptions     []int `json:"amount_options"`
	AllowCustomAmount bool  `json:"allow_custom_amount"`
}

type UserReferralAccount struct {
	UserID           int `json:"user_id" gorm:"primaryKey;autoIncrement:false"`
	AvailableQuota   int `json:"available_quota" gorm:"type:bigint"`
	FrozenQuota      int `json:"frozen_quota" gorm:"type:bigint"`
	EarnedQuota      int `json:"earned_quota" gorm:"type:bigint"`
	TransferredQuota int `json:"transferred_quota" gorm:"type:bigint"`
	PaidQuota        int `json:"paid_quota" gorm:"type:bigint"`
	RecoveryQuota    int `json:"recovery_quota" gorm:"type:bigint"`
}

type UserReferralOverview struct {
	Account         UserReferralAccount  `json:"account"`
	Policy          UserWithdrawalConfig `json:"policy"`
	ExchangeRate    string               `json:"exchange_rate"`
	QuotaPerUnit    float64              `json:"quota_per_unit"`
	PendingQuota    int                  `json:"pending_quota"`
	CommissionBasis string               `json:"commission_basis"`
}

type UserWithdrawalQuote struct {
	Quota         int    `json:"quota"`
	AmountCNY     string `json:"amount_cny"`
	ExchangeRate  string `json:"exchange_rate"`
	ConfigVersion int64  `json:"config_version"`
}

type UserWithdrawalRequest struct {
	RequestID     string `json:"request_id"`
	Quota         int    `json:"quota"`
	ConfigVersion int64  `json:"config_version"`
	ExchangeRate  string `json:"exchange_rate"`
	AmountCNY     string `json:"amount_cny"`
	Method        string `json:"method"`
	PayeeName     string `json:"payee_name"`
	PayeeAccount  string `json:"payee_account"`
}

func (request *UserWithdrawalRequest) Normalize() error {
	request.RequestID = strings.TrimSpace(request.RequestID)
	request.Method = strings.ToLower(strings.TrimSpace(request.Method))
	request.PayeeName = strings.TrimSpace(request.PayeeName)
	request.PayeeAccount = strings.TrimSpace(request.PayeeAccount)
	request.AmountCNY = strings.TrimSpace(request.AmountCNY)
	request.ExchangeRate = strings.TrimSpace(request.ExchangeRate)
	if request.RequestID == "" || len(request.RequestID) > 128 || request.Quota <= 0 || request.Quota > common.MaxWalletQuota || request.ConfigVersion < 0 || (request.Method != "alipay" && request.Method != "wechat") || request.PayeeName == "" || len(request.PayeeName) > 128 || request.PayeeAccount == "" || len(request.PayeeAccount) > 255 || len(request.AmountCNY) > 64 || len(request.ExchangeRate) > 64 || strings.ContainsAny(request.PayeeName+request.PayeeAccount, "\r\n\x00") {
		return common.NewMessage("Invalid withdrawal request")
	}
	rate, err := decimal.NewFromString(request.ExchangeRate)
	if err != nil || !rate.IsPositive() || rate.Exponent() < -32 || rate.Exponent() > 15 {
		return common.NewMessage("Invalid withdrawal exchange rate")
	}
	amount, err := decimal.NewFromString(request.AmountCNY)
	if err != nil || !amount.IsPositive() || amount.Exponent() < -2 || amount.Exponent() > 40 {
		return common.NewMessage("Invalid withdrawal amount")
	}
	request.ExchangeRate, request.AmountCNY = rate.String(), amount.StringFixed(2)
	return nil
}

type UserWithdrawal struct {
	ID               int64  `json:"id" gorm:"primaryKey"`
	UserID           int    `json:"user_id" gorm:"uniqueIndex:idx_user_withdrawal_request,priority:1;index"`
	RequestID        string `json:"request_id" gorm:"type:varchar(128);uniqueIndex:idx_user_withdrawal_request,priority:2"`
	Quota            int    `json:"quota" gorm:"type:bigint"`
	AmountCNY        string `json:"amount_cny" gorm:"type:varchar(64)"`
	ExchangeRate     string `json:"exchange_rate" gorm:"type:varchar(64)"`
	ConfigVersion    int64  `json:"config_version"`
	Method           string `json:"method" gorm:"type:varchar(16)"`
	PayeeName        string `json:"payee_name" gorm:"type:varchar(128)"`
	PayeeAccount     string `json:"payee_account" gorm:"type:varchar(255)"`
	Status           string `json:"status" gorm:"type:varchar(16);index"`
	Version          int64  `json:"version"`
	AssignedTo       int    `json:"assigned_to"`
	CreatedAt        int64  `json:"created_at"`
	UpdatedAt        int64  `json:"updated_at"`
	PaidAt           int64  `json:"paid_at"`
	PaymentReference string `json:"payment_reference" gorm:"type:varchar(128)"`
	Reason           string `json:"reason" gorm:"type:varchar(200)"`
}

type UserWithdrawalAction struct {
	Action           string `json:"action"`
	Version          int64  `json:"version"`
	Reason           string `json:"reason"`
	PaymentReference string `json:"payment_reference"`
}

func (change *UserWithdrawalAction) Normalize() error {
	change.Action = strings.ToLower(strings.TrimSpace(change.Action))
	change.Reason = strings.TrimSpace(change.Reason)
	change.PaymentReference = strings.TrimSpace(change.PaymentReference)
	if change.Version < 1 || len(change.Reason) > 200 || len(change.PaymentReference) > 128 || strings.ContainsAny(change.PaymentReference, "\r\n\x00") {
		return common.NewMessage("Invalid withdrawal action")
	}
	switch change.Action {
	case "claim", "cancel":
	case "pay":
		if change.PaymentReference == "" {
			return common.NewMessage("Payment reference is required")
		}
	case "reject":
		if change.Reason == "" {
			return common.NewMessage("A reason is required to reject a withdrawal")
		}
	default:
		return common.NewMessage("Invalid withdrawal action")
	}
	return nil
}

// The event table retains legacy purchase cashback, new purchase-only level
// contributions, and consumption snapshots frozen at durable wallet settlement.
type UserReferralPurchaseEvent struct {
	ID                        int64   `json:"id" gorm:"primaryKey"`
	WalletLotID               int64   `json:"wallet_lot_id,omitempty" gorm:"not null;default:0;index"`
	CutoverID                 int64   `json:"cutover_id,omitempty" gorm:"not null;default:0"`
	SourceKey                 string  `json:"source_key" gorm:"type:varchar(128);uniqueIndex"`
	UserID                    int     `json:"user_id" gorm:"index:idx_referral_event_order,priority:1"`
	RelatedUserID             int     `json:"related_user_id" gorm:"index"`
	Basis                     string  `json:"basis" gorm:"type:varchar(16);not null;default:purchase"`
	PurchaseQuota             int     `json:"purchase_quota" gorm:"type:bigint"`
	ReversedPurchaseQuota     int     `json:"reversed_purchase_quota" gorm:"type:bigint;not null;default:0"`
	EligibleConsumptionQuota  int     `json:"eligible_consumption_quota" gorm:"type:bigint;not null;default:0"`
	ReversedConsumptionQuota  int     `json:"reversed_consumption_quota" gorm:"type:bigint;not null;default:0"`
	PolicyJSON                string  `json:"-" gorm:"type:text"`
	PolicyVersion             int64   `json:"policy_version"`
	LevelID                   string  `json:"level_id" gorm:"type:varchar(64)"`
	Percentage                float64 `json:"percentage"`
	DelaySeconds              int64   `json:"delay_seconds"`
	PendingUsageReversalQuota int     `json:"-" gorm:"type:bigint;not null;default:0"`
	Processed                 bool    `json:"processed" gorm:"index:idx_referral_event_order,priority:2"`
	CreatedAt                 int64   `json:"created_at"`
}

type UserReferralReward struct {
	ID                       int64   `json:"id" gorm:"primaryKey"`
	WalletLotID              int64   `json:"wallet_lot_id,omitempty" gorm:"not null;default:0;index"`
	CutoverID                int64   `json:"cutover_id,omitempty" gorm:"not null;default:0"`
	UserID                   int     `json:"user_id" gorm:"index"`
	RelatedUserID            int     `json:"related_user_id" gorm:"index"`
	SourceKey                string  `json:"source_key" gorm:"type:varchar(128);uniqueIndex"`
	Basis                    string  `json:"basis" gorm:"type:varchar(16);not null;default:purchase"`
	PurchaseQuota            int     `json:"purchase_quota" gorm:"type:bigint"`
	EligibleConsumptionQuota int     `json:"eligible_consumption_quota" gorm:"type:bigint;not null;default:0"`
	ReversedConsumptionQuota int     `json:"reversed_consumption_quota" gorm:"type:bigint;not null;default:0"`
	Quota                    int     `json:"quota" gorm:"type:bigint"`
	Percentage               float64 `json:"percentage"`
	LevelID                  string  `json:"level_id" gorm:"type:varchar(64)"`
	PolicyVersion            int64   `json:"policy_version"`
	Status                   string  `json:"status" gorm:"type:varchar(16);index"`
	DueAt                    int64   `json:"due_at" gorm:"index"`
	ReleaseRetryAt           int64   `json:"-" gorm:"not null;default:0"`
	CreatedAt                int64   `json:"created_at"`
	ReleasedAt               int64   `json:"released_at"`
	Version                  int64   `json:"version"`
	ReversedQuota            int     `json:"reversed_quota" gorm:"type:bigint"`
	ReversedPurchaseQuota    int     `json:"reversed_purchase_quota" gorm:"type:bigint"`
}

// A separate row provides the per-inviter worker/reversal sequence without ever
// locking the inviter from a buyer's recharge transaction.
type UserReferralSequence struct {
	UserID int `gorm:"primaryKey;autoIncrement:false"`
}

// Entries are immutable primary-database audit and idempotency facts. Quota is
// the reward amount. The basis fields record the principal for its operation.
type UserReferralEntry struct {
	ID                       int64  `json:"id" gorm:"primaryKey"`
	UserID                   int    `json:"user_id" gorm:"index"`
	BusinessKey              string `json:"business_key" gorm:"type:varchar(128);uniqueIndex"`
	RequestID                string `json:"request_id" gorm:"type:varchar(128)"`
	Kind                     string `json:"kind" gorm:"type:varchar(32)"`
	RelatedID                int64  `json:"related_id"`
	ActorID                  int    `json:"actor_id"`
	Quota                    int    `json:"quota" gorm:"type:bigint"`
	PurchaseQuota            int    `json:"purchase_quota" gorm:"type:bigint"`
	EligibleConsumptionQuota int    `json:"eligible_consumption_quota" gorm:"type:bigint;not null;default:0"`
	Version                  int64  `json:"version"`
	Reason                   string `json:"reason" gorm:"type:varchar(200)"`
	CreatedAt                int64  `json:"created_at"`
}

// Empty pending references do not participate in uniqueness. A reference is
// inserted here only when the paid transition commits, on every SQL dialect.
type UserWithdrawalPayment struct {
	PaymentReference string `json:"payment_reference" gorm:"type:varchar(128);primaryKey"`
	WithdrawalID     int64  `json:"withdrawal_id" gorm:"uniqueIndex"`
	CreatedAt        int64  `json:"created_at"`
}
