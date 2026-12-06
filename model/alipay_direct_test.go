package model

import (
	"bytes"
	"encoding/base64"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/setting/operation_setting"
	mysqlDriver "github.com/go-sql-driver/mysql"
	"github.com/shopspring/decimal"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
	gormlogger "gorm.io/gorm/logger"
)

func TestPaymentCredentialMigration(t *testing.T) {
	for _, dialect := range []string{"sqlite", "mysql", "postgres"} {
		t.Run(dialect, func(t *testing.T) {
			verifyPaymentCredentialMigration(t, dialect)
		})
	}
}

func verifyPaymentCredentialMigration(t *testing.T, dialect string) {
	dsn := "local"
	oldPath := common.SQLitePath
	switch dialect {
	case "mysql":
		dsn = os.Getenv("TEST_PAYMENT_CREDENTIAL_MYSQL_DSN")
		if dsn == "" {
			t.Skip("dedicated TEST_PAYMENT_CREDENTIAL_MYSQL_DSN is not configured")
		}
		config, err := mysqlDriver.ParseDSN(dsn)
		require.NoError(t, err)
		require.Equal(t, "payment_credential_verify", config.DBName)
		require.Contains(t, []string{"127.0.0.1", "localhost"}, strings.Split(config.Addr, ":")[0])
	case "postgres":
		dsn = os.Getenv("TEST_PAYMENT_CREDENTIAL_POSTGRES_DSN")
		if dsn == "" {
			t.Skip("dedicated TEST_PAYMENT_CREDENTIAL_POSTGRES_DSN is not configured")
		}
		config, err := url.Parse(dsn)
		require.NoError(t, err)
		require.Equal(t, "/payment_credential_verify", config.Path)
		require.Contains(t, []string{"127.0.0.1", "localhost"}, config.Hostname())
		require.Empty(t, config.Query().Get("dbname"))
	case "sqlite":
		common.SQLitePath = filepath.Join(t.TempDir(), "credential.db")
	}
	t.Setenv("PAYMENT_CREDENTIAL_TEST_DSN", dsn)
	db, dbType, err := chooseDB("PAYMENT_CREDENTIAL_TEST_DSN", false)
	require.NoError(t, err)
	db = paymentCredentialDB(db)
	oldDB, oldDBType := DB, common.MainDatabaseType()
	oldMap := common.OptionMap
	oldEpayID := operation_setting.EpayId
	oldValues := make(map[string]string)
	for name, value := range paymentCredentialOptionValues {
		oldValues[name] = *value
	}
	DB = db
	common.SetMainDatabaseType(dbType)
	initCol()
	common.OptionMap = make(map[string]string)
	t.Cleanup(func() {
		assert.NoError(t, closeDB(db))
		DB, common.SQLitePath, common.OptionMap = oldDB, oldPath, oldMap
		operation_setting.EpayId = oldEpayID
		common.SetMainDatabaseType(oldDBType)
		initCol()
		for name, value := range oldValues {
			*paymentCredentialOptionValues[name] = value
		}
	})
	var version string
	if dialect == "sqlite" {
		require.NoError(t, db.Raw("SELECT sqlite_version()").Scan(&version).Error)
	} else {
		require.NoError(t, db.Raw("SELECT version()").Scan(&version).Error)
	}
	t.Logf("database version: %s", version)

	storageModels := []any{&Option{}, &AlipayDirectSettings{}, &AlipayDirectMerchant{}, &alipayDirectSellerBudget{}, &AlipayDirectCredentials{}, &AlipayDirectOrder{}, &paymentCredentialOption{}, &SystemTask{}, &TopUp{}, &SubscriptionOrder{}, &paymentGatewayRevision{}}
	require.NoError(t, db.Migrator().DropTable(storageModels...))
	require.NoError(t, db.AutoMigrate(storageModels...))
	t.Setenv("PAYMENT_CREDENTIAL_KEY", "")
	require.NoError(t, initializePaymentCredentialStorage(db, true))
	require.NoError(t, initializePaymentCredentialStorage(db, true))
	require.NoError(t, initializePaymentCredentialStorage(db, false))
	require.NoError(t, db.Migrator().DropTable(&paymentCredentialOption{}))

	// Existing non-Alipay gateways stored their settings in plaintext.
	for name := range paymentCredentialOptionValues {
		require.NoError(t, db.Create(&Option{Key: name, Value: "old-secret-for-" + name}).Error)
	}
	require.NoError(t, db.Create(&Option{Key: "EpayId", Value: "ordinary-merchant-id"}).Error)
	require.NoError(t, db.AutoMigrate(&paymentCredentialOption{}))

	require.NoError(t, initializePaymentCredentialStorage(db, true), "missing key must not stop startup")
	require.NoError(t, initializePaymentCredentialStorage(db, false), "a worker can serve while the master awaits a key")
	_, err = PaymentGatewayDraft(PaymentProviderEpay)
	require.ErrorIs(t, err, ErrPaymentCredentialKey, "legacy plaintext must stay out of checkout and runtime settings")
	var count int64
	require.NoError(t, db.Model(&paymentCredentialOption{}).Count(&count).Error)
	assert.Zero(t, count, "failed migration must roll back vault rows and its marker")
	require.NoError(t, db.Model(&Option{}).Where(paymentCredentialOptionKeys).Count(&count).Error)
	assert.EqualValues(t, len(paymentCredentialOptionValues), count)

	rootKey := base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{2}, 32))
	t.Setenv("PAYMENT_CREDENTIAL_KEY", rootKey)
	oldSessionSecret := common.SessionSecret
	common.SessionSecret = rootKey
	assert.False(t, PaymentCredentialKeyConfigured())
	common.SessionSecret = oldSessionSecret
	require.ErrorIs(t, initializePaymentCredentialStorage(db, false), errPaymentCredentialMigrationRequired)
	require.NoError(t, initializePaymentCredentialStorage(db, true))

	// Alipay uses the common root key from its first save. Restarts verify its
	// ciphertext while leaving the order's original revision reference intact.
	aead, err := alipayDirectCipher()
	require.NoError(t, err)
	for idx := range 2 {
		revision := AlipayDirectCredentials{Id: 40 + idx, MerchantId: 12, AppId: "345", SellerId: "678", Sandbox: true}
		plain, err := common.Marshal(alipayDirectKeys{PrivateKey: fmt.Sprintf("alipay-private-%d", idx), AlipayPublicKey: "alipay-public"})
		require.NoError(t, err)
		revision.EncryptedKeys = sealPaymentCredential(aead, paymentCredentialAlipayPrefix, revision.encryptionContext(), plain)
		require.NoError(t, db.Create(&revision).Error)
	}
	order := AlipayDirectOrder{TradeNo: "credential-restart-order", RequestHash: "restart-request", MerchantId: 12, RevisionId: 40, Status: AlipayDirectStatusPending}
	require.NoError(t, db.Create(&order).Error)
	var savedOrder AlipayDirectOrder
	require.NoError(t, db.Take(&savedOrder, order.Id).Error)
	rev, err := GetAlipayDirectCredentials(savedOrder.RevisionId)
	require.NoError(t, err)
	assert.Equal(t, 40, rev.Id)
	assert.Equal(t, "alipay-private-0", rev.PrivateKey)
	assert.Equal(t, "alipay-public", rev.AlipayPublicKey)
	newer, err := GetAlipayDirectCredentials(41)
	require.NoError(t, err)
	assert.Equal(t, "alipay-private-1", newer.PrivateKey)
	require.NoError(t, initializePaymentCredentialStorage(db, true))
	require.NoError(t, initializePaymentCredentialStorage(db, false))
	retained, err := GetAlipayDirectCredentials(40)
	require.NoError(t, err)
	assert.Equal(t, rev.EncryptedKeys, retained.EncryptedKeys)
	encodedRevision, err := common.Marshal(retained)
	require.NoError(t, err)
	assert.NotContains(t, string(encodedRevision), retained.PrivateKey)

	require.NoError(t, db.Model(&Option{}).Where(paymentCredentialOptionKeys).Count(&count).Error)
	assert.Zero(t, count)
	require.NoError(t, LoadOptionsFromDatabase())
	for name, value := range paymentCredentialOptionValues {
		assert.Equal(t, "old-secret-for-"+name, *value)
		assert.NotContains(t, common.OptionMap, name)
	}
	visible, err := AllOption()
	require.NoError(t, err)
	require.Len(t, visible, 1)
	assert.Equal(t, "EpayId", visible[0].Key)

	require.NoError(t, UpdateOption("EpayKey", "rotated-key"))
	require.NoError(t, UpdateOptionsBulk(map[string]string{"StripeApiSecret": "stripe-new-secret", "EpayId": "changed-id"}))
	var stripe paymentCredentialOption
	require.NoError(t, db.Take(&stripe, "name = ?", "StripeApiSecret").Error)
	assert.NotContains(t, stripe.Ciphertext, "stripe-new-secret")
	assert.Equal(t, "rotated-key", *paymentCredentialOptionValues["EpayKey"])
	assert.Equal(t, "stripe-new-secret", *paymentCredentialOptionValues["StripeApiSecret"])
	require.ErrorIs(t, UpdateOptionsBulk(map[string]string{"StripeApiSecret": "mixed-secret", "passkey.rp_id": "example.test"}), errPaymentCredentialMixedPasskey)

	// Changing the draft or stopping it must fence a checkout that already read
	// the previous activation. Both new and pre-versioning orders remain verifiable.
	provider := PaymentProviderWaffoPancake
	draftKey := "WaffoPancakePrivateKey"
	legacyOrder := TopUp{TradeNo: "legacy-pancake", PaymentProvider: provider}
	require.NoError(t, db.Create(&legacyOrder).Error)
	legacyDraft, err := PaymentGatewayDraft(provider)
	require.NoError(t, err)
	require.NoError(t, UpdateOption(draftKey, "second-pancake-key"))
	require.ErrorIs(t, SetPaymentGatewayConfiguration(provider, legacyDraft), ErrPaymentGatewayChanged)
	_, err = PaymentGatewayActiveConfiguration(provider)
	require.ErrorIs(t, err, ErrPaymentGatewayUnavailable)
	newDraft, err := PaymentGatewayDraft(provider)
	require.NoError(t, err)
	require.NoError(t, SetPaymentGatewayConfiguration(provider, newDraft))
	active, err := PaymentGatewayActiveConfiguration(provider)
	require.NoError(t, err)
	versionedOrder := TopUp{TradeNo: "versioned-pancake", PaymentProvider: provider}
	require.NoError(t, versionedOrder.InsertGatewayOrder(active.RevisionID))
	require.ErrorIs(t, ClearPaymentGatewayConfig(provider), ErrPaymentGatewayMustStop)
	require.NoError(t, StopPaymentGatewayRevision(provider, active.RevisionID))
	lateOrder := SubscriptionOrder{TradeNo: "late-pancake", PaymentProvider: provider}
	require.ErrorIs(t, lateOrder.InsertGatewayOrder(active.RevisionID), ErrPaymentGatewayUnavailable)
	require.NoError(t, SetPaymentGatewayConfiguration(provider, newDraft))
	require.NoError(t, StopPaymentGatewayRevision(provider, active.RevisionID))
	reactivated, err := PaymentGatewayActiveConfiguration(provider)
	require.NoError(t, err)
	assert.NotEqual(t, active.RevisionID, reactivated.RevisionID)
	require.NoError(t, SetPaymentGatewayConfiguration(provider, nil))
	require.ErrorIs(t, ActivatePaymentGateway(provider, func(map[string]string) error {
		return SetPaymentGatewayConfiguration(provider, nil)
	}), ErrPaymentGatewayChanged)
	require.NoError(t, ClearPaymentGatewayConfig(provider))
	cleared, err := PaymentGatewayDraft(provider)
	require.NoError(t, err)
	assert.Empty(t, cleared[draftKey])
	assert.Empty(t, cleared["WaffoPancakeStoreID"])
	oldOrderConfig, err := OrderPaymentGatewayConfiguration(provider, legacyOrder.TradeNo, true, false)
	require.NoError(t, err)
	assert.Equal(t, legacyDraft[draftKey], oldOrderConfig[draftKey])
	orderConfig, err := OrderPaymentGatewayConfiguration(provider, versionedOrder.TradeNo, true, false)
	require.NoError(t, err)
	assert.Equal(t, "second-pancake-key", orderConfig[draftKey])
	_, err = OrderPaymentGatewayConfiguration(PaymentProviderStripe, versionedOrder.TradeNo, true, false)
	require.ErrorIs(t, err, gorm.ErrRecordNotFound)
	require.NoError(t, initializePaymentCredentialStorage(db, true))
	require.NoError(t, initializePaymentCredentialStorage(db, false))

	// Ciphertext is bound to its option and fails closed even on a live reload.
	require.NoError(t, db.Model(&paymentCredentialOption{}).Where("name = ?", "EpayKey").Update("ciphertext", stripe.Ciphertext).Error)
	require.NoError(t, LoadOptionsFromDatabase())
	assert.Empty(t, *paymentCredentialOptionValues["EpayKey"])
	assert.Equal(t, "stripe-new-secret", *paymentCredentialOptionValues["StripeApiSecret"], "another provider remains usable")
	require.NoError(t, db.Transaction(func(tx *gorm.DB) error {
		return ClearPaymentCredentialOptionsTx(tx, []string{"EpayKey"})
	}))
	require.NoError(t, RefreshPaymentCredentialOptions())
	assert.Empty(t, *paymentCredentialOptionValues["EpayKey"])
	assert.Equal(t, "stripe-new-secret", *paymentCredentialOptionValues["StripeApiSecret"])

	for _, unusableKey := range []string{"", "invalid-base64", base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{3}, 32))} {
		t.Setenv("PAYMENT_CREDENTIAL_KEY", unusableKey)
		require.NoError(t, initializePaymentCredentialStorage(db, true))
		require.NoError(t, initializePaymentCredentialStorage(db, false))
		_, err = GetAlipayDirectCredentials(40)
		require.True(t, IsPaymentCredentialUnavailable(err))
	}

	// An unreadable active configuration cannot accept new orders, but its
	// administrator can clear the draft without decrypting historical revisions.
	t.Setenv("PAYMENT_CREDENTIAL_KEY", rootKey)
	require.NoError(t, UpdateOption(draftKey, "old-activation-key"))
	lostDraft, err := PaymentGatewayDraft(provider)
	require.NoError(t, err)
	require.NoError(t, SetPaymentGatewayConfiguration(provider, lostDraft))
	lostActive, err := PaymentGatewayActiveConfiguration(provider)
	require.NoError(t, err)
	lostOrder := TopUp{TradeNo: "lost-credential-pancake", PaymentProvider: provider}
	require.NoError(t, lostOrder.InsertGatewayOrder(lostActive.RevisionID))
	t.Setenv("PAYMENT_CREDENTIAL_KEY", "")
	unavailable, err := PaymentGatewayActiveConfiguration(provider)
	require.True(t, IsPaymentCredentialUnavailable(err))
	assert.Zero(t, unavailable.RevisionID)
	blocked := TopUp{TradeNo: "unavailable-credential-pancake", PaymentProvider: provider}
	require.ErrorIs(t, blocked.InsertGatewayOrder(lostActive.RevisionID), ErrPaymentGatewayUnavailable)
	require.NoError(t, ClearPaymentGatewayConfig(provider))
	require.NoError(t, db.Take(&lostOrder, lostOrder.Id).Error)
	assert.Equal(t, lostActive.RevisionID, lostOrder.PaymentCredentialRevisionID)
	legacyConfig, err := OrderPaymentGatewayConfiguration(provider, legacyOrder.TradeNo, true, false)
	require.True(t, IsPaymentCredentialUnavailable(err))
	assert.Empty(t, legacyConfig)
	t.Setenv("PAYMENT_CREDENTIAL_KEY", base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{3}, 32)))
	require.NoError(t, UpdateOption(draftKey, "replacement-key"))
	_, err = PaymentGatewayActiveConfiguration(provider)
	require.ErrorIs(t, err, ErrPaymentGatewayUnavailable, "saving is not activation")
	replacement, err := PaymentGatewayDraft(provider)
	require.NoError(t, err)
	require.NoError(t, SetPaymentGatewayConfiguration(provider, replacement))
	_, err = OrderPaymentGatewayConfiguration(provider, lostOrder.TradeNo, true, false)
	require.True(t, IsPaymentCredentialUnavailable(err), "old orders must never use the new key")
	t.Setenv("PAYMENT_CREDENTIAL_KEY", rootKey)
	oldConfig, err := OrderPaymentGatewayConfiguration(provider, lostOrder.TradeNo, true, false)
	require.NoError(t, err)
	assert.Equal(t, "old-activation-key", oldConfig[draftKey])

	merchantInput := AlipayDirectMerchantInput{
		AlipayDirectMerchant: AlipayDirectMerchant{Alias: "Payment recovery", AppId: "1234", SellerId: "5678", Enabled: true, Mode: AlipayDirectModeQR},
		PrivateKey:           "original-merchant-private", AlipayPublicKey: "original-merchant-public",
	}
	merchant, err := SaveAlipayDirectMerchant(0, merchantInput)
	require.NoError(t, err)
	oldRevisionID := merchant.RevisionId
	directOrder := AlipayDirectOrder{TradeNo: "direct-payment-recovery", UserId: 1, RequestHash: "direct-recovery", MerchantId: merchant.Id, RevisionId: oldRevisionID, Status: AlipayDirectStatusPending}
	require.NoError(t, db.Create(&directOrder).Error)
	t.Setenv("PAYMENT_CREDENTIAL_KEY", base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{3}, 32)))
	available, err := HasAvailableAlipayDirectMerchant()
	require.NoError(t, err)
	assert.False(t, available)
	merchants, err := ListAlipayDirectMerchants()
	require.NoError(t, err)
	require.Len(t, merchants, 1)
	assert.True(t, merchants[0].CredentialUnavailable)
	assert.False(t, merchants[0].Enabled)
	merchantInput.PrivateKey, merchantInput.AlipayPublicKey = "replacement-merchant-private", "replacement-merchant-public"
	merchant, err = SaveAlipayDirectMerchant(merchant.Id, merchantInput)
	require.NoError(t, err)
	assert.False(t, merchant.Enabled, "replacing inaccessible credentials requires a separate enable")
	assert.NotEqual(t, oldRevisionID, merchant.RevisionId)
	merchantInput.PrivateKey, merchantInput.AlipayPublicKey = "", ""
	_, err = SaveAlipayDirectMerchant(merchant.Id, merchantInput)
	require.NoError(t, err)
	available, err = HasAvailableAlipayDirectMerchant()
	require.NoError(t, err)
	assert.True(t, available)
	require.NoError(t, db.Take(&directOrder, directOrder.Id).Error)
	assert.Equal(t, oldRevisionID, directOrder.RevisionId)
	_, err = GetAlipayDirectCredentials(directOrder.RevisionId)
	require.True(t, IsPaymentCredentialUnavailable(err))
	t.Setenv("PAYMENT_CREDENTIAL_KEY", rootKey)
	oldDirect, err := GetAlipayDirectCredentials(directOrder.RevisionId)
	require.NoError(t, err)
	assert.Equal(t, "original-merchant-private", oldDirect.PrivateKey)
}

func TestAlipayDirectDatabaseMatrix(t *testing.T) {
	for _, dialect := range []string{"sqlite", "mysql", "postgres"} {
		t.Run(dialect, func(t *testing.T) {
			dsn := "local"
			oldPath := common.SQLitePath
			switch dialect {
			case "mysql":
				dsn = os.Getenv("TEST_ALIPAY_MYSQL_DSN")
				if dsn == "" {
					t.Skip("dedicated TEST_ALIPAY_MYSQL_DSN is not configured")
				}
				config, err := mysqlDriver.ParseDSN(dsn)
				require.NoError(t, err)
				require.Equal(t, "alipay_verify", config.DBName, "only the dedicated alipay_verify database is supported")
			case "postgres":
				dsn = os.Getenv("TEST_ALIPAY_POSTGRES_DSN")
				if dsn == "" {
					t.Skip("dedicated TEST_ALIPAY_POSTGRES_DSN is not configured")
				}
				config, err := url.Parse(dsn)
				require.NoError(t, err)
				require.Equal(t, "/alipay_verify", config.Path, "only the dedicated alipay_verify database is supported")
				require.Empty(t, config.Query().Get("dbname"))
			case "sqlite":
				common.SQLitePath = filepath.Join(t.TempDir(), "alipay.db") + "?_pragma=busy_timeout(5000)&_pragma=journal_mode(WAL)&_pragma=synchronous(NORMAL)"
			}
			t.Setenv("ALIPAY_TEST_DSN", dsn)
			t.Setenv("PAYMENT_CREDENTIAL_KEY", base64.StdEncoding.EncodeToString(make([]byte, 32)))
			db, dbType, err := chooseDB("ALIPAY_TEST_DSN", false)
			require.NoError(t, err)
			db = db.Session(&gorm.Session{Logger: gormlogger.Default.LogMode(gormlogger.Silent)})
			sqlDB, err := db.DB()
			require.NoError(t, err)
			oldDB, oldLog, oldType, oldLogType := DB, LOG_DB, common.MainDatabaseType(), common.LogDatabaseType()
			oldRedis := common.RedisEnabled
			DB, LOG_DB, common.RedisEnabled = db, db, false
			common.SetMainDatabaseType(dbType)
			common.SetLogDatabaseType(dbType)
			initCol()
			t.Cleanup(func() {
				DB, LOG_DB, common.SQLitePath, common.RedisEnabled = oldDB, oldLog, oldPath, oldRedis
				common.SetMainDatabaseType(oldType)
				common.SetLogDatabaseType(oldLogType)
				initCol()
				assert.NoError(t, sqlDB.Close())
			})
			var version string
			versionQuery := "SELECT version()"
			if dialect == "sqlite" {
				versionQuery = "SELECT sqlite_version()"
			}
			require.NoError(t, db.Raw(versionQuery).Scan(&version).Error)
			t.Logf("database version: %s", version)

			require.NoError(t, migrateDB())
			// Recreate the pre-feature shape for the two tables that are extended
			// and verify that representative persisted rows survive the upgrade.
			preFeatureReceipt := PaymentReceipt{TradeNo: "prior-release-receipt", OrderKind: "wallet", UserID: 7,
				PaymentProvider: PaymentProviderEpay, PaymentMethod: "alipay", Amount: "2", Currency: "CNY", Source: "verified", VerifiedAt: 1, PaidAt: 1}
			require.NoError(t, db.Where("trade_no = ?", preFeatureReceipt.TradeNo).Delete(&PaymentReceipt{}).Error)
			require.NoError(t, db.Migrator().DropColumn(&PaymentReceipt{}, "PaidOrderAmount"))
			require.NoError(t, db.Migrator().DropColumn(&PaymentReceipt{}, "BuyerPayAmount"))
			require.NoError(t, db.Migrator().DropColumn(&UserSubscription{}, "PurchasedPlanSnapshot"))
			require.NoError(t, db.Omit("PaidOrderAmount", "BuyerPayAmount").Create(&preFeatureReceipt).Error)
			// Upgrade an Alipay configuration and pending order from before scheduled queries and archival.
			require.NoError(t, db.Migrator().DropColumn(&AlipayDirectMerchant{}, "Archived"))
			legacyMerchants := []AlipayDirectMerchant{
				{Alias: "prior production", AppId: "110", SellerId: "210", Enabled: true, Mode: AlipayDirectModePage, SellerBudgetId: 1},
				{Alias: "prior sandbox", AppId: "110", SellerId: "210", Sandbox: true, Mode: AlipayDirectModePage, SellerBudgetId: 2},
			}
			require.NoError(t, db.Omit("Archived").Create(&legacyMerchants).Error)
			require.NoError(t, db.Migrator().DropColumn(&AlipayDirectSettings{}, "QueryDelayMinutes"))
			require.NoError(t, db.Migrator().DropColumn(&AlipayDirectOrder{}, "CheckLeaseUntil"))
			require.NoError(t, db.Migrator().DropColumn(&AlipayDirectOrder{}, "PaidVerifiedAt"))
			legacySettings := AlipayDirectSettings{Id: 1, Price: "6", MinTopUp: 2}
			require.NoError(t, db.Where("id = ?", 1).Delete(&AlipayDirectSettings{}).Error)
			require.NoError(t, db.Omit("QueryDelayMinutes").Create(&legacySettings).Error)
			legacyOrder := AlipayDirectOrder{TradeNo: "prior-alipay-order", RequestHash: "prior-request", Status: AlipayDirectStatusPending}
			require.NoError(t, db.Omit("CheckLeaseUntil", "PaidVerifiedAt").Create(&legacyOrder).Error)
			require.NoError(t, migrateDB())
			require.NoError(t, migrateDB())
			migratedSettings, err := GetAlipayDirectSettings()
			require.NoError(t, err)
			assert.Equal(t, "6", migratedSettings.Price)
			assert.Equal(t, 5, migratedSettings.EffectiveQueryDelayMinutes())
			for _, prior := range legacyMerchants {
				current, err := GetAlipayDirectMerchant(prior.Id)
				require.NoError(t, err)
				assert.Equal(t, prior, *current, "existing merchants default to unarchived")
			}
			assert.True(t, db.Migrator().HasIndex(&AlipayDirectMerchant{}, "idx_alipay_direct_merchants_seller_id"))
			duplicateMerchant := legacyMerchants[0]
			duplicateMerchant.Id = 0
			require.Error(t, db.Create(&duplicateMerchant).Error, "app identities stay unique per environment")
			recorder := &migrationSQLRecorder{}
			require.NoError(t, db.Session(&gorm.Session{Logger: recorder}).AutoMigrate(&AlipayDirectMerchant{}))
			assert.Empty(t, recorder.schemaMutations())
			due, err := ListAlipayDirectOrdersForReconciliation(common.GetTimestamp(), 20)
			require.NoError(t, err)
			require.Len(t, due, 1)
			assert.Equal(t, legacyOrder.TradeNo, due[0].TradeNo)
			var migratedReceipt PaymentReceipt
			require.NoError(t, db.Take(&migratedReceipt, preFeatureReceipt.ID).Error)
			assert.Equal(t, preFeatureReceipt, migratedReceipt)
			t.Cleanup(func() { assert.NoError(t, db.Delete(&PaymentReceipt{}, preFeatureReceipt.ID).Error) })
			for _, table := range []any{&AlipayDirectOrder{}, &AlipayDirectCredentials{}, &AlipayDirectMerchant{}, &alipayDirectSellerBudget{}, &AlipayDirectSettings{}} {
				require.NoError(t, db.Session(&gorm.Session{AllowGlobalUpdate: true}).Delete(table).Error)
				t.Cleanup(func() { assert.NoError(t, db.Session(&gorm.Session{AllowGlobalUpdate: true}).Delete(table).Error) })
			}
			require.NoError(t, db.Where("id = ?", 1).FirstOrCreate(&UserAnnualLevelEpoch{ID: 1}).Error)
			settings := AlipayDirectSettings{Enabled: true, Price: "7", MinTopUp: 1}
			require.NoError(t, SaveAlipayDirectSettings(settings))
			wallet := creditCoreUser(t, "alipay-wallet")
			defer db.Unscoped().Delete(&wallet)
			buyer := creditCoreUser(t, "alipay-plan")
			defer db.Unscoped().Delete(&buyer)
			for _, table := range []any{&TopUp{}, &SubscriptionOrder{}, &UserSubscription{}, &UserCreditPurchase{}, &PaymentReceipt{}} {
				t.Cleanup(func() { assert.NoError(t, db.Where("user_id IN ?", []int{wallet.Id, buyer.Id}).Delete(table).Error) })
			}

			qrInput := AlipayDirectMerchantInput{AlipayDirectMerchant: AlipayDirectMerchant{Alias: "qr", AppId: "101", SellerId: "201", Enabled: true, Mode: AlipayDirectModeQR,
				DailyLimitFen: 1000}, PrivateKey: "fixture-private-key", AlipayPublicKey: "fixture-public-key"}
			qr, err := SaveAlipayDirectMerchant(0, qrInput)
			require.NoError(t, err)
			available, err := HasAvailableAlipayDirectMerchant()
			require.NoError(t, err)
			assert.True(t, available)
			sharedInput := qrInput
			sharedInput.AppId, sharedInput.Alias, sharedInput.Priority = "102", "qr-shared", 1
			shared, err := SaveAlipayDirectMerchant(0, sharedInput)
			require.NoError(t, err)
			t.Run("unused merchant deletion", func(t *testing.T) {
				unusedInput := sharedInput
				unusedInput.AppId, unusedInput.Alias = "104", "unused"
				unused, err := SaveAlipayDirectMerchant(0, unusedInput)
				require.NoError(t, err)
				unusedInput.PrivateKey = "second-unused-fixture-key"
				rotated, err := SaveAlipayDirectMerchant(unused.Id, unusedInput)
				require.NoError(t, err)
				archived, err := DeleteAlipayDirectMerchant(unused.Id)
				require.NoError(t, err)
				assert.False(t, archived)
				_, err = GetAlipayDirectMerchant(unused.Id)
				require.ErrorIs(t, err, gorm.ErrRecordNotFound)
				for _, revisionID := range []int{unused.RevisionId, rotated.RevisionId} {
					_, err = GetAlipayDirectCredentials(revisionID)
					require.ErrorIs(t, err, gorm.ErrRecordNotFound)
				}
				_, err = RestoreAlipayDirectMerchant(unused.Id)
				require.ErrorIs(t, err, ErrAlipayDirectMerchantNotFound)
				var budget alipayDirectSellerBudget
				require.NoError(t, db.Take(&budget, shared.SellerBudgetId).Error)
				assert.Equal(t, shared.SellerBudgetId, unused.SellerBudgetId)
				assert.EqualValues(t, 1000, budget.DailyLimitFen)
			})
			pageInput := qrInput
			pageInput.AppId, pageInput.SellerId, pageInput.Alias, pageInput.Mode = "103", "202", "page", AlipayDirectModePage
			page, err := SaveAlipayDirectMerchant(0, pageInput)
			require.NoError(t, err)
			sandboxInput := pageInput
			sandboxInput.Sandbox, sandboxInput.Alias = true, "sandbox"
			sandbox, err := SaveAlipayDirectMerchant(0, sandboxInput)
			require.NoError(t, err)
			settingsQuote := AlipayDirectOrderInput{UserId: wallet.Id, Kind: AlipayDirectKindWallet, InputAmount: 2, AmountFen: 600, WalletAmount: 2, WalletQuota: 50,
				Price: settings.Price, MinTopUp: settings.MinTopUp, ExpiresAt: common.GetTimestamp() + 120,
				NotifyURL: "https://example.invalid/notify", ReturnURL: "https://example.invalid/return"}
			firstIn, secondIn := settingsQuote, settingsQuote
			firstIn.RequestKey, secondIn.RequestKey = "first", "second"
			var orders [2]*AlipayDirectOrder
			var errs [2]error
			var wg sync.WaitGroup
			wg.Go(func() { orders[0], errs[0] = ReserveAlipayDirectOrder(firstIn) })
			wg.Go(func() { orders[1], errs[1] = ReserveAlipayDirectOrder(secondIn) })
			wg.Wait()
			require.NoError(t, errs[0])
			require.NoError(t, errs[1])
			if orders[0].MerchantId != qr.Id {
				orders[0], orders[1], firstIn, secondIn = orders[1], orders[0], secondIn, firstIn
			}
			first, second := orders[0], orders[1]
			assert.Equal(t, qr.Id, first.MerchantId)
			assert.Equal(t, page.Id, second.MerchantId, "a second app cannot bypass the seller cap")
			merchants, err := ListAlipayDirectMerchants()
			require.NoError(t, err)
			for _, merchant := range merchants {
				if merchant.Sandbox {
					assert.Zero(t, merchant.PendingFen)
				} else {
					assert.EqualValues(t, 600, merchant.PendingFen)
				}
				assert.EqualValues(t, 1000, merchant.DailyLimitFen)
			}
			duplicate := *first
			duplicate.Id, duplicate.TradeNo = 0, "duplicate-request-key"
			assert.Error(t, db.Create(&duplicate).Error)
			firstDue := first.CreatedAt + 5*60
			assert.Equal(t, firstDue, first.NextCheckAt)
			due, err = ListAlipayDirectOrdersForReconciliation(firstDue-1, 20)
			require.NoError(t, err)
			assert.Empty(t, due)
			claimed, err := ClaimAlipayDirectManualQuery(first, first.CreatedAt)
			require.NoError(t, err)
			assert.True(t, claimed, "a manual query can run before the first automatic query")
			claimed, err = ClaimAlipayDirectManualQuery(first, first.CreatedAt)
			require.NoError(t, err)
			assert.False(t, claimed)
			settings.QueryDelayMinutes = 12
			require.NoError(t, SaveAlipayDirectSettings(settings))
			settings.QueryDelayMinutes = 0 // An older caller can update other settings without resetting the delay.
			require.NoError(t, SaveAlipayDirectSettings(settings))
			due, err = ListAlipayDirectOrdersForReconciliation(firstDue, 20)
			require.NoError(t, err)
			require.NotEmpty(t, due)
			assert.Equal(t, first.TradeNo, due[0].TradeNo)
			claimed, err = ScheduleAlipayDirectOrderCheck(first, firstDue, firstDue+60)
			require.NoError(t, err)
			assert.True(t, claimed)
			claimed, err = ClaimAlipayDirectManualQuery(first, firstDue)
			require.NoError(t, err)
			assert.False(t, claimed, "manual and automatic queries share a lease")
			claimed, err = ScheduleAlipayDirectOrderCheck(first, firstDue, firstDue+60)
			require.NoError(t, err)
			assert.False(t, claimed)
			require.NoError(t, SaveAlipayDirectQRCode(first.TradeNo, "https://example.invalid/alipay-qr"))
			require.ErrorIs(t, ManualCompleteTopUp(first.TradeNo, ""), ErrPaymentMethodMismatch)
			qrInput.PrivateKey = "rotated-fixture-key"
			updated, err := SaveAlipayDirectMerchant(qr.Id, qrInput)
			require.NoError(t, err)
			assert.NotEqual(t, qr.RevisionId, updated.RevisionId)
			credentials, err := GetAlipayDirectCredentials(first.RevisionId)
			require.NoError(t, err)
			assert.Equal(t, "fixture-private-key", credentials.PrivateKey)
			json, err := common.Marshal(credentials)
			require.NoError(t, err)
			assert.NotContains(t, string(json), "fixture")
			firstIn.Price, firstIn.AmountFen, firstIn.ExpiresAt = "8", 630, 0
			replayed, err := ReserveAlipayDirectOrder(firstIn)
			require.NoError(t, err)
			assert.Equal(t, first.TradeNo, replayed.TradeNo)
			firstIn.InputAmount++
			_, err = ReserveAlipayDirectOrder(firstIn)
			require.ErrorIs(t, err, ErrAlipayDirectConflict)
			stale := settingsQuote
			stale.RequestKey, stale.Price = "stale-quote", "8"
			_, err = ReserveAlipayDirectOrder(stale)
			require.ErrorIs(t, err, ErrAlipayDirectConflict)
			third := settingsQuote
			third.RequestKey = "third"
			// A locally expired checkout remains payable and reserves its full amount.
			require.NoError(t, db.Model(first).Update("expires_at", first.CreatedAt-1).Error)
			_, err = ReserveAlipayDirectOrder(third)
			require.ErrorIs(t, err, ErrAlipayDirectUnavailable)
			require.NoError(t, CloseAlipayDirectOrder(first.TradeNo))
			thirdOrder, err := ReserveAlipayDirectOrder(third)
			require.NoError(t, err)
			assert.Equal(t, qr.Id, thirdOrder.MerchantId)

			archived, err := DeleteAlipayDirectMerchant(qr.Id)
			require.NoError(t, err)
			require.True(t, archived)
			fallback := settingsQuote
			fallback.RequestKey, fallback.AmountFen = "archive-fallback", 100
			routed, err := ReserveAlipayDirectOrder(fallback)
			require.NoError(t, err)
			assert.Equal(t, shared.Id, routed.MerchantId)
			require.NoError(t, CloseAlipayDirectOrder(routed.TradeNo))
			archiveAttempt := qrInput
			archiveAttempt.Alias, archiveAttempt.DailyLimitFen = "changed", 10
			_, err = SaveAlipayDirectMerchant(qr.Id, archiveAttempt)
			require.ErrorIs(t, err, ErrAlipayDirectMerchantArchived)
			merchants, err = ListAlipayDirectMerchants()
			require.NoError(t, err)
			require.NotEmpty(t, merchants)
			assert.Equal(t, qr.Id, merchants[0].Id)
			assert.True(t, merchants[0].Archived)
			assert.False(t, merchants[0].Enabled)
			assert.Equal(t, qr.Alias, merchants[0].Alias)
			assert.Equal(t, updated.RevisionId, merchants[0].RevisionId)
			assert.EqualValues(t, 1000, merchants[0].DailyLimitFen)
			credentials, err = GetAlipayDirectCredentials(first.RevisionId)
			require.NoError(t, err)
			assert.Equal(t, "fixture-private-key", credentials.PrivateKey)

			fact := AlipayDirectPaymentFact{AppId: first.AppId, SellerId: first.SellerId,
				AmountFen: first.AmountFen, ProviderTradeNo: "202603040000000001", PaidAt: first.CreatedAt,
				Source: PaymentReceiptSourceVerifiedQuery, EventID: "signed-id"}
			withoutPaidTime := fact
			withoutPaidTime.PaidAt = 0
			require.ErrorIs(t, RecordAlipayDirectPayment(first.TradeNo, withoutPaidTime), ErrAlipayDirectInvalidFact)
			require.NoError(t, RecordAlipayDirectPayment(first.TradeNo, fact))
			callbackFact := fact
			callbackFact.Source = PaymentReceiptSourceVerifiedCallback
			callbackFact.PaidAt++
			require.NoError(t, RecordAlipayDirectPayment(first.TradeNo, callbackFact))
			require.NoError(t, db.Model(&wallet).Update("quota", common.MaxWalletQuota).Error)
			require.ErrorIs(t, DeliverAlipayDirectOrder(first.TradeNo), ErrTopUpQuotaLimitExceeded)
			paid, err := GetAlipayDirectOrder(first.TradeNo)
			require.NoError(t, err)
			assert.Equal(t, AlipayDirectStatusPaid, paid.Status)
			assert.True(t, paid.NeedsReview)
			assert.NotZero(t, paid.ClosedAt)
			var receipt PaymentReceipt
			require.NoError(t, db.Take(&receipt, "trade_no = ?", first.TradeNo).Error)
			assert.Empty(t, receipt.Amount)
			assert.Equal(t, "6", receipt.PaidOrderAmount)
			assert.Equal(t, PaymentReceiptSourceVerifiedQuery, receipt.Source)
			assert.Equal(t, fact.PaidAt, receipt.PaidAt)
			callbackFact.ProviderTradeNo = "202603040000000099"
			require.ErrorIs(t, RecordAlipayDirectPayment(first.TradeNo, callbackFact), ErrAlipayDirectConflict)
			fact.ReceiptAmount, fact.BuyerPayAmount = "5.90", "5.95"
			require.NoError(t, RecordAlipayDirectPayment(first.TradeNo, fact))
			otherFact := fact
			otherFact.AppId, otherFact.SellerId = second.AppId, second.SellerId
			otherFact.PaidAt = second.CreatedAt
			require.ErrorIs(t, RecordAlipayDirectPayment(second.TradeNo, otherFact), ErrAlipayDirectConflict)
			require.NoError(t, db.Model(&wallet).Update("quota", 0).Error)
			require.NoError(t, DeliverAlipayDirectOrder(first.TradeNo))
			require.NoError(t, DeliverAlipayDirectOrder(first.TradeNo))
			require.NoError(t, db.Take(&wallet, wallet.Id).Error)
			assert.Equal(t, 50, wallet.Quota)
			var purchase UserCreditPurchase
			require.NoError(t, db.Take(&purchase, "user_id = ? AND source_kind = ?", wallet.Id, "topup").Error)
			assert.Equal(t, 50, purchase.CreditedQuota)
			principal, err := historicalUserPurchaseQuota(db, wallet.Id, "", 0)
			require.NoError(t, err)
			assert.Equal(t, 50, principal)
			_, err = GetUserReferralPurchaseRefundTarget(int64(purchase.SourceID))
			require.NoError(t, err)
			day := time.Unix(fact.PaidAt, 0).UTC().Format("2006-01-02")
			var report UserOperationsOverview
			require.NoError(t, populateUserOperationsPayments(&report, map[string]*UserOperationsDay{day: {}}, fact.PaidAt, fact.PaidAt+1, time.UTC))
			require.Len(t, report.Payments, 1)
			assert.Equal(t, PaymentReceiptSourceVerifiedQuery, report.Payments[0].Evidence)
			require.NotNil(t, report.Payments[0].VerifiedAmount)
			assert.InDelta(t, 5.90, *report.Payments[0].VerifiedAmount, 0.001)
			require.NoError(t, RecordAlipayDirectRefund(first.TradeNo, fact, 400))
			require.NoError(t, RecordAlipayDirectRefund(first.TradeNo, fact, 200))
			delivered, err := GetAlipayDirectOrder(first.TradeNo)
			require.NoError(t, err)
			assert.Equal(t, AlipayDirectStatusDelivered, delivered.Status)
			assert.EqualValues(t, 400, delivered.RefundFen)
			matches, err := ListAlipayDirectOrders(qr.Id, "review", fact.ProviderTradeNo, 5)
			require.NoError(t, err)
			require.Len(t, matches, 1)
			assert.Equal(t, first.TradeNo, matches[0].TradeNo)
			merchants, err = ListAlipayDirectMerchants()
			require.NoError(t, err)
			for _, merchant := range merchants {
				if merchant.SellerId == first.SellerId && !merchant.Sandbox {
					assert.EqualValues(t, 1200, merchant.UsedTodayFen, "a late same-day payment and another pending order both reserve the budget")
				}
			}
			differentDay := alipayDirectDayStart(common.GetTimestamp()) - 1
			require.NoError(t, db.Model(delivered).Update("paid_at", differentDay).Error)
			merchants, err = ListAlipayDirectMerchants()
			require.NoError(t, err)
			for _, merchant := range merchants {
				if merchant.SellerId == first.SellerId && !merchant.Sandbox {
					assert.EqualValues(t, 600, merchant.UsedTodayFen, "a previous-day payment does not release a current pending reservation")
				}
			}
			require.NoError(t, db.Model(delivered).Update("paid_at", fact.PaidAt).Error)

			plan := SubscriptionPlan{Title: "Original", Currency: "USD", PriceAmount: 2, DurationUnit: SubscriptionDurationDay,
				DurationValue: 3, Enabled: true, TotalAmount: 60, MaxPurchasePerUser: 1, QuotaResetPeriod: SubscriptionResetDaily}
			require.NoError(t, db.Create(&plan).Error)
			defer db.Delete(&plan)
			basis := decimal.NewFromInt(2)
			subIn := AlipayDirectOrderInput{UserId: buyer.Id, RequestKey: "subscription", Kind: AlipayDirectKindSubscription, PlanId: plan.Id,
				AmountFen: 350, PreferPage: true, RewardBasisUSD: &basis, ExpiresAt: common.GetTimestamp() + 120, Price: settings.Price, MinTopUp: settings.MinTopUp,
				NotifyURL: settingsQuote.NotifyURL, ReturnURL: settingsQuote.ReturnURL}
			sub, err := ReserveAlipayDirectOrder(subIn)
			require.NoError(t, err)
			assert.Equal(t, page.Id, sub.MerchantId)
			require.ErrorIs(t, CompleteSubscriptionOrder(sub.TradeNo, "", "", ""), ErrPaymentMethodMismatch)
			subIn.RequestKey = "extra-unpaid-subscription"
			_, err = ReserveAlipayDirectOrder(subIn)
			require.Error(t, err)
			require.NoError(t, db.Model(&plan).Updates(map[string]any{"enabled": false, "title": "Replacement", "price_amount": 1000, "total_amount": 90, "quota_reset_period": SubscriptionResetNever}).Error)
			subFact := AlipayDirectPaymentFact{AppId: sub.AppId, SellerId: sub.SellerId, AmountFen: sub.AmountFen,
				ProviderTradeNo: "202603040000000002", PaidAt: sub.CreatedAt, Source: PaymentReceiptSourceVerifiedCallback}
			require.NoError(t, RecordAlipayDirectPayment(sub.TradeNo, subFact))
			require.NoError(t, DeliverAlipayDirectOrder(sub.TradeNo))
			var entitlement UserSubscription
			require.NoError(t, db.Take(&entitlement, "user_id = ?", buyer.Id).Error)
			assert.EqualValues(t, 60, entitlement.AmountTotal)
			assert.Positive(t, entitlement.NextResetTime)
			info, err := GetSubscriptionPlanInfoByUserSubscriptionId(entitlement.Id)
			require.NoError(t, err)
			assert.Equal(t, "Original", info.PlanTitle)
			var subPurchase UserCreditPurchase
			require.NoError(t, db.Take(&subPurchase, "user_id = ? AND source_kind = ?", buyer.Id, "subscription").Error)
			assert.EqualValues(t, 2*common.QuotaPerUnit, subPurchase.CreditedQuota)

			testIn := settingsQuote
			testIn.RequestKey, testIn.Sandbox, testIn.MerchantId = "sandbox", true, sandbox.Id
			testIn.NotifyURL, testIn.ReturnURL = "", ""
			testOrder, err := ReserveAlipayDirectOrder(testIn)
			require.NoError(t, err)
			assert.Equal(t, sandbox.Id, testOrder.MerchantId)
			assert.Zero(t, testOrder.WalletQuota)
			assert.Equal(t, testOrder.CreatedAt+12*60, testOrder.NextCheckAt)
			productionWithoutURLs := settingsQuote
			productionWithoutURLs.RequestKey = "no-production-callback"
			productionWithoutURLs.NotifyURL, productionWithoutURLs.ReturnURL = "", ""
			_, err = ReserveAlipayDirectOrder(productionWithoutURLs)
			require.ErrorIs(t, err, ErrAlipayDirectInvalidOrder)
			require.NoError(t, CloseAlipayDirectOrder(testOrder.TradeNo))
			archived, err = DeleteAlipayDirectMerchant(sandbox.Id)
			require.NoError(t, err)
			require.True(t, archived, "a single closed sandbox order preserves the merchant")
			blockedTest := testIn
			blockedTest.RequestKey = "archive-blocked-sandbox"
			_, err = ReserveAlipayDirectOrder(blockedTest)
			require.ErrorIs(t, err, ErrAlipayDirectUnavailable)
			credentials, err = GetAlipayDirectCredentials(testOrder.RevisionId)
			require.NoError(t, err)
			assert.True(t, credentials.Sandbox)
			testOrder, err = GetAlipayDirectOrder(testOrder.TradeNo)
			require.NoError(t, err)
			claimed, err = ClaimAlipayDirectManualQuery(testOrder, testOrder.CreatedAt)
			require.NoError(t, err)
			assert.True(t, claimed)
			testFact := AlipayDirectPaymentFact{AppId: testOrder.AppId, SellerId: testOrder.SellerId, Sandbox: true, AmountFen: testOrder.AmountFen,
				ProviderTradeNo: fact.ProviderTradeNo, Source: PaymentReceiptSourceVerifiedQuery}
			require.NoError(t, RecordAlipayDirectPayment(testOrder.TradeNo, testFact))
			paidTestOrder, err := GetAlipayDirectOrder(testOrder.TradeNo)
			require.NoError(t, err)
			claimed, err = ScheduleAlipayDirectOrderCheck(paidTestOrder, testOrder.CreatedAt, testOrder.CreatedAt+60)
			require.NoError(t, err)
			assert.True(t, claimed, "callback payment delivery is due immediately despite the query lease and initial delay")
			require.NoError(t, DeliverAlipayDirectOrder(testOrder.TradeNo))
			verifiedTestOrder, err := GetAlipayDirectOrder(testOrder.TradeNo)
			require.NoError(t, err)
			assert.Equal(t, AlipayDirectStatusDelivered, verifiedTestOrder.Status)
			assert.Zero(t, verifiedTestOrder.PaidAt, "verification time is not claimed as provider payment time")
			merchants, err = ListAlipayDirectMerchants()
			require.NoError(t, err)
			for _, merchant := range merchants {
				if merchant.Id == sandbox.Id {
					assert.Equal(t, testOrder.AmountFen, merchant.PaidTodayFen)
				}
			}
			restored, err := RestoreAlipayDirectMerchant(sandbox.Id)
			require.NoError(t, err)
			require.True(t, restored)
			currentSandbox, err := GetAlipayDirectMerchant(sandbox.Id)
			require.NoError(t, err)
			assert.False(t, currentSandbox.Archived)
			assert.False(t, currentSandbox.Enabled)
			assert.Equal(t, sandbox.Alias, currentSandbox.Alias)
			assert.Equal(t, sandbox.RevisionId, currentSandbox.RevisionId)
			_, err = ReserveAlipayDirectOrder(blockedTest)
			require.ErrorIs(t, err, ErrAlipayDirectUnavailable)
			sandboxInput.PrivateKey, sandboxInput.AlipayPublicKey = "", ""
			changedIdentity := sandboxInput
			changedIdentity.AppId = "105"
			_, err = SaveAlipayDirectMerchant(sandbox.Id, changedIdentity)
			require.ErrorContains(t, err, "Both Alipay merchant keys are required")
			changedIdentity = sandboxInput
			changedIdentity.Sandbox = false
			changedIdentity.PrivateKey, changedIdentity.AlipayPublicKey = "fixture-private-key", "fixture-public-key"
			_, err = SaveAlipayDirectMerchant(sandbox.Id, changedIdentity)
			require.ErrorIs(t, err, ErrAlipayDirectEnvironment)
			_, err = SaveAlipayDirectMerchant(sandbox.Id, sandboxInput)
			require.NoError(t, err)
			restored, err = RestoreAlipayDirectMerchant(sandbox.Id)
			require.NoError(t, err)
			assert.False(t, restored)
			currentSandbox, err = GetAlipayDirectMerchant(sandbox.Id)
			require.NoError(t, err)
			assert.True(t, currentSandbox.Enabled)
			testIn.RequestKey = "remaining-sandbox-cap"
			_, err = ReserveAlipayDirectOrder(testIn)
			require.ErrorIs(t, err, ErrAlipayDirectUnavailable, "an observed payment still consumes sandbox daily capacity")
			testFact.Source, testFact.PaidAt = PaymentReceiptSourceVerifiedCallback, testOrder.CreatedAt
			require.NoError(t, RecordAlipayDirectPayment(testOrder.TradeNo, testFact))
			verifiedTestOrder, err = GetAlipayDirectOrder(testOrder.TradeNo)
			require.NoError(t, err)
			assert.Equal(t, AlipayDirectStatusDelivered, verifiedTestOrder.Status)
			assert.Equal(t, testFact.PaidAt, verifiedTestOrder.PaidAt)
			assert.Equal(t, PaymentReceiptSourceVerifiedQuery, verifiedTestOrder.PaymentSource)
			require.ErrorIs(t, db.Take(&PaymentReceipt{}, "trade_no = ?", testOrder.TradeNo).Error, gorm.ErrRecordNotFound)
			assert.Nil(t, GetTopUpByTradeNo(testOrder.TradeNo))

			t.Run("reservation racing deletion", func(t *testing.T) {
				raceInput := pageInput
				raceInput.Sandbox, raceInput.AppId, raceInput.SellerId = true, "106", "206"
				merchant, err := SaveAlipayDirectMerchant(0, raceInput)
				require.NoError(t, err)
				request := testIn
				request.MerchantId, request.RequestKey = merchant.Id, "race-delete"
				request.ExpiresAt = common.GetTimestamp() + 120
				var archived bool
				var order *AlipayDirectOrder
				var deleteErr, reserveErr error
				var wg sync.WaitGroup
				wg.Go(func() { archived, deleteErr = DeleteAlipayDirectMerchant(merchant.Id) })
				wg.Go(func() { order, reserveErr = ReserveAlipayDirectOrder(request) })
				wg.Wait()
				require.NoError(t, deleteErr)
				if archived {
					require.NoError(t, reserveErr)
					assert.Equal(t, merchant.Id, order.MerchantId)
					_, err := GetAlipayDirectCredentials(order.RevisionId)
					require.NoError(t, err)
				} else {
					require.ErrorIs(t, reserveErr, ErrAlipayDirectUnavailable)
					_, err := GetAlipayDirectCredentials(merchant.RevisionId)
					require.ErrorIs(t, err, gorm.ErrRecordNotFound)
				}
			})
		})
	}
}
