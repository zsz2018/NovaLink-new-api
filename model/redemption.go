package model

import (
	"errors"
	"fmt"
	"strconv"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/logger"

	"gorm.io/gorm"
)

const (
	RedemptionKindRecharge = "recharge"
	RedemptionKindGift     = "gift"
)

type Redemption struct {
	Id           int            `json:"id"`
	UserId       int            `json:"user_id"`
	Key          string         `json:"key" gorm:"type:char(32);uniqueIndex"`
	Status       int            `json:"status" gorm:"default:1"`
	Name         string         `json:"name" gorm:"index"`
	Kind         string         `json:"kind" gorm:"type:varchar(16)"`
	Quota        int            `json:"quota" gorm:"default:100"`
	CreatedTime  int64          `json:"created_time" gorm:"bigint"`
	RedeemedTime int64          `json:"redeemed_time" gorm:"bigint"`
	Count        int            `json:"count" gorm:"-:all"` // only for api request
	UsedUserId   int            `json:"used_user_id"`
	DeletedAt    gorm.DeletedAt `gorm:"index"`
	ExpiredTime  int64          `json:"expired_time" gorm:"bigint"` // 过期时间，0 表示不过期
}

func rechargeRedemptions(query *gorm.DB) *gorm.DB {
	return query.Where("(redemptions.kind IS NULL OR redemptions.kind IN ?)", []string{"", RedemptionKindRecharge})
}

// Keep redeemed history even if an old administrator action changed the code's status.
func successfulWalletRedemptions(db *gorm.DB) *gorm.DB {
	return rechargeRedemptions(db.Unscoped().Model(&Redemption{})).Where("used_user_id > 0 AND quota > 0 AND redeemed_time > 0")
}

func SearchRedemptions(keyword, status, kind string, startIdx, num int) (redemptions []*Redemption, total int64, err error) {
	tx := DB.Begin()
	if tx.Error != nil {
		return nil, 0, tx.Error
	}
	defer func() {
		if r := recover(); r != nil {
			tx.Rollback()
		}
	}()

	query := tx.Model(&Redemption{})
	switch kind {
	case RedemptionKindRecharge:
		query = rechargeRedemptions(query)
	case RedemptionKindGift:
		query = query.Where("kind = ?", RedemptionKindGift)
	case "":
	default:
		tx.Rollback()
		return nil, 0, common.NewMessage("Select a valid redemption type")
	}

	if keyword != "" {
		if id, err := strconv.Atoi(keyword); err == nil {
			query = query.Where("id = ? OR name LIKE ?", id, keyword+"%")
		} else {
			query = query.Where("name LIKE ?", keyword+"%")
		}
	}

	if status != "" {
		now := common.GetTimestamp()
		switch status {
		case "expired":
			query = query.Where(
				"status = ? AND expired_time != 0 AND expired_time < ?",
				common.RedemptionCodeStatusEnabled,
				now,
			)
		case strconv.Itoa(common.RedemptionCodeStatusEnabled):
			query = query.Where(
				"status = ? AND (expired_time = 0 OR expired_time >= ?)",
				common.RedemptionCodeStatusEnabled,
				now,
			)
		case strconv.Itoa(common.RedemptionCodeStatusDisabled):
			query = query.Where("status = ?", common.RedemptionCodeStatusDisabled)
		case strconv.Itoa(common.RedemptionCodeStatusUsed):
			query = query.Where("status = ?", common.RedemptionCodeStatusUsed)
		}
	}

	// Get total count
	err = query.Count(&total).Error
	if err != nil {
		tx.Rollback()
		return nil, 0, err
	}

	// Get paginated data
	err = query.Order("id desc").Limit(num).Offset(startIdx).Find(&redemptions).Error
	if err != nil {
		tx.Rollback()
		return nil, 0, err
	}

	if err = tx.Commit().Error; err != nil {
		return nil, 0, err
	}

	for _, redemption := range redemptions {
		if redemption.Kind == "" {
			redemption.Kind = RedemptionKindRecharge
		}
	}
	return redemptions, total, nil
}

func GetRedemptionById(id int) (*Redemption, error) {
	if id == 0 {
		return nil, common.NewMessage("ID is empty")
	}
	redemption := Redemption{Id: id}
	err := DB.First(&redemption, "id = ?", id).Error
	if redemption.Kind == "" {
		redemption.Kind = RedemptionKindRecharge
	}
	return &redemption, err
}

func Redeem(key string, userId int) (quota int, err error) {
	if key == "" {
		return 0, errors.New("redemption code not provided")
	}
	if userId == 0 {
		return 0, errors.New("invalid user id")
	}
	redemption := &Redemption{}

	keyCol := "`key`"
	if common.UsingMainDatabase(common.DatabaseTypePostgreSQL) {
		keyCol = `"key"`
	}
	common.RandomSleep()
	err = DB.Transaction(func(tx *gorm.DB) error {
		err := lockForUpdate(tx).Where(keyCol+" = ?", key).First(redemption).Error
		if err != nil {
			return errors.New("invalid redemption code")
		}
		if redemption.Status != common.RedemptionCodeStatusEnabled || redemption.UsedUserId != 0 || redemption.RedeemedTime != 0 {
			return errors.New("redemption code already used")
		}
		at := common.GetTimestamp()
		if redemption.ExpiredTime != 0 && redemption.ExpiredTime < at {
			return errors.New("redemption code expired")
		}
		if redemption.Kind != "" && redemption.Kind != RedemptionKindRecharge && redemption.Kind != RedemptionKindGift {
			return errors.New("invalid redemption type")
		}
		// Compare-and-swap on status: only the transaction that flips
		// enabled -> used may credit quota, so a concurrent redeem of the
		// same code loses here even without a row lock (e.g. on SQLite).
		result := tx.Model(&Redemption{}).
			Where("id = ? AND status = ?", redemption.Id, common.RedemptionCodeStatusEnabled).
			Updates(map[string]any{
				"redeemed_time": at,
				"status":        common.RedemptionCodeStatusUsed,
				"used_user_id":  userId,
			})
		if result.Error != nil {
			return result.Error
		}
		if result.RowsAffected == 0 {
			return errors.New("redemption code already used")
		}
		redemption.Status, redemption.UsedUserId, redemption.RedeemedTime = common.RedemptionCodeStatusUsed, userId, at
		if redemption.Kind != RedemptionKindGift {
			if err := lockRedemptionContributionParticipantsWithTx(tx, *redemption, at); err != nil {
				return err
			}
		}
		if err := prepareCreditUserQuotaCache(tx, userId, redemption.Quota, fmt.Sprintf("redemption:%d", redemption.Id)); err != nil {
			return err
		}
		if redemption.Kind == RedemptionKindGift {
			var user User
			if err := lockForUpdate(tx).Select("id", "quota").First(&user, userId).Error; err != nil {
				return err
			}
			profile, err := userCreditProfileWithTx(tx, user, "", 0)
			if err != nil {
				return err
			}
			if err := creditTopUpQuota(tx, userId, redemption.Quota, nil); err != nil {
				return err
			}
			profile.RewardPrincipalRemaining += min(redemption.Quota, common.MaxWalletQuota-profile.RewardPrincipalRemaining)
			return tx.Model(&profile).Update("reward_principal_remaining", profile.RewardPrincipalRemaining).Error
		}
		if err := creditTopUpQuota(tx, userId, redemption.Quota, nil); err != nil {
			return err
		}
		if err := RecordUserPurchaseWithTx(tx, userId, "redemption", redemption.Id, redemption.Name, redemption.Quota, at); err != nil {
			return err
		}
		return recordRedemptionContributionWithTx(tx, *redemption, at)
	}, annualLevelWriteOptions())
	if err != nil {
		common.SysError(common.LogText("redemption failed: %s", err.Error()))
		return 0, ErrRedeemFailed
	}
	syncCreditUserQuotaCache(userId, fmt.Sprintf("redemption:%d", redemption.Id), common.LogText("redemption"))
	RecordLog(userId, LogTypeTopup, common.NewMessage("Topped up {{quota}} with a redemption code, code ID {{id}}", map[string]any{"quota": logger.FormatQuota(redemption.Quota), "id": redemption.Id}))
	return redemption.Quota, nil
}

func (redemption *Redemption) Insert() error {
	if redemption.Kind != RedemptionKindRecharge && redemption.Kind != RedemptionKindGift {
		return common.NewMessage("Select a valid redemption type")
	}
	if redemption.Quota <= 0 {
		return errors.New("redemption quota must be positive")
	}
	if err := common.ValidateWalletQuota(redemption.Quota); err != nil {
		return err
	}
	var err error
	err = DB.Create(redemption).Error
	return err
}

func (redemption *Redemption) Update(statusOnly bool) error {
	fields := []string{"name", "quota", "expired_time"}
	if statusOnly {
		if redemption.Status != common.RedemptionCodeStatusEnabled && redemption.Status != common.RedemptionCodeStatusDisabled {
			return common.NewMessage("Invalid redemption status")
		}
		fields = []string{"status"}
	} else {
		if redemption.Quota <= 0 {
			return common.NewMessage("Redemption quota must be positive")
		}
		if err := common.ValidateWalletQuota(redemption.Quota); err != nil {
			return err
		}
	}
	editable := []int{common.RedemptionCodeStatusEnabled, common.RedemptionCodeStatusDisabled}
	result := DB.Model(redemption).Where("status IN ? AND COALESCE(used_user_id, 0) = 0 AND COALESCE(redeemed_time, 0) = 0", editable).Select(fields).Updates(redemption)
	if result.Error != nil || result.RowsAffected > 0 {
		return result.Error
	}
	// MySQL can report zero changed rows for an identical edit.
	var current Redemption
	if err := DB.Select("status", "used_user_id", "redeemed_time").First(&current, redemption.Id).Error; err != nil {
		return err
	}
	if current.UsedUserId != 0 || current.RedeemedTime != 0 || current.Status == common.RedemptionCodeStatusUsed {
		return common.NewMessage("Used redemption codes cannot be edited")
	}
	return nil
}

func (redemption *Redemption) Delete() error {
	var err error
	err = DB.Delete(redemption).Error
	return err
}

func DeleteRedemptionById(id int) (err error) {
	if id == 0 {
		return common.NewMessage("ID is empty")
	}
	redemption := Redemption{Id: id}
	err = DB.Where(redemption).First(&redemption).Error
	if err != nil {
		return err
	}
	return redemption.Delete()
}

func DeleteInvalidRedemptions() (int64, error) {
	now := common.GetTimestamp()
	result := DB.Where("status IN ? OR (status = ? AND expired_time != 0 AND expired_time < ?)", []int{common.RedemptionCodeStatusUsed, common.RedemptionCodeStatusDisabled}, common.RedemptionCodeStatusEnabled, now).Delete(&Redemption{})
	return result.RowsAffected, result.Error
}

// BatchDeleteRedemptions soft-deletes the selected codes in one statement.
func BatchDeleteRedemptions(ids []int) (int64, error) {
	if len(ids) == 0 || len(ids) > 1000 {
		return 0, errors.New("select between 1 and 1000 redemption codes")
	}
	for _, id := range ids {
		if id <= 0 {
			return 0, errors.New("redemption IDs must be positive")
		}
	}
	result := DB.Where("id IN ?", ids).Delete(&Redemption{})
	return result.RowsAffected, result.Error
}
