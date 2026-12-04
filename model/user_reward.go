package model

import (
	"context"
	"errors"
	"fmt"
	"math"
	"slices"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/setting/operation_setting"
	"github.com/shopspring/decimal"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

const (
	UserRewardPending      = "pending"
	UserRewardPaused       = "paused"
	UserRewardPaid         = "paid"
	UserRewardCancelled    = "cancelled"
	userOperationBatchSize = 100
)

var ErrUserInvitationUnavailable = errors.New("invitation code is unavailable")

// Invitation relationships depend only on the account's current status.
func canInviteUser(user User) bool {
	return user.Id > 0 && user.Status == common.UserStatusEnabled && !user.DeletedAt.Valid
}

// createRegistrationRewardsWithTx is called before the account-creation transaction commits.
func createRegistrationRewardsWithTx(tx *gorm.DB, user *User, inviterID int) error {
	now := common.GetTimestamp()
	profile := UserCreditProfile{UserID: user.Id, RewardPrincipalRemaining: max(0, min(common.QuotaForNewUser, common.MaxWalletQuota))}
	if err := tx.Create(&profile).Error; err != nil {
		return err
	}
	// Keep a fact even when every gift is zero, so later reports can tell
	// covered registrations from registrations whose amounts were never recorded.
	gifts := UserRegistrationGift{UserID: user.Id, SignupQuota: max(0, user.Quota), GrantedAt: now}
	if inviterID == 0 {
		return tx.Create(&gifts).Error
	}
	if inviterID < 0 || inviterID == user.Id || !canInviteUser(*user) {
		return ErrUserInvitationUnavailable
	}
	var inviter User
	if err := lockForUpdate(tx).First(&inviter, inviterID).Error; err != nil {
		return ErrUserInvitationUnavailable
	}
	if !canInviteUser(inviter) {
		return ErrUserInvitationUnavailable
	}
	if err := tx.Model(user).Update("inviter_id", inviterID).Error; err != nil {
		return err
	}
	user.InviterId = inviterID
	if err := tx.Create(&UserInvitation{InviterID: inviterID, InviteeID: user.Id, CreatedAt: now}).Error; err != nil {
		return err
	}
	if err := tx.Model(&User{}).Where("id = ?", inviterID).Update("aff_count", min(common.MaxQuota, max(0, inviter.AffCount)+1)).Error; err != nil {
		return err
	}
	if !operation_setting.IsPaymentComplianceConfirmed() {
		return tx.Create(&gifts).Error
	}
	if quota := common.QuotaForInvitee; quota > 0 {
		if quota > common.MaxWalletQuota || user.Quota > common.MaxWalletQuota-quota {
			common.SysLog(common.LogText("Skipped invitation gift for invitee %d: wallet quota limit", user.Id))
		} else {
			if err := creditTopUpQuota(tx, user.Id, quota, nil); err != nil {
				return err
			}
			profile.RewardPrincipalRemaining += quota
			if err := tx.Model(&profile).Update("reward_principal_remaining", profile.RewardPrincipalRemaining).Error; err != nil {
				return err
			}
			user.Quota += quota
			gifts.InviteeQuota = quota
		}
	}
	if quota := common.QuotaForInviter; quota > 0 {
		if quota > common.MaxWalletQuota || inviter.AffQuota > common.MaxWalletQuota-quota || inviter.AffHistoryQuota > common.MaxWalletQuota-quota {
			common.SysLog(common.LogText("Skipped invitation gift for inviter %d: affiliate quota limit", inviterID))
		} else {
			if err := tx.Model(&inviter).Updates(map[string]any{
				"aff_quota":   gorm.Expr("aff_quota + ?", quota),
				"aff_history": gorm.Expr("aff_history + ?", quota),
			}).Error; err != nil {
				return err
			}
			gifts.InviterQuota = quota
		}
	}
	return tx.Create(&gifts).Error
}

func topUpCreditedQuota(topUp *TopUp) (int, error) {
	if !finiteCreditNumber(common.QuotaPerUnit, 0.000001, float64(common.MaxWalletQuota)) || !finiteCreditNumber(topUp.Money, 0, float64(common.MaxWalletQuota)) {
		return 0, ErrInvalidTopUpQuota
	}
	var value decimal.Decimal
	switch topUp.PaymentProvider {
	case PaymentProviderStripe:
		value = decimal.NewFromFloat(topUp.Money).Mul(decimal.NewFromFloat(common.QuotaPerUnit))
	case PaymentProviderCreem:
		value = decimal.NewFromInt(topUp.Amount)
	default:
		value = decimal.NewFromInt(topUp.Amount).Mul(decimal.NewFromFloat(common.QuotaPerUnit))
	}
	quota, err := common.WalletQuotaFromDecimalStrict(value)
	if err != nil || quota <= 0 {
		return 0, ErrInvalidTopUpQuota
	}
	return quota, nil
}

func historicalQualifyingPurchase(tx *gorm.DB, userID int, kind string, sourceID int, policy UserPurchaseRewardConfig) (bool, error) {
	minimum := max(1, policy.MinPurchaseQuota)
	var count int64
	if kind == "subscription" {
		err := tx.Model(&SubscriptionOrder{}).Where("user_id = ? AND status = ? AND id <> ? AND money > 0", userID, common.TopUpStatusSuccess, sourceID).Limit(1).Count(&count).Error
		return count > 0, err
	}
	if !finiteCreditNumber(common.QuotaPerUnit, 0.000001, float64(common.MaxWalletQuota)) {
		return false, ErrInvalidTopUpQuota
	}
	quotaPerUnit := decimal.NewFromFloat(common.QuotaPerUnit)
	// Actual wallet credit rounds positive principal half away from zero. Prior
	// purchases qualify once raw principal reaches minimum - 0.5, including a
	// purchase of one unit at 0.6 quota/unit when the minimum credited quota is 1.
	minimumPrincipal := decimal.NewFromInt(int64(minimum)).Sub(decimal.New(5, -1))
	minimumUnits := minimumPrincipal.DivRound(quotaPerUnit, 32)
	// Amount stores whole purchase units. An exact quotient/remainder avoids
	// rounding a threshold just above an integer down to that integer, and an
	// integer decimal parameter is valid for PostgreSQL's BIGINT comparison.
	minimumAmount, remainder := minimumPrincipal.QuoRem(quotaPerUnit, 0)
	if remainder.IsPositive() {
		minimumAmount = minimumAmount.Add(decimal.NewFromInt(1))
	}
	qualifying := tx.Where("payment_provider = ? AND money >= ?", PaymentProviderStripe, minimumUnits).
		Or("payment_provider = ? AND amount >= ?", PaymentProviderCreem, minimum).
		Or("payment_provider = ? AND EXISTS (SELECT 1 FROM user_credit_purchases AS p WHERE p.source_kind = ? AND p.source_id = top_ups.id AND p.user_id = top_ups.user_id AND p.credited_quota >= ?)", PaymentProviderAlipayDirect, "topup", minimum)
	// A valid quota/unit ratio can require more whole units than BIGINT stores.
	// That branch has no qualifying history; other providers still participate.
	if minimumAmount.LessThanOrEqual(decimal.NewFromInt(math.MaxInt64)) {
		qualifying = qualifying.Or("payment_provider NOT IN ? AND amount >= ?", []string{PaymentProviderStripe, PaymentProviderCreem}, minimumAmount)
	}
	query := tx.Model(&TopUp{}).Where("user_id = ? AND status = ?", userID, common.TopUpStatusSuccess)
	if kind == "topup" {
		query = query.Where("id <> ?", sourceID)
	}
	query = query.Where(qualifying)
	if err := query.Count(&count).Error; err != nil {
		return false, err
	}
	if count > 0 {
		return true, nil
	}
	query = tx.Unscoped().Model(&Redemption{}).Where("used_user_id = ? AND status = ? AND quota >= ?", userID, common.RedemptionCodeStatusUsed, minimum)
	if kind == "redemption" {
		query = query.Where("id <> ?", sourceID)
	}
	if err := query.Count(&count).Error; err != nil {
		return false, err
	}
	return count > 0, nil
}

// RecordUserPurchaseWithTx records actual credited principal and claims the once-per-life
// purchase reward. Call in the same transaction AFTER crediting the purchase and saving
// its completed source row. Subscription is separately opted-in, never wallet principal.
func RecordUserPurchaseWithTx(tx *gorm.DB, userID int, sourceKind string, sourceID int, batchName string, creditedQuota int, now int64) error {
	return recordUserPurchaseWithTx(tx, userID, sourceKind, sourceID, batchName, creditedQuota, now, nil, 0, 0)
}

func recordUserPurchaseWithTx(tx *gorm.DB, userID int, sourceKind string, sourceID int, batchName string, creditedQuota int, now int64, lockedConfig *UserCreditConfig, inviterID int, annualStartedAt int64) error {
	if tx == nil || userID <= 0 || sourceID <= 0 || creditedQuota <= 0 || creditedQuota > common.MaxWalletQuota || now <= 0 || !slices.Contains([]string{"topup", "redemption", "subscription"}, sourceKind) || len(batchName) > 255 {
		return errors.New("invalid credited user purchase")
	}
	if sourceKind == "topup" && lockedConfig == nil {
		var order TopUp
		if err := lockForUpdate(tx).First(&order, "id = ? AND user_id = ?", sourceID, userID).Error; err != nil {
			return err
		}
		var err error
		inviterID, annualStartedAt, err = lockWalletRechargeParticipantsWithTx(tx, order, false)
		if err != nil {
			return err
		}
		config, err := getUserCreditConfigWithTx(lockForUpdate(tx))
		if err != nil {
			return err
		}
		lockedConfig = &config
	}
	var user User
	if err := lockForUpdate(tx).First(&user, userID).Error; err != nil {
		return err
	}
	var config UserCreditConfig
	if lockedConfig != nil {
		config = *lockedConfig
	} else {
		var err error
		config, err = getUserCreditConfigWithTx(tx)
		if err != nil {
			return err
		}
	}
	profileUser := user
	if sourceKind != "subscription" {
		profileUser.Quota -= creditedQuota
	}
	profile, err := userCreditProfileWithTx(tx, profileUser, sourceKind, sourceID)
	if err != nil {
		return err
	}
	policy := config.FirstPurchase
	if sourceKind == "subscription" {
		policy = config.Subscription
	}
	eligible := creditedQuota >= max(1, policy.MinPurchaseQuota)
	purchase := UserCreditPurchase{UserID: userID, SourceKind: sourceKind, SourceID: sourceID, SourceKey: fmt.Sprintf("%s:%d", sourceKind, sourceID), BatchName: batchName,
		CreditedQuota: creditedQuota, RewardEligible: eligible, CreatedAt: now}
	if sourceKind == "topup" {
		if config.Referral.Mode == "" {
			config.Referral.Mode = UserReferralModeOff
			if config.Referral.Enabled && config.Referral.EffectiveFrom > 0 {
				var order TopUp
				if err := tx.First(&order, sourceID).Error; err != nil {
					return err
				}
				if order.CreateTime > config.Referral.EffectiveFrom {
					config.Referral.Mode = legacyWalletCommissionBasis()
				}
			}
		}
		payload, err := common.Marshal(config)
		if err != nil {
			return err
		}
		purchase.ReferralPolicyJSON = string(payload)
		purchase.ReferralInviterID = inviterID
		if config.Referral.Mode == UserReferralBasisPurchase && inviterID > 0 && inviterID != userID {
			var level UserCreditLevel
			if annualStartedAt > 0 {
				override, err := annualLevelOverrideWithTx(tx, inviterID)
				if err != nil {
					return err
				}
				state, policy, err := advanceAnnualLevelWithTx(tx, inviterID, max(common.GetTimestamp(), annualStartedAt), override)
				if err != nil {
					return err
				}
				level = annualEffectiveLevel(policy, state, override)
			} else {
				level, err = walletRechargeCommissionLevelWithTx(tx, inviterID, config)
				if err != nil {
					return err
				}
			}
			purchase.ReferralLevelID = level.ID
			purchase.ReferralPercentage = &level.ReferralPercentage
			purchase.ReferralDelaySeconds = level.ReferralDelaySeconds
		}
	}
	result := tx.Clauses(clause.OnConflict{DoNothing: true}).Create(&purchase)
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected == 0 {
		return nil
	}
	if sourceKind != "subscription" {
		profile.PurchasedQuota += min(creditedQuota, common.MaxWalletQuota-profile.PurchasedQuota)
	}
	claimed := profile.FirstPurchaseClaimed
	if sourceKind == "subscription" {
		claimed = profile.FirstSubscriptionClaimed
	}
	if eligible && !claimed {
		historical, err := historicalQualifyingPurchase(tx, userID, sourceKind, sourceID, policy)
		if err != nil {
			return err
		}
		if sourceKind == "subscription" {
			profile.FirstSubscriptionClaimed = true
		} else {
			profile.FirstPurchaseClaimed = true
		}
		if !historical && policy.Enabled {
			amount := decimal.NewFromInt(int64(policy.FixedQuota))
			if policy.Mode == "percentage" {
				amount = decimal.NewFromInt(int64(creditedQuota)).Mul(decimal.NewFromFloat(policy.Percentage)).Div(decimal.NewFromInt(100))
			}
			if policy.MaxRewardQuota > 0 {
				amount = decimal.Min(amount, decimal.NewFromInt(int64(policy.MaxRewardQuota)))
			}
			quota, err := common.WalletQuotaFromDecimalStrict(amount)
			if err != nil {
				return err
			}
			if quota > 0 {
				kind := "first_purchase"
				if sourceKind == "subscription" {
					kind = "first_subscription"
				}
				reward := UserReward{RewardKey: fmt.Sprintf("%s:%d", kind, userID), UserID: userID, Kind: kind, Quota: quota, Destination: "wallet", Status: UserRewardPending, Version: 1,
					DueAt: now + policy.DelaySeconds, NextAttemptAt: now + policy.DelaySeconds, CreatedAt: now}
				if err = tx.Clauses(clause.OnConflict{DoNothing: true}).Create(&reward).Error; err != nil {
					return err
				}
			}
		}
	}
	if err := tx.Save(&profile).Error; err != nil {
		return err
	}
	if sourceKind == "topup" {
		var topUp TopUp
		if err := tx.First(&topUp, sourceID).Error; err != nil {
			return err
		}
		spendableQuota := max(0, user.Quota) - max(0, profileUser.Quota)
		return recordUserReferralPurchaseWithTx(tx, topUp, spendableQuota, true, annualStartedAt)
	}
	return nil
}

func payUserReward(id int64, now int64) error {
	// Read immutable participant IDs before taking the ordered locks.
	var candidate UserReward
	if err := DB.First(&candidate, id).Error; err != nil {
		return err
	}
	if candidate.Status != UserRewardPending {
		return nil
	}
	var paidUserID int
	err := DB.Transaction(func(tx *gorm.DB) error {
		if err := lockSQLiteRewardWriter(tx, id); err != nil {
			return err
		}
		eligibility, err := userRewardEligibilityWithTx(tx, candidate, true)
		if err != nil {
			return err
		}
		var reward UserReward
		if err = lockForUpdate(tx).First(&reward, id).Error; err != nil {
			return err
		}
		if reward.Status != UserRewardPending {
			return nil
		}
		// Recheck the current row if a manual action changed its version while
		// this worker was waiting for the ordered participant locks.
		if reward.Version != candidate.Version {
			eligibility, err = userRewardEligibilityWithTx(tx, reward, true)
			if err != nil {
				return err
			}
		}
		if reward.NextAttemptAt > now {
			return nil
		}
		var nextAttempt int64
		if eligibility.WaitReason != "" {
			nextAttempt = now + 60
		} else if reward.DueAt > now {
			nextAttempt = reward.DueAt
		}
		if nextAttempt > 0 {
			return tx.Model(&UserReward{}).Where("id = ? AND status = ? AND version = ?", reward.ID, UserRewardPending, reward.Version).
				Updates(map[string]any{"next_attempt_at": nextAttempt, "version": reward.Version + 1}).Error
		}
		switch reward.Kind {
		case "inviter", "invitee", "first_purchase", "first_subscription":
		default:
			return errors.New("invalid reward kind")
		}
		if reward.Quota <= 0 || reward.Quota > common.MaxWalletQuota || (reward.Destination != "wallet" && reward.Destination != "affiliate") {
			return errors.New("invalid reward quota or destination")
		}
		result := tx.Model(&UserReward{}).Where("id = ? AND status = ? AND version = ?", reward.ID, UserRewardPending, reward.Version).
			Updates(map[string]any{"status": UserRewardPaid, "paid_at": now, "last_error": "", "version": reward.Version + 1, "cache_sync_pending": reward.Destination == "wallet"})
		if result.Error != nil {
			return result.Error
		}
		if result.RowsAffected != 1 {
			return ErrUserRewardConflict
		}
		user := eligibility.User
		if reward.Destination == "affiliate" {
			result = tx.Model(&User{}).Where("id = ? AND aff_quota <= ? AND aff_history <= ?", user.Id, common.MaxWalletQuota-reward.Quota, common.MaxWalletQuota-reward.Quota).
				Updates(map[string]any{"aff_quota": gorm.Expr("aff_quota + ?", reward.Quota), "aff_history": gorm.Expr("aff_history + ?", reward.Quota)})
			if result.Error != nil {
				return result.Error
			}
			if result.RowsAffected != 1 {
				return ErrWalletQuotaLimitExceeded
			}
		} else {
			// Preserve the existing prepared/applied protocol and reservations.
			if err := prepareUserRewardCache(reward.ID, user.Id); err != nil {
				return err
			}
			if err := creditTopUpQuota(tx, user.Id, reward.Quota, nil); err != nil {
				return err
			}
			profile, err := userCreditProfileWithTx(tx, user, "", 0)
			if err != nil {
				return err
			}
			profile.RewardPrincipalRemaining += min(reward.Quota, common.MaxWalletQuota-profile.RewardPrincipalRemaining)
			if err = tx.Save(&profile).Error; err != nil {
				return err
			}
			paidUserID = user.Id
		}
		return nil
	})
	if err == nil && paidUserID > 0 {
		err = syncUserRewardCache(id, paidUserID)
	}
	return err
}

const prepareUserRewardCacheScript = `
if tonumber(redis.call('HGET', KEYS[1], 'Id') or '0') ~= tonumber(ARGV[1])
  or tonumber(redis.call('HGET', KEYS[1], 'CacheSchema') or '0') ~= tonumber(ARGV[2])
  or redis.call('HEXISTS', KEYS[1], 'Quota') == 0 then
  return 0
end
redis.call('HSETNX', KEYS[1], ARGV[3], 'prepared')
return 1`

const syncUserRewardCacheScript = `
if tonumber(redis.call('HGET', KEYS[1], 'Id') or '0') ~= tonumber(ARGV[1])
  or tonumber(redis.call('HGET', KEYS[1], 'CacheSchema') or '0') ~= tonumber(ARGV[2])
  or redis.call('HEXISTS', KEYS[1], 'Quota') == 0 then
  return 0
end
if redis.call('HGET', KEYS[1], ARGV[3]) ~= 'prepared' then
  return 0
end
redis.call('HINCRBY', KEYS[1], 'Quota', ARGV[4])
redis.call('HSET', KEYS[1], ARGV[3], 'applied')
return 1`

// The marker shares the balance hash's lifetime. Retrying an uncertain Redis
// response or failed SQL acknowledgement cannot credit it twice. Hash eviction,
// expiry or Redis restart removes both; its replacement hydrates committed SQL.
func prepareUserRewardCache(rewardID int64, userID int) error {
	if !common.RedisEnabled {
		return nil
	}
	return common.RDB.Eval(context.Background(), prepareUserRewardCacheScript,
		[]string{getUserCacheKey(userID)}, userID, userCacheSchemaVersion, fmt.Sprintf("Reward:%d", rewardID)).Err()
}

func syncUserRewardCache(rewardID int64, userID int) error {
	var reward UserReward
	if err := DB.Where("id = ? AND user_id = ? AND status = ?", rewardID, userID, UserRewardPaid).First(&reward).Error; err != nil {
		return err
	}
	if !reward.CacheSyncPending {
		return nil
	}
	if common.RedisEnabled {
		if err := common.RDB.Eval(context.Background(), syncUserRewardCacheScript,
			[]string{getUserCacheKey(userID)}, userID, userCacheSchemaVersion, fmt.Sprintf("Reward:%d", rewardID), reward.Quota).Err(); err != nil {
			return err
		}
	}
	return DB.Model(&UserReward{}).Where("id = ? AND status = ? AND cache_sync_pending = ?", rewardID, UserRewardPaid, true).
		Updates(map[string]any{"cache_sync_pending": false, "version": gorm.Expr("version + 1")}).Error
}

// ProcessUserOperations runs bounded batches. Failed payouts remain pending and are
// retried after a bounded delay; the primary DB claim and credit commit together.
func ProcessUserOperations(now int64) error {
	if now <= 0 {
		now = common.GetTimestamp()
	}
	var firstError error
	if err := ProcessUserQuotaAdjustmentSync(now); err != nil {
		firstError = err
	}
	if err := ProcessUserReferralRewards(now); err != nil && firstError == nil {
		firstError = err
	}
	if err := ProcessAnnualUserLevels(now); err != nil && firstError == nil {
		firstError = err
	}
	var err error
	var cachePending []UserReward
	if err = DB.Where("cache_sync_pending = ?", true).Order("id").Limit(userOperationBatchSize).Find(&cachePending).Error; err != nil {
		return err
	}
	for _, reward := range cachePending {
		if err = syncUserRewardCache(reward.ID, reward.UserID); err != nil && firstError == nil {
			firstError = err
		}
	}
	var rewards []UserReward
	if err = DB.Where("status = ? AND next_attempt_at <= ?", UserRewardPending, now).Order("next_attempt_at, id").Limit(userOperationBatchSize).Find(&rewards).Error; err != nil {
		return err
	}
	for _, reward := range rewards {
		if err = payUserReward(reward.ID, now); err != nil {
			if retryErr := recordUserRewardFailure(reward, now, err); retryErr != nil && firstError == nil {
				firstError = retryErr
			}
			if firstError == nil {
				firstError = err
			}
		}
	}
	return firstError
}
