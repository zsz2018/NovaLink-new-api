package model

import (
	"fmt"
	"os"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/setting/operation_setting"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/mysql"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
)

func TestUserOperationsOverviewDatabaseMatrix(t *testing.T) {
	for _, dialect := range []string{"sqlite", "mysql", "postgres"} {
		t.Run(dialect, func(t *testing.T) {
			var driver gorm.Dialector
			switch dialect {
			case "sqlite":
				driver = sqlite.Open(":memory:")
			case "mysql":
				dsn := os.Getenv("TEST_MYSQL_DSN")
				if dsn == "" {
					t.Skip("TEST_MYSQL_DSN is not configured")
				}
				driver = mysql.Open(dsn)
			case "postgres":
				dsn := os.Getenv("TEST_POSTGRES_DSN")
				if dsn == "" {
					t.Skip("TEST_POSTGRES_DSN is not configured")
				}
				driver = postgres.Open(dsn)
			}
			db, err := gorm.Open(driver, &gorm.Config{})
			require.NoError(t, err)
			connection, err := db.DB()
			require.NoError(t, err)
			connection.SetMaxOpenConns(1)
			previousDB, previousLogDB, previousType := DB, LOG_DB, common.MainDatabaseType()
			previousLog, previousExport, previousRedis := common.LogConsumeEnabled, common.DataExportEnabled, common.RedisEnabled
			DB, LOG_DB = db, db
			common.LogConsumeEnabled, common.DataExportEnabled, common.RedisEnabled = true, true, false
			common.SetMainDatabaseType(common.DatabaseType(dialect))
			initCol()
			t.Cleanup(func() {
				DB, LOG_DB = previousDB, previousLogDB
				common.LogConsumeEnabled, common.DataExportEnabled, common.RedisEnabled = previousLog, previousExport, previousRedis
				common.SetMainDatabaseType(previousType)
				initCol()
				assert.NoError(t, connection.Close())
			})
			legacyModels := []any{&User{}, &TopUp{}, &Redemption{}, &SubscriptionOrder{}, &QuotaData{}, &Log{}}
			newModels := []any{&PaymentReceipt{}, &UserOperationsUsageRun{}, &UserOperationsUsageCoverage{}}
			models := append(append(append([]any{}, legacyModels...), newModels...), UserOperationModels()...)
			require.NoError(t, db.Migrator().DropTable(models...))
			t.Cleanup(func() { assert.NoError(t, db.Migrator().DropTable(models...)) })
			// Upgrade the previous order schema with existing facts, and repeat
			// migration to protect restart idempotency without changing old columns.
			require.NoError(t, db.AutoMigrate(legacyModels...))
			legacyOrder := TopUp{TradeNo: "upgrade-order", Money: 12.34, Amount: 2, Status: common.TopUpStatusSuccess}
			require.NoError(t, db.Create(&legacyOrder).Error)
			// Upgrade an existing collector run without losing its old facts.
			previousRun := struct {
				ID        string `gorm:"primaryKey;type:varchar(64)"`
				StartedAt int64
				ClosedAt  int64
			}{ID: "upgrade-collector", StartedAt: 1, ClosedAt: 2}
			require.NoError(t, db.Table("user_operations_usage_runs").AutoMigrate(&previousRun))
			require.NoError(t, db.Table("user_operations_usage_runs").Create(&previousRun).Error)
			require.NoError(t, db.AutoMigrate(models...))
			require.NoError(t, db.AutoMigrate(models...))
			var preservedRun UserOperationsUsageRun
			require.NoError(t, db.First(&preservedRun, "id = ?", previousRun.ID).Error)
			assert.Equal(t, previousRun.StartedAt, preservedRun.StartedAt)
			assert.Equal(t, previousRun.ClosedAt, preservedRun.ClosedAt)
			assert.Zero(t, preservedRun.LastActiveAt)
			var upgraded TopUp
			require.NoError(t, db.First(&upgraded, legacyOrder.Id).Error)
			assert.Equal(t, legacyOrder, upgraded)
			var version string
			versionSQL := "SELECT version()"
			if dialect == "sqlite" {
				versionSQL = "SELECT sqlite_version()"
			}
			require.NoError(t, db.Raw(versionSQL).Scan(&version).Error)
			t.Logf("database version: %s", version)

			reset := func(t *testing.T) {
				t.Helper()
				for _, table := range models {
					require.NoError(t, db.Session(&gorm.Session{AllowGlobalUpdate: true}).Unscoped().Delete(table).Error)
				}
				require.NoError(t, db.Create(&UserAnnualLevelEpoch{ID: 1}).Error)
				operationsUsageCollector.Lock()
				operationsUsageCollector.run, operationsUsageCollector.coverage, operationsUsageCollector.broken = nil, nil, false
				operationsUsageCollector.Unlock()
				common.LogConsumeEnabled, common.DataExportEnabled = true, true
			}
			const start int64 = 1764547200 // 2025-12-01 UTC

			t.Run("boundaries_history_and_purchase_frequency", func(t *testing.T) {
				reset(t)
				users := []User{
					{Id: 101, Username: "renamed-user", AffCode: "ops-a", Status: common.UserStatusEnabled, Quota: 500, RequestCount: 1, CreatedAt: start + 1, LastLoginAt: start + 10, InviterId: 102},
					{Id: 102, Username: "inviter", AffCode: "ops-b", Status: common.UserStatusDisabled, Quota: -50, CreatedAt: start - 86400},
					{Id: 103, Username: "deleted", AffCode: "ops-c", Status: common.UserStatusEnabled, Quota: 9999, CreatedAt: start + 2},
					{Id: 104, Username: "new-buyer", AffCode: "ops-d", Status: common.UserStatusEnabled, CreatedAt: start + 3},
				}
				require.NoError(t, db.Create(&users).Error)
				require.NoError(t, db.Delete(&users[2]).Error)
				require.NoError(t, db.Create(&[]QuotaData{
					{UserID: 101, Username: "old-user-name", CreatedAt: start, Quota: 70, Count: 2},
					{UserID: 101, Username: "renamed-user", CreatedAt: start + 3600, Quota: 30, Count: 1},
					{UserID: 103, Username: "deleted", CreatedAt: start, Quota: 500, Count: 5},
					{UserID: 101, CreatedAt: start - 3600, Quota: 999, Count: 4},
					{UserID: 101, CreatedAt: start + 86400, Quota: 999, Count: 4},
				}).Error)
				topups := []TopUp{
					{UserId: 101, TradeNo: "ops-wallet", PaymentProvider: PaymentProviderEpay, PaymentMethod: "alipay", Amount: 2, Money: 14, CompleteTime: start, Status: common.TopUpStatusSuccess},
					{UserId: 101, TradeNo: "ops-pending", Amount: 10, Money: 70, CompleteTime: start + 100, Status: common.TopUpStatusPending},
					{UserId: 101, TradeNo: "ops-subscription", Amount: 100, Money: 20, CompleteTime: start + 100, Status: common.TopUpStatusSuccess},
					{UserId: 101, TradeNo: "ops-end-boundary", Amount: 5, Money: 35, CompleteTime: start + 86400, Status: common.TopUpStatusSuccess},
					{UserId: 104, TradeNo: "first-same-time", Amount: 1, Money: 7, CompleteTime: start + 200, Status: common.TopUpStatusSuccess},
					{UserId: 104, TradeNo: "repeat-same-time", PaymentProvider: PaymentProviderCreem, Amount: 100, Money: 1, CompleteTime: start + 200, Status: common.TopUpStatusSuccess},
				}
				require.NoError(t, db.Create(&topups).Error)
				require.NoError(t, db.Create(&SubscriptionOrder{UserId: 101, TradeNo: "ops-subscription", Status: common.TopUpStatusSuccess, Money: 20, CompleteTime: start + 100}).Error)
				codes := []Redemption{
					{Key: "history-code", Name: "sale", Quota: 50, UsedUserId: 101, Status: common.RedemptionCodeStatusUsed, RedeemedTime: start - 100},
					{Key: "period-code", Name: "sale", Quota: 300, UsedUserId: 101, Status: common.RedemptionCodeStatusDisabled, RedeemedTime: start + 200},
					{Key: "unused-code", Quota: 1000, Status: common.RedemptionCodeStatusEnabled},
					{Key: "gift-code", Kind: RedemptionKindGift, Quota: 1000, UsedUserId: 101, Status: common.RedemptionCodeStatusUsed, RedeemedTime: start + 200},
				}
				require.NoError(t, db.Create(&codes).Error)
				require.NoError(t, db.Delete(&codes[0]).Error)
				require.NoError(t, db.Delete(&codes[1]).Error)
				result, err := GetUserOperationsOverview(UserOperationsRange{Start: start, End: start + 86400})
				require.NoError(t, err)
				assert.EqualValues(t, 3, result.TotalUsers)
				assert.EqualValues(t, 2, result.EnabledUsers)
				assert.EqualValues(t, 1, result.DisabledUsers)
				assert.EqualValues(t, 1, result.ActiveUsers)
				assert.EqualValues(t, 2, result.InactiveUsers)
				assert.EqualValues(t, 500, result.PositiveQuota)
				assert.EqualValues(t, 50, result.DebtQuota)
				assert.EqualValues(t, 450, result.NetQuota)
				assert.EqualValues(t, 100, result.ConsumedQuota)
				assert.EqualValues(t, 3, result.SuccessfulTopups)
				assert.EqualValues(t, 3*common.QuotaPerUnit+100, result.OnlineTopupQuota)
				assert.EqualValues(t, 3*common.QuotaPerUnit+400, result.PurchasedQuota)
				assert.EqualValues(t, 300, result.RedeemedQuota)
				assert.EqualValues(t, 1, result.RedemptionCount)
				assert.EqualValues(t, 2, result.PurchasingUsers)
				assert.EqualValues(t, 4, result.PurchaseSummary.PurchaseCount)
				assert.EqualValues(t, 1, result.PurchaseSummary.FirstPurchaseCount)
				assert.EqualValues(t, 1, result.PurchaseSummary.FirstPurchaseUsers)
				assert.EqualValues(t, 3, result.PurchaseSummary.RepeatPurchaseCount)
				assert.EqualValues(t, 2, result.PurchaseSummary.RepeatPurchaseUsers)
				require.NotNil(t, result.PurchaseSummary.RepeatPurchaseRate)
				assert.Equal(t, 100.0, *result.PurchaseSummary.RepeatPurchaseRate)
				require.Len(t, result.ConsumptionRanking, 1)
				assert.Equal(t, "renamed-user", result.ConsumptionRanking[0].Username)
				assert.EqualValues(t, 100, result.ConsumptionRanking[0].Quota)
				require.Len(t, result.InvitationRanking, 1)
				assert.Equal(t, 102, result.InvitationRanking[0].UserID)
				assert.Empty(t, result.EffectiveInvitationRanking) // disabled inviter
				for _, row := range result.Payments {
					assert.Nil(t, row.Currency)
					assert.Nil(t, row.VerifiedAmount)
					assert.Equal(t, "unknown", row.Evidence)
				}
				require.Len(t, result.Days, 1)
				assert.EqualValues(t, 300, result.Days[0].RedeemedQuota)
				assert.Equal(t, result.OnlineTopupQuota, result.Days[0].OnlineTopupQuota)
				assert.Equal(t, result.PurchasedQuota, result.Days[0].PurchasedQuota)
				require.Len(t, result.RegistrationCohorts, 1)
				assert.EqualValues(t, 3, result.RegistrationCohorts[0].RegisteredUsers) // historical cohort retains deleted user
				assert.EqualValues(t, 1, result.RegistrationCohorts[0].PurchasingUsers)
				for _, period := range []UserOperationsRange{{Start: start, End: start}, {Start: -1, End: start}, {Start: start, End: start + 733*86400}, {Start: start, End: start + 1, TimezoneOffset: 841}} {
					_, err = GetUserOperationsOverview(period)
					assert.Error(t, err)
				}
				// A later range classifies both users from their complete earlier history.
				later, err := GetUserOperationsOverview(UserOperationsRange{Start: start + 86400, End: start + 2*86400})
				require.NoError(t, err)
				assert.EqualValues(t, 0, later.PurchaseSummary.FirstPurchaseCount)
				assert.EqualValues(t, 1, later.PurchaseSummary.RepeatPurchaseCount)
			})

			t.Run("timezone_partial_day_and_cohort_conversion", func(t *testing.T) {
				reset(t)
				users := []User{{Id: 201, Username: "west", AffCode: "tz-a", Status: 1, CreatedAt: start + 60}, {Id: 202, Username: "east", AffCode: "tz-b", Status: 1, CreatedAt: start + 86400 - 60}}
				require.NoError(t, db.Create(&users).Error)
				require.NoError(t, db.Create(&[]TopUp{{UserId: 201, TradeNo: "tz-before-end", Amount: 1, CompleteTime: start + 100, Status: common.TopUpStatusSuccess}, {UserId: 202, TradeNo: "tz-at-end", Amount: 1, CompleteTime: start + 86400, Status: common.TopUpStatusSuccess}}).Error)
				result, err := GetUserOperationsOverview(UserOperationsRange{Start: start, End: start + 86400, TimezoneOffset: 330})
				require.NoError(t, err)
				require.Len(t, result.Days, 2) // iteration starts at local midnight, not Start's wall-clock time
				assert.Equal(t, "2025-12-01", result.Days[0].Date)
				assert.Equal(t, "2025-12-02", result.Days[1].Date)
				assert.EqualValues(t, 1, result.Days[0].Registrations)
				assert.EqualValues(t, 1, result.Days[1].Registrations)
				assert.EqualValues(t, common.QuotaPerUnit, result.Days[0].PurchasedQuota)
				assert.Zero(t, result.Days[1].PurchasedQuota)
				assert.NotNil(t, result.Days[1].Payments)
				require.Len(t, result.RegistrationCohorts, 2)
				assert.EqualValues(t, 1, result.RegistrationCohorts[0].PurchasingUsers)
				assert.Zero(t, result.RegistrationCohorts[1].PurchasingUsers)
			})

			t.Run("effective_invitations", func(t *testing.T) {
				reset(t)
				users := []User{{Id: 301, Username: "host", AffCode: "host", Status: common.UserStatusEnabled, CreatedAt: start - 86400}}
				for id := 302; id <= 308; id++ {
					users = append(users, User{Id: id, Username: fmt.Sprintf("invitee-%d", id), AffCode: fmt.Sprintf("invite-%d", id), Status: common.UserStatusEnabled, InviterId: 301, CreatedAt: start + int64(id)})
				}
				require.NoError(t, db.Create(&users).Error)
				require.NoError(t, db.Model(&User{}).Where("id = ?", 305).Update("status", common.UserStatusDisabled).Error)
				require.NoError(t, db.Delete(&users[5]).Error) // 306
				require.NoError(t, db.Create(&UserRiskState{UserID: 307, Blocked: true}).Error)
				require.NoError(t, db.Create(&[]UserCreditUsage{
					{UserID: 302, RequestID: "settled", Quota: 1, CreatedAt: start + 500},
					{UserID: 303, RequestID: "free", Quota: 0, CreatedAt: start + 500},
					{UserID: 305, RequestID: "disabled-paid", Quota: 1, CreatedAt: start + 500},
					{UserID: 306, RequestID: "deleted-paid", Quota: 1, CreatedAt: start + 500},
					{UserID: 307, RequestID: "blocked-paid", Quota: 1, CreatedAt: start + 500},
					{UserID: 308, RequestID: "outside", Quota: 1, CreatedAt: start + 86400},
				}).Error)
				require.NoError(t, db.Create(&TopUp{UserId: 304, TradeNo: "invited-purchase", Amount: 1, CompleteTime: start + 500, Status: common.TopUpStatusSuccess}).Error)
				result, err := GetUserOperationsOverview(UserOperationsRange{Start: start, End: start + 86400})
				require.NoError(t, err)
				require.Len(t, result.InvitationRanking, 1)
				assert.EqualValues(t, 6, result.InvitationRanking[0].Count)
				require.Len(t, result.EffectiveInvitationRanking, 1)
				assert.EqualValues(t, 3, result.EffectiveInvitationRanking[0].Count)
				assert.Equal(t, "host", result.EffectiveInvitationRanking[0].Username)
				require.NoError(t, db.Create(&UserRiskState{UserID: 301, Blocked: true}).Error)
				result, err = GetUserOperationsOverview(UserOperationsRange{Start: start, End: start + 86400})
				require.NoError(t, err)
				require.Len(t, result.EffectiveInvitationRanking, 1)
				assert.EqualValues(t, 3, result.EffectiveInvitationRanking[0].Count, "an earnings hold does not erase observed invitation activity")
			})

			t.Run("mature_retention_and_unknown_history", func(t *testing.T) {
				reset(t)
				// Offset -03:30 gives target-day boundaries away from UTC hours.
				location := time.FixedZone("test", -210*60)
				registered := time.Date(2025, 12, 1, 12, 0, 0, 0, location).Unix()
				target := time.Date(2025, 12, 2, 0, 0, 0, 0, location).Unix()
				users := []User{{Id: 401, Username: "retained", AffCode: "ret-a", Status: 1, CreatedAt: registered}, {Id: 402, Username: "not-retained", AffCode: "ret-b", Status: 1, CreatedAt: registered}, {Id: 403, Username: "unknown", AffCode: "ret-c", Status: 1, CreatedAt: registered + 86400}, {Id: 404, Username: "immature", AffCode: "ret-d", Status: 1, CreatedAt: registered + 2*86400}}
				require.NoError(t, db.Create(&users).Error)
				require.NoError(t, db.Create(&[]UserCreditUsage{{UserID: 401, RequestID: "d1-start", Quota: 10, CreatedAt: target}, {UserID: 402, RequestID: "d1-end", Quota: 10, CreatedAt: target + 86400}, {UserID: 403, RequestID: "unknown-observation", Quota: 10, CreatedAt: target + 86400 + 1}}).Error)
				period := UserOperationsRange{Start: registered - 12*3600, End: target + 2*86400, TimezoneOffset: -210}
				result, err := GetUserOperationsOverview(period)
				require.NoError(t, err)
				assert.Equal(t, "unavailable", result.UsageRetention[0].Status)
				assert.EqualValues(t, 3, result.UsageRetention[0].MatureUsers)
				assert.EqualValues(t, 3, result.UsageRetention[0].UnknownUsers)
				assert.Nil(t, result.UsageRetention[0].Rate)
				assert.Equal(t, "immature", result.UsageRetention[1].Status)
				require.NoError(t, db.Create(&UserOperationsUsageRun{ID: "run-a", StartedAt: target, ClosedAt: target + 86400}).Error)
				require.NoError(t, db.Create(&UserOperationsUsageCoverage{RunID: "run-a", StartAt: target, EndAt: target + 86400}).Error)
				result, err = GetUserOperationsOverview(period)
				require.NoError(t, err)
				retention := result.UsageRetention[0]
				assert.Equal(t, "partial", retention.Status)
				assert.EqualValues(t, 2, retention.EligibleUsers)
				assert.EqualValues(t, 1, retention.UnknownUsers)
				assert.EqualValues(t, 1, retention.RetainedUsers)
				require.NotNil(t, retention.Rate)
				assert.Equal(t, 50.0, *retention.Rate)
				completePeriod := period
				completePeriod.End = target + 86400
				completeResult, err := GetUserOperationsOverview(completePeriod)
				require.NoError(t, err)
				assert.Equal(t, "available", completeResult.UsageRetention[0].Status)
				assert.Empty(t, completeResult.UsageRetention[0].Reason)
				assert.Zero(t, completeResult.UsageRetention[0].UnknownUsers)
				completePeriod.End--
				immatureResult, err := GetUserOperationsOverview(completePeriod)
				require.NoError(t, err)
				assert.Equal(t, "immature", immatureResult.UsageRetention[0].Status)
				assert.Nil(t, immatureResult.UsageRetention[0].Rate)
				// A second potentially-live run with no coverage invalidates the
				// overlap; a healthy first run cannot mask a failed writer.
				require.NoError(t, db.Create(&UserOperationsUsageRun{ID: "crashed", StartedAt: target + 1}).Error)
				result, err = GetUserOperationsOverview(period)
				require.NoError(t, err)
				assert.Nil(t, result.UsageRetention[0].Rate)
				assert.Zero(t, result.UsageRetention[0].EligibleUsers)
				// Explicit shutdown evidence permits subsequent healthy runs.
				require.NoError(t, db.Model(&UserOperationsUsageRun{}).Where("id = ?", "crashed").Update("closed_at", target+1).Error)
				result, err = GetUserOperationsOverview(period)
				require.NoError(t, err)
				assert.EqualValues(t, 2, result.UsageRetention[0].EligibleUsers)
				// Seven/thirty day rates need their own complete target days.
				for _, day := range []int{7, 30} {
					dayStart := target + int64(day-1)*86400
					runID := fmt.Sprintf("day-%d", day)
					require.NoError(t, db.Create(&UserOperationsUsageRun{ID: runID, StartedAt: dayStart, ClosedAt: dayStart + 86400}).Error)
					require.NoError(t, db.Create(&UserOperationsUsageCoverage{RunID: runID, StartAt: dayStart, EndAt: dayStart + 86400}).Error)
				}
				period.End = target + 31*86400
				result, err = GetUserOperationsOverview(period)
				require.NoError(t, err)
				for _, row := range result.UsageRetention[1:] {
					assert.EqualValues(t, 2, row.EligibleUsers)
					require.NotNil(t, row.Rate)
					assert.Zero(t, *row.Rate)
				}
				// Display exports may be disabled; certified settlement facts still
				// support retention, whereas hourly totals are explicitly unavailable.
				common.LogConsumeEnabled, common.DataExportEnabled = false, false
				result, err = GetUserOperationsOverview(period)
				require.NoError(t, err)
				assert.False(t, result.UsageDataAvailable)
				assert.NotNil(t, result.UsageRetention[0].Rate)
				common.LogConsumeEnabled, common.DataExportEnabled = true, true
				require.NoError(t, db.Migrator().DropTable(&QuotaData{}))
				result, err = GetUserOperationsOverview(period)
				require.NoError(t, err)
				assert.False(t, result.UsageDataAvailable)
				assert.NotNil(t, result.UsageRetention[0].Rate)
				require.NoError(t, db.AutoMigrate(&QuotaData{}))
				require.NoError(t, db.Migrator().DropTable(&UserOperationsUsageCoverage{}))
				result, err = GetUserOperationsOverview(period)
				require.NoError(t, err)
				assert.Equal(t, "usage_collection_unavailable", result.UsageRetention[0].Reason)
				assert.Nil(t, result.UsageRetention[0].Rate)
				require.NoError(t, db.AutoMigrate(&UserOperationsUsageCoverage{}))
			})

			t.Run("collector_heartbeat_failure_and_shutdown", func(t *testing.T) {
				reset(t)
				require.NoError(t, StartUserOperationsUsageCollection(start))
				require.NoError(t, HeartbeatUserOperationsUsageCollection(start+15))
				// Invalid usage represents an unrecordable settlement: subsequent
				// heartbeat must begin a new interval, leaving the failed span unknown.
				require.Error(t, RecordUserOperationsUsage(0, "failed", 10, start+16))
				require.NoError(t, HeartbeatUserOperationsUsageCollection(start+30))
				require.NoError(t, HeartbeatUserOperationsUsageCollection(start+45))
				require.NoError(t, HeartbeatUserOperationsUsageCollection(start+100)) // delayed heartbeat also breaks
				require.NoError(t, CloseUserOperationsUsageCollection(start+110))
				var runs []UserOperationsUsageRun
				var coverage []UserOperationsUsageCoverage
				require.NoError(t, db.Find(&runs).Error)
				require.NoError(t, db.Order("start_at").Find(&coverage).Error)
				require.Len(t, runs, 1)
				assert.Equal(t, start+110, runs[0].ClosedAt)
				assert.True(t, userOperationsUsageWindowCovered(start, start+15, runs, coverage))
				assert.False(t, userOperationsUsageWindowCovered(start, start+45, runs, coverage))
				assert.True(t, userOperationsUsageWindowCovered(start+30, start+45, runs, coverage))
				assert.False(t, userOperationsUsageWindowCovered(start+45, start+100, runs, coverage))
				assert.True(t, userOperationsUsageWindowCovered(start+100, start+110, runs, coverage))
				assert.False(t, userOperationsUsageWindowCovered(start+110, start+120, runs, coverage))
			})

			t.Run("stopped_collection_recovery_preserves_gaps_and_reopens_resumed_writer", func(t *testing.T) {
				reset(t)
				now := common.GetTimestamp()
				old := UserOperationsUsageRun{ID: "stopped-run", StartedAt: now - 3600, LastActiveAt: now - 1800}
				require.NoError(t, db.Create(&old).Error)
				interval := UserOperationsUsageCoverage{RunID: old.ID, StartAt: old.StartedAt, EndAt: now - 1800}
				require.NoError(t, db.Create(&interval).Error)
				require.NoError(t, StartUserOperationsUsageCollection(now-100))
				rows, total, err := GetUserOperationsCollectionRuns(0, 20)
				require.NoError(t, err)
				assert.EqualValues(t, 2, total)
				require.Len(t, rows, 2)
				assert.False(t, rows[0].CanClose, "the current process cannot be administratively closed")
				assert.Equal(t, "stale", rows[1].Status)
				assert.True(t, rows[1].CanClose)
				change := UserOperationsCollectionClose{LastCoverageAt: interval.EndAt, ConfirmedStopped: true, Reason: "confirmed local process exited"}
				invalid := change
				invalid.ConfirmedStopped = false
				require.Error(t, CloseStoppedUserOperationsCollection(old.ID, invalid))
				invalid = change
				invalid.LastCoverageAt--
				require.ErrorIs(t, CloseStoppedUserOperationsCollection(old.ID, invalid), ErrUserOperationsCollectionChanged)
				// A new settled request keeps a remote process active even if its
				// coverage heartbeat has not advanced since the operator's snapshot.
				require.NoError(t, db.Model(&old).Update("last_active_at", now).Error)
				require.ErrorIs(t, CloseStoppedUserOperationsCollection(old.ID, change), ErrUserOperationsCollectionActive)
				require.NoError(t, db.Model(&old).Update("last_active_at", now-1800).Error)
				require.NoError(t, CloseStoppedUserOperationsCollection(old.ID, change))
				require.NoError(t, CloseStoppedUserOperationsCollection(old.ID, change), "closed records are idempotent")
				require.NoError(t, db.First(&old, "id = ?", old.ID).Error)
				assert.GreaterOrEqual(t, old.ClosedAt, now)
				require.NoError(t, db.First(&interval, interval.ID).Error)
				assert.Equal(t, now-1800, interval.EndAt, "recovery never fills an unobserved outage")
				currentID := operationsUsageCollector.run.ID
				confirmedRuns := []UserOperationsUsageRun{old, *operationsUsageCollector.run}
				futureStart := old.ClosedAt + 1
				confirmedCoverage := []UserOperationsUsageCoverage{interval, {RunID: currentID, StartAt: futureStart, EndAt: futureStart + 3600}}
				assert.True(t, userOperationsUsageWindowCovered(futureStart, futureStart+3600, confirmedRuns, confirmedCoverage), "closed old processes do not poison future complete observations")
				assert.False(t, userOperationsUsageWindowCovered(now-1700, now-1600, confirmedRuns, confirmedCoverage), "the historical outage stays unknown")
				require.ErrorIs(t, CloseStoppedUserOperationsCollection(currentID, UserOperationsCollectionClose{LastCoverageAt: now - 100, ConfirmedStopped: true, Reason: "not stopped"}), ErrUserOperationsCollectionActive)
				// Simulate a different administrator incorrectly confirming this
				// process stopped: the next writer must reopen before recording.
				require.NoError(t, db.Model(&UserOperationsUsageRun{}).Where("id = ?", currentID).Update("closed_at", now-10).Error)
				user := User{Username: "resumed-writer", AffCode: "resumed-writer", Status: common.UserStatusEnabled}
				require.NoError(t, db.Create(&user).Error)
				// A Realtime socket can settle multiple individually bounded responses.
				quota := common.MaxQuota + 1
				require.NoError(t, RecordUserOperationsUsage(user.Id, "resumed-paid-request", quota, now))
				var usage UserCreditUsage
				require.NoError(t, db.Where("user_id = ? AND request_id = ?", user.Id, "resumed-paid-request").Take(&usage).Error)
				assert.Equal(t, quota, usage.Quota)
				var reopened UserOperationsUsageRun
				require.NoError(t, db.First(&reopened, "id = ?", currentID).Error)
				assert.Zero(t, reopened.ClosedAt)
				assert.Equal(t, now, reopened.LastActiveAt)
				require.NoError(t, HeartbeatUserOperationsUsageCollection(now+15))
				var intervals []UserOperationsUsageCoverage
				require.NoError(t, db.Where("run_id = ?", currentID).Order("start_at").Find(&intervals).Error)
				require.Len(t, intervals, 2)
				assert.Equal(t, now+15, intervals[1].StartAt, "resumed writers begin a new coverage segment")
			})

			t.Run("daily_revenue_uses_verified_receipts_and_retained_redemptions", func(t *testing.T) {
				reset(t)
				originalRate := operation_setting.USDExchangeRate
				operation_setting.USDExchangeRate = 8
				t.Cleanup(func() { operation_setting.USDExchangeRate = originalRate })
				midnight := start + 16*3600 // Next date at UTC+08:00.
				for i, money := range []string{"64", "2", "100", ""} {
					trade := fmt.Sprintf("revenue-%d", i)
					order := TopUp{UserId: 101, TradeNo: trade, PaymentProvider: PaymentProviderStripe, PaymentMethod: PaymentMethodStripe, Money: 1, CompleteTime: midnight - 1, Status: common.TopUpStatusSuccess}
					require.NoError(t, db.Create(&order).Error)
					if money != "" {
						currency := []string{"CNY", "USD", "JPY"}[i]
						require.NoError(t, db.Create(&PaymentReceipt{TradeNo: trade, Amount: money, Currency: currency, Source: "verified", VerifiedAt: midnight, PaidAt: midnight - 1, PaymentProvider: PaymentProviderStripe, PaymentMethod: PaymentMethodStripe}).Error)
					}
				}
				codes := []Redemption{
					{Key: "revenue-retained", Quota: int(common.QuotaPerUnit * 12.5), UsedUserId: 101, RedeemedTime: midnight - 1, Status: common.RedemptionCodeStatusUsed},
					{Key: "revenue-current", Quota: int(common.QuotaPerUnit), UsedUserId: 101, RedeemedTime: midnight, Status: common.RedemptionCodeStatusUsed},
					{Key: "revenue-unused", Quota: 500, Status: common.RedemptionCodeStatusEnabled},
				}
				require.NoError(t, db.Create(&codes).Error)
				require.NoError(t, db.Delete(&codes[0]).Error)
				period := UserOperationsRange{Start: start, End: midnight + 2*86400, TimezoneOffset: 480}
				result, err := GetUserOperationsOverview(period)
				require.NoError(t, err)
				require.NotNil(t, result.RevenueUSDExchangeRate)
				assert.Equal(t, 8.0, *result.RevenueUSDExchangeRate)
				require.Len(t, result.Days, 3)
				for i, expected := range []struct {
					date                            string
					verified, redeemed, total       float64
					redemptions, included, excluded int64
				}{
					{"2025-12-01", 80, 100, 180, 1, 3, 2},
					{"2025-12-02", 0, 8, 8, 1, 1, 0},
					{"2025-12-03", 0, 0, 0, 0, 0, 0},
				} {
					day := result.Days[i]
					assert.Equal(t, expected.date, day.Date)
					assert.Equal(t, expected.redemptions, day.RedemptionCount)
					require.NotNil(t, day.Revenue)
					require.NotNil(t, day.Revenue.VerifiedCNY)
					require.NotNil(t, day.Revenue.RedemptionCNY)
					require.NotNil(t, day.Revenue.TotalCNY)
					assert.Equal(t, expected.verified, *day.Revenue.VerifiedCNY)
					assert.Equal(t, expected.redeemed, *day.Revenue.RedemptionCNY)
					assert.Equal(t, expected.total, *day.Revenue.TotalCNY)
					assert.Equal(t, expected.included, day.Revenue.IncludedCount)
					assert.Equal(t, expected.excluded, day.Revenue.ExcludedCount)
				}

				operation_setting.USDExchangeRate = 0
				result, err = GetUserOperationsOverview(period)
				require.NoError(t, err)
				assert.Nil(t, result.RevenueUSDExchangeRate)
				require.NotNil(t, result.Days[0].Revenue.TotalCNY)
				assert.Equal(t, 64.0, *result.Days[0].Revenue.TotalCNY)
				assert.EqualValues(t, 4, result.Days[0].Revenue.ExcludedCount)
				assert.Nil(t, result.Days[1].Revenue.RedemptionCNY)
				assert.Nil(t, result.Days[1].Revenue.TotalCNY)
			})

			t.Run("monitor_operating_matched_sales_and_ledger", func(t *testing.T) {
				reset(t)
				oldUnit := common.QuotaPerUnit
				common.QuotaPerUnit = 100
				t.Cleanup(func() { common.QuotaPerUnit = oldUnit })
				end := start + 100
				for i, sale := range []struct {
					trade, amount, currency string
					quota, purchaseUser     int
					at                      int64
				}{
					{"verified-usd", "12.34", "USD", 200, 501, start},
					{"verified-cny", "5.50", "CNY", 300, 501, start + 1},
					{"unsupported-eur", "99", "EUR", 800, 501, start + 2},
					{"legacy-no-receipt", "", "", 800, 501, start + 3},
					{"legacy-no-face", "90", "CNY", 0, 501, start + 4},
					{"different-purchase-user", "90", "CNY", 800, 502, start + 5},
					{"outside", "90", "CNY", 800, 501, end},
				} {
					order := TopUp{UserId: 501, TradeNo: sale.trade, PaymentProvider: PaymentProviderStripe, Money: 999, Amount: 999, CreateTime: start - 1, CompleteTime: sale.at, Status: common.TopUpStatusSuccess}
					require.NoError(t, db.Create(&order).Error)
					if sale.quota > 0 {
						require.NoError(t, db.Create(&UserCreditPurchase{UserID: sale.purchaseUser, SourceKind: "topup", SourceID: order.Id, SourceKey: fmt.Sprintf("topup:%d", order.Id), CreditedQuota: sale.quota, CreatedAt: sale.at}).Error)
					}
					if sale.amount != "" {
						require.NoError(t, db.Create(&PaymentReceipt{TradeNo: sale.trade, OrderKind: "wallet", UserID: order.UserId, PaymentProvider: order.PaymentProvider,
							Amount: sale.amount, Currency: sale.currency, PaidAt: sale.at, VerifiedAt: end + int64(i), Source: "authenticated callback"}).Error)
					}
				}
				require.NoError(t, db.Create(&SubscriptionOrder{UserId: 501, TradeNo: "separate-sub", CompleteTime: start, Status: common.TopUpStatusSuccess, PaymentProvider: PaymentProviderStripe}).Error)
				require.NoError(t, db.Create(&TopUp{UserId: 501, TradeNo: "separate-sub", CompleteTime: start, Status: common.TopUpStatusSuccess}).Error)
				require.NoError(t, db.Create(&PaymentReceipt{TradeNo: "separate-sub", OrderKind: "subscription", UserID: 501, PaymentProvider: PaymentProviderStripe,
					Amount: "4", Currency: "USD", PaidAt: start, VerifiedAt: start, Source: "authenticated callback"}).Error)
				code := Redemption{Key: "monitor-retained-code", Quota: 50, Status: common.RedemptionCodeStatusUsed, UsedUserId: 501, RedeemedTime: start}
				require.NoError(t, db.Create(&code).Error)
				require.NoError(t, db.Delete(&code).Error)
				require.NoError(t, db.Create(&Redemption{Key: "monitor-unused-code", Quota: 800, Status: common.RedemptionCodeStatusEnabled, RedeemedTime: start}).Error)
				legacy := User{Id: 501, Username: "monitor-historic-user", AffCode: "monitor-legacy", CreatedAt: start + 1}
				require.NoError(t, db.Create(&legacy).Error)
				require.NoError(t, db.Delete(&legacy).Error)
				require.NoError(t, db.Create(&UserRegistrationGift{UserID: 502, SignupQuota: 20, InviteeQuota: 50, InviterQuota: 100, GrantedAt: start}).Error)
				require.NoError(t, db.Create(&[]UserReward{
					{RewardKey: "paid-first", Kind: "first_purchase", Quota: 30, Status: UserRewardPaid, CreatedAt: start - 1, PaidAt: start},
					{RewardKey: "paid-sub", Kind: "first_subscription", Quota: 40, Status: UserRewardPaid, CreatedAt: start - 1, PaidAt: start},
					{RewardKey: "pending-first", Kind: "first_purchase", Quota: 30, Status: UserRewardPending, CreatedAt: start},
					{RewardKey: "paused-sub", Kind: "first_subscription", Quota: 20, Status: UserRewardPaused, CreatedAt: start},
					{RewardKey: "cancelled-sub", Kind: "first_subscription", Quota: 400, Status: UserRewardCancelled, CreatedAt: start},
				}).Error)
				for i, entry := range []UserReferralEntry{
					{UserID: 501, RelatedID: 1, Kind: "release", Quota: 100, CreatedAt: start - 1},
					{UserID: 501, RelatedID: 2, Kind: "reverse", Quota: 7, CreatedAt: start},
					{UserID: 501, RelatedID: 2, Kind: "release", Quota: 50, CreatedAt: start},
					{UserID: 501, RelatedID: 2, Kind: "reverse", Quota: 5, CreatedAt: start},
					{UserID: 501, RelatedID: 2, Kind: "refund_reward", Quota: 8, CreatedAt: start + 1},
					{UserID: 501, RelatedID: 2, Kind: "usage_refund", Quota: 4, CreatedAt: start + 1},
					{UserID: 501, RelatedID: 1, Kind: "reverse", Quota: 10, CreatedAt: start + 1},
					{UserID: 501, RelatedID: 2, Kind: "reverse", Quota: 1, CreatedAt: end},
					{UserID: 502, RelatedID: 2, Kind: "reverse", Quota: 4, CreatedAt: start + 1},
					{UserID: 501, RelatedID: 2, Kind: "transfer", Quota: 15, CreatedAt: start + 1},
					{UserID: 501, RelatedID: 2, Kind: "withdrawal_paid", Quota: 15, CreatedAt: start + 1},
					{UserID: 501, RelatedID: 2, Kind: userReferralPurchaseRefund, PurchaseQuota: 10, CreatedAt: start + 1},
				} {
					entry.BusinessKey = fmt.Sprintf("monitor-entry:%d", i)
					require.NoError(t, db.Create(&entry).Error)
				}
				require.NoError(t, db.Create(&UserReferralReward{SourceKey: "live-pending", Quota: 20, ReversedQuota: 3, Status: UserReferralPending, CreatedAt: end}).Error)
				require.NoError(t, db.Create(&[]UserReferralPurchaseEvent{
					{SourceKey: "live-pending", Basis: UserReferralBasisPurchase, Processed: true, CreatedAt: start},
					{SourceKey: "queued-consumption", Basis: UserReferralBasisConsumption, EligibleConsumptionQuota: 150, PendingUsageReversalQuota: 20, Percentage: 10, CreatedAt: start},
				}).Error)
				cutover := UserReferralCutover{ConfigVersion: 9, EffectiveAt: start}
				require.NoError(t, db.Create(&cutover).Error)
				require.NoError(t, db.Create(&UserReferralCutoverLot{CutoverID: cutover.ID, LotID: 100, SourceKey: "queued-cutover", RemainingQuota: 20}).Error)
				require.NoError(t, db.Create(&UserReferralCutoverLot{CutoverID: cutover.ID, LotID: 101, SourceKey: "materialized-cutover", RemainingQuota: 15, Materialized: true}).Error)
				require.NoError(t, db.Create(&UserReferralReward{SourceKey: "materialized-cutover", CutoverID: cutover.ID, Quota: 15, ReversedQuota: 5, Status: UserReferralPending, CreatedAt: end}).Error)
				legacyRelease := UserReferralReward{UserID: 503, SourceKey: "legacy-release", Quota: 200, Status: UserReferralAvailable, CreatedAt: start - 2, ReleasedAt: start - 1}
				require.NoError(t, db.Create(&legacyRelease).Error)
				require.NoError(t, db.Create(&UserReferralEntry{UserID: legacyRelease.UserID, RelatedID: legacyRelease.ID,
					BusinessKey: "legacy-release-reversal", Kind: "reverse", Quota: 20, CreatedAt: start}).Error)

				facts, err := GetMonitorOperatingFacts(start, end, 7)
				require.NoError(t, err)
				assert.Equal(t, "91.88", facts.OnlineReceiptsCNY.String())
				assert.Equal(t, "95.38", facts.GrossReceiptsCNY.String())
				assert.Equal(t, "38.5", facts.PaidFaceCNY.String())
				assert.Equal(t, "28", facts.SubscriptionReceiptsCNY.String())
				assert.Equal(t, "16.8", facts.GiftsCNY.String())
				assert.Equal(t, "3.5", facts.PendingGiftsCNY.String())
				assert.Equal(t, "1.61", facts.ReleasedCommissionCNY.String())
				assert.Equal(t, "4.2", facts.PendingCommissionCNY.String())
				assert.Equal(t, 3, facts.Included)
				assert.Equal(t, 4, facts.Excluded)
				assert.Equal(t, []string{"cash_refund_amount_unknown", "cash_refund_coverage_unknown", "commission_history_unknown", "gift_history_unknown", "missing_paid_face", "missing_verified_receipt", "payment_fee_coverage_unknown", "redemption_cash_unknown", "subscription_face_unknown", "unsupported_receipt_currency"}, facts.Issues)
				common.QuotaPerUnit = 0
				facts, err = GetMonitorOperatingFacts(start, end, 7)
				require.NoError(t, err)
				assert.True(t, facts.GrossReceiptsCNY.IsZero())
				assert.True(t, facts.PaidFaceCNY.IsZero())
				assert.Equal(t, "28", facts.SubscriptionReceiptsCNY.String())
				assert.Zero(t, facts.Included)
				assert.Equal(t, 7, facts.Excluded)
				assert.Contains(t, facts.Issues, "quota_face_unavailable")
			})

			t.Run("monitor_operating_immediate_gifts_at_write", func(t *testing.T) {
				reset(t)
				oldSignup, oldInvitee, oldInviter, oldUnit := common.QuotaForNewUser, common.QuotaForInvitee, common.QuotaForInviter, common.QuotaPerUnit
				payment := operation_setting.GetPaymentSetting()
				oldPayment := *payment
				common.QuotaForNewUser, common.QuotaForInvitee, common.QuotaForInviter, common.QuotaPerUnit = 30, 20, 50, 100
				payment.ComplianceConfirmed, payment.ComplianceTermsVersion = true, operation_setting.CurrentComplianceTermsVersion
				t.Cleanup(func() {
					common.QuotaForNewUser, common.QuotaForInvitee, common.QuotaForInviter, common.QuotaPerUnit = oldSignup, oldInvitee, oldInviter, oldUnit
					*payment = oldPayment
				})
				inviter := User{Username: "monitor-gifts-inviter", CreatedAt: start, AffCode: "monitor-inviter", Status: common.UserStatusEnabled}
				require.NoError(t, db.Create(&inviter).Error)
				child := User{Username: "monitor-gift-invitee", Status: common.UserStatusEnabled}
				require.NoError(t, db.Transaction(func(tx *gorm.DB) error { return child.InsertWithTx(tx, inviter.Id) }))
				var grant UserRegistrationGift
				require.NoError(t, db.First(&grant, "user_id = ?", child.Id).Error)
				assert.Equal(t, UserRegistrationGift{UserID: child.Id, SignupQuota: 30, InviteeQuota: 20, InviterQuota: 50, GrantedAt: grant.GrantedAt}, grant)
				require.NoError(t, db.Delete(&child).Error)

				rollback := fmt.Errorf("rollback account creation")
				require.ErrorIs(t, db.Transaction(func(tx *gorm.DB) error {
					other := User{Username: "monitor-gift-rollback", Status: common.UserStatusEnabled}
					require.NoError(t, other.InsertWithTx(tx, inviter.Id))
					return rollback
				}), rollback)
				// Record known zero even when payment compliance precludes all invitation gifts.
				common.QuotaForNewUser = 0
				payment.ComplianceConfirmed = false
				zero := User{Username: "monitor-gift-zero", Status: common.UserStatusEnabled}
				require.NoError(t, db.Transaction(func(tx *gorm.DB) error { return zero.InsertWithTx(tx, inviter.Id) }))
				for range 2 {
					require.NoError(t, db.AutoMigrate(&UserRegistrationGift{}))
				}
				var count int64
				require.NoError(t, db.Model(&UserRegistrationGift{}).Count(&count).Error)
				assert.EqualValues(t, 2, count)
				common.QuotaForNewUser, common.QuotaForInvitee, common.QuotaForInviter = 800, 900, 1000
				facts, err := GetMonitorOperatingFacts(grant.GrantedAt, common.GetTimestamp()+1, 7)
				require.NoError(t, err)
				assert.Equal(t, "7", facts.GiftsCNY.String())
				assert.NotContains(t, facts.Issues, "gift_history_unknown")
				history, err := GetMonitorOperatingFacts(start, common.GetTimestamp()+1, 7)
				require.NoError(t, err)
				assert.Equal(t, "7", history.GiftsCNY.String())
				assert.Contains(t, history.Issues, "gift_history_unknown")
			})

			t.Run("receipts_currencies_idempotency_and_atomicity", func(t *testing.T) {
				reset(t)
				user := User{Id: 501, Username: "paying", AffCode: "pay-user", Status: common.UserStatusEnabled, CreatedAt: start - 1}
				require.NoError(t, db.Create(&user).Error)
				orders := []TopUp{{UserId: 501, TradeNo: "usd", PaymentProvider: PaymentProviderStripe, PaymentMethod: PaymentMethodStripe, Money: 2, CompleteTime: start + 10, Status: common.TopUpStatusSuccess}, {UserId: 501, TradeNo: "jpy", PaymentProvider: PaymentProviderStripe, PaymentMethod: PaymentMethodStripe, Money: 3, CompleteTime: start + 20, Status: common.TopUpStatusSuccess}, {UserId: 501, TradeNo: "legacy", PaymentProvider: PaymentProviderStripe, PaymentMethod: PaymentMethodStripe, Money: 19.99, CompleteTime: start + 30, Status: common.TopUpStatusSuccess}}
				require.NoError(t, db.Create(&orders).Error)
				usd := PaymentFromMinorUnits("1234", "usd", PaymentProviderStripe, "stripe.checkout.amount_total", "evt-usd")
				jpy := PaymentFromMinorUnits("1200", "jpy", PaymentProviderStripe, "stripe.checkout.amount_total", "evt-jpy")
				require.NotNil(t, usd)
				require.NotNil(t, jpy)
				assert.Equal(t, "12.34", usd.Amount)
				assert.Equal(t, "1200", jpy.Amount)
				assert.Nil(t, PaymentFromMinorUnits("1", "unknown", PaymentProviderStripe, "x", "x"))
				assert.Nil(t, PaymentFromMinorUnits("-1", "USD", PaymentProviderStripe, "x", "x"))
				for range 2 {
					require.NoError(t, Recharge("usd", "", "", usd))
					require.NoError(t, Recharge("jpy", "", "", jpy))
				}
				require.NoError(t, db.Create(&SubscriptionOrder{UserId: 501, TradeNo: "sub-eur", Money: 99, PaymentProvider: PaymentProviderStripe, PaymentMethod: PaymentMethodStripe, CompleteTime: start + 40, Status: common.TopUpStatusSuccess}).Error)
				require.NoError(t, db.Create(&TopUp{UserId: 501, TradeNo: "sub-eur", Money: 99, CompleteTime: start + 40, Status: common.TopUpStatusSuccess}).Error)
				eur := PaymentFromMinorUnits("1500", "EUR", PaymentProviderStripe, "stripe.checkout.amount_total", "evt-eur")
				require.NoError(t, CompleteSubscriptionOrder("sub-eur", "", PaymentProviderStripe, "", eur))
				require.NoError(t, db.Create(&SubscriptionOrder{UserId: 501, TradeNo: "balance", Money: 20, PaymentProvider: PaymentProviderBalance, PaymentMethod: PaymentMethodBalance, CompleteTime: start + 50, Status: common.TopUpStatusSuccess}).Error)
				result, err := GetUserOperationsOverview(UserOperationsRange{Start: start, End: start + 86400})
				require.NoError(t, err)
				require.Len(t, result.Payments, 4)
				assert.Equal(t, "unknown", result.Payments[0].Evidence)
				require.NotNil(t, result.Payments[0].RecordedAmount)
				assert.Equal(t, 19.99, *result.Payments[0].RecordedAmount)
				assert.Nil(t, result.Payments[0].VerifiedAmount)
				amounts := map[string]float64{}
				for _, row := range result.Payments[1:] {
					require.NotNil(t, row.Currency)
					require.NotNil(t, row.VerifiedAmount)
					assert.Nil(t, row.RecordedAmount)
					amounts[*row.Currency] = *row.VerifiedAmount
					assert.EqualValues(t, 1, row.Count)
				}
				assert.Equal(t, map[string]float64{"USD": 12.34, "JPY": 1200, "EUR": 15}, amounts)
				assert.Equal(t, result.Payments, result.Days[0].Payments)
				conflict := *usd
				conflict.Amount = "123.45"
				assert.Error(t, Recharge("usd", "", "", &conflict))
				// Exercise a newly paid order, not only late receipts for already
				// completed history: principal and receipt commit once together.
				fresh := TopUp{UserId: 501, TradeNo: "new-payment", PaymentProvider: PaymentProviderStripe, PaymentMethod: PaymentMethodStripe, Money: 1, Status: common.TopUpStatusPending}
				require.NoError(t, db.Create(&fresh).Error)
				for range 2 {
					require.NoError(t, Recharge(fresh.TradeNo, "", "", usd))
				}
				var credited User
				require.NoError(t, db.First(&credited, 501).Error)
				assert.EqualValues(t, common.QuotaPerUnit, credited.Quota)
				var freshReceipt PaymentReceipt
				require.NoError(t, db.Where("trade_no = ?", fresh.TradeNo).First(&freshReceipt).Error)
				require.NoError(t, db.First(&fresh, fresh.Id).Error)
				assert.Equal(t, fresh.CompleteTime, freshReceipt.PaidAt)
				assert.Equal(t, common.TopUpStatusSuccess, fresh.Status)
				// A callback cannot leave a receipt if the wallet transaction fails.
				pending := TopUp{UserId: 99999, TradeNo: "rollback", PaymentProvider: PaymentProviderStripe, PaymentMethod: PaymentMethodStripe, Money: 1, Status: common.TopUpStatusPending}
				require.NoError(t, db.Create(&pending).Error)
				assert.Error(t, Recharge("rollback", "", "", usd))
				var count int64
				require.NoError(t, db.Model(&PaymentReceipt{}).Where("trade_no = ?", "rollback").Count(&count).Error)
				assert.Zero(t, count)
				var unchanged TopUp
				require.NoError(t, db.First(&unchanged, pending.Id).Error)
				assert.Equal(t, common.TopUpStatusPending, unchanged.Status)
				// Epay supplies money but no currency: no fabricated CNY receipt.
				epay := TopUp{UserId: 501, TradeNo: "epay-unknown", PaymentProvider: PaymentProviderEpay, PaymentMethod: "alipay", Amount: 1, Money: 7, CompleteTime: start + 100, Status: common.TopUpStatusSuccess}
				require.NoError(t, db.Create(&epay).Error)
				_, err = RechargeEpay(epay.TradeNo, "alipay", "", &VerifiedPayment{Amount: "7", Source: "epay.money", EventID: "epay-event"})
				require.NoError(t, err)
				result, err = GetUserOperationsOverview(UserOperationsRange{Start: start, End: start + 86400})
				require.NoError(t, err)
				for _, row := range result.Payments {
					if row.Provider == PaymentProviderEpay {
						assert.Nil(t, row.Currency)
						assert.Nil(t, row.VerifiedAmount)
						assert.Equal(t, "unknown", row.Evidence)
					}
				}
				// Legacy zero is an absent amount, while an explicit signed zero
				// receipt would be known. Do not replace absence with numeric zero.
				require.NoError(t, db.Create(&TopUp{UserId: 501, TradeNo: "legacy-missing-amount", PaymentMethod: "unrecorded", CompleteTime: start + 150, Status: common.TopUpStatusSuccess}).Error)
				result, err = GetUserOperationsOverview(UserOperationsRange{Start: start, End: start + 86400})
				require.NoError(t, err)
				for _, row := range result.Payments {
					if row.PaymentMethod == "unrecorded" {
						assert.Nil(t, row.RecordedAmount)
						assert.Nil(t, row.VerifiedAmount)
					}
				}
			})
		})
	}
}
