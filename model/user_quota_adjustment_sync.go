package model

import (
	"context"
	"errors"
	"fmt"

	"github.com/QuantumNous/new-api/common"
	"gorm.io/gorm"
)

// UserQuotaAdjustmentSync is the durable manual-adjustment ledger and cache
// outbox. Financial fields are written once, in the balance transaction.
// OperationID is independent of generated SQL IDs, which a rollback can reuse.
type UserQuotaAdjustmentSync struct {
	ID               int64  `gorm:"primaryKey"`
	OperationID      string `gorm:"type:varchar(128);not null;uniqueIndex"`
	UserID           int    `gorm:"not null;index"`
	Delta            int64  `gorm:"type:bigint;not null"`
	Before           int    `gorm:"type:bigint;not null"`
	After            int    `gorm:"type:bigint;not null"`
	CreatedAt        int64  `gorm:"not null"`
	CacheSyncPending bool   `gorm:"not null;index:idx_user_quota_adjustment_due,priority:1"`
	LastError        string `gorm:"type:varchar(255);not null"`
	Attempts         int    `gorm:"not null"`
	NextAttemptAt    int64  `gorm:"not null;index:idx_user_quota_adjustment_due,priority:2"`
}

const prepareUserQuotaAdjustmentCacheScript = `
if tonumber(redis.call('HGET', KEYS[1], 'Id') or '0') ~= tonumber(ARGV[1])
  or tonumber(redis.call('HGET', KEYS[1], 'CacheSchema') or '0') ~= tonumber(ARGV[2])
  or redis.call('HEXISTS', KEYS[1], 'Quota') == 0 then
  return 0
end
redis.call('HSETNX', KEYS[1], ARGV[3], 'prepared')
return 1`

const syncUserQuotaAdjustmentCacheScript = `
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

// Prepare before SQL commit; failure rolls the balance and ledger back together.
// Only the hash observed here can receive the delta. A replacement hash already
// hydrates committed SQL, so its missing marker deliberately skips the delta.
func prepareUserQuotaAdjustmentCache(entry UserQuotaAdjustmentSync) error {
	if entry.Delta == 0 || !common.RedisEnabled {
		return nil
	}
	return common.RDB.Eval(context.Background(), prepareUserQuotaAdjustmentCacheScript,
		[]string{getUserCacheKey(entry.UserID)}, entry.UserID, userCacheSchemaVersion, "QuotaAdjustment:"+entry.OperationID).Err()
}

// syncUserQuotaAdjustment never trusts a caller's balance snapshot for replay.
// The committed ledger supplies the delta and a marker sharing the hash lifetime
// makes both an uncertain Redis response and a failed SQL acknowledgement safe.
func syncUserQuotaAdjustment(adjustment *UserQuotaAdjustment) error {
	if adjustment == nil || adjustment.UserID <= 0 || (adjustment.LedgerID <= 0 && adjustment.OperationID == "") {
		return ErrInvalidUserQuotaAdjustment
	}
	query := DB.Where("user_id = ?", adjustment.UserID)
	if adjustment.LedgerID > 0 {
		query = query.Where("id = ?", adjustment.LedgerID)
	} else {
		query = query.Where("operation_id = ?", adjustment.OperationID)
	}
	var entry UserQuotaAdjustmentSync
	if err := query.First(&entry).Error; err != nil {
		return err
	}
	return syncUserQuotaAdjustmentEntry(entry, common.GetTimestamp())
}

func syncUserQuotaAdjustmentEntry(entry UserQuotaAdjustmentSync, now int64) error {
	if !entry.CacheSyncPending {
		return nil
	}
	var syncErr error
	if entry.Delta != 0 && common.RedisEnabled {
		syncErr = common.RDB.Eval(context.Background(), syncUserQuotaAdjustmentCacheScript,
			[]string{getUserCacheKey(entry.UserID)}, entry.UserID, userCacheSchemaVersion, "QuotaAdjustment:"+entry.OperationID, entry.Delta).Err()
	}
	if syncErr == nil {
		syncErr = DB.Model(&UserQuotaAdjustmentSync{}).Where("id = ? AND cache_sync_pending = ?", entry.ID, true).
			Updates(map[string]any{"cache_sync_pending": false, "last_error": "", "next_attempt_at": int64(0)}).Error
	}
	if syncErr == nil {
		return nil
	}
	message := []rune(syncErr.Error())
	if len(message) > 255 {
		message = message[:255]
	}
	retryErr := DB.Model(&UserQuotaAdjustmentSync{}).Where("id = ? AND cache_sync_pending = ?", entry.ID, true).
		Updates(map[string]any{"attempts": gorm.Expr("attempts + 1"), "last_error": string(message), "next_attempt_at": now + 60}).Error
	return errors.Join(syncErr, retryErr)
}

// ProcessUserQuotaAdjustmentSync retries a bounded, due batch after process
// restart as well as ordinary cache failures. Missing schema remains an error.
func ProcessUserQuotaAdjustmentSync(now int64) error {
	if now <= 0 {
		now = common.GetTimestamp()
	}
	var pending []UserQuotaAdjustmentSync
	if err := DB.Where("cache_sync_pending = ? AND next_attempt_at <= ?", true, now).
		Order("next_attempt_at, id").Limit(100).Find(&pending).Error; err != nil {
		return err
	}
	var firstError error
	for _, entry := range pending {
		if err := syncUserQuotaAdjustmentEntry(entry, now); err != nil && firstError == nil {
			firstError = err
		}
	}
	return firstError
}

func userBulkQuotaOperationID(batchID int64, userID int) string {
	return fmt.Sprintf("bulk:%d:user:%d", batchID, userID)
}

// Completed batch reads also recover a finalization interrupted after SQL commit.
func syncUserBulkQuotaItems(batchID int64, items []UserBulkItem) {
	for _, item := range items {
		if !item.Success {
			continue
		}
		if err := syncUserQuotaAdjustment(&UserQuotaAdjustment{UserID: item.UserID, OperationID: userBulkQuotaOperationID(batchID, item.UserID)}); err != nil {
			common.SysError(common.LogText("failed to sync manual quota adjustment for user %d: %s", item.UserID, err))
		}
	}
}
