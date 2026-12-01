package model

import (
	"database/sql"
	"errors"

	"github.com/QuantumNous/new-api/common"
	"github.com/shopspring/decimal"
	"gorm.io/gorm"
)

type UserOperationsAlert struct {
	Code  string `json:"code"`
	Count int64  `json:"count"`
}
type UserOperationsHealth struct {
	GeneratedAt        int64                 `json:"generated_at"`
	PausedRewards      int64                 `json:"paused_rewards"`
	CacheSyncPending   int64                 `json:"cache_sync_pending"`
	PendingRewardQuota int                   `json:"pending_reward_quota"`
	Alerts             []UserOperationsAlert `json:"alerts"`
}

func GetUserOperationsHealth() (UserOperationsHealth, error) {
	now := common.GetTimestamp()
	result := UserOperationsHealth{GeneratedAt: now, Alerts: []UserOperationsAlert{}}
	for _, metric := range []struct {
		query *gorm.DB
		out   *int64
	}{
		{DB.Model(&UserReward{}).Where("status = ?", UserRewardPaused), &result.PausedRewards},
		{DB.Model(&UserReward{}).Where("cache_sync_pending = ?", true), &result.CacheSyncPending},
	} {
		if err := metric.query.Count(metric.out).Error; err != nil {
			return result, err
		}
	}
	var manualPending int64
	if err := DB.Model(&UserQuotaAdjustmentSync{}).Where("cache_sync_pending = ?", true).Count(&manualPending).Error; err != nil {
		return result, err
	}
	result.CacheSyncPending += manualPending
	var pending decimal.Decimal
	if err := DB.Model(&UserReward{}).Where("status IN ?", []string{UserRewardPending, UserRewardPaused}).Select("COALESCE(SUM(quota),0)").Scan(&pending).Error; err != nil {
		return result, err
	}
	pendingQuota, err := common.WalletQuotaFromDecimalStrict(decimal.Min(pending, decimal.NewFromInt(common.MaxWalletQuota)))
	if err != nil {
		return result, err
	}
	result.PendingRewardQuota = pendingQuota
	if result.CacheSyncPending > 0 {
		result.Alerts = append(result.Alerts, UserOperationsAlert{Code: "cache_sync_pending", Count: result.CacheSyncPending})
	}
	return result, nil
}

type UserCreditPreviewLevel struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	BeforeCount int64  `json:"before_count"`
	AfterCount  int64  `json:"after_count"`
}
type UserCreditPolicyPreview struct {
	GeneratedAt              int64                    `json:"generated_at"`
	UsersEvaluated           int64                    `json:"users_evaluated"`
	LevelChanges             int64                    `json:"level_changes"`
	ReferralBenefitChanges   int64                    `json:"referral_benefit_changes"`
	RetainedUntilReviewUsers int64                    `json:"retained_until_review_users"`
	Levels                   []UserCreditPreviewLevel `json:"levels"`
	Notes                    []string                 `json:"notes"`
	CommissionCutover        *ReferralCutoverPreview  `json:"commission_cutover,omitempty"`
}

// Preview uses current contribution facts without initializing profiles or
// changing configuration, account state, earnings holds or frozen rewards.
func PreviewUserCreditPolicy(config UserCreditConfig) (UserCreditPolicyPreview, error) {
	return previewUserCreditPolicy(config, false, 0, 0)
}

func PreviewUserCreditPolicyWithCutover(config UserCreditConfig, offset, limit int) (UserCreditPolicyPreview, error) {
	return previewUserCreditPolicy(config, true, offset, limit)
}

func previewUserCreditPolicy(config UserCreditConfig, includeCutover bool, offset, limit int) (UserCreditPolicyPreview, error) {
	result := UserCreditPolicyPreview{GeneratedAt: common.GetTimestamp(), Levels: []UserCreditPreviewLevel{}, Notes: []string{"Preview uses current facts and does not change accounts or pending rewards."}}
	options := &sql.TxOptions{ReadOnly: true}
	if !common.UsingMainDatabase(common.DatabaseTypeSQLite) {
		options.Isolation = sql.LevelRepeatableRead
	}
	err := DB.Transaction(func(db *gorm.DB) error {
		epoch, err := readAnnualLevelEpoch(db)
		if err != nil {
			return err
		}
		annual := publishesAnnualLevelPolicy(epoch.StartedAt > 0, config)
		if err := validateUserCreditConfig(config, annual); err != nil {
			return err
		}
		before, err := getUserCreditConfigWithTx(db)
		if err != nil {
			return err
		}
		if err := validateUserCreditPolicyChanges(before, config); err != nil {
			return err
		}
		if includeCutover && targetsPurchaseCutover(before, config) {
			preview, facts, err := scanReferralCutover(db, before, result.GeneratedAt, offset, limit, nil)
			if err != nil {
				return err
			}
			if preview.BlockingHoldCount == 0 {
				preview.Token, err = signReferralCutoverPreview(config, result.GeneratedAt, facts)
				if err != nil {
					return err
				}
			}
			result.CommissionCutover = &preview
		}
		if annual {
			config = weightedAnnualLevelPolicy(config)
		}
		initialPublication := annual && epoch.StartedAt == 0
		if initialPublication {
			activation, err := captureAnnualLevelActivation(db, result.GeneratedAt)
			if err != nil {
				return err
			}
			config.contributionReceiptCutoff = annualLevelActivationCutoff(activation)
			epoch = activation
		}
		if annual && !initialPublication {
			var latest UserLevelPolicyRevision
			if err := db.Order("version DESC").Take(&latest).Error; err != nil {
				return err
			}
			policy, err := annualLevelPolicyFromRevision(latest)
			if err != nil {
				return err
			}
			result.GeneratedAt = max(result.GeneratedAt, latest.EffectiveAt)
			config.ContributionRuleVersion = annualLevelWeightedRule
			config.contributionReceiptCutoff = policy.contributionReceiptCutoff
			if config.contributionReceiptCutoff == nil {
				config.contributionReceiptCutoff, err = captureAnnualLevelWeightedCutoff(db, result.GeneratedAt)
				if err != nil {
					return err
				}
			}
		}
		for _, level := range config.Levels {
			result.Levels = append(result.Levels, UserCreditPreviewLevel{ID: level.ID, Name: level.Name})
		}
		for _, level := range before.Levels {
			found := false
			for _, current := range result.Levels {
				found = found || current.ID == level.ID
			}
			if !found {
				result.Levels = append(result.Levels, UserCreditPreviewLevel{ID: level.ID, Name: level.Name})
			}
		}
		var users []User
		return db.Model(&User{}).FindInBatches(&users, 100, func(_ *gorm.DB, _ int) error {
			for _, user := range users {
				profile := UserCreditProfile{UserID: user.Id}
				if err := db.First(&profile, "user_id = ?", user.Id).Error; err != nil {
					if !errors.Is(err, gorm.ErrRecordNotFound) {
						return err
					}
				}
				oldSnapshot, newSnapshot := creditSnapshot(before, user, profile, UserRiskState{}), creditSnapshot(config, user, profile, UserRiskState{})
				if initialPublication {
					amounts, err := annualLevelInitialAmounts(db, user.Id, epoch, config.contributionReceiptCutoff, true)
					if err != nil {
						return err
					}
					halfQuota := amounts.halfQuota(true)
					state := UserAnnualLevelState{AutomaticLevelID: legacyAnnualLevelFloor(before, config, profile)}
					annualLevelRecalculate(config, &state, halfQuota, false)
					newSnapshot.EffectiveLevel = annualEffectiveLevel(config, state, profile.LevelOverride)
					newSnapshot.Benefits = newSnapshot.EffectiveLevel
					state.LevelID = newSnapshot.EffectiveLevel.ID
					if annualLevelRetained(config, state, halfQuota) {
						result.RetainedUntilReviewUsers++
					}
				} else if annual {
					state, current, err := evaluateAnnualLevelWithTx(db, user.Id, result.GeneratedAt, profile.LevelOverride)
					if err != nil {
						return err
					}
					amounts, err := annualLevelWindowAmounts(db, user.Id, state.EvaluatedAt, false, true, state.unseeded, true, config.contributionReceiptCutoff)
					if err != nil {
						return err
					}
					halfQuota := amounts.halfQuota(true)
					oldSnapshot.EffectiveLevel = annualEffectiveLevel(current, state, profile.LevelOverride)
					if !annualLevelRankingEqual(config, current) {
						annualLevelRecalculate(config, &state, halfQuota, false)
					}
					newSnapshot.EffectiveLevel = annualEffectiveLevel(config, state, profile.LevelOverride)
					state.LevelID = newSnapshot.EffectiveLevel.ID
					if annualLevelRetained(config, state, halfQuota) {
						result.RetainedUntilReviewUsers++
					}
					oldSnapshot.Benefits, newSnapshot.Benefits = oldSnapshot.EffectiveLevel, newSnapshot.EffectiveLevel
				}
				result.UsersEvaluated++
				if oldSnapshot.EffectiveLevel.ID != newSnapshot.EffectiveLevel.ID {
					result.LevelChanges++
				}
				if oldSnapshot.Benefits.ReferralPercentage != newSnapshot.Benefits.ReferralPercentage || oldSnapshot.Benefits.ReferralDelaySeconds != newSnapshot.Benefits.ReferralDelaySeconds {
					result.ReferralBenefitChanges++
				}
				for i := range result.Levels {
					if result.Levels[i].ID == oldSnapshot.EffectiveLevel.ID {
						result.Levels[i].BeforeCount++
					}
					if result.Levels[i].ID == newSnapshot.EffectiveLevel.ID {
						result.Levels[i].AfterCount++
					}
				}
			}
			return nil
		}).Error
	}, options)
	return result, err
}
