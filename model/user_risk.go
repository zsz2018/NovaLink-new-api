package model

import (
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// The caller holds the target and root actor locks. Blocked is the retained
// earnings hold; archived scores, reasons and account disable facts stay intact.
func setUserEarningsPausedWithTx(tx *gorm.DB, userID int, paused bool, now int64) error {
	state := UserRiskState{UserID: userID}
	if err := tx.Clauses(clause.OnConflict{DoNothing: true}).Create(&state).Error; err != nil {
		return err
	}
	if err := tx.Model(&UserRiskState{}).Where("user_id = ?", userID).Update("blocked", paused).Error; err != nil {
		return err
	}
	return tx.Model(&UserReward{}).
		Where("status = ? AND (user_id = ? OR related_user_id = ?)", UserRewardPending, userID, userID).
		Updates(map[string]any{"next_attempt_at": now, "version": gorm.Expr("version + 1")}).Error
}
