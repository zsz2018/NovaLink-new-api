package model

import (
	"errors"
	"fmt"
	"math"

	"github.com/QuantumNous/new-api/common"
	"github.com/shopspring/decimal"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

const annualLevelLifetime int64 = 365 * 86400

type UserLevelContribution struct {
	TopUpID     int   `gorm:"primaryKey;autoIncrement:false"`
	UserID      int   `gorm:"not null;index:idx_level_contribution_window,priority:1"`
	BuyerID     int   `gorm:"not null"`
	ReceiptID   int64 `gorm:"not null"`
	Quota       int   `gorm:"type:bigint;not null"`
	CreditedAt  int64 `gorm:"not null"`
	EffectiveAt int64 `gorm:"not null"`
	ExpiresAt   int64 `gorm:"not null;index:idx_level_contribution_window,priority:2"`
}

type UserLevelContributionCorrection struct {
	BusinessKey string `gorm:"primaryKey;type:varchar(128)"`
	TopUpID     int    `gorm:"not null;index:idx_level_correction_time,priority:1"`
	Quota       int    `gorm:"type:bigint;not null"`
	EffectiveAt int64  `gorm:"not null;index:idx_level_correction_time,priority:2"`
}

type annualLevelSeed struct {
	contributions []UserLevelContribution
	corrections   []UserLevelContributionCorrection
}

func annualLevelQuotaWithTx(tx *gorm.DB, userID int, at int64) (int, error) {
	return annualLevelWindowQuota(tx, userID, at, false, false, nil)
}

func annualLevelWindowQuota(tx *gorm.DB, userID int, at int64, boundary, readOnly bool, seed *annualLevelSeed) (int, error) {
	// A review is the first event of its January 1 second. Purchases and
	// corrections recorded in that second belong to the new year's activity.
	effectiveThrough := at
	if boundary {
		effectiveThrough--
	}
	read := tx
	if !readOnly {
		read = lockForUpdate(tx).Session(&gorm.Session{})
	}
	var facts []UserLevelContribution
	if err := read.Where("user_id = ? AND expires_at > ? AND effective_at <= ?", userID, at, effectiveThrough).Find(&facts).Error; err != nil {
		return 0, err
	}
	if seed != nil {
		seen := make(map[int]struct{}, len(facts))
		for _, fact := range facts {
			seen[fact.TopUpID] = struct{}{}
		}
		for _, fact := range seed.contributions {
			if _, exists := seen[fact.TopUpID]; !exists && fact.ExpiresAt > at && fact.EffectiveAt <= effectiveThrough {
				facts = append(facts, fact)
			}
		}
	}
	ids := make([]int, 0, len(facts))
	net := make(map[int]int, len(facts))
	for _, fact := range facts {
		ids = append(ids, fact.TopUpID)
		net[fact.TopUpID] = max(0, min(fact.Quota, common.MaxWalletQuota))
	}
	applied := map[string]struct{}{}
	for start := 0; start < len(ids); start += userOperationBatchSize {
		var rows []UserLevelContributionCorrection
		if err := read.Where("top_up_id IN ? AND effective_at <= ?", ids[start:min(start+userOperationBatchSize, len(ids))], effectiveThrough).Find(&rows).Error; err != nil {
			return 0, err
		}
		for _, row := range rows {
			net[row.TopUpID] -= min(net[row.TopUpID], max(0, row.Quota))
			if seed != nil {
				applied[row.BusinessKey] = struct{}{}
			}
		}
	}
	if seed != nil {
		for _, row := range seed.corrections {
			if _, exists := applied[row.BusinessKey]; !exists && row.EffectiveAt <= effectiveThrough {
				net[row.TopUpID] -= min(net[row.TopUpID], max(0, row.Quota))
			}
		}
	}
	var total int
	for _, quota := range net {
		total += min(quota, common.MaxWalletQuota-total)
	}
	return total, nil
}

func newAnnualLevelContribution(purchase UserCreditPurchase, topUp TopUp, receipt PaymentReceipt, at int64) (UserLevelContribution, bool) {
	if topUp.Id <= 0 || topUp.UserId <= 0 || topUp.TradeNo == "" || topUp.Status != common.TopUpStatusSuccess || topUp.CompleteTime <= 0 || topUp.CompleteTime < topUp.CreateTime || topUp.CompleteTime > math.MaxInt64-annualLevelLifetime ||
		purchase.SourceKind != "topup" || purchase.SourceID != topUp.Id || purchase.SourceKey != fmt.Sprintf("topup:%d", topUp.Id) || purchase.UserID != topUp.UserId || purchase.ReferralInviterID <= 0 || purchase.ReferralInviterID == purchase.UserID || purchase.CreditedQuota <= 0 || purchase.CreditedQuota > common.MaxWalletQuota ||
		receipt.ID <= 0 || receipt.TradeNo != topUp.TradeNo || receipt.UserID != topUp.UserId || receipt.OrderKind != "wallet" || receipt.PaymentProvider != topUp.PaymentProvider || receipt.Source == "" || receipt.PaidAt < topUp.CreateTime || receipt.VerifiedAt <= 0 {
		return UserLevelContribution{}, false
	}
	switch topUp.PaymentProvider {
	case PaymentProviderEpay, PaymentProviderStripe, PaymentProviderCreem, PaymentProviderWaffo, PaymentProviderWaffoPancake:
	default:
		return UserLevelContribution{}, false
	}
	amount, err := decimal.NewFromString(receipt.Amount)
	if err != nil || !amount.IsPositive() {
		return UserLevelContribution{}, false
	}
	return UserLevelContribution{TopUpID: topUp.Id, UserID: purchase.ReferralInviterID, BuyerID: purchase.UserID, ReceiptID: receipt.ID,
		Quota: purchase.CreditedQuota, CreditedAt: topUp.CompleteTime, EffectiveAt: max(at, topUp.CompleteTime, receipt.VerifiedAt), ExpiresAt: topUp.CompleteTime + annualLevelLifetime}, true
}

func recordAnnualLevelContributionWithTx(tx *gorm.DB, purchase UserCreditPurchase, topUp TopUp, receipt PaymentReceipt, effectiveAt int64) (bool, error) {
	fact, valid := newAnnualLevelContribution(purchase, topUp, receipt, max(effectiveAt, annualLevelsStartedAt()))
	if !valid {
		return false, nil
	}
	// The order and inviter sequence are held by the caller. Look up the
	// existing fact first, so MySQL clientFoundRows cannot turn a replay into
	// a new promotion opportunity.
	var previous UserLevelContribution
	err := lockForUpdate(tx).Take(&previous, "top_up_id = ?", fact.TopUpID).Error
	if err == nil {
		if previous.BuyerID != fact.BuyerID || previous.UserID != fact.UserID || previous.ReceiptID != fact.ReceiptID || previous.Quota != fact.Quota || previous.CreditedAt != fact.CreditedAt {
			return false, ErrUserReferralConflict
		}
		return false, nil
	}
	if !errors.Is(err, gorm.ErrRecordNotFound) {
		return false, err
	}
	if err := tx.Create(&fact).Error; err != nil {
		return false, err
	}
	// Payment corrections normally require an already verified receipt. Honor
	// any exact durable principal correction predating this annual fact, too.
	var entries []UserReferralEntry
	if err := lockForUpdate(tx).Select("id", "related_id", "kind", "purchase_quota", "created_at").
		Where("kind = ? AND related_id = ? AND user_id = ? AND purchase_quota > 0 AND created_at <= ?",
			userReferralPurchaseRefund, fact.TopUpID, fact.BuyerID, fact.EffectiveAt).Find(&entries).Error; err != nil {
		return false, err
	}
	for _, entry := range entries {
		if entry.Kind != userReferralPurchaseRefund {
			continue
		}
		row := annualLevelCorrection(entry)
		if err := tx.Create(&row).Error; err != nil {
			return false, err
		}
	}
	return fact.ExpiresAt > fact.EffectiveAt, nil
}

// The activation watermarks identify the pre-activation facts even when an
// initial annual assessment and a new purchase share the same timestamp.
func readAnnualLevelSeed(tx *gorm.DB, userID int, epoch UserAnnualLevelEpoch) (*annualLevelSeed, error) {
	seed := &annualLevelSeed{}
	if epoch.LastPurchaseID == 0 || epoch.LastReceiptID == 0 {
		return seed, nil
	}
	var candidates []struct {
		TopUpID       int
		TradeNo       string
		BuyerID       int
		Provider      string
		OrderStatus   string
		OrderCreated  int64
		CreditedAt    int64
		SourceKind    string
		SourceKey     string
		Quota         int
		ReceiptID     int64
		ReceiptTrade  string
		ReceiptKind   string
		ReceiptBuyer  int
		ReceiptVendor string
		ReceiptSource string
		PaidAt        int64
		VerifiedAt    int64
		Amount        string
	}
	if err := tx.Table("user_credit_purchases AS p").
		Select(`o.id AS top_up_id, o.trade_no, o.user_id AS buyer_id, o.payment_provider AS provider, o.status AS order_status, o.create_time AS order_created, o.complete_time AS credited_at,
			p.source_kind, p.source_key, p.credited_quota AS quota, r.id AS receipt_id, r.trade_no AS receipt_trade, r.order_kind AS receipt_kind,
			r.user_id AS receipt_buyer, r.payment_provider AS receipt_vendor, r.source AS receipt_source, r.paid_at, r.verified_at, r.amount`).
		Joins("JOIN top_ups AS o ON o.id = p.source_id AND o.user_id = p.user_id").
		Joins("JOIN payment_receipts AS r ON r.trade_no = o.trade_no AND r.user_id = p.user_id AND r.payment_provider = o.payment_provider").
		Where("p.id <= ? AND p.source_kind = ? AND p.referral_inviter_id = ?", epoch.LastPurchaseID, "topup", userID).
		Where("o.status = ? AND o.complete_time > ? AND o.complete_time <= ?", common.TopUpStatusSuccess, epoch.StartedAt-annualLevelLifetime, epoch.StartedAt).
		Where("r.id <= ? AND r.order_kind = ? AND r.verified_at <= ?", epoch.LastReceiptID, "wallet", epoch.StartedAt).
		Order("o.id").Scan(&candidates).Error; err != nil {
		return nil, err
	}
	buyers := make(map[int]int, len(candidates))
	ids := make([]int, 0, len(candidates))
	for _, c := range candidates {
		order := TopUp{Id: c.TopUpID, UserId: c.BuyerID, TradeNo: c.TradeNo, PaymentProvider: c.Provider, Status: c.OrderStatus, CreateTime: c.OrderCreated, CompleteTime: c.CreditedAt}
		purchase := UserCreditPurchase{SourceKind: c.SourceKind, SourceID: c.TopUpID, SourceKey: c.SourceKey, UserID: c.BuyerID, ReferralInviterID: userID, CreditedQuota: c.Quota}
		receipt := PaymentReceipt{ID: c.ReceiptID, TradeNo: c.ReceiptTrade, UserID: c.ReceiptBuyer, OrderKind: c.ReceiptKind, PaymentProvider: c.ReceiptVendor, Source: c.ReceiptSource, PaidAt: c.PaidAt, VerifiedAt: c.VerifiedAt, Amount: c.Amount}
		if fact, valid := newAnnualLevelContribution(purchase, order, receipt, 0); valid {
			if _, seen := buyers[fact.TopUpID]; seen {
				continue
			}
			seed.contributions = append(seed.contributions, fact)
			buyers[fact.TopUpID] = fact.BuyerID
			ids = append(ids, fact.TopUpID)
		}
	}
	for start := 0; epoch.LastRefundID > 0 && start < len(ids); start += userOperationBatchSize {
		var entries []UserReferralEntry
		if err := tx.Select("id", "related_id", "user_id", "kind", "purchase_quota", "created_at").Where("related_id IN ? AND kind = ? AND id <= ? AND created_at <= ? AND purchase_quota > 0",
			ids[start:min(start+userOperationBatchSize, len(ids))], userReferralPurchaseRefund, epoch.LastRefundID, epoch.StartedAt).Find(&entries).Error; err != nil {
			return nil, err
		}
		for _, entry := range entries {
			if entry.Kind == userReferralPurchaseRefund && entry.UserID == buyers[int(entry.RelatedID)] {
				seed.corrections = append(seed.corrections, annualLevelCorrection(entry))
			}
		}
	}
	return seed, nil
}

func annualLevelCorrection(entry UserReferralEntry) UserLevelContributionCorrection {
	return UserLevelContributionCorrection{BusinessKey: fmt.Sprintf("purchase-refund:%d", entry.ID), TopUpID: int(entry.RelatedID), Quota: entry.PurchaseQuota, EffectiveAt: entry.CreatedAt}
}

func seedAnnualLevelContributionsWithTx(tx *gorm.DB, userID int, epoch UserAnnualLevelEpoch) error {
	seed, err := readAnnualLevelSeed(tx, userID, epoch)
	if err != nil {
		return err
	}
	if len(seed.contributions) > 0 {
		if err = tx.Clauses(clause.OnConflict{Columns: []clause.Column{{Name: "top_up_id"}}, DoNothing: true}).CreateInBatches(seed.contributions, userOperationBatchSize).Error; err != nil {
			return err
		}
	}
	if len(seed.corrections) > 0 {
		return tx.Clauses(clause.OnConflict{Columns: []clause.Column{{Name: "business_key"}}, DoNothing: true}).CreateInBatches(seed.corrections, userOperationBatchSize).Error
	}
	return nil
}

func recordAnnualLevelCorrectionWithTx(tx *gorm.DB, topUpID, quota int, at int64, entryID int64) error {
	var fact UserLevelContribution
	err := lockForUpdate(tx).First(&fact, "top_up_id = ?", topUpID).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	var entry UserReferralEntry
	if err = lockForUpdate(tx).Where("id = ? AND kind = ? AND user_id = ? AND related_id = ?", entryID, userReferralPurchaseRefund, fact.BuyerID, topUpID).Take(&entry).Error; err != nil {
		return err
	}
	if entry.Kind != userReferralPurchaseRefund || quota <= 0 || quota != entry.PurchaseQuota || at < entry.CreatedAt {
		return ErrUserReferralConflict
	}
	row := annualLevelCorrection(entry)
	var previous UserLevelContributionCorrection
	err = lockForUpdate(tx).Where("business_key = ?", row.BusinessKey).Take(&previous).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return tx.Create(&row).Error
	}
	if err != nil {
		return err
	}
	if previous != row {
		return ErrUserReferralConflict
	}
	return nil
}
