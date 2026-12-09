package model

import (
	"database/sql"
	"errors"
	"fmt"
	"slices"
	"sync/atomic"
	"time"

	"github.com/QuantumNous/new-api/common"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

const annualLevelWeightedRule = 1

var annualLevelWorkerCursor atomic.Int64
var annualLevelZone = time.FixedZone("UTC+08:00", 8*3600)

type UserAnnualLevelEpoch struct {
	ID             int   `gorm:"primaryKey;autoIncrement:false"`
	StartedAt      int64 `gorm:"not null"`
	LastPurchaseID int64 `gorm:"not null"`
	LastReceiptID  int64 `gorm:"not null"`
	LastRefundID   int64 `gorm:"not null"`
}

// UserAnnualLevelRetention freezes a qualifying legacy automatic level at the first annual publication.
type UserAnnualLevelRetention struct {
	UserID  int    `gorm:"primaryKey;autoIncrement:false"`
	LevelID string `gorm:"type:varchar(64);not null"`
}

type UserLevelPolicyRevision struct {
	Version     int64  `gorm:"primaryKey;autoIncrement:false"`
	EffectiveAt int64  `gorm:"not null;index"`
	ConfigJSON  string `gorm:"type:text;not null"`
}

type UserAnnualLevelState struct {
	UserID           int     `gorm:"primaryKey;autoIncrement:false"`
	Year             int     `gorm:"not null;index"`
	PolicyVersion    int64   `gorm:"not null;index"`
	AutomaticLevelID string  `gorm:"type:varchar(64);not null"`
	LevelID          string  `gorm:"type:varchar(64);not null"`
	LevelName        string  `gorm:"type:varchar(128);not null"`
	Percentage       float64 `gorm:"not null"`
	DelaySeconds     int64   `gorm:"not null"`
	EvaluatedAt      int64   `gorm:"not null"`
	OverrideSequence int64   `gorm:"not null"`

	// Present only when a read-only evaluation has simulated the initial seed.
	unseeded     *annualLevelSeed
	readOnly     bool
	historySince int64
}

type UserLevelHistory struct {
	ID                   int64   `json:"id" gorm:"primaryKey"`
	UserID               int     `json:"-" gorm:"not null;index:idx_user_level_history,priority:1;uniqueIndex:idx_user_level_history_key,priority:1"`
	BusinessKey          string  `json:"-" gorm:"type:varchar(128);not null;uniqueIndex:idx_user_level_history_key,priority:2"`
	EffectiveAt          int64   `json:"effective_at" gorm:"not null;index:idx_user_level_history,priority:2"`
	Reason               string  `json:"reason" gorm:"type:varchar(24);not null"`
	PreviousLevelID      string  `json:"previous_level_id" gorm:"type:varchar(64)"`
	LevelID              string  `json:"level_id" gorm:"type:varchar(64);not null"`
	PreviousLevelName    string  `json:"previous_level_name" gorm:"type:varchar(128)"`
	LevelName            string  `json:"level_name" gorm:"type:varchar(128);not null"`
	PreviousPercentage   float64 `json:"previous_percentage"`
	Percentage           float64 `json:"percentage"`
	PreviousDelaySeconds int64   `json:"previous_delay_seconds"`
	DelaySeconds         int64   `json:"delay_seconds"`
	PolicyVersion        int64   `json:"-"`
	WalletLotID          int64   `json:"wallet_lot_id,omitempty"`
}

type UserAnnualLevelProgress struct {
	LevelsEnabled                  bool     `json:"levels_enabled"`
	ContributionRuleVersion        int      `json:"contribution_rule_version"`
	OwnPurchaseQuota               int      `json:"own_purchase_quota"`
	OwnOnlinePurchaseQuota         int      `json:"own_online_purchase_quota"`
	OwnRedemptionPurchaseQuota     int      `json:"own_redemption_purchase_quota"`
	DirectInviteePurchaseQuota     int      `json:"direct_invitee_purchase_quota"`
	DirectInviteeContributionQuota float64  `json:"direct_invitee_contribution_quota"`
	EffectivePurchaseQuota         float64  `json:"effective_purchase_quota"`
	NextLevelRemainingQuota        *float64 `json:"next_level_remaining_quota"`
	NextLevelQuota                 *int     `json:"next_level_quota"`
	NextLevelName                  string   `json:"next_level_name,omitempty"`
	RetainedUntilReview            bool     `json:"retained_until_review"`
	NextReviewAt                   int64    `json:"next_review_at"`
	HistorySince                   int64    `json:"history_since"`
}

type annualLevelPolicyPayload struct {
	UserCreditConfig
	ContributionReceiptCutoff *annualLevelWeightedCutoff `json:"contribution_receipt_cutoff,omitempty"`
}

func annualLevelPolicyFromRevision(revision UserLevelPolicyRevision) (UserCreditConfig, error) {
	config, err := userCreditConfigFromStoredJSON(revision.ConfigJSON)
	if err != nil {
		return config, err
	}
	if config.ContributionRuleVersion == annualLevelWeightedRule {
		var policy struct {
			ContributionReceiptCutoff *annualLevelWeightedCutoff `json:"contribution_receipt_cutoff"`
		}
		if err := common.UnmarshalJsonStr(revision.ConfigJSON, &policy); err != nil {
			return config, err
		}
		if policy.ContributionReceiptCutoff == nil {
			return config, errors.New("annual level contribution cutoff is missing")
		}
		config.contributionReceiptCutoff = policy.ContributionReceiptCutoff
	}
	config.Version = revision.Version
	return config, nil
}

func captureAnnualLevelWeightedCutoff(tx *gorm.DB, at int64) (*annualLevelWeightedCutoff, error) {
	cutoff := &annualLevelWeightedCutoff{EffectiveAt: at}
	if err := tx.Model(&PaymentReceipt{}).Select("COALESCE(MAX(id), 0)").Scan(&cutoff.LastReceiptID).Error; err != nil {
		return nil, err
	}
	return cutoff, nil
}

func InitAnnualUserLevels() error {
	if common.IsMasterNode {
		epoch := UserAnnualLevelEpoch{ID: 1}
		if err := DB.Clauses(clause.OnConflict{Columns: []clause.Column{{Name: "id"}}, DoNothing: true}).Create(&epoch).Error; err != nil {
			return err
		}
		return initializeAnnualRedemptionContributions(common.GetTimestamp())
	}
	if _, err := readAnnualLevelEpoch(DB); err != nil {
		return err
	}
	var rollout UserLevelRedemptionRollout
	if err := DB.Take(&rollout, 1).Error; err != nil {
		return err
	}
	if !rollout.Complete {
		return errors.New("annual redemption contribution rollout is incomplete")
	}
	return nil
}

func readAnnualLevelEpoch(tx *gorm.DB) (UserAnnualLevelEpoch, error) {
	var epoch UserAnnualLevelEpoch
	err := tx.Take(&epoch, 1).Error
	return epoch, err
}

// Read committed gives writers a current view of facts after acquiring the
// publication lock, even when MySQL's default isolation is repeatable read.
func annualLevelWriteOptions() *sql.TxOptions {
	if common.UsingMainDatabase(common.DatabaseTypeSQLite) {
		return nil
	}
	return &sql.TxOptions{Isolation: sql.LevelReadCommitted}
}

// The caller holds the publication lock or uses a consistent read-only snapshot.
func captureAnnualLevelActivation(tx *gorm.DB, at int64) (UserAnnualLevelEpoch, error) {
	epoch := UserAnnualLevelEpoch{ID: 1, StartedAt: at}
	for _, source := range []struct {
		query *gorm.DB
		last  *int64
	}{
		{tx.Model(&UserCreditPurchase{}), &epoch.LastPurchaseID},
		{tx.Model(&PaymentReceipt{}), &epoch.LastReceiptID},
		{tx.Model(&UserReferralEntry{}).Where("kind = ?", userReferralPurchaseRefund), &epoch.LastRefundID},
	} {
		if err := source.query.Select("COALESCE(MAX(id), 0)").Scan(source.last).Error; err != nil {
			return UserAnnualLevelEpoch{}, err
		}
	}
	return epoch, nil
}

func annualLevelActivationCutoff(epoch UserAnnualLevelEpoch) *annualLevelWeightedCutoff {
	return &annualLevelWeightedCutoff{EffectiveAt: epoch.StartedAt, LastReceiptID: epoch.LastReceiptID, LastPurchaseID: &epoch.LastPurchaseID}
}

// Policy publishers hold the epoch lock. Version breaks ties between policies
// published in the same second, including seconds repeated by clock skew.
func saveUserLevelPolicyRevisionWithTx(tx *gorm.DB, version, at int64, config UserCreditConfig) error {
	var previous UserLevelPolicyRevision
	err := lockForUpdate(tx).Order("version DESC").Take(&previous).Error
	if err == nil {
		if version != previous.Version+1 {
			return ErrUserCreditConfigConflict
		}
		at = max(at, previous.EffectiveAt)
	} else if !errors.Is(err, gorm.ErrRecordNotFound) {
		return err
	}
	config.Version = version
	var cutoff *annualLevelWeightedCutoff
	if config.ContributionRuleVersion == annualLevelWeightedRule {
		if previous.ConfigJSON != "" {
			oldConfig, err := annualLevelPolicyFromRevision(previous)
			if err != nil {
				return err
			}
			cutoff = oldConfig.contributionReceiptCutoff
		}
		if cutoff == nil {
			cutoff = config.contributionReceiptCutoff
		}
		if cutoff == nil {
			cutoff, err = captureAnnualLevelWeightedCutoff(tx, at)
			if err != nil {
				return err
			}
		}
	}
	payload, err := common.Marshal(annualLevelPolicyPayload{UserCreditConfig: config, ContributionReceiptCutoff: cutoff})
	if err != nil {
		return err
	}
	return tx.Create(&UserLevelPolicyRevision{Version: version, EffectiveAt: at, ConfigJSON: string(payload)}).Error
}

func lockAnnualLevelPolicyWithTx(tx *gorm.DB) error {
	_, err := readAnnualLevelEpoch(lockForUpdate(tx))
	return err
}

func legacyAnnualLevelFloor(previous, next UserCreditConfig, profile UserCreditProfile) string {
	if !previous.Enabled || len(previous.Levels) == 0 {
		return ""
	}
	profile.LevelOverride = ""
	level := creditSnapshot(previous, User{}, profile, UserRiskState{}).EffectiveLevel.ID
	if level == previous.Levels[0].ID || annualLevelIndex(next, level) <= 0 {
		return ""
	}
	return level
}

// Only existing above-base automatic levels that survive publication need a row.
// Legacy purchase writers and configuration saves are serialized by the epoch lock.
func recordAnnualLevelRetentionWithTx(tx *gorm.DB, previous, next UserCreditConfig) error {
	if !previous.Enabled || len(previous.Levels) < 2 || len(next.Levels) < 2 {
		return nil
	}
	var profiles []UserCreditProfile
	return tx.Select("user_id", "invited_purchasers", "referral_purchase_quota").
		FindInBatches(&profiles, userOperationBatchSize, func(batch *gorm.DB, _ int) error {
			rows := make([]UserAnnualLevelRetention, 0, len(profiles))
			for _, profile := range profiles {
				if id := legacyAnnualLevelFloor(previous, next, profile); id != "" {
					rows = append(rows, UserAnnualLevelRetention{UserID: profile.UserID, LevelID: id})
				}
			}
			if len(rows) == 0 {
				return nil
			}
			return batch.Create(&rows).Error
		}).Error
}

func annualLevelYear(at int64) int {
	return time.Unix(at, 0).In(annualLevelZone).Year()
}

func annualLevelBoundary(year int) int64 {
	return time.Date(year, time.January, 1, 0, 0, 0, 0, annualLevelZone).Unix()
}

func annualLevelIndex(config UserCreditConfig, levelID string) int {
	return slices.IndexFunc(config.Levels, func(level UserCreditLevel) bool { return level.ID == levelID })
}

func annualLevelCandidate(config UserCreditConfig, halfQuota int64) int {
	index := 0
	for i, level := range config.Levels {
		// Retain the earliest of equal legacy quota thresholds.
		if i > 0 && level.MinReferralPurchaseQuota > config.Levels[i-1].MinReferralPurchaseQuota && halfQuota >= 2*int64(level.MinReferralPurchaseQuota) {
			index = i
		}
	}
	return index
}

func annualEffectiveLevel(config UserCreditConfig, state UserAnnualLevelState, override string) UserCreditLevel {
	if !config.Enabled {
		return config.Levels[0]
	}
	if i := annualLevelIndex(config, override); i >= 0 {
		return config.Levels[i]
	}
	return config.Levels[max(0, annualLevelIndex(config, state.AutomaticLevelID))]
}

func annualLevelRankingEqual(a, b UserCreditConfig) bool {
	return a.ContributionRuleVersion == b.ContributionRuleVersion && a.Enabled == b.Enabled && slices.EqualFunc(a.Levels, b.Levels, func(a, b UserCreditLevel) bool {
		return a.ID == b.ID && a.MinReferralPurchaseQuota == b.MinReferralPurchaseQuota
	})
}

func annualLevelPolicyEqual(a, b UserCreditConfig) bool {
	return a.ContributionRuleVersion == b.ContributionRuleVersion && a.Enabled == b.Enabled && slices.EqualFunc(a.Levels, b.Levels, func(a, b UserCreditLevel) bool {
		a.MinInvitedPurchasers, b.MinInvitedPurchasers = 0, 0
		return a == b
	})
}

func annualLevelRecalculate(config UserCreditConfig, state *UserAnnualLevelState, halfQuota int64, reset bool) {
	candidate := annualLevelCandidate(config, halfQuota)
	if !reset && config.ContributionRuleVersion == annualLevelWeightedRule {
		// Weighted policy publications and in-year credits can promote. A
		// level that remains in the policy can drop at the January 1 review.
		candidate = max(candidate, annualLevelIndex(config, state.AutomaticLevelID))
	}
	state.AutomaticLevelID = config.Levels[candidate].ID
}

func annualLevelRetained(config UserCreditConfig, state UserAnnualLevelState, halfQuota int64) bool {
	return config.Enabled && config.ContributionRuleVersion == annualLevelWeightedRule &&
		state.LevelID == state.AutomaticLevelID && annualLevelIndex(config, state.LevelID) > annualLevelCandidate(config, halfQuota)
}

func saveAnnualLevelHistoryWithTx(tx *gorm.DB, state *UserAnnualLevelState, level UserCreditLevel, at int64, reason, key string, lotID int64) error {
	changed := state.LevelID != level.ID || state.LevelName != level.Name || state.Percentage != level.ReferralPercentage || state.DelaySeconds != level.ReferralDelaySeconds
	if !state.readOnly && (changed || reason != "purchase") {
		row := UserLevelHistory{UserID: state.UserID, BusinessKey: key, EffectiveAt: at, Reason: reason,
			PreviousLevelID: state.LevelID, PreviousLevelName: state.LevelName, PreviousPercentage: state.Percentage, PreviousDelaySeconds: state.DelaySeconds,
			LevelID: level.ID, LevelName: level.Name, Percentage: level.ReferralPercentage, DelaySeconds: level.ReferralDelaySeconds,
			PolicyVersion: state.PolicyVersion, WalletLotID: lotID}
		if err := tx.Clauses(clause.OnConflict{Columns: []clause.Column{{Name: "user_id"}, {Name: "business_key"}}, DoNothing: true}).Create(&row).Error; err != nil {
			return err
		}
	}
	state.LevelID, state.LevelName, state.Percentage, state.DelaySeconds = level.ID, level.Name, level.ReferralPercentage, level.ReferralDelaySeconds
	return nil
}

// A lazy initial assessment uses the publication facts even when live activity
// has already created ledger entries in the same second.
func initializeAnnualLevelWithTx(tx *gorm.DB, state *UserAnnualLevelState, config UserCreditConfig, epoch UserAnnualLevelEpoch, startedAt int64, override string) error {
	cutoff := config.contributionReceiptCutoff
	weighted := config.ContributionRuleVersion == annualLevelWeightedRule
	// Legacy epochs and their later weighted revisions have a receipt-only cutoff.
	weightedPublication := cutoff != nil && cutoff.LastPurchaseID != nil && cutoff.EffectiveAt == epoch.StartedAt
	seed, err := readAnnualLevelSeed(tx, state.UserID, epoch, weightedPublication)
	if err != nil {
		return err
	}
	if state.readOnly {
		state.unseeded = seed
	} else if err := seedAnnualLevelContributionsWithTx(tx, seed); err != nil {
		return err
	}
	var amounts annualLevelAmounts
	if startedAt == epoch.StartedAt && (weightedPublication || !weighted) {
		amounts, err = seed.initialAmounts(tx, state.UserID, startedAt, weighted)
	} else {
		amounts, err = annualLevelAmountsInWindow(tx, state.UserID, startedAt, false, state.readOnly, state.unseeded, weighted, cutoff, false, true)
	}
	if err != nil {
		return err
	}
	if weightedPublication && startedAt == epoch.StartedAt {
		var retention UserAnnualLevelRetention
		err := tx.Take(&retention, "user_id = ?", state.UserID).Error
		if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
			return err
		}
		state.AutomaticLevelID = retention.LevelID
	}
	annualLevelRecalculate(config, state, amounts.halfQuota(weighted), false)
	return saveAnnualLevelHistoryWithTx(tx, state, annualEffectiveLevel(config, *state, override), startedAt, "initial", "initial", 0)
}

// Callers hold the inviter sequence and then the annual policy publication lock.
func advanceAnnualLevelWithTx(tx *gorm.DB, userID int, at int64, override string) (UserAnnualLevelState, UserCreditConfig, error) {
	return replayAnnualLevelWithTx(tx, userID, at, override, false)
}

// evaluateAnnualLevelWithTx projects the same state as the write path without
// initializing a profile, claiming the inviter sequence or writing history.
func evaluateAnnualLevelWithTx(tx *gorm.DB, userID int, at int64, override string) (UserAnnualLevelState, UserCreditConfig, error) {
	return replayAnnualLevelWithTx(tx, userID, at, override, true)
}

func replayAnnualLevelWithTx(tx *gorm.DB, userID int, at int64, override string, readOnly bool) (UserAnnualLevelState, UserCreditConfig, error) {
	var state UserAnnualLevelState
	var config UserCreditConfig
	read := tx
	if !readOnly {
		read = lockForUpdate(tx).Session(&gorm.Session{})
	}
	epoch, err := readAnnualLevelEpoch(read)
	if err != nil {
		return state, config, err
	}
	if epoch.StartedAt == 0 {
		return state, config, errors.New("annual level policy is not published")
	}
	err = read.First(&state, "user_id = ?", userID).Error
	initial := errors.Is(err, gorm.ErrRecordNotFound)
	if err != nil && !initial {
		return state, config, err
	}
	state.readOnly, state.historySince = readOnly, epoch.StartedAt
	var revisions []UserLevelPolicyRevision
	query := read.Order("version")
	if !initial {
		query = query.Where("version >= ?", state.PolicyVersion)
	}
	if err := query.Find(&revisions).Error; err != nil {
		return state, config, err
	}
	if len(revisions) == 0 || (!initial && revisions[0].Version != state.PolicyVersion) {
		return state, config, errors.New("annual level policy history is missing")
	}
	at = max(at, state.EvaluatedAt, revisions[len(revisions)-1].EffectiveAt)
	var startedAt int64
	if initial {
		var user User
		if err := tx.Unscoped().Select("created_at").Take(&user, userID).Error; err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
			return state, config, err
		}
		startedAt = max(epoch.StartedAt, user.CreatedAt)
		at = max(at, startedAt)
		state.UserID, state.Year = userID, annualLevelYear(startedAt)
		// A user who registered after activation starts under the policy in
		// place at registration, with no records for prior years or policies.
		start := 0
		for i := 1; i < len(revisions) && revisions[i].EffectiveAt < startedAt; i++ {
			start = i
		}
		revisions = revisions[start:]
	}
	apply := func(when int64, reason, key string, recalculate, boundary bool) error {
		if recalculate {
			weighted := config.ContributionRuleVersion == annualLevelWeightedRule
			amounts, err := annualLevelAmountsInWindow(tx, userID, when, boundary, readOnly, state.unseeded, weighted, config.contributionReceiptCutoff, false, reason == "policy_change")
			if err != nil {
				return err
			}
			previous := state.AutomaticLevelID
			annualLevelRecalculate(config, &state, amounts.halfQuota(weighted), reason == "annual_review")
			if reason == annualLevelRedemptionBackfill && previous == state.AutomaticLevelID {
				return nil
			}
		}
		return saveAnnualLevelHistoryWithTx(tx, &state, annualEffectiveLevel(config, state, override), when, reason, key, 0)
	}
	// The import is one annual event. Keeping it in replay lets a lazy or
	// restarted assessment retain the resulting level through its next review.
	var backfillAt int64
	if err := read.Model(&UserLevelRedemptionContribution{}).Select("effective_at").
		Where("(buyer_id = ? OR inviter_id = ?) AND backfilled = ? AND before_publication = ? AND effective_at BETWEEN ? AND ? AND expires_at > effective_at",
			userID, userID, true, false, max(state.EvaluatedAt, startedAt), at).
		Limit(1).Scan(&backfillAt).Error; err != nil {
		return state, config, err
	}
	applyBackfill := func() error {
		when := backfillAt
		backfillAt = 0
		if config.ContributionRuleVersion != annualLevelWeightedRule {
			return nil
		}
		return apply(when, annualLevelRedemptionBackfill, annualLevelRedemptionBackfill, true, false)
	}
	advanceThrough := func(through int64, includeBackfillAtBoundary bool) error {
		for annualLevelBoundary(state.Year+1) <= through {
			boundary := annualLevelBoundary(state.Year + 1)
			if backfillAt > 0 && backfillAt < boundary {
				if err := applyBackfill(); err != nil {
					return err
				}
			}
			state.Year++
			if err := apply(boundary, "annual_review", fmt.Sprintf("year:%d", state.Year), true, true); err != nil {
				return err
			}
		}
		if backfillAt > 0 && (backfillAt < through || (includeBackfillAtBoundary && backfillAt == through)) {
			return applyBackfill()
		}
		return nil
	}
	for i, revision := range revisions {
		if i > 0 {
			if err := advanceThrough(revision.EffectiveAt, false); err != nil {
				return state, config, err
			}
		}
		previous := config
		config, err = annualLevelPolicyFromRevision(revision)
		if err != nil {
			return state, config, err
		}
		state.PolicyVersion = revision.Version
		if i == 0 && initial {
			if err := initializeAnnualLevelWithTx(tx, &state, config, epoch, startedAt, override); err != nil {
				return state, config, err
			}
		} else if i > 0 && !annualLevelPolicyEqual(previous, config) {
			if err := apply(revision.EffectiveAt, "policy_change", fmt.Sprintf("policy:%d", revision.Version), !annualLevelRankingEqual(previous, config), false); err != nil {
				return state, config, err
			}
		}
	}
	if err := advanceThrough(at, true); err != nil {
		return state, config, err
	}
	state.EvaluatedAt = at
	if readOnly {
		return state, config, nil
	}
	return state, config, tx.Save(&state).Error
}

func annualLevelProgressWithTx(tx *gorm.DB, userID int, at int64, config UserCreditConfig, state UserAnnualLevelState) (UserAnnualLevelProgress, error) {
	weighted := config.ContributionRuleVersion == annualLevelWeightedRule
	amounts, err := annualLevelWindowAmounts(tx, userID, max(at, state.EvaluatedAt), false, state.readOnly, state.unseeded, weighted, config.contributionReceiptCutoff)
	if err != nil {
		return UserAnnualLevelProgress{}, err
	}
	halfQuota := amounts.halfQuota(weighted)
	directQuota := float64(amounts.Direct)
	if weighted {
		directQuota /= 2
	}
	progress := UserAnnualLevelProgress{
		LevelsEnabled: config.Enabled, ContributionRuleVersion: config.ContributionRuleVersion, OwnPurchaseQuota: amounts.own(),
		OwnOnlinePurchaseQuota: amounts.OwnOnline, OwnRedemptionPurchaseQuota: amounts.OwnRedemption,
		DirectInviteePurchaseQuota: min(amounts.Direct, common.MaxWalletQuota), DirectInviteeContributionQuota: directQuota,
		EffectivePurchaseQuota: float64(halfQuota) / 2, RetainedUntilReview: annualLevelRetained(config, state, halfQuota),
		NextReviewAt: annualLevelBoundary(state.Year + 1), HistorySince: state.historySince,
	}
	if config.Enabled {
		for i := max(0, annualLevelIndex(config, state.LevelID)) + 1; i < len(config.Levels); i++ {
			threshold := config.Levels[i].MinReferralPurchaseQuota
			if threshold > config.Levels[i-1].MinReferralPurchaseQuota {
				remaining := float64(max(0, 2*int64(threshold)-halfQuota)) / 2
				progress.NextLevelRemainingQuota = &remaining
				progress.NextLevelQuota = &threshold
				progress.NextLevelName = config.Levels[i].Name
				break
			}
		}
	}
	return progress, nil
}

func updateAnnualLevelAfterContributionWithTx(tx *gorm.DB, state *UserAnnualLevelState, config UserCreditConfig, override string, at int64, topUpID int, lotID int64) error {
	return updateAnnualLevelAfterPurchaseWithTx(tx, state, config, override, at, "purchase", fmt.Sprintf("topup:%d", topUpID), lotID)
}

func updateAnnualLevelAfterPurchaseWithTx(tx *gorm.DB, state *UserAnnualLevelState, config UserCreditConfig, override string, at int64, reason, key string, lotID int64) error {
	at = max(at, state.EvaluatedAt)
	weighted := config.ContributionRuleVersion == annualLevelWeightedRule
	amounts, err := annualLevelWindowAmounts(tx, state.UserID, at, false, false, nil, weighted, config.contributionReceiptCutoff)
	if err != nil {
		return err
	}
	candidate := annualLevelCandidate(config, amounts.halfQuota(weighted))
	if candidate <= annualLevelIndex(config, state.AutomaticLevelID) {
		if at > state.EvaluatedAt {
			state.EvaluatedAt = at
			return tx.Model(state).Update("evaluated_at", at).Error
		}
		return nil
	}
	state.EvaluatedAt = at
	state.AutomaticLevelID = config.Levels[candidate].ID
	if err := saveAnnualLevelHistoryWithTx(tx, state, annualEffectiveLevel(config, *state, override), at, reason, key, lotID); err != nil {
		return err
	}
	return tx.Save(state).Error
}

// First advance with the previous override, so delayed reviews apply the
// override effective at their assessment time.
func recordAnnualLevelOverrideWithTx(tx *gorm.DB, state *UserAnnualLevelState, config UserCreditConfig, override string, at int64) error {
	state.OverrideSequence++
	if err := saveAnnualLevelHistoryWithTx(tx, state, annualEffectiveLevel(config, *state, override), max(at, state.EvaluatedAt), "admin_override", fmt.Sprintf("override:%d", state.OverrideSequence), 0); err != nil {
		return err
	}
	return tx.Save(state).Error
}

func annualLevelOverrideWithTx(tx *gorm.DB, userID int) (string, error) {
	var profile UserCreditProfile
	err := lockForUpdate(tx).Select("level_override").Where("user_id = ?", userID).Take(&profile).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return "", nil
	}
	return profile.LevelOverride, err
}

func advanceAnnualLevelBeforeCorrectionWithTx(tx *gorm.DB, userID int, now int64) error {
	epoch, err := readAnnualLevelEpoch(lockForUpdate(tx))
	if err != nil || epoch.StartedAt == 0 {
		return err
	}
	override, err := annualLevelOverrideWithTx(tx, userID)
	if err != nil {
		return err
	}
	_, _, err = advanceAnnualLevelWithTx(tx, userID, now, override)
	return err
}

func ListUserLevelHistory(userID, offset, size int) ([]UserLevelHistory, int64, int64, error) {
	rows := []UserLevelHistory{}
	var total int64
	if userID <= 0 || offset < 0 || size < 1 || size > 100 {
		return nil, 0, 0, common.NewMessage("Invalid parameters")
	}
	epoch, err := readAnnualLevelEpoch(DB)
	if err != nil || epoch.StartedAt == 0 {
		return rows, 0, 0, err
	}
	err = DB.Transaction(func(tx *gorm.DB) error {
		if err := lockUserReferralSequence(tx, userID); err != nil {
			return err
		}
		if err := advanceAnnualLevelBeforeCorrectionWithTx(tx, userID, common.GetTimestamp()); err != nil {
			return err
		}
		query := tx.Model(&UserLevelHistory{}).Where("user_id = ?", userID)
		if err := query.Count(&total).Error; err != nil {
			return err
		}
		return query.Order("effective_at DESC, id DESC").Offset(offset).Limit(size).Find(&rows).Error
	}, annualLevelWriteOptions())
	return rows, total, epoch.StartedAt, err
}

func ProcessAnnualUserLevels(now int64) error {
	epoch, err := readAnnualLevelEpoch(DB)
	if err != nil || epoch.StartedAt == 0 {
		return err
	}
	var latest UserLevelPolicyRevision
	if err := DB.Select("version", "effective_at").Order("version DESC").Take(&latest).Error; err != nil {
		return err
	}
	now = max(now, latest.EffectiveAt)
	var ids []int
	cursor := annualLevelWorkerCursor.Load()
	if err := DB.Table("users AS u").Joins("LEFT JOIN user_annual_level_states AS s ON s.user_id = u.id").
		Where("u.id > ? AND (u.created_at IS NULL OR u.created_at <= ?) AND (s.user_id IS NULL OR s.year < ? OR s.policy_version < ?)", cursor, now, annualLevelYear(now), latest.Version).
		Order("u.id").Limit(userOperationBatchSize).Pluck("u.id", &ids).Error; err != nil {
		return err
	}
	var result error
	for _, userID := range ids {
		err := DB.Transaction(func(tx *gorm.DB) error {
			if err := lockUserReferralSequence(tx, userID); err != nil {
				return err
			}
			return advanceAnnualLevelBeforeCorrectionWithTx(tx, userID, now)
		}, annualLevelWriteOptions())
		result = errors.Join(result, err)
	}
	// Advance through the batch even when one user fails, and retry failed
	// users when the sweep wraps around on a later worker tick.
	if len(ids) < userOperationBatchSize {
		annualLevelWorkerCursor.Store(0)
	} else {
		annualLevelWorkerCursor.Store(int64(ids[len(ids)-1]))
	}
	return result
}
