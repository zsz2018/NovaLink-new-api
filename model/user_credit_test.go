package model

import (
	"context"
	"errors"
	"fmt"
	"math"
	"os"
	"sync"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/setting/operation_setting"
	"github.com/go-redis/redis/v8"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/mysql"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
)

// The same assertions run against real engines selected by the coordinator.
func TestUserCreditCore(t *testing.T) {
	previousDB, previousLogDB := DB, LOG_DB
	dialect := os.Getenv("TEST_USER_CREDIT_DIALECT")
	if dialect != "" && dialect != "sqlite" {
		var driver gorm.Dialector
		switch dialect {
		case "mysql":
			dsn := os.Getenv("TEST_MYSQL_DSN")
			require.NotEmpty(t, dsn)
			driver = mysql.Open(dsn)
		case "postgres":
			dsn := os.Getenv("TEST_POSTGRES_DSN")
			require.NotEmpty(t, dsn)
			// Match production's simple protocol. This fixture deliberately drops
			// and restores columns while retaining the same database connections.
			driver = postgres.New(postgres.Config{DSN: dsn, PreferSimpleProtocol: true})
		default:
			t.Fatalf("unknown test dialect %q", dialect)
		}
		db, err := gorm.Open(driver, &gorm.Config{})
		require.NoError(t, err)
		DB, LOG_DB = db, db
		dbType := common.DatabaseTypeMySQL
		if dialect == "postgres" {
			dbType = common.DatabaseTypePostgreSQL
		}
		common.SetDatabaseTypes(dbType, dbType)
		initCol()
		t.Cleanup(func() {
			sqlDB, err := db.DB()
			require.NoError(t, err)
			require.NoError(t, sqlDB.Close())
			DB, LOG_DB = previousDB, previousLogDB
			common.SetDatabaseTypes(common.DatabaseTypeSQLite, common.DatabaseTypeSQLite)
			initCol()
		})
	}
	// Existing entities use their released schemas: this feature adds no user,
	// top-up or redemption columns. Seed representative old data before adding
	// the nine operation tables, then repeat migration to prove restart safety.
	require.NoError(t, DB.AutoMigrate(&User{}, &UserSession{}, &UserAccessToken{}, &Token{}, &Log{}, &TopUp{}, &Redemption{}, &SubscriptionOrder{}))
	for _, table := range UserOperationModels() {
		require.NoError(t, DB.Migrator().DropTable(table))
	}
	// Fresh installation and repeated startup, before the released-schema upgrade.
	for range 2 {
		require.NoError(t, DB.AutoMigrate(UserOperationModels()...))
	}
	require.True(t, DB.Migrator().HasIndex(&UserQuotaAdjustmentSync{}, "OperationID"))
	for _, table := range UserOperationModels() {
		require.NoError(t, DB.Migrator().DropTable(table))
	}
	legacy := creditCoreUser(t, "credit-upgrade-fixture")
	require.NoError(t, DB.Model(&legacy).Updates(map[string]any{"quota": 123, "used_quota": 987}).Error)
	legacyTopUp := TopUp{UserId: legacy.Id, TradeNo: "credit-upgrade-paid", Amount: 100, PaymentProvider: PaymentProviderCreem, Status: common.TopUpStatusSuccess, CreateTime: 1, CompleteTime: 2}
	require.NoError(t, DB.Create(&legacyTopUp).Error)
	legacyCode := Redemption{Name: "credit-upgrade", Key: "credit-upgrade-key", Quota: 50, Status: common.RedemptionCodeStatusUsed, UsedUserId: legacy.Id, RedeemedTime: 3}
	require.NoError(t, DB.Create(&legacyCode).Error)
	require.NoError(t, DB.Delete(&legacyCode).Error)
	for range 2 {
		require.NoError(t, DB.AutoMigrate(UserOperationModels()...))
	}
	require.NoError(t, DB.Create(&UserAnnualLevelEpoch{ID: 1}).Error)
	require.True(t, DB.Migrator().HasIndex(&TopUp{}, "TradeNo"))
	require.True(t, DB.Migrator().HasIndex(&Redemption{}, "Key"))
	require.True(t, DB.Migrator().HasIndex(&UserReward{}, "RewardKey"))
	var preserved User
	require.NoError(t, DB.First(&preserved, legacy.Id).Error)
	assert.Equal(t, 123, preserved.Quota)
	assert.Equal(t, 987, preserved.UsedQuota)
	snapshot, err := GetUserCreditSnapshot(legacy.Id)
	require.NoError(t, err)
	assert.Equal(t, 150, snapshot.PurchaseQuota)
	assert.Zero(t, snapshot.NormalConsumptionQuota)
	var pending int64
	require.NoError(t, DB.Model(&UserReward{}).Count(&pending).Error)
	assert.Zero(t, pending, "upgrades never replay old purchases")
	oldSignup, oldInviter, oldInvitee, oldUnit := common.QuotaForNewUser, common.QuotaForInviter, common.QuotaForInvitee, common.QuotaPerUnit
	oldPayment := *operation_setting.GetPaymentSetting()
	common.QuotaForNewUser, common.QuotaForInviter, common.QuotaForInvitee, common.QuotaPerUnit = 20, 100, 50, 100
	payment := operation_setting.GetPaymentSetting()
	payment.ComplianceConfirmed, payment.ComplianceTermsVersion = true, operation_setting.CurrentComplianceTermsVersion
	t.Cleanup(func() {
		common.QuotaForNewUser, common.QuotaForInviter, common.QuotaForInvitee, common.QuotaPerUnit = oldSignup, oldInviter, oldInvitee, oldUnit
		*operation_setting.GetPaymentSetting() = oldPayment
	})

	t.Run("policy_mode_history", func(t *testing.T) {
		setupUserCreditCore(t)
		oldMaster := common.IsMasterNode
		common.IsMasterNode = true
		t.Cleanup(func() { common.IsMasterNode = oldMaster })
		config := DefaultUserCreditConfig()
		config.Version = 7
		config.Referral.Mode = UserReferralModeOff
		// Server-owned time is monotonic even if the clock is behind an old save.
		boundary := common.GetTimestamp() + 86400
		config.Referral.ModeEffectiveFrom = boundary
		config.Subscription.DelaySeconds = 61
		payload, err := common.Marshal(config)
		require.NoError(t, err)
		require.NoError(t, DB.Model(&UserCreditConfigRecord{}).Where("id = ?", 1).
			UpdateColumns(map[string]any{"version": config.Version, "config_json": string(payload), "referral_history_ready": false}).Error)
		for _, revision := range []struct {
			version int64
			mode    string
		}{
			{2, UserReferralModeOff}, {3, UserReferralBasisPurchase}, {4, UserReferralModeOff}, {6, UserReferralBasisConsumption},
		} {
			prior := config
			prior.Referral.Mode = revision.mode
			prior.Referral.ModeEffectiveFrom = revision.version + 100
			data, err := common.Marshal(prior)
			require.NoError(t, err)
			require.NoError(t, DB.Create(&UserLevelPolicyRevision{Version: revision.version, EffectiveAt: revision.version + 100, ConfigJSON: string(data)}).Error)
		}
		require.NoError(t, DB.Create(&UserReferralCutover{ConfigVersion: 3, FromMode: UserReferralModeOff, ToMode: UserReferralBasisPurchase, EffectiveAt: 105}).Error)
		for range 2 {
			require.NoError(t, InitUserReferralMode())
		}
		history, err := ListReferralModeHistory(0)
		require.NoError(t, err)
		assert.Equal(t, []UserReferralModeChange{
			{ConfigVersion: 4, FromMode: UserReferralBasisPurchase, ToMode: UserReferralModeOff, EffectiveAt: 104},
			{ConfigVersion: 3, FromMode: UserReferralModeOff, ToMode: UserReferralBasisPurchase, EffectiveAt: 105},
		}, history.Items)
		config, err = GetUserCreditConfig()
		require.NoError(t, err)
		config.FirstPurchase.DelaySeconds = 301
		_, err = PreviewUserCreditPolicy(config)
		require.ErrorContains(t, err, "Use whole minutes for new or changed delays")
		_, err = SaveUserCreditConfig(config)
		require.ErrorContains(t, err, "Use whole minutes for new or changed delays")
		config.FirstPurchase.DelaySeconds = 120
		draft := config
		draft.Referral.Mode = UserReferralBasisPurchase
		_, err = PreviewUserCreditPolicyWithCutover(draft, 0, 10)
		require.NoError(t, err)
		unchanged, err := ListReferralModeHistory(0)
		require.NoError(t, err)
		assert.Equal(t, history, unchanged)

		for range 12 {
			if config.Referral.Mode == UserReferralModeOff {
				config.Referral.Mode = UserReferralBasisPurchase
			} else {
				config.Referral.Mode = UserReferralModeOff
			}
			config, err = SaveUserCreditConfig(config)
			require.NoError(t, err)
		}
		config.Levels[0].Name = "Base policy"
		config, err = SaveUserCreditConfig(config)
		require.NoError(t, err)
		assert.EqualValues(t, 61, config.Subscription.DelaySeconds)
		assert.EqualValues(t, 120, config.FirstPurchase.DelaySeconds)
		history, err = ListReferralModeHistory(0)
		require.NoError(t, err)
		require.Len(t, history.Items, 10)
		assert.Equal(t, config.Version-1, history.Items[0].ConfigVersion)
		for i, change := range history.Items {
			assert.Equal(t, config.Version-1-int64(i), change.ConfigVersion)
			assert.Equal(t, boundary, change.EffectiveAt)
		}
		older, err := ListReferralModeHistory(history.NextBeforeVersion)
		require.NoError(t, err)
		require.Len(t, older.Items, 4)
		assert.EqualValues(t, 9, older.Items[0].ConfigVersion)
		assert.EqualValues(t, 3, older.Items[3].ConfigVersion)
		assert.Zero(t, older.NextBeforeVersion)
	})

	t.Run("registration_atomic_gifts", func(t *testing.T) {
		setupUserCreditCore(t)
		config, err := GetUserCreditConfig()
		require.NoError(t, err)
		now := common.GetTimestamp()
		config.Referral = UserReferralConfig{Enabled: true, Mode: UserReferralBasisConsumption, ModeEffectiveFrom: now - 1}
		config.Levels[0].ReferralPercentage = 10
		legacyPolicy, err := common.Marshal(struct {
			UserCreditConfig
			Invitation map[string]any `json:"invitation"`
		}{
			UserCreditConfig: config,
			Invitation:       map[string]any{"enabled": false, "delay_seconds": 86400},
		})
		require.NoError(t, err)
		require.NoError(t, DB.Model(&UserCreditConfigRecord{}).Where("id = ?", 1).UpdateColumn("config_json", string(legacyPolicy)).Error)
		oldEpoch := walletCommissionCutover.Swap(now - 1)
		t.Cleanup(func() { walletCommissionCutover.Store(oldEpoch) })
		inviter := creditCoreUser(t, "inviter")
		require.NoError(t, DB.Model(&inviter).Update("status", common.UserStatusDisabled).Error)
		_, err = GetUserIdByAffCode(inviter.AffCode)
		require.ErrorIs(t, err, ErrUserInvitationUnavailable)
		child := User{Username: "rejected-child"}
		err = DB.Transaction(func(tx *gorm.DB) error { return child.InsertWithTx(tx, inviter.Id) })
		require.ErrorIs(t, err, ErrUserInvitationUnavailable)
		var count int64
		require.NoError(t, DB.Model(&User{}).Where("username = ?", child.Username).Count(&count).Error)
		assert.Zero(t, count, "invalid invitation rolls back the account and profile")
		require.NoError(t, DB.Model(&inviter).Update("status", common.UserStatusEnabled).Error)
		child = User{Username: "accepted-child"}
		require.NoError(t, DB.Transaction(func(tx *gorm.DB) error { return child.InsertWithTx(tx, inviter.Id) }))
		child.FinalizeOAuthUserCreation(inviter.Id)
		child.FinalizeOAuthUserCreation(inviter.Id)
		child.FinishInsert(inviter.Id)
		require.NoError(t, DB.Model(&UserReward{}).Where("related_user_id = ? OR user_id = ?", child.Id, child.Id).Count(&count).Error)
		assert.Zero(t, count)
		assert.Equal(t, 70, getUserQuotaForPaymentGuardTest(t, child.Id))
		cache, err := GetUserCache(child.Id)
		require.NoError(t, err)
		assert.Equal(t, 70, cache.Quota)
		var profile UserCreditProfile
		require.NoError(t, DB.First(&profile, child.Id).Error)
		assert.Equal(t, 70, profile.RewardPrincipalRemaining)
		require.NoError(t, DB.First(&inviter, inviter.Id).Error)
		assert.Equal(t, 1, inviter.AffCount)
		assert.Equal(t, 100, inviter.AffQuota)
		assert.Equal(t, 100, inviter.AffHistoryQuota)

		rolledBack := User{Username: "rolled-back-gift"}
		abort := errors.New("abort outer registration transaction")
		require.ErrorIs(t, DB.Transaction(func(tx *gorm.DB) error {
			if err := rolledBack.InsertWithTx(tx, inviter.Id); err != nil {
				return err
			}
			return abort
		}), abort)
		require.NoError(t, DB.Model(&UserInvitation{}).Where("invitee_id = ?", rolledBack.Id).Count(&count).Error)
		assert.Zero(t, count)
		require.NoError(t, DB.First(&inviter, inviter.Id).Error)
		assert.Equal(t, 1, inviter.AffCount)
		assert.Equal(t, 100, inviter.AffQuota)

		reserved, err := ReserveWalletUsage(child.Id, "spend-registration-and-invitation-gifts", 70)
		require.NoError(t, err)
		require.True(t, reserved)
		require.NoError(t, SettleWalletUsage(child.Id, "spend-registration-and-invitation-gifts", 70))
		assert.Zero(t, getUserQuotaForPaymentGuardTest(t, child.Id))
		require.NoError(t, DB.Model(&UserReferralReward{}).Where("user_id = ?", inviter.Id).Count(&count).Error)
		assert.Zero(t, count, "spending invitation gifts never earns commission")
	})

	t.Run("registration_gift_amounts", func(t *testing.T) {
		for _, tc := range []struct {
			name                             string
			inviterQuota, inviteeQuota       int
			compliance                       bool
			inviterAtCap, inviteeAtCap       bool
			expectedInviter, expectedInvitee int
		}{
			{name: "zero amounts", compliance: true},
			{name: "inviter only", inviterQuota: 100, compliance: true, expectedInviter: 100},
			{name: "invitee only", inviteeQuota: 50, compliance: true, expectedInvitee: 50},
			{name: "compliance required", inviterQuota: 100, inviteeQuota: 50},
			{name: "inviter cap", inviterQuota: 100, inviteeQuota: 50, compliance: true, inviterAtCap: true, expectedInviter: common.MaxWalletQuota, expectedInvitee: 50},
			{name: "invitee cap", inviterQuota: 100, inviteeQuota: 50, compliance: true, inviteeAtCap: true, expectedInviter: 100},
		} {
			t.Run(tc.name, func(t *testing.T) {
				setupUserCreditCore(t)
				setting := operation_setting.GetPaymentSetting()
				previous := setting.ComplianceConfirmed
				oldSignup, oldInviter, oldInvitee := common.QuotaForNewUser, common.QuotaForInviter, common.QuotaForInvitee
				setting.ComplianceConfirmed = tc.compliance
				common.QuotaForInviter, common.QuotaForInvitee = tc.inviterQuota, tc.inviteeQuota
				t.Cleanup(func() {
					setting.ComplianceConfirmed = previous
					common.QuotaForNewUser, common.QuotaForInviter, common.QuotaForInvitee = oldSignup, oldInviter, oldInvitee
				})
				inviter := creditCoreUser(t, "gift-inviter")
				if tc.inviterAtCap {
					require.NoError(t, DB.Model(&inviter).Updates(map[string]any{"aff_quota": common.MaxWalletQuota, "aff_history": common.MaxWalletQuota}).Error)
				}
				if tc.inviteeAtCap {
					common.QuotaForNewUser = common.MaxWalletQuota
				}
				child := User{Username: "gift-child"}
				require.NoError(t, child.Insert(inviter.Id))
				assert.Equal(t, inviter.Id, child.InviterId)
				assert.Equal(t, common.QuotaForNewUser+tc.expectedInvitee, getUserQuotaForPaymentGuardTest(t, child.Id))
				require.NoError(t, DB.First(&inviter, inviter.Id).Error)
				assert.Equal(t, 1, inviter.AffCount)
				assert.Equal(t, tc.expectedInviter, inviter.AffQuota)
				assert.Equal(t, tc.expectedInviter, inviter.AffHistoryQuota)
			})
		}
	})

	t.Run("relationships ignore historical limits age email and holds", func(t *testing.T) {
		setupUserCreditCore(t)
		inviter := creditCoreUser(t, "unlimited-owner")
		// A corrupt reward policy must not disable an otherwise valid invitation.
		require.NoError(t, DB.Where(UserCreditConfigRecord{ID: 1}).Assign(UserCreditConfigRecord{ConfigJSON: "invalid json"}).FirstOrCreate(&UserCreditConfigRecord{}).Error)
		require.NoError(t, DB.Model(&inviter).Updates(map[string]any{"aff_count": common.MaxQuota, "created_at": common.GetTimestamp()}).Error)
		require.NoError(t, DB.Create(&UserRiskState{UserID: inviter.Id, Blocked: true, Score: 100, Reasons: "archived"}).Error)
		for _, name := range []string{"first", "second"} {
			id, err := GetUserIdByAffCode(inviter.AffCode)
			require.NoError(t, err)
			assert.Equal(t, inviter.Id, id)
			child := User{Username: "unlimited-" + name}
			require.NoError(t, DB.Transaction(func(tx *gorm.DB) error { return child.InsertWithTx(tx, inviter.Id) }))
			assert.Equal(t, 70, getUserQuotaForPaymentGuardTest(t, child.Id))
		}
		require.NoError(t, DB.First(&inviter, inviter.Id).Error)
		assert.Equal(t, common.MaxQuota, inviter.AffCount, "a saturated counter must not become an invitation cap")
		assert.Equal(t, 200, inviter.AffQuota)
		require.NoError(t, DB.Delete(&inviter).Error)
		_, err := GetUserIdByAffCode(inviter.AffCode)
		require.ErrorIs(t, err, ErrUserInvitationUnavailable)
	})

	t.Run("legacy_invitation_due_dates_and_holds", func(t *testing.T) {
		setupUserCreditCore(t)
		inviter := creditCoreUser(t, "early-inviter")
		child := creditCoreUser(t, "early-child")
		require.NoError(t, DB.Model(&child).Updates(map[string]any{"quota": 20, "inviter_id": inviter.Id}).Error)
		require.NoError(t, DB.Create(&UserInvitation{InviterID: inviter.Id, InviteeID: child.Id, CreatedAt: common.GetTimestamp()}).Error)
		require.NoError(t, DB.Create(&UserCreditProfile{UserID: child.Id, RewardPrincipalRemaining: 20}).Error)
		now := common.GetTimestamp()
		reward := UserReward{RewardKey: fmt.Sprintf("invite:%d:invitee", child.Id), UserID: child.Id, RelatedUserID: inviter.Id,
			Kind: "invitee", Destination: "wallet", Quota: 50, Status: UserRewardPending, Version: 1,
			CreatedAt: now, DueAt: now + 7200, NextAttemptAt: now + 7200}
		require.NoError(t, DB.Create(&reward).Error)
		for i, seconds := range []int64{100, 400, 700} {
			requestID := fmt.Sprintf("settled-%d", i)
			require.NoError(t, RecordUserCreditUsage(child.Id, requestID, 5, reward.CreatedAt+seconds))
			require.NoError(t, RecordUserCreditUsage(child.Id, requestID, 5, reward.CreatedAt+seconds))
		}
		var profile UserCreditProfile
		require.NoError(t, DB.First(&profile, child.Id).Error)
		assert.Equal(t, 3, profile.SuccessfulRequests)
		assert.Zero(t, profile.NormalConsumptionQuota, "gift principal earns no consumption credit")
		require.NoError(t, RecordUserCreditUsage(child.Id, "normal", 10, reward.CreatedAt+710))
		require.NoError(t, DB.First(&profile, child.Id).Error)
		assert.Equal(t, 5, profile.NormalConsumptionQuota)
		require.Error(t, RecordUserCreditUsage(child.Id, "free", 0, reward.CreatedAt+710))
		require.NoError(t, ProcessUserOperations(reward.CreatedAt+899))
		assert.Equal(t, 20, getUserQuotaForPaymentGuardTest(t, child.Id))
		require.NoError(t, DB.Create(&UserRiskState{UserID: child.Id, Blocked: true, NextCheckAt: reward.CreatedAt + 10000}).Error)
		require.NoError(t, ProcessUserOperations(reward.CreatedAt+900))
		assert.Equal(t, 20, getUserQuotaForPaymentGuardTest(t, child.Id))
		require.NoError(t, DB.Model(&UserRiskState{}).Where("user_id = ?", child.Id).Update("blocked", false).Error)
		require.NoError(t, ProcessUserOperations(reward.CreatedAt+960))
		assert.Equal(t, 20, getUserQuotaForPaymentGuardTest(t, child.Id), "activity cannot accelerate the due date")
		require.NoError(t, ProcessUserOperations(reward.DueAt))
		require.NoError(t, ProcessUserOperations(reward.DueAt+60))
		assert.Equal(t, 70, getUserQuotaForPaymentGuardTest(t, child.Id))
	})

	t.Run("historical purchases include old topups and deleted redemption", func(t *testing.T) {
		for _, history := range []string{"old_topup", "deleted_redemption", "below_minimum", "formerly_excluded_batch", "none"} {
			t.Run(history, func(t *testing.T) {
				setupUserCreditCore(t)
				config, err := GetUserCreditConfig()
				require.NoError(t, err)
				config.FirstPurchase = UserPurchaseRewardConfig{Enabled: true, Mode: "percentage", Percentage: 25, MaxRewardQuota: 30, MinPurchaseQuota: 100, DelaySeconds: 300}
				_, err = SaveUserCreditConfig(config)
				require.NoError(t, err)
				if history == "formerly_excluded_batch" {
					var record UserCreditConfigRecord
					require.NoError(t, DB.First(&record, 1).Error)
					// Simulate a saved policy that still contains both exclusions.
					var payload map[string]any
					require.NoError(t, common.UnmarshalJsonStr(record.ConfigJSON, &payload))
					for _, key := range []string{"first_purchase", "subscription"} {
						rule, ok := payload[key].(map[string]any)
						require.True(t, ok)
						rule["excluded_redemption_batches"] = []string{"promotion"}
					}
					stored, err := common.Marshal(payload)
					require.NoError(t, err)
					require.NoError(t, DB.Model(&record).Update("config_json", string(stored)).Error)

					newUser := creditCoreUser(t, "same-batch-new-redemption")
					code := Redemption{Name: "promotion", Key: "newly-redeemed-promotion", Status: common.RedemptionCodeStatusEnabled, Quota: 150}
					require.NoError(t, DB.Create(&code).Error)
					credited, err := Redeem(code.Key, newUser.Id)
					require.NoError(t, err)
					assert.Equal(t, 150, credited)
					var reward UserReward
					require.NoError(t, DB.First(&reward, "user_id = ? AND kind = ?", newUser.Id, "first_purchase").Error)
					assert.Equal(t, 30, reward.Quota)
				}
				user := creditCoreUser(t, "history-"+history)
				now := common.GetTimestamp()
				if history == "old_topup" {
					require.NoError(t, DB.Create(&TopUp{UserId: user.Id, TradeNo: "old-paid", Amount: 2, Status: common.TopUpStatusSuccess, CreateTime: now - 90*86400, CompleteTime: now - 90*86400}).Error)
				}
				if history == "deleted_redemption" || history == "below_minimum" || history == "formerly_excluded_batch" {
					quota, batch := 150, "purchased"
					if history == "below_minimum" {
						quota = 50
					}
					if history == "formerly_excluded_batch" {
						batch = "promotion"
					}
					code := Redemption{Key: "old-redeemed", Name: batch, Status: common.RedemptionCodeStatusUsed, Quota: quota, UsedUserId: user.Id, RedeemedTime: now - 90*86400}
					require.NoError(t, DB.Create(&code).Error)
					require.NoError(t, DB.Delete(&code).Error)
				}
				order := TopUp{UserId: user.Id, TradeNo: "new-paid", Amount: 2, PaymentMethod: "alipay", PaymentProvider: PaymentProviderEpay, Status: common.TopUpStatusPending, CreateTime: now}
				require.NoError(t, order.Insert())
				already, err := RechargeEpay(order.TradeNo, "alipay", "")
				require.NoError(t, err)
				assert.False(t, already)
				already, err = RechargeEpay(order.TradeNo, "alipay", "")
				require.NoError(t, err)
				assert.True(t, already)
				var count int64
				require.NoError(t, DB.Model(&UserReward{}).Where("user_id = ?", user.Id).Count(&count).Error)
				if history == "old_topup" || history == "deleted_redemption" || history == "formerly_excluded_batch" {
					assert.Zero(t, count)
				} else {
					assert.EqualValues(t, 1, count)
				}
				releaseAt := now + config.FirstPurchase.DelaySeconds
				if count == 1 {
					var reward UserReward
					require.NoError(t, DB.First(&reward, "user_id = ?", user.Id).Error)
					releaseAt = reward.DueAt
				}
				require.NoError(t, ProcessUserOperations(releaseAt-1))
				assert.Equal(t, 200, getUserQuotaForPaymentGuardTest(t, user.Id))
				require.NoError(t, ProcessUserOperations(releaseAt))
				expected := 200
				if count == 1 {
					expected += 30
				}
				assert.Equal(t, expected, getUserQuotaForPaymentGuardTest(t, user.Id))
				var purchase UserCreditPurchase
				require.NoError(t, DB.First(&purchase, "user_id = ?", user.Id).Error)
				assert.Equal(t, 200, purchase.CreditedQuota)
				assert.Nil(t, purchase.Money)
				assert.Nil(t, purchase.Currency)
			})
		}
	})

	t.Run("concurrent callbacks and payout claim credit once", func(t *testing.T) {
		setupUserCreditCore(t)
		config, err := GetUserCreditConfig()
		require.NoError(t, err)
		config.FirstPurchase.Enabled, config.FirstPurchase.FixedQuota, config.FirstPurchase.DelaySeconds = true, 30, 0
		_, err = SaveUserCreditConfig(config)
		require.NoError(t, err)
		user := creditCoreUser(t, "concurrent")
		order := TopUp{UserId: user.Id, TradeNo: "concurrent-paid", Amount: 2, PaymentMethod: "alipay", PaymentProvider: PaymentProviderEpay, Status: common.TopUpStatusPending}
		require.NoError(t, order.Insert())
		var wg sync.WaitGroup
		results := make([]error, 4)
		for i := range results {
			wg.Go(func() { _, results[i] = RechargeEpay(order.TradeNo, "alipay", "") })
		}
		wg.Wait()
		for _, result := range results {
			require.NoError(t, result)
		}
		var reward UserReward
		require.NoError(t, DB.First(&reward, "user_id = ?", user.Id).Error)
		for i := range results {
			wg.Go(func() { results[i] = payUserReward(reward.ID, common.GetTimestamp()+1) })
		}
		wg.Wait()
		for _, result := range results {
			require.NoError(t, result)
		}
		assert.Equal(t, 230, getUserQuotaForPaymentGuardTest(t, user.Id))
		var count int64
		require.NoError(t, DB.Model(&UserCreditPurchase{}).Where("user_id = ?", user.Id).Count(&count).Error)
		assert.EqualValues(t, 1, count)
		require.NoError(t, DB.Model(&UserReward{}).Where("user_id = ? AND status = ?", user.Id, UserRewardPaid).Count(&count).Error)
		assert.EqualValues(t, 1, count)
	})

	t.Run("purchase sources share lifetime reward and subscription stays independent", func(t *testing.T) {
		setupUserCreditCore(t)
		config, err := GetUserCreditConfig()
		require.NoError(t, err)
		config.FirstPurchase.Enabled, config.FirstPurchase.FixedQuota = true, 30
		config.Subscription.Enabled, config.Subscription.FixedQuota = true, 40
		_, err = SaveUserCreditConfig(config)
		require.NoError(t, err)
		user := creditCoreUser(t, "merged-sources")
		code := Redemption{Name: "purchased", Key: "merged-purchase-code", Kind: RedemptionKindRecharge, Status: common.RedemptionCodeStatusEnabled, Quota: 200}
		require.NoError(t, code.Insert())
		_, err = Redeem(code.Key, user.Id)
		require.NoError(t, err)
		order := TopUp{UserId: user.Id, TradeNo: "after-redemption", Amount: 2, PaymentMethod: "alipay", PaymentProvider: PaymentProviderEpay, Status: common.TopUpStatusPending}
		require.NoError(t, order.Insert())
		_, err = RechargeEpay(order.TradeNo, "alipay", "")
		require.NoError(t, err)
		now := common.GetTimestamp()
		for range 2 {
			require.NoError(t, DB.Transaction(func(tx *gorm.DB) error {
				return RecordUserPurchaseWithTx(tx, user.Id, "subscription", 1001, "", 300, now)
			}))
		}
		var count int64
		require.NoError(t, DB.Model(&UserReward{}).Where("user_id = ?", user.Id).Count(&count).Error)
		assert.EqualValues(t, 2, count)
		require.NoError(t, ProcessUserOperations(now+301))
		assert.Equal(t, 470, getUserQuotaForPaymentGuardTest(t, user.Id))
		snapshot, err := GetUserCreditSnapshot(user.Id)
		require.NoError(t, err)
		assert.Equal(t, 400, snapshot.PurchaseQuota)
	})

	t.Run("manual ledger migration preserves bigint facts and unique operations", func(t *testing.T) {
		setupUserCreditCore(t)
		user := creditCoreUser(t, "manual-ledger-upgrade")
		entry := UserQuotaAdjustmentSync{OperationID: "manual-upgrade-retained", UserID: user.Id,
			Delta: 2 * int64(common.MaxWalletQuota), Before: -common.MaxWalletQuota, After: common.MaxWalletQuota,
			CreatedAt: 100, CacheSyncPending: true, LastError: "retained failure", Attempts: 3, NextAttemptAt: 200}
		require.NoError(t, DB.Create(&entry).Error)
		for range 2 {
			require.NoError(t, DB.AutoMigrate(UserOperationModels()...))
		}
		var preserved UserQuotaAdjustmentSync
		require.NoError(t, DB.First(&preserved, entry.ID).Error)
		assert.Equal(t, entry, preserved)
		duplicate := entry
		duplicate.ID = 0
		require.Error(t, DB.Create(&duplicate).Error, "operation IDs must remain unique after repeated migrations")
		var count int64
		require.NoError(t, DB.Model(&UserQuotaAdjustmentSync{}).Count(&count).Error)
		assert.EqualValues(t, 1, count)
		var version string
		query := "SELECT version()"
		if common.UsingMainDatabase(common.DatabaseTypeSQLite) {
			query = "SELECT sqlite_version()"
		}
		require.NoError(t, DB.Raw(query).Scan(&version).Error)
		t.Logf("manual quota schema database: %s; fresh and released-schema upgrade migrated twice", version)
	})

	t.Run("manual adjustments preserve non purchase principal and history", func(t *testing.T) {
		for _, test := range []struct {
			name       string
			before     int
			principal  int
			mode       string
			value      int
			after      int
			remaining  int
			initialize bool
		}{
			{"add", 100, 20, "add", 50, 150, 70, false},
			{"subtract", 100, 20, "subtract", 30, 70, 0, false},
			{"override_up", 100, 20, "override", 130, 130, 50, false},
			{"override_down", 100, 20, "override", 90, 90, 10, false},
			{"override_same", 100, 20, "override", 100, 100, 20, false},
			{"negative_balance", -100, 0, "add", 50, -50, 50, false},
			{"negative_override", 100, 20, "override", -10, -10, 0, false},
			{"initialize_before_add", 100, 0, "add", 50, 150, 150, true},
			{"initialize_before_subtract", 100, 0, "subtract", 30, 70, 70, true},
		} {
			t.Run(test.name, func(t *testing.T) {
				setupUserCreditCore(t)
				user := creditCoreUser(t, "manual-principal")
				require.NoError(t, DB.Model(&user).Update("quota", test.before).Error)
				if !test.initialize {
					require.NoError(t, DB.Create(&UserCreditProfile{UserID: user.Id, PurchasedQuota: 300, NormalConsumptionQuota: 200, ScoreAdjustment: 7, RewardPrincipalRemaining: test.principal}).Error)
				}
				_, err := AdjustUserQuota(user.Id, common.RoleRootUser, test.mode, test.value)
				require.NoError(t, err)
				assert.Equal(t, test.after, getUserQuotaFromDB(t, user.Id))
				var profile UserCreditProfile
				require.NoError(t, DB.First(&profile, user.Id).Error)
				assert.Equal(t, test.remaining, profile.RewardPrincipalRemaining)
				if !test.initialize {
					assert.Equal(t, 300, profile.PurchasedQuota)
					assert.Equal(t, 200, profile.NormalConsumptionQuota)
					assert.Equal(t, 7, profile.ScoreAdjustment)
				}
				var count int64
				require.NoError(t, DB.Model(&UserCreditPurchase{}).Where("user_id = ?", user.Id).Count(&count).Error)
				assert.Zero(t, count)
				require.NoError(t, DB.Model(&UserReward{}).Where("user_id = ?", user.Id).Count(&count).Error)
				assert.Zero(t, count)
				require.False(t, profile.FirstPurchaseClaimed)
				require.NoError(t, RecordUserCreditUsage(user.Id, "manual-gift-spend", test.remaining+1, common.GetTimestamp()))
				require.NoError(t, DB.First(&profile, user.Id).Error)
				expectedNormal := 1
				if !test.initialize {
					expectedNormal += 200
				}
				assert.Equal(t, expectedNormal, profile.NormalConsumptionQuota)
			})
		}
	})

	t.Run("manual missing required schema rolls back rather than skipping accounting", func(t *testing.T) {
		for _, table := range []any{&UserCreditProfile{}, &UserQuotaAdjustmentSync{}} {
			t.Run(fmt.Sprintf("%T", table), func(t *testing.T) {
				setupUserCreditCore(t)
				user := creditCoreUser(t, "manual-missing-schema")
				require.NoError(t, DB.Model(&user).Update("quota", 10).Error)
				require.NoError(t, DB.Migrator().DropTable(table))
				_, err := AdjustUserQuota(user.Id, common.RoleRootUser, "add", 5)
				require.Error(t, err)
				assert.Equal(t, 10, getUserQuotaFromDB(t, user.Id))
				require.NoError(t, DB.AutoMigrate(table))
			})
		}
	})

	t.Run("manual concurrent adjustments classify every grant once", func(t *testing.T) {
		setupUserCreditCore(t)
		resetBatchUpdateTestState(t)
		useUserCacheMiniRedis(t)
		common.BatchUpdateEnabled = true
		user := creditCoreUser(t, "manual-concurrent")
		require.NoError(t, DB.Model(&user).Update("quota", 10).Error)
		require.NoError(t, DB.Create(&UserCreditProfile{UserID: user.Id}).Error)
		reserved, err := TryReserveUserQuota(user.Id, 8)
		require.NoError(t, err)
		require.True(t, reserved)
		var wg sync.WaitGroup
		results := make([]error, 4)
		for i := range results {
			wg.Go(func() { _, results[i] = AdjustUserQuota(user.Id, common.RoleRootUser, "add", 5) })
		}
		wg.Wait()
		for _, err := range results {
			require.NoError(t, err)
		}
		assert.Equal(t, 30, getUserQuotaFromDB(t, user.Id))
		var profile UserCreditProfile
		require.NoError(t, DB.First(&profile, user.Id).Error)
		assert.Equal(t, 20, profile.RewardPrincipalRemaining)
		cached, err := GetUserCache(user.Id)
		require.NoError(t, err)
		assert.Equal(t, 22, cached.Quota)
		batchUpdate()
		assert.Equal(t, 22, getUserQuotaFromDB(t, user.Id))
	})

	t.Run("manual cache outbox preserves reservations across failure and retry", func(t *testing.T) {
		for _, failure := range []string{"none", "redis_error", "redis_response", "sql_ack", "evicted", "redis_restart", "prepare_failure", "prepare_response", "sql_rollback", "ledger_create"} {
			t.Run(failure, func(t *testing.T) {
				setupUserCreditCore(t)
				resetBatchUpdateTestState(t)
				server := useUserCacheMiniRedis(t)
				common.BatchUpdateEnabled = true
				user := creditCoreUser(t, "manual-retry")
				require.NoError(t, DB.Model(&user).Update("quota", 10).Error)
				require.NoError(t, DB.Create(&UserCreditProfile{UserID: user.Id}).Error)
				reserved, err := TryReserveUserQuota(user.Id, 8)
				require.NoError(t, err)
				require.True(t, reserved)
				forcedErr := errors.New("forced manual adjustment cache failure")
				callbackName := "test:manual_quota_failure"
				failAck := failure == "sql_ack" || failure == "evicted" || failure == "redis_restart"
				callbackRegistered := failAck || failure == "sql_rollback"
				if callbackRegistered {
					require.NoError(t, DB.Callback().Update().Before("gorm:update").Register(callbackName, func(tx *gorm.DB) {
						updates, ok := tx.Statement.Dest.(map[string]any)
						if ok && ((failAck && tx.Statement.Table == "user_quota_adjustment_syncs" && updates["cache_sync_pending"] == false) || (failure == "sql_rollback" && tx.Statement.Table == "users")) {
							tx.AddError(forcedErr)
						}
					}))
					t.Cleanup(func() {
						if callbackRegistered {
							_ = DB.Callback().Update().Remove(callbackName)
						}
					})
				}
				if failure == "ledger_create" {
					require.NoError(t, DB.Callback().Create().Before("gorm:create").Register(callbackName, func(tx *gorm.DB) {
						if tx.Statement.Table == "user_quota_adjustment_syncs" {
							tx.AddError(forcedErr)
						}
					}))
					t.Cleanup(func() { _ = DB.Callback().Create().Remove(callbackName) })
				}
				if failure == "redis_error" || failure == "redis_response" || failure == "prepare_failure" || failure == "prepare_response" {
					script := syncUserQuotaAdjustmentCacheScript
					if failure == "prepare_failure" || failure == "prepare_response" {
						script = prepareUserQuotaAdjustmentCacheScript
					}
					common.RDB.AddHook(&userRewardRedisFailureHook{script: script, before: failure == "redis_error" || failure == "prepare_failure", failure: forcedErr})
				}
				adjustment, err := AdjustUserQuota(user.Id, common.RoleRootUser, "add", 5)
				rolledBack := failure == "prepare_failure" || failure == "prepare_response" || failure == "sql_rollback" || failure == "ledger_create"
				if rolledBack {
					require.ErrorIs(t, err, forcedErr)
					assert.Equal(t, 10, getUserQuotaFromDB(t, user.Id))
					var count int64
					require.NoError(t, DB.Model(&UserQuotaAdjustmentSync{}).Count(&count).Error)
					assert.Zero(t, count, "a failed prepare or transaction must leave no committed adjustment")
					var profile UserCreditProfile
					require.NoError(t, DB.First(&profile, user.Id).Error)
					assert.Zero(t, profile.RewardPrincipalRemaining)
				} else {
					require.NoError(t, err, "a committed grant must not be presented as a failed financial operation")
				}
				if callbackRegistered {
					require.NoError(t, DB.Callback().Update().Remove(callbackName))
					callbackRegistered = false
				}
				if failure == "ledger_create" {
					require.NoError(t, DB.Callback().Create().Remove(callbackName))
				}
				if rolledBack {
					adjustment, err = AdjustUserQuota(user.Id, common.RoleRootUser, "add", 5)
					require.NoError(t, err)
				}
				assert.Equal(t, 15, getUserQuotaFromDB(t, user.Id))
				var entry UserQuotaAdjustmentSync
				require.NoError(t, DB.First(&entry, adjustment.LedgerID).Error)
				assert.Equal(t, int64(5), entry.Delta)
				assert.Equal(t, 10, entry.Before)
				assert.Equal(t, 15, entry.After)
				if failAck || failure == "redis_error" || failure == "redis_response" {
					assert.True(t, entry.CacheSyncPending)
					assert.Equal(t, 1, entry.Attempts)
					assert.Contains(t, entry.LastError, forcedErr.Error())
					require.NoError(t, ProcessUserQuotaAdjustmentSync(entry.NextAttemptAt-1))
					require.NoError(t, DB.First(&entry, entry.ID).Error)
					assert.True(t, entry.CacheSyncPending, "the worker honors the retry delay")
				}
				if failure == "evicted" || failure == "redis_restart" {
					// Flush the independent relay queue before losing Redis itself.
					batchUpdate()
					if failure == "evicted" {
						server.Del(getUserCacheKey(user.Id))
					} else {
						server.FlushAll()
					}
					cached, err := GetUserCache(user.Id)
					require.NoError(t, err)
					assert.Equal(t, 7, cached.Quota)
				}
				// The durable worker needs no request-local snapshot after restart.
				require.NoError(t, ProcessUserQuotaAdjustmentSync(common.GetTimestamp()+120))
				var wg sync.WaitGroup
				results := make([]error, 2)
				for i := range results {
					wg.Go(func() { results[i] = syncUserQuotaAdjustment(adjustment) })
				}
				wg.Wait()
				for _, err := range results {
					require.NoError(t, err)
				}
				cached, err := GetUserCache(user.Id)
				require.NoError(t, err)
				assert.Equal(t, 7, cached.Quota, "only one five-unit grant, preserving the eight-unit reservation")
				batchUpdate()
				assert.Equal(t, 7, getUserQuotaFromDB(t, user.Id))
				require.NoError(t, DB.First(&entry, entry.ID).Error)
				assert.False(t, entry.CacheSyncPending)
				assert.Empty(t, entry.LastError)
			})
		}
	})

	t.Run("manual bulk retries recover committed grants without repeating principal", func(t *testing.T) {
		for _, recovery := range []string{"completed_lookup", "execute_replay"} {
			t.Run(recovery, func(t *testing.T) {
				setupUserCreditCore(t)
				require.NoError(t, DB.AutoMigrate(&UserBulkBatch{}, &UserBulkItem{}))
				for _, table := range []any{&UserBulkItem{}, &UserBulkBatch{}} {
					require.NoError(t, DB.Session(&gorm.Session{AllowGlobalUpdate: true}).Delete(table).Error)
				}
				t.Cleanup(func() {
					for _, table := range []any{&UserBulkItem{}, &UserBulkBatch{}} {
						require.NoError(t, DB.Session(&gorm.Session{AllowGlobalUpdate: true}).Delete(table).Error)
					}
				})
				resetBatchUpdateTestState(t)
				useUserCacheMiniRedis(t)
				common.BatchUpdateEnabled = true
				operator := creditCoreUser(t, "manual-bulk-root")
				require.NoError(t, DB.Model(&operator).Update("role", common.RoleRootUser).Error)
				user := creditCoreUser(t, "manual-bulk-target")
				require.NoError(t, DB.Model(&user).Update("quota", 10).Error)
				require.NoError(t, DB.Create(&UserCreditProfile{UserID: user.Id}).Error)
				limited := creditCoreUser(t, "manual-bulk-limited")
				require.NoError(t, DB.Model(&limited).Update("quota", common.MaxWalletQuota).Error)
				now := common.GetTimestamp()
				require.NoError(t, DB.Create(&UserSession{SID: "manual-bulk-session", UserID: operator.Id, UserAuthVersion: 1, Version: 1,
					Status: UserSessionStatusActive, RefreshHash: "fixture", LoginMethod: "password", ExpiresAt: now + 3600}).Error)
				authorization := &AuthFlowAuthorization{AuthSessionIdentity: AuthSessionIdentity{UserID: operator.Id, SessionID: "manual-bulk-session", UserAuthVersion: 1, SessionVersion: 1}, Method: "password"}
				quota := 5
				operation, err := NormalizeUserBulkOperation(UserBulkOperation{UserIDs: []int{limited.Id + 1000, limited.Id, user.Id}, Action: "add_quota", Quota: &quota})
				require.NoError(t, err)
				hash, err := UserBulkRequestHash(operation)
				require.NoError(t, err)
				reserved, err := TryReserveUserQuota(user.Id, 8)
				require.NoError(t, err)
				require.True(t, reserved)
				common.RDB.AddHook(&userRewardRedisFailureHook{script: syncUserQuotaAdjustmentCacheScript, before: true, failure: errors.New("bulk sync interrupted")})
				items, replayed, err := ExecuteUserBulkOperation(authorization, "manual-bulk-retry", hash, operation)
				require.NoError(t, err)
				require.False(t, replayed)
				require.Len(t, items, 3)
				assert.True(t, items[0].Success)
				assert.Equal(t, "quota_limit_exceeded", items[1].Code)
				assert.Equal(t, "target_not_found", items[2].Code)
				cached, err := GetUserCache(user.Id)
				require.NoError(t, err)
				assert.Equal(t, 2, cached.Quota, "failed finalization remains in the durable outbox")
				var recovered []UserBulkItem
				if recovery == "completed_lookup" {
					var completed bool
					recovered, completed, err = GetUserBulkResult(operator.Id, "manual-bulk-retry", hash)
					require.True(t, completed)
				} else {
					recovered, replayed, err = ExecuteUserBulkOperation(authorization, "manual-bulk-retry", hash, operation)
					require.True(t, replayed)
				}
				require.NoError(t, err)
				assert.Equal(t, items, recovered)
				require.NoError(t, ProcessUserQuotaAdjustmentSync(now+120))
				cached, err = GetUserCache(user.Id)
				require.NoError(t, err)
				assert.Equal(t, 7, cached.Quota)
				assert.Equal(t, 15, getUserQuotaFromDB(t, user.Id))
				var profile UserCreditProfile
				require.NoError(t, DB.First(&profile, user.Id).Error)
				assert.Equal(t, 5, profile.RewardPrincipalRemaining)
				assert.Zero(t, profile.PurchasedQuota)
				assert.False(t, profile.FirstPurchaseClaimed)
				var entries []UserQuotaAdjustmentSync
				require.NoError(t, DB.Find(&entries).Error)
				require.Len(t, entries, 1, "only the successful target commits a financial ledger")
				assert.False(t, entries[0].CacheSyncPending)
				batchUpdate()
				assert.Equal(t, 7, getUserQuotaFromDB(t, user.Id))
			})
		}
	})

	t.Run("manual negative and zero deltas retain reservation arithmetic", func(t *testing.T) {
		for _, test := range []struct {
			mode  string
			value int
			delta int64
		}{{"subtract", 5, -5}, {"override", -5, -15}, {"override", 10, 0}} {
			t.Run(fmt.Sprintf("%s_%d", test.mode, test.value), func(t *testing.T) {
				setupUserCreditCore(t)
				resetBatchUpdateTestState(t)
				useUserCacheMiniRedis(t)
				common.BatchUpdateEnabled = true
				user := creditCoreUser(t, "manual-signed-delta")
				require.NoError(t, DB.Model(&user).Update("quota", 10).Error)
				reserved, err := TryReserveUserQuota(user.Id, 8)
				require.NoError(t, err)
				require.True(t, reserved)
				adjustment, err := AdjustUserQuota(user.Id, common.RoleRootUser, test.mode, test.value)
				require.NoError(t, err)
				for range 2 {
					require.NoError(t, syncUserQuotaAdjustment(adjustment))
				}
				cached, err := GetUserCache(user.Id)
				require.NoError(t, err)
				assert.EqualValues(t, 2+test.delta, cached.Quota)
				batchUpdate()
				assert.EqualValues(t, 2+test.delta, getUserQuotaFromDB(t, user.Id))
				var entry UserQuotaAdjustmentSync
				require.NoError(t, DB.First(&entry, adjustment.LedgerID).Error)
				assert.Equal(t, test.delta, entry.Delta)
				assert.False(t, entry.CacheSyncPending)
			})
		}
	})

	t.Run("manual cache cold or invalid hashes hydrate the committed balance once", func(t *testing.T) {
		for _, state := range []string{"missing", "wrong_user", "wrong_schema", "missing_quota"} {
			t.Run(state, func(t *testing.T) {
				setupUserCreditCore(t)
				server := useUserCacheMiniRedis(t)
				user := creditCoreUser(t, "manual-cold-cache")
				require.NoError(t, DB.Model(&user).Update("quota", 10).Error)
				key := getUserCacheKey(user.Id)
				if state != "missing" {
					id, schema := user.Id, userCacheSchemaVersion
					if state == "wrong_user" {
						id++
					}
					if state == "wrong_schema" {
						schema++
					}
					server.HSet(key, "Id", fmt.Sprint(id), "CacheSchema", fmt.Sprint(schema))
					if state != "missing_quota" {
						server.HSet(key, "Quota", "10")
					}
				}
				adjustment, err := AdjustUserQuota(user.Id, common.RoleRootUser, "add", 5)
				require.NoError(t, err)
				if state == "missing" {
					assert.False(t, server.Exists(key))
				} else {
					assert.Empty(t, server.HGet(key, "QuotaAdjustment:"+adjustment.OperationID))
					if state != "missing_quota" {
						assert.Equal(t, "10", server.HGet(key, "Quota"))
					}
				}
				server.Del(key)
				cached, err := GetUserCache(user.Id)
				require.NoError(t, err)
				assert.Equal(t, 15, cached.Quota)
				require.NoError(t, syncUserQuotaAdjustment(adjustment))
				cached, err = GetUserCache(user.Id)
				require.NoError(t, err)
				assert.Equal(t, 15, cached.Quota)
			})
		}
	})

	t.Run("reward cache delta preserves reservations across retry and cache lifecycle", func(t *testing.T) {
		for _, failure := range []string{"none", "sql_ack", "redis_response", "evicted", "redis_restart", "prepare_failure", "sql_rollback"} {
			t.Run(failure, func(t *testing.T) {
				setupUserCreditCore(t)
				resetBatchUpdateTestState(t)
				server := useUserCacheMiniRedis(t)
				common.BatchUpdateEnabled = true
				user := creditCoreUser(t, "reward-cache")
				require.NoError(t, DB.Model(&user).Update("quota", 10).Error)
				reserved, err := TryReserveUserQuota(user.Id, 8)
				require.NoError(t, err)
				require.True(t, reserved)
				assert.Equal(t, 10, getUserQuotaFromDB(t, user.Id))
				now := common.GetTimestamp()
				reward := UserReward{RewardKey: "cache-principal", UserID: user.Id, Kind: "first_purchase", Quota: 5, Destination: "wallet", Status: UserRewardPending, DueAt: now, NextAttemptAt: now, CreatedAt: now}
				require.NoError(t, DB.Create(&reward).Error)
				forcedErr := errors.New("forced reward cache failure")
				callbackName := "test:reward_cache_ack_failure"
				callbackRegistered := false
				failAck := failure == "sql_ack" || failure == "evicted" || failure == "redis_restart"
				if failAck || failure == "sql_rollback" {
					require.NoError(t, DB.Callback().Update().Before("gorm:update").Register(callbackName, func(tx *gorm.DB) {
						if failure == "sql_rollback" && tx.Statement.Table == "user_credit_profiles" {
							tx.AddError(forcedErr)
							return
						}
						updates, ok := tx.Statement.Dest.(map[string]any)
						if failAck && ok && tx.Statement.Table == "user_rewards" && updates["cache_sync_pending"] == false {
							tx.AddError(forcedErr)
						}
					}))
					callbackRegistered = true
					t.Cleanup(func() {
						if callbackRegistered {
							_ = DB.Callback().Update().Remove(callbackName)
						}
					})
				}
				if failure == "redis_response" || failure == "prepare_failure" {
					script := syncUserRewardCacheScript
					if failure == "prepare_failure" {
						script = prepareUserRewardCacheScript
					}
					common.RDB.AddHook(&userRewardRedisFailureHook{script: script, before: failure == "prepare_failure", failure: forcedErr})
				}
				err = payUserReward(reward.ID, now)
				if failure == "none" {
					require.NoError(t, err)
				} else {
					require.ErrorIs(t, err, forcedErr)
				}
				if callbackRegistered {
					require.NoError(t, DB.Callback().Update().Remove(callbackName))
					callbackRegistered = false
				}
				if failure == "prepare_failure" || failure == "sql_rollback" {
					assert.Equal(t, 10, getUserQuotaFromDB(t, user.Id), "failed payout rolls its SQL credit back")
					cached, err := GetUserCache(user.Id)
					require.NoError(t, err)
					assert.Equal(t, 2, cached.Quota)
					require.NoError(t, payUserReward(reward.ID, now))
				}
				assert.Equal(t, 15, getUserQuotaFromDB(t, user.Id), "reward commits once while the reservation is still queued")
				cached, err := GetUserCache(user.Id)
				require.NoError(t, err)
				assert.Equal(t, 7, cached.Quota)
				reserved, err = TryReserveUserQuota(user.Id, 8)
				require.NoError(t, err)
				assert.False(t, reserved, "rewards must not restore the reserved eight units")
				if failure == "evicted" || failure == "redis_restart" {
					// Flush existing relay deltas before simulating an unrelated cache
					// loss: this regression targets reward replay after hydration.
					batchUpdate()
					if failure == "evicted" {
						server.Del(getUserCacheKey(user.Id))
					} else {
						server.FlushAll()
					}
					cached, err = GetUserCache(user.Id)
					require.NoError(t, err)
					assert.Equal(t, 7, cached.Quota)
				}
				for range 2 {
					require.NoError(t, syncUserRewardCache(reward.ID, user.Id))
				}
				require.NoError(t, ProcessUserOperations(now+60))
				cached, err = GetUserCache(user.Id)
				require.NoError(t, err)
				assert.Equal(t, 7, cached.Quota, "uncertain acknowledgement or new hash must not reapply rewards")
				batchUpdate()
				assert.Equal(t, 7, getUserQuotaFromDB(t, user.Id))
				require.NoError(t, DB.First(&reward, reward.ID).Error)
				assert.Equal(t, UserRewardPaid, reward.Status)
				assert.False(t, reward.CacheSyncPending)
			})
		}
	})

	t.Run("reward payout never creates or credits an invalid cache hash", func(t *testing.T) {
		for _, cacheState := range []string{"missing", "wrong_user", "wrong_schema", "missing_quota"} {
			t.Run(cacheState, func(t *testing.T) {
				setupUserCreditCore(t)
				server := useUserCacheMiniRedis(t)
				user := creditCoreUser(t, "reward-cold-cache")
				require.NoError(t, DB.Model(&user).Update("quota", 10).Error)
				key := getUserCacheKey(user.Id)
				if cacheState != "missing" {
					id, schema := user.Id, userCacheSchemaVersion
					if cacheState == "wrong_user" {
						id++
					}
					if cacheState == "wrong_schema" {
						schema++
					}
					server.HSet(key, "Id", fmt.Sprint(id), "CacheSchema", fmt.Sprint(schema))
					if cacheState != "missing_quota" {
						server.HSet(key, "Quota", "10")
					}
				}
				now := common.GetTimestamp()
				reward := UserReward{RewardKey: "cold-cache-reward", UserID: user.Id, Kind: "first_purchase", Quota: 5, Destination: "wallet", Status: UserRewardPending, DueAt: now, NextAttemptAt: now, CreatedAt: now}
				require.NoError(t, DB.Create(&reward).Error)
				require.NoError(t, payUserReward(reward.ID, now))
				if cacheState == "missing" {
					assert.False(t, server.Exists(key), "a partial hash must never be created")
				} else {
					assert.Empty(t, server.HGet(key, fmt.Sprintf("Reward:%d", reward.ID)))
					if cacheState != "missing_quota" {
						assert.Equal(t, "10", server.HGet(key, "Quota"))
					}
				}
				server.Del(key)
				cached, err := GetUserCache(user.Id)
				require.NoError(t, err)
				assert.Equal(t, 15, cached.Quota)
				require.NoError(t, syncUserRewardCache(reward.ID, user.Id))
				cached, err = GetUserCache(user.Id)
				require.NoError(t, err)
				assert.Equal(t, 15, cached.Quota)
			})
		}
	})

	t.Run("contribution levels require both thresholds and monotone benefits", func(t *testing.T) {
		setupUserCreditCore(t)
		config, err := GetUserCreditConfig()
		require.NoError(t, err)
		config.Levels[0].ReferralDelaySeconds = 3600
		config.Levels = append(config.Levels,
			UserCreditLevel{ID: "trusted", Name: "Trusted", MinInvitedPurchasers: 1, MinReferralPurchaseQuota: 100, ReferralPercentage: 10, ReferralDelaySeconds: 300},
			UserCreditLevel{ID: "partner", Name: "Partner", MinInvitedPurchasers: 2, MinReferralPurchaseQuota: 100, ReferralPercentage: 20})
		config, err = SaveUserCreditConfig(config)
		require.NoError(t, err)
		stale := config
		stale.Version--
		_, err = SaveUserCreditConfig(stale)
		require.ErrorIs(t, err, ErrUserCreditConfigConflict)
		user := creditCoreUser(t, "contribution-promotion")
		profile := UserCreditProfile{UserID: user.Id, PurchasedQuota: 1000, NormalConsumptionQuota: 1000, ScoreAdjustment: common.MaxQuota}
		require.NoError(t, DB.Create(&profile).Error)
		for _, test := range []struct {
			buyers, quota int
			level         string
		}{{0, 0, "basic"}, {1, 99, "basic"}, {0, 100, "basic"}, {1, 100, "trusted"}, {2, 100, "partner"}} {
			require.NoError(t, DB.Model(&profile).Updates(map[string]any{"invited_purchasers": test.buyers, "referral_purchase_quota": test.quota}).Error)
			snapshot, err := GetUserCreditSnapshot(user.Id)
			require.NoError(t, err)
			assert.Equal(t, test.level, snapshot.EffectiveLevel.ID)
		}
		require.NoError(t, DB.Model(&profile).Update("level_override", "trusted").Error)
		snapshot, err := GetUserCreditSnapshot(user.Id)
		require.NoError(t, err)
		assert.Equal(t, "trusted", snapshot.EffectiveLevel.ID)
		require.NoError(t, DB.Create(&UserRiskState{UserID: user.Id, Score: 100, Blocked: true, Reasons: "archived"}).Error)
		snapshot, err = GetUserCreditSnapshot(user.Id)
		require.NoError(t, err)
		assert.Equal(t, "trusted", snapshot.EffectiveLevel.ID)
		assert.True(t, snapshot.EarningsPaused)
		beforeAPI := *operation_setting.GetQuotaSetting()
		config.Enabled = false
		_, err = SaveUserCreditConfig(config)
		require.NoError(t, err)
		snapshot, err = GetUserCreditSnapshot(user.Id)
		require.NoError(t, err)
		assert.Equal(t, "basic", snapshot.EffectiveLevel.ID)
		assert.Equal(t, beforeAPI, *operation_setting.GetQuotaSetting())
		payload, err := common.Marshal(snapshot)
		require.NoError(t, err)
		var fields map[string]any
		require.NoError(t, common.Unmarshal(payload, &fields))
		assert.Len(t, fields, 9)
		for _, name := range []string{"score", "risk", "input_pre_consume_multiplier", "trust_quota_usd"} {
			assert.NotContains(t, fields, name)
		}
		assert.Equal(t, true, fields["earnings_paused"])
		assert.Len(t, fields["effective_level"].(map[string]any), 6)
		payload, err = common.Marshal(config)
		require.NoError(t, err)
		var configFields map[string]any
		require.NoError(t, common.Unmarshal(payload, &configFields))
		assert.Len(t, configFields, 7)
		assert.Len(t, configFields["referral"].(map[string]any), 2)
		assert.NotContains(t, configFields, "invitation")
		assert.NotContains(t, configFields, "reward_control")
		for _, mutate := range []func(*UserCreditConfig){
			func(c *UserCreditConfig) { c.Levels[0].MinInvitedPurchasers = 1 },
			func(c *UserCreditConfig) { c.Levels[1].MinInvitedPurchasers = -1 },
			func(c *UserCreditConfig) { c.Levels[1].MinReferralPurchaseQuota = -1 },
			func(c *UserCreditConfig) { c.Levels[1].MinReferralPurchaseQuota = common.MaxWalletQuota + 1 },
			func(c *UserCreditConfig) {
				c.Levels[1].MinInvitedPurchasers, c.Levels[1].MinReferralPurchaseQuota = 0, 0
			},
			func(c *UserCreditConfig) { c.Levels[2].MinInvitedPurchasers = 0 },
			func(c *UserCreditConfig) { c.Levels[2].ReferralPercentage = 9 },
			func(c *UserCreditConfig) { c.Levels[2].ReferralDelaySeconds = 301 },
			func(c *UserCreditConfig) { c.Levels[0].ReferralDelaySeconds = -1 },
			func(c *UserCreditConfig) { c.Levels[0].ReferralDelaySeconds = 365*86400 + 1 },
		} {
			candidate := config
			candidate.Levels = append([]UserCreditLevel(nil), config.Levels...)
			mutate(&candidate)
			require.Error(t, validateUserCreditConfig(candidate, false))
		}
		for _, value := range []float64{-1, math.NaN(), math.Inf(1), 101} {
			candidate := config
			candidate.Levels = append([]UserCreditLevel(nil), config.Levels...)
			candidate.Levels[0].ReferralPercentage = value
			require.Error(t, validateUserCreditConfig(candidate, false))
		}
	})
	t.Run("root administration preserves archived facts and rechecks sessions", func(t *testing.T) {
		setupUserCreditCore(t)
		root := creditCoreUser(t, "credit-admin-root")
		require.NoError(t, DB.Model(&root).Update("role", common.RoleRootUser).Error)
		target := creditCoreUser(t, "credit-admin-target")
		require.NoError(t, DB.Model(&target).Update("status", common.UserStatusDisabled).Error)
		profile := UserCreditProfile{UserID: target.Id, PurchasedQuota: 123, NormalConsumptionQuota: 45, ScoreAdjustment: 17}
		require.NoError(t, DB.Create(&profile).Error)
		state := UserRiskState{UserID: target.Id, Blocked: true, Score: 90, Reasons: "old-ban-fact", ClearedAt: 5, NextCheckAt: 1, AuthSyncPending: true}
		require.NoError(t, DB.Create(&state).Error)
		registration := UserRiskRegistration{UserID: target.Id, IPHash: "archived-ip", DeviceHash: "archived-device", UsernameBatch: "archived", CreatedAt: 1}
		require.NoError(t, DB.Create(&registration).Error)
		history := UserRiskEvent{UserID: target.Id, Kind: "auto_disabled", Score: 90, Reasons: "old-ban-fact", CreatedAt: 1}
		require.NoError(t, DB.Create(&history).Error)
		now := common.GetTimestamp()
		require.NoError(t, DB.Create(&UserSession{SID: "credit-admin-session", UserID: root.Id, UserAuthVersion: 1, Version: 1, Status: UserSessionStatusActive, ExpiresAt: now + 3600}).Error)
		authorization := &AuthFlowAuthorization{AuthSessionIdentity: AuthSessionIdentity{UserID: root.Id, SessionID: "credit-admin-session", UserAuthVersion: 1, SessionVersion: 1}}
		paused := false
		change := UserCreditAdminChange{LevelOverride: "basic", EarningsPaused: &paused, Reason: "explicit earnings release"}
		require.Error(t, ApplyUserCreditAdminChange(target.Id, target.Id, change))
		invalid := *authorization
		invalid.SessionVersion = 2
		require.Error(t, ApplyUserCreditAdminChange(target.Id, root.Id, change, &invalid))
		require.ErrorIs(t, ApplyUserCreditAdminChange(target.Id, root.Id, change, nil), ErrUserSessionInactive)
		invalid = *authorization
		invalid.SessionID = "pat:1"
		require.ErrorIs(t, ApplyUserCreditAdminChange(target.Id, root.Id, change, &invalid), ErrUserSessionInactive)
		forced := errors.New("primary audit rejected")
		callback := "test:credit_admin_audit"
		require.NoError(t, DB.Callback().Create().Before("gorm:create").Register(callback, func(tx *gorm.DB) {
			if tx.Statement.Table == "user_risk_events" {
				tx.AddError(forced)
			}
		}))
		t.Cleanup(func() { _ = DB.Callback().Create().Remove(callback) })
		require.ErrorIs(t, ApplyUserCreditAdminChange(target.Id, root.Id, change, authorization), forced)
		require.NoError(t, DB.Callback().Create().Remove(callback))
		var current UserRiskState
		require.NoError(t, DB.First(&current, "user_id = ?", target.Id).Error)
		assert.Equal(t, state, current)
		require.NoError(t, DB.First(&profile, "user_id = ?", target.Id).Error)
		assert.Empty(t, profile.LevelOverride)
		require.NoError(t, ApplyUserCreditAdminChange(target.Id, root.Id, UserCreditAdminChange{LevelOverride: "basic", Reason: "override only"}, authorization))
		require.NoError(t, DB.First(&current, "user_id = ?", target.Id).Error)
		assert.True(t, current.Blocked, "omitting earnings_paused must not release a hold")
		require.NoError(t, ApplyUserCreditAdminChange(target.Id, root.Id, change, authorization))
		require.NoError(t, ProcessUserOperations(now+600))
		require.NoError(t, DB.First(&current, "user_id = ?", target.Id).Error)
		state.Blocked = false
		assert.Equal(t, state, current)
		require.NoError(t, DB.First(&profile, "user_id = ?", target.Id).Error)
		assert.Equal(t, "basic", profile.LevelOverride)
		assert.Equal(t, 17, profile.ScoreAdjustment)
		require.NoError(t, DB.First(&target, target.Id).Error)
		assert.Equal(t, common.UserStatusDisabled, target.Status)
		assert.EqualValues(t, 1, target.AuthVersion)
		var retained UserRiskRegistration
		require.NoError(t, DB.First(&retained, "user_id = ?", target.Id).Error)
		assert.Equal(t, registration, retained)
		var events []UserRiskEvent
		require.NoError(t, DB.Where("user_id = ?", target.Id).Order("id").Find(&events).Error)
		require.Len(t, events, 3)
		assert.Equal(t, history, events[0])
		assert.Equal(t, "admin_change", events[2].Kind)
		assert.Equal(t, root.Id, events[2].ActorID)
		paused = true
		require.NoError(t, DB.Model(&UserSession{}).Where("sid = ?", authorization.SessionID).Update("status", UserSessionStatusRevoked).Error)
		require.ErrorIs(t, ApplyUserCreditAdminChange(target.Id, root.Id, change, authorization), ErrUserSessionInactive)
		require.NoError(t, DB.First(&current, "user_id = ?", target.Id).Error)
		assert.False(t, current.Blocked)
	})
	t.Run("purchase referrals and withdrawals", testUserReferralCore)
	t.Run("wallet funding allocation and reversals", testWalletFundingAllocation)
	t.Run("wallet check-in keeps purchase funding intact", testWalletCheckinFunding)
}

func testWalletCheckinFunding(t *testing.T) {
	setupUserCreditCore(t)
	require.NoError(t, DB.AutoMigrate(&Checkin{}))
	now := common.GetTimestamp()
	previousEpoch := walletCommissionCutover.Swap(now - 1)
	t.Cleanup(func() { walletCommissionCutover.Store(previousEpoch) })
	setting := operation_setting.GetCheckinSetting()
	previousSetting := *setting
	t.Cleanup(func() { *setting = previousSetting })
	*setting = operation_setting.CheckinSetting{Enabled: true, MinQuota: -1, MaxQuota: -1}
	buyer := creditCoreUser(t, "wallet-checkin-buyer")
	require.NoError(t, DB.Transaction(func(tx *gorm.DB) error {
		if err := creditTopUpQuota(tx, buyer.Id, 100, nil); err != nil {
			return err
		}
		return recordWalletPurchaseLotWithTx(tx, buyer.Id, "topup:checkin-test", 100, now)
	}))
	_, err := UserCheckin(buyer.Id)
	require.Error(t, err)
	checkedIn, err := HasCheckedInToday(buyer.Id)
	require.NoError(t, err)
	assert.False(t, checkedIn)
	assert.Equal(t, 100, getUserQuotaForPaymentGuardTest(t, buyer.Id))

	setting.MinQuota, setting.MaxQuota = 30, 30
	checkin, err := UserCheckin(buyer.Id)
	require.NoError(t, err)
	t.Cleanup(func() { assert.NoError(t, DB.Delete(checkin).Error) })
	assert.Equal(t, 30, checkin.QuotaAwarded)
	_, err = UserCheckin(buyer.Id)
	require.Error(t, err)
	assert.Equal(t, 130, getUserQuotaForPaymentGuardTest(t, buyer.Id))
	require.NoError(t, SettleWalletUsage(buyer.Id, "checkin-grant-spend", 30))
	var lot WalletPurchaseLot
	require.NoError(t, DB.Where("source_key = ?", "topup:checkin-test").Take(&lot).Error)
	assert.Equal(t, 100, lot.AvailableQuota)
}

func testWalletFundingAllocation(t *testing.T) {
	setupUserCreditCore(t)
	cutover := common.GetTimestamp() - 10
	require.NoError(t, DB.Create(&WalletCommissionEpoch{ID: 1, StartedAt: cutover}).Error)
	require.NoError(t, InitWalletCommissionEpoch())
	t.Cleanup(func() { walletCommissionCutover.Store(0) })
	buyer := creditCoreUser(t, "wallet-funding-buyer")
	require.NoError(t, DB.Transaction(func(tx *gorm.DB) error {
		if err := creditTopUpQuota(tx, buyer.Id, 130, nil); err != nil {
			return err
		}
		return recordWalletPurchaseLotWithTx(tx, buyer.Id, "topup:funding-test", 100, cutover+1)
	}))
	reserve := func(key string, quota int) {
		t.Helper()
		ok, err := ReserveWalletUsage(buyer.Id, key, quota)
		require.NoError(t, err)
		require.True(t, ok)
	}
	reserve("first", 70)
	reserve("first", 70)
	assert.Equal(t, 60, getUserQuotaForPaymentGuardTest(t, buyer.Id))
	ok, err := ReserveWalletUsage(buyer.Id, "insufficient", 61)
	require.NoError(t, err)
	assert.False(t, ok)
	require.NoError(t, SettleWalletUsage(buyer.Id, "first", 60))
	require.NoError(t, SettleWalletUsage(buyer.Id, "first", 60))
	require.ErrorIs(t, SettleWalletUsage(buyer.Id, "first", 61), ErrWalletUsageConflict)
	assert.Equal(t, 70, getUserQuotaForPaymentGuardTest(t, buyer.Id))

	reserve("second", 60)
	var lot WalletPurchaseLot
	require.NoError(t, DB.Where("source_key = ?", "topup:funding-test").Take(&lot).Error)
	require.NoError(t, DB.Transaction(func(tx *gorm.DB) error {
		_, err := lockWalletBalanceWithTx(tx, buyer.Id)
		if err != nil {
			return err
		}
		allocations, err := refundWalletPurchaseLotWithTx(tx, buyer.Id, "topup:funding-test", 75, cutover+2)
		if err == nil {
			assert.Equal(t, []WalletPurchaseRefundAllocation{{OperationID: "first", LotID: lot.ID, Quota: 5}}, allocations)
		}
		return err
	}))
	require.NoError(t, CancelWalletUsage(buyer.Id, "second"))
	require.NoError(t, CancelWalletUsage(buyer.Id, "second"))
	assert.Zero(t, getUserQuotaForPaymentGuardTest(t, buyer.Id), "cancel cannot return a revoked purchase allocation")
	require.NoError(t, RefundWalletUsage(buyer.Id, "first", "usage-correction", 15))
	require.NoError(t, RefundWalletUsage(buyer.Id, "first", "usage-correction", 15))
	require.ErrorIs(t, RefundWalletUsage(buyer.Id, "first", "usage-correction", 16), ErrWalletUsageConflict)
	assert.Equal(t, 10, getUserQuotaForPaymentGuardTest(t, buyer.Id), "refund restores only the still-valid part")
	require.NoError(t, DB.First(&lot, lot.ID).Error)
	assert.Equal(t, 10, lot.AvailableQuota)
	assert.Equal(t, 75, lot.RefundedQuota)

	server := useUserCacheMiniRedis(t)
	_, err = GetUserCache(buyer.Id)
	require.NoError(t, err)
	common.RDB.AddHook(&userRewardRedisFailureHook{script: syncUserQuotaAdjustmentCacheScript, failure: errors.New("lost wallet cache acknowledgement")})
	reserve("lost-reply", 4)
	reserve("lost-reply", 4)
	quota, err := GetUserQuota(buyer.Id, false)
	require.NoError(t, err)
	assert.Equal(t, 6, quota)
	server.Del(getUserCacheKey(buyer.Id))
	cache, err := GetUserCache(buyer.Id)
	require.NoError(t, err)
	assert.Equal(t, 6, cache.Quota, "cold hydration includes the committed hold")
	require.NoError(t, ProcessUserQuotaAdjustmentSync(common.GetTimestamp()+120))
	cache, err = GetUserCache(buyer.Id)
	require.NoError(t, err)
	assert.Equal(t, 6, cache.Quota, "replaying the old hold cannot debit a replacement hash")
	require.NoError(t, CancelWalletUsage(buyer.Id, "lost-reply"))
	assert.Equal(t, 10, getUserQuotaForPaymentGuardTest(t, buyer.Id))
}

// Inject an error before Redis execution or after a successful command to model
// a lost response. The one-shot failure permits the same durable payout to retry.
type userRewardRedisFailureHook struct {
	script    string
	before    bool
	failure   error
	triggered bool
}

func (hook *userRewardRedisFailureHook) BeforeProcess(ctx context.Context, cmd redis.Cmder) (context.Context, error) {
	if hook.before && !hook.triggered && cmd.Name() == "eval" && len(cmd.Args()) > 1 && cmd.Args()[1] == hook.script {
		hook.triggered = true
		return ctx, hook.failure
	}
	return ctx, nil
}

func (hook *userRewardRedisFailureHook) AfterProcess(_ context.Context, cmd redis.Cmder) error {
	if !hook.before && !hook.triggered && cmd.Name() == "eval" && len(cmd.Args()) > 1 && cmd.Args()[1] == hook.script && cmd.Err() == nil {
		hook.triggered = true
		return hook.failure
	}
	return nil
}

func (*userRewardRedisFailureHook) BeforeProcessPipeline(ctx context.Context, _ []redis.Cmder) (context.Context, error) {
	return ctx, nil
}
func (*userRewardRedisFailureHook) AfterProcessPipeline(context.Context, []redis.Cmder) error {
	return nil
}

func setupUserCreditCore(t *testing.T) {
	t.Helper()
	for _, table := range append(UserOperationModels(), &User{}, &UserSession{}, &UserAccessToken{}, &Token{}, &TopUp{}, &Redemption{}, &SubscriptionOrder{}, &Log{}) {
		require.NoError(t, DB.Session(&gorm.Session{AllowGlobalUpdate: true}).Unscoped().Delete(table).Error)
	}
	t.Cleanup(func() {
		for _, table := range append(UserOperationModels(), &User{}, &UserSession{}, &UserAccessToken{}, &Token{}, &TopUp{}, &Redemption{}, &SubscriptionOrder{}, &Log{}) {
			require.NoError(t, DB.Session(&gorm.Session{AllowGlobalUpdate: true}).Unscoped().Delete(table).Error)
		}
		require.NoError(t, DB.Create(&UserAnnualLevelEpoch{ID: 1}).Error)
	})
	require.NoError(t, DB.Create(&UserAnnualLevelEpoch{ID: 1}).Error)
	config := DefaultUserCreditConfig()
	_, err := SaveUserCreditConfig(config)
	require.NoError(t, err)
}

func creditCoreUser(t *testing.T, name string) User {
	t.Helper()
	user := User{Username: name, AffCode: name, Status: common.UserStatusEnabled, Role: common.RoleCommonUser, AuthVersion: 1, CreatedAt: common.GetTimestamp() - 86400}
	require.NoError(t, DB.Create(&user).Error)
	return user
}
