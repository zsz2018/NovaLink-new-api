package model

import (
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/mysql"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// This fixture owns its connection and cleans all participating tables. The
// coordinator runs the same behavioral assertions on each real SQL engine.
func TestUserRewardControl(t *testing.T) {
	previousDB, previousLogDB := DB, LOG_DB
	dialect := os.Getenv("TEST_USER_REWARD_CONTROL_DIALECT")
	var driver gorm.Dialector
	dbType := common.DatabaseTypeSQLite
	switch dialect {
	case "", "sqlite":
		driver = sqlite.Open(filepath.Join(t.TempDir(), "reward-control.db") + "?_pragma=busy_timeout(10000)&_pragma=journal_mode(WAL)")
	case "mysql":
		require.NotEmpty(t, os.Getenv("TEST_MYSQL_DSN"))
		driver, dbType = mysql.Open(os.Getenv("TEST_MYSQL_DSN")), common.DatabaseTypeMySQL
	case "postgres":
		require.NotEmpty(t, os.Getenv("TEST_POSTGRES_DSN"))
		// Match production's simple protocol; schema-upgrade tests must not
		// retain pgx prepared result types from an earlier column definition.
		driver, dbType = postgres.New(postgres.Config{DSN: os.Getenv("TEST_POSTGRES_DSN"), PreferSimpleProtocol: true}), common.DatabaseTypePostgreSQL
	default:
		t.Fatalf("unknown reward control dialect %q", dialect)
	}
	db, err := gorm.Open(driver, &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	require.NoError(t, err)
	DB, LOG_DB = db, db
	common.SetDatabaseTypes(dbType, dbType)
	initCol()
	connection, err := db.DB()
	require.NoError(t, err)
	connection.SetMaxOpenConns(4)
	previousRedis, previousBatch := common.RedisEnabled, common.BatchUpdateEnabled
	common.RedisEnabled, common.BatchUpdateEnabled = false, false
	t.Cleanup(func() {
		require.NoError(t, connection.Close())
		DB, LOG_DB = previousDB, previousLogDB
		common.RedisEnabled, common.BatchUpdateEnabled = previousRedis, previousBatch
		common.SetDatabaseTypes(common.DatabaseTypeSQLite, common.DatabaseTypeSQLite)
		initCol()
	})
	for range 2 {
		require.NoError(t, DB.AutoMigrate(&User{}, &UserSession{}, &UserAccessToken{}, &Token{}, &TopUp{}, &PaymentReceipt{}, &Redemption{}, &SubscriptionOrder{}, &Log{}))
		require.NoError(t, DB.AutoMigrate(UserOperationModels()...))
	}
	setupUserCreditCore(t)

	const retiredBudgetTable = "user_reward_budgets"
	require.False(t, DB.Migrator().HasTable(retiredBudgetTable), "fresh installations do not create the retired lock table")
	t.Run("upgrade retains unpaid and paid rewards and audit uniqueness", func(t *testing.T) {
		legacyBudget := struct {
			BudgetKey string `gorm:"primaryKey;type:varchar(64)"`
			DayStart  int64
			Kind      string `gorm:"type:varchar(32)"`
		}{BudgetKey: "first_purchase:0", Kind: "first_purchase"}
		require.NoError(t, DB.Table(retiredBudgetTable).AutoMigrate(&legacyBudget))
		require.NoError(t, DB.Table(retiredBudgetTable).Create(&legacyBudget).Error)
		for _, fixedHashColumn := range []bool{false, true} {
			t.Run(fmt.Sprintf("fixed_hash_column=%t", fixedHashColumn), func(t *testing.T) {
				setupUserCreditCore(t)
				require.NoError(t, DB.Migrator().DropTable(&UserReward{}))
				// Retain financial facts from the original reward table and from
				// the initial control schema whose empty CHAR hashes were padded.
				require.NoError(t, DB.Table("user_rewards").AutoMigrate(&userRewardBeforeControl{}))
				user := creditCoreUser(t, "reward-upgrade")
				for _, status := range []string{UserRewardPending, UserRewardPaid} {
					legacy := userRewardBeforeControl{RewardKey: "legacy-" + status, UserID: user.Id, Kind: "first_purchase", Quota: 9, Destination: "wallet", Status: status, DueAt: 1, NextAttemptAt: 1, CreatedAt: 1}
					require.NoError(t, DB.Table("user_rewards").Create(&legacy).Error)
				}
				approvedHash := ""
				if fixedHashColumn {
					require.NoError(t, DB.Table("user_rewards").Migrator().AddColumn(&userRewardFixedRiskHash{}, "ReviewedRiskHash"))
					approvedHash = strings.Repeat("a", 64)
					require.NoError(t, DB.Table("user_rewards").Where("status = ?", UserRewardPending).Update("reviewed_risk_hash", "").Error)
					require.NoError(t, DB.Table("user_rewards").Where("status = ?", UserRewardPaid).Update("reviewed_risk_hash", approvedHash).Error)
				}
				for range 2 {
					require.NoError(t, DB.AutoMigrate(UserOperationModels()...))
				}
				var retainedLocks int64
				require.NoError(t, DB.Table(retiredBudgetTable).Where("budget_key = ?", legacyBudget.BudgetKey).Count(&retainedLocks).Error)
				assert.EqualValues(t, 1, retainedLocks)
				var rewards []UserReward
				require.NoError(t, DB.Order("id").Find(&rewards).Error)
				require.Len(t, rewards, 2)
				assert.Equal(t, 9, rewards[0].Quota)
				assert.Zero(t, rewards[0].Version)
				assert.Empty(t, rewards[0].ReviewedRiskHash, "an absent approval must stay empty after SQL round trips")
				assert.Equal(t, approvedHash, rewards[1].ReviewedRiskHash, "the complete approved snapshot hash must survive migration")
				assert.Equal(t, UserRewardPaid, rewards[1].Status)
				require.NoError(t, ApplyUserRewardAction(rewards[0].ID, user.Id, UserRewardAction{Action: "pause", Version: 0, Reason: "retained account review"}))
				require.Error(t, DB.Create(&UserReward{RewardKey: rewards[0].RewardKey}).Error)
				var events []UserRewardEvent
				require.NoError(t, DB.Find(&events).Error)
				require.Len(t, events, 1)
				assert.Equal(t, "pause", events[0].Action)
			})
		}
	})

	t.Run("reads and saves policies with retired reward controls", func(t *testing.T) {
		setupUserCreditCore(t)
		config, err := GetUserCreditConfig()
		require.NoError(t, err)
		config.FirstPurchase.DelaySeconds = 73
		config.FirstPurchase.MaxRewardQuota = 100
		payload, err := common.Marshal(config)
		require.NoError(t, err)
		stored := strings.TrimSuffix(string(payload), "}") + `,"reward_control":{"daily_invitation_quota":1,"daily_first_purchase_quota":1,"daily_subscription_quota":1,"pending_alert_seconds":61,"failure_alert_attempts":3}}`
		require.NoError(t, DB.Model(&UserCreditConfigRecord{}).Where("id = ?", 1).UpdateColumn("config_json", stored).Error)
		loaded, err := GetUserCreditConfig()
		require.NoError(t, err)
		assert.Equal(t, config, loaded)
		_, err = PreviewUserCreditPolicy(loaded)
		require.NoError(t, err)
		loaded, err = SaveUserCreditConfig(loaded)
		require.NoError(t, err)
		assert.Equal(t, config.FirstPurchase, loaded.FirstPurchase)
		var row UserCreditConfigRecord
		require.NoError(t, DB.First(&row, 1).Error)
		assert.NotContains(t, row.ConfigJSON, `"reward_control"`)
	})

	t.Run("historical purchase thresholds preserve integer amount and provider units", func(t *testing.T) {
		setupUserCreditCore(t)
		previousUnit := common.QuotaPerUnit
		t.Cleanup(func() { common.QuotaPerUnit = previousUnit })
		for i, test := range []struct {
			name     string
			provider string
			amount   int64
			money    float64
			credit   *int
			purchase int
			minimum  int
			unit     float64
			want     bool
		}{
			{name: "fractional unit zero amount", provider: PaymentProviderEpay, minimum: 1, unit: 10},
			{name: "fractional unit one amount", provider: PaymentProviderEpay, amount: 1, minimum: 1, unit: 10, want: true},
			{name: "amount below ceil", provider: PaymentProviderEpay, amount: 1, minimum: 11, unit: 10},
			{name: "amount at ceil", provider: PaymentProviderEpay, amount: 2, minimum: 11, unit: 10, want: true},
			{name: "amount ignores money", provider: PaymentProviderEpay, money: 100, minimum: 1, unit: 10},
			{name: "amount rounds up to minimum", provider: PaymentProviderEpay, amount: 1, minimum: 1, unit: 0.6, want: true},
			{name: "amount below half quota", provider: PaymentProviderEpay, amount: 1, minimum: 1, unit: 0.499999},
			{name: "amount at half quota", provider: PaymentProviderEpay, amount: 1, minimum: 1, unit: 0.5, want: true},
			{name: "stripe below fractional threshold", provider: PaymentProviderStripe, amount: 100, money: 0.049, minimum: 1, unit: 10},
			{name: "stripe at fractional threshold", provider: PaymentProviderStripe, money: 0.05, minimum: 1, unit: 10, want: true},
			{name: "stripe below half quota", provider: PaymentProviderStripe, money: 0.49, minimum: 1, unit: 1},
			{name: "stripe at half quota", provider: PaymentProviderStripe, money: 0.5, minimum: 1, unit: 1, want: true},
			{name: "creem amount is quota", provider: PaymentProviderCreem, amount: 1, minimum: 1, unit: 10, want: true},
			{name: "creem does not scale amount", provider: PaymentProviderCreem, amount: 1, money: 100, minimum: 11, unit: 10},
			{name: "creem at quota threshold", provider: PaymentProviderCreem, amount: 11, minimum: 11, unit: 10, want: true},
			{name: "fractional checkout qualifies by exact credit", provider: PaymentProviderEpay, credit: new(11), minimum: 11, unit: 10, want: true},
			{name: "current conversion does not override exact credit", provider: PaymentProviderStripe, money: 100, credit: new(10), minimum: 11, unit: 10},
			{name: "purchase ledger takes precedence over checkout credit", provider: PaymentProviderEpay, credit: new(11), purchase: 10, minimum: 11, unit: 10},
			{name: "unreachable bigint threshold", provider: PaymentProviderEpay, amount: math.MaxInt64, minimum: common.MaxWalletQuota, unit: 0.000001},
			{name: "unreachable units still permits creem", provider: PaymentProviderCreem, amount: common.MaxWalletQuota, minimum: common.MaxWalletQuota, unit: 0.000001, want: true},
		} {
			t.Run(test.name, func(t *testing.T) {
				common.QuotaPerUnit = test.unit
				user := creditCoreUser(t, fmt.Sprintf("purchase-threshold-%d", i))
				order := TopUp{UserId: user.Id, TradeNo: fmt.Sprintf("purchase-threshold-%d", i), Amount: test.amount, CreditQuota: test.credit, Money: test.money, PaymentProvider: test.provider, Status: common.TopUpStatusSuccess}
				require.NoError(t, DB.Create(&order).Error)
				if test.purchase > 0 {
					require.NoError(t, DB.Create(&UserCreditPurchase{UserID: user.Id, SourceKind: "topup", SourceID: order.Id, SourceKey: fmt.Sprintf("topup:%d", order.Id), CreditedQuota: test.purchase}).Error)
				}
				policy := UserPurchaseRewardConfig{MinPurchaseQuota: test.minimum}
				qualified, err := historicalQualifyingPurchase(DB, user.Id, "redemption", 0, policy)
				require.NoError(t, err)
				assert.Equal(t, test.want, qualified)
				qualified, err = historicalQualifyingPurchase(DB, user.Id, "topup", order.Id, policy)
				require.NoError(t, err)
				assert.False(t, qualified, "the purchase currently being credited cannot become its own prior history")
			})
		}
	})

	t.Run("archived scores and approval hashes never trigger automatic review", func(t *testing.T) {
		setupUserCreditCore(t)
		now := common.GetTimestamp()
		owner := creditCoreUser(t, "archive-owner")
		child := creditCoreUser(t, "archive-child")
		require.NoError(t, DB.Create(&UserRiskState{UserID: owner.Id, Score: 100, Reasons: "old-score"}).Error)
		require.NoError(t, DB.Create(&UserRiskState{UserID: child.Id, Score: 100, Reasons: "other-score"}).Error)
		pair := []UserReward{
			rewardControlEntry(t, owner.Id, child.Id, "inviter", 10, now+300),
			rewardControlEntry(t, child.Id, owner.Id, "invitee", 10, now+300),
		}
		for i := range pair {
			require.NoError(t, DB.Model(&pair[i]).Updates(map[string]any{"reviewed_risk_hash": "archived-approval", "early_at": now - 1, "early_request_count": 0, "early_usage_span_seconds": 0}).Error)
			require.NoError(t, payUserReward(pair[i].ID, now))
			require.NoError(t, DB.First(&pair[i], pair[i].ID).Error)
			assert.Equal(t, UserRewardPending, pair[i].Status)
			assert.Equal(t, now+300, pair[i].DueAt)
		}
		require.NoError(t, DB.Model(&UserRiskState{}).Where("user_id = ?", child.Id).Updates(map[string]any{"score": 1, "reasons": "changed archive", "blocked": true}).Error)
		for i := range pair {
			require.NoError(t, payUserReward(pair[i].ID, now+300))
			require.NoError(t, DB.First(&pair[i], pair[i].ID).Error)
			assert.Equal(t, UserRewardPending, pair[i].Status)
			reason, err := GetUserRewardWaitReason(pair[i], now+300)
			require.NoError(t, err)
			assert.Equal(t, "earnings_paused", reason)
			assert.Equal(t, "archived-approval", pair[i].ReviewedRiskHash)
		}
		require.NoError(t, DB.Model(&UserRiskState{}).Where("user_id = ?", child.Id).Update("blocked", false).Error)
		for i := range pair {
			require.NoError(t, payUserReward(pair[i].ID, now+360))
			require.NoError(t, DB.First(&pair[i], pair[i].ID).Error)
			assert.Equal(t, UserRewardPaid, pair[i].Status)
			assert.Equal(t, "archived-approval", pair[i].ReviewedRiskHash)
		}
		var audits int64
		require.NoError(t, DB.Model(&UserRewardEvent{}).Count(&audits).Error)
		assert.Zero(t, audits, "automatic payment never creates scoring review events")
	})

	t.Run("policy previews stay read only and count rate or delay changes", func(t *testing.T) {
		setupUserCreditCore(t)
		now := common.GetTimestamp()
		user := creditCoreUser(t, "preview-existing")
		creditCoreUser(t, "preview-without-profile")
		require.NoError(t, DB.Create(&UserCreditProfile{UserID: user.Id, InvitedPurchasers: 1, ReferralPurchaseQuota: 100}).Error)
		require.NoError(t, DB.Create(&UserRiskState{UserID: user.Id, Score: 100, Blocked: true}).Error)
		require.NoError(t, DB.Create(&UserRiskEvent{UserID: user.Id, Kind: "auto_disabled", CreatedAt: now}).Error)
		config, err := GetUserCreditConfig()
		require.NoError(t, err)
		config.Levels[0].ReferralDelaySeconds = 300
		config.Levels = append(config.Levels, UserCreditLevel{ID: "partner", Name: "Partner", MinInvitedPurchasers: 1, MinReferralPurchaseQuota: 100, ReferralPercentage: 10, ReferralDelaySeconds: 120})
		preview, err := PreviewUserCreditPolicy(config)
		require.NoError(t, err)
		assert.EqualValues(t, 2, preview.UsersEvaluated)
		assert.Zero(t, preview.LevelChanges, "legacy profile totals are not verified top-ups")
		assert.EqualValues(t, 2, preview.ReferralBenefitChanges, "delay-only changes count for the basic level too")
		var profiles int64
		require.NoError(t, DB.Model(&UserCreditProfile{}).Count(&profiles).Error)
		assert.EqualValues(t, 1, profiles)
		stored, err := GetUserCreditConfig()
		require.NoError(t, err)
		assert.Len(t, stored.Levels, 1)
		health, err := GetUserOperationsHealth()
		require.NoError(t, err)
		payload, err := common.Marshal(health)
		require.NoError(t, err)
		assert.NotContains(t, string(payload), "recent_auto_disabled")
		assert.NotContains(t, string(payload), "auto_disable_spike")
		payload, err = common.Marshal(preview)
		require.NoError(t, err)
		var fields map[string]any
		require.NoError(t, common.Unmarshal(payload, &fields))
		assert.Len(t, fields, 7)
		assert.Equal(t, 0.0, fields["retained_until_review_users"])
		for _, name := range []string{"reservation_changes", "potential_risk_disables", "invitation_eligibility_changes"} {
			assert.NotContains(t, fields, name)
		}
	})

	t.Run("actions CAS audits rollback and terminal rewards", func(t *testing.T) {
		setupUserCreditCore(t)
		now := common.GetTimestamp()
		user := creditCoreUser(t, "reward-actions")
		reward := rewardControlEntry(t, user.Id, 0, "first_purchase", 5, now+100)
		for _, reason := range []string{"", "  ", strings.Repeat("界", 67), string([]byte{0xff})} {
			require.ErrorIs(t, ApplyUserRewardAction(reward.ID, user.Id, UserRewardAction{Action: "pause", Reason: reason}), ErrInvalidUserRewardAction)
		}
		require.NoError(t, ApplyUserRewardAction(reward.ID, user.Id, UserRewardAction{Action: "pause", Reason: strings.Repeat("界", 66)}))
		require.ErrorIs(t, ApplyUserRewardAction(reward.ID, user.Id, UserRewardAction{Action: "resume", Version: 0, Reason: "stale"}), ErrUserRewardConflict)
		require.ErrorIs(t, ApplyUserRewardAction(reward.ID, user.Id, UserRewardAction{Action: "retry", Version: 1, Reason: "cannot retry paused"}), ErrInvalidUserRewardAction)
		require.NoError(t, ApplyUserRewardAction(reward.ID, user.Id, UserRewardAction{Action: "resume", Version: 1, Reason: "review complete"}))
		require.NoError(t, ApplyUserRewardAction(reward.ID, user.Id, UserRewardAction{Action: "retry", Version: 2, Reason: "expedite next attempt"}))
		require.NoError(t, payUserReward(reward.ID, now))
		require.NoError(t, DB.First(&reward, reward.ID).Error)
		assert.Equal(t, UserRewardPending, reward.Status)
		// Audit failure rolls back the state transition as well as the version.
		forced := errors.New("audit insert rejected")
		callback := "test:reward_action_audit_rollback"
		require.NoError(t, DB.Callback().Create().Before("gorm:create").Register(callback, func(tx *gorm.DB) {
			if tx.Statement.Table == "user_reward_events" {
				tx.AddError(forced)
			}
		}))
		t.Cleanup(func() { _ = DB.Callback().Create().Remove(callback) })
		require.ErrorIs(t, ApplyUserRewardAction(reward.ID, user.Id, UserRewardAction{Action: "cancel", Version: reward.Version, Reason: "cancel request"}), forced)
		require.NoError(t, DB.Callback().Create().Remove(callback))
		retainedVersion := reward.Version
		require.NoError(t, DB.First(&reward, reward.ID).Error)
		assert.Equal(t, retainedVersion, reward.Version)
		assert.Equal(t, UserRewardPending, reward.Status)
		require.NoError(t, ApplyUserRewardAction(reward.ID, user.Id, UserRewardAction{Action: "cancel", Version: reward.Version, Reason: "cancel request"}))
		require.NoError(t, payUserReward(reward.ID, now+101))
		assert.Zero(t, getUserQuotaForPaymentGuardTest(t, user.Id))
		var events []UserRewardEvent
		require.NoError(t, DB.Where("reward_id = ?", reward.ID).Order("id").Find(&events).Error)
		require.Len(t, events, 4)
		assert.Equal(t, []string{"pause", "resume", "retry", "cancel"}, []string{events[0].Action, events[1].Action, events[2].Action, events[3].Action})
		assert.Equal(t, UserRewardPending, events[0].BeforeStatus)
		assert.Equal(t, UserRewardPaused, events[0].AfterStatus)
		assert.Equal(t, user.Id, events[3].ActorID)

		paid := rewardControlEntry(t, user.Id, 0, "first_purchase", 7, now)
		require.NoError(t, payUserReward(paid.ID, now))
		require.NoError(t, DB.First(&paid, paid.ID).Error)
		for _, action := range []string{"pause", "resume", "retry", "cancel"} {
			require.ErrorIs(t, ApplyUserRewardAction(paid.ID, user.Id, UserRewardAction{Action: action, Version: paid.Version, Reason: "cannot change paid reward"}), ErrInvalidUserRewardAction)
		}
		require.NoError(t, payUserReward(paid.ID, now+1))
		assert.Equal(t, 7, getUserQuotaForPaymentGuardTest(t, user.Id))
	})

	t.Run("resume and retry respect disabled accounts, holds, due dates and wallet limits", func(t *testing.T) {
		setupUserCreditCore(t)
		now := common.GetTimestamp()
		user := creditCoreUser(t, "reward-guards")
		reward := rewardControlEntry(t, user.Id, 0, "first_purchase", 7, now+100)
		require.NoError(t, ApplyUserRewardAction(reward.ID, user.Id, UserRewardAction{Action: "pause", Reason: "guard check"}))
		require.NoError(t, DB.Model(&user).Update("status", common.UserStatusDisabled).Error)
		require.ErrorIs(t, ApplyUserRewardAction(reward.ID, user.Id, UserRewardAction{Action: "resume", Version: 1, Reason: "try resume disabled"}), ErrUserRewardAccountDisabled)
		require.NoError(t, DB.Model(&user).Update("status", common.UserStatusEnabled).Error)
		require.NoError(t, DB.Create(&UserRiskState{UserID: user.Id, Blocked: true, NextCheckAt: now + 10000}).Error)
		require.ErrorIs(t, ApplyUserRewardAction(reward.ID, user.Id, UserRewardAction{Action: "resume", Version: 1, Reason: "try resume blocked"}), ErrUserRewardRiskBlocked)
		require.NoError(t, DB.Model(&UserRiskState{}).Where("user_id = ?", user.Id).Update("blocked", false).Error)
		require.NoError(t, ApplyUserRewardAction(reward.ID, user.Id, UserRewardAction{Action: "resume", Version: 1, Reason: "clearance complete"}))
		require.NoError(t, payUserReward(reward.ID, now))
		require.NoError(t, DB.First(&reward, reward.ID).Error)
		reason, err := GetUserRewardWaitReason(reward, now)
		require.NoError(t, err)
		assert.Equal(t, "waiting_due", reason)
		require.NoError(t, DB.Model(&user).Update("quota", common.MaxWalletQuota-6).Error)
		require.ErrorIs(t, payUserReward(reward.ID, now+101), ErrTopUpQuotaLimitExceeded)
		require.NoError(t, DB.First(&reward, reward.ID).Error)
		reason, err = GetUserRewardWaitReason(reward, now+101)
		require.NoError(t, err)
		assert.Equal(t, "wallet_limit", reason)
		require.NoError(t, DB.Model(&user).Update("quota", 0).Error)
		require.NoError(t, ApplyUserRewardAction(reward.ID, user.Id, UserRewardAction{Action: "retry", Version: reward.Version, Reason: "wallet quota now available"}))
		require.NoError(t, payUserReward(reward.ID, now+101))
		require.NoError(t, DB.First(&reward, reward.ID).Error)
		assert.Equal(t, UserRewardPaid, reward.Status)
		assert.Equal(t, 7, getUserQuotaForPaymentGuardTest(t, user.Id))
	})

	t.Run("concurrent due gifts ignore retired limits and pay each reward once", func(t *testing.T) {
		setupUserCreditCore(t)
		var row UserCreditConfigRecord
		require.NoError(t, DB.First(&row, 1).Error)
		stored := strings.TrimSuffix(row.ConfigJSON, "}") + `,"reward_control":{"daily_invitation_quota":1,"daily_first_purchase_quota":1,"daily_subscription_quota":1}}`
		require.NoError(t, DB.Model(&row).UpdateColumn("config_json", stored).Error)
		now := common.GetTimestamp()
		owner := creditCoreUser(t, "concurrent-gift-owner")
		child := creditCoreUser(t, "concurrent-gift-child")
		subscriber := creditCoreUser(t, "concurrent-gift-subscriber")
		inviter := rewardControlEntry(t, owner.Id, child.Id, "inviter", 10, now)
		invitee := rewardControlEntry(t, child.Id, owner.Id, "invitee", 11, now)
		first := rewardControlEntry(t, child.Id, 0, "first_purchase", 7, now)
		subscription := rewardControlEntry(t, subscriber.Id, 0, "first_subscription", 9, now)
		payouts := []UserReward{inviter, invitee, first, subscription, first}
		var wg sync.WaitGroup
		start := make(chan struct{})
		results := make([]error, len(payouts))
		for i, reward := range payouts {
			wg.Go(func() {
				<-start
				results[i] = payUserReward(reward.ID, now)
			})
		}
		close(start)
		wg.Wait()
		for _, err := range results {
			require.NoError(t, err)
		}
		for _, reward := range payouts[:4] {
			require.NoError(t, DB.First(&reward, reward.ID).Error)
			assert.Equal(t, UserRewardPaid, reward.Status)
			assert.Equal(t, now, reward.PaidAt)
		}
		require.NoError(t, DB.First(&owner, owner.Id).Error)
		assert.Equal(t, 10, owner.AffQuota)
		assert.Equal(t, 10, owner.AffHistoryQuota)
		assert.Equal(t, 18, getUserQuotaForPaymentGuardTest(t, child.Id))
		assert.Equal(t, 9, getUserQuotaForPaymentGuardTest(t, subscriber.Id))
	})

	t.Run("wait reason API exposes fixed codes instead of processing errors", func(t *testing.T) {
		setupUserCreditCore(t)
		now := common.GetTimestamp()
		user := creditCoreUser(t, "reward-wait-reasons")
		require.NoError(t, DB.Create(&UserCreditProfile{UserID: user.Id}).Error)
		require.NoError(t, DB.Create(&UserRiskState{UserID: user.Id, NextCheckAt: now + 10000}).Error)
		base := UserReward{UserID: user.Id, Kind: "first_purchase", Quota: 5, Destination: "wallet", Status: UserRewardPending, DueAt: now}
		for _, test := range []struct {
			name         string
			status       string
			pauseReason  string
			lastError    string
			cachePending bool
			dueAt        int64
			earlyAt      int64
			userStatus   int
			riskScore    int
			blocked      bool
			quota        int
			want         string
		}{
			{name: "due", dueAt: now + 100, want: "waiting_due"},
			{name: "early usage", dueAt: now + 100, earlyAt: now - 1, want: "waiting_due"},
			{name: "manual", status: UserRewardPaused, pauseReason: "operator reason", want: "manual_review"},
			{name: "risk paused", status: UserRewardPaused, pauseReason: "risk_review", want: "manual_review"},
			{name: "archived score", riskScore: 100},
			{name: "disabled", userStatus: common.UserStatusDisabled, want: "account_disabled"},
			{name: "blocked", blocked: true, want: "earnings_paused"},
			{name: "wallet", quota: common.MaxWalletQuota, want: "wallet_limit"},
			{name: "error", lastError: "private database connection details", want: "processing_error"},
			{name: "cache", status: UserRewardPaid, cachePending: true, want: "cache_sync_pending"},
			{name: "paid", status: UserRewardPaid},
			{name: "cancelled", status: UserRewardCancelled},
		} {
			t.Run(test.name, func(t *testing.T) {
				reward := base
				if test.status != "" {
					reward.Status = test.status
				}
				reward.PauseReason, reward.LastError, reward.CacheSyncPending = test.pauseReason, test.lastError, test.cachePending
				if test.riskScore > 0 {
					reward.Kind = "invitee"
				}
				if test.dueAt > 0 {
					reward.DueAt = test.dueAt
				}
				if test.earlyAt > 0 {
					reward.Kind, reward.EarlyAt, reward.EarlyRequestCount, reward.EarlyUsageSpanSeconds = "invitee", test.earlyAt, 3, 100
				}
				status := common.UserStatusEnabled
				if test.userStatus != 0 {
					status = test.userStatus
				}
				require.NoError(t, DB.Model(&user).Updates(map[string]any{"status": status, "quota": test.quota}).Error)
				require.NoError(t, DB.Model(&UserRiskState{}).Where("user_id = ?", user.Id).Updates(map[string]any{"score": test.riskScore, "blocked": test.blocked}).Error)
				reason, err := GetUserRewardWaitReason(reward, now)
				require.NoError(t, err)
				assert.Equal(t, test.want, reason)
			})
		}
	})

	t.Run("failed payment rolls back the credit and pending failures back off", func(t *testing.T) {
		setupUserCreditCore(t)
		now := common.GetTimestamp()
		user := creditCoreUser(t, "reward-rollback")
		reward := rewardControlEntry(t, user.Id, 0, "first_purchase", 7, now)
		forced := errors.New("payout transaction rejected")
		callback := "test:reward_credit_rollback"
		require.NoError(t, DB.Callback().Create().Before("gorm:create").Register(callback, func(tx *gorm.DB) {
			if tx.Statement.Table == "user_credit_profiles" {
				tx.AddError(forced)
			}
		}))
		t.Cleanup(func() { _ = DB.Callback().Create().Remove(callback) })
		require.ErrorIs(t, ProcessUserOperations(now), forced)
		require.NoError(t, DB.First(&reward, reward.ID).Error)
		assert.Equal(t, UserRewardPending, reward.Status)
		assert.Equal(t, 1, reward.Attempts)
		assert.Equal(t, now+60, reward.NextAttemptAt)
		require.NoError(t, ProcessUserOperations(now+59))
		require.ErrorIs(t, ProcessUserOperations(now+60), forced)
		require.NoError(t, DB.First(&reward, reward.ID).Error)
		assert.Equal(t, 2, reward.Attempts)
		assert.Zero(t, getUserQuotaForPaymentGuardTest(t, user.Id))
		assert.Equal(t, now+180, reward.NextAttemptAt)
		require.NoError(t, DB.Callback().Create().Remove(callback))
		other := rewardControlEntry(t, user.Id, 0, "first_purchase", 7, now)
		require.NoError(t, payUserReward(other.ID, now+61))
		require.NoError(t, DB.First(&other, other.ID).Error)
		assert.Equal(t, UserRewardPaid, other.Status)
		assert.Equal(t, 7, getUserQuotaForPaymentGuardTest(t, user.Id))
	})
}

func rewardControlEntry(t *testing.T, userID, relatedID int, kind string, quota int, dueAt int64) UserReward {
	t.Helper()
	destination := "wallet"
	if kind == "inviter" {
		destination = "affiliate"
	}
	reward := UserReward{RewardKey: fmt.Sprintf("control:%s:%s", kind, common.GetUUID()), UserID: userID, RelatedUserID: relatedID, Kind: kind, Quota: quota, Destination: destination, Status: UserRewardPending, DueAt: dueAt, NextAttemptAt: dueAt, CreatedAt: dueAt}
	require.NoError(t, DB.Create(&reward).Error)
	return reward
}

type userRewardFixedRiskHash struct {
	ReviewedRiskHash string `gorm:"type:char(64)"`
}

// TableName is intentionally supplied through DB.Table at the upgrade boundary.
type userRewardBeforeControl struct {
	ID                    int64  `gorm:"primaryKey"`
	RewardKey             string `gorm:"type:varchar(128);uniqueIndex"`
	UserID                int    `gorm:"index"`
	RelatedUserID         int    `gorm:"index"`
	Kind                  string `gorm:"type:varchar(32)"`
	Quota                 int    `gorm:"type:bigint"`
	Destination           string `gorm:"type:varchar(16)"`
	Status                string `gorm:"type:varchar(16);index:idx_user_reward_due,priority:1"`
	DueAt                 int64
	NextAttemptAt         int64 `gorm:"index:idx_user_reward_due,priority:2"`
	CacheSyncPending      bool  `gorm:"index"`
	EarlyAt               int64
	EarlyRequestCount     int
	EarlyUsageSpanSeconds int64
	Attempts              int
	LastError             string `gorm:"type:varchar(255)"`
	CreatedAt             int64
	PaidAt                int64
}
