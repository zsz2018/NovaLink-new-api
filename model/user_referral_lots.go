package model

import (
	"context"
	"database/sql"

	"github.com/QuantumNous/new-api/common"
	"gorm.io/gorm"
)

// UserReferralLot is the safe detail view of a verified wallet credit.
type UserReferralLot struct {
	ID                    int64    `json:"id"`
	UserID                int      `json:"user_id"`
	Username              string   `json:"username"`
	CreditedAt            int64    `json:"credited_at"`
	CreditedQuota         int      `json:"credited_quota"`
	RefundedQuota         int      `json:"refunded_quota"`
	AvailableQuota        int      `json:"available_quota"`
	Percentage            *float64 `json:"percentage"`
	EarnedQuota           int      `json:"earned_quota"`
	EstimatedQuota        *int     `json:"estimated_quota"`
	LevelID               string   `json:"level_id"`
	ContributionExpiresAt *int64   `json:"contribution_expires_at,omitempty"`
	CommissionCutoverID   int64    `json:"commission_cutover_id,omitempty"`
}

// ListSelfUserReferralLots limits the results to lotID when it is nonzero.
func ListSelfUserReferralLots(ctx context.Context, inviterID int, lotID int64, offset, size int) ([]UserReferralLot, int64, error) {
	if inviterID <= 0 {
		return nil, 0, ErrUserSessionInvalid
	}
	return listUserReferralLots(ctx, inviterID, lotID, offset, size)
}

// ListAdminUserReferralLot reads one exact lot without the inviter restriction.
// The caller must authorize the root browser session before calling.
func ListAdminUserReferralLot(ctx context.Context, lotID int64, offset, size int) ([]UserReferralLot, int64, error) {
	if lotID <= 0 {
		return nil, 0, common.NewMessage("Invalid parameters")
	}
	return listUserReferralLots(ctx, 0, lotID, offset, size)
}

func listUserReferralLots(ctx context.Context, inviterID int, lotID int64, offset, size int) ([]UserReferralLot, int64, error) {
	if lotID < 0 || offset < 0 || size < 1 || size > 100 {
		return nil, 0, common.NewMessage("Invalid parameters")
	}
	items := []UserReferralLot{}
	var total int64
	// A single snapshot keeps the remaining principal and commission consistent
	// across settlements, refunds and the worker's event-to-reward transition.
	options := &sql.TxOptions{ReadOnly: true}
	if !common.UsingMainDatabase(common.DatabaseTypeSQLite) {
		options.Isolation = sql.LevelRepeatableRead
	}
	err := DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		query := tx.Model(&WalletPurchaseLot{})
		if inviterID > 0 {
			query = query.Where("wallet_purchase_lots.commission_inviter_id = ?", inviterID)
		}
		if lotID != 0 {
			query = query.Where("wallet_purchase_lots.id = ?", lotID)
		}
		if err := query.Count(&total).Error; err != nil {
			return err
		}
		if int64(offset) >= total {
			return nil
		}
		// Page the authorized lots before enriching them. The username join
		// includes soft-deleted users. The purchase ledger includes refunds of
		// principal used to repay debt, which the spendable lot does not track.
		page := query.Select("wallet_purchase_lots.*").Order("wallet_purchase_lots.created_at DESC, wallet_purchase_lots.id DESC").Offset(offset).Limit(size)
		config, err := getUserCreditConfigWithTx(tx)
		if err != nil {
			return err
		}
		now, cutover := common.GetTimestamp(), WalletCommissionCutoverAt()
		estimatesEnabled := cutover > 0 && now >= cutover && EffectiveUserReferralMode(config.Referral) == UserReferralBasisConsumption &&
			(config.Referral.Mode != "" || (config.Referral.EffectiveFrom > 0 && now > config.Referral.EffectiveFrom))
		var rows []struct {
			UserReferralLot     `gorm:"embedded"`
			ConsumptionEligible bool
		}
		if err := tx.Table("(?) AS lot", page).
			Select(`lot.id, lot.user_id, COALESCE(invitee.username, '') AS username, lot.created_at AS credited_at,
				COALESCE(NULLIF(lot.purchase_quota, 0), lot.credited_quota) AS credited_quota,
				COALESCE((SELECT SUM(refund.purchase_quota) FROM user_referral_entries AS refund
					WHERE refund.kind = ? AND refund.user_id = lot.user_id AND refund.related_id = purchase.source_id), lot.refunded_quota) AS refunded_quota,
				lot.available_quota, lot.commission_percentage AS percentage, COALESCE(lot.commission_level_id, '') AS level_id,
				contribution.expires_at AS contribution_expires_at, lot.commission_cutover_id,
				CASE WHEN ? AND lot.commission_cutover_id = 0 AND lot.commission_inviter_id > 0 AND lot.commission_inviter_id <> lot.user_id
					AND NOT EXISTS (SELECT 1 FROM user_referral_purchase_events AS cashback WHERE cashback.source_key = lot.source_key AND cashback.basis = ?)
					AND NOT EXISTS (SELECT 1 FROM user_referral_rewards AS cashback WHERE cashback.source_key = lot.source_key AND cashback.basis = ?)
					THEN 1 ELSE 0 END AS consumption_eligible`, userReferralPurchaseRefund, estimatesEnabled, UserReferralBasisPurchase, UserReferralBasisPurchase).
			Joins("LEFT JOIN users AS invitee ON invitee.id = lot.user_id").
			Joins("LEFT JOIN user_credit_purchases AS purchase ON purchase.source_key = lot.source_key AND purchase.user_id = lot.user_id AND purchase.source_kind = ?", "topup").
			Joins(`LEFT JOIN user_level_contributions AS contribution ON contribution.top_up_id = purchase.source_id
				AND contribution.user_id = purchase.referral_inviter_id AND contribution.user_id > 0 AND contribution.user_id <> lot.user_id
				AND (lot.commission_inviter_id = 0 OR contribution.user_id = lot.commission_inviter_id)
				AND contribution.expires_at > contribution.credited_at AND contribution.expires_at > contribution.effective_at`).
			Order("lot.created_at DESC, lot.id DESC").Scan(&rows).Error; err != nil {
			return err
		}

		items = make([]UserReferralLot, len(rows))
		ids := make([]int64, len(rows))
		byID := make(map[int64]*UserReferralLot, len(rows))
		for i, row := range rows {
			items[i] = row.UserReferralLot
			item := &items[i]
			ids[i], byID[item.ID] = item.ID, item
			if item.Percentage == nil || !row.ConsumptionEligible {
				continue
			}
			if !finiteCreditNumber(*item.Percentage, 0, 100) {
				return ErrUserReferralConflict
			}
			estimate, err := referralQuotaForBasis(UserReferralBasisConsumption, item.AvailableQuota, *item.Percentage)
			if err != nil {
				return err
			}
			item.EstimatedQuota = &estimate
		}
		return readUserReferralLotEarnings(tx, ids, byID)
	}, options)
	if err != nil {
		return nil, 0, err
	}
	return items, total, nil
}

func readUserReferralLotEarnings(tx *gorm.DB, ids []int64, byID map[int64]*UserReferralLot) error {
	var totals []struct {
		WalletLotID int64
		Quota       int64
	}
	if err := tx.Table("user_referral_rewards AS reward").
		Select("reward.wallet_lot_id, SUM(reward.quota - reward.reversed_quota) AS quota").
		Joins("JOIN wallet_purchase_lots AS lot ON lot.id = reward.wallet_lot_id AND lot.commission_inviter_id = reward.user_id").
		Where("lot.id IN ? AND lot.commission_inviter_id > 0", ids).
		Group("reward.wallet_lot_id").Scan(&totals).Error; err != nil {
		return err
	}
	for _, total := range totals {
		if total.Quota < 0 || total.Quota > common.MaxWalletQuota {
			return ErrWalletQuotaLimitExceeded
		}
		byID[total.WalletLotID].EarnedQuota = int(total.Quota)
	}

	// Before the materializer creates an event, the immutable cutover snapshot
	// is the source of the expected earnings. The claim and event commit together.
	var scheduled []struct {
		LotID          int64
		RemainingQuota int
	}
	if err := tx.Model(&UserReferralCutoverLot{}).Select("lot_id", "remaining_quota").
		Where("lot_id IN ? AND materialized = ? AND remaining_quota > 0", ids, false).Find(&scheduled).Error; err != nil {
		return err
	}
	for _, row := range scheduled {
		item := byID[row.LotID]
		if row.RemainingQuota > common.MaxWalletQuota-item.EarnedQuota {
			return ErrWalletQuotaLimitExceeded
		}
		item.EarnedQuota += row.RemainingQuota
	}

	// Group stored net rewards in SQL and stream only unsettled event facts for
	// the selected lots. Each fact must be rounded individually as in the worker.
	// If a reward exists, only its queued reversal can change the stored total.
	rows, err := tx.Table("user_referral_purchase_events AS queued").
		Select(`queued.wallet_lot_id, queued.pending_usage_reversal_quota,
			COALESCE(reward.eligible_consumption_quota - reward.reversed_consumption_quota,
				queued.eligible_consumption_quota - queued.reversed_consumption_quota) AS principal,
			COALESCE(reward.percentage, queued.percentage) AS percentage,
			reward.quota - reward.reversed_quota AS materialized_quota`).
		Joins("JOIN wallet_purchase_lots AS lot ON lot.id = queued.wallet_lot_id AND lot.commission_inviter_id = queued.user_id").
		Joins(`LEFT JOIN user_referral_rewards AS reward ON reward.source_key = queued.source_key
			AND reward.user_id = queued.user_id AND reward.wallet_lot_id = queued.wallet_lot_id AND reward.basis = queued.basis`).
		Where("lot.id IN ? AND lot.commission_inviter_id > 0 AND queued.basis = ?", ids, UserReferralBasisConsumption).
		Where("((queued.processed = ? AND reward.id IS NULL) OR (queued.pending_usage_reversal_quota > 0 AND reward.id IS NOT NULL))", false).
		Rows()
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var lotID int64
		var queuedReversal, principal int
		var percentage float64
		var materialized sql.NullInt64
		if err := rows.Scan(&lotID, &queuedReversal, &principal, &percentage, &materialized); err != nil {
			return err
		}
		if principal < 0 || principal > common.MaxWalletQuota || queuedReversal < 0 || !finiteCreditNumber(percentage, 0, 100) {
			return ErrUserReferralConflict
		}
		net, err := referralQuotaForBasis(UserReferralBasisConsumption, principal-min(queuedReversal, principal), percentage)
		if err != nil {
			return err
		}
		delta := int64(net)
		if materialized.Valid {
			delta = min(0, delta-materialized.Int64)
		}
		item := byID[lotID]
		earned := int64(item.EarnedQuota) + delta
		if earned < 0 || earned > common.MaxWalletQuota {
			return ErrWalletQuotaLimitExceeded
		}
		item.EarnedQuota = int(earned)
	}
	return rows.Err()
}
