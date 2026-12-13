package model

import (
	"context"
	"errors"
	"math"
	"time"

	"github.com/QuantumNous/new-api/common"
	"gorm.io/gorm"
)

var (
	ErrTokenQuotaCycleInsufficient = errors.New("API key period quota is insufficient")
	ErrTokenQuotaCycleChanged      = errors.New("API key quota period changed; retry the request")
	ErrTokenQuotaCycleUnavailable  = errors.New("API key is no longer available")
)

// ConfigureQuotaCycle validates the submitted configuration. The caller must
// persist a changed generation with a CAS on the previous generation.
func (t *Token) ConfigureQuotaCycle(previous *Token, now time.Time) error {
	if t.QuotaResetAmount == 0 && t.QuotaResetInterval == 0 && t.QuotaResetUnit == "" {
		// No period cap; the legacy token quota policy still applies.
	} else if !t.UnlimitedQuota || t.QuotaResetAmount <= 0 || t.QuotaResetAmount > common.MaxWalletQuota ||
		t.QuotaResetInterval < 1 || t.QuotaResetInterval > 366 || quotaCycleUnit(t.QuotaResetUnit) == 0 {
		return common.NewMessage("Invalid API key quota reset configuration")
	}

	t.QuotaCycleGeneration, t.QuotaCycleRemaining, t.QuotaResetAnchor, t.QuotaResetAt = 0, 0, 0, 0
	if previous != nil {
		t.QuotaCycleGeneration = previous.QuotaCycleGeneration
		if t.QuotaResetAmount == previous.QuotaResetAmount && t.QuotaResetInterval == previous.QuotaResetInterval && t.QuotaResetUnit == previous.QuotaResetUnit {
			t.QuotaCycleRemaining, t.QuotaResetAnchor, t.QuotaResetAt = previous.QuotaCycleRemaining, previous.QuotaResetAnchor, previous.QuotaResetAt
			return nil
		}
	} else if t.QuotaResetAmount == 0 {
		return nil
	}
	if t.QuotaCycleGeneration == math.MaxInt64 {
		return ErrTokenQuotaCycleUnavailable
	}
	t.QuotaCycleGeneration++
	if t.QuotaResetAmount > 0 {
		t.QuotaResetAnchor = t.quotaCycleStart(now).Unix()
		t.QuotaResetAt = t.nextQuotaCycleBoundary(now)
		t.QuotaCycleRemaining = t.QuotaResetAmount
	}
	return nil
}

func quotaCycleUnit(unit string) int {
	switch unit {
	case "day", "month":
		return 1
	case "week":
		return 7
	case "quarter":
		return 3
	case "year":
		return 12
	default:
		return 0
	}
}

// Use the same business-day timezone on every node, regardless of host locale.
var quotaCycleZone = time.FixedZone("UTC+08:00", 8*3600)

func (t *Token) quotaCycleStart(at time.Time) time.Time {
	at = at.In(quotaCycleZone)
	year, month, day := at.Date()
	switch t.QuotaResetUnit {
	case "year":
		month, day = time.January, 1
	case "quarter":
		month, day = time.Month((int(month)-1)/3*3+1), 1
	case "month":
		day = 1
	}
	start := time.Date(year, month, day, 0, 0, 0, 0, quotaCycleZone)
	if t.QuotaResetUnit == "week" || t.QuotaResetUnit == "day" && t.QuotaResetInterval == 7 {
		start = start.AddDate(0, 0, -(int(start.Weekday())+6)%7)
	}
	return start
}

// nextQuotaCycleBoundary returns the first scheduled Beijing midnight after now.
func (t *Token) nextQuotaCycleBoundary(now time.Time) int64 {
	anchor := t.quotaCycleStart(time.Unix(t.QuotaResetAnchor, 0))
	now = now.In(quotaCycleZone)
	stride := t.QuotaResetInterval * quotaCycleUnit(t.QuotaResetUnit)
	if t.QuotaResetUnit == "day" || t.QuotaResetUnit == "week" {
		seconds := int64(stride) * 86400
		return anchor.Unix() + (max(0, now.Unix()-anchor.Unix())/seconds+1)*seconds
	}
	months := (now.Year()-anchor.Year())*12 + int(now.Month()-anchor.Month())
	return anchor.AddDate(0, (max(0, months)/stride+1)*stride, 0).Unix()
}

// Older configurations stored an arbitrary time of day. Align their saved
// cutoff to the calendar without mutating a live hold's generation.
func (t *Token) quotaCycleCutoff() int64 {
	return t.quotaCycleStart(time.Unix(t.QuotaResetAt, 0)).Unix()
}

// ProjectQuotaCycle refreshes the display snapshot without writing SQL or
// changing the reserved generation. Only admission performs a durable reset.
func (t *Token) ProjectQuotaCycle(now time.Time) {
	t.QuotaCycleRemaining = max(0, t.QuotaCycleRemaining)
	if t.UnlimitedQuota && t.QuotaResetAmount > 0 && t.QuotaResetAnchor > 0 && t.QuotaResetAt > t.QuotaResetAnchor &&
		t.QuotaResetInterval >= 1 && t.QuotaResetInterval <= 366 && quotaCycleUnit(t.QuotaResetUnit) != 0 {
		t.QuotaResetAt = t.quotaCycleCutoff()
		if t.QuotaResetAt <= now.Unix() {
			t.QuotaResetAt = t.nextQuotaCycleBoundary(now)
			t.QuotaCycleRemaining = t.QuotaResetAmount
		}
	}
}

// ReserveTokenQuotaCycle starts a period reservation or increases an existing
// one. A zero estimate still requires a positive budget. An increase cannot
// move a request to a different period. No wallet, cache or batch data is used.
func ReserveTokenQuotaCycle(ctx context.Context, userID, tokenID int, generation int64, amount int, now time.Time) (int64, error) {
	if amount < 0 || amount > common.MaxWalletQuota {
		return 0, ErrTokenQuotaCycleInsufficient
	}
	db := DB.WithContext(ctx)
	query := func(tx *gorm.DB) *gorm.DB {
		return tx.Where("id = ? AND user_id = ?", tokenID, userID)
	}
	var token Token
	// The uncapped fast path does not lock or write the row.
	if generation == 0 {
		if err := query(db).Select("quota_reset_amount", "status", "expired_time").Take(&token).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return 0, ErrTokenQuotaCycleUnavailable
			}
			return 0, err
		}
		if token.Status != common.TokenStatusEnabled || token.ExpiredTime != -1 && token.ExpiredTime <= now.Unix() {
			return 0, ErrTokenQuotaCycleUnavailable
		}
		if token.QuotaResetAmount == 0 {
			return 0, nil
		}
	}
	var current int64
	var rejected error
	err := db.Transaction(func(tx *gorm.DB) error {
		// SQLite has no row lock: acquire its writer lock before reading.
		if common.UsingMainDatabase(common.DatabaseTypeSQLite) {
			if err := query(tx.Model(&Token{})).UpdateColumn("quota_cycle_remaining", gorm.Expr("quota_cycle_remaining")).Error; err != nil {
				return err
			}
		}
		if err := query(lockForUpdate(tx)).Take(&token).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return ErrTokenQuotaCycleUnavailable
			}
			return err
		}
		if token.Status != common.TokenStatusEnabled || token.ExpiredTime != -1 && token.ExpiredTime <= now.Unix() {
			return ErrTokenQuotaCycleUnavailable
		}
		if token.QuotaResetAmount == 0 {
			if generation > 0 {
				return ErrTokenQuotaCycleChanged
			}
			return nil
		}
		if !token.UnlimitedQuota || token.QuotaResetAmount <= 0 || token.QuotaResetAmount > common.MaxWalletQuota ||
			token.QuotaCycleGeneration <= 0 || token.QuotaResetAnchor <= 0 || token.QuotaResetAt <= token.QuotaResetAnchor ||
			token.QuotaResetInterval < 1 || token.QuotaResetInterval > 366 || quotaCycleUnit(token.QuotaResetUnit) == 0 {
			return ErrTokenQuotaCycleUnavailable
		}
		cutoff := token.quotaCycleCutoff()
		if generation > 0 && (token.QuotaCycleGeneration != generation || cutoff <= now.Unix()) {
			return ErrTokenQuotaCycleChanged
		}
		var owner User
		if err := tx.Select("status").Take(&owner, userID).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return ErrTokenQuotaCycleUnavailable
			}
			return err
		}
		if owner.Status != common.UserStatusEnabled {
			return ErrTokenQuotaCycleUnavailable
		}
		updates := make(map[string]any, 3)
		if cutoff <= now.Unix() {
			if token.QuotaCycleGeneration == math.MaxInt64 {
				return ErrTokenQuotaCycleUnavailable
			}
			token.QuotaCycleGeneration++
			token.QuotaResetAt, token.QuotaCycleRemaining = token.nextQuotaCycleBoundary(now), token.QuotaResetAmount
			updates["quota_cycle_generation"] = token.QuotaCycleGeneration
			updates["quota_reset_at"] = token.QuotaResetAt
			updates["quota_cycle_remaining"] = token.QuotaCycleRemaining
		}
		if token.QuotaCycleRemaining < max(1, amount) {
			rejected = ErrTokenQuotaCycleInsufficient
		} else if amount > 0 {
			updates["quota_cycle_remaining"] = token.QuotaCycleRemaining - amount
		}
		current = token.QuotaCycleGeneration
		if len(updates) == 0 {
			return nil
		}
		return tx.Model(&token).UpdateColumns(updates).Error
	})
	if err != nil || rejected != nil {
		return 0, errors.Join(err, rejected)
	}
	return current, nil
}

// AdjustTokenQuotaCycle settles usage or returns a hold. A closed period never
// modifies the new period. Unknown actual overages consume the rest of this
// period and retain debt so concurrent refunds cannot reopen its budget.
func AdjustTokenQuotaCycle(ctx context.Context, userID, tokenID int, generation int64, delta int) error {
	if generation <= 0 || delta == 0 {
		return nil
	}
	return adjustTokenQuotaCycleWithTx(DB.WithContext(ctx), userID, tokenID, generation, delta, time.Now().Unix())
}

func adjustTokenQuotaCycleWithTx(tx *gorm.DB, userID, tokenID int, generation int64, delta int, now int64) error {
	if generation <= 0 || delta == 0 {
		return nil
	}
	if delta < -common.MaxWalletQuota || delta > common.MaxWalletQuota {
		return ErrTokenQuotaCycleUnavailable
	}
	return tx.Model(&Token{}).Where("id = ? AND user_id = ? AND quota_cycle_generation = ? AND quota_reset_at > ?", tokenID, userID, generation, now).
		Where("quota_cycle_remaining > ?", -common.MaxWalletQuota).
		UpdateColumn("quota_cycle_remaining", gorm.Expr(`CASE
			WHEN quota_cycle_remaining - ? > quota_reset_amount THEN quota_reset_amount
			WHEN quota_cycle_remaining - ? < ? THEN ? ELSE quota_cycle_remaining - ? END`,
			delta, delta, -common.MaxWalletQuota, -common.MaxWalletQuota, delta)).Error
}
