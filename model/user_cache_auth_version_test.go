package model

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/alicebob/miniredis/v2"
	"github.com/glebarez/sqlite"
	"github.com/go-redis/redis/v8"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/mysql"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
)

// Sharded Redis hashes only the text inside the first brace pair, so fence
// and version keys tagged with the untagged cache key share its slot.
// Miniredis does not enforce slots, so check the tags explicitly.
func TestAuthCacheKeysShareClusterHashTag(t *testing.T) {
	for _, tc := range []struct {
		cacheKey string
		related  []string
	}{
		{getUserCacheKey(5), []string{getUserAuthFenceKey(5), getUserAuthVersionKey(5)}},
		{getTokenCacheKey("test-token"), []string{getTokenCacheFenceKey("test-token")}},
	} {
		assert.NotContains(t, tc.cacheKey, "{")
		for _, key := range tc.related {
			_, suffix, ok := strings.Cut(key, "{")
			require.True(t, ok)
			tag, _, ok := strings.Cut(suffix, "}")
			require.True(t, ok)
			assert.Equal(t, tc.cacheKey, tag)
		}
	}
}

func useUserCacheMiniRedis(t *testing.T) *miniredis.Miniredis {
	t.Helper()
	server := miniredis.RunT(t)
	oldRedisEnabled := common.RedisEnabled
	oldRDB := common.RDB
	oldSyncFrequency := common.SyncFrequency
	common.RedisEnabled = true
	common.SyncFrequency = 2
	common.RDB = redis.NewClient(&redis.Options{Addr: server.Addr()})
	t.Cleanup(func() {
		_ = common.RDB.Close()
		common.RedisEnabled = oldRedisEnabled
		common.RDB = oldRDB
		common.SyncFrequency = oldSyncFrequency
	})
	return server
}

func TestUserAuthFenceRollbackExpiresAndRecovers(t *testing.T) {
	truncateTables(t)
	server := useUserCacheMiniRedis(t)

	user := User{
		Username:    "auth-fence-rollback",
		Password:    "password",
		Role:        common.RoleCommonUser,
		Status:      common.UserStatusEnabled,
		Group:       "default",
		AuthVersion: 1,
	}
	require.NoError(t, DB.Create(&user).Error)
	require.NoError(t, populateUserCache(user))

	tx := DB.Begin()
	require.NoError(t, tx.Error)
	next, err := IncrementUserAuthVersionWithTx(tx, user.Id)
	require.NoError(t, err)
	assert.EqualValues(t, 2, next)

	_, err = cacheGetUserBase(user.Id)
	assert.ErrorIs(t, err, ErrUserAuthCachePending)
	cacheTTL, err := common.RDB.TTL(t.Context(), getUserCacheKey(user.Id)).Result()
	require.NoError(t, err)
	fenceTTL, err := common.RDB.TTL(t.Context(), getUserAuthFenceKey(user.Id)).Result()
	require.NoError(t, err)
	assert.Greater(t, fenceTTL, cacheTTL)
	require.NoError(t, tx.Rollback().Error)

	server.FastForward(time.Duration(userAuthFenceTTLSeconds()+1) * time.Second)
	assert.False(t, server.Exists(getUserAuthFenceKey(user.Id)))
	committed, err := common.RDB.Get(t.Context(), getUserAuthVersionKey(user.Id)).Result()
	require.NoError(t, err)
	assert.Equal(t, "1", committed)

	cached, err := GetUserCache(user.Id)
	require.NoError(t, err)
	assert.EqualValues(t, 1, cached.AuthVersion)
}

func TestPendingUserAuthFenceRejectsStaleCacheWrite(t *testing.T) {
	server := useUserCacheMiniRedis(t)
	const userID = 4201
	require.NoError(t, SetUserAuthVersionFence(userID, 2))

	err := writeUserCache(&UserBase{
		Id: userID, Group: "default", Username: "stale", AuthVersion: 1,
	}, true)

	assert.ErrorIs(t, err, ErrUserAuthCachePending)
	assert.False(t, server.Exists(getUserCacheKey(userID)))
}

func TestUserAuthCacheUpdateRejectsVersionMismatch(t *testing.T) {
	useUserCacheMiniRedis(t)
	const userID = 4202
	require.NoError(t, writeUserCache(&UserBase{
		Id: userID, Group: "current", Username: "cached", AuthVersion: 3,
	}, true))

	err := writeUserCache(&UserBase{Id: userID, Group: "stale", AuthVersion: 2}, false)

	assert.ErrorIs(t, err, ErrUserAuthCachePending)
	group, err := common.RDB.HGet(t.Context(), getUserCacheKey(userID), "Group").Result()
	require.NoError(t, err)
	assert.Equal(t, "current", group)
}

func TestRefreshUserGroupCacheRepairsDelayedSameVersionWrite(t *testing.T) {
	truncateTables(t)
	useUserCacheMiniRedis(t)

	user := User{
		Username:    "delayed-group-refresh",
		Password:    "password",
		Role:        common.RoleCommonUser,
		Status:      common.UserStatusEnabled,
		Group:       "default",
		AuthVersion: 1,
	}
	require.NoError(t, DB.Create(&user).Error)
	require.NoError(t, populateUserCache(user))

	firstSnapshotRead := make(chan struct{})
	releaseDelayedRefresh := make(chan struct{})
	var intercepted atomic.Bool
	const callbackName = "test:block_delayed_group_refresh"
	require.NoError(t, DB.Callback().Query().After("gorm:query").Register(callbackName, func(*gorm.DB) {
		if intercepted.CompareAndSwap(false, true) {
			close(firstSnapshotRead)
			<-releaseDelayedRefresh
		}
	}))
	t.Cleanup(func() {
		_ = DB.Callback().Query().Remove(callbackName)
	})

	delayedResult := make(chan error, 1)
	go func() {
		delayedResult <- RefreshUserGroupCache(user.Id)
	}()
	<-firstSnapshotRead

	require.NoError(t, DB.Model(&User{}).Where("id = ?", user.Id).Update("group", "pro").Error)
	require.NoError(t, RefreshUserGroupCache(user.Id))
	cached, err := cacheGetUserBase(user.Id)
	require.NoError(t, err)
	assert.Equal(t, "pro", cached.Group)
	assert.EqualValues(t, 1, cached.AuthVersion)

	close(releaseDelayedRefresh)
	require.NoError(t, <-delayedResult)
	cached, err = cacheGetUserBase(user.Id)
	require.NoError(t, err)
	assert.Equal(t, "pro", cached.Group)
	assert.EqualValues(t, 1, cached.AuthVersion)
}

func TestCommittedUserAuthVersionPermanentlyRejectsDelayedCacheFill(t *testing.T) {
	truncateTables(t)
	server := useUserCacheMiniRedis(t)

	user := User{
		Username:    "auth-fence-commit",
		Password:    "password",
		Role:        common.RoleCommonUser,
		Status:      common.UserStatusEnabled,
		Group:       "default",
		AuthVersion: 1,
	}
	require.NoError(t, DB.Create(&user).Error)
	require.NoError(t, populateUserCache(user))
	stale := *user.ToBaseUser()

	require.NoError(t, DB.Transaction(func(tx *gorm.DB) error {
		_, err := IncrementUserAuthVersionWithTx(tx, user.Id)
		return err
	}))
	require.NoError(t, PublishUserAuthCache(user.Id))
	assert.False(t, server.Exists(getUserAuthFenceKey(user.Id)))
	committed, err := common.RDB.Get(t.Context(), getUserAuthVersionKey(user.Id)).Result()
	require.NoError(t, err)
	assert.Equal(t, "2", committed)

	server.FastForward(time.Duration(userAuthFenceTTLSeconds()+1) * time.Second)
	require.NoError(t, common.RedisDelKey(getUserCacheKey(user.Id)))
	err = writeUserCache(&stale, true)
	assert.True(t, errors.Is(err, ErrUserAuthCachePending))
	committed, err = common.RDB.Get(t.Context(), getUserAuthVersionKey(user.Id)).Result()
	require.NoError(t, err)
	assert.Equal(t, "2", committed)
}

func TestUserAuthVersionFenceAndCommittedFloorAreMonotonic(t *testing.T) {
	truncateTables(t)
	server := useUserCacheMiniRedis(t)

	const userID = 4101
	require.NoError(t, SetUserAuthVersionFence(userID, 5))
	require.NoError(t, SetUserAuthVersionFence(userID, 3))
	pending, err := common.RDB.Get(t.Context(), getUserAuthFenceKey(userID)).Result()
	require.NoError(t, err)
	assert.Equal(t, "5", pending)
	floor, err := getUserAuthVersionFloor(userID)
	require.NoError(t, err)
	assert.EqualValues(t, 5, floor)

	// Committing an older transaction must neither clear a newer pending fence
	// nor lower the effective deny floor.
	require.NoError(t, publishCommittedUserAuthVersion(userID, 3))
	pending, err = common.RDB.Get(t.Context(), getUserAuthFenceKey(userID)).Result()
	require.NoError(t, err)
	assert.Equal(t, "5", pending)
	floor, err = getUserAuthVersionFloor(userID)
	require.NoError(t, err)
	assert.EqualValues(t, 5, floor)

	require.NoError(t, publishCommittedUserAuthVersion(userID, 5))
	assert.False(t, server.Exists(getUserAuthFenceKey(userID)))
	committed, err := common.RDB.Get(t.Context(), getUserAuthVersionKey(userID)).Result()
	require.NoError(t, err)
	assert.Equal(t, "5", committed)

	require.NoError(t, publishCommittedUserAuthVersion(userID, 4))
	committed, err = common.RDB.Get(t.Context(), getUserAuthVersionKey(userID)).Result()
	require.NoError(t, err)
	assert.Equal(t, "5", committed)
}

func useUserCacheHydrationDatabase(t *testing.T, dialect string) {
	t.Helper()
	var driver gorm.Dialector
	switch dialect {
	case "sqlite":
		// Separate connections and WAL allow the stale committed read that caused
		// the original race. A lock probe must fail immediately, without a timer.
		driver = sqlite.Open(filepath.Join(t.TempDir(), "hydrate.db") + "?_pragma=journal_mode(WAL)&_pragma=busy_timeout(0)")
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
		driver = postgres.New(postgres.Config{DSN: dsn, PreferSimpleProtocol: true})
	}
	db, err := gorm.Open(driver, &gorm.Config{})
	require.NoError(t, err)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	sqlDB.SetMaxOpenConns(4)
	previousDB, previousType := DB, common.MainDatabaseType()
	DB = db
	common.SetMainDatabaseType(common.DatabaseType(dialect))
	initCol()
	t.Cleanup(func() {
		DB = previousDB
		common.SetMainDatabaseType(previousType)
		initCol()
		assert.NoError(t, sqlDB.Close())
	})
	require.NoError(t, db.AutoMigrate(&User{}, &TopUp{}, &Redemption{}, &PaymentReceipt{}))
	require.NoError(t, db.AutoMigrate(UserOperationModels()...))
	epoch := UserAnnualLevelEpoch{ID: 1}
	created := db.FirstOrCreate(&epoch, 1)
	require.NoError(t, created.Error)
	if created.RowsAffected != 0 {
		t.Cleanup(func() { assert.NoError(t, db.Delete(&epoch).Error) })
	}
	require.Zero(t, epoch.StartedAt)
	var version string
	query := "SELECT version()"
	if dialect == "sqlite" {
		query = "SELECT sqlite_version()"
	}
	require.NoError(t, db.Raw(query).Scan(&version).Error)
	t.Logf("database version: %s", version)
}

// The fixture uses the production prepare/sync protocol, with a nonblocking
// lock attempt so the test can coordinate a concurrent writer without sleeps.
// MySQL's NOWAIT probe requires MySQL 8+, while the production path only uses
// standard FOR UPDATE and remains compatible with MySQL 5.7.
func commitUserCacheHydrationCredit(userID int, nonblocking bool, beforeCommit func()) error {
	return DB.Transaction(func(tx *gorm.DB) error {
		if common.UsingMainDatabase(common.DatabaseTypeSQLite) {
			if err := tx.Model(&User{}).Where("id = ?", userID).UpdateColumn("quota", gorm.Expr("quota")).Error; err != nil {
				return err
			}
		} else if nonblocking {
			var lockedID int
			if err := tx.Raw("SELECT id FROM users WHERE id = ? FOR UPDATE NOWAIT", userID).Scan(&lockedID).Error; err != nil {
				return err
			}
		} else if err := lockForUpdate(tx).Select("id").First(&User{}, userID).Error; err != nil {
			return err
		}
		entry := UserQuotaAdjustmentSync{OperationID: "hydrate-credit", UserID: userID, Before: 100, After: 150,
			Delta: 50, CreatedAt: common.GetTimestamp(), CacheSyncPending: true}
		if err := tx.Create(&entry).Error; err != nil {
			return err
		}
		if err := prepareUserQuotaAdjustmentCache(entry); err != nil {
			return err
		}
		if err := tx.Model(&User{}).Where("id = ?", userID).Update("quota", gorm.Expr("quota + ?", entry.Delta)).Error; err != nil {
			return err
		}
		if beforeCommit != nil {
			beforeCommit()
		}
		return nil
	})
}

func TestUserCacheHydrationDatabaseMatrix(t *testing.T) {
	for _, dialect := range []string{"sqlite", "mysql", "postgres"} {
		t.Run(dialect, func(t *testing.T) {
			useUserCacheHydrationDatabase(t, dialect)
			for _, scenario := range []string{"cold_credit", "replacement_credit", "existing_reserved_quota", "writer_credit"} {
				t.Run(scenario, func(t *testing.T) {
					server := useUserCacheMiniRedis(t)
					// This fixture controls concurrency rather than expiry; real SQL
					// commits can outlast the helper's two-second auth MAC lifetime.
					common.SyncFrequency = 120
					user := User{Username: "hydrate-" + scenario, AffCode: "hydrate-" + scenario,
						Role: common.RoleCommonUser, Status: common.UserStatusEnabled, Group: "default", AuthVersion: 1, Quota: 100}
					require.NoError(t, DB.Create(&user).Error)
					t.Cleanup(func() {
						assert.NoError(t, DB.Where("user_id = ?", user.Id).Delete(&UserQuotaAdjustmentSync{}).Error)
						assert.NoError(t, DB.Unscoped().Delete(&user).Error)
					})
					if scenario == "replacement_credit" {
						require.NoError(t, populateUserCache(user))
						require.NoError(t, common.RedisDelKey(getUserCacheKey(user.Id)))
					}
					writerFirst := scenario == "writer_credit"
					creditDone := make(chan error, 1)
					releaseCredit := make(chan struct{}, 1)
					defer close(releaseCredit)
					if writerFirst {
						require.NoError(t, populateUserCache(user))
						prepared := make(chan struct{})
						go func() {
							creditDone <- commitUserCacheHydrationCredit(user.Id, false, func() {
								close(prepared)
								<-releaseCredit
							})
						}()
						<-prepared
						// Lose the prepared hash while the writer is uncommitted. Its
						// replacement must hydrate the committed grant exactly once.
						require.NoError(t, common.RedisDelKey(getUserCacheKey(user.Id)))
					}

					snapshotRead := make(chan struct{})
					releaseHydration := make(chan struct{}, 1)
					defer close(releaseHydration)
					var intercepted atomic.Bool
					const callbackName = "test:user_cache_hydration_snapshot"
					processor := DB.Callback().Query()
					callback := processor.After("gorm:query")
					if writerFirst {
						callback = processor.Before("gorm:query")
						if dialect == "sqlite" {
							processor = DB.Callback().Update()
							callback = processor.Before("gorm:update")
						}
					}
					require.NoError(t, callback.Register(callbackName, func(tx *gorm.DB) {
						if tx.Statement.Table == "users" && tx.Error == nil && intercepted.CompareAndSwap(false, true) {
							close(snapshotRead)
							<-releaseHydration
						}
					}))
					t.Cleanup(func() { assert.NoError(t, processor.Remove(callbackName)) })
					type hydrationResult struct {
						user *UserBase
						err  error
					}
					done := make(chan hydrationResult, 1)
					go func() {
						loaded, err := GetUserCache(user.Id)
						done <- hydrationResult{loaded, err}
					}()
					<-snapshotRead

					var creditErr error
					if scenario == "existing_reserved_quota" {
						// Another hydrator can have published the hash after our miss.
						// NX quota writes must preserve its subsequent reservation, and
						// the delayed caller must receive that actual cache balance.
						require.NoError(t, populateUserCache(user))
						result, _, err := cacheTryReserveUserQuota(user.Id, 70)
						require.NoError(t, err)
						require.Equal(t, cacheQuotaOK, result)
					} else if writerFirst {
						releaseCredit <- struct{}{}
						require.NoError(t, <-creditDone)
					} else {
						require.False(t, server.Exists(getUserCacheKey(user.Id)))
						creditErr = commitUserCacheHydrationCredit(user.Id, true, nil)
						if creditErr != nil {
							message := strings.ToLower(creditErr.Error())
							require.True(t, strings.Contains(message, "locked") || strings.Contains(message, "lock(s)") || strings.Contains(message, "55p03"), "unexpected lock-probe error: %v", creditErr)
							t.Logf("concurrent writer was excluded until hydration publishes: %v", creditErr)
						}
					}
					releaseHydration <- struct{}{}
					loaded := <-done
					require.NoError(t, loaded.err)
					if writerFirst {
						assert.Equal(t, 150, loaded.user.Quota)
					}
					if scenario == "existing_reserved_quota" {
						assert.Equal(t, 30, loaded.user.Quota)
						cached, err := cacheGetUserBase(user.Id)
						require.NoError(t, err)
						assert.Equal(t, 30, cached.Quota)
						return
					}
					if creditErr != nil {
						require.NoError(t, commitUserCacheHydrationCredit(user.Id, false, nil))
					}
					// Reserve while SQL remains at 150. Sync must add only the grant
					// to the same hash, retaining this not-yet-flushed deduction.
					result, _, err := cacheTryReserveUserQuota(user.Id, 30)
					require.NoError(t, err)
					require.Equal(t, cacheQuotaOK, result)
					require.NoError(t, syncUserQuotaAdjustment(&UserQuotaAdjustment{UserID: user.Id, OperationID: "hydrate-credit"}))
					cached, err := cacheGetUserBase(user.Id)
					require.NoError(t, err)
					assert.Equal(t, 120, cached.Quota)
					persisted, err := GetUserById(user.Id, false)
					require.NoError(t, err)
					assert.Equal(t, 150, persisted.Quota)
				})
			}
		})
	}
}

type userCreditSyncBarrierHook struct {
	entered   chan struct{}
	release   chan struct{}
	failure   error
	triggered atomic.Bool
}

func (hook *userCreditSyncBarrierHook) BeforeProcess(ctx context.Context, cmd redis.Cmder) (context.Context, error) {
	if cmd.Name() == "eval" && len(cmd.Args()) > 1 && cmd.Args()[1] == syncUserQuotaAdjustmentCacheScript && hook.triggered.CompareAndSwap(false, true) {
		close(hook.entered)
		<-hook.release
		return ctx, hook.failure
	}
	return ctx, nil
}

func (*userCreditSyncBarrierHook) AfterProcess(context.Context, redis.Cmder) error { return nil }
func (*userCreditSyncBarrierHook) BeforeProcessPipeline(ctx context.Context, _ []redis.Cmder) (context.Context, error) {
	return ctx, nil
}
func (*userCreditSyncBarrierHook) AfterProcessPipeline(context.Context, []redis.Cmder) error {
	return nil
}

func TestCreditQuotaCacheOutboxDatabaseMatrix(t *testing.T) {
	for _, dialect := range []string{"sqlite", "mysql", "postgres"} {
		t.Run(dialect, func(t *testing.T) {
			useUserCacheHydrationDatabase(t, dialect)
			oldQuotaPerUnit := common.QuotaPerUnit
			common.QuotaPerUnit = 10
			t.Cleanup(func() { common.QuotaPerUnit = oldQuotaPerUnit })
			for _, source := range []string{"topup", "redemption", "affiliate"} {
				for _, scenario := range []string{"cold", "warm_interrupted", "warm_lost_response", "prepare_rollback"} {
					t.Run(source+"/"+scenario, func(t *testing.T) {
						server := useUserCacheMiniRedis(t)
						common.SyncFrequency = 300
						user := User{Username: "credit-" + common.GetUUID()[:12], AffCode: common.GetUUID()[:12],
							Role: common.RoleCommonUser, Status: common.UserStatusEnabled, Group: "default", AuthVersion: 1, Quota: 100, AffQuota: 50}
						require.NoError(t, DB.Create(&user).Error)
						t.Cleanup(func() {
							for _, table := range []any{&UserQuotaAdjustmentSync{}, &UserCreditPurchase{}, &UserCreditProfile{}, &TopUp{}} {
								assert.NoError(t, DB.Where("user_id = ?", user.Id).Delete(table).Error)
							}
							assert.NoError(t, DB.Unscoped().Delete(&user).Error)
						})
						var order TopUp
						var code Redemption
						switch source {
						case "topup":
							order = TopUp{UserId: user.Id, TradeNo: common.GetUUID(), Amount: 5, Money: 5,
								PaymentProvider: PaymentProviderEpay, PaymentMethod: "alipay", Status: common.TopUpStatusPending, CreateTime: common.GetTimestamp()}
							require.NoError(t, DB.Create(&order).Error)
						case "redemption":
							code = Redemption{Key: common.GetUUID(), Name: "cache-credit", Quota: 50, Status: common.RedemptionCodeStatusEnabled}
							require.NoError(t, DB.Create(&code).Error)
							t.Cleanup(func() { assert.NoError(t, DB.Unscoped().Delete(&code).Error) })
						}
						if scenario != "cold" {
							require.NoError(t, populateUserCache(user))
							result, _, err := cacheTryReserveUserQuota(user.Id, 30)
							require.NoError(t, err)
							require.Equal(t, cacheQuotaOK, result)
						}
						failure := errors.New("credit sync interrupted")
						if scenario == "prepare_rollback" {
							common.RDB.AddHook(&userRewardRedisFailureHook{script: prepareUserQuotaAdjustmentCacheScript, before: true, failure: failure})
						}
						hook := &userCreditSyncBarrierHook{entered: make(chan struct{}), release: make(chan struct{}, 1)}
						if scenario == "warm_interrupted" {
							hook.failure = failure
						}
						common.RDB.AddHook(hook)
						if scenario == "warm_lost_response" {
							common.RDB.AddHook(&userRewardRedisFailureHook{script: syncUserQuotaAdjustmentCacheScript, failure: failure})
						}
						done := make(chan error, 1)
						go func() {
							var err error
							switch source {
							case "topup":
								_, err = RechargeEpay(order.TradeNo, "alipay", "")
							case "redemption":
								_, err = Redeem(code.Key, user.Id)
							case "affiliate":
								err = user.TransferAffQuotaToQuota(50)
							}
							done <- err
						}()
						if scenario == "prepare_rollback" {
							require.Error(t, <-done)
							persisted, err := GetUserById(user.Id, false)
							require.NoError(t, err)
							assert.Equal(t, 100, persisted.Quota)
							assert.Equal(t, 50, persisted.AffQuota)
							var count int64
							require.NoError(t, DB.Model(&UserQuotaAdjustmentSync{}).Where("user_id = ?", user.Id).Count(&count).Error)
							assert.Zero(t, count)
							cached, err := cacheGetUserBase(user.Id)
							require.NoError(t, err)
							assert.Equal(t, 70, cached.Quota)
							return
						}
						// The real financial function is now paused after commit but before
						// Redis sync. Channel barriers avoid sleeps or timing assertions.
						select {
						case <-hook.entered:
						case err := <-done:
							t.Fatalf("credit returned before its committed cache sync: %v", err)
						}
						var entry UserQuotaAdjustmentSync
						ledgerErr := DB.Where("user_id = ?", user.Id).First(&entry).Error
						assert.NoError(t, ledgerErr)
						assert.True(t, entry.CacheSyncPending)
						assert.EqualValues(t, 50, entry.Delta)
						assert.Equal(t, 100, entry.Before)
						assert.Equal(t, 150, entry.After)
						if scenario == "cold" {
							assert.False(t, server.Exists(getUserCacheKey(user.Id)))
							loaded, err := GetUserCache(user.Id)
							if assert.NoError(t, err) {
								assert.Equal(t, 150, loaded.Quota)
							}
							result, _, err := cacheTryReserveUserQuota(user.Id, 30)
							assert.NoError(t, err)
							assert.Equal(t, cacheQuotaOK, result)
						}
						hook.release <- struct{}{}
						require.NoError(t, <-done, "a committed credit must not fail because its cache sync failed")
						cached, err := cacheGetUserBase(user.Id)
						require.NoError(t, err)
						if scenario == "warm_interrupted" {
							assert.Equal(t, 70, cached.Quota)
						} else {
							assert.Equal(t, 120, cached.Quota)
						}
						require.NoError(t, DB.First(&entry, entry.ID).Error)
						assert.Equal(t, scenario != "cold", entry.CacheSyncPending)
						if scenario != "cold" {
							assert.Equal(t, 1, entry.Attempts)
							assert.NotEmpty(t, entry.LastError)
						}
						// Recover using only the committed outbox, as after a process
						// restart, then replay an uncertain response and repeated callback.
						require.NoError(t, ProcessUserQuotaAdjustmentSync(common.GetTimestamp()+120))
						require.NoError(t, syncUserQuotaAdjustment(&UserQuotaAdjustment{UserID: user.Id, OperationID: entry.OperationID}))
						if source == "topup" {
							assert.Equal(t, fmt.Sprintf("topup:%d", order.Id), entry.OperationID)
							already, err := RechargeEpay(order.TradeNo, "alipay", "")
							require.NoError(t, err)
							assert.True(t, already)
						}
						cached, err = cacheGetUserBase(user.Id)
						require.NoError(t, err)
						assert.Equal(t, 120, cached.Quota)
						persisted, err := GetUserById(user.Id, false)
						require.NoError(t, err)
						assert.Equal(t, 150, persisted.Quota)
						if source == "affiliate" {
							assert.Zero(t, persisted.AffQuota)
						}
						var profile UserCreditProfile
						require.NoError(t, DB.First(&profile, "user_id = ?", user.Id).Error)
						if source == "affiliate" {
							assert.Zero(t, profile.PurchasedQuota)
							assert.Equal(t, 150, profile.RewardPrincipalRemaining)
						} else {
							assert.Equal(t, 50, profile.PurchasedQuota)
							assert.Equal(t, 100, profile.RewardPrincipalRemaining)
						}
					})
				}
			}
		})
	}
}
