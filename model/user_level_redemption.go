package model

import (
	"errors"
	"fmt"
	"math"
	"slices"

	"github.com/QuantumNous/new-api/common"
	"gorm.io/gorm"
)

const (
	annualLevelRedemptionPurchase = "redemption_purchase"
	annualLevelRedemptionBackfill = "redemption_backfill"
)

// UserLevelRedemptionContribution is immutable principal evidence, independent
// of provider receipts, wallet lots, and top-up identifiers.
type UserLevelRedemptionContribution struct {
	RedemptionID      int   `gorm:"primaryKey;autoIncrement:false"`
	BuyerID           int   `gorm:"not null;index:idx_level_redemption_buyer,priority:1"`
	InviterID         int   `gorm:"not null;index:idx_level_redemption_inviter,priority:1"`
	Quota             int   `gorm:"type:bigint;not null"`
	RedeemedAt        int64 `gorm:"not null"`
	EffectiveAt       int64 `gorm:"not null;index:idx_level_redemption_buyer,priority:2;index:idx_level_redemption_inviter,priority:2"`
	ExpiresAt         int64 `gorm:"not null"`
	Backfilled        bool  `gorm:"not null"`
	BeforePublication bool  `gorm:"not null"`
}

// The rollout marker is independent of policy activation. Import and its
// timestamp commit together, so a restart cannot move a fact's effective time.
type UserLevelRedemptionRollout struct {
	ID       int   `gorm:"primaryKey;autoIncrement:false"`
	At       int64 `gorm:"not null"`
	Complete bool  `gorm:"not null"`
}

func redemptionContributionInviter(tx *gorm.DB, buyerID int, at int64) (int, error) {
	var inviterID int
	// Live redemption can freeze the buyer's current legacy relationship when
	// no retained invitation exists. The import uses dated evidence only.
	err := tx.Table("users AS buyer").
		Select(`CASE
			WHEN i.id IS NULL THEN COALESCE(buyer.inviter_id, 0)
			WHEN i.created_at > 0 AND i.created_at <= ? THEN COALESCE(i.inviter_id, 0)
			ELSE 0 END`, at).
		Joins("LEFT JOIN user_invitations AS i ON i.invitee_id = buyer.id").
		Where("buyer.id = ?", buyerID).Scan(&inviterID).Error
	if inviterID <= 0 || inviterID == buyerID {
		inviterID = 0
	}
	return inviterID, err
}

// Called after locking/claiming the code and before taking any wallet locks.
func lockRedemptionContributionParticipantsWithTx(tx *gorm.DB, redemption Redemption, at int64) error {
	inviterID, err := redemptionContributionInviter(tx, redemption.UsedUserId, at)
	if err != nil {
		return err
	}
	participants := []int{redemption.UsedUserId}
	if inviterID > 0 {
		participants = append(participants, inviterID)
	}
	slices.Sort(participants)
	for _, id := range participants {
		if err := lockUserReferralSequence(tx, id); err != nil {
			return err
		}
	}
	return lockAnnualLevelPolicyWithTx(tx)
}

// The caller holds both participant sequences and the annual epoch before
// crediting the wallet, and has already recorded the original purchase.
func recordRedemptionContributionWithTx(tx *gorm.DB, redemption Redemption, at int64) error {
	if redemption.Kind != "" && redemption.Kind != RedemptionKindRecharge {
		return nil
	}
	if redemption.Id <= 0 || redemption.UsedUserId <= 0 || redemption.RedeemedTime <= 0 || redemption.RedeemedTime > math.MaxInt64-annualLevelLifetime {
		return ErrUserReferralConflict
	}
	key := fmt.Sprintf("redemption:%d", redemption.Id)
	var purchase UserCreditPurchase
	if err := tx.Where("source_key = ? AND source_kind = ? AND source_id = ? AND user_id = ?", key, "redemption", redemption.Id, redemption.UsedUserId).Take(&purchase).Error; err != nil {
		return err
	}
	if purchase.CreditedQuota <= 0 || purchase.CreditedQuota > common.MaxWalletQuota {
		return ErrUserReferralConflict
	}
	var existing UserLevelRedemptionContribution
	err := lockForUpdate(tx).Take(&existing, "redemption_id = ?", redemption.Id).Error
	if err == nil {
		if existing.BuyerID != redemption.UsedUserId || existing.Quota != purchase.CreditedQuota || existing.RedeemedAt != redemption.RedeemedTime {
			return ErrUserReferralConflict
		}
		return nil
	}
	if !errors.Is(err, gorm.ErrRecordNotFound) {
		return err
	}
	inviterID, err := redemptionContributionInviter(tx, redemption.UsedUserId, redemption.RedeemedTime)
	if err != nil {
		return err
	}
	epoch, err := readAnnualLevelEpoch(lockForUpdate(tx))
	if err != nil {
		return err
	}
	fact := UserLevelRedemptionContribution{RedemptionID: redemption.Id, BuyerID: redemption.UsedUserId, InviterID: inviterID,
		Quota: purchase.CreditedQuota, RedeemedAt: redemption.RedeemedTime, EffectiveAt: max(at, redemption.RedeemedTime),
		ExpiresAt: redemption.RedeemedTime + annualLevelLifetime, BeforePublication: epoch.StartedAt == 0}
	if epoch.StartedAt == 0 {
		return tx.Create(&fact).Error
	}
	var latest UserLevelPolicyRevision
	if err := lockForUpdate(tx).Order("version DESC").Take(&latest).Error; err != nil {
		return err
	}
	config, err := annualLevelPolicyFromRevision(latest)
	if err != nil {
		return err
	}
	fact.EffectiveAt = max(fact.EffectiveAt, latest.EffectiveAt, epoch.StartedAt)
	if config.ContributionRuleVersion != annualLevelWeightedRule {
		return tx.Create(&fact).Error
	}
	buyer, inviter, config, effectiveAt, err := advanceAnnualRechargeLevelsWithTx(tx, fact.BuyerID, fact.InviterID, fact.EffectiveAt)
	if err != nil {
		return err
	}
	fact.EffectiveAt = effectiveAt
	if err := tx.Create(&fact).Error; err != nil {
		return err
	}
	if fact.ExpiresAt <= fact.EffectiveAt {
		return nil
	}
	for _, participant := range []*annualRechargeParticipant{&buyer, &inviter} {
		if participant.state.UserID != 0 {
			if err := updateAnnualLevelAfterPurchaseWithTx(tx, &participant.state, config, participant.override, effectiveAt, annualLevelRedemptionPurchase, key, 0); err != nil {
				return err
			}
		}
	}
	return nil
}

func importAnnualRedemptionContributions(at int64) (UserLevelRedemptionRollout, error) {
	var rollout UserLevelRedemptionRollout
	// Most startups only need this completed-marker read.
	err := DB.Take(&rollout, 1).Error
	if err == nil || !errors.Is(err, gorm.ErrRecordNotFound) {
		return rollout, err
	}
	err = DB.Transaction(func(tx *gorm.DB) error {
		if common.UsingMainDatabase(common.DatabaseTypeSQLite) {
			// Acquire SQLite's writer before reading the cohort.
			if err := tx.Model(&UserAnnualLevelEpoch{}).Where("id = ?", 1).UpdateColumn("id", 1).Error; err != nil {
				return err
			}
		}
		epoch, err := readAnnualLevelEpoch(lockForUpdate(tx))
		if err != nil {
			return err
		}
		err = tx.Take(&rollout, 1).Error
		if err == nil || !errors.Is(err, gorm.ErrRecordNotFound) {
			return err
		}
		var latest int64
		if err := tx.Model(&UserAnnualLevelState{}).Select("COALESCE(MAX(evaluated_at), 0)").Scan(&latest).Error; err != nil {
			return err
		}
		rollout = UserLevelRedemptionRollout{ID: 1, At: max(at, latest, epoch.StartedAt)}
		if err := backfillAnnualRedemptionFactsWithTx(tx, rollout.At, epoch.StartedAt == 0); err != nil {
			return err
		}
		rollout.Complete = epoch.StartedAt == 0
		return tx.Create(&rollout).Error
	}, annualLevelWriteOptions())
	return rollout, err
}

func backfillAnnualRedemptionFactsWithTx(tx *gorm.DB, at int64, beforePublication bool) error {
	for cursor := 0; ; {
		var rows []struct {
			ID, BuyerID, InviterID int
			Quota                  int
			RedeemedTime           int64
		}
		// Retain soft-deleted codes and codes whose status was edited after use.
		// Look up purchase evidence by its unique source key in the same batch.
		if err := tx.Table("redemptions AS r").
			Select("r.id, r.used_user_id AS buyer_id, r.quota, r.redeemed_time, i.inviter_id").
			Joins("LEFT JOIN user_invitations AS i ON i.invitee_id = r.used_user_id AND i.inviter_id > 0 AND i.inviter_id <> r.used_user_id AND i.created_at > 0 AND i.created_at <= r.redeemed_time").
			Where("r.id > ? AND r.used_user_id > 0 AND r.redeemed_time > 0 AND r.redeemed_time <= ?", cursor, min(at, math.MaxInt64-annualLevelLifetime)).
			Where("(r.kind = ? OR r.kind = '' OR r.kind IS NULL)", RedemptionKindRecharge).
			Where("NOT EXISTS (SELECT 1 FROM user_level_redemption_contributions AS f WHERE f.redemption_id = r.id)").
			Order("r.id").Limit(userOperationBatchSize).Scan(&rows).Error; err != nil {
			return err
		}
		if len(rows) == 0 {
			return nil
		}
		keys := make([]string, 0, len(rows))
		for _, row := range rows {
			keys = append(keys, fmt.Sprintf("redemption:%d", row.ID))
		}
		var purchases []UserCreditPurchase
		if err := tx.Select("source_id", "source_key", "user_id", "credited_quota").Where("source_kind = ? AND source_key IN ?", "redemption", keys).Find(&purchases).Error; err != nil {
			return err
		}
		byKey := make(map[string]UserCreditPurchase, len(purchases))
		for _, purchase := range purchases {
			byKey[purchase.SourceKey] = purchase
		}
		facts := make([]UserLevelRedemptionContribution, 0, len(rows))
		for i, row := range rows {
			quota := row.Quota
			if purchase, ok := byKey[keys[i]]; ok && purchase.SourceID == row.ID && purchase.UserID == row.BuyerID {
				quota = purchase.CreditedQuota
			}
			if quota <= 0 || quota > common.MaxWalletQuota {
				continue
			}
			facts = append(facts, UserLevelRedemptionContribution{RedemptionID: row.ID, BuyerID: row.BuyerID, InviterID: row.InviterID,
				Quota: quota, RedeemedAt: row.RedeemedTime, EffectiveAt: at, ExpiresAt: row.RedeemedTime + annualLevelLifetime,
				Backfilled: true, BeforePublication: beforePublication})
		}
		if len(facts) > 0 {
			if err := tx.Create(&facts).Error; err != nil {
				return err
			}
		}
		cursor = rows[len(rows)-1].ID
	}
}

func initializeAnnualRedemptionContributions(at int64) error {
	rollout, err := importAnnualRedemptionContributions(at)
	if err != nil || rollout.Complete {
		return err
	}
	// Advance already-initialized users with the normal sequence -> epoch
	// lock order. Uninitialized users replay the same event during assessment.
	for cursor := 0; ; {
		var users []int
		if err := DB.Model(&UserAnnualLevelState{}).Where("user_id > ?", cursor).
			Where(`EXISTS (SELECT 1 FROM user_level_redemption_contributions AS f
				WHERE (f.buyer_id = user_annual_level_states.user_id OR f.inviter_id = user_annual_level_states.user_id)
				AND f.backfilled = ? AND f.effective_at = ? AND f.expires_at > ?)`, true, rollout.At, rollout.At).
			Order("user_id").Limit(userOperationBatchSize).Pluck("user_id", &users).Error; err != nil {
			return err
		}
		if len(users) == 0 {
			return DB.Model(&rollout).Update("complete", true).Error
		}
		for _, userID := range users {
			if err := DB.Transaction(func(tx *gorm.DB) error {
				if err := lockUserReferralSequence(tx, userID); err != nil {
					return err
				}
				return advanceAnnualLevelBeforeCorrectionWithTx(tx, userID, rollout.At)
			}, annualLevelWriteOptions()); err != nil {
				return err
			}
		}
		cursor = users[len(users)-1]
	}
}
