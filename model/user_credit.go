package model

import (
	"errors"
	"math"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/QuantumNous/new-api/common"
	"github.com/shopspring/decimal"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

var ErrUserCreditConfigConflict = errors.New("user credit configuration changed; reload before saving")

func DefaultUserCreditConfig() UserCreditConfig {
	unitQuota := 1
	if finiteCreditNumber(common.QuotaPerUnit, 0.000001, float64(common.MaxWalletQuota)) {
		unitQuota, _ = common.WalletQuotaFromDecimalStrict(decimal.NewFromFloat(common.QuotaPerUnit))
		unitQuota = max(1, unitQuota)
	}
	amountOptions := []int{unitQuota}
	for _, multiple := range []int{10, 50} {
		if unitQuota <= common.MaxWalletQuota/multiple {
			amountOptions = append(amountOptions, unitQuota*multiple)
		}
	}
	return UserCreditConfig{
		Enabled:       true,
		Levels:        []UserCreditLevel{{ID: "basic", Name: "Basic"}},
		FirstPurchase: UserPurchaseRewardConfig{Mode: "fixed", DelaySeconds: 300, MinPurchaseQuota: 1},
		Subscription:  UserPurchaseRewardConfig{Mode: "fixed", DelaySeconds: 300, MinPurchaseQuota: 1},
		Withdrawal:    UserWithdrawalConfig{MinQuota: unitQuota, AmountOptions: amountOptions, AllowCustomAmount: true},
	}
}

func GetUserCreditConfig() (UserCreditConfig, error) { return getUserCreditConfigWithTx(DB) }

func getUserCreditConfigWithTx(tx *gorm.DB) (UserCreditConfig, error) {
	var row UserCreditConfigRecord
	err := tx.First(&row, 1).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return DefaultUserCreditConfig(), nil
	}
	if err != nil {
		return UserCreditConfig{}, err
	}
	config, err := userCreditConfigFromStoredJSON(row.ConfigJSON)
	config.Version = row.Version
	return config, err
}

// EffectiveUserReferralMode accepts historical policies without an explicit mode.
// New policies store the choice independently of wallet accounting readiness.
func EffectiveUserReferralMode(referral UserReferralConfig) string {
	if referral.Mode != "" {
		return referral.Mode
	}
	if !referral.Enabled {
		return UserReferralModeOff
	}
	return legacyWalletCommissionBasis()
}

// InitUserReferralMode installs the publication row before accepting writers and
// freezes legacy policy selection before any first-time wallet cutover.
func InitUserReferralMode() error {
	if !common.IsMasterNode {
		return nil
	}
	return DB.Transaction(func(tx *gorm.DB) error {
		var row UserCreditConfigRecord
		err := lockForUpdate(tx).First(&row, 1).Error
		if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
			return err
		}
		if errors.Is(err, gorm.ErrRecordNotFound) {
			config := DefaultUserCreditConfig()
			config.Referral.Mode = UserReferralModeOff
			config.Version = 1
			payload, err := common.Marshal(config)
			if err != nil {
				return err
			}
			return tx.Clauses(clause.OnConflict{DoNothing: true}).Create(&UserCreditConfigRecord{ID: 1, Version: config.Version, ConfigJSON: string(payload), ReferralHistoryReady: true}).Error
		}
		config, err := userCreditConfigFromStoredJSON(row.ConfigJSON)
		if err != nil {
			return err
		}
		updates := make(map[string]any, 2)
		if config.Referral.Mode == "" {
			config.Referral.Mode = EffectiveUserReferralMode(config.Referral)
			config.Version = row.Version
			payload, err := common.Marshal(config)
			if err != nil {
				return err
			}
			updates["config_json"] = string(payload)
		}
		if !row.ReferralHistoryReady {
			if err := backfillReferralModeHistoryWithTx(tx, row.Version); err != nil {
				return err
			}
			updates["referral_history_ready"] = true
		}
		if len(updates) == 0 {
			return nil
		}
		return tx.Model(&row).UpdateColumns(updates).Error
	})
}

// Only persisted policies receive the legacy delay conversion. API decoding uses
// UserCreditConfig directly, so removed fields cannot configure new policies.
func userCreditConfigFromStoredJSON(payload string) (UserCreditConfig, error) {
	config := DefaultUserCreditConfig()
	if err := common.UnmarshalJsonStr(payload, &config); err != nil {
		return config, err
	}
	var legacy struct {
		Referral struct {
			DelaySeconds int64 `json:"delay_seconds"`
		} `json:"referral"`
		Levels []struct {
			ReferralDelaySeconds *int64 `json:"referral_delay_seconds"`
		} `json:"levels"`
	}
	if err := common.UnmarshalJsonStr(payload, &legacy); err != nil {
		return config, err
	}
	for i, level := range legacy.Levels {
		if level.ReferralDelaySeconds == nil {
			config.Levels[i].ReferralDelaySeconds = legacy.Referral.DelaySeconds
		}
	}
	// Legacy levels may depend on scores that no longer exist. Allow equal
	// contribution thresholds only when reading persisted facts, including a
	// purchase snapshot recorded before the operator edits that old policy.
	return config, validateUserCreditConfigPolicy(config, true)
}

func SaveUserCreditConfig(config UserCreditConfig) (UserCreditConfig, error) {
	saved, _, err := saveUserCreditConfig(config, "", false, false)
	return saved, err
}

func SaveUserCreditConfigWithCutover(config UserCreditConfig, previewToken string, authorization ...*AuthFlowAuthorization) (UserCreditConfig, *ReferralCutoverStatus, error) {
	return saveUserCreditConfig(config, previewToken, true, len(authorization) > 0, authorization...)
}

func saveUserCreditConfig(config UserCreditConfig, previewToken string, includeStatus, publish bool, authorization ...*AuthFlowAuthorization) (UserCreditConfig, *ReferralCutoverStatus, error) {
	var cutover *ReferralCutoverStatus
	err := DB.Transaction(func(tx *gorm.DB) error {
		if common.UsingMainDatabase(common.DatabaseTypeSQLite) {
			// Acquire SQLite's writer lock before reading the financial snapshot.
			if err := tx.Model(&UserCreditConfigRecord{}).Where("id = ?", 1).UpdateColumn("version", gorm.Expr("version")).Error; err != nil {
				return err
			}
		}
		epoch, err := readAnnualLevelEpoch(lockForUpdate(tx))
		if err != nil {
			return err
		}
		annual := epoch.StartedAt > 0 || (publish && publishesAnnualLevelPolicy(false, config))
		if err := validateUserCreditConfig(config, annual); err != nil {
			return err
		}
		previous, err := getUserCreditConfigWithTx(lockForUpdate(tx))
		if err != nil {
			return err
		}
		if err := validateUserCreditPolicyChanges(previous, config); err != nil {
			return err
		}
		var actor User
		if len(authorization) > 0 {
			if len(authorization) != 1 || authorization[0] == nil {
				return ErrUserSessionInactive
			}
			actorID := authorization[0].UserID
			actor, err = lockUserReferralParticipants(tx, actorID, actorID)
			if err != nil {
				return err
			}
			if err := validateUserReferralAuthorization(tx, actorID, authorization); err != nil {
				return err
			}
		}
		now := common.GetTimestamp()
		fromMode, toMode := EffectiveUserReferralMode(previous.Referral), EffectiveUserReferralMode(config.Referral)
		if toMode == UserReferralBasisConsumption && fromMode != toMode {
			blocked, err := referralCutoverBlocksConsumption(tx)
			if err != nil {
				return err
			}
			if blocked {
				return ErrReferralCutoverPending
			}
		}
		modeEffectiveAt, err := publishReferralCutoverWithTx(tx, previous, config, previewToken, now)
		if err != nil {
			return err
		}
		config.Referral.ModeEffectiveFrom = previous.Referral.ModeEffectiveFrom
		if fromMode != toMode {
			config.Referral.ModeEffectiveFrom = max(modeEffectiveAt, previous.Referral.ModeEffectiveFrom)
		}
		if config.Referral.Mode != "" {
			config.Referral.Enabled = config.Referral.Mode != UserReferralModeOff
		} else if previous.Referral.Mode != "" {
			config.Referral.Mode = EffectiveUserReferralMode(config.Referral)
		}
		// This activation boundary is server owned and survives disable/re-enable.
		config.Referral.EffectiveFrom = previous.Referral.EffectiveFrom
		if config.Referral.Enabled && config.Referral.EffectiveFrom == 0 {
			config.Referral.EffectiveFrom = now
		}
		// The weighting rule is assigned by the server when an annual policy is published.
		config.ContributionRuleVersion = previous.ContributionRuleVersion
		if annual {
			config = weightedAnnualLevelPolicy(config)
			if epoch.StartedAt == 0 {
				epoch, err = captureAnnualLevelActivation(tx, now)
				if err != nil {
					return err
				}
				config.contributionReceiptCutoff = annualLevelActivationCutoff(epoch)
				if err := recordAnnualLevelRetentionWithTx(tx, previous, config); err != nil {
					return err
				}
				if err := tx.Save(&epoch).Error; err != nil {
					return err
				}
			}
		}
		config.annualLevelsEnabled = annual
		payload, err := common.Marshal(config)
		if err != nil {
			return err
		}
		if config.Version == 0 {
			row := UserCreditConfigRecord{ID: 1, Version: 1, ConfigJSON: string(payload)}
			result := tx.Clauses(clause.OnConflict{DoNothing: true}).Create(&row)
			if result.Error != nil {
				return result.Error
			}
			if result.RowsAffected != 1 {
				return ErrUserCreditConfigConflict
			}
		} else {
			result := tx.Model(&UserCreditConfigRecord{}).Where("id = ? AND version = ?", 1, config.Version).
				Updates(map[string]any{"version": config.Version + 1, "config_json": string(payload)})
			if result.Error != nil {
				return result.Error
			}
			if result.RowsAffected != 1 {
				return ErrUserCreditConfigConflict
			}
		}
		if fromMode != toMode {
			change := UserReferralModeChange{ConfigVersion: config.Version + 1, FromMode: fromMode, ToMode: toMode, EffectiveAt: config.Referral.ModeEffectiveFrom, ActorID: actor.Id, ActorName: actor.Username}
			if err := tx.Create(&change).Error; err != nil {
				return err
			}
		}
		if annual {
			if err := saveUserLevelPolicyRevisionWithTx(tx, config.Version+1, now, config); err != nil {
				return err
			}
		}
		if includeStatus {
			cutover, err = latestReferralCutoverStatus(tx, common.GetTimestamp())
			return err
		}
		return nil
	}, annualLevelWriteOptions())
	if err == nil {
		config.Version++
	}
	return config, cutover, err
}

// Persisted seconds remain exact. Only new or changed policy durations are
// required to use whole minutes; identify levels by ID, not row position.
func validateUserCreditPolicyChanges(previous, next UserCreditConfig) error {
	if previous.Version != next.Version {
		return ErrUserCreditConfigConflict
	}
	delays := [][2]int64{
		{previous.FirstPurchase.DelaySeconds, next.FirstPurchase.DelaySeconds},
		{previous.Subscription.DelaySeconds, next.Subscription.DelaySeconds},
	}
	levelDelays := make(map[string]int64, len(previous.Levels))
	for _, level := range previous.Levels {
		levelDelays[level.ID] = level.ReferralDelaySeconds
	}
	for _, level := range next.Levels {
		delays = append(delays, [2]int64{levelDelays[level.ID], level.ReferralDelaySeconds})
	}
	for _, delay := range delays {
		if delay[0] != delay[1] && delay[1]%60 != 0 {
			return common.NewMessage("Use whole minutes for new or changed delays")
		}
	}
	return nil
}

func ValidateUserCreditPolicyDraft(config UserCreditConfig) error {
	previous, _, err := GetUserCreditConfigAndCutover(false)
	if err != nil {
		return err
	}
	if err := validateUserCreditConfig(config, publishesAnnualLevelPolicy(previous.AnnualLevelsEnabled(), config)); err != nil {
		return err
	}
	return validateUserCreditPolicyChanges(previous, config)
}

func publishesAnnualLevelPolicy(active bool, draft UserCreditConfig) bool {
	return active || (draft.Enabled && len(draft.Levels) > 1)
}

func weightedAnnualLevelPolicy(config UserCreditConfig) UserCreditConfig {
	config.ContributionRuleVersion = annualLevelWeightedRule
	config.Levels = slices.Clone(config.Levels)
	for i := range config.Levels {
		config.Levels[i].MinInvitedPurchasers = 0
	}
	return config
}

func validateUserCreditConfig(config UserCreditConfig, annual bool) error {
	if EffectiveUserReferralMode(config.Referral) == UserReferralBasisConsumption && WalletCommissionCutoverAt() == 0 {
		return common.NewMessage("Wallet accounting must be ready before enabling consumption commission")
	}
	if annual {
		config = weightedAnnualLevelPolicy(config)
	}
	return validateUserCreditConfigPolicy(config, false)
}

func validateUserCreditConfigPolicy(config UserCreditConfig, allowDuplicateThresholds bool) error {
	if config.Version < 0 || config.Version >= math.MaxInt64 || len(config.Levels) == 0 || len(config.Levels) > 32 {
		return errors.New("invalid credit configuration version or levels")
	}
	if config.Referral.EffectiveFrom < 0 || (config.Referral.Mode != "" && !slices.Contains([]string{UserReferralModeOff, UserReferralBasisPurchase, UserReferralBasisConsumption}, config.Referral.Mode)) {
		return common.NewMessage("Invalid referral policy")
	}
	withdrawal := config.Withdrawal
	if withdrawal.MinQuota < 0 || withdrawal.MinQuota > common.MaxWalletQuota || (withdrawal.Enabled && withdrawal.MinQuota < 1) || withdrawal.MaxQuota < 0 || withdrawal.MaxQuota > common.MaxWalletQuota || (withdrawal.MaxQuota > 0 && withdrawal.MaxQuota < withdrawal.MinQuota) || len(withdrawal.AmountOptions) > 32 {
		return common.NewMessage("Invalid withdrawal policy")
	}
	options := map[int]bool{}
	for _, quota := range withdrawal.AmountOptions {
		if quota < max(1, withdrawal.MinQuota) || quota > common.MaxWalletQuota || (withdrawal.MaxQuota > 0 && quota > withdrawal.MaxQuota) || options[quota] {
			return common.NewMessage("Invalid withdrawal amount options")
		}
		options[quota] = true
	}
	if withdrawal.Enabled && !withdrawal.AllowCustomAmount && len(options) == 0 {
		return common.NewMessage("Withdrawal amount options are required")
	}
	ids := map[string]bool{}
	for i, level := range config.Levels {
		if strings.TrimSpace(level.ID) == "" || len(level.ID) > 64 || ids[level.ID] || strings.TrimSpace(level.Name) == "" || len(level.Name) > 128 {
			return errors.New("credit levels require unique IDs and names")
		}
		ids[level.ID] = true
		if !finiteCreditNumber(level.ReferralPercentage, 0, 100) || level.ReferralDelaySeconds < 0 || level.ReferralDelaySeconds > 365*86400 || level.MinInvitedPurchasers < 0 || level.MinInvitedPurchasers > common.MaxQuota || level.MinReferralPurchaseQuota < 0 || level.MinReferralPurchaseQuota > common.MaxWalletQuota {
			return common.NewMessage("Invalid referral level benefits or requirements")
		}
		if i == 0 {
			if level.MinInvitedPurchasers != 0 || level.MinReferralPurchaseQuota != 0 {
				return errors.New("base credit level cannot require referral contributions")
			}
			continue
		}
		previous := config.Levels[i-1]
		if level.MinInvitedPurchasers < previous.MinInvitedPurchasers || level.MinReferralPurchaseQuota < previous.MinReferralPurchaseQuota || (!allowDuplicateThresholds && level.MinInvitedPurchasers == previous.MinInvitedPurchasers && level.MinReferralPurchaseQuota == previous.MinReferralPurchaseQuota) {
			return errors.New("credit level contribution requirements must increase without decreasing either threshold")
		}
		if level.ReferralPercentage < previous.ReferralPercentage || level.ReferralDelaySeconds > previous.ReferralDelaySeconds {
			return common.NewMessage("Higher referral levels cannot reduce benefits")
		}
	}
	for _, reward := range []UserPurchaseRewardConfig{config.FirstPurchase, config.Subscription} {
		if reward.Mode != "fixed" && reward.Mode != "percentage" {
			return errors.New("purchase reward mode must be fixed or percentage")
		}
		if !finiteCreditNumber(reward.Percentage, 0, 100) || reward.DelaySeconds < 0 || reward.DelaySeconds > 365*86400 {
			return errors.New("invalid purchase reward percentage or delay")
		}
		for _, value := range []int{reward.FixedQuota, reward.MaxRewardQuota, reward.MinPurchaseQuota} {
			if value < 0 || value > common.MaxWalletQuota {
				return errors.New("invalid purchase reward quota")
			}
		}
	}
	return nil
}

func finiteCreditNumber(value, minimum, maximum float64) bool {
	return !math.IsNaN(value) && !math.IsInf(value, 0) && value >= minimum && value <= maximum
}

// historicalUserPurchaseQuota includes all retained history, including soft-deleted codes.
// Grouped aggregates keep initialization bounded in memory regardless of account age.
func historicalUserPurchaseQuota(tx *gorm.DB, userID int, excludeKind string, excludeID int) (int, error) {
	var groups []struct {
		PaymentProvider string
		Amount          decimal.Decimal
		Money           decimal.Decimal
	}
	query := tx.Model(&TopUp{}).Where("user_id = ? AND status = ?", userID, common.TopUpStatusSuccess)
	if excludeKind == "topup" {
		query = query.Where("id <> ?", excludeID)
	}
	var directQuota decimal.Decimal
	direct := tx.Table("user_credit_purchases AS purchase").
		Joins("JOIN top_ups AS orders ON orders.id = purchase.source_id AND orders.user_id = purchase.user_id").
		Where("purchase.user_id = ? AND purchase.source_kind = ? AND orders.payment_provider = ? AND orders.status = ? AND purchase.credited_quota > 0 AND purchase.credited_quota <= ?",
			userID, "topup", PaymentProviderAlipayDirect, common.TopUpStatusSuccess, common.MaxWalletQuota)
	if excludeKind == "topup" {
		direct = direct.Where("orders.id <> ?", excludeID)
	}
	if err := direct.Select("COALESCE(SUM(purchase.credited_quota), 0)").Scan(&directQuota).Error; err != nil {
		return 0, err
	}
	query = query.Where("COALESCE(payment_provider, '') <> ?", PaymentProviderAlipayDirect)
	if err := query.Select("payment_provider, COALESCE(SUM(amount), 0) AS amount, COALESCE(SUM(money), 0) AS money").Group("payment_provider").Find(&groups).Error; err != nil {
		return 0, err
	}
	if !finiteCreditNumber(common.QuotaPerUnit, 0.000001, float64(common.MaxWalletQuota)) {
		return 0, ErrInvalidTopUpQuota
	}
	total := directQuota
	for _, group := range groups {
		amount := group.Amount.Mul(decimal.NewFromFloat(common.QuotaPerUnit))
		if group.PaymentProvider == PaymentProviderStripe {
			amount = group.Money.Mul(decimal.NewFromFloat(common.QuotaPerUnit))
		}
		if group.PaymentProvider == PaymentProviderCreem {
			amount = group.Amount
		}
		if amount.IsPositive() {
			total = total.Add(amount)
		}
	}
	var redemptionTotal decimal.Decimal
	query = tx.Unscoped().Model(&Redemption{}).Where("used_user_id = ? AND status = ? AND quota > 0", userID, common.RedemptionCodeStatusUsed)
	if excludeKind == "redemption" {
		query = query.Where("id <> ?", excludeID)
	}
	if err := query.Select("COALESCE(SUM(quota), 0)").Scan(&redemptionTotal).Error; err != nil {
		return 0, err
	}
	total = total.Add(redemptionTotal)
	return common.WalletQuotaFromDecimalStrict(decimal.Min(total, decimal.NewFromInt(common.MaxWalletQuota)))
}

func userCreditProfileWithTx(tx *gorm.DB, user User, excludeKind string, excludeID int) (UserCreditProfile, error) {
	var profile UserCreditProfile
	err := lockForUpdate(tx).First(&profile, "user_id = ?", user.Id).Error
	if !errors.Is(err, gorm.ErrRecordNotFound) {
		return profile, err
	}
	purchased, err := historicalUserPurchaseQuota(tx, user.Id, excludeKind, excludeID)
	if err != nil {
		return profile, err
	}
	// Past grants cannot be reconstructed from today's signup settings. Existing
	// balance remains unproven principal; only new, recorded settlements earn
	// consumption credit after this conservative balance has been spent.
	profile = UserCreditProfile{UserID: user.Id, PurchasedQuota: purchased,
		RewardPrincipalRemaining: max(0, min(user.Quota, common.MaxWalletQuota))}
	return profile, tx.Create(&profile).Error
}

func creditSnapshot(config UserCreditConfig, user User, profile UserCreditProfile, risk UserRiskState) UserCreditSnapshot {
	level := config.Levels[0]
	if config.Enabled {
		for i, candidate := range config.Levels {
			// Old score-only levels can have identical contribution thresholds.
			// Keep them editable and available to explicit overrides, but never
			// infer a higher automatic benefit from a removed score requirement.
			if i > 0 && candidate.MinInvitedPurchasers == config.Levels[i-1].MinInvitedPurchasers && candidate.MinReferralPurchaseQuota == config.Levels[i-1].MinReferralPurchaseQuota {
				continue
			}
			if profile.InvitedPurchasers >= candidate.MinInvitedPurchasers && profile.ReferralPurchaseQuota >= candidate.MinReferralPurchaseQuota {
				level = candidate
			}
		}
		for _, candidate := range config.Levels {
			if candidate.ID == profile.LevelOverride {
				level = candidate
			}
		}
	}
	return UserCreditSnapshot{UserID: user.Id, EffectiveLevel: level, Benefits: level,
		PurchaseQuota: profile.PurchasedQuota, NormalConsumptionQuota: profile.NormalConsumptionQuota, SuccessfulRequests: profile.SuccessfulRequests,
		InvitedPurchasers: profile.InvitedPurchasers, ReferralPurchaseQuota: profile.ReferralPurchaseQuota, EarningsPaused: risk.Blocked}
}

func GetUserCreditSnapshot(userID int) (UserCreditSnapshot, error) {
	var snapshot UserCreditSnapshot
	err := DB.Transaction(func(tx *gorm.DB) error {
		if err := lockUserReferralSequence(tx, userID); err != nil {
			return err
		}
		epoch, err := readAnnualLevelEpoch(lockForUpdate(tx))
		if err != nil {
			return err
		}
		annual := epoch.StartedAt > 0
		var user User
		if err := lockForUpdate(tx).First(&user, userID).Error; err != nil {
			return err
		}
		config, err := getUserCreditConfigWithTx(tx)
		if err != nil {
			return err
		}
		profile, err := userCreditProfileWithTx(tx, user, "", 0)
		if err != nil {
			return err
		}
		var risk UserRiskState
		if err = tx.Where("user_id = ?", userID).Take(&risk).Error; err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
			return err
		}
		snapshot = creditSnapshot(config, user, profile, risk)
		if annual {
			now := common.GetTimestamp()
			state, policy, err := advanceAnnualLevelWithTx(tx, userID, now, profile.LevelOverride)
			if err != nil {
				return err
			}
			progress, err := annualLevelProgressWithTx(tx, userID, now, policy, state)
			if err != nil {
				return err
			}
			snapshot.EffectiveLevel = annualEffectiveLevel(policy, state, profile.LevelOverride)
			snapshot.Benefits = snapshot.EffectiveLevel
			snapshot.AnnualLevel = &progress
		}
		return nil
	}, annualLevelWriteOptions())
	return snapshot, err
}

func RecordUserVerifiedEmail(userID int, email string) error {
	email = NormalizeEmail(email)
	if email == "" {
		return errors.New("verified email is empty")
	}
	return DB.Transaction(func(tx *gorm.DB) error {
		var user User
		if err := lockForUpdate(tx).First(&user, userID).Error; err != nil {
			return err
		}
		if NormalizeEmail(user.Email) != email {
			return errors.New("verified email does not match account")
		}
		if _, err := userCreditProfileWithTx(tx, user, "", 0); err != nil {
			return err
		}
		return tx.Model(&UserCreditProfile{}).Where("user_id = ?", userID).Update("verified_email", email).Error
	})
}

// RecordUserCreditUsage accepts only successful, final, positive-cost settlements.
// RequestID is stable across callback retries and independent for distinct requests.
func RecordUserCreditUsage(userID int, requestID string, quota int, now int64) error {
	if userID <= 0 || requestID == "" || len(requestID) > 128 || quota <= 0 || quota > common.MaxWalletQuota || now <= 0 {
		return errors.New("invalid settled user credit usage")
	}
	return DB.Transaction(func(tx *gorm.DB) error {
		var user User
		if err := lockForUpdate(tx).First(&user, userID).Error; err != nil {
			return err
		}
		return recordUserCreditUsageWithTx(tx, user, requestID, quota, now)
	})
}

func recordUserCreditUsageWithTx(tx *gorm.DB, user User, requestID string, quota int, now int64) error {
	profile, err := userCreditProfileWithTx(tx, user, "", 0)
	if err != nil {
		return err
	}
	giftUsed := min(quota, profile.RewardPrincipalRemaining)
	usage := UserCreditUsage{UserID: user.Id, RequestID: requestID, Quota: quota, NormalQuota: quota - giftUsed, CreatedAt: now}
	result := tx.Clauses(clause.OnConflict{DoNothing: true}).Create(&usage)
	if result.Error != nil || result.RowsAffected == 0 {
		return result.Error
	}
	profile.RewardPrincipalRemaining -= giftUsed
	profile.NormalConsumptionQuota += min(usage.NormalQuota, common.MaxWalletQuota-profile.NormalConsumptionQuota)
	profile.SuccessfulRequests = min(common.MaxQuota, profile.SuccessfulRequests+1)
	if profile.FirstUsageAt == 0 || now < profile.FirstUsageAt {
		profile.FirstUsageAt = now
	}
	profile.LastUsageAt = max(profile.LastUsageAt, now)
	return tx.Save(&profile).Error
}

func ApplyUserCreditAdminChange(userID, actorID int, change UserCreditAdminChange, authorizations ...*AuthFlowAuthorization) error {
	change.Reason = strings.TrimSpace(change.Reason)
	if userID <= 0 || actorID <= 0 || change.Reason == "" || len(change.Reason) > 200 || !utf8.ValidString(change.Reason) {
		return errors.New("invalid credit administration change")
	}
	now := common.GetTimestamp()
	details, err := common.Marshal(change)
	if err != nil {
		return err
	}
	return DB.Transaction(func(tx *gorm.DB) error {
		if err := lockUserReferralSequence(tx, userID); err != nil {
			return err
		}
		epoch, err := readAnnualLevelEpoch(lockForUpdate(tx))
		if err != nil {
			return err
		}
		annual := epoch.StartedAt > 0
		user, err := lockUserReferralParticipants(tx, userID, actorID)
		if err != nil {
			return err
		}
		if user.DeletedAt.Valid {
			return gorm.ErrRecordNotFound
		}
		if err = validateUserReferralAuthorization(tx, actorID, authorizations); err != nil {
			return err
		}
		config, err := getUserCreditConfigWithTx(tx)
		if err != nil {
			return err
		}
		if change.LevelOverride != "" && !slices.ContainsFunc(config.Levels, func(level UserCreditLevel) bool { return level.ID == change.LevelOverride }) {
			return errors.New("credit level does not exist")
		}
		profile, err := userCreditProfileWithTx(tx, user, "", 0)
		if err != nil {
			return err
		}
		now = common.GetTimestamp()
		if annual && profile.LevelOverride != change.LevelOverride {
			state, policy, err := advanceAnnualLevelWithTx(tx, userID, now, profile.LevelOverride)
			if err != nil {
				return err
			}
			if err := recordAnnualLevelOverrideWithTx(tx, &state, policy, change.LevelOverride, now); err != nil {
				return err
			}
		}
		profile.LevelOverride = change.LevelOverride
		if err = tx.Save(&profile).Error; err != nil {
			return err
		}
		if change.EarningsPaused != nil {
			if err = setUserEarningsPausedWithTx(tx, userID, *change.EarningsPaused, now); err != nil {
				return err
			}
		}
		return tx.Create(&UserRiskEvent{UserID: userID, ActorID: actorID, Kind: "admin_change", Reasons: change.Reason, Details: string(details), CreatedAt: now}).Error
	}, annualLevelWriteOptions())
}
