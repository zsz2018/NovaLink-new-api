package model

import (
	"database/sql"
	"errors"
	"slices"

	"github.com/QuantumNous/new-api/common"
	"github.com/shopspring/decimal"
	"gorm.io/gorm"
)

const (
	MonitorOperatingMissingVerifiedReceipt    = "missing_verified_receipt"
	MonitorOperatingUnsupportedCurrency       = "unsupported_receipt_currency"
	MonitorOperatingMissingPaidFace           = "missing_paid_face"
	MonitorOperatingRedemptionCashUnknown     = "redemption_cash_unknown"
	MonitorOperatingSubscriptionFaceUnknown   = "subscription_face_unknown"
	MonitorOperatingGiftHistoryUnknown        = "gift_history_unknown"
	MonitorOperatingCommissionHistoryUnknown  = "commission_history_unknown"
	MonitorOperatingCashRefundCoverageUnknown = "cash_refund_coverage_unknown"
	MonitorOperatingCashRefundAmountUnknown   = "cash_refund_amount_unknown"
	MonitorOperatingPaymentFeeCoverageUnknown = "payment_fee_coverage_unknown"
	MonitorOperatingQuotaFaceUnavailable      = "quota_face_unavailable"
)

// MonitorOperatingFacts contains aggregate local sales and incentive facts.
// GrossReceiptsCNY adds the redemption face-value proxy to OnlineReceiptsCNY.
// Included and Excluded count wallet orders and redemptions considered for that
// matched sample. Subscription receipts are reported outside the sample.
type MonitorOperatingFacts struct {
	GrossReceiptsCNY        decimal.Decimal
	OnlineReceiptsCNY       decimal.Decimal
	PaidFaceCNY             decimal.Decimal
	GiftsCNY                decimal.Decimal
	ReleasedCommissionCNY   decimal.Decimal
	PendingCommissionCNY    decimal.Decimal
	PendingGiftsCNY         decimal.Decimal
	SubscriptionReceiptsCNY decimal.Decimal
	Included                int
	Excluded                int
	Issues                  []string
}

// GetMonitorOperatingFacts reads a consistent [start, end) snapshot using the
// supplied USD/CNY quote and the site's quota-per-USD unit for face valuation.
// Pending totals are currently outstanding amounts created in that period.
func GetMonitorOperatingFacts(start, end int64, usdToCNY float64) (MonitorOperatingFacts, error) {
	if start < 0 || end <= start {
		return MonitorOperatingFacts{}, errors.New("invalid operating facts date range")
	}
	facts := MonitorOperatingFacts{}
	issues := map[string]bool{
		MonitorOperatingCashRefundCoverageUnknown: true,
		MonitorOperatingPaymentFeeCoverageUnknown: true,
	}
	var rate, quotaUnit decimal.Decimal
	if finiteCreditNumber(usdToCNY, 0, 1e15) && usdToCNY > 0 {
		rate = decimal.NewFromFloat(usdToCNY)
	}
	unit := common.QuotaPerUnit
	if finiteCreditNumber(unit, 0.000001, float64(common.MaxWalletQuota)) {
		quotaUnit = decimal.NewFromFloat(unit)
	}
	faceAvailable := rate.IsPositive() && quotaUnit.IsPositive()
	if !faceAvailable {
		issues[MonitorOperatingQuotaFaceUnavailable] = true
	}
	face := func(quota decimal.Decimal) decimal.Decimal {
		if !faceAvailable {
			return decimal.Zero
		}
		return quota.Mul(rate).DivRound(quotaUnit, 32)
	}
	options := &sql.TxOptions{ReadOnly: true}
	if !common.UsingMainDatabase(common.DatabaseTypeSQLite) {
		options.Isolation = sql.LevelRepeatableRead
	}
	err := DB.Transaction(func(tx *gorm.DB) error {
		walletQuota, err := facts.readOperatingReceipts(tx, start, end, rate, faceAvailable, issues)
		if err != nil {
			return err
		}
		redemptionQuota, redemptions, err := sumMonitorOperatingQuota(successfulWalletRedemptions(tx).
			Select("quota").Where("redeemed_time >= ? AND redeemed_time < ?", start, end))
		if err != nil {
			return err
		}
		facts.GrossReceiptsCNY = facts.OnlineReceiptsCNY
		if redemptions > 0 {
			issues[MonitorOperatingRedemptionCashUnknown] = true
			if faceAvailable {
				facts.Included += redemptions
				facts.GrossReceiptsCNY = facts.GrossReceiptsCNY.Add(face(redemptionQuota))
			} else {
				facts.Excluded += redemptions
			}
		}
		facts.PaidFaceCNY = face(walletQuota.Add(redemptionQuota))

		gifts, pendingGifts, err := readOperatingGiftQuota(tx, start, end, issues)
		if err != nil {
			return err
		}
		facts.GiftsCNY, facts.PendingGiftsCNY = face(gifts), face(pendingGifts)
		released, pending, err := readOperatingCommissionQuota(tx, start, end, issues)
		if err != nil {
			return err
		}
		facts.ReleasedCommissionCNY, facts.PendingCommissionCNY = face(released), face(pending)
		return nil
	}, options)
	if err != nil {
		return MonitorOperatingFacts{}, err
	}
	facts.Issues = make([]string, 0, len(issues))
	for issue := range issues {
		facts.Issues = append(facts.Issues, issue)
	}
	slices.Sort(facts.Issues)
	return facts, nil
}

// Wallet receipt and face are admitted together. The exact purchase identity
// plus an unambiguous quota snapshot prevent legacy order amounts, bonuses and
// subscription mirror topups from providing wallet face.
func (facts *MonitorOperatingFacts) readOperatingReceipts(tx *gorm.DB, start, end int64, rate decimal.Decimal, faceAvailable bool, issues map[string]bool) (decimal.Decimal, error) {
	var walletQuota decimal.Decimal
	for _, kind := range []string{"wallet", "subscription"} {
		table, faceSelect := "subscription_orders", "0"
		if kind == "wallet" {
			table = "top_ups"
			faceSelect = `(SELECT CASE WHEN COUNT(*) = 1 THEN COALESCE(MIN(p.credited_quota), 0) ELSE 0 END
				FROM user_credit_purchases p WHERE p.source_kind = 'topup' AND p.source_id = o.id AND p.user_id = o.user_id)`
		}
		query := tx.Table(table+" AS o").
			Select(`COALESCE(o.trade_no, ''), COALESCE(o.payment_provider, ''), COALESCE(r.trade_no, ''),
				COALESCE(r.payment_provider, ''), COALESCE(r.order_kind, ''), COALESCE(r.amount, ''), COALESCE(r.currency, ''), `+faceSelect).
			Joins(`LEFT JOIN payment_receipts r ON r.trade_no = o.trade_no AND r.user_id = o.user_id AND r.order_kind = ?
				AND r.payment_provider = o.payment_provider AND r.source <> '' AND r.verified_at > 0
				AND (r.paid_at = o.complete_time OR (r.payment_provider = ? AND r.source IN ? AND r.paid_at >= o.create_time))`,
				kind, PaymentProviderAlipayDirect, []string{PaymentReceiptSourceVerifiedCallback, PaymentReceiptSourceVerifiedQuery}).
			Where("o.status = ? AND o.user_id > 0 AND o.complete_time > 0", common.TopUpStatusSuccess).
			Where(`CASE WHEN r.payment_provider = ? THEN r.paid_at ELSE o.complete_time END >= ?
				AND CASE WHEN r.payment_provider = ? THEN r.paid_at ELSE o.complete_time END < ?`, PaymentProviderAlipayDirect, start, PaymentProviderAlipayDirect, end).
			Where("COALESCE(o.payment_provider, '') <> ? AND COALESCE(o.payment_method, '') <> ?", PaymentProviderBalance, PaymentMethodBalance)
		if kind == "wallet" {
			query = query.Where("NOT EXISTS (?)", tx.Model(&SubscriptionOrder{}).Select("1").Where("trade_no = o.trade_no"))
		}
		rows, err := query.Rows()
		if err != nil {
			return decimal.Zero, err
		}
		for rows.Next() {
			var orderTrade, orderProvider, receiptTrade, receiptProvider, receiptKind, amount, currency string
			var quota int64
			if err := rows.Scan(&orderTrade, &orderProvider, &receiptTrade, &receiptProvider, &receiptKind, &amount, &currency, &quota); err != nil {
				rows.Close()
				return decimal.Zero, err
			}
			value, parseErr := decimal.NewFromString(amount)
			verified := orderTrade != "" && orderTrade == receiptTrade && orderProvider != "" && orderProvider == receiptProvider && receiptKind == kind &&
				parseErr == nil && value.Exponent() >= -12 && value.Exponent() <= 15 && !value.IsNegative() && value.LessThanOrEqual(decimal.NewFromInt(1e15))
			currencySupported := currency == "CNY" || currency == "USD"
			if !verified {
				issues[MonitorOperatingMissingVerifiedReceipt] = true
			} else if !currencySupported {
				issues[MonitorOperatingUnsupportedCurrency] = true
			}
			usableReceipt := verified && currencySupported && (currency != "USD" || rate.IsPositive())
			if usableReceipt && currency == "USD" {
				value = value.Mul(rate)
			}
			if kind == "subscription" {
				// The purchase reward base is not the subscription's entitlement.
				// There is no exact order-to-entitlement link with a frozen reset policy.
				issues[MonitorOperatingSubscriptionFaceUnknown] = true
				if usableReceipt {
					facts.SubscriptionReceiptsCNY = facts.SubscriptionReceiptsCNY.Add(value)
				}
				continue
			}
			if quota <= 0 || quota > common.MaxWalletQuota {
				issues[MonitorOperatingMissingPaidFace] = true
			}
			if !usableReceipt || !faceAvailable || quota <= 0 || quota > common.MaxWalletQuota {
				facts.Excluded++
				continue
			}
			facts.Included++
			walletQuota = walletQuota.Add(decimal.NewFromInt(quota))
			facts.OnlineReceiptsCNY = facts.OnlineReceiptsCNY.Add(value)
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return decimal.Zero, err
		}
	}
	return walletQuota, nil
}

// Sum integer facts in decimal to avoid overflow from database BIGINT sums.
func sumMonitorOperatingQuota(query *gorm.DB) (decimal.Decimal, int, error) {
	rows, err := query.Rows()
	if err != nil {
		return decimal.Zero, 0, err
	}
	defer rows.Close()
	var total decimal.Decimal
	var count int
	for rows.Next() {
		var quota int64
		if err := rows.Scan(&quota); err != nil {
			return decimal.Zero, 0, err
		}
		total = total.Add(decimal.NewFromInt(quota))
		count++
	}
	return total, count, rows.Err()
}

func readOperatingGiftQuota(tx *gorm.DB, start, end int64, issues map[string]bool) (decimal.Decimal, decimal.Decimal, error) {
	immediate := tx.Model(&UserRegistrationGift{})
	var earliest sql.NullInt64
	if err := immediate.Session(&gorm.Session{}).Select("MIN(granted_at)").Row().Scan(&earliest); err != nil {
		return decimal.Zero, decimal.Zero, err
	}
	if !earliest.Valid || start < earliest.Int64 {
		issues[MonitorOperatingGiftHistoryUnknown] = true
	} else {
		// Check retained registrations, including soft-deleted users and surviving
		// invitations when the invitee account was hard-deleted by an old writer.
		var found int
		for _, query := range []*gorm.DB{
			tx.Unscoped().Model(&User{}).Where("created_at >= ? AND created_at < ?", start, end).
				Where("NOT EXISTS (?)", tx.Model(&UserRegistrationGift{}).Select("1").Where("user_id = users.id")),
			tx.Model(&UserInvitation{}).Where("created_at >= ? AND created_at < ?", start, end).
				Where("NOT EXISTS (?)", tx.Model(&UserRegistrationGift{}).Select("1").Where("user_id = user_invitations.invitee_id")),
		} {
			if err := query.Select("1").Limit(1).Scan(&found).Error; err != nil {
				return decimal.Zero, decimal.Zero, err
			}
			if found > 0 {
				issues[MonitorOperatingGiftHistoryUnknown] = true
				break
			}
		}
	}
	immediateQuota, _, err := sumMonitorOperatingQuota(immediate.Select("signup_quota + invitee_quota + inviter_quota").Where("granted_at >= ? AND granted_at < ?", start, end))
	if err != nil {
		return decimal.Zero, decimal.Zero, err
	}
	rewards := tx.Model(&UserReward{}).Where("quota > 0 AND kind IN ?", []string{"first_purchase", "first_subscription", "inviter", "invitee"})
	paid, _, err := sumMonitorOperatingQuota(rewards.Session(&gorm.Session{}).Select("quota").
		Where("status = ? AND paid_at > 0 AND paid_at >= ? AND paid_at < ?", UserRewardPaid, start, end))
	if err != nil {
		return decimal.Zero, decimal.Zero, err
	}
	pending, _, err := sumMonitorOperatingQuota(rewards.Session(&gorm.Session{}).Select("quota").
		Where("status IN ? AND created_at >= ? AND created_at < ?", []string{UserRewardPending, UserRewardPaused}, start, end))
	return immediateQuota.Add(paid), pending, err
}

func readOperatingCommissionQuota(tx *gorm.DB, start, end int64, issues map[string]bool) (decimal.Decimal, decimal.Decimal, error) {
	var found int
	if err := tx.Model(&UserReferralEntry{}).Select("1").Where("kind = ? AND purchase_quota > 0 AND created_at >= ? AND created_at < ?",
		userReferralPurchaseRefund, start, end).Limit(1).Scan(&found).Error; err != nil {
		return decimal.Zero, decimal.Zero, err
	}
	if found > 0 {
		issues[MonitorOperatingCashRefundAmountUnknown] = true
	}
	releases := tx.Table("user_referral_entries AS l").Select("1").Where("l.kind = ?", "release")
	reversals := []string{"reverse", "refund_reward", "usage_refund"}
	periodReversals := tx.Table("user_referral_entries AS e").Select("1").
		Where("e.user_id = user_referral_rewards.user_id AND e.related_id = user_referral_rewards.id").
		Where("e.kind IN ? AND e.quota > 0 AND e.created_at >= user_referral_rewards.released_at AND e.created_at >= ? AND e.created_at < ?", reversals, start, end)
	var missing int
	if err := tx.Model(&UserReferralReward{}).Select("1").Where("released_at > 0 AND released_at < ?", end).
		Where("released_at >= ? OR EXISTS (?)", start, periodReversals).
		Where("NOT EXISTS (?)", releases.Session(&gorm.Session{}).Where("l.user_id = user_referral_rewards.user_id AND l.related_id = user_referral_rewards.id")).
		Limit(1).Scan(&missing).Error; err != nil {
		return decimal.Zero, decimal.Zero, err
	}
	if missing > 0 {
		issues[MonitorOperatingCommissionHistoryUnknown] = true
	}
	// A reversal affects released commission only when it follows the immutable
	// release for the same reward. Ledger IDs resolve same-second transitions.
	released, _, err := sumMonitorOperatingQuota(tx.Table("user_referral_entries AS e").
		Select("CASE WHEN e.kind = ? THEN e.quota ELSE -e.quota END", "release").
		Where("e.created_at >= ? AND e.created_at < ? AND e.quota > 0", start, end).
		Where("e.kind = ? OR (e.kind IN ? AND EXISTS (?))", "release", reversals,
			releases.Session(&gorm.Session{}).Where("l.user_id = e.user_id AND l.related_id = e.related_id AND l.id < e.id")))
	if err != nil {
		return decimal.Zero, decimal.Zero, err
	}
	pending, _, err := sumMonitorOperatingQuota(tx.Table("user_referral_rewards AS reward").
		Select("reward.quota - reward.reversed_quota").
		Joins("LEFT JOIN user_referral_purchase_events AS event ON event.source_key = reward.source_key").
		Where("reward.cutover_id = 0 AND reward.status = ? AND reward.quota > reward.reversed_quota", UserReferralPending).
		Where("COALESCE(event.created_at, reward.created_at) >= ? AND COALESCE(event.created_at, reward.created_at) < ?", start, end))
	if err != nil {
		return decimal.Zero, decimal.Zero, err
	}
	cutover, _, err := sumMonitorOperatingQuota(pendingReferralCutoverLots(tx).
		Select("COALESCE(reward.quota - reward.reversed_quota, snapshot.remaining_quota)").
		Joins("JOIN user_referral_cutovers AS cutover ON cutover.id = snapshot.cutover_id").
		Where("cutover.effective_at >= ? AND cutover.effective_at < ?", start, end))
	if err != nil {
		return decimal.Zero, decimal.Zero, err
	}
	pending = pending.Add(cutover)
	var events []UserReferralPurchaseEvent
	if err := tx.Where("processed = ? AND cutover_id = 0 AND basis IN ? AND created_at >= ? AND created_at < ?",
		false, []string{UserReferralBasisConsumption, UserReferralBasisPurchase}, start, end).Find(&events).Error; err != nil {
		return decimal.Zero, decimal.Zero, err
	}
	for _, event := range events {
		principal := event.EligibleConsumptionQuota
		reversed := event.ReversedConsumptionQuota
		if event.Basis == UserReferralBasisPurchase {
			principal, reversed = event.PurchaseQuota, event.ReversedPurchaseQuota
		}
		if principal <= reversed {
			continue
		}
		if event.Basis == UserReferralBasisConsumption {
			reversed += min(event.PendingUsageReversalQuota, principal-reversed)
		}
		if (event.Basis == UserReferralBasisPurchase && event.LevelID == "") || !finiteCreditNumber(event.Percentage, 0, 100) {
			issues[MonitorOperatingCommissionHistoryUnknown] = true
			continue
		}
		quota, err := referralQuotaForBasis(event.Basis, principal, event.Percentage)
		if err != nil {
			return decimal.Zero, decimal.Zero, err
		}
		reversedQuota, err := referralReversedQuota(event.Basis, principal, reversed, quota, event.Percentage)
		if err != nil {
			return decimal.Zero, decimal.Zero, err
		}
		pending = pending.Add(decimal.NewFromInt(int64(quota - reversedQuota)))
	}
	return released, pending, nil
}
