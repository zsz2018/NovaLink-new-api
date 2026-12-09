package model

import (
	"errors"
	"fmt"
	"math"

	"github.com/QuantumNous/new-api/common"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

const annualLevelLifetime int64 = 365 * 86400

type UserLevelContribution struct {
	TopUpID     int   `gorm:"primaryKey;autoIncrement:false"`
	UserID      int   `gorm:"not null;index:idx_level_contribution_window,priority:1"` // Frozen direct inviter, or zero.
	BuyerID     int   `gorm:"not null;index:idx_level_contribution_buyer_window,priority:1"`
	ReceiptID   int64 `gorm:"not null"`
	Quota       int   `gorm:"type:bigint;not null"`
	CreditedAt  int64 `gorm:"not null"`
	EffectiveAt int64 `gorm:"not null"`
	ExpiresAt   int64 `gorm:"not null;index:idx_level_contribution_window,priority:2;index:idx_level_contribution_buyer_window,priority:2"`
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

// The purchase and receipt watermarks order wallet credits within the publication second.
// Existing annual histories only stored the receipt watermark when first switching weights.
type annualLevelWeightedCutoff struct {
	EffectiveAt    int64  `json:"effective_at"`
	LastReceiptID  int64  `json:"last_receipt_id"`
	LastPurchaseID *int64 `json:"last_purchase_id,omitempty"`
}

func (c *annualLevelWeightedCutoff) includes(fact UserLevelContribution, purchaseID int64) bool {
	return c != nil && fact.ReceiptID <= c.LastReceiptID && fact.EffectiveAt <= c.EffectiveAt &&
		(c.LastPurchaseID == nil || purchaseID <= *c.LastPurchaseID)
}

type annualLevelAmounts struct {
	OwnOnline, OwnRedemption, Direct int
}

func (a annualLevelAmounts) own() int {
	return min(a.OwnOnline+a.OwnRedemption, common.MaxWalletQuota)
}

func (a annualLevelAmounts) halfQuota(weighted bool) int64 {
	if weighted {
		return min(2*int64(a.own())+int64(a.Direct), 2*common.MaxWalletQuota)
	}
	return 2 * int64(min(a.Direct, common.MaxWalletQuota))
}

func annualLevelQuotaWithTx(tx *gorm.DB, userID int, at int64) (int, error) {
	return annualLevelWindowQuota(tx, userID, at, false, false, nil)
}

func annualLevelWindowQuota(tx *gorm.DB, userID int, at int64, boundary, readOnly bool, seed *annualLevelSeed) (int, error) {
	amounts, err := annualLevelWindowAmounts(tx, userID, at, boundary, readOnly, seed, false, nil)
	return amounts.Direct, err
}

func annualLevelInitialAmounts(tx *gorm.DB, userID int, epoch UserAnnualLevelEpoch, cutoff *annualLevelWeightedCutoff, readOnly bool) (annualLevelAmounts, error) {
	seed, err := readAnnualLevelSeed(tx, userID, epoch, cutoff != nil)
	if err != nil {
		return annualLevelAmounts{}, err
	}
	if !readOnly {
		if err := seedAnnualLevelContributionsWithTx(tx, seed); err != nil {
			return annualLevelAmounts{}, err
		}
	}
	return seed.initialAmounts(tx, userID, epoch.StartedAt, cutoff != nil)
}

func (seed *annualLevelSeed) initialAmounts(tx *gorm.DB, userID int, at int64, weighted bool) (annualLevelAmounts, error) {
	return annualLevelAmountsInWindow(tx, userID, at, false, true, seed, weighted, nil, true, false)
}

func annualLevelWindowAmounts(tx *gorm.DB, userID int, at int64, boundary, readOnly bool, seed *annualLevelSeed, weighted bool, cutoff *annualLevelWeightedCutoff) (annualLevelAmounts, error) {
	return annualLevelAmountsInWindow(tx, userID, at, boundary, readOnly, seed, weighted, cutoff, false, false)
}

func annualLevelAmountsInWindow(tx *gorm.DB, userID int, at int64, boundary, readOnly bool, seed *annualLevelSeed, weighted bool, cutoff *annualLevelWeightedCutoff, publicationOnly, beforeSameSecondBackfill bool) (annualLevelAmounts, error) {
	if userID <= 0 {
		return annualLevelAmounts{}, nil
	}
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
	var historical *annualLevelSeed
	if !publicationOnly {
		query := read.Where("expires_at > ? AND effective_at <= ?", at, effectiveThrough)
		if weighted {
			query = query.Where("(user_id = ? OR buyer_id = ?)", userID, userID)
		} else {
			query = query.Where("user_id = ?", userID)
		}
		if err := query.Find(&facts).Error; err != nil {
			return annualLevelAmounts{}, err
		}
		if weighted && cutoff != nil && cutoff.LastPurchaseID == nil {
			var err error
			historical, err = readAnnualLevelHistoricalOwnSeed(tx, userID, at, effectiveThrough, *cutoff)
			if err != nil {
				return annualLevelAmounts{}, err
			}
		}
	}

	ids := make([]int, 0, len(facts))
	net := make(map[int]int, len(facts))
	own := make(map[int]bool, len(facts))
	addFact := func(fact UserLevelContribution) {
		if _, seen := net[fact.TopUpID]; seen || fact.ExpiresAt <= at || fact.EffectiveAt > effectiveThrough {
			return
		}
		isOwn := weighted && fact.BuyerID == userID
		if !isOwn && fact.UserID != userID {
			return
		}
		ids = append(ids, fact.TopUpID)
		net[fact.TopUpID] = max(0, min(fact.Quota, common.MaxWalletQuota))
		own[fact.TopUpID] = isOwn
	}
	for _, fact := range facts {
		addFact(fact)
	}
	seeds := [...]*annualLevelSeed{seed, historical}
	for _, source := range seeds {
		if source != nil {
			for _, fact := range source.contributions {
				addFact(fact)
			}
		}
	}

	applied := map[string]struct{}{}
	for start := 0; !publicationOnly && start < len(ids); start += userOperationBatchSize {
		var rows []UserLevelContributionCorrection
		if err := read.Where("top_up_id IN ? AND effective_at <= ?", ids[start:min(start+userOperationBatchSize, len(ids))], effectiveThrough).Find(&rows).Error; err != nil {
			return annualLevelAmounts{}, err
		}
		for _, row := range rows {
			net[row.TopUpID] -= min(net[row.TopUpID], max(0, row.Quota))
			if seed != nil || historical != nil {
				applied[row.BusinessKey] = struct{}{}
			}
		}
	}
	for _, source := range seeds {
		if source == nil {
			continue
		}
		for _, row := range source.corrections {
			if _, exists := applied[row.BusinessKey]; !exists && row.EffectiveAt <= effectiveThrough {
				net[row.TopUpID] -= min(net[row.TopUpID], max(0, row.Quota))
				applied[row.BusinessKey] = struct{}{}
			}
		}
	}
	var amounts annualLevelAmounts
	directLimit := common.MaxWalletQuota
	if weighted {
		// Two units of direct principal produce one unit of contribution.
		directLimit *= 2
	}
	for id, quota := range net {
		if own[id] {
			amounts.OwnOnline += min(quota, common.MaxWalletQuota-amounts.OwnOnline)
		} else {
			amounts.Direct += min(quota, directLimit-amounts.Direct)
		}
	}
	if weighted {
		var redemptions []UserLevelRedemptionContribution
		query := read.Where("expires_at > ? AND effective_at <= ? AND (buyer_id = ? OR inviter_id = ?)", at, effectiveThrough, userID, userID)
		if publicationOnly {
			query = query.Where("before_publication = ?", true)
		} else if beforeSameSecondBackfill {
			query = query.Where("(effective_at < ? OR backfilled = ? OR before_publication = ?)", at, false, true)
		}
		if err := query.Find(&redemptions).Error; err != nil {
			return annualLevelAmounts{}, err
		}
		for _, fact := range redemptions {
			if fact.BuyerID == userID {
				amounts.OwnRedemption += min(fact.Quota, common.MaxWalletQuota-amounts.OwnRedemption)
			} else {
				amounts.Direct += min(fact.Quota, directLimit-amounts.Direct)
			}
		}
	}
	return amounts, nil
}

func newAnnualLevelContribution(purchase UserCreditPurchase, topUp TopUp, receipt PaymentReceipt) (UserLevelContribution, bool) {
	if topUp.Id <= 0 || topUp.UserId <= 0 || topUp.TradeNo == "" || topUp.Status != common.TopUpStatusSuccess || topUp.CompleteTime <= 0 || topUp.CompleteTime < topUp.CreateTime || topUp.CompleteTime > math.MaxInt64-annualLevelLifetime ||
		purchase.SourceKind != "topup" || purchase.SourceID != topUp.Id || purchase.SourceKey != fmt.Sprintf("topup:%d", topUp.Id) || purchase.UserID != topUp.UserId || purchase.CreditedQuota <= 0 || purchase.CreditedQuota > common.MaxWalletQuota ||
		receipt.ID <= 0 || receipt.TradeNo != topUp.TradeNo || receipt.UserID != topUp.UserId || receipt.OrderKind != "wallet" || receipt.PaymentProvider != topUp.PaymentProvider || receipt.Source == "" || receipt.PaidAt < topUp.CreateTime || receipt.VerifiedAt <= 0 {
		return UserLevelContribution{}, false
	}
	switch topUp.PaymentProvider {
	case PaymentProviderEpay, PaymentProviderStripe, PaymentProviderCreem, PaymentProviderWaffo, PaymentProviderWaffoPancake, PaymentProviderAlipayDirect:
	default:
		return UserLevelContribution{}, false
	}
	if !receipt.hasVerifiedPositivePayment() {
		return UserLevelContribution{}, false
	}
	inviterID := max(0, purchase.ReferralInviterID)
	if inviterID == purchase.UserID {
		inviterID = 0
	}
	return UserLevelContribution{TopUpID: topUp.Id, UserID: inviterID, BuyerID: purchase.UserID, ReceiptID: receipt.ID,
		Quota: purchase.CreditedQuota, CreditedAt: topUp.CompleteTime, EffectiveAt: max(topUp.CompleteTime, receipt.VerifiedAt), ExpiresAt: topUp.CompleteTime + annualLevelLifetime}, true
}

func recordAnnualLevelContributionWithTx(tx *gorm.DB, purchase UserCreditPurchase, topUp TopUp, receipt PaymentReceipt, effectiveAt int64, cutoffs ...*annualLevelWeightedCutoff) (bool, error) {
	fact, valid := newAnnualLevelContribution(purchase, topUp, receipt)
	if !valid {
		return false, nil
	}
	// The caller holds the order and annual policy locks. Look up the existing
	// fact first so MySQL clientFoundRows cannot turn a replay into a promotion.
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
	// A verified order already eligible at publication is part of the historical
	// buyer window. Replaying its callback cannot make it a new purchase event.
	if len(cutoffs) > 0 && cutoffs[0].includes(fact, purchase.ID) {
		return false, nil
	}
	epoch, err := readAnnualLevelEpoch(tx)
	if err != nil {
		return false, err
	}
	fact.EffectiveAt = max(fact.EffectiveAt, effectiveAt, epoch.StartedAt)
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
func readAnnualLevelSeed(tx *gorm.DB, userID int, epoch UserAnnualLevelEpoch, weighted bool) (*annualLevelSeed, error) {
	if userID <= 0 || epoch.LastPurchaseID == 0 || epoch.LastReceiptID == 0 {
		return &annualLevelSeed{}, nil
	}
	query := annualLevelEvidenceQuery(tx, epoch.StartedAt, epoch.StartedAt, epoch.LastReceiptID).
		Where("p.id <= ?", epoch.LastPurchaseID)
	if weighted {
		query = query.Where("(p.user_id = ? OR p.referral_inviter_id = ?)", userID, userID)
	} else {
		query = query.Where("p.referral_inviter_id = ? AND p.user_id <> ?", userID, userID)
	}
	refunds := tx.Where("id <= ? AND created_at <= ?", epoch.LastRefundID, epoch.StartedAt)
	return readAnnualLevelEvidence(query, refunds)
}

// Prepublication buyer evidence is needed even for already initialized users.
// Read it without order locks, since payment and refund transactions lock their
// order before the annual policy. Keep legacy direct facts and timestamps intact.
func readAnnualLevelHistoricalOwnSeed(tx *gorm.DB, userID int, at, effectiveThrough int64, cutoff annualLevelWeightedCutoff) (*annualLevelSeed, error) {
	if cutoff.LastReceiptID <= 0 || cutoff.EffectiveAt <= at-annualLevelLifetime {
		return nil, nil
	}
	query := annualLevelEvidenceQuery(tx, at, min(effectiveThrough, cutoff.EffectiveAt), cutoff.LastReceiptID).
		Where("p.user_id = ?", userID).
		Where("NOT EXISTS (SELECT 1 FROM user_level_contributions AS f WHERE f.top_up_id = o.id)")
	// An order without a contribution row can still have exact principal refunds,
	// including refunds after publication. Their own timestamps govern the window.
	return readAnnualLevelEvidence(query, tx.Where("user_id = ? AND created_at <= ?", userID, effectiveThrough))
}

func annualLevelEvidenceQuery(tx *gorm.DB, at, effectiveThrough, receiptThrough int64) *gorm.DB {
	return tx.Table("user_credit_purchases AS p").
		Select(`o.id AS top_up_id, o.trade_no, o.user_id AS buyer_id, o.payment_provider AS provider, o.status AS order_status, o.create_time AS order_created, o.complete_time AS credited_at,
			p.source_kind, p.source_key, p.referral_inviter_id AS inviter_id, p.credited_quota AS quota, r.id AS receipt_id, r.trade_no AS receipt_trade, r.order_kind AS receipt_kind,
			r.user_id AS receipt_buyer, r.payment_provider AS receipt_vendor, r.source AS receipt_source, r.paid_at, r.verified_at, r.amount, r.paid_order_amount, r.currency`).
		Joins("JOIN top_ups AS o ON o.id = p.source_id AND o.user_id = p.user_id").
		Joins("JOIN payment_receipts AS r ON r.trade_no = o.trade_no AND r.user_id = p.user_id AND r.payment_provider = o.payment_provider").
		Where("p.source_kind = ? AND o.status = ? AND o.complete_time > ? AND o.complete_time <= ?", "topup", common.TopUpStatusSuccess, at-annualLevelLifetime, effectiveThrough).
		Where("r.id <= ? AND r.order_kind = ? AND r.verified_at <= ?", receiptThrough, "wallet", effectiveThrough)
}

func readAnnualLevelEvidence(query, refunds *gorm.DB) (*annualLevelSeed, error) {
	var candidates []struct {
		TopUpID         int
		TradeNo         string
		BuyerID         int
		InviterID       int
		Provider        string
		OrderStatus     string
		OrderCreated    int64
		CreditedAt      int64
		SourceKind      string
		SourceKey       string
		Quota           int
		ReceiptID       int64
		ReceiptTrade    string
		ReceiptKind     string
		ReceiptBuyer    int
		ReceiptVendor   string
		ReceiptSource   string
		PaidAt          int64
		VerifiedAt      int64
		Amount          string
		PaidOrderAmount string
		Currency        string
	}
	if err := query.Order("o.id").Scan(&candidates).Error; err != nil {
		return nil, err
	}
	seed := &annualLevelSeed{}
	buyers := make(map[int]int, len(candidates))
	ids := make([]int, 0, len(candidates))
	for _, c := range candidates {
		order := TopUp{Id: c.TopUpID, UserId: c.BuyerID, TradeNo: c.TradeNo, PaymentProvider: c.Provider, Status: c.OrderStatus, CreateTime: c.OrderCreated, CompleteTime: c.CreditedAt}
		purchase := UserCreditPurchase{SourceKind: c.SourceKind, SourceID: c.TopUpID, SourceKey: c.SourceKey, UserID: c.BuyerID, ReferralInviterID: c.InviterID, CreditedQuota: c.Quota}
		receipt := PaymentReceipt{ID: c.ReceiptID, TradeNo: c.ReceiptTrade, UserID: c.ReceiptBuyer, OrderKind: c.ReceiptKind, PaymentProvider: c.ReceiptVendor, Source: c.ReceiptSource, PaidAt: c.PaidAt, VerifiedAt: c.VerifiedAt, Amount: c.Amount, PaidOrderAmount: c.PaidOrderAmount, Currency: c.Currency}
		fact, valid := newAnnualLevelContribution(purchase, order, receipt)
		if _, seen := buyers[c.TopUpID]; !valid || seen {
			continue
		}
		seed.contributions = append(seed.contributions, fact)
		buyers[fact.TopUpID] = fact.BuyerID
		ids = append(ids, fact.TopUpID)
	}
	refunds = refunds.Session(&gorm.Session{})
	for start := 0; start < len(ids); start += userOperationBatchSize {
		var entries []UserReferralEntry
		if err := refunds.Select("id", "related_id", "user_id", "kind", "purchase_quota", "created_at").Where("related_id IN ? AND kind = ? AND purchase_quota > 0",
			ids[start:min(start+userOperationBatchSize, len(ids))], userReferralPurchaseRefund).Find(&entries).Error; err != nil {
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

func seedAnnualLevelContributionsWithTx(tx *gorm.DB, seed *annualLevelSeed) error {
	if len(seed.contributions) > 0 {
		if err := tx.Clauses(clause.OnConflict{Columns: []clause.Column{{Name: "top_up_id"}}, DoNothing: true}).CreateInBatches(seed.contributions, userOperationBatchSize).Error; err != nil {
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
