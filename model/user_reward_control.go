package model

import (
	"math"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/QuantumNous/new-api/common"
	"gorm.io/gorm"
)

var (
	ErrUserRewardConflict        error = common.NewMessage("reward changed; reload before applying the action")
	ErrInvalidUserRewardAction   error = common.NewMessage("invalid reward action")
	ErrUserRewardAccountDisabled error = common.NewMessage("reward participant is disabled or unavailable")
	ErrUserRewardRiskBlocked     error = common.NewMessage("Reward participant earnings are paused")
)

type UserRewardAction struct {
	Action  string `json:"action"`
	Version int64  `json:"version"`
	Reason  string `json:"reason"`
}

type UserRewardEvent struct {
	ID           int64  `json:"id" gorm:"primaryKey"`
	RewardID     int64  `json:"reward_id" gorm:"index"`
	ActorID      int    `json:"actor_id"`
	Action       string `json:"action" gorm:"type:varchar(32)"`
	Reason       string `json:"reason" gorm:"type:varchar(200)"`
	BeforeStatus string `json:"before_status" gorm:"type:varchar(16)"`
	AfterStatus  string `json:"after_status" gorm:"type:varchar(16)"`
	CreatedAt    int64  `json:"created_at" gorm:"index"`
}

type userRewardEligibility struct {
	User       User
	WaitReason string
}

// Participant locks serialize manual earnings holds with reward payout.
func userRewardEligibilityWithTx(tx *gorm.DB, reward UserReward, locking bool) (userRewardEligibility, error) {
	ids := []int{reward.UserID}
	if reward.RelatedUserID > 0 && reward.RelatedUserID != reward.UserID {
		ids = append(ids, reward.RelatedUserID)
	}
	slices.Sort(ids)
	query := tx
	if locking {
		query = lockForUpdate(tx)
	}
	var users []User
	if err := query.Where("id IN ?", ids).Order("id").Find(&users).Error; err != nil {
		return userRewardEligibility{}, err
	}
	eligibility := userRewardEligibility{}
	if len(users) != len(ids) {
		eligibility.WaitReason = "account_disabled"
		return eligibility, nil
	}
	var risks []UserRiskState
	query = tx
	if locking {
		query = lockForUpdate(tx)
	}
	if err := query.Where("user_id IN ?", ids).Order("user_id").Find(&risks).Error; err != nil {
		return eligibility, err
	}
	for _, user := range users {
		if user.Id == reward.UserID {
			eligibility.User = user
		}
		if user.Status != common.UserStatusEnabled {
			eligibility.WaitReason = "account_disabled"
		}
		for _, risk := range risks {
			if risk.UserID != user.Id {
				continue
			}
			if risk.Blocked {
				eligibility.WaitReason = "earnings_paused"
			}
		}
	}
	return eligibility, nil
}

// ApplyUserRewardAction changes scheduling only; payment still rechecks every
// eligibility, due-date and wallet guard in payUserReward.
func ApplyUserRewardAction(rewardID int64, actorID int, change UserRewardAction) error {
	if rewardID <= 0 || actorID <= 0 || change.Version < 0 || change.Version >= math.MaxInt64 || strings.TrimSpace(change.Reason) == "" || len(change.Reason) > 200 || !utf8.ValidString(change.Reason) || !slices.Contains([]string{"pause", "resume", "cancel", "retry"}, change.Action) {
		return ErrInvalidUserRewardAction
	}
	now := common.GetTimestamp()
	return DB.Transaction(func(tx *gorm.DB) error {
		if err := lockSQLiteRewardWriter(tx, rewardID); err != nil {
			return err
		}
		var candidate UserReward
		if err := tx.First(&candidate, rewardID).Error; err != nil {
			return err
		}
		eligibility, err := userRewardEligibilityWithTx(tx, candidate, true)
		if err != nil {
			return err
		}
		var reward UserReward
		if err = lockForUpdate(tx).First(&reward, rewardID).Error; err != nil {
			return err
		}
		if reward.Version != change.Version {
			return ErrUserRewardConflict
		}
		if reward.Status != UserRewardPending && reward.Status != UserRewardPaused {
			return ErrInvalidUserRewardAction
		}
		updates := map[string]any{"version": reward.Version + 1}
		switch change.Action {
		case "pause":
			if reward.Status != UserRewardPending {
				return ErrInvalidUserRewardAction
			}
			updates["status"], updates["pause_reason"] = UserRewardPaused, change.Reason
		case "resume", "retry":
			if (change.Action == "resume" && reward.Status != UserRewardPaused) || (change.Action == "retry" && reward.Status != UserRewardPending) {
				return ErrInvalidUserRewardAction
			}
			if eligibility.WaitReason == "earnings_paused" {
				return ErrUserRewardRiskBlocked
			}
			if eligibility.WaitReason == "account_disabled" {
				return ErrUserRewardAccountDisabled
			}
			updates["next_attempt_at"] = now
			if change.Action == "resume" {
				updates["status"], updates["pause_reason"] = UserRewardPending, ""
			}
		case "cancel":
			updates["status"], updates["pause_reason"] = UserRewardCancelled, ""
		}
		result := tx.Model(&UserReward{}).Where("id = ? AND version = ? AND status = ?", rewardID, change.Version, reward.Status).Updates(updates)
		if result.Error != nil {
			return result.Error
		}
		if result.RowsAffected != 1 {
			return ErrUserRewardConflict
		}
		afterStatus := reward.Status
		if status, ok := updates["status"].(string); ok {
			afterStatus = status
		}
		return tx.Create(&UserRewardEvent{RewardID: rewardID, ActorID: actorID, Action: change.Action, Reason: change.Reason, BeforeStatus: reward.Status, AfterStatus: afterStatus, CreatedAt: now}).Error
	})
}

// GetUserRewardWaitReason derives a bounded public diagnostic. LastError stays
// available separately to administrators and is never used as a diagnostic code.
func GetUserRewardWaitReason(reward UserReward, now int64) (string, error) {
	if now <= 0 {
		now = common.GetTimestamp()
	}
	if reward.Status == UserRewardPaid {
		if reward.CacheSyncPending {
			return "cache_sync_pending", nil
		}
		return "", nil
	}
	if reward.Status == UserRewardCancelled {
		return "", nil
	}
	if reward.Status == UserRewardPaused {
		return "manual_review", nil
	}
	var reason string
	err := DB.Transaction(func(tx *gorm.DB) error {
		eligibility, err := userRewardEligibilityWithTx(tx, reward, false)
		if err != nil {
			return err
		}
		reason = eligibility.WaitReason
		if reason != "" {
			return nil
		}
		if reward.DueAt > now {
			reason = "waiting_due"
			return nil
		}
		user := eligibility.User
		if reward.Quota <= 0 || reward.Quota > common.MaxWalletQuota {
			reason = "processing_error"
			return nil
		}
		if (reward.Destination == "wallet" && user.Quota > common.MaxWalletQuota-reward.Quota) || (reward.Destination == "affiliate" && (user.AffQuota > common.MaxWalletQuota-reward.Quota || user.AffHistoryQuota > common.MaxWalletQuota-reward.Quota)) {
			reason = "wallet_limit"
			return nil
		}
		if reward.LastError != "" {
			reason = "processing_error"
		}
		return nil
	})
	return reason, err
}

// Increment only when a real retry is due; worker replays of a stale snapshot
// cannot overwrite an administrative action or another worker's newer version.
func recordUserRewardFailure(reward UserReward, now int64, failure error) error {
	message := []rune(failure.Error())
	if len(message) > 255 {
		message = message[:255]
	}
	backoff := int64(60) << min(max(reward.Attempts, 0), 6)
	return DB.Model(&UserReward{}).Where("id = ? AND status = ? AND version = ?", reward.ID, UserRewardPending, reward.Version).
		Updates(map[string]any{"attempts": gorm.Expr("attempts + 1"), "last_error": string(message), "next_attempt_at": now + min(backoff, int64(3600)), "version": reward.Version + 1}).Error
}

// SQLite needs the writer lock before its first read in a reward mutation.
// Other databases keep participant locks ahead of the reward row lock.
func lockSQLiteRewardWriter(tx *gorm.DB, rewardID int64) error {
	if !common.UsingMainDatabase(common.DatabaseTypeSQLite) {
		return nil
	}
	return tx.Model(&UserReward{}).Where("id = ?", rewardID).UpdateColumn("version", gorm.Expr("version")).Error
}
