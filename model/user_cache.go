package model

import (
	"errors"
	"fmt"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/relaykit/dto"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
)

const userCacheSchemaVersion = 2

type UserBase struct {
	Id             int    `json:"id"`
	Group          string `json:"group"`
	Email          string `json:"email"`
	Quota          int    `json:"quota"`
	Status         int    `json:"status"`
	Role           int    `json:"role"`
	Username       string `json:"username"`
	Setting        string `json:"setting"`
	AuthVersion    int64  `json:"-"`
	CacheSchema    int    `json:"-"`
	CacheExpiresAt int64  `json:"-"`
	CacheMAC       string `json:"-"`
}

func (user UserBase) cacheMAC() (string, error) {
	user.Quota = 0
	return authCacheMAC(getUserCacheKey(user.Id), struct {
		User           UserBase
		AuthVersion    int64
		CacheSchema    int
		CacheExpiresAt int64
	}{user, user.AuthVersion, user.CacheSchema, user.CacheExpiresAt})
}

func (user *UserBase) WriteContext(c *gin.Context) {
	common.SetContextKey(c, constant.ContextKeyUserGroup, user.Group)
	common.SetContextKey(c, constant.ContextKeyUserQuota, user.Quota)
	common.SetContextKey(c, constant.ContextKeyUserStatus, user.Status)
	common.SetContextKey(c, constant.ContextKeyUserEmail, user.Email)
	common.SetContextKey(c, constant.ContextKeyUserName, user.Username)
	common.SetContextKey(c, constant.ContextKeyUserSetting, user.GetSetting())
}

func (user *UserBase) GetSetting() dto.UserSetting {
	setting := dto.UserSetting{}
	if user.Setting != "" {
		err := common.Unmarshal([]byte(user.Setting), &setting)
		if err != nil {
			common.SysLog(common.LogText("failed to unmarshal setting: %s", err.Error()))
		}
	}
	return setting
}

// getUserCacheKey returns the key for user cache
func getUserCacheKey(userId int) string {
	return fmt.Sprintf("user:%d", userId)
}

func userCacheTTLSeconds() int {
	ttl := common.RedisKeyCacheSeconds()
	if ttl <= 0 {
		return 60
	}
	return ttl
}

// invalidateUserCache clears user cache
func invalidateUserCache(userId int) error {
	if !common.RedisEnabled {
		return nil
	}
	return common.RedisDelKey(getUserCacheKey(userId))
}

func populateUserCache(user User) error {
	if !common.RedisEnabled {
		return nil
	}
	return writeUserCache(user.ToBaseUser(), true)
}

// updateUserCache refreshes non-quota user cache fields.
// Quota is maintained by atomic quota delta paths and must not be overwritten
// by stale user snapshots from profile/settings updates.
func updateUserCache(user User) error {
	if !common.RedisEnabled {
		return nil
	}
	return writeUserCache(user.ToBaseUser(), false)
}

// GetUserCache gets complete user cache from hash
func GetUserCache(userId int) (*UserBase, error) {
	// Try getting from Redis first
	userCache, err := cacheGetUserBase(userId)
	if err == nil {
		return userCache, nil
	}

	if !common.RedisEnabled {
		user, err := GetUserById(userId, false)
		if err != nil {
			return nil, err
		}
		return user.ToBaseUser(), nil
	}
	if userId == 0 {
		return nil, common.NewMessage("ID is empty!")
	}

	// Credit writers prepare their hash marker while holding this same row lock.
	// Keep the lock from reading SQL through publishing Redis: either hydration
	// publishes first and the writer marks that hash, or it reads after commit.
	// A cold hash can never be populated from a snapshot between prepare/commit.
	var hydrated *UserBase
	err = DB.Transaction(func(tx *gorm.DB) error {
		if common.UsingMainDatabase(common.DatabaseTypeSQLite) {
			// SQLite has no row locks. Acquire its writer reservation before reading
			// so WAL readers cannot publish an older snapshot across a credit commit.
			// UpdateColumn skips hooks and automatic update timestamps.
			if err := tx.Model(&User{}).Where("id = ?", userId).UpdateColumn("quota", gorm.Expr("quota")).Error; err != nil {
				return err
			}
		}
		var user User
		if err := lockForUpdate(tx).Omit("password", "access_token").First(&user, "id = ?", userId).Error; err != nil {
			return err
		}

		// Redis failures still fall back to SQL, except a known newer auth fence
		// must never let the old snapshot re-authorize the user.
		floor, floorErr := getUserAuthVersionFloor(userId)
		if floorErr == nil && floor > user.AuthVersion {
			return ErrUserAuthCachePending
		}
		if err := populateUserCache(user); err != nil {
			if errors.Is(err, ErrUserAuthCachePending) {
				return err
			}
			common.SysLog(common.LogText("failed to synchronously populate user cache: %s", err.Error()))
		}
		// The NX quota write may have kept an existing hash's pending deductions.
		// Return that actual balance rather than restoring SQL's older quota to
		// this caller, including when another hydrator won after our initial miss.
		cached, err := cacheGetUserBase(userId)
		if err == nil {
			hydrated = cached
			return nil
		}
		if errors.Is(err, ErrUserAuthCachePending) {
			return err
		}
		hydrated = user.ToBaseUser()
		return nil
	})
	return hydrated, err
}

func cacheGetUserBase(userId int) (*UserBase, error) {
	if !common.RedisEnabled {
		return nil, fmt.Errorf("redis is not enabled")
	}
	var userCache UserBase
	// Try getting from Redis first
	err := common.RedisHGetObj(getUserCacheKey(userId), &userCache)
	if err != nil {
		return nil, err
	}
	if userCache.Id != userId || userCache.CacheSchema != userCacheSchemaVersion || userCache.AuthVersion <= 0 {
		return nil, fmt.Errorf("user cache schema is stale")
	}
	mac, err := userCache.cacheMAC()
	if err != nil || !validAuthCacheMAC(mac, userCache.CacheMAC, userCache.CacheExpiresAt) {
		return nil, fmt.Errorf("user cache integrity check failed")
	}
	floor, err := getUserAuthVersionFloor(userId)
	if err != nil {
		return nil, err
	}
	if floor > userCache.AuthVersion {
		return nil, ErrUserAuthCachePending
	}
	return &userCache, nil
}

// Add atomic quota operations using hash fields.
// 通过守卫式 Lua 脚本执行：哈希不存在时直接跳过（下次读取会从数据库水合），
// 不会像裸 HINCRBY 那样创建只含 Quota 字段的残缺哈希。
func cacheIncrUserQuota(userId int, delta int64) error {
	if !common.RedisEnabled {
		return nil
	}
	_, err := cacheApplyUserQuotaDelta(userId, delta)
	return err
}

func cacheDecrUserQuota(userId int, delta int64) error {
	return cacheIncrUserQuota(userId, -delta)
}

// prepareCreditUserQuotaCache locks the user and records the durable cache
// outbox BEFORE the credit updates SQL, in that same transaction. The lock
// excludes hydration until commit; only a hash prepared here gets the delta.
// This ledger does not classify the credit's source or change purchase policy.
func prepareCreditUserQuotaCache(tx *gorm.DB, userId int, quota int, operationID string) error {
	if quota <= 0 || quota > common.MaxWalletQuota || operationID == "" || len(operationID) > 128 {
		return ErrInvalidUserQuotaAdjustment
	}
	var user User
	if err := lockForUpdate(tx).Select("id", "quota").First(&user, userId).Error; err != nil {
		return err
	}
	if user.Quota > common.MaxWalletQuota-quota {
		return ErrTopUpQuotaLimitExceeded
	}
	now := common.GetTimestamp()
	entry := UserQuotaAdjustmentSync{OperationID: operationID, UserID: userId, Delta: int64(quota),
		Before: user.Quota, After: user.Quota + quota, CreatedAt: now, CacheSyncPending: true, NextAttemptAt: now}
	if err := tx.Create(&entry).Error; err != nil {
		return err
	}
	return prepareUserQuotaAdjustmentCache(entry)
}

// syncCreditUserQuotaCache only replays a committed ledger entry. Cache failures
// leave it pending for the existing outbox worker, never report an already
// committed financial credit as failed, and cannot apply the same delta twice.
func syncCreditUserQuotaCache(userId int, operationID string, operation string) {
	if err := syncUserQuotaAdjustment(&UserQuotaAdjustment{UserID: userId, OperationID: operationID}); err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
		common.SysLog(common.LogText("failed to sync %s credit to user quota cache: %s", operation, err.Error()))
	}
	rearmWalletQuotaReminderIfRecovered(userId)
}

// Helper functions to get individual fields if needed
func getUserGroupCache(userId int) (string, error) {
	cache, err := GetUserCache(userId)
	if err != nil {
		return "", err
	}
	return cache.Group, nil
}

func getUserQuotaCache(userId int) (int, error) {
	cache, err := GetUserCache(userId)
	if err != nil {
		return 0, err
	}
	return cache.Quota, nil
}

func getUserNameCache(userId int) (string, error) {
	cache, err := GetUserCache(userId)
	if err != nil {
		return "", err
	}
	return cache.Username, nil
}

func getUserSettingCache(userId int) (dto.UserSetting, error) {
	cache, err := GetUserCache(userId)
	if err != nil {
		return dto.UserSetting{}, err
	}
	return cache.GetSetting(), nil
}

// RefreshUserGroupCache publishes current user metadata after a group change.
func RefreshUserGroupCache(userId int) error {
	return PublishUserAuthCache(userId)
}

// GetUserLanguage returns the user's language preference from cache
// Uses the existing GetUserCache mechanism for efficiency
func GetUserLanguage(userId int) string {
	userCache, err := GetUserCache(userId)
	if err != nil {
		return ""
	}
	return userCache.GetSetting().Language
}
