package model

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync/atomic"

	"github.com/QuantumNous/new-api/common"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

const (
	walletUsageHeld       = "held"
	walletUsageSettled    = "settled"
	walletUsageCancelled  = "cancelled"
	walletUsageReserve    = "reserve"
	walletUsageAdjust     = "adjust"
	walletUsageSyncSettle = "sync_settle"
)

var (
	walletCommissionCutover      atomic.Int64
	walletPolicyIndependent      atomic.Bool
	ErrWalletUsageConflict       = errors.New("wallet usage operation conflicts with its saved state")
	errWalletFundingMismatch     = errors.New("wallet balance does not cover recorded purchase sources")
	errWalletReserveInsufficient = errors.New("insufficient wallet quota for reservation")
)

// WalletCommissionEpoch is the shared start of durable wallet accounting.
// Rows created before automatic initialization also carried legacy policy meaning.
type WalletCommissionEpoch struct {
	ID                int   `gorm:"primaryKey;autoIncrement:false"`
	StartedAt         int64 `gorm:"not null"`
	PolicyIndependent bool  `gorm:"not null;default:false"`
}

func InitWalletCommissionEpoch() error {
	var epoch WalletCommissionEpoch
	err := DB.First(&epoch, 1).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		walletCommissionCutover.Store(0)
		walletPolicyIndependent.Store(false)
		return nil
	}
	if err != nil {
		return err
	}
	if epoch.StartedAt <= 0 || epoch.StartedAt > common.GetTimestamp() {
		return errors.New("invalid wallet commission cutover timestamp")
	}
	walletPolicyIndependent.Store(epoch.PolicyIndependent)
	walletCommissionCutover.Store(epoch.StartedAt)
	return nil
}

// InitWalletAccounting runs before workers or HTTP handlers can change wallets.
// Older binaries must have stopped writing to the shared database before upgrade.
func InitWalletAccounting() error {
	if err := InitWalletCommissionEpoch(); err != nil {
		return err
	}
	if WalletCommissionCutoverAt() > 0 {
		return nil
	}
	if !common.IsMasterNode {
		return errors.New("wallet accounting requires the master node to finish startup")
	}
	row := WalletCommissionEpoch{ID: 1, StartedAt: common.GetTimestamp(), PolicyIndependent: true}
	if err := DB.Clauses(clause.OnConflict{DoNothing: true}).Create(&row).Error; err != nil {
		return err
	}
	return InitWalletCommissionEpoch()
}

func WalletCommissionCutoverAt() int64 { return walletCommissionCutover.Load() }

// Only the original opt-in epoch can classify mode-less historical policies.
func legacyWalletCommissionCutoverAt() int64 {
	if walletPolicyIndependent.Load() {
		return 0
	}
	return WalletCommissionCutoverAt()
}

func legacyWalletCommissionBasis() string {
	if legacyWalletCommissionCutoverAt() > 0 {
		return UserReferralBasisConsumption
	}
	return UserReferralBasisPurchase
}

// WalletPurchaseLot holds the spendable portion of a verified wallet credit.
// Credits used to clear debt have already been spent and are never allocated.
type WalletPurchaseLot struct {
	ID             int64  `gorm:"primaryKey"`
	UserID         int    `gorm:"not null;index:idx_wallet_lot_fifo,priority:1"`
	SourceKey      string `gorm:"type:varchar(128);not null;uniqueIndex"`
	CreditedQuota  int    `gorm:"type:bigint;not null"`
	AvailableQuota int    `gorm:"type:bigint;not null"`
	RefundedQuota  int    `gorm:"type:bigint;not null"`
	CreatedAt      int64  `gorm:"not null;index:idx_wallet_lot_fifo,priority:2"`

	PurchaseQuota           int    `gorm:"type:bigint;not null;default:0"`
	CommissionInviterID     int    `gorm:"not null;default:0;index:idx_wallet_lot_inviter,priority:1"`
	CommissionLevelID       string `gorm:"type:varchar(64)"`
	CommissionPercentage    *float64
	CommissionDelaySeconds  int64
	CommissionPolicyVersion int64

	CommissionCutoverID             int64 `gorm:"not null;default:0;index"`
	CommissionCutoverAvailableQuota int   `gorm:"type:bigint;not null;default:0"`
	// Restored tail principal used to clear debt remains attributable to the
	// cutover for an exact purchase refund, but cannot be spent a second time.
	CommissionCutoverDebtQuota int `gorm:"type:bigint;not null;default:0"`
}

// WalletUsageOperation is saved before a charge can leave the wallet. Quota
// is the absolute reservation/final charge, independent of individual deltas.
type WalletUsageOperation struct {
	ID            int64  `gorm:"primaryKey"`
	OperationKey  string `gorm:"type:varchar(128);not null;uniqueIndex"`
	UserID        int    `gorm:"not null;index"`
	Quota         int    `gorm:"type:bigint;not null"`
	RefundedQuota int    `gorm:"type:bigint;not null"`
	State         string `gorm:"type:varchar(16);not null;index"`
	Version       int64  `gorm:"not null"`
	CreatedAt     int64  `gorm:"not null"`
	FinalizedAt   int64  `gorm:"not null"`

	// Only synchronous requests write these fields. SyncActual is immutable once
	// set. SyncPending remains true until both SQL transitions have committed.
	SyncActual               *int `gorm:"type:bigint"`
	SyncTokenID              int
	SyncTokenCycleGeneration int64 `gorm:"default:0"`
	SyncTokenDelta           int   `gorm:"type:bigint"`
	SyncTokenApplied         bool
	SyncPending              bool `gorm:"index:idx_wallet_usage_sync_pending"`

	// An explicit maintenance release writes its evidence in the balance transaction.
	ReleaseOperator string `gorm:"type:varchar(128)"`
	ReleaseEvidence string `gorm:"type:varchar(512)"`
	ReleaseQuota    int    `gorm:"type:bigint"`
}

// LotID zero represents quota without an eligible funding source, including
// any amount that exceeds the current available wallet balance.
type WalletUsageAllocation struct {
	ID                            int64 `gorm:"primaryKey"`
	OperationID                   int64 `gorm:"not null;index"`
	LotID                         int64 `gorm:"not null;index"`
	Quota                         int   `gorm:"type:bigint;not null"`
	RevokedQuota                  int   `gorm:"type:bigint;not null"`
	CommissionCutoverQuota        int   `gorm:"type:bigint;not null;default:0"`
	CommissionCutoverRevokedQuota int   `gorm:"type:bigint;not null;default:0"`
}

func lockWalletBalanceWithTx(tx *gorm.DB, userID int) (User, error) {
	var user User
	// SQLite has a database-wide writer lock. Acquire it before the snapshot
	// to avoid trying to upgrade a stale read transaction to a writer.
	if common.UsingMainDatabase(common.DatabaseTypeSQLite) {
		if err := tx.Model(&User{}).Where("id = ?", userID).UpdateColumn("quota", gorm.Expr("quota")).Error; err != nil {
			return user, err
		}
	}
	err := lockForUpdate(tx).Select("id", "quota").First(&user, userID).Error
	return user, err
}

func writeWalletBalanceWithTx(tx *gorm.DB, user User, delta int, cacheKey string, now int64) error {
	if delta == 0 {
		return nil
	}
	if delta > common.MaxWalletQuota || delta < -common.MaxWalletQuota || user.Quota > common.MaxWalletQuota || user.Quota < -common.MaxWalletQuota {
		return ErrWalletQuotaLimitExceeded
	}
	after := user.Quota + delta
	if after > common.MaxWalletQuota || after < -common.MaxWalletQuota {
		return ErrWalletQuotaLimitExceeded
	}
	if common.RedisEnabled {
		entry := UserQuotaAdjustmentSync{OperationID: cacheKey, UserID: user.Id, Before: user.Quota, After: after, Delta: int64(delta), CreatedAt: now, CacheSyncPending: true, NextAttemptAt: now}
		if err := tx.Create(&entry).Error; err != nil {
			return err
		}
		if err := prepareUserQuotaAdjustmentCache(entry); err != nil {
			return err
		}
	}
	return tx.Model(&User{}).Where("id = ?", user.Id).UpdateColumn("quota", after).Error
}

func recordWalletPurchaseLotWithTx(tx *gorm.DB, userID int, sourceKey string, spendableQuota int, now int64) error {
	if userID <= 0 || sourceKey == "" || len(sourceKey) > 128 || spendableQuota < 0 || spendableQuota > common.MaxWalletQuota || now <= 0 {
		return ErrWalletUsageConflict
	}
	if spendableQuota == 0 {
		return nil
	}
	lot := WalletPurchaseLot{UserID: userID, SourceKey: sourceKey, CreditedQuota: spendableQuota, AvailableQuota: spendableQuota, CreatedAt: now}
	return tx.Create(&lot).Error
}

// takeWalletQuotaWithTx allocates spendable ineligible quota first, then paid
// lots in credit order. Use operationID zero for a debit that cannot earn.
func takeWalletQuotaWithTx(tx *gorm.DB, user User, operationID int64, amount int) error {
	var lots []WalletPurchaseLot
	if err := lockForUpdate(tx).Where("user_id = ? AND available_quota > 0", user.Id).Order("id").Find(&lots).Error; err != nil {
		return err
	}
	slices.SortStableFunc(lots, func(a, b WalletPurchaseLot) int {
		return cmp.Compare(a.CreatedAt, b.CreatedAt)
	})
	spendable := max(0, user.Quota)
	paid := 0
	for _, lot := range lots {
		if lot.AvailableQuota > spendable-paid || lot.CommissionCutoverAvailableQuota < 0 || lot.CommissionCutoverAvailableQuota > lot.AvailableQuota {
			return errWalletFundingMismatch
		}
		paid += lot.AvailableQuota
	}
	untracked := min(amount, spendable-paid)
	remaining := amount - untracked
	allocations := make([]WalletUsageAllocation, 0, 2)
	if untracked > 0 && operationID != 0 {
		allocations = append(allocations, WalletUsageAllocation{OperationID: operationID, Quota: untracked})
	}
	for _, lot := range lots {
		if remaining == 0 {
			break
		}
		used := min(remaining, lot.AvailableQuota)
		// Tail was already designated for cutover earnings. Spend it first
		// within the lot, before any ordinary principal restored after cutover.
		tailUsed := min(used, lot.CommissionCutoverAvailableQuota)
		if err := tx.Model(&lot).UpdateColumns(map[string]any{
			"available_quota":                    lot.AvailableQuota - used,
			"commission_cutover_available_quota": lot.CommissionCutoverAvailableQuota - tailUsed,
		}).Error; err != nil {
			return err
		}
		// Keep even non-earning paid slices for purchase-refund reconciliation.
		allocations = append(allocations, WalletUsageAllocation{OperationID: operationID, LotID: lot.ID, Quota: used, CommissionCutoverQuota: tailUsed})
		remaining -= used
	}
	if operationID != 0 && remaining > 0 {
		allocations = append(allocations, WalletUsageAllocation{OperationID: operationID, Quota: remaining})
	}
	if len(allocations) == 0 {
		return nil
	}
	return tx.CreateInBatches(&allocations, 100).Error
}

// liveCommissionCutoverQuota is the unrevoked cutover principal in this slice.
func (a WalletUsageAllocation) liveCommissionCutoverQuota() int {
	return a.CommissionCutoverQuota - a.CommissionCutoverRevokedQuota
}

func restoreWalletAllocationWithTx(tx *gorm.DB, user User, operationID int64, amount int) (int, map[int64]int, error) {
	var allocations []WalletUsageAllocation
	if err := lockForUpdate(tx).Where("operation_id = ? AND quota > 0", operationID).Order("id DESC").Find(&allocations).Error; err != nil {
		return 0, nil, err
	}
	var lotIDs []int64
	remaining := amount
	for _, allocation := range allocations {
		if remaining == 0 {
			break
		}
		if allocation.LotID != 0 {
			lotIDs = append(lotIDs, allocation.LotID)
		}
		remaining -= min(remaining, allocation.Quota)
	}
	if remaining > 0 {
		return 0, nil, errWalletFundingMismatch
	}
	// Even a revoked-only undo or one absorbed by debt changes the allocation
	// observed by cutover. Hold its lot lock through the operation transition.
	slices.Sort(lotIDs)
	lotIDs = slices.Compact(lotIDs)
	for batch := range slices.Chunk(lotIDs, 500) {
		var lockedIDs []int64
		if err := lockForUpdate(tx).Model(&WalletPurchaseLot{}).Where("user_id = ? AND id IN ?", user.Id, batch).Order("id").Pluck("id", &lockedIDs).Error; err != nil {
			return 0, nil, err
		}
		if len(lockedIDs) != len(batch) {
			return 0, nil, errWalletFundingMismatch
		}
	}
	remaining, returned := amount, 0
	var returnedByLot map[int64]int
	for _, allocation := range allocations {
		if remaining == 0 {
			break
		}
		undo := min(remaining, allocation.Quota)
		revoked := min(undo, allocation.RevokedQuota)
		tailRevoked := min(revoked, allocation.CommissionCutoverRevokedQuota)
		delta := undo - revoked
		// Undo ordinary allocation first (the last principal spent within
		// this slice). Only its original usage commission can be reversed.
		ordinary := min(delta, allocation.Quota-allocation.RevokedQuota-allocation.liveCommissionCutoverQuota())
		tail := delta - ordinary
		if allocation.LotID != 0 && delta > 0 {
			if ordinary > 0 {
				if returnedByLot == nil {
					returnedByLot = make(map[int64]int)
				}
				returnedByLot[allocation.LotID] += ordinary
			}
			balance := user.Quota + returned
			restored := max(0, balance+delta) - max(0, balance)
			restoredTail := min(restored, tail)
			if restored > 0 || tail > 0 {
				if err := tx.Model(&WalletPurchaseLot{}).Where("id = ?", allocation.LotID).UpdateColumns(map[string]any{
					"available_quota":                    gorm.Expr("available_quota + ?", restored),
					"commission_cutover_available_quota": gorm.Expr("commission_cutover_available_quota + ?", restoredTail),
					"commission_cutover_debt_quota":      gorm.Expr("commission_cutover_debt_quota + ?", tail-restoredTail),
				}).Error; err != nil {
					return 0, nil, err
				}
			}
		}
		if err := tx.Model(&allocation).UpdateColumns(map[string]any{
			"quota":                            allocation.Quota - undo,
			"revoked_quota":                    allocation.RevokedQuota - revoked,
			"commission_cutover_quota":         allocation.CommissionCutoverQuota - tail - tailRevoked,
			"commission_cutover_revoked_quota": allocation.CommissionCutoverRevokedQuota - tailRevoked,
		}).Error; err != nil {
			return 0, nil, err
		}
		returned += delta
		remaining -= undo
	}
	return returned, returnedByLot, nil
}

// walletUsageForUpdate is called after taking the wallet balance lock.
func walletUsageForUpdate(tx *gorm.DB, userID int, operationKey string, now int64, create bool) (WalletUsageOperation, error) {
	var operation WalletUsageOperation
	err := tx.Where("operation_key = ?", operationKey).Take(&operation).Error
	if create && errors.Is(err, gorm.ErrRecordNotFound) {
		operation = WalletUsageOperation{OperationKey: operationKey, UserID: userID, State: walletUsageHeld, CreatedAt: now}
		err = tx.Create(&operation).Error
	}
	if err == nil && operation.UserID != userID {
		err = ErrWalletUsageConflict
	}
	return operation, err
}

func validWalletUsageTarget(userID int, operationKey string, target int) bool {
	return WalletCommissionCutoverAt() > 0 && userID > 0 && target >= 0 && target <= common.MaxWalletQuota &&
		strings.TrimSpace(operationKey) != "" && len(operationKey) <= 128
}

func changeWalletUsage(ctx context.Context, userID int, operationKey string, target int, action string) (bool, error) {
	return changeWalletUsageWithRelease(ctx, userID, operationKey, target, action, nil)
}

func changeWalletUsageWithRelease(ctx context.Context, userID int, operationKey string, target int, action string, release *WalletHoldRelease) (syncPending bool, err error) {
	if !validWalletUsageTarget(userID, operationKey, target) {
		return false, ErrWalletUsageConflict
	}
	syncSettlement := action == walletUsageSyncSettle
	if syncSettlement {
		action = walletUsageSettled
	}
	var cacheKey string
	err = DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var config UserCreditConfig
		if action == walletUsageSettled && target > 0 {
			var err error
			config, err = getUserCreditConfigWithTx(lockForUpdate(tx))
			if err != nil {
				return err
			}
		}
		user, err := lockWalletBalanceWithTx(tx, userID)
		if err != nil {
			return err
		}
		now := common.GetTimestamp()
		operation, err := walletUsageForUpdate(tx, userID, operationKey, now, !syncSettlement && release == nil)
		if err != nil {
			return err
		}
		if release != nil {
			replayed, err := release.checkWithTx(tx, operation)
			if err != nil || replayed {
				return err
			}
			operation.ReleaseOperator, operation.ReleaseEvidence, operation.ReleaseQuota = release.Operator, release.Evidence, operation.Quota
		}
		if syncSettlement {
			if operation.SyncActual == nil || *operation.SyncActual != target {
				return ErrWalletUsageConflict
			}
		} else if operation.SyncActual != nil {
			return ErrWalletUsageConflict
		}
		if operation.State != walletUsageHeld {
			if operation.State == action && operation.Quota == target {
				syncPending = syncSettlement && operation.SyncPending
				if syncPending && target > 0 {
					// Older pending settlements may have committed the wallet
					// before recording usage. Keep their original settlement day.
					var usage UserCreditUsage
					err := tx.Select("id").Where("user_id = ? AND request_id = ?", userID, operationKey).Take(&usage).Error
					if errors.Is(err, gorm.ErrRecordNotFound) {
						return recordSyncWalletUsageWithTx(tx, operation)
					}
					return err
				}
				return nil
			}
			return ErrWalletUsageConflict
		}
		change := target - operation.Quota
		if action == walletUsageReserve && (change < 0 || change > 0 && user.Quota < change) {
			if change < 0 {
				return ErrWalletUsageConflict
			}
			return errWalletReserveInsufficient
		}
		if change == 0 && (action == walletUsageReserve || action == walletUsageAdjust) {
			return nil
		}
		delta := -change
		if change > 0 {
			if err := takeWalletQuotaWithTx(tx, user, operation.ID, change); err != nil {
				return err
			}
		} else if change < 0 {
			delta, _, err = restoreWalletAllocationWithTx(tx, user, operation.ID, -change)
			if err != nil {
				return err
			}
		}
		operation.Quota = target
		operation.Version++
		if action == walletUsageSettled || action == walletUsageCancelled {
			operation.State = action
			operation.FinalizedAt = now
		}
		if syncSettlement {
			// Keep the intent pending until the token and usage facts are durable.
			syncPending = operation.SyncPending
		}
		key := fmt.Sprintf("wallet-operation:%d:%d", operation.ID, operation.Version)
		if err := writeWalletBalanceWithTx(tx, user, delta, key, now); err != nil {
			return err
		}
		if err := tx.Save(&operation).Error; err != nil {
			return err
		}
		if action == walletUsageSettled && target > 0 {
			if err := recordWalletUsageCommissionWithTx(tx, operation, config, now); err != nil {
				return err
			}
			if syncSettlement {
				// Usage and the settlement timestamp commit together, before
				// independently retryable token accounting and cache delivery.
				if err := recordSyncWalletUsageWithTx(tx, operation); err != nil {
					return err
				}
			}
		}
		if delta != 0 && common.RedisEnabled {
			cacheKey = key
		}
		return nil
	})
	if err == nil && cacheKey != "" {
		syncCreditUserQuotaCache(userID, cacheKey, "wallet operation")
	}
	return syncPending, err
}

// ReserveWalletUsage accepts a cumulative reservation target. Replaying the
// same target does not reserve it twice.
func ReserveWalletUsage(userID int, operationKey string, target int) (bool, error) {
	_, err := changeWalletUsage(context.Background(), userID, operationKey, target, walletUsageReserve)
	if errors.Is(err, errWalletReserveInsufficient) {
		return false, nil
	}
	return err == nil, err
}

func AdjustWalletUsageHold(userID int, operationKey string, target int) error {
	_, err := changeWalletUsage(context.Background(), userID, operationKey, target, walletUsageAdjust)
	return err
}

func SettleWalletUsage(userID int, operationKey string, actual int) error {
	_, err := changeWalletUsage(context.Background(), userID, operationKey, actual, walletUsageSettled)
	return err
}

func CancelWalletUsage(userID int, operationKey string) error {
	_, err := changeWalletUsage(context.Background(), userID, operationKey, 0, walletUsageCancelled)
	return err
}

// StageSyncWalletSettlement commits the actual charge before attempting any
// final wallet or token mutations. The same wallet lock serializes cancellation.
func StageSyncWalletSettlement(userID int, operationKey string, actual, tokenID, tokenDelta int) error {
	return StageSyncWalletSettlementContext(context.Background(), userID, operationKey, actual, tokenID, tokenDelta)
}

func StageSyncWalletSettlementContext(ctx context.Context, userID int, operationKey string, actual, tokenID, tokenDelta int, cycleGenerations ...int64) error {
	var cycleGeneration int64
	if len(cycleGenerations) > 0 {
		cycleGeneration = cycleGenerations[0]
	}
	if !validWalletUsageTarget(userID, operationKey, actual) || tokenDelta < -common.MaxWalletQuota || tokenDelta > actual || (tokenDelta != 0 && tokenID <= 0) {
		return ErrWalletUsageConflict
	}
	return DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if _, err := lockWalletBalanceWithTx(tx, userID); err != nil {
			return err
		}
		operation, err := walletUsageForUpdate(tx, userID, operationKey, common.GetTimestamp(), true)
		if err != nil {
			return err
		}
		if operation.SyncActual != nil {
			if *operation.SyncActual == actual && operation.SyncTokenID == tokenID && operation.SyncTokenDelta == tokenDelta && operation.SyncTokenCycleGeneration == cycleGeneration {
				return nil
			}
			return ErrWalletUsageConflict
		}
		if operation.State != walletUsageHeld {
			return ErrWalletUsageConflict
		}
		return tx.Model(&operation).UpdateColumns(map[string]any{
			"sync_actual": actual, "sync_token_id": tokenID, "sync_token_delta": tokenDelta, "sync_token_cycle_generation": cycleGeneration, "sync_token_applied": false, "sync_pending": true,
		}).Error
	})
}

func recordSyncWalletUsageWithTx(tx *gorm.DB, operation WalletUsageOperation) error {
	if operation.FinalizedAt <= 0 {
		return ErrWalletUsageConflict
	}
	var user User
	if err := tx.First(&user, operation.UserID).Error; err != nil {
		return err
	}
	return recordUserCreditUsageWithTx(tx, user, operation.OperationKey, operation.Quota, operation.FinalizedAt)
}

// FinishSyncWalletSettlement commits wallet and usage facts together and
// retries token accounting and cache delivery independently.
func FinishSyncWalletSettlement(ctx context.Context, userID int, operationKey string, actual int) error {
	syncPending, err := changeWalletUsage(ctx, userID, operationKey, actual, walletUsageSyncSettle)
	if err != nil {
		return fmt.Errorf("wallet settlement pending for %s: %w", operationKey, err)
	}
	if !syncPending {
		return nil
	}
	err = DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		// Claim and apply the SQL token delta in one transaction. Keep the
		// operation pending if delivery to an existing cache hash may be needed.
		var operation WalletUsageOperation
		result := tx.Model(&operation).Where("operation_key = ? AND user_id = ? AND state = ? AND sync_pending = ? AND sync_token_applied = ?", operationKey, userID, walletUsageSettled, true, false).
			UpdateColumn("sync_token_applied", true)
		if result.Error != nil || result.RowsAffected == 0 {
			return result.Error
		}
		if err := tx.Where("operation_key = ?", operationKey).Take(&operation).Error; err != nil {
			return err
		}
		if err := adjustTokenQuotaCycleWithTx(tx, userID, operation.SyncTokenID, operation.SyncTokenCycleGeneration, operation.SyncTokenDelta, common.GetTimestamp()); err != nil {
			return err
		}
		token, err := applyTaskTokenDeltaWithTx(tx, userID, operation.SyncTokenID, operation.SyncTokenDelta)
		if err != nil {
			return err
		}
		if !common.RedisEnabled || token.Id == 0 {
			return nil
		}
		return prepareWalletTokenCache(ctx, token, syncWalletTokenCacheMarker(operationKey))
	})
	if err != nil {
		return fmt.Errorf("token quota adjustment pending for wallet operation %s: %w", operationKey, err)
	}
	if err := finishSyncWalletTokenCache(ctx, userID, operationKey); err != nil {
		return fmt.Errorf("token quota cache delivery pending for wallet operation %s: %w", operationKey, err)
	}
	return DB.WithContext(ctx).Model(&WalletUsageOperation{}).
		Where("operation_key = ? AND user_id = ? AND sync_pending = ? AND sync_token_applied = ?", operationKey, userID, true, true).
		UpdateColumn("sync_pending", false).Error
}

// The marker shares the hash lifetime. Retrying a lost Redis response or a
// failed SQL acknowledgment cannot apply the token delta twice.
func finishSyncWalletTokenCache(ctx context.Context, userID int, operationKey string) error {
	var operation WalletUsageOperation
	db := DB.WithContext(ctx)
	err := db.Where("operation_key = ? AND user_id = ? AND sync_pending = ? AND sync_token_applied = ?", operationKey, userID, true, true).Take(&operation).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	var token Token
	if common.RedisEnabled {
		err = db.Select("id", "key").Where("id = ? AND user_id = ?", operation.SyncTokenID, userID).Take(&token).Error
		if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
			return err
		}
	}
	if token.Id > 0 {
		return applyPreparedWalletTokenCache(ctx, token, syncWalletTokenCacheMarker(operationKey), operation.SyncTokenDelta)
	}
	return nil
}

func HasPendingSyncWalletSettlements() (bool, error) {
	var operation WalletUsageOperation
	err := DB.Select("id").Where("sync_pending = ?", true).Take(&operation).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return false, nil
	}
	return err == nil, err
}

// RetrySyncWalletSettlements progresses through the queue even when individual
// operations fail. Failed SQL transitions keep their pending marker for the next run.
func RetrySyncWalletSettlements(ctx context.Context) (finalized, failed int, err error) {
	var afterID int64
	var firstErr error
	for {
		var batch []WalletUsageOperation
		if err := DB.WithContext(ctx).Select("id", "operation_key", "user_id", "sync_actual", "sync_token_applied").
			Where("sync_pending = ? AND id > ?", true, afterID).Order("id").Limit(100).Find(&batch).Error; err != nil {
			return finalized, failed, errors.Join(firstErr, err)
		}
		if len(batch) == 0 {
			return finalized, failed, firstErr
		}
		for _, operation := range batch {
			if err := ctx.Err(); err != nil {
				return finalized, failed, errors.Join(firstErr, err)
			}
			afterID = operation.ID
			var err error
			switch {
			case operation.SyncActual != nil:
				err = FinishSyncWalletSettlement(ctx, operation.UserID, operation.OperationKey, *operation.SyncActual)
			case operation.SyncTokenApplied:
				err = finishTaskWalletTokenCache(ctx, operation.UserID, operation.OperationKey)
			default:
				err = fmt.Errorf("missing actual quota for wallet operation %s", operation.OperationKey)
			}
			if err != nil {
				failed++
				if firstErr == nil {
					firstErr = err
				}
			} else {
				finalized++
			}
		}
	}
}

// changeWalletBalanceWithoutCommission covers non-usage balance changes and
// charges carried over from the pre-cutover funding path.
func changeWalletBalanceWithoutCommission(userID, delta int, requireFunds bool) error {
	if delta == 0 {
		return nil
	}
	if delta < -common.MaxWalletQuota || delta > common.MaxWalletQuota {
		return ErrWalletQuotaLimitExceeded
	}
	key := "wallet-adjustment:" + common.GetUUID()
	err := DB.Transaction(func(tx *gorm.DB) error {
		user, err := lockWalletBalanceWithTx(tx, userID)
		if err != nil {
			return err
		}
		if delta < 0 {
			if requireFunds && user.Quota < -delta {
				return errWalletReserveInsufficient
			}
			if err := takeWalletQuotaWithTx(tx, user, 0, -delta); err != nil {
				return err
			}
		}
		return writeWalletBalanceWithTx(tx, user, delta, key, common.GetTimestamp())
	})
	if err == nil && common.RedisEnabled {
		syncCreditUserQuotaCache(userID, key, "wallet adjustment")
	}
	return err
}
