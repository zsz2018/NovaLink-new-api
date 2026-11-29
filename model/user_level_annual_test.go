package model

import (
	"fmt"
	"os"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/mysql"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
)

func useAnnualLevelTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	dialect := common.DatabaseType(os.Getenv("ANNUAL_LEVEL_TEST_DIALECT"))
	var driver gorm.Dialector
	switch dialect {
	case "", common.DatabaseTypeSQLite:
		dialect = common.DatabaseTypeSQLite
		driver = sqlite.Open(":memory:")
	case common.DatabaseTypeMySQL:
		dsn := os.Getenv("ANNUAL_LEVEL_TEST_DISPOSABLE_MYSQL_DSN")
		require.NotEmpty(t, dsn)
		driver = mysql.Open(dsn)
	case common.DatabaseTypePostgreSQL:
		dsn := os.Getenv("ANNUAL_LEVEL_TEST_DISPOSABLE_POSTGRES_DSN")
		require.NotEmpty(t, dsn)
		driver = postgres.Open(dsn)
	default:
		t.Fatalf("unknown annual test dialect %q", dialect)
	}
	db, err := gorm.Open(driver, &gorm.Config{})
	require.NoError(t, err)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	sqlDB.SetMaxOpenConns(1)
	t.Cleanup(func() { assert.NoError(t, sqlDB.Close()) })
	legacyModels := []any{&User{}, &UserCreditConfigRecord{}, &UserCreditProfile{}, &UserCreditPurchase{}, &UserReferralSequence{}, &UserReferralEntry{}, &TopUp{}, &PaymentReceipt{}}
	models := append(legacyModels, annualLevelTestModels()...)
	for _, table := range models {
		require.False(t, db.Migrator().HasTable(table), "annual test requires an empty disposable database")
	}
	previousDB, previousMaster, previousDialect := DB, common.IsMasterNode, common.MainDatabaseType()
	previousEpoch, previousCursor := annualLevelEpoch.Swap(0), annualLevelWorkerCursor.Swap(0)
	DB, common.IsMasterNode = db, true
	common.SetMainDatabaseType(dialect)
	t.Cleanup(func() {
		DB, common.IsMasterNode = previousDB, previousMaster
		common.SetMainDatabaseType(previousDialect)
		annualLevelEpoch.Store(previousEpoch)
		annualLevelWorkerCursor.Store(previousCursor)
		assert.NoError(t, db.Migrator().DropTable(models...))
	})
	require.NoError(t, db.AutoMigrate(legacyModels...))
	var version string
	versionQuery := "SELECT version()"
	if dialect == common.DatabaseTypeSQLite {
		versionQuery = "SELECT sqlite_version()"
	}
	require.NoError(t, db.Raw(versionQuery).Scan(&version).Error)
	t.Logf("database version: %s", version)
	return db
}

func annualLevelTestModels() []any {
	return []any{&UserAnnualLevelEpoch{}, &UserLevelPolicyRevision{}, &UserAnnualLevelState{}, &UserLevelHistory{}, &UserLevelContribution{}, &UserLevelContributionCorrection{}}
}

func migrateAnnualLevelTestDB(t *testing.T, db *gorm.DB) {
	t.Helper()
	models := annualLevelTestModels()
	require.NoError(t, db.AutoMigrate(models...))
	require.NoError(t, db.AutoMigrate(models...))
}

func annualLevelTestConfig() UserCreditConfig {
	config := DefaultUserCreditConfig()
	config.Levels = []UserCreditLevel{
		{ID: "base", Name: "Base", ReferralPercentage: 5},
		{ID: "plus", Name: "Plus", MinReferralPurchaseQuota: 100, ReferralPercentage: 10},
		{ID: "legacy-duplicate", Name: "Duplicate", MinInvitedPurchasers: 3, MinReferralPurchaseQuota: 100, ReferralPercentage: 15},
		{ID: "top", Name: "Top", MinInvitedPurchasers: 10, MinReferralPurchaseQuota: 200, ReferralPercentage: 20},
	}
	return config
}

func recordAnnualTestRecharge(t *testing.T, db *gorm.DB, id, buyer, inviter, quota int, creditedAt, verifiedAt int64, amount string) (UserCreditPurchase, TopUp, PaymentReceipt) {
	t.Helper()
	order := TopUp{Id: id, UserId: buyer, TradeNo: "order-" + string(rune('a'+id)), PaymentProvider: PaymentProviderStripe,
		CreateTime: creditedAt - 10, CompleteTime: creditedAt, Status: common.TopUpStatusSuccess}
	purchase := UserCreditPurchase{UserID: buyer, SourceKind: "topup", SourceID: order.Id, SourceKey: fmt.Sprintf("topup:%d", order.Id),
		CreditedQuota: quota, ReferralInviterID: inviter, CreatedAt: creditedAt}
	require.NoError(t, db.Create(&order).Error)
	require.NoError(t, db.Create(&purchase).Error)
	receipt := PaymentReceipt{TradeNo: order.TradeNo, UserID: buyer, PaymentProvider: order.PaymentProvider, OrderKind: "wallet", Source: "signed callback", Amount: amount,
		PaidAt: creditedAt, VerifiedAt: verifiedAt}
	if verifiedAt > 0 {
		require.NoError(t, db.Create(&receipt).Error)
	}
	return purchase, order, receipt
}

func TestAnnualLevelSeedsVerifiedFactsAndKeepsPreviewReadOnly(t *testing.T) {
	db := useAnnualLevelTestDB(t)
	now := common.GetTimestamp() - 2
	config := annualLevelTestConfig()
	payload, err := common.Marshal(config)
	require.NoError(t, err)
	require.NoError(t, db.Create(&UserCreditConfigRecord{ID: 1, Version: 8, ConfigJSON: string(payload)}).Error)
	require.NoError(t, db.Create(&User{Id: 1, Username: "annual-inviter", CreatedAt: now - 100}).Error)
	eligible, credited, verified := recordAnnualTestRecharge(t, db, 1, 10, 1, 140, now-20, now-10, "1")
	_, _, _ = recordAnnualTestRecharge(t, db, 2, 11, 1, 200, now-20, 0, "1")
	_, _, _ = recordAnnualTestRecharge(t, db, 3, 12, 1, 200, now-20, now-10, "0")
	_, _, _ = recordAnnualTestRecharge(t, db, 4, 1, 1, 200, now-20, now-10, "1")
	_, _, _ = recordAnnualTestRecharge(t, db, 5, 13, 1, 200, now-annualLevelLifetime, now-10, "1")
	_, _, mismatched := recordAnnualTestRecharge(t, db, 7, 14, 1, 200, now-20, now-10, "1")
	require.NoError(t, db.Model(&mismatched).Update("order_kind", "WALLET").Error)
	correction := UserReferralEntry{UserID: 10, RelatedID: 1, BusinessKey: "old-purchase-refund", Kind: userReferralPurchaseRefund, PurchaseQuota: 41, CreatedAt: now - 5}
	require.NoError(t, db.Create(&correction).Error)

	migrateAnnualLevelTestDB(t, db)
	require.NoError(t, InitAnnualUserLevels(true))
	startedAt := annualLevelsStartedAt()
	require.NoError(t, InitAnnualUserLevels(true))
	assert.Equal(t, startedAt, annualLevelsStartedAt())
	purchase, order, receipt := recordAnnualTestRecharge(t, db, 6, 10, 1, 101, startedAt, startedAt, "2")

	state, policy, err := evaluateAnnualLevelWithTx(db, 1, startedAt, "")
	require.NoError(t, err)
	progress, err := annualLevelProgressWithTx(db, 1, startedAt, policy, state)
	require.NoError(t, err)
	assert.Equal(t, "base", state.LevelID)
	assert.Equal(t, 99, progress.EffectivePurchaseQuota)
	require.NotNil(t, progress.NextLevelRemainingQuota)
	assert.Equal(t, 1, *progress.NextLevelRemainingQuota)
	for _, row := range []any{&UserAnnualLevelState{}, &UserLevelHistory{}, &UserLevelContribution{}, &UserLevelContributionCorrection{}, &UserCreditProfile{}, &UserReferralSequence{}} {
		var total int64
		require.NoError(t, db.Model(row).Count(&total).Error)
		assert.Zero(t, total)
	}

	require.NoError(t, db.Transaction(func(tx *gorm.DB) error {
		if err := lockUserReferralSequence(tx, 1); err != nil {
			return err
		}
		if err := lockAnnualLevelPolicyWithTx(tx); err != nil {
			return err
		}
		state, policy, err := advanceAnnualLevelWithTx(tx, 1, startedAt, "")
		if err != nil {
			return err
		}
		assert.Equal(t, 5.0, annualEffectiveLevel(policy, state, "").ReferralPercentage)
		inserted, err := recordAnnualLevelContributionWithTx(tx, eligible, credited, verified, startedAt)
		if err != nil {
			return err
		}
		assert.False(t, inserted)
		inserted, err = recordAnnualLevelContributionWithTx(tx, purchase, order, receipt, startedAt)
		if err != nil {
			return err
		}
		assert.True(t, inserted)
		if err := updateAnnualLevelAfterContributionWithTx(tx, &state, policy, "", startedAt, order.Id, 73); err != nil {
			return err
		}
		assert.Equal(t, "top", state.LevelID)
		inserted, err = recordAnnualLevelContributionWithTx(tx, purchase, order, receipt, startedAt+1)
		assert.False(t, inserted)
		return err
	}))
	rows, count, since, err := ListUserLevelHistory(1, 0, 1)
	require.NoError(t, err)
	require.Len(t, rows, 1)
	assert.EqualValues(t, 2, count)
	assert.Equal(t, startedAt, since)
	assert.Equal(t, "purchase", rows[0].Reason)
	assert.Equal(t, 5.0, rows[0].PreviousPercentage)
	assert.Equal(t, 20.0, rows[0].Percentage)
	assert.EqualValues(t, 73, rows[0].WalletLotID)
	assert.EqualValues(t, 8, rows[0].PolicyVersion)
}

func TestAnnualLevelChronologyAndCorrections(t *testing.T) {
	db := useAnnualLevelTestDB(t)
	migrateAnnualLevelTestDB(t, db)
	boundary := annualLevelBoundary(2028)
	startedAt := boundary - 86400
	epoch := UserAnnualLevelEpoch{ID: 1, StartedAt: startedAt}
	config := annualLevelTestConfig()
	require.NoError(t, db.Create(&epoch).Error)
	require.NoError(t, saveUserLevelPolicyRevisionWithTx(db, 0, startedAt, config))
	require.NoError(t, db.Create(&User{Id: 1, Username: "annual-old", CreatedAt: startedAt - 1}).Error)
	require.NoError(t, db.Create(&User{Id: 2, Username: "annual-new", AffCode: "lv2", CreatedAt: boundary + 1}).Error)
	require.NoError(t, InitAnnualUserLevels(false))
	// The background worker initializes inviters whose annual state has never
	// been requested, and does not synthesize reviews before registration.
	require.NoError(t, ProcessAnnualUserLevels(startedAt))

	p1, o1, r1 := recordAnnualTestRecharge(t, db, 1, 10, 1, 100, startedAt+1, startedAt+1, "1")
	p2, o2, r2 := recordAnnualTestRecharge(t, db, 2, 11, 1, 110, startedAt+2, boundary, "1")
	// An earlier principal correction tied to this order must already be
	// deducted when the order first appears in the annual ledger.
	require.NoError(t, db.Create(&UserReferralEntry{UserID: o2.UserId, RelatedID: int64(o2.Id), BusinessKey: "earlier-principal-correction",
		Kind: userReferralPurchaseRefund, PurchaseQuota: 10, CreatedAt: boundary - 1}).Error)
	for _, recharge := range []struct {
		purchase UserCreditPurchase
		order    TopUp
		receipt  PaymentReceipt
	}{{p1, o1, r1}, {p2, o2, r2}} {
		require.NoError(t, db.Transaction(func(tx *gorm.DB) error {
			if err := lockUserReferralSequence(tx, 1); err != nil {
				return err
			}
			if err := lockAnnualLevelPolicyWithTx(tx); err != nil {
				return err
			}
			at := recharge.receipt.VerifiedAt
			state, policy, err := advanceAnnualLevelWithTx(tx, 1, at, "")
			if err != nil {
				return err
			}
			if at == boundary {
				assert.Equal(t, "plus", state.LevelID)
				assert.Equal(t, 10.0, annualEffectiveLevel(policy, state, "").ReferralPercentage)
			}
			inserted, err := recordAnnualLevelContributionWithTx(tx, recharge.purchase, recharge.order, recharge.receipt, at)
			if err != nil {
				return err
			}
			assert.True(t, inserted)
			return updateAnnualLevelAfterContributionWithTx(tx, &state, policy, "", at, recharge.order.Id, 0)
		}))
	}
	correction := UserReferralEntry{UserID: o1.UserId, RelatedID: int64(o1.Id), BusinessKey: "purchase-dispute", Kind: userReferralPurchaseRefund, PurchaseQuota: 100, CreatedAt: boundary}
	require.NoError(t, db.Transaction(func(tx *gorm.DB) error {
		if err := lockUserReferralSequence(tx, 1); err != nil {
			return err
		}
		if err := advanceAnnualLevelBeforeCorrectionWithTx(tx, 1, boundary); err != nil {
			return err
		}
		if err := tx.Create(&correction).Error; err != nil {
			return err
		}
		for range 2 {
			if err := recordAnnualLevelCorrectionWithTx(tx, o1.Id, correction.PurchaseQuota, boundary, correction.ID); err != nil {
				return err
			}
		}
		return nil
	}))
	assert.ErrorIs(t, recordAnnualLevelCorrectionWithTx(db, o1.Id, 1, boundary, correction.ID), ErrUserReferralConflict)

	unchanged := config
	unchanged.FirstPurchase.Enabled = !config.FirstPurchase.Enabled
	require.NoError(t, saveUserLevelPolicyRevisionWithTx(db, 1, boundary, unchanged))
	benefits := config
	benefits.Levels = append([]UserCreditLevel(nil), config.Levels...)
	benefits.Levels[3].ReferralPercentage = 25
	require.NoError(t, saveUserLevelPolicyRevisionWithTx(db, 2, boundary, benefits))
	require.NoError(t, ProcessAnnualUserLevels(boundary+1))

	state, policy, err := evaluateAnnualLevelWithTx(db, 1, boundary+1, "")
	require.NoError(t, err)
	assert.Equal(t, "top", state.LevelID)
	assert.Equal(t, 25.0, state.Percentage)
	progress, err := annualLevelProgressWithTx(db, 1, boundary+1, policy, state)
	require.NoError(t, err)
	assert.Equal(t, 100, progress.EffectivePurchaseQuota)
	assert.Equal(t, annualLevelBoundary(2029), progress.NextReviewAt)
	quota, err := annualLevelQuotaWithTx(db, 1, o2.CompleteTime+annualLevelLifetime-1)
	require.NoError(t, err)
	assert.Equal(t, 100, quota)
	quota, err = annualLevelQuotaWithTx(db, 1, o2.CompleteTime+annualLevelLifetime)
	require.NoError(t, err)
	assert.Zero(t, quota)
	expiry := time.Unix(o2.CompleteTime+annualLevelLifetime, 0).In(annualLevelZone)
	assert.Equal(t, time.December, expiry.Month())
	assert.Equal(t, 30, expiry.Day())

	nextBoundary := annualLevelBoundary(2029)
	changedAt := nextBoundary + 100
	require.NoError(t, db.Transaction(func(tx *gorm.DB) error {
		if err := lockUserReferralSequence(tx, 2); err != nil {
			return err
		}
		if err := lockAnnualLevelPolicyWithTx(tx); err != nil {
			return err
		}
		state, policy, err := advanceAnnualLevelWithTx(tx, 2, changedAt, "")
		if err != nil {
			return err
		}
		if err := recordAnnualLevelOverrideWithTx(tx, &state, policy, "plus", changedAt); err != nil {
			return err
		}
		return tx.Create(&UserCreditProfile{UserID: 2, LevelOverride: "plus"}).Error
	}))
	require.NoError(t, ProcessAnnualUserLevels(changedAt))
	require.NoError(t, ProcessAnnualUserLevels(changedAt))
	var rows []UserLevelHistory
	require.NoError(t, db.Where("user_id = ?", 1).Order("effective_at, id").Find(&rows).Error)
	require.Len(t, rows, 6)
	assert.Equal(t, []string{"initial", "purchase", "annual_review", "purchase", "policy_change", "annual_review"}, []string{rows[0].Reason, rows[1].Reason, rows[2].Reason, rows[3].Reason, rows[4].Reason, rows[5].Reason})
	assert.Equal(t, boundary, rows[2].EffectiveAt)
	assert.Equal(t, "plus", rows[2].LevelID)
	assert.Equal(t, "top", rows[5].PreviousLevelID)
	assert.Equal(t, "base", rows[5].LevelID)
	assert.Equal(t, annualLevelBoundary(2029), rows[5].EffectiveAt)
	require.NoError(t, db.Where("user_id = ?", 2).Order("effective_at, id").Find(&rows).Error)
	require.Len(t, rows, 3)
	assert.Equal(t, boundary+1, rows[0].EffectiveAt)
	assert.Equal(t, nextBoundary, rows[1].EffectiveAt)
	assert.Equal(t, "annual_review", rows[1].Reason)
	assert.Equal(t, "base", rows[1].LevelID)
	assert.Equal(t, changedAt, rows[2].EffectiveAt)
	assert.Equal(t, "admin_override", rows[2].Reason)
	assert.Equal(t, "plus", rows[2].LevelID)
}
