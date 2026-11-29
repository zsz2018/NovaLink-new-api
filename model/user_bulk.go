package model

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"slices"
	"time"

	"github.com/QuantumNous/new-api/common"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

const MaxUserBulkTargets = 100

var (
	ErrUserBulkInvalid  = errors.New("Invalid bulk user operation")
	ErrUserBulkConflict = errors.New("Batch key is already used for a different operation")
	ErrUserBulkDenied   = errors.New("You do not have permission to perform this action.")
)

// UserBulkBatch and its immutable items are the durable operation ledger. They
// are committed with the wallet/status changes, including per-target failures.
type UserBulkBatch struct {
	ID                 int64  `gorm:"primaryKey"`
	OperatorID         int    `gorm:"not null;uniqueIndex:idx_user_bulk_operator_key"`
	BatchKey           string `gorm:"type:varchar(64);not null;uniqueIndex:idx_user_bulk_operator_key"`
	RequestHash        string `gorm:"type:char(64);not null"`
	Action             string `gorm:"type:varchar(16);not null"`
	Quota              int    `gorm:"type:bigint;not null"`
	VerificationMethod string `gorm:"type:varchar(16);not null"`
	ProofID            int64  `gorm:"type:bigint;not null"`
	Completed          bool   `gorm:"not null"`
	CreatedAt          time.Time
}

type UserBulkItem struct {
	ID           int64  `json:"-" gorm:"primaryKey"`
	BatchID      int64  `json:"-" gorm:"not null;uniqueIndex:idx_user_bulk_item"`
	UserID       int    `json:"user_id" gorm:"not null;uniqueIndex:idx_user_bulk_item"`
	Username     string `json:"-" gorm:"type:varchar(128)"`
	Success      bool   `json:"success" gorm:"not null"`
	Code         string `json:"code" gorm:"type:varchar(32);not null"`
	Message      string `json:"message" gorm:"type:varchar(255);not null"`
	BeforeQuota  *int   `json:"before_quota,omitempty" gorm:"type:bigint"`
	AfterQuota   *int   `json:"after_quota,omitempty" gorm:"type:bigint"`
	BeforeStatus int    `json:"-"`
	AfterStatus  int    `json:"-"`
}

type UserBulkOperation struct {
	UserIDs []int  `json:"user_ids"`
	Action  string `json:"action"`
	Quota   *int   `json:"quota,omitempty"`
}

func NormalizeUserBulkOperation(operation UserBulkOperation) (UserBulkOperation, error) {
	if len(operation.UserIDs) == 0 || len(operation.UserIDs) > MaxUserBulkTargets {
		return UserBulkOperation{}, ErrUserBulkInvalid
	}
	for _, id := range operation.UserIDs {
		if id <= 0 || int64(id) > common.MaxWalletQuota {
			return UserBulkOperation{}, ErrUserBulkInvalid
		}
	}
	switch operation.Action {
	case "enable", "disable":
		if operation.Quota != nil {
			return UserBulkOperation{}, ErrUserBulkInvalid
		}
	case "add_quota":
		if operation.Quota == nil || *operation.Quota <= 0 || *operation.Quota > common.MaxWalletQuota {
			return UserBulkOperation{}, ErrUserBulkInvalid
		}
	default:
		return UserBulkOperation{}, ErrUserBulkInvalid
	}
	operation.UserIDs = slices.Clone(operation.UserIDs)
	slices.Sort(operation.UserIDs)
	operation.UserIDs = slices.Compact(operation.UserIDs)
	return operation, nil
}

func UserBulkRequestHash(operation UserBulkOperation) (string, error) {
	payload, err := common.Marshal(operation)
	if err != nil {
		return "", err
	}
	hash := sha256.Sum256(payload)
	return hex.EncodeToString(hash[:]), nil
}

// Store a lowercase digest so MySQL's case-insensitive default collation does
// not collapse two distinct client keys. The client key is not an auth secret.
func userBulkBatchKeyHash(key string) string {
	hash := sha256.Sum256([]byte(key))
	return hex.EncodeToString(hash[:])
}

// GetUserBulkResult allows an authenticated retry to retrieve its original
// result without consuming another proof or repeating the financial mutation.
// It also recovers interrupted cache synchronization for completed quota items.
func GetUserBulkResult(operatorID int, batchKey, requestHash string) ([]UserBulkItem, bool, error) {
	var batch UserBulkBatch
	err := DB.Where("operator_id = ? AND batch_key = ?", operatorID, userBulkBatchKeyHash(batchKey)).First(&batch).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	if batch.RequestHash != requestHash {
		return nil, false, ErrUserBulkConflict
	}
	var items []UserBulkItem
	if err := DB.Where("batch_id = ?", batch.ID).Order("user_id").Find(&items).Error; err != nil {
		return nil, false, err
	}
	if batch.Completed && batch.Action == "add_quota" {
		syncUserBulkQuotaItems(batch.ID, items)
	}
	return items, batch.Completed, nil
}

func ExecuteUserBulkOperation(authorization *AuthFlowAuthorization, batchKey, requestHash string, operation UserBulkOperation) ([]UserBulkItem, bool, error) {
	if authorization == nil {
		return nil, false, ErrUserBulkDenied
	}
	batchKey = userBulkBatchKeyHash(batchKey)
	var items []UserBulkItem
	var replayed bool
	var completedBatchID int64
	err := DB.Transaction(func(tx *gorm.DB) error {
		if err := ValidateAuthSessionWithTx(tx, authorization.AuthSessionIdentity); err != nil {
			return err
		}
		var operator User
		if err := tx.First(&operator, authorization.UserID).Error; err != nil {
			return err
		}
		if operator.Role < common.RoleAdminUser {
			return ErrUserBulkDenied
		}
		batch := UserBulkBatch{OperatorID: operator.Id, BatchKey: batchKey, RequestHash: requestHash,
			Action: operation.Action, VerificationMethod: authorization.Method, ProofID: authorization.ProofID}
		if operation.Quota != nil {
			batch.Quota = *operation.Quota
		}
		if err := tx.Clauses(clause.OnConflict{DoNothing: true}).Create(&batch).Error; err != nil {
			return err
		}
		// Read by the unique client identity, independent of each driver's
		// LastInsertId behavior on a duplicate insert.
		batch = UserBulkBatch{}
		if err := lockForUpdate(tx).Where("operator_id = ? AND batch_key = ?", operator.Id, batchKey).First(&batch).Error; err != nil {
			return err
		}
		if batch.RequestHash != requestHash {
			return ErrUserBulkConflict
		}
		completedBatchID = batch.ID
		if batch.Completed {
			replayed = true
			return tx.Where("batch_id = ?", batch.ID).Order("user_id").Find(&items).Error
		}
		for _, id := range operation.UserIDs {
			item := UserBulkItem{BatchID: batch.ID, UserID: id}
			// Savepoints let a target-level database failure roll back its entire
			// change (including auth_version) without losing other target results.
			err := tx.Transaction(func(itemTx *gorm.DB) error {
				var target User
				if err := lockForUpdate(itemTx).First(&target, id).Error; err != nil {
					return err
				}
				if target.Role == common.RoleRootUser || (operator.Role != common.RoleRootUser && operator.Role <= target.Role) {
					return ErrUserBulkDenied
				}
				item.Username = target.Username
				if operation.Action == "add_quota" {
					adjustment, err := adjustUserQuotaWithTx(itemTx, id, operator.Role, "add", *operation.Quota, userBulkQuotaOperationID(batch.ID, id))
					if err != nil {
						return err
					}
					item.BeforeQuota, item.AfterQuota = &adjustment.Before, &adjustment.After
				} else {
					item.BeforeStatus = target.Status
					item.AfterStatus = common.UserStatusEnabled
					if operation.Action == "disable" {
						item.AfterStatus = common.UserStatusDisabled
					}
					// A partial update avoids overwriting concurrently changed user
					// fields and retains the shared auth-version mutation logic.
					update := User{Id: id, Status: item.AfterStatus}
					if err := update.UpdateWithTx(itemTx, false); err != nil {
						return err
					}
				}
				return nil
			})
			switch {
			case err == nil:
				item.Success, item.Code = true, "ok"
			case errors.Is(err, ErrUserBulkDenied), errors.Is(err, ErrUserQuotaPermission):
				item.Code, item.Message = "permission_denied", "No permission to update users of same or higher permission level"
			case errors.Is(err, gorm.ErrRecordNotFound):
				item.Code, item.Message = "target_not_found", "User does not exist"
			case errors.Is(err, ErrWalletQuotaLimitExceeded):
				item.Code, item.Message = "quota_limit_exceeded", "Wallet quota limit exceeded"
			default:
				item.Code, item.Message = "operation_failed", "Failed to update user"
			}
			if !item.Success {
				item.BeforeQuota, item.AfterQuota = nil, nil
				item.BeforeStatus, item.AfterStatus = 0, 0
			}
			if err := tx.Create(&item).Error; err != nil {
				return err
			}
			items = append(items, item)
		}
		return tx.Model(&batch).Update("completed", true).Error
	})
	if err != nil {
		return nil, false, err
	}
	if operation.Action == "add_quota" {
		syncUserBulkQuotaItems(completedBatchID, items)
	} else if !replayed {
		for _, item := range items {
			if item.Success {
				FinalizeUserBulkStatus(item, false)
			}
		}
	}
	return items, replayed, nil
}

// FinalizeUserBulkStatus uses the same cache/session invalidation as ManageUser.
// Repeating this on a committed retry also recovers an interrupted finalization.
func FinalizeUserBulkStatus(item UserBulkItem, replayed bool) {
	if item.BeforeStatus == item.AfterStatus {
		return
	}
	if err := PublishUserAuthCache(item.UserID); err != nil {
		common.SysError(common.LogText("failed to publish bulk user status cache: %s", err.Error()))
	}
	// An enable retry must not revoke sessions created after that enable. The
	// auth-version floor published above rejects sessions from before the change.
	revoke := !replayed
	if replayed && item.AfterStatus == common.UserStatusDisabled {
		current, err := GetUserById(item.UserID, false)
		revoke = err == nil && current.Status == common.UserStatusDisabled
	}
	if revoke {
		if _, err := RevokeAllUserSessions(item.UserID, "user_security_changed"); err != nil {
			common.SysError(common.LogText("failed to revoke bulk user sessions: %s", err.Error()))
		}
	}
	if err := InvalidateUserTokensCache(item.UserID); err != nil {
		common.SysError(common.LogText("failed to invalidate bulk user token cache: %s", err.Error()))
	}
}
