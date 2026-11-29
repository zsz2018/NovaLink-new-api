package model

import (
	"errors"
	"fmt"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"gorm.io/gorm"
)

// WalletUsageRefund records a correction to an already settled usage charge.
// Cancellation of an unfinished reservation uses the operation state instead.
type WalletUsageRefund struct {
	ID          int64  `gorm:"primaryKey"`
	RefundKey   string `gorm:"type:varchar(128);not null;uniqueIndex"`
	OperationID int64  `gorm:"not null;index"`
	Quota       int    `gorm:"type:bigint;not null"`
	CreatedAt   int64  `gorm:"not null"`
}

// RefundWalletUsage restores the original funding and records a commission
// correction in the same transaction as the wallet update.
func RefundWalletUsage(userID int, operationKey, refundKey string, quota int) error {
	if WalletCommissionCutoverAt() == 0 || userID <= 0 || quota <= 0 || quota > common.MaxWalletQuota || strings.TrimSpace(refundKey) == "" || len(refundKey) > 128 {
		return ErrWalletUsageConflict
	}
	var cacheKey string
	err := DB.Transaction(func(tx *gorm.DB) error {
		user, err := lockWalletBalanceWithTx(tx, userID)
		if err != nil {
			return err
		}
		var operation WalletUsageOperation
		if err := tx.Where("user_id = ? AND operation_key = ?", userID, operationKey).Take(&operation).Error; err != nil {
			return err
		}
		var previous WalletUsageRefund
		err = tx.Where("refund_key = ?", refundKey).Take(&previous).Error
		if err == nil {
			if previous.OperationID == operation.ID && previous.Quota == quota {
				return nil
			}
			return ErrWalletUsageConflict
		}
		if !errors.Is(err, gorm.ErrRecordNotFound) {
			return err
		}
		if operation.State != walletUsageSettled || quota > operation.Quota-operation.RefundedQuota {
			return ErrWalletUsageConflict
		}
		now := common.GetTimestamp()
		returned, ordinaryByLot, err := restoreWalletAllocationWithTx(tx, user, operation.ID, quota)
		if err != nil {
			return err
		}
		refund := WalletUsageRefund{RefundKey: refundKey, OperationID: operation.ID, Quota: quota, CreatedAt: now}
		if err := tx.Create(&refund).Error; err != nil {
			return err
		}
		key := fmt.Sprintf("wallet-usage-refund:%d", refund.ID)
		if err := writeWalletBalanceWithTx(tx, user, returned, key, now); err != nil {
			return err
		}
		if err := tx.Model(&operation).UpdateColumn("refunded_quota", operation.RefundedQuota+quota).Error; err != nil {
			return err
		}
		if err := recordWalletUsageCommissionRefundWithTx(tx, userID, operationKey, ordinaryByLot); err != nil {
			return err
		}
		if returned > 0 && common.RedisEnabled {
			cacheKey = key
		}
		return nil
	})
	if err == nil && cacheKey != "" {
		syncCreditUserQuotaCache(userID, cacheKey, "wallet usage refund")
	}
	return err
}
