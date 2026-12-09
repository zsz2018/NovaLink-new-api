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

func useAnnualLevelTestDB(t *testing.T, extraModels ...any) *gorm.DB {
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
	legacyModels := []any{&User{}, &UserCreditConfigRecord{}, &UserCreditProfile{}, &UserCreditPurchase{}, &UserReferralSequence{}, &UserReferralEntry{}, &TopUp{}, &PaymentReceipt{}, &UserInvitation{}, &Redemption{}}
	legacyModels = append(legacyModels, extraModels...)
	models := append(legacyModels, annualLevelTestModels()...)
	for _, table := range models {
		require.False(t, db.Migrator().HasTable(table), "annual test requires an empty disposable database")
	}
	previousDB, previousMaster, previousDialect := DB, common.IsMasterNode, common.MainDatabaseType()
	previousCursor := annualLevelWorkerCursor.Swap(0)
	DB, common.IsMasterNode = db, true
	common.SetMainDatabaseType(dialect)
	t.Cleanup(func() {
		DB, common.IsMasterNode = previousDB, previousMaster
		common.SetMainDatabaseType(previousDialect)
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
	return []any{&UserAnnualLevelEpoch{}, &UserAnnualLevelRetention{}, &UserLevelPolicyRevision{}, &UserAnnualLevelState{}, &UserLevelHistory{}, &UserLevelContribution{}, &UserLevelContributionCorrection{}, &UserLevelRedemptionContribution{}, &UserLevelRedemptionRollout{}}
}

func migrateAnnualLevelTestDB(t *testing.T, db *gorm.DB) {
	t.Helper()
	models := annualLevelTestModels()
	require.NoError(t, db.AutoMigrate(models...))
	require.NoError(t, db.AutoMigrate(models...))
}

// Model the persisted inviter-only epoch from before policy-save activation.
func initializeLegacyAnnualLevelForTest(t *testing.T, db *gorm.DB) error {
	t.Helper()
	if err := InitAnnualUserLevels(); err != nil {
		return err
	}
	return db.Transaction(func(tx *gorm.DB) error {
		existing, err := readAnnualLevelEpoch(lockForUpdate(tx))
		if err != nil || existing.StartedAt > 0 {
			return err
		}
		config, err := getUserCreditConfigWithTx(tx)
		if err != nil {
			return err
		}
		epoch, err := captureAnnualLevelActivation(tx, common.GetTimestamp())
		if err != nil {
			return err
		}
		if err := saveUserLevelPolicyRevisionWithTx(tx, config.Version, epoch.StartedAt, config); err != nil {
			return err
		}
		return tx.Save(&epoch).Error
	})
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

func TestAnnualFirstPolicyPublicationFreezesInitialLevel(t *testing.T) {
	db := useAnnualLevelTestDB(t)
	migrateAnnualLevelTestDB(t, db)
	require.NoError(t, InitAnnualUserLevels())
	config := DefaultUserCreditConfig()
	config.Referral.Mode = UserReferralModeOff
	config.Levels = []UserCreditLevel{{ID: "base", Name: "Base"}}
	config.Enabled = true
	config, _, err := saveUserCreditConfig(config, "", false, true)
	require.NoError(t, err)
	assert.False(t, config.AnnualLevelsEnabled())
	config.Enabled = false
	config.Levels = append(config.Levels, UserCreditLevel{ID: "plus", Name: "Plus", MinInvitedPurchasers: 1, MinReferralPurchaseQuota: 100})
	config, _, err = saveUserCreditConfig(config, "", false, true)
	require.NoError(t, err)
	assert.False(t, config.AnnualLevelsEnabled())
	config.Enabled = true
	config, err = SaveUserCreditConfig(config)
	require.NoError(t, err)
	assert.False(t, config.AnnualLevelsEnabled())
	inactive, err := readAnnualLevelEpoch(db)
	require.NoError(t, err)
	assert.Zero(t, inactive.StartedAt)

	now := common.GetTimestamp()
	for i, name := range []string{"legacy-floor", "weighted-upgrade", "same-second-credit"} {
		require.NoError(t, db.Create(&User{Id: i + 1, Username: name, AffCode: fmt.Sprintf("auto%d", i), CreatedAt: now - 300}).Error)
	}
	require.NoError(t, db.Create(&UserCreditProfile{UserID: 1, InvitedPurchasers: 1, ReferralPurchaseQuota: 150}).Error)
	recordAnnualTestRecharge(t, db, 1, 10, 1, 150, now-100, now-90, "1")
	recordAnnualTestRecharge(t, db, 2, 1, 0, 20, now-100, now-90, "1")
	recordAnnualTestRecharge(t, db, 3, 2, 0, 120, now-100, now-90, "1")
	require.NoError(t, db.Create(&UserReferralEntry{UserID: 2, RelatedID: 3, BusinessKey: "pre-publication", Kind: userReferralPurchaseRefund, PurchaseQuota: 10, CreatedAt: now - 20}).Error)

	preview, err := PreviewUserCreditPolicy(config)
	require.NoError(t, err)
	assert.EqualValues(t, 3, preview.UsersEvaluated)
	assert.EqualValues(t, 1, preview.LevelChanges)
	assert.EqualValues(t, 1, preview.RetainedUntilReviewUsers)
	require.Len(t, preview.Levels, 2)
	assert.Equal(t, UserCreditPreviewLevel{ID: "plus", Name: "Plus", BeforeCount: 1, AfterCount: 2}, preview.Levels[1])
	epoch, err := readAnnualLevelEpoch(db)
	require.NoError(t, err)
	assert.Equal(t, inactive, epoch)
	for _, table := range []any{&UserLevelPolicyRevision{}, &UserAnnualLevelRetention{}, &UserAnnualLevelState{}, &UserLevelHistory{}, &UserLevelContribution{}, &UserLevelContributionCorrection{}} {
		var count int64
		require.NoError(t, db.Model(table).Count(&count).Error)
		assert.Zero(t, count)
	}

	saved, _, err := saveUserCreditConfig(config, "", false, true)
	require.NoError(t, err)
	assert.True(t, saved.AnnualLevelsEnabled())
	epoch, err = readAnnualLevelEpoch(db)
	require.NoError(t, err)
	require.Positive(t, epoch.StartedAt)
	require.NoError(t, InitAnnualUserLevels())
	reloaded, err := readAnnualLevelEpoch(db)
	require.NoError(t, err)
	assert.Equal(t, epoch, reloaded)

	// Alter live counters and record new effects in the same second before the
	// first assessment. The assessment must still match what was published.
	require.NoError(t, db.Model(&UserCreditProfile{}).Where("user_id = ?", 1).Updates(map[string]any{"invited_purchasers": 0, "referral_purchase_quota": 0}).Error)
	refund := UserReferralEntry{UserID: 2, RelatedID: 3, BusinessKey: "post-publication", Kind: userReferralPurchaseRefund, PurchaseQuota: 20, CreatedAt: epoch.StartedAt}
	require.NoError(t, db.Create(&refund).Error)
	purchase, order, receipt := recordAnnualTestRecharge(t, db, 4, 3, 0, 100, epoch.StartedAt, epoch.StartedAt, "1")
	for _, tc := range []struct {
		id       int
		initial  string
		live     int
		retained bool
	}{{1, "plus", 95, true}, {2, "plus", 90, true}, {3, "base", 100, false}} {
		require.NoError(t, db.Transaction(func(tx *gorm.DB) error {
			require.NoError(t, lockUserReferralSequence(tx, tc.id))
			require.NoError(t, lockAnnualLevelPolicyWithTx(tx))
			if tc.id == 3 {
				inserted, err := recordAnnualLevelContributionWithTx(tx, purchase, order, receipt, epoch.StartedAt, annualLevelActivationCutoff(epoch))
				require.NoError(t, err)
				require.True(t, inserted)
			}
			state, policy, err := advanceAnnualLevelWithTx(tx, tc.id, epoch.StartedAt, "")
			require.NoError(t, err)
			assert.Equal(t, tc.initial, state.LevelID)
			switch tc.id {
			case 2:
				require.NoError(t, recordAnnualLevelCorrectionWithTx(tx, 3, refund.PurchaseQuota, epoch.StartedAt, refund.ID))
			case 3:
				require.NoError(t, updateAnnualLevelAfterContributionWithTx(tx, &state, policy, "", epoch.StartedAt, order.Id, 0))
				assert.Equal(t, "plus", state.LevelID)
			}
			progress, err := annualLevelProgressWithTx(tx, tc.id, epoch.StartedAt, policy, state)
			require.NoError(t, err)
			assert.EqualValues(t, tc.live, progress.EffectivePurchaseQuota)
			assert.Equal(t, tc.retained, progress.RetainedUntilReview)
			return nil
		}, annualLevelWriteOptions()))
	}
	rows, count, since, err := ListUserLevelHistory(3, 0, 5)
	require.NoError(t, err)
	assert.Equal(t, epoch.StartedAt, since)
	assert.EqualValues(t, 2, count)
	require.Len(t, rows, 2)
	assert.Equal(t, "purchase", rows[0].Reason)
	assert.Equal(t, "plus", rows[0].LevelID)
	assert.Equal(t, "initial", rows[1].Reason)
	assert.Equal(t, "base", rows[1].LevelID)

	state, _, err := evaluateAnnualLevelWithTx(db, 1, annualLevelBoundary(annualLevelYear(epoch.StartedAt)+1), "")
	require.NoError(t, err)
	assert.Equal(t, "base", state.LevelID)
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
	require.NoError(t, initializeLegacyAnnualLevelForTest(t, db))
	epoch, err := readAnnualLevelEpoch(db)
	require.NoError(t, err)
	startedAt := epoch.StartedAt
	require.NoError(t, initializeLegacyAnnualLevelForTest(t, db))
	epoch, err = readAnnualLevelEpoch(db)
	require.NoError(t, err)
	assert.Equal(t, startedAt, epoch.StartedAt)
	purchase, order, receipt := recordAnnualTestRecharge(t, db, 6, 10, 1, 101, startedAt, startedAt, "2")

	state, policy, err := evaluateAnnualLevelWithTx(db, 1, startedAt, "")
	require.NoError(t, err)
	progress, err := annualLevelProgressWithTx(db, 1, startedAt, policy, state)
	require.NoError(t, err)
	assert.Equal(t, "base", state.LevelID)
	assert.Equal(t, 99.0, progress.EffectivePurchaseQuota)
	require.NotNil(t, progress.NextLevelRemainingQuota)
	assert.Equal(t, 1.0, *progress.NextLevelRemainingQuota)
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
	require.NoError(t, InitAnnualUserLevels())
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
	assert.Equal(t, 100.0, progress.EffectivePurchaseQuota)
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

func TestAnnualWeightedPolicyPreviewAndPublicationUseNetTopUps(t *testing.T) {
	db := useAnnualLevelTestDB(t)
	migrateAnnualLevelTestDB(t, db)
	now := common.GetTimestamp()
	config := DefaultUserCreditConfig()
	config.Version = 1
	config.Referral.Mode = UserReferralModeOff
	config.Levels = []UserCreditLevel{{ID: "basic", Name: "Basic"}, {ID: "plus", Name: "Plus", MinReferralPurchaseQuota: 100}}
	payload, err := common.Marshal(config)
	require.NoError(t, err)
	require.NoError(t, db.Create(&UserCreditConfigRecord{ID: 1, Version: config.Version, ConfigJSON: string(payload)}).Error)
	for id, name := range []string{"retained", "self-only", "mixed", "direct-only"} {
		require.NoError(t, db.Create(&User{Id: id + 1, Username: name, AffCode: fmt.Sprintf("w%d", id), CreatedAt: now - 300}).Error)
	}
	recordAnnualTestRecharge(t, db, 1, 10, 1, 101, now-100, now-90, "1")
	recordAnnualTestRecharge(t, db, 2, 11, 3, 101, now-100, now-90, "1")
	recordAnnualTestRecharge(t, db, 3, 12, 4, 201, now-100, now-90, "1")
	require.NoError(t, initializeLegacyAnnualLevelForTest(t, db))
	require.NoError(t, ProcessAnnualUserLevels(now))
	// The previous writer stored these uninvited buyers' orders and receipts
	// without creating annual facts.
	recordAnnualTestRecharge(t, db, 4, 2, 0, 120, now, now, "1")
	recordAnnualTestRecharge(t, db, 5, 3, 0, 60, now, now, "1")
	require.NoError(t, db.Create(&UserReferralEntry{UserID: 2, RelatedID: 4, BusinessKey: "own-partial", Kind: userReferralPurchaseRefund, PurchaseQuota: 20, CreatedAt: now}).Error)
	require.NoError(t, db.Create(&UserReferralEntry{UserID: 3, RelatedID: 5, BusinessKey: "mixed-partial", Kind: userReferralPurchaseRefund, PurchaseQuota: 11, CreatedAt: now}).Error)
	recordAnnualTestRecharge(t, db, 6, 2, 0, 1000, now-annualLevelLifetime, now-1, "1")
	recordAnnualTestRecharge(t, db, 7, 2, 0, 1000, now, 0, "1")

	preview, err := PreviewUserCreditPolicy(config)
	require.NoError(t, err)
	assert.EqualValues(t, 2, preview.RetainedUntilReviewUsers)
	assert.EqualValues(t, 1, preview.LevelChanges)
	require.Len(t, preview.Levels, 2)
	assert.EqualValues(t, 3, preview.Levels[1].BeforeCount)
	assert.EqualValues(t, 4, preview.Levels[1].AfterCount)
	var revisions int64
	require.NoError(t, db.Model(&UserLevelPolicyRevision{}).Count(&revisions).Error)
	assert.EqualValues(t, 1, revisions)

	saved, err := SaveUserCreditConfig(config)
	require.NoError(t, err)
	assert.Equal(t, annualLevelWeightedRule, saved.ContributionRuleVersion)
	for _, tc := range []struct {
		id, own, direct int
		total           float64
		retained        bool
	}{{1, 0, 101, 50.5, true}, {2, 100, 0, 100, false}, {3, 49, 101, 99.5, true}, {4, 0, 201, 100.5, false}} {
		state, policy, err := evaluateAnnualLevelWithTx(db, tc.id, common.GetTimestamp(), "")
		require.NoError(t, err)
		assert.Equal(t, "plus", state.LevelID)
		assert.Equal(t, UserReferralModeOff, policy.Referral.Mode)
		progress, err := annualLevelProgressWithTx(db, tc.id, common.GetTimestamp(), policy, state)
		require.NoError(t, err)
		assert.Equal(t, tc.own, progress.OwnPurchaseQuota)
		assert.Equal(t, tc.direct, progress.DirectInviteePurchaseQuota)
		assert.Equal(t, tc.total, progress.EffectivePurchaseQuota)
		assert.Equal(t, tc.retained, progress.RetainedUntilReview)
		assert.Nil(t, progress.NextLevelRemainingQuota)
		assert.Equal(t, annualLevelBoundary(annualLevelYear(state.EvaluatedAt)+1), progress.NextReviewAt)
	}
	state, _, err := evaluateAnnualLevelWithTx(db, 3, annualLevelBoundary(annualLevelYear(now)+1), "")
	require.NoError(t, err)
	assert.Equal(t, "basic", state.LevelID)
}

func TestAnnualWeightedProgressKeepsHalfQuotaUntilThreshold(t *testing.T) {
	db := useAnnualLevelTestDB(t)
	migrateAnnualLevelTestDB(t, db)
	startedAt := annualLevelBoundary(2028) + 100
	config := DefaultUserCreditConfig()
	config.ContributionRuleVersion = annualLevelWeightedRule
	config.Levels = append(config.Levels, UserCreditLevel{ID: "plus", Name: "Plus", MinReferralPurchaseQuota: 100})
	require.NoError(t, db.Create(&UserAnnualLevelEpoch{ID: 1, StartedAt: startedAt}).Error)
	require.NoError(t, saveUserLevelPolicyRevisionWithTx(db, 1, startedAt, config))
	require.NoError(t, InitAnnualUserLevels())
	require.NoError(t, db.Create(&User{Id: 1, Username: "near-threshold", CreatedAt: startedAt - 1}).Error)
	p1, o1, r1 := recordAnnualTestRecharge(t, db, 1, 1, 0, 49, startedAt+1, startedAt+1, "1")
	p2, o2, r2 := recordAnnualTestRecharge(t, db, 2, 10, 1, 101, startedAt+1, startedAt+1, "1")
	for _, order := range []struct {
		p UserCreditPurchase
		o TopUp
		r PaymentReceipt
	}{{p1, o1, r1}, {p2, o2, r2}} {
		inserted, err := recordAnnualLevelContributionWithTx(db, order.p, order.o, order.r, startedAt+1)
		require.NoError(t, err)
		assert.True(t, inserted)
	}
	state, policy, err := advanceAnnualLevelWithTx(db, 1, startedAt+1, "")
	require.NoError(t, err)
	require.NoError(t, updateAnnualLevelAfterContributionWithTx(db, &state, policy, "", startedAt+1, o2.Id, 0))
	assert.Equal(t, "basic", state.LevelID)
	progress, err := annualLevelProgressWithTx(db, 1, startedAt+1, policy, state)
	require.NoError(t, err)
	assert.Equal(t, "Plus", progress.NextLevelName)
	require.NotNil(t, progress.NextLevelQuota)
	assert.Equal(t, 100, *progress.NextLevelQuota)
	require.NotNil(t, progress.NextLevelRemainingQuota)
	assert.Equal(t, 0.5, *progress.NextLevelRemainingQuota)
	assert.Equal(t, 99.5, progress.EffectivePurchaseQuota)

	purchase, order, receipt := recordAnnualTestRecharge(t, db, 3, 11, 1, 1, startedAt+1, startedAt+2, "1")
	inserted, err := recordAnnualLevelContributionWithTx(db, purchase, order, receipt, startedAt+2)
	require.NoError(t, err)
	require.True(t, inserted)
	require.NoError(t, updateAnnualLevelAfterContributionWithTx(db, &state, policy, "", startedAt+2, order.Id, 0))
	assert.Equal(t, "plus", state.LevelID)
	inserted, err = recordAnnualLevelContributionWithTx(db, purchase, order, receipt, startedAt+2)
	require.NoError(t, err)
	assert.False(t, inserted)
}

func TestAnnualWeightedWalletCallbackAndRefund(t *testing.T) {
	db := useAnnualLevelTestDB(t, &UserReward{}, &UserReferralPurchaseEvent{}, &UserReferralModeChange{},
		&WalletPurchaseLot{}, &UserQuotaAdjustmentSync{}, &Log{})
	migrateAnnualLevelTestDB(t, db)
	oldUnit, oldRedis, oldLogDB := common.QuotaPerUnit, common.RedisEnabled, LOG_DB
	oldWalletEpoch := walletCommissionCutover.Swap(0)
	common.QuotaPerUnit, common.RedisEnabled, LOG_DB = 1, false, db
	t.Cleanup(func() {
		common.QuotaPerUnit, common.RedisEnabled, LOG_DB = oldUnit, oldRedis, oldLogDB
		walletCommissionCutover.Store(oldWalletEpoch)
	})
	config := DefaultUserCreditConfig()
	config.Version = 1
	config.Referral.Mode = UserReferralModeOff
	config.Levels = []UserCreditLevel{
		{ID: "basic", Name: "Basic", ReferralPercentage: 5, ReferralDelaySeconds: 120},
		{ID: "plus", Name: "Plus", MinReferralPurchaseQuota: 100, ReferralPercentage: 10, ReferralDelaySeconds: 60},
	}
	payload, err := common.Marshal(config)
	require.NoError(t, err)
	require.NoError(t, db.Create(&UserCreditConfigRecord{ID: 1, Version: config.Version, ConfigJSON: string(payload)}).Error)
	now := common.GetTimestamp()
	for _, user := range []User{
		{Id: 1, Username: "own-buyer", AffCode: "wallet-1"},
		{Id: 2, Username: "inviter", AffCode: "wallet-2"},
		{Id: 3, Username: "invitee", AffCode: "wallet-3", InviterId: 2},
		{Id: 4, Username: "root", AffCode: "wallet-4", Role: common.RoleRootUser},
	} {
		user.CreatedAt, user.Status = now-300, common.UserStatusEnabled
		require.NoError(t, db.Create(&user).Error)
	}
	require.NoError(t, initializeLegacyAnnualLevelForTest(t, db))
	pending := func(buyer int, name string, quota int64) TopUp {
		order := TopUp{UserId: buyer, TradeNo: name, Amount: quota, Money: float64(quota), PaymentProvider: PaymentProviderEpay,
			PaymentMethod: "epay", Status: common.TopUpStatusPending, CreateTime: now - 20}
		require.NoError(t, db.Create(&order).Error)
		return order
	}
	credit := func(order TopUp, duplicate bool) {
		alreadyDone, err := RechargeEpay(order.TradeNo, order.PaymentMethod, "", &VerifiedPayment{Amount: "1", Source: "verified test payment"})
		require.NoError(t, err)
		assert.Equal(t, duplicate, alreadyDone)
	}
	progress := func(user int, level string, own, direct int) {
		at := common.GetTimestamp()
		state, policy, err := evaluateAnnualLevelWithTx(db, user, at, "")
		require.NoError(t, err)
		assert.Equal(t, level, state.LevelID)
		result, err := annualLevelProgressWithTx(db, user, at, policy, state)
		require.NoError(t, err)
		assert.Equal(t, own, result.OwnPurchaseQuota)
		assert.Equal(t, direct, result.DirectInviteePurchaseQuota)
	}

	credit(pending(1, "own-before-weighting", 40), false)
	var facts int64
	require.NoError(t, db.Model(&UserLevelContribution{}).Where("buyer_id = ?", 1).Count(&facts).Error)
	assert.EqualValues(t, 1, facts)
	progress(1, "basic", 0, 0)
	late := pending(1, "own-late-verification", 60)
	require.NoError(t, ManualCompleteTopUp(late.TradeNo, ""))
	require.NoError(t, db.Model(&User{}).Where("id = ?", 1).UpdateColumn("inviter_id", 2).Error)
	config, err = SaveUserCreditConfig(config)
	require.NoError(t, err)
	progress(1, "basic", 40, 0)
	credit(late, true)
	credit(late, true)
	progress(1, "plus", 100, 0)
	progress(2, "basic", 0, 0)
	var events int64
	require.NoError(t, db.Model(&UserReferralPurchaseEvent{}).Count(&events).Error)
	assert.Zero(t, events)

	credit(pending(2, "own-live-policy", 50), false)
	config.Referral.Mode = UserReferralBasisPurchase
	_, err = SaveUserCreditConfig(config)
	require.NoError(t, err)
	invitee := pending(3, "invitee-live-policy", 100)
	credit(invitee, false)
	progress(2, "plus", 50, 100)
	progress(3, "plus", 100, 0)
	var event UserReferralPurchaseEvent
	require.NoError(t, db.Take(&event, "source_key = ?", fmt.Sprintf("topup:%d", invitee.Id)).Error)
	assert.Equal(t, "basic", event.LevelID)
	assert.Equal(t, 5.0, event.Percentage)
	assert.EqualValues(t, 120, event.DelaySeconds)

	for range 2 {
		require.NoError(t, ApplyUserReferralPurchaseRefund(int64(invitee.Id), 4, 1, "refund-both-participants", "test correction"))
	}
	progress(2, "plus", 50, 99)
	progress(3, "plus", 99, 0)

	// A buyer receiving their own credit can also be the inviter on a
	// concurrent order. Both transactions must finish and count each order once.
	if !common.UsingMainDatabase(common.DatabaseTypeSQLite) {
		sqlDB, err := db.DB()
		require.NoError(t, err)
		sqlDB.SetMaxOpenConns(2)
	}
	orders := []TopUp{pending(2, "concurrent-own-credit", 1), pending(3, "concurrent-invitee-credit", 2)}
	start, results := make(chan struct{}), make(chan error, len(orders))
	for _, order := range orders {
		go func() {
			<-start
			_, err := RechargeEpay(order.TradeNo, order.PaymentMethod, "", &VerifiedPayment{Amount: "1", Source: "verified test payment"})
			results <- err
		}()
	}
	close(start)
	for range orders {
		assert.NoError(t, <-results)
	}
	progress(2, "plus", 51, 101)
	progress(3, "plus", 101, 0)
}

func TestAnnualRedemptionUpgradeBackfillsRetainedPrincipal(t *testing.T) {
	db := useAnnualLevelTestDB(t, &UserReferralPurchaseEvent{}, &UserReward{})
	rolloutAt := annualLevelBoundary(2028)
	startedAt := rolloutAt - 100
	originalAt := rolloutAt - 1000
	config := annualLevelTestConfig()
	config.ContributionRuleVersion = annualLevelWeightedRule
	for id := 1; id <= 4; id++ {
		key := fmt.Sprintf("upgrade-%d", id)
		require.NoError(t, db.Create(&User{Id: id, Username: key, AffCode: key, CreatedAt: originalAt - 10, InviterId: 2}).Error)
	}
	require.NoError(t, db.Create(&[]UserInvitation{
		{InviteeID: 1, InviterID: 2, CreatedAt: originalAt - 1},
		{InviteeID: 3, InviterID: 2, CreatedAt: originalAt + 1},
	}).Error)
	_, _, _ = recordAnnualTestRecharge(t, db, 1, 1, 0, 30, originalAt, originalAt, "1")

	// Represent the released schema before the Kind column and the new tables.
	require.NoError(t, db.Migrator().DropColumn(&Redemption{}, "Kind"))
	legacy := []Redemption{
		{Id: 1, Key: "legacy-used-deleted", Quota: 40, UsedUserId: 1, RedeemedTime: originalAt, DeletedAt: gorm.DeletedAt{Time: time.Unix(startedAt, 0), Valid: true}},
		{Id: 2, Key: "legacy-no-purchase", Quota: 110, UsedUserId: 3, RedeemedTime: originalAt},
		{Id: 3, Key: "legacy-expired", Quota: 110, UsedUserId: 4, RedeemedTime: rolloutAt - annualLevelLifetime},
	}
	for i := range legacy {
		legacy[i].Status = common.RedemptionCodeStatusUsed
	}
	// Released administrators could toggle the status of a consumed code.
	legacy[1].Status = common.RedemptionCodeStatusDisabled
	require.NoError(t, db.Omit("Kind").Create(&legacy).Error)
	require.NoError(t, db.Create(&UserCreditPurchase{UserID: 1, SourceKind: "redemption", SourceID: 1, SourceKey: "redemption:1", CreditedQuota: 210, CreatedAt: originalAt, ReferralInviterID: 4}).Error)
	legacyAnnual := annualLevelTestModels()[:7]
	require.NoError(t, db.AutoMigrate(legacyAnnual...))
	epoch, err := captureAnnualLevelActivation(db, startedAt)
	require.NoError(t, err)
	config.contributionReceiptCutoff = annualLevelActivationCutoff(epoch)
	require.NoError(t, db.Create(&epoch).Error)
	require.NoError(t, saveUserLevelPolicyRevisionWithTx(db, 0, startedAt, config))
	seed, err := readAnnualLevelSeed(db, 1, epoch, true)
	require.NoError(t, err)
	require.NoError(t, seedAnnualLevelContributionsWithTx(db, seed))
	require.NoError(t, db.Create(&[]UserAnnualLevelState{
		{UserID: 1, Year: annualLevelYear(startedAt), EvaluatedAt: startedAt, AutomaticLevelID: "base", LevelID: "base"},
		{UserID: 2, Year: annualLevelYear(startedAt), EvaluatedAt: startedAt, AutomaticLevelID: "base", LevelID: "base"},
	}).Error)

	require.NoError(t, db.AutoMigrate(&Redemption{}))
	migrateAnnualLevelTestDB(t, db)
	require.NoError(t, db.Create(&Redemption{Id: 4, Key: "gift-never-counts", Kind: RedemptionKindGift, Status: common.RedemptionCodeStatusUsed, Quota: 999, UsedUserId: 4, RedeemedTime: originalAt}).Error)
	// Run twice and retain first-rollout timestamps even on a later restart.
	require.NoError(t, initializeAnnualRedemptionContributions(rolloutAt))
	require.NoError(t, initializeAnnualRedemptionContributions(rolloutAt+1))

	var facts []UserLevelRedemptionContribution
	require.NoError(t, db.Order("redemption_id").Find(&facts).Error)
	require.Len(t, facts, 3)
	assert.Equal(t, UserLevelRedemptionContribution{RedemptionID: 1, BuyerID: 1, InviterID: 2, Quota: 210, RedeemedAt: originalAt, EffectiveAt: rolloutAt, ExpiresAt: originalAt + annualLevelLifetime, Backfilled: true}, facts[0])
	assert.Equal(t, 110, facts[1].Quota)
	assert.Zero(t, facts[1].InviterID)
	assert.Equal(t, rolloutAt, facts[2].ExpiresAt)
	var histories []UserLevelHistory
	require.NoError(t, db.Where("reason = ?", annualLevelRedemptionBackfill).Order("user_id").Find(&histories).Error)
	require.Len(t, histories, 2)
	assert.Equal(t, "top", histories[0].LevelID)
	assert.Equal(t, "plus", histories[1].LevelID)
	assert.Equal(t, rolloutAt, histories[0].EffectiveAt)
	assert.Equal(t, rolloutAt, histories[1].EffectiveAt)

	for _, tc := range []struct {
		userID                     int
		at                         int64
		level                      string
		online, redemption, direct int
	}{
		{1, rolloutAt, "top", 30, 210, 0},
		{2, rolloutAt, "plus", 0, 0, 210},
		{3, rolloutAt, "plus", 0, 110, 0},
		{4, rolloutAt, "base", 0, 0, 0},
		{3, originalAt + annualLevelLifetime, "plus", 0, 0, 0},
		{3, annualLevelBoundary(2029), "base", 0, 0, 0},
	} {
		state, policy, err := evaluateAnnualLevelWithTx(db, tc.userID, tc.at, "")
		require.NoError(t, err)
		progress, err := annualLevelProgressWithTx(db, tc.userID, tc.at, policy, state)
		require.NoError(t, err)
		assert.Equal(t, tc.level, state.LevelID)
		assert.Equal(t, tc.online, progress.OwnOnlinePurchaseQuota)
		assert.Equal(t, tc.redemption, progress.OwnRedemptionPurchaseQuota)
		assert.Equal(t, tc.online+tc.redemption, progress.OwnPurchaseQuota)
		assert.Equal(t, tc.direct, progress.DirectInviteePurchaseQuota)
		assert.Equal(t, float64(tc.direct)/2, progress.DirectInviteeContributionQuota)
	}
	for table, want := range map[any]int64{&PaymentReceipt{}: 1, &UserReferralPurchaseEvent{}: 0, &UserReferralEntry{}: 0, &UserReward{}: 0} {
		var count int64
		require.NoError(t, db.Model(table).Count(&count).Error)
		assert.Equal(t, want, count)
	}
}

func TestAnnualRedemptionPurchasesBeforeAndAfterPublication(t *testing.T) {
	db := useAnnualLevelTestDB(t, &UserReward{}, &UserReferralPurchaseEvent{}, &UserReferralModeChange{})
	migrateAnnualLevelTestDB(t, db)
	require.NoError(t, InitAnnualUserLevels())
	at := common.GetTimestamp()
	for id := 1; id <= 2; id++ {
		key := fmt.Sprintf("new-%d", id)
		require.NoError(t, db.Create(&User{Id: id, Username: key, AffCode: key, CreatedAt: at - 100}).Error)
	}
	require.NoError(t, db.Create(&UserInvitation{InviterID: 2, InviteeID: 1, CreatedAt: at - 100}).Error)
	record := func(id, quota int, when int64) {
		t.Helper()
		r := Redemption{Id: id, Kind: RedemptionKindRecharge, Quota: quota, UsedUserId: 1, Status: common.RedemptionCodeStatusUsed, RedeemedTime: when}
		require.NoError(t, db.Transaction(func(tx *gorm.DB) error {
			if err := lockRedemptionContributionParticipantsWithTx(tx, r, when); err != nil {
				return err
			}
			if err := tx.Create(&UserCreditPurchase{UserID: 1, SourceKind: "redemption", SourceID: id, SourceKey: fmt.Sprintf("redemption:%d", id), CreditedQuota: quota, CreatedAt: when}).Error; err != nil {
				return err
			}
			if err := recordRedemptionContributionWithTx(tx, r, when); err != nil {
				return err
			}
			return recordRedemptionContributionWithTx(tx, r, when)
		}, annualLevelWriteOptions()))
	}
	record(1, 101, at)
	var states int64
	require.NoError(t, db.Model(&UserAnnualLevelState{}).Count(&states).Error)
	assert.Zero(t, states)

	config := DefaultUserCreditConfig()
	config.Referral.Mode = UserReferralModeOff
	config.Enabled = true
	config.Levels = []UserCreditLevel{{ID: "base", Name: "Base"}, {ID: "plus", Name: "Plus", MinReferralPurchaseQuota: 100}, {ID: "top", Name: "Top", MinReferralPurchaseQuota: 200}}
	_, _, err := saveUserCreditConfig(config, "", false, true)
	require.NoError(t, err)
	epoch, err := readAnnualLevelEpoch(db)
	require.NoError(t, err)
	// A retained buyer's current inviter also applies to a live redemption.
	require.NoError(t, db.Where("invitee_id = ?", 1).Delete(&UserInvitation{}).Error)
	require.NoError(t, db.Model(&User{}).Where("id = ?", 1).Update("inviter_id", 2).Error)
	record(2, 100, epoch.StartedAt)

	var histories []UserLevelHistory
	require.NoError(t, db.Order("user_id, id").Find(&histories).Error)
	require.Len(t, histories, 4)
	assert.Equal(t, "plus", histories[0].LevelID)
	assert.Equal(t, "initial", histories[0].Reason)
	assert.Equal(t, "top", histories[1].LevelID)
	assert.Equal(t, annualLevelRedemptionPurchase, histories[1].Reason)
	assert.Equal(t, "base", histories[2].LevelID)
	assert.Equal(t, "plus", histories[3].LevelID)
	assert.Equal(t, annualLevelRedemptionPurchase, histories[3].Reason)
	state, policy, err := evaluateAnnualLevelWithTx(db, 2, epoch.StartedAt, "")
	require.NoError(t, err)
	progress, err := annualLevelProgressWithTx(db, 2, epoch.StartedAt, policy, state)
	require.NoError(t, err)
	assert.Equal(t, 100.5, progress.DirectInviteeContributionQuota)
	assert.Equal(t, 100.5, progress.EffectivePurchaseQuota)
}
