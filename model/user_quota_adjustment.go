package model

import (
	"errors"

	"github.com/QuantumNous/new-api/common"
	"github.com/shopspring/decimal"
	"gorm.io/gorm"
)

var (
	ErrInvalidUserQuotaAdjustment = errors.New("invalid user quota adjustment")
	ErrUserQuotaPermission        = errors.New("cannot adjust quota for this user role")
)

// UserQuotaAdjustment is the immutable database snapshot of a committed manual
// adjustment. Pending relay deductions in the quota cache are not part of it.
type UserQuotaAdjustment struct {
	UserID      int
	Username    string
	Before      int
	After       int
	LedgerID    int64
	OperationID string
}

func AdjustUserQuota(userID, operatorRole int, mode string, value int) (*UserQuotaAdjustment, error) {
	var adjustment *UserQuotaAdjustment
	err := DB.Transaction(func(tx *gorm.DB) error {
		var err error
		adjustment, err = adjustUserQuotaWithTx(tx, userID, operatorRole, mode, value)
		return err
	})
	if err != nil {
		return nil, err
	}
	// The financial change has committed. Returning a cache error as a failed
	// adjustment could make an administrator submit the same grant again.
	if err := syncUserQuotaAdjustment(adjustment); err != nil {
		common.SysError(common.LogText("failed to sync manual quota adjustment for user %d: %s", adjustment.UserID, err))
	}
	return adjustment, nil
}

// adjustUserQuotaWithTx lets a batch commit its replay result with the balance.
// The caller must synchronize the committed difference only after commit.
func adjustUserQuotaWithTx(tx *gorm.DB, userID, operatorRole int, mode string, value int, operationIDs ...string) (*UserQuotaAdjustment, error) {
	if userID <= 0 || (mode != "add" && mode != "subtract" && mode != "override") {
		return nil, ErrInvalidUserQuotaAdjustment
	}
	if mode != "override" && value <= 0 {
		return nil, ErrInvalidUserQuotaAdjustment
	}
	if value > common.MaxWalletQuota || value < -common.MaxWalletQuota {
		return nil, ErrWalletQuotaLimitExceeded
	}
	var user User
	if err := lockForUpdate(tx).First(&user, userID).Error; err != nil {
		return nil, err
	}
	if operatorRole != common.RoleRootUser && operatorRole <= user.Role {
		return nil, ErrUserQuotaPermission
	}
	if user.Quota > common.MaxWalletQuota || user.Quota < -common.MaxWalletQuota {
		return nil, ErrWalletQuotaLimitExceeded
	}
	quota := decimal.NewFromInt(int64(value))
	switch mode {
	case "add":
		quota = decimal.NewFromInt(int64(user.Quota)).Add(quota)
	case "subtract":
		quota = decimal.NewFromInt(int64(user.Quota)).Sub(quota)
	}
	after, err := common.WalletQuotaFromDecimalStrict(quota)
	if err != nil {
		return nil, ErrWalletQuotaLimitExceeded
	}
	// Initialize from the pre-adjustment balance; initializing from `after`
	// would double count a new gift and misclassify a manual reduction.
	profile, err := userCreditProfileWithTx(tx, user, "", 0)
	if err != nil {
		return nil, err
	}
	delta := int64(after) - int64(user.Quota)
	// All manual increases are non-purchase principal, including debt relief.
	// Decreases remove known non-purchase principal first, never reconstruct
	// purchased principal or alter historical purchase/consumption credit.
	remaining := int64(max(0, min(common.MaxWalletQuota, profile.RewardPrincipalRemaining)))
	profile.RewardPrincipalRemaining = int(max(int64(0), min(int64(common.MaxWalletQuota), remaining+delta)))
	if err := tx.Save(&profile).Error; err != nil {
		return nil, err
	}
	operationID := common.GetUUID()
	if len(operationIDs) > 0 {
		operationID = operationIDs[0]
	}
	if operationID == "" || len(operationID) > 128 || len(operationIDs) > 1 {
		return nil, ErrInvalidUserQuotaAdjustment
	}
	now := common.GetTimestamp()
	entry := UserQuotaAdjustmentSync{OperationID: operationID, UserID: userID, Delta: delta, Before: user.Quota, After: after,
		CreatedAt: now, CacheSyncPending: delta != 0, NextAttemptAt: now}
	if err := tx.Create(&entry).Error; err != nil {
		return nil, err
	}
	if err := prepareUserQuotaAdjustmentCache(entry); err != nil {
		return nil, err
	}
	if WalletCommissionCutoverAt() > 0 && delta < 0 {
		if err := takeWalletQuotaWithTx(tx, user, 0, int(-delta)); err != nil {
			return nil, err
		}
		if delta > 0 {
			rearmWalletQuotaReminderIfRecovered(userID)
		}
	}
	// An unchanged override succeeds on MySQL with changed-row counting too.
	if after != user.Quota {
		result := tx.Model(&User{}).Where("id = ?", userID).Update("quota", after)
		if result.Error != nil {
			return nil, result.Error
		}
		if result.RowsAffected != 1 {
			return nil, gorm.ErrRecordNotFound
		}
	}
	return &UserQuotaAdjustment{UserID: user.Id, Username: user.Username, Before: user.Quota, After: after,
		LedgerID: entry.ID, OperationID: operationID}, nil
}
