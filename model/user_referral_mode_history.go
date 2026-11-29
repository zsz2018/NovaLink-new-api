package model

import (
	"github.com/QuantumNous/new-api/common"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// UserReferralModeChange is the published transition for one policy version.
// Settlement snapshots record a financial obligation and do not cover all switches.
type UserReferralModeChange struct {
	ConfigVersion int64  `json:"config_version" gorm:"primaryKey;autoIncrement:false"`
	FromMode      string `json:"from_mode" gorm:"type:varchar(16);not null"`
	ToMode        string `json:"to_mode" gorm:"type:varchar(16);not null"`
	EffectiveAt   int64  `json:"effective_at" gorm:"not null"`
	ActorID       int    `json:"actor_id,omitempty"`
	ActorName     string `json:"actor_name,omitempty" gorm:"type:varchar(128)"`
}

type ReferralModeHistoryPage struct {
	Items             []UserReferralModeChange `json:"items"`
	NextBeforeVersion int64                    `json:"next_before_version,omitempty"`
}

func ListReferralModeHistory(beforeVersion int64) (ReferralModeHistoryPage, error) {
	const pageSize = 10
	page := ReferralModeHistoryPage{Items: make([]UserReferralModeChange, 0, pageSize+1)}
	query := DB.Order("config_version DESC").Limit(pageSize + 1)
	if beforeVersion > 0 {
		query = query.Where("config_version < ?", beforeVersion)
	}
	if err := query.Find(&page.Items).Error; err != nil {
		return page, err
	}
	if len(page.Items) > pageSize {
		page.Items = page.Items[:pageSize]
		page.NextBeforeVersion = page.Items[pageSize-1].ConfigVersion
	}
	return page, nil
}

// Called during initialization under the singleton policy row lock. Prefer the
// exact financial cutover record when both sources describe the same version.
func backfillReferralModeHistoryWithTx(tx *gorm.DB, version int64) error {
	var cutovers []UserReferralCutover
	if err := tx.Where("config_version > 0 AND config_version <= ?", version).FindInBatches(&cutovers, 100, func(_ *gorm.DB, _ int) error {
		changes := make([]UserReferralModeChange, 0, len(cutovers))
		for _, row := range cutovers {
			changes = append(changes, UserReferralModeChange{ConfigVersion: row.ConfigVersion, FromMode: row.FromMode, ToMode: row.ToMode, EffectiveAt: row.EffectiveAt})
		}
		return tx.Clauses(clause.OnConflict{DoNothing: true}).Create(&changes).Error
	}).Error; err != nil {
		return err
	}

	var revisions []UserLevelPolicyRevision
	var previousVersion int64 = -1
	var previousMode string
	return tx.Where("version <= ?", version).FindInBatches(&revisions, 100, func(_ *gorm.DB, _ int) error {
		changes := make([]UserReferralModeChange, 0, len(revisions))
		for _, row := range revisions {
			var config struct {
				Referral *UserReferralConfig `json:"referral"`
			}
			mode := ""
			if common.UnmarshalJsonStr(row.ConfigJSON, &config) == nil && config.Referral != nil {
				switch config.Referral.Mode {
				case UserReferralModeOff, UserReferralBasisPurchase, UserReferralBasisConsumption:
					mode = config.Referral.Mode
				case "":
					if !config.Referral.Enabled {
						mode = UserReferralModeOff
					}
				}
			}
			if row.Version > 0 && row.Version == previousVersion+1 && previousMode != "" && mode != "" && mode != previousMode && config.Referral.ModeEffectiveFrom > 0 {
				changes = append(changes, UserReferralModeChange{ConfigVersion: row.Version, FromMode: previousMode, ToMode: mode, EffectiveAt: config.Referral.ModeEffectiveFrom})
			}
			previousVersion, previousMode = row.Version, mode
		}
		if len(changes) == 0 {
			return nil
		}
		return tx.Clauses(clause.OnConflict{DoNothing: true}).Create(&changes).Error
	}).Error
}
