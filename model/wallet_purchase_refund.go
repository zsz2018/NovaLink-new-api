package model

import (
	"errors"
	"fmt"
	"slices"

	"gorm.io/gorm"
)

// WalletPurchaseRefundAllocation identifies the commission principal revoked by
// a verified purchase refund. A cutover allocation belongs to its original tail
// snapshot even when the principal was spent in a later wallet operation.
type WalletPurchaseRefundAllocation struct {
	OperationID string
	LotID       int64
	Quota       int
	CutoverID   int64
}

// refundWalletPurchaseLotWithTx runs under the buyer's wallet lock. The caller
// verifies the original order, binds the correction to an idempotent receipt
// operation, and applies the returned commission adjustments before commit.
func refundWalletPurchaseLotWithTx(tx *gorm.DB, userID int, sourceKey string, quota int, now int64) ([]WalletPurchaseRefundAllocation, error) {
	if quota <= 0 {
		return nil, ErrWalletUsageConflict
	}
	var lot WalletPurchaseLot
	err := lockForUpdate(tx).Where("user_id = ? AND source_key = ?", userID, sourceKey).Take(&lot).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	tracked := min(quota, lot.CreditedQuota-lot.RefundedQuota)
	if tracked <= 0 {
		return nil, nil
	}
	if lot.CommissionCutoverAvailableQuota < 0 || lot.CommissionCutoverAvailableQuota > lot.AvailableQuota || lot.CommissionCutoverDebtQuota < 0 {
		return nil, errWalletFundingMismatch
	}
	available := min(tracked, lot.AvailableQuota)
	tailAvailable := min(available, lot.CommissionCutoverAvailableQuota)
	tailReversed := tailAvailable
	if available > 0 {
		var user User
		if err := lockForUpdate(tx).Select("id", "quota").First(&user, userID).Error; err != nil {
			return nil, err
		}
		if available > user.Quota {
			return nil, errWalletFundingMismatch
		}
		cacheKey := fmt.Sprintf("wallet-purchase-refund:%d:%d", lot.ID, lot.RefundedQuota+tracked)
		if err := writeWalletBalanceWithTx(tx, user, -available, cacheKey, now); err != nil {
			return nil, err
		}
	}
	remaining := tracked - available
	var affected []WalletPurchaseRefundAllocation
	if remaining > 0 {
		var reserved []WalletUsageAllocation
		if err := lockForUpdate(tx).Where("lot_id = ? AND quota > revoked_quota", lot.ID).Order("id DESC").Find(&reserved).Error; err != nil {
			return nil, err
		}
		ids := make([]int64, 0, len(reserved))
		for _, allocation := range reserved {
			if allocation.OperationID > 0 {
				ids = append(ids, allocation.OperationID)
			}
		}
		operations := make(map[int64]WalletUsageOperation, len(ids))
		for batch := range slices.Chunk(ids, 500) {
			var rows []WalletUsageOperation
			if err := lockForUpdate(tx).Where("user_id = ? AND id IN ?", userID, batch).Find(&rows).Error; err != nil {
				return nil, err
			}
			for _, row := range rows {
				operations[row.ID] = row
			}
		}
		slices.SortStableFunc(reserved, func(a, b WalletUsageAllocation) int {
			aHeld := operations[a.OperationID].State == walletUsageHeld
			bHeld := operations[b.OperationID].State == walletUsageHeld
			if aHeld == bHeld {
				return 0
			}
			if aHeld {
				return -1
			}
			return 1
		})
		for _, slice := range reserved {
			if remaining == 0 {
				break
			}
			revoked := min(remaining, slice.Quota-slice.RevokedQuota)
			tailRevoked := min(revoked, slice.liveCommissionCutoverQuota())
			if err := tx.Model(&slice).UpdateColumns(map[string]any{
				"revoked_quota":                    slice.RevokedQuota + revoked,
				"commission_cutover_revoked_quota": slice.CommissionCutoverRevokedQuota + tailRevoked,
			}).Error; err != nil {
				return nil, err
			}
			operation := operations[slice.OperationID]
			if slice.OperationID != 0 && operation.ID == 0 {
				return nil, errWalletFundingMismatch
			}
			if ordinary := revoked - tailRevoked; ordinary > 0 && operation.State == walletUsageSettled {
				affected = append(affected, WalletPurchaseRefundAllocation{OperationID: operation.OperationKey, LotID: lot.ID, Quota: ordinary})
			}
			tailReversed += tailRevoked
			remaining -= revoked
		}
	}
	// Any remaining refund concerns principal used to pay debt. Only debt
	// paid with designated tail principal earned cutover commission.
	tailDebt := min(remaining, lot.CommissionCutoverDebtQuota)
	tailReversed += tailDebt
	if tailReversed > 0 {
		if lot.CommissionCutoverID <= 0 {
			return nil, errWalletFundingMismatch
		}
		affected = append(affected, WalletPurchaseRefundAllocation{CutoverID: lot.CommissionCutoverID, LotID: lot.ID, Quota: tailReversed})
	}
	return affected, tx.Model(&lot).UpdateColumns(map[string]any{
		"available_quota":                    lot.AvailableQuota - available,
		"refunded_quota":                     lot.RefundedQuota + tracked,
		"commission_cutover_available_quota": lot.CommissionCutoverAvailableQuota - tailAvailable,
		"commission_cutover_debt_quota":      lot.CommissionCutoverDebtQuota - tailDebt,
	}).Error
}
