package model

import (
	"errors"
	"fmt"
	"slices"
	"sync/atomic"
	"time"

	"github.com/QuantumNous/new-api/common"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

var annualLevelEpoch atomic.Int64
var annualLevelWorkerCursor atomic.Int64
var annualLevelZone = time.FixedZone("UTC+08:00", 8*3600)

type UserAnnualLevelEpoch struct {
	ID             int   `gorm:"primaryKey;autoIncrement:false"`
	StartedAt      int64 `gorm:"not null"`
	LastPurchaseID int64 `gorm:"not null"`
	LastReceiptID  int64 `gorm:"not null"`
	LastRefundID   int64 `gorm:"not null"`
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
	unseeded *annualLevelSeed
	readOnly bool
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
	EffectivePurchaseQuota  int   `json:"effective_purchase_quota"`
	NextLevelRemainingQuota *int  `json:"next_level_remaining_quota"`
	NextReviewAt            int64 `json:"next_review_at"`
	HistorySince            int64 `json:"history_since"`
}

func annualLevelsStartedAt() int64  { return annualLevelEpoch.Load() }
func AnnualUserLevelsEnabled() bool { return annualLevelsStartedAt() > 0 }

func InitAnnualUserLevels(activate bool) error {
	if activate && !common.IsMasterNode {
		return errors.New("annual user level activation requires the master node")
	}
	if activate {
		if err := DB.Transaction(func(tx *gorm.DB) error {
			epoch := UserAnnualLevelEpoch{ID: 1}
			err := lockForUpdate(tx).First(&epoch, 1).Error
			if err == nil {
				return nil
			}
			if !errors.Is(err, gorm.ErrRecordNotFound) {
				return err
			}
			config, err := getUserCreditConfigWithTx(tx)
			if err != nil {
				return err
			}
			for _, source := range []struct {
				query *gorm.DB
				last  *int64
			}{
				{tx.Model(&UserCreditPurchase{}), &epoch.LastPurchaseID},
				{tx.Model(&PaymentReceipt{}), &epoch.LastReceiptID},
				{tx.Model(&UserReferralEntry{}).Where("kind = ?", userReferralPurchaseRefund), &epoch.LastRefundID},
			} {
				if err := source.query.Select("COALESCE(MAX(id), 0)").Scan(source.last).Error; err != nil {
					return err
				}
			}
			epoch.StartedAt = common.GetTimestamp()
			if err := saveUserLevelPolicyRevisionWithTx(tx, config.Version, epoch.StartedAt, config); err != nil {
				return err
			}
			return tx.Create(&epoch).Error
		}); err != nil {
			return err
		}
	}
	var epoch UserAnnualLevelEpoch
	err := DB.First(&epoch, 1).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		annualLevelEpoch.Store(0)
		annualLevelWorkerCursor.Store(0)
		return nil
	}
	if err != nil {
		return err
	}
	if annualLevelEpoch.Swap(epoch.StartedAt) != epoch.StartedAt {
		annualLevelWorkerCursor.Store(0)
	}
	return nil
}

// Policy publishers hold the epoch lock. Version breaks ties between policies
// published in the same second, including seconds repeated by clock skew.
func saveUserLevelPolicyRevisionWithTx(tx *gorm.DB, version, at int64, config UserCreditConfig) error {
	var previous UserLevelPolicyRevision
	err := lockForUpdate(tx).Select("version", "effective_at").Order("version DESC").Take(&previous).Error
	if err == nil {
		if version != previous.Version+1 {
			return ErrUserCreditConfigConflict
		}
		at = max(at, previous.EffectiveAt)
	} else if !errors.Is(err, gorm.ErrRecordNotFound) {
		return err
	}
	config.Version = version
	payload, err := common.Marshal(config)
	if err != nil {
		return err
	}
	return tx.Create(&UserLevelPolicyRevision{Version: version, EffectiveAt: at, ConfigJSON: string(payload)}).Error
}

func lockAnnualLevelPolicyWithTx(tx *gorm.DB) error {
	var epoch UserAnnualLevelEpoch
	return lockForUpdate(tx).First(&epoch, 1).Error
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

func annualLevelCandidate(config UserCreditConfig, quota int) int {
	index := 0
	for i, level := range config.Levels {
		// Retain the earliest of equal legacy quota thresholds.
		if i > 0 && level.MinReferralPurchaseQuota > config.Levels[i-1].MinReferralPurchaseQuota && quota >= level.MinReferralPurchaseQuota {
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
	return a.Enabled == b.Enabled && slices.EqualFunc(a.Levels, b.Levels, func(a, b UserCreditLevel) bool {
		return a.ID == b.ID && a.MinReferralPurchaseQuota == b.MinReferralPurchaseQuota
	})
}

func annualLevelPolicyEqual(a, b UserCreditConfig) bool {
	return a.Enabled == b.Enabled && slices.EqualFunc(a.Levels, b.Levels, func(a, b UserCreditLevel) bool {
		a.MinInvitedPurchasers, b.MinInvitedPurchasers = 0, 0
		return a == b
	})
}

func annualLevelForProposedPolicy(config, current UserCreditConfig, state UserAnnualLevelState, override string, quota int) UserCreditLevel {
	if !annualLevelRankingEqual(config, current) {
		state.AutomaticLevelID = config.Levels[annualLevelCandidate(config, quota)].ID
	}
	return annualEffectiveLevel(config, state, override)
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
	err := read.First(&state, "user_id = ?", userID).Error
	initial := errors.Is(err, gorm.ErrRecordNotFound)
	if err != nil && !initial {
		return state, config, err
	}
	state.readOnly = readOnly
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
		var epoch UserAnnualLevelEpoch
		if err := read.First(&epoch, 1).Error; err != nil {
			return state, config, err
		}
		var user User
		if err := tx.Unscoped().Select("created_at").Take(&user, userID).Error; err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
			return state, config, err
		}
		startedAt = max(epoch.StartedAt, user.CreatedAt)
		at = max(at, startedAt)
		state.UserID, state.Year = userID, annualLevelYear(startedAt)
		if readOnly {
			state.unseeded, err = readAnnualLevelSeed(tx, userID, epoch)
		} else {
			err = seedAnnualLevelContributionsWithTx(tx, userID, epoch)
		}
		if err != nil {
			return state, config, err
		}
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
			quota, err := annualLevelWindowQuota(tx, userID, when, boundary, readOnly, state.unseeded)
			if err != nil {
				return err
			}
			state.AutomaticLevelID = config.Levels[annualLevelCandidate(config, quota)].ID
		}
		return saveAnnualLevelHistoryWithTx(tx, &state, annualEffectiveLevel(config, state, override), when, reason, key, 0)
	}
	for i, revision := range revisions {
		if i > 0 {
			for annualLevelBoundary(state.Year+1) <= revision.EffectiveAt {
				state.Year++
				if err := apply(annualLevelBoundary(state.Year), "annual_review", fmt.Sprintf("year:%d", state.Year), true, true); err != nil {
					return state, config, err
				}
			}
		}
		previous := config
		config, err = userCreditConfigFromStoredJSON(revision.ConfigJSON)
		if err != nil {
			return state, config, err
		}
		config.Version, state.PolicyVersion = revision.Version, revision.Version
		if i == 0 && initial {
			if err := apply(startedAt, "initial", "initial", true, false); err != nil {
				return state, config, err
			}
		} else if i > 0 && !annualLevelPolicyEqual(previous, config) {
			if err := apply(revision.EffectiveAt, "policy_change", fmt.Sprintf("policy:%d", revision.Version), !annualLevelRankingEqual(previous, config), false); err != nil {
				return state, config, err
			}
		}
	}
	for state.Year < annualLevelYear(at) {
		state.Year++
		if err := apply(annualLevelBoundary(state.Year), "annual_review", fmt.Sprintf("year:%d", state.Year), true, true); err != nil {
			return state, config, err
		}
	}
	state.EvaluatedAt = at
	if readOnly {
		return state, config, nil
	}
	return state, config, tx.Save(&state).Error
}

func annualLevelProgressWithTx(tx *gorm.DB, userID int, at int64, config UserCreditConfig, state UserAnnualLevelState) (UserAnnualLevelProgress, error) {
	quota, err := annualLevelWindowQuota(tx, userID, max(at, state.EvaluatedAt), false, state.readOnly, state.unseeded)
	if err != nil {
		return UserAnnualLevelProgress{}, err
	}
	progress := UserAnnualLevelProgress{EffectivePurchaseQuota: quota, NextReviewAt: annualLevelBoundary(state.Year + 1), HistorySince: annualLevelsStartedAt()}
	if config.Enabled {
		for i := max(0, annualLevelIndex(config, state.LevelID)) + 1; i < len(config.Levels); i++ {
			threshold := config.Levels[i].MinReferralPurchaseQuota
			if threshold > config.Levels[i-1].MinReferralPurchaseQuota {
				remaining := max(0, threshold-quota)
				progress.NextLevelRemainingQuota = &remaining
				break
			}
		}
	}
	return progress, nil
}

func updateAnnualLevelAfterContributionWithTx(tx *gorm.DB, state *UserAnnualLevelState, config UserCreditConfig, override string, at int64, topUpID int, lotID int64) error {
	at = max(at, state.EvaluatedAt)
	quota, err := annualLevelQuotaWithTx(tx, state.UserID, at)
	if err != nil {
		return err
	}
	candidate := annualLevelCandidate(config, quota)
	if candidate <= annualLevelIndex(config, state.AutomaticLevelID) {
		if at > state.EvaluatedAt {
			state.EvaluatedAt = at
			return tx.Model(state).Update("evaluated_at", at).Error
		}
		return nil
	}
	state.EvaluatedAt = at
	state.AutomaticLevelID = config.Levels[candidate].ID
	if err := saveAnnualLevelHistoryWithTx(tx, state, annualEffectiveLevel(config, *state, override), at, "purchase", fmt.Sprintf("topup:%d", topUpID), lotID); err != nil {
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
	if !AnnualUserLevelsEnabled() {
		return nil
	}
	if err := lockAnnualLevelPolicyWithTx(tx); err != nil {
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
	epoch := annualLevelsStartedAt()
	if userID <= 0 || offset < 0 || size < 1 || size > 100 {
		return nil, 0, epoch, common.NewMessage("Invalid parameters")
	}
	if epoch == 0 {
		return rows, 0, 0, nil
	}
	err := DB.Transaction(func(tx *gorm.DB) error {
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
	})
	return rows, total, epoch, err
}

func ProcessAnnualUserLevels(now int64) error {
	if !AnnualUserLevelsEnabled() {
		return nil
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
		})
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
