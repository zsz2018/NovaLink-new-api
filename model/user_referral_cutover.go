package model

import (
	"crypto/hmac"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"math"
	"strconv"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"gorm.io/gorm"
)

var (
	ErrReferralCutoverPreviewStale = common.NewMessage("Commission settlement preview changed or expired; preview again")
	ErrReferralCutoverHeld         = common.NewMessage("Wallet reservations must finish before switching commission mode")
	ErrReferralCutoverPending      = common.NewMessage("Consumption commission remains locked until mode switch settlements are complete")
)

const referralCutoverPreviewTTL = 600

type UserReferralCutover struct {
	ID             int64  `json:"id" gorm:"primaryKey"`
	ConfigVersion  int64  `json:"-" gorm:"not null;uniqueIndex"`
	FromMode       string `json:"from_mode" gorm:"type:varchar(16);not null"`
	ToMode         string `json:"to_mode" gorm:"type:varchar(16);not null"`
	EffectiveAt    int64  `json:"effective_at" gorm:"not null"`
	ScheduledQuota int64  `json:"scheduled_quota" gorm:"not null"`
}

// A cutover snapshot always retains the original calculation. RemainingQuota
// tracks exact purchase corrections, independently of reward materialization.
type UserReferralCutoverLot struct {
	ID                int64   `gorm:"primaryKey"`
	CutoverID         int64   `gorm:"not null;index:idx_referral_cutover_lot_status,priority:1"`
	LotID             int64   `gorm:"not null;uniqueIndex"`
	SourceKey         string  `gorm:"type:varchar(128);not null;uniqueIndex"`
	UserID            int     `gorm:"not null"`
	RelatedUserID     int     `gorm:"not null"`
	Principal         int     `gorm:"type:bigint;not null"`
	Quota             int     `gorm:"type:bigint;not null"`
	Percentage        float64 `gorm:"not null"`
	LevelID           string  `gorm:"type:varchar(64);not null"`
	PolicyVersion     int64   `gorm:"not null"`
	DelaySeconds      int64   `gorm:"not null"`
	DueAt             int64   `gorm:"not null"`
	ReversedPrincipal int     `gorm:"type:bigint;not null"`
	RemainingQuota    int     `gorm:"type:bigint;not null"`
	Completed         bool    `gorm:"not null;index:idx_referral_cutover_lot_status,priority:2;index:idx_referral_cutover_queue,priority:2"`
	Materialized      bool    `gorm:"not null;index:idx_referral_cutover_queue,priority:1"`
}

type ReferralCutoverPreviewItem struct {
	LotID        int64   `json:"lot_id"`
	Principal    int     `json:"principal"`
	Percentage   float64 `json:"percentage"`
	Quota        int     `json:"quota"`
	DelaySeconds int64   `json:"delay_seconds"`
	DueAt        int64   `json:"due_at"`
}

type ReferralCutoverPreview struct {
	FromMode              string                       `json:"from_mode"`
	ToMode                string                       `json:"to_mode"`
	EligibleLotCount      int                          `json:"eligible_lot_count"`
	InviterCount          int                          `json:"inviter_count"`
	ScheduledQuota        int64                        `json:"scheduled_quota"`
	FirstDueAt            int64                        `json:"first_due_at"`
	LastDueAt             int64                        `json:"last_due_at"`
	BlockingHoldCount     int                          `json:"blocking_hold_count"`
	ExcludedCashbackCount int64                        `json:"excluded_cashback_count"`
	Items                 []ReferralCutoverPreviewItem `json:"items"`
	Token                 string                       `json:"token,omitempty"`
}

type ReferralCutoverStatus struct {
	UserReferralCutover
	PendingCount        int64                        `json:"pending_count"`
	PendingQuota        int64                        `json:"pending_quota"`
	NextDueAt           int64                        `json:"next_due_at"`
	OverdueCount        int64                        `json:"overdue_count"`
	BlockedAccountCount int64                        `json:"blocked_account_count"`
	HeldAccountCount    int64                        `json:"held_account_count"`
	RetryCount          int64                        `json:"retry_count"`
	OverdueItems        []ReferralCutoverOverdueItem `json:"overdue_items,omitempty" gorm:"-"`
}

type ReferralCutoverOverdueItem struct {
	LotID  int64  `json:"lot_id"`
	DueAt  int64  `json:"due_at"`
	Quota  int    `json:"quota"`
	Reason string `json:"reason"`
}

func referralCutoverSourceKey(cutoverID, lotID int64) string {
	return fmt.Sprintf("referral:cutover:%d:%d", cutoverID, lotID)
}

func targetsPurchaseCutover(before, proposed UserCreditConfig) bool {
	return EffectiveUserReferralMode(proposed.Referral) == UserReferralBasisPurchase &&
		EffectiveUserReferralMode(before.Referral) != UserReferralBasisPurchase && WalletCommissionCutoverAt() > 0
}

// scanReferralCutover is shared by the consistent read-only preview and the
// configuration transaction. The latter locks lots before reading active holds.
// Wallet writers lock the same rows before changing their principal or holds.
func scanReferralCutover(tx *gorm.DB, before UserCreditConfig, now int64, offset, limit int, cutover *UserReferralCutover) (ReferralCutoverPreview, string, error) {
	preview := ReferralCutoverPreview{FromMode: EffectiveUserReferralMode(before.Referral), ToMode: UserReferralBasisPurchase, Items: []ReferralCutoverPreviewItem{}}
	inviterIDs := make(map[int]struct{})
	heldIDs := make(map[int64]struct{})
	digest := sha256.New()
	const cashback = `(EXISTS (SELECT 1 FROM user_referral_purchase_events AS cashback WHERE cashback.source_key = lot.source_key AND cashback.basis = ?)
		OR EXISTS (SELECT 1 FROM user_referral_rewards AS cashback WHERE cashback.source_key = lot.source_key AND cashback.basis = ?))`
	if err := tx.Table("wallet_purchase_lots AS lot").Where("lot.commission_cutover_id = 0").
		Where(cashback, UserReferralBasisPurchase, UserReferralBasisPurchase).Count(&preview.ExcludedCashbackCount).Error; err != nil {
		return preview, "", err
	}
	var afterID int64
	for {
		var lots []WalletPurchaseLot
		query := tx.Table("wallet_purchase_lots AS lot").Select("lot.*").
			Where("lot.id > ? AND lot.commission_cutover_id = 0 AND lot.commission_percentage IS NOT NULL AND lot.commission_inviter_id > 0 AND lot.commission_inviter_id <> lot.user_id", afterID).
			Where("NOT "+cashback, UserReferralBasisPurchase, UserReferralBasisPurchase).
			Order("lot.id").Limit(userOperationBatchSize)
		if cutover != nil {
			query = lockForUpdate(query)
		}
		if err := query.Scan(&lots).Error; err != nil {
			return preview, "", err
		}
		if len(lots) == 0 {
			break
		}
		afterID = lots[len(lots)-1].ID
		rows := make([]UserReferralCutoverLot, 0, len(lots))
		lotIDs := make([]int64, 0, len(lots))
		for _, lot := range lots {
			if lot.AvailableQuota < 0 || lot.AvailableQuota > common.MaxWalletQuota ||
				!finiteCreditNumber(*lot.CommissionPercentage, 0, 100) || lot.CommissionDelaySeconds < 0 || lot.CommissionDelaySeconds > 365*86400 {
				return preview, "", errWalletFundingMismatch
			}
			quota, err := referralQuotaForBasis(UserReferralBasisConsumption, lot.AvailableQuota, *lot.CommissionPercentage)
			if err != nil {
				return preview, "", err
			}
			row := UserReferralCutoverLot{LotID: lot.ID, UserID: lot.CommissionInviterID, RelatedUserID: lot.UserID, Principal: lot.AvailableQuota,
				Quota: quota, RemainingQuota: quota, Percentage: *lot.CommissionPercentage, LevelID: lot.CommissionLevelID,
				PolicyVersion: lot.CommissionPolicyVersion, DelaySeconds: lot.CommissionDelaySeconds, Completed: quota == 0}
			// The displayed times are relative to the current preview or commit.
			// The digest binds the financial snapshot and original delays instead.
			fact, err := common.Marshal(struct {
				Snapshot      UserReferralCutoverLot
				SourceKey     string
				RefundedQuota int
			}{row, lot.SourceKey, lot.RefundedQuota})
			if err != nil {
				return preview, "", err
			}
			digest.Write(fact)
			row.DueAt = now + row.DelaySeconds
			if quota > 0 {
				if preview.ScheduledQuota > math.MaxInt64-int64(quota) {
					return preview, "", ErrWalletQuotaLimitExceeded
				}
				preview.ScheduledQuota += int64(quota)
				if preview.FirstDueAt == 0 || row.DueAt < preview.FirstDueAt {
					preview.FirstDueAt = row.DueAt
				}
				preview.LastDueAt = max(preview.LastDueAt, row.DueAt)
			}
			if preview.EligibleLotCount >= offset && len(preview.Items) < limit {
				preview.Items = append(preview.Items, ReferralCutoverPreviewItem{row.LotID, row.Principal, row.Percentage, row.Quota, row.DelaySeconds, row.DueAt})
			}
			preview.EligibleLotCount++
			inviterIDs[row.UserID] = struct{}{}
			lotIDs = append(lotIDs, lot.ID)
			if cutover != nil {
				row.CutoverID = cutover.ID
				row.SourceKey = referralCutoverSourceKey(row.CutoverID, row.LotID)
				rows = append(rows, row)
			}
		}
		if len(lotIDs) == 0 {
			continue
		}
		var holds []int64
		if err := tx.Table("wallet_usage_allocations AS allocation").Distinct("allocation.operation_id").
			Joins("JOIN wallet_usage_operations AS usage_operation ON usage_operation.id = allocation.operation_id").
			Where("allocation.lot_id IN ? AND allocation.quota > allocation.revoked_quota AND usage_operation.state = ?", lotIDs, walletUsageHeld).
			Pluck("allocation.operation_id", &holds).Error; err != nil {
			return preview, "", err
		}
		if cutover != nil {
			if len(holds) > 0 {
				return preview, "", ErrReferralCutoverHeld
			}
			if err := tx.Create(&rows).Error; err != nil {
				return preview, "", err
			}
			if err := tx.Model(&WalletPurchaseLot{}).Where("id IN ?", lotIDs).UpdateColumns(map[string]any{
				"commission_cutover_id": cutover.ID, "commission_cutover_available_quota": gorm.Expr("available_quota"),
			}).Error; err != nil {
				return preview, "", err
			}
		}
		for _, hold := range holds {
			heldIDs[hold] = struct{}{}
		}
	}
	preview.InviterCount, preview.BlockingHoldCount = len(inviterIDs), len(heldIDs)
	fmt.Fprintf(digest, ":%d", preview.ExcludedCashbackCount)
	return preview, hex.EncodeToString(digest.Sum(nil)), nil
}

func signReferralCutoverPreview(config UserCreditConfig, generatedAt int64, facts string) (string, error) {
	policy, err := common.Marshal(config)
	if err != nil {
		return "", err
	}
	payload := fmt.Sprintf("%d.%s", generatedAt, facts)
	signature := common.GenerateHMACWithKey([]byte(common.SessionSecret), fmt.Sprintf("referral-cutover-preview:v1:%s:%x", payload, sha256.Sum256(policy)))
	return payload + "." + signature, nil
}

func ValidateReferralCutoverPreview(config UserCreditConfig, token string, now int64) (string, error) {
	if len(token) > 200 {
		return "", ErrReferralCutoverPreviewStale
	}
	issued, rest, ok := strings.Cut(token, ".")
	facts, _, hasSignature := strings.Cut(rest, ".")
	when, err := strconv.ParseInt(issued, 10, 64)
	if !ok || !hasSignature || len(facts) != sha256.Size*2 || err != nil || when < now-referralCutoverPreviewTTL || when > now {
		return "", ErrReferralCutoverPreviewStale
	}
	expected, err := signReferralCutoverPreview(config, when, facts)
	if err != nil {
		return "", err
	}
	if !hmac.Equal([]byte(token), []byte(expected)) {
		return "", ErrReferralCutoverPreviewStale
	}
	return facts, nil
}

func publishReferralCutoverWithTx(tx *gorm.DB, before, config UserCreditConfig, token string, now int64) (int64, error) {
	if !targetsPurchaseCutover(before, config) {
		if token != "" {
			return 0, ErrReferralCutoverPreviewStale
		}
		return now, nil
	}
	from := EffectiveUserReferralMode(before.Referral)
	if from == UserReferralModeOff {
		// Empty off-to-purchase saves need no financial confirmation. Recharge
		// publication is serialized by the config row already held by this caller.
		var lot WalletPurchaseLot
		err := tx.Select("id").Where("commission_cutover_id = 0 AND commission_percentage IS NOT NULL AND commission_inviter_id > 0 AND commission_inviter_id <> user_id").
			Where("NOT EXISTS (SELECT 1 FROM user_referral_purchase_events AS cashback WHERE cashback.source_key = wallet_purchase_lots.source_key AND cashback.basis = ?)", UserReferralBasisPurchase).
			Where("NOT EXISTS (SELECT 1 FROM user_referral_rewards AS cashback WHERE cashback.source_key = wallet_purchase_lots.source_key AND cashback.basis = ?)", UserReferralBasisPurchase).
			Take(&lot).Error
		if errors.Is(err, gorm.ErrRecordNotFound) {
			if token == "" {
				return now, nil
			}
			facts, err := ValidateReferralCutoverPreview(config, token, now)
			if err != nil {
				return 0, err
			}
			_, current, err := scanReferralCutover(tx, before, now, 0, 0, nil)
			if err != nil {
				return 0, err
			}
			if facts != current {
				return 0, ErrReferralCutoverPreviewStale
			}
			return now, nil
		}
		if err != nil {
			return 0, err
		}
	}
	facts, err := ValidateReferralCutoverPreview(config, token, now)
	if err != nil {
		return 0, err
	}
	row := UserReferralCutover{FromMode: from, ToMode: UserReferralBasisPurchase, ConfigVersion: config.Version + 1, EffectiveAt: now}
	if err := tx.Create(&row).Error; err != nil {
		return 0, err
	}
	preview, current, err := scanReferralCutover(tx, before, now, 0, 0, &row)
	if err != nil {
		return 0, err
	}
	effectiveAt := max(now, common.GetTimestamp())
	if _, err := ValidateReferralCutoverPreview(config, token, effectiveAt); err != nil || facts != current {
		return 0, ErrReferralCutoverPreviewStale
	}
	if effectiveAt != now && preview.EligibleLotCount > 0 {
		if err := tx.Model(&UserReferralCutoverLot{}).Where("cutover_id = ?", row.ID).
			UpdateColumn("due_at", gorm.Expr("delay_seconds + ?", effectiveAt)).Error; err != nil {
			return 0, err
		}
	}
	return effectiveAt, tx.Model(&row).UpdateColumns(map[string]any{"scheduled_quota": preview.ScheduledQuota, "effective_at": effectiveAt}).Error
}

// ReleasedAt is committed atomically with the account movement and release
// entry, including amounts used to offset recovery debt. Pending rewards with
// no remaining payable quota have been reconciled through a correction.
func pendingReferralCutoverLots(tx *gorm.DB) *gorm.DB {
	return tx.Table("user_referral_cutover_lots AS snapshot").
		Joins("LEFT JOIN user_referral_rewards AS reward ON reward.source_key = snapshot.source_key").
		Where("snapshot.completed = ? AND (reward.id IS NULL OR COALESCE(reward.released_at, 0) = 0)", false).
		Where("COALESCE(reward.quota - reward.reversed_quota, snapshot.remaining_quota) > 0")
}

func referralCutoverBlocksConsumption(tx *gorm.DB) (bool, error) {
	var row UserReferralCutoverLot
	err := pendingReferralCutoverLots(tx).Select("snapshot.id").Take(&row).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return false, nil
	}
	return err == nil, err
}

func GetUserCreditConfigAndCutover(includeCutover bool) (UserCreditConfig, *ReferralCutoverStatus, error) {
	var config UserCreditConfig
	var status *ReferralCutoverStatus
	options := &sql.TxOptions{ReadOnly: true}
	if !common.UsingMainDatabase(common.DatabaseTypeSQLite) {
		options.Isolation = sql.LevelRepeatableRead
	}
	err := DB.Transaction(func(tx *gorm.DB) error {
		var err error
		config, err = getUserCreditConfigWithTx(tx)
		if err != nil {
			return err
		}
		epoch, err := readAnnualLevelEpoch(tx)
		if err != nil {
			return err
		}
		config.annualLevelsEnabled = epoch.StartedAt > 0
		if !includeCutover {
			return nil
		}
		status, err = latestReferralCutoverStatus(tx, common.GetTimestamp())
		return err
	}, options)
	return config, status, err
}

func latestReferralCutoverStatus(tx *gorm.DB, now int64) (*ReferralCutoverStatus, error) {
	var cutover UserReferralCutover
	if err := tx.Order("id DESC").Take(&cutover).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, nil
		}
		return nil, err
	}
	var status ReferralCutoverStatus
	query := pendingReferralCutoverLots(tx).Where("snapshot.cutover_id = ?", cutover.ID).
		Joins("LEFT JOIN users AS inviter ON inviter.id = snapshot.user_id").
		Joins("LEFT JOIN user_risk_states AS risk ON risk.user_id = snapshot.user_id")
	if err := query.Session(&gorm.Session{}).
		Select(`COUNT(*) AS pending_count, COALESCE(SUM(COALESCE(reward.quota - reward.reversed_quota, snapshot.remaining_quota)), 0) AS pending_quota,
			COALESCE(MIN(CASE WHEN snapshot.due_at > ? THEN snapshot.due_at END), 0) AS next_due_at,
			COUNT(CASE WHEN snapshot.due_at <= ? THEN 1 END) AS overdue_count,
			COUNT(DISTINCT CASE WHEN snapshot.due_at <= ? AND (inviter.id IS NULL OR inviter.deleted_at IS NOT NULL OR inviter.status <> ?) THEN snapshot.user_id END) AS blocked_account_count,
			COUNT(DISTINCT CASE WHEN snapshot.due_at <= ? AND inviter.deleted_at IS NULL AND inviter.status = ? AND risk.blocked = ? THEN snapshot.user_id END) AS held_account_count,
			COUNT(CASE WHEN snapshot.due_at <= ? AND inviter.deleted_at IS NULL AND inviter.status = ? AND COALESCE(risk.blocked, ?) = ? THEN 1 END) AS retry_count`,
			now, now, now, common.UserStatusEnabled, now, common.UserStatusEnabled, true, now, common.UserStatusEnabled, false, false).Scan(&status).Error; err != nil {
		return nil, err
	}
	status.UserReferralCutover = cutover
	if status.OverdueCount > 0 {
		if err := query.Session(&gorm.Session{}).Where("snapshot.due_at <= ?", now).
			Select(`snapshot.lot_id, snapshot.due_at, COALESCE(reward.quota - reward.reversed_quota, snapshot.remaining_quota) AS quota,
				CASE WHEN inviter.id IS NULL OR inviter.deleted_at IS NOT NULL OR inviter.status <> ? THEN 'account_unavailable'
					WHEN risk.blocked = ? THEN 'earnings_hold'
					WHEN reward.release_retry_at > 0 THEN 'retry' ELSE 'awaiting_release' END AS reason`, common.UserStatusEnabled, true).
			Order("snapshot.due_at, snapshot.id").Limit(10).Scan(&status.OverdueItems).Error; err != nil {
			return nil, err
		}
	}
	return &status, nil
}

func materializeReferralCutoverLots() error {
	var ids []int64
	if err := DB.Model(&UserReferralCutoverLot{}).Where("materialized = ? AND completed = ?", false, false).
		Order("id").Limit(userOperationBatchSize).Pluck("id", &ids).Error; err != nil {
		return err
	}
	var firstError error
	for _, id := range ids {
		err := DB.Transaction(func(tx *gorm.DB) error {
			// Claim with a write first, including on SQLite. Event and claim
			// become visible together, or both are rolled back for retry.
			claim := tx.Model(&UserReferralCutoverLot{}).Where("id = ? AND materialized = ? AND completed = ?", id, false, false).
				UpdateColumn("materialized", true)
			if claim.Error != nil || claim.RowsAffected == 0 {
				return claim.Error
			}
			var row UserReferralCutoverLot
			if err := tx.Take(&row, id).Error; err != nil {
				return err
			}
			return tx.Create(&UserReferralPurchaseEvent{SourceKey: row.SourceKey, WalletLotID: row.LotID, CutoverID: row.CutoverID,
				UserID: row.UserID, RelatedUserID: row.RelatedUserID, Basis: UserReferralBasisConsumption, LevelID: row.LevelID,
				EligibleConsumptionQuota: row.Principal, ReversedConsumptionQuota: row.ReversedPrincipal, Percentage: row.Percentage,
				PolicyVersion: row.PolicyVersion, DelaySeconds: row.DelaySeconds, CreatedAt: row.DueAt - row.DelaySeconds}).Error
		})
		if err != nil && firstError == nil {
			firstError = err
		}
	}
	return firstError
}
