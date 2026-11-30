package model

import (
	"context"
	"fmt"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"gorm.io/gorm"
)

// InitWalletHoldMaintenance opens the existing ledger without migrating it or
// creating an accounting epoch. The command never starts HTTP or poll workers.
func InitWalletHoldMaintenance() error {
	db, dialect, err := chooseDB("SQL_DSN", false)
	if err != nil {
		return err
	}
	DB = db
	common.SetMainDatabaseType(dialect)
	return InitWalletCommissionEpoch()
}

// WalletHeldOperation reports durable evidence. A missing association does not
// prove that the request stopped or that it did no billable work.
type WalletHeldOperation struct {
	ID           int64  `json:"id"`
	OperationKey string `json:"operation_key"`
	UserID       int    `json:"user_id"`
	Quota        int    `json:"quota"`
	Version      int64  `json:"version"`
	CreatedAt    int64  `json:"created_at"`
	SyncActual   *int   `json:"sync_actual"`
	SyncPending  bool   `json:"sync_pending"`
	TaskID       int64  `json:"task_row_id"`
	MidjourneyID int    `json:"midjourney_row_id"`
}

func ListHeldWalletOperations(ctx context.Context, afterID int64, limit int) ([]WalletHeldOperation, error) {
	if afterID < 0 || limit < 1 || limit > 100 {
		return nil, ErrWalletUsageConflict
	}
	db := DB.WithContext(ctx)
	rows := make([]WalletHeldOperation, 0, limit)
	if err := db.Model(&WalletUsageOperation{}).Select("id", "operation_key", "user_id", "quota", "version", "created_at", "sync_actual", "sync_pending").
		Where("state = ? AND id > ?", walletUsageHeld, afterID).Order("id").Limit(limit).Scan(&rows).Error; err != nil {
		return nil, err
	}
	for i := range rows {
		row := &rows[i]
		if err := row.loadTaskAssociations(db); err != nil {
			return nil, err
		}
	}
	return rows, nil
}

func (row *WalletHeldOperation) loadTaskAssociations(db *gorm.DB) error {
	// Generic tasks store the key in a JSON column. Match the exact property,
	// never a substring or an inference from a task's timestamps or status.
	var taskKey string
	switch common.MainDatabaseType() {
	case common.DatabaseTypeSQLite:
		taskKey = "json_extract(private_data, '$.wallet_usage_key')"
	case common.DatabaseTypeMySQL:
		taskKey = "JSON_UNQUOTE(JSON_EXTRACT(private_data, '$.wallet_usage_key'))"
	case common.DatabaseTypePostgreSQL:
		taskKey = "private_data ->> 'wallet_usage_key'"
	default:
		return fmt.Errorf("unsupported primary database for wallet hold reconciliation")
	}
	if err := db.Model(&Task{}).Select("id").Where("user_id = ? AND "+taskKey+" = ?", row.UserID, row.OperationKey).
		Order("id").Limit(1).Scan(&row.TaskID).Error; err != nil {
		return err
	}
	return db.Model(&Midjourney{}).Select("id").Where("user_id = ? AND wallet_usage_key = ?", row.UserID, row.OperationKey).
		Order("id").Limit(1).Scan(&row.MidjourneyID).Error
}

// WalletHoldRelease is a DB operator's explicit decision that no wallet charge
// is owed. Before calling this, every gateway writer sharing SQL must be
// stopped. An in-flight upstream request may have no committed task or intent.
type WalletHoldRelease struct {
	ID                      int64
	OperationKey            string
	UserID                  int
	Quota                   int
	Version                 int64
	ConfirmedWritersStopped bool
	Operator                string
	Evidence                string
}

func ReleaseWalletHold(ctx context.Context, release WalletHoldRelease) error {
	release.Operator = strings.TrimSpace(release.Operator)
	release.Evidence = strings.TrimSpace(release.Evidence)
	if !release.ConfirmedWritersStopped || release.ID <= 0 || release.Version < 0 ||
		!validWalletUsageTarget(release.UserID, release.OperationKey, release.Quota) ||
		len(release.Operator) == 0 || len(release.Operator) > 128 || len(release.Evidence) == 0 || len(release.Evidence) > 512 {
		return ErrWalletUsageConflict
	}
	_, err := changeWalletUsageWithRelease(ctx, release.UserID, release.OperationKey, 0, walletUsageCancelled, &release)
	return err
}

func (release WalletHoldRelease) checkWithTx(tx *gorm.DB, operation WalletUsageOperation) (replayed bool, err error) {
	if operation.ID != release.ID || operation.SyncActual != nil || operation.SyncPending || operation.SyncTokenApplied {
		return false, ErrWalletUsageConflict
	}
	if operation.State == walletUsageCancelled && operation.Version-1 == release.Version && operation.ReleaseQuota == release.Quota &&
		operation.ReleaseOperator == release.Operator && operation.ReleaseEvidence == release.Evidence {
		return true, nil
	}
	if operation.State != walletUsageHeld || operation.Version != release.Version || operation.Quota != release.Quota {
		return false, ErrWalletUsageConflict
	}
	row := WalletHeldOperation{UserID: operation.UserID, OperationKey: operation.OperationKey}
	if err := row.loadTaskAssociations(tx); err != nil {
		return false, err
	}
	if row.TaskID != 0 || row.MidjourneyID != 0 {
		return false, ErrWalletUsageConflict
	}
	return false, nil
}
