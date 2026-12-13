package model

import (
	"context"
	"database/sql"
	"errors"
	"maps"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/setting/ratio_setting"
	"gorm.io/gorm"
)

const monitorGroupRatioOption = "GroupRatio"
const monitorAlternateGroupRatioOption = "group_ratio_setting.group_ratio"

// ApplyMonitorRepricingBatch serializes collection decisions and commits the
// consumed work, rate changes, history, and cache notification together.
func ApplyMonitorRepricingBatch(ctx context.Context, run func(*gorm.DB, []MonitorJob, MonitorConfiguration, map[string]float64, bool) ([]MonitorRepricingEvent, error)) error {
	var published bool
	var isolation *sql.TxOptions
	if !common.UsingMainDatabase(common.DatabaseTypeSQLite) {
		isolation = &sql.TxOptions{Isolation: sql.LevelSerializable}
	}
	err := DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		// Acquire SQLite's writer lock before reading decision inputs. On the
		// other dialects this also locks the jobs in the same order as ingestion.
		claim := tx.Model(&MonitorJob{}).Where("repricing_pending = ?", true).UpdateColumn("repricing_pending", true)
		if claim.Error != nil {
			return claim.Error
		}
		var jobs []MonitorJob
		if err := lockForUpdate(tx).Where("repricing_pending = ?", true).Order("id").Find(&jobs).Error; err != nil || len(jobs) == 0 {
			return err
		}
		for _, job := range jobs {
			if job.ModelSyncPending != nil && *job.ModelSyncPending {
				return nil
			}
		}
		stored, err := LockMonitorConfiguration(tx)
		if err != nil {
			return err
		}
		if err := lockTokenGroupPrices(tx); err != nil {
			return err
		}
		keys := append([]string{monitorGroupRatioOption, monitorAlternateGroupRatioOption, "GroupGroupRatio", "group_ratio_setting.group_group_ratio"}, modelPricingOptionKeys...)
		var options []Option
		if err := lockForUpdate(tx).Where(commonKeyCol+" IN ?", keys).Order(commonKeyCol).Find(&options).Error; err != nil {
			return err
		}
		var ratios map[string]float64
		var savedKeys []string
		ambiguous := false
		for _, option := range options {
			if option.Key != monitorGroupRatioOption && option.Key != monitorAlternateGroupRatioOption {
				continue
			}
			var next map[string]float64
			if err := common.UnmarshalJsonStr(option.Value, &next); err != nil || next == nil {
				return errors.New("invalid saved group ratio configuration")
			}
			ambiguous = ambiguous || ratios != nil && !maps.Equal(ratios, next)
			ratios = next
			savedKeys = append(savedKeys, option.Key)
		}
		if ratios == nil {
			ratios = ratio_setting.GetGroupRatioCopy()
		}
		oldRatios := maps.Clone(ratios)
		events, err := run(tx, jobs, stored, ratios, ambiguous)
		if err != nil {
			return err
		}
		changed := false
		for i := range events {
			event := &events[i]
			if event.Action == "raised" || event.Action == "lowered" {
				ratios[event.Group] = event.NewRatio
				changed = true
			}
		}
		if len(events) > 0 {
			if err := tx.Create(&events).Error; err != nil {
				return err
			}
		}
		if changed {
			oldRates, err := readTokenGroupRates(tx)
			if err != nil {
				return err
			}
			oldRates.base = oldRatios
			newRates := tokenGroupRates{base: ratios, special: oldRates.special}
			if err := accountTokenGroupPriceChanges(tx, oldRates, newRates); err != nil {
				return err
			}
			encoded, err := common.Marshal(ratios)
			if err != nil {
				return err
			}
			if len(savedKeys) == 0 {
				if err := tx.Create(&Option{Key: monitorGroupRatioOption, Value: string(encoded)}).Error; err != nil {
					return err
				}
				savedKeys = []string{monitorGroupRatioOption}
			} else if err := tx.Model(&Option{}).Where(commonKeyCol+" IN ?", savedKeys).Update("value", string(encoded)).Error; err != nil {
				return err
			}
			if err := bumpSyncTopic(tx, SyncTopicOptions); err != nil {
				return err
			}
			published = true
		}
		if err := AppendMonitorAnnouncement(tx, jobs, events); err != nil {
			return err
		}
		ids := make([]string, 0, len(jobs))
		for _, job := range jobs {
			ids = append(ids, job.ID)
		}
		return tx.Model(&MonitorJob{}).Where("id IN ?", ids).UpdateColumns(map[string]any{
			"repricing_pending": false, "availability_changes": "",
		}).Error
	}, isolation)
	if err != nil || !published {
		return err
	}
	var options []Option
	if err := DB.Where(commonKeyCol+" IN ?", []string{monitorGroupRatioOption, monitorAlternateGroupRatioOption}).Order(commonKeyCol).Find(&options).Error; err != nil {
		return err
	}
	for _, option := range options {
		if err := updateOptionMap(option.Key, option.Value); err != nil {
			return err
		}
	}
	InvalidatePricingCache()
	return nil
}

// MonitorPricingInputs reads route and sale pricing data on the decision's transaction.
func MonitorPricingInputs(db *gorm.DB, names []string) (*ModelPricingSnapshot, error) {
	values, _, _, err := readModelPricingMaps(db)
	if err != nil {
		return nil, err
	}
	result := &ModelPricingSnapshot{}
	for _, name := range names {
		result.Entries = append(result.Entries, ModelPricingEntry{ModelName: name, Configured: modelPricingValues(values, name), ModelPricingDescription: ModelPricingDescription{Effective: effectiveModelPricing(values, name)}})
	}
	return result, nil
}
