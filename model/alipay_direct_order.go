package model

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"net/url"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/shopspring/decimal"
	"gorm.io/gorm"
)

const (
	AlipayDirectKindWallet        = "wallet"
	AlipayDirectKindSubscription  = "subscription"
	AlipayDirectStatusPending     = "pending"
	AlipayDirectStatusPaid        = "paid_awaiting_delivery"
	AlipayDirectStatusDelivered   = "delivered"
	AlipayDirectStatusClosed      = "closed"
	alipayDirectMethod            = "alipay"
	alipayDirectQueryLeaseSeconds = 25 // Longer than the reconciliation request deadline.
)

type AlipayDirectOrderInput struct {
	UserId         int
	RequestKey     string
	Kind           string
	InputAmount    int64
	AmountFen      int64
	Price          string // The production quote's configuration snapshot.
	MinTopUp       int64
	WalletQuota    int
	WalletAmount   int64
	PlanId         int
	RewardBasisUSD *decimal.Decimal
	PreferPage     bool
	Sandbox        bool
	MerchantId     int // Sandbox checkout is explicitly bound to a test merchant.
	ExpiresAt      int64
	NotifyURL      string
	ReturnURL      string
}

type AlipayDirectOrder struct {
	Id               int     `json:"id"`
	TradeNo          string  `json:"trade_no" gorm:"size:64;not null;uniqueIndex"`
	UserId           int     `json:"user_id" gorm:"not null;uniqueIndex:uq_alipay_direct_request,priority:1;index:idx_alipay_direct_plan,priority:1"`
	RequestHash      string  `json:"-" gorm:"size:64;not null;uniqueIndex:uq_alipay_direct_request,priority:2"`
	Kind             string  `json:"kind" gorm:"size:16;not null"`
	InputAmount      int64   `json:"input_amount"`
	MerchantId       int     `json:"merchant_id" gorm:"not null;index"`
	RevisionId       int     `json:"-" gorm:"not null"`
	SellerBudgetId   int     `json:"-" gorm:"not null;index:idx_alipay_direct_budget,priority:1"`
	AppId            string  `json:"-" gorm:"size:32;not null"`
	SellerId         string  `json:"-" gorm:"size:32;not null"`
	Sandbox          bool    `json:"sandbox" gorm:"not null"`
	Mode             string  `json:"mode" gorm:"size:16;not null"`
	PreferPage       bool    `json:"prefer_page"`
	AmountFen        int64   `json:"amount_fen" gorm:"not null"`
	WalletQuota      int     `json:"wallet_quota"`
	WalletAmount     int64   `json:"-"`
	PlanId           int     `json:"plan_id" gorm:"index:idx_alipay_direct_plan,priority:2"`
	PlanSnapshot     string  `json:"-" gorm:"type:text"`
	RewardBasisUSD   string  `json:"-" gorm:"size:64"`
	RewardQuota      int     `json:"-"`
	CreatedAt        int64   `json:"created_at" gorm:"autoCreateTime:false"`
	ExpiresAt        int64   `json:"expires_at" gorm:"not null;index:idx_alipay_direct_recon,priority:2"`
	NotifyURL        string  `json:"-" gorm:"size:2048"`
	ReturnURL        string  `json:"-" gorm:"size:2048"`
	Status           string  `json:"status" gorm:"size:32;not null;index:idx_alipay_direct_budget,priority:2;index:idx_alipay_direct_recon,priority:1"`
	PaidAt           int64   `json:"paid_at" gorm:"index:idx_alipay_direct_budget,priority:3"`
	PaidVerifiedAt   int64   `json:"-" gorm:"not null;default:0"` // Observed sandbox payment with unknown provider time.
	DeliveredAt      int64   `json:"delivered_at"`
	ClosedAt         int64   `json:"closed_at"`
	ProviderTradeNo  string  `json:"-" gorm:"size:64;index"`
	ProviderTradeKey *string `json:"-" gorm:"size:64;uniqueIndex"`
	PaymentSource    string  `json:"-" gorm:"size:32"`
	PaymentEventId   string  `json:"-" gorm:"size:255"`
	ReceiptAmount    string  `json:"-" gorm:"size:64"`
	BuyerPayAmount   string  `json:"-" gorm:"size:64"`
	QRCode           string  `json:"-" gorm:"type:text"`
	NeedsReview      bool    `json:"needs_review"`
	RefundFen        int64   `json:"refund_fen"`
	RefundVerifiedAt int64   `json:"refund_verified_at"`
	RefundSource     string  `json:"-" gorm:"size:32"`
	RefundEventId    string  `json:"-" gorm:"size:255"`
	LastReviewAt     int64   `json:"-"`
	NextCheckAt      int64   `json:"next_check_at" gorm:"index"`
	CheckLeaseUntil  int64   `json:"-" gorm:"not null;default:0"`
}

func alipayDirectRequestHash(requestKey string) (string, error) {
	if len(requestKey) < 1 || len(requestKey) > 128 || strings.TrimSpace(requestKey) != requestKey {
		return "", ErrAlipayDirectInvalidOrder
	}
	for _, c := range requestKey {
		if c < '!' || c > '~' {
			return "", ErrAlipayDirectInvalidOrder
		}
	}
	return fmt.Sprintf("%x", sha256.Sum256([]byte(requestKey))), nil
}

func GetAlipayDirectOrder(tradeNo string) (*AlipayDirectOrder, error) {
	var order AlipayDirectOrder
	if err := DB.Take(&order, "trade_no = ?", tradeNo).Error; err != nil {
		return nil, err
	}
	return &order, nil
}

func GetAlipayDirectOrderByRequest(userID int, requestKey string) (*AlipayDirectOrder, error) {
	hash, err := alipayDirectRequestHash(requestKey)
	if err != nil || userID <= 0 {
		return nil, ErrAlipayDirectInvalidOrder
	}
	var order AlipayDirectOrder
	if err = DB.Take(&order, "user_id = ? AND request_hash = ?", userID, hash).Error; err != nil {
		return nil, err
	}
	return &order, nil
}

func (o AlipayDirectOrder) HasVerifiedPayment() bool {
	return o.PaidAt > 0 || (o.Sandbox && o.PaidVerifiedAt > 0)
}

func (o AlipayDirectOrder) MatchesRequest(in AlipayDirectOrderInput) bool {
	return o.UserId == in.UserId && o.Kind == in.Kind && o.InputAmount == in.InputAmount && o.PlanId == in.PlanId &&
		o.PreferPage == in.PreferPage && o.Sandbox == in.Sandbox && (!o.Sandbox || o.MerchantId == in.MerchantId)
}

func ReserveAlipayDirectOrder(in AlipayDirectOrderInput) (*AlipayDirectOrder, error) {
	hash, err := alipayDirectRequestHash(in.RequestKey)
	if err != nil || in.UserId <= 0 || in.InputAmount < 0 || in.InputAmount > common.MaxWalletQuota ||
		in.Sandbox && in.MerchantId <= 0 || !in.Sandbox && in.MerchantId != 0 {
		return nil, ErrAlipayDirectInvalidOrder
	}
	switch in.Kind {
	case AlipayDirectKindWallet:
		if in.PlanId != 0 {
			return nil, ErrAlipayDirectInvalidOrder
		}
	case AlipayDirectKindSubscription:
		if in.PlanId <= 0 || in.InputAmount != 0 || in.WalletQuota != 0 || in.WalletAmount != 0 {
			return nil, ErrAlipayDirectInvalidOrder
		}
	default:
		return nil, ErrAlipayDirectInvalidOrder
	}
	var order AlipayDirectOrder
	err = DB.Transaction(func(tx *gorm.DB) error {
		settings, err := lockAlipayDirectConfiguration(tx)
		if err != nil {
			return err
		}
		err = tx.Take(&order, "user_id = ? AND request_hash = ?", in.UserId, hash).Error
		if err == nil {
			if !order.MatchesRequest(in) || (in.InputAmount == 0 && in.Kind == AlipayDirectKindWallet && (in.AmountFen != order.AmountFen || in.WalletQuota != order.WalletQuota)) {
				return ErrAlipayDirectConflict
			}
			return nil
		}
		if !errors.Is(err, gorm.ErrRecordNotFound) {
			return err
		}
		if !in.Sandbox {
			if !settings.Enabled {
				return ErrAlipayDirectUnavailable
			}
			if in.Price != settings.Price || in.MinTopUp != settings.MinTopUp {
				return ErrAlipayDirectConflict
			}
		}
		if !PaymentCredentialKeyConfigured() {
			return ErrPaymentCredentialKey
		}
		now := common.GetTimestamp()
		if in.AmountFen < 1 || in.AmountFen > maxAlipayDirectFen || in.ExpiresAt <= now || in.ExpiresAt > now+86400 {
			return ErrAlipayDirectInvalidOrder
		}
		for _, address := range []string{in.NotifyURL, in.ReturnURL} {
			if in.Sandbox && address == "" {
				continue
			}
			parsed, err := url.Parse(address)
			if len(address) > 2048 || err != nil || parsed.Scheme != "https" || parsed.Hostname() == "" || parsed.User != nil || parsed.Fragment != "" || parsed.RawQuery != "" {
				return ErrAlipayDirectInvalidOrder
			}
		}
		order = AlipayDirectOrder{
			UserId: in.UserId, RequestHash: hash, Kind: in.Kind, InputAmount: in.InputAmount, AmountFen: in.AmountFen,
			WalletQuota: in.WalletQuota, WalletAmount: in.WalletAmount, PlanId: in.PlanId, PreferPage: in.PreferPage,
			Sandbox: in.Sandbox, MerchantId: in.MerchantId, CreatedAt: now, ExpiresAt: in.ExpiresAt, Status: AlipayDirectStatusPending,
			NotifyURL: in.NotifyURL, ReturnURL: in.ReturnURL, NextCheckAt: now + int64(settings.EffectiveQueryDelayMinutes())*60,
		}
		if in.Sandbox {
			order.WalletQuota, order.WalletAmount = 0, 0
		} else if in.Kind == AlipayDirectKindWallet {
			if in.WalletAmount < 0 || in.WalletAmount > common.MaxWalletQuota {
				return ErrAlipayDirectInvalidOrder
			}
			maxCurrent, err := topUpQuotaMaxCurrent(in.WalletQuota)
			if err != nil {
				return err
			}
			var user User
			if err = tx.Select("id", "quota").Take(&user, in.UserId).Error; err != nil {
				return err
			}
			if user.Quota > maxCurrent {
				return ErrTopUpQuotaLimitExceeded
			}
		} else if err = freezeAlipayDirectPlan(tx, &order, in.RewardBasisUSD); err != nil {
			return err
		}
		if err = routeAlipayDirectOrder(tx, &order); err != nil {
			return err
		}
		var nonce [15]byte
		if _, err = rand.Read(nonce[:]); err != nil {
			return err
		}
		order.TradeNo = "AD" + hex.EncodeToString(nonce[:])
		if err = tx.Create(&order).Error; err != nil {
			return err
		}
		if order.Sandbox {
			return nil
		}
		if order.Kind == AlipayDirectKindWallet {
			return tx.Create(&TopUp{UserId: order.UserId, TradeNo: order.TradeNo, Amount: order.WalletAmount,
				Money: alipayDirectYuan(order.AmountFen).InexactFloat64(), PaymentMethod: alipayDirectMethod,
				PaymentProvider: PaymentProviderAlipayDirect, CreateTime: now, Status: common.TopUpStatusPending}).Error
		}
		return tx.Create(&SubscriptionOrder{UserId: order.UserId, TradeNo: order.TradeNo, PlanId: order.PlanId,
			Money: alipayDirectYuan(order.AmountFen).InexactFloat64(), PaymentMethod: alipayDirectMethod,
			PaymentProvider: PaymentProviderAlipayDirect, CreateTime: now, Status: common.TopUpStatusPending}).Error
	}, annualLevelWriteOptions())
	if err != nil {
		return nil, err
	}
	return &order, nil
}

func alipayDirectYuan(fen int64) decimal.Decimal { return decimal.New(fen, -2) }

func freezeAlipayDirectPlan(tx *gorm.DB, order *AlipayDirectOrder, basis *decimal.Decimal) error {
	var plan SubscriptionPlan
	if err := tx.Take(&plan, order.PlanId).Error; err != nil {
		return err
	}
	if !plan.Enabled || !strings.EqualFold(plan.Currency, "USD") || !finiteCreditNumber(plan.PriceAmount, 0.000001, 10000) ||
		basis == nil || !basis.Equal(decimal.NewFromFloat(plan.PriceAmount)) || !finiteCreditNumber(common.QuotaPerUnit, 0.000001, float64(common.MaxWalletQuota)) {
		return ErrAlipayDirectInvalidOrder
	}
	if plan.MaxPurchasePerUser > 0 {
		var purchased, reserved int64
		if err := tx.Model(&UserSubscription{}).Where("user_id = ? AND plan_id = ?", order.UserId, order.PlanId).Count(&purchased).Error; err != nil {
			return err
		}
		if err := tx.Model(&AlipayDirectOrder{}).Where("user_id = ? AND plan_id = ? AND sandbox = ? AND status IN ?", order.UserId, order.PlanId, false,
			[]string{AlipayDirectStatusPending, AlipayDirectStatusPaid}).Count(&reserved).Error; err != nil {
			return err
		}
		if purchased+reserved >= int64(plan.MaxPurchasePerUser) {
			return common.NewMessage("Purchase limit for this plan has been reached")
		}
	}
	if end, err := calcPlanEndTime(time.Unix(order.CreatedAt, 0), &plan); err != nil || end <= order.CreatedAt || plan.TotalAmount < 0 || plan.TotalAmount > common.MaxWalletQuota {
		return ErrAlipayDirectInvalidOrder
	}
	plan.NormalizeDefaults()
	// External product identifiers belong to provider configuration, not to delivery.
	plan.StripePriceId, plan.CreemProductId, plan.WaffoPancakeProductId = "", "", ""
	data, err := common.Marshal(plan)
	if err != nil {
		return err
	}
	order.PlanSnapshot, order.RewardBasisUSD = string(data), basis.String()
	order.RewardQuota, err = common.WalletQuotaFromDecimalStrict(basis.Mul(decimal.NewFromFloat(common.QuotaPerUnit)))
	return err
}

// A sandbox query can verify payment while its provider payment time is unknown.
// Count that payment against today's sandbox capacity using the verification time.
const alipayDirectPaidDuring = "(paid_at BETWEEN ? AND ? OR (sandbox = ? AND paid_at = 0 AND paid_verified_at BETWEEN ? AND ?))"

func alipayDirectDayStart(at int64) int64 {
	beijing := time.Unix(at, 0).In(time.FixedZone("Beijing", 8*3600))
	return time.Date(beijing.Year(), beijing.Month(), beijing.Day(), 0, 0, 0, 0, beijing.Location()).Unix()
}

func routeAlipayDirectOrder(tx *gorm.DB, order *AlipayDirectOrder) error {
	var merchants []AlipayDirectMerchant
	pageFirst, otherFirst := 1, 0
	if order.PreferPage {
		pageFirst, otherFirst = 0, 1
	}
	query := tx.Where("enabled = ? AND archived = ? AND sandbox = ? AND (max_order_fen = 0 OR max_order_fen >= ?) AND (mode <> ? OR embedded_verified = ?)",
		true, false, order.Sandbox, order.AmountFen, AlipayDirectModeEmbedded, true)
	if order.Sandbox {
		query = query.Where("id = ?", order.MerchantId)
	}
	if err := query.Order(fmt.Sprintf("CASE WHEN mode = 'page' THEN %d ELSE %d END, priority, id", pageFirst, otherFirst)).Find(&merchants).Error; err != nil {
		return err
	}
	dayStart := alipayDirectDayStart(order.CreatedAt)
	blockedSellers := make(map[int]bool)
	for _, merchant := range merchants {
		if blockedSellers[merchant.SellerBudgetId] || merchant.RevisionId == 0 {
			continue
		}
		var budget alipayDirectSellerBudget
		if err := lockForUpdate(tx).Take(&budget, merchant.SellerBudgetId).Error; err != nil {
			return err
		}
		if budget.DailyLimitFen > 0 {
			var used int64
			if err := tx.Model(&AlipayDirectOrder{}).Select("COALESCE(SUM(amount_fen), 0)").
				Where("seller_budget_id = ? AND (status = ? OR "+alipayDirectPaidDuring+")", budget.Id,
					AlipayDirectStatusPending, dayStart, dayStart+86399, true, dayStart, dayStart+86399).Scan(&used).Error; err != nil {
				return err
			}
			if used > budget.DailyLimitFen-order.AmountFen {
				blockedSellers[budget.Id] = true
				continue
			}
		}
		var revision AlipayDirectCredentials
		if err := tx.Take(&revision, merchant.RevisionId).Error; err != nil {
			return err
		}
		if revision.MerchantId != merchant.Id || revision.AppId != merchant.AppId || revision.SellerId != merchant.SellerId ||
			revision.Sandbox != merchant.Sandbox || revision.decrypt() != nil {
			continue
		}
		order.MerchantId, order.RevisionId, order.SellerBudgetId = merchant.Id, revision.Id, budget.Id
		order.AppId, order.SellerId, order.Mode = revision.AppId, revision.SellerId, merchant.Mode
		return nil
	}
	return ErrAlipayDirectUnavailable
}

// The seller budget row fences payment, closure and reservation on every SQL
// dialect. SQLite acquires its writer lock before the initial read.
func lockAlipayDirectOrder(tx *gorm.DB, tradeNo string) (*AlipayDirectOrder, error) {
	if common.UsingMainDatabase(common.DatabaseTypeSQLite) {
		if err := tx.Model(&AlipayDirectOrder{}).Where("trade_no = ?", tradeNo).UpdateColumn("status", gorm.Expr("status")).Error; err != nil {
			return nil, err
		}
	}
	var order AlipayDirectOrder
	if err := tx.Select("id", "seller_budget_id").Take(&order, "trade_no = ?", tradeNo).Error; err != nil {
		return nil, err
	}
	var budget alipayDirectSellerBudget
	if err := lockForUpdate(tx).Select("id").Take(&budget, order.SellerBudgetId).Error; err != nil {
		return nil, err
	}
	if err := lockForUpdate(tx).Take(&order, order.Id).Error; err != nil {
		return nil, err
	}
	return &order, nil
}

func SaveAlipayDirectQRCode(tradeNo, code string) error {
	if strings.TrimSpace(code) == "" || len(code) > 4096 {
		return ErrAlipayDirectInvalidOrder
	}
	return DB.Transaction(func(tx *gorm.DB) error {
		order, err := lockAlipayDirectOrder(tx, tradeNo)
		if err != nil {
			return err
		}
		if order.Status != AlipayDirectStatusPending || order.RefundFen > 0 || order.Mode == AlipayDirectModePage {
			return ErrAlipayDirectConflict
		}
		if order.QRCode != "" {
			if order.QRCode == code {
				return nil
			}
			return ErrAlipayDirectConflict
		}
		return tx.Model(order).Update("qr_code", code).Error
	}, annualLevelWriteOptions())
}

func ListAlipayDirectOrders(merchantID int, status, tradeNo string, limit int) ([]AlipayDirectOrder, error) {
	orders := make([]AlipayDirectOrder, 0)
	query := DB.Model(&AlipayDirectOrder{})
	if merchantID > 0 {
		query = query.Where("merchant_id = ?", merchantID)
	}
	if status == "review" {
		query = query.Where("needs_review = ?", true)
	} else if status != "" {
		query = query.Where("status = ?", status)
	}
	if tradeNo != "" {
		query = query.Where("trade_no = ? OR provider_trade_no = ?", tradeNo, tradeNo)
	}
	err := query.Order("id DESC").Limit(min(max(1, limit), 200)).Find(&orders).Error
	return orders, err
}

func dueAlipayDirectOrders(db *gorm.DB, now int64) *gorm.DB {
	return db.Where("next_check_at <= ? AND refund_fen = 0", now).
		Where("(status = ? OR (status = ? AND check_lease_until <= ?))", AlipayDirectStatusPaid, AlipayDirectStatusPending, now)
}

func ListAlipayDirectOrdersForReconciliation(now int64, limit int) ([]AlipayDirectOrder, error) {
	var orders []AlipayDirectOrder
	err := dueAlipayDirectOrders(DB, now).Order("next_check_at, expires_at, id").Limit(min(max(1, limit), 200)).Find(&orders).Error
	return orders, err
}

func ScheduleAlipayDirectOrderCheck(order *AlipayDirectOrder, now, next int64) (bool, error) {
	if now <= 0 || next <= now {
		return false, ErrAlipayDirectInvalidOrder
	}
	updates := map[string]any{"next_check_at": next}
	if order.Status == AlipayDirectStatusPending {
		updates["check_lease_until"] = now + alipayDirectQueryLeaseSeconds
	}
	result := dueAlipayDirectOrders(DB.Model(&AlipayDirectOrder{}), now).
		Where("trade_no = ? AND status = ?", order.TradeNo, order.Status).Updates(updates)
	return result.RowsAffected == 1, result.Error
}

// ClaimAlipayDirectManualQuery shares the provider query lease with the automatic
// worker while leaving the order's automatic schedule in place.
func ClaimAlipayDirectManualQuery(order *AlipayDirectOrder, now int64) (bool, error) {
	if order.Status != AlipayDirectStatusPending && order.Status != AlipayDirectStatusClosed {
		return false, ErrAlipayDirectInvalidOrder
	}
	result := DB.Model(&AlipayDirectOrder{}).
		Where("trade_no = ? AND status = ? AND refund_fen = 0 AND check_lease_until <= ?", order.TradeNo, order.Status, now).
		Update("check_lease_until", now+alipayDirectQueryLeaseSeconds)
	return result.RowsAffected == 1, result.Error
}

func MarkAlipayDirectOrderNeedsReview(tradeNo string) error {
	return DB.Model(&AlipayDirectOrder{}).Where("trade_no = ?", tradeNo).
		Updates(map[string]any{"needs_review": true, "last_review_at": common.GetTimestamp()}).Error
}

// Only a provider-verified terminal unpayable result may close a reservation.
// A later authenticated payment is still accepted and retained as a separate fact.
func CloseAlipayDirectOrder(tradeNo string) error {
	return DB.Transaction(func(tx *gorm.DB) error {
		order, err := lockAlipayDirectOrder(tx, tradeNo)
		if err != nil || order.Status != AlipayDirectStatusPending || order.RefundFen > 0 {
			return err
		}
		now := common.GetTimestamp()
		if err = tx.Model(order).Updates(map[string]any{"status": AlipayDirectStatusClosed, "closed_at": now, "needs_review": false}).Error; err != nil || order.Sandbox {
			return err
		}
		var legacy any = &TopUp{}
		if order.Kind == AlipayDirectKindSubscription {
			legacy = &SubscriptionOrder{}
		}
		return tx.Model(legacy).Where("trade_no = ? AND payment_provider = ? AND status = ?", tradeNo, PaymentProviderAlipayDirect, common.TopUpStatusPending).
			Updates(map[string]any{"status": common.TopUpStatusExpired, "complete_time": now}).Error
	}, annualLevelWriteOptions())
}
