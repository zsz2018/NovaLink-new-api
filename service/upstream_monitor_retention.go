package service

import (
	"context"
	"database/sql"
	"errors"
	"slices"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"gorm.io/gorm"
)

var ErrMonitorModelSyncRetentionRule = errors.New("Invalid model sync history retention rule")

const monitorModelSyncCleanupBatchSize = 500

type MonitorModelSyncRetentionRule struct {
	Mode  string `json:"mode"`
	Value int    `json:"value"`
}

func (rule MonitorModelSyncRetentionRule) valid() bool {
	return rule.Value >= 1 && (rule.Mode == "age" && rule.Value <= 3650 || rule.Mode == "count" && rule.Value <= 100000)
}

type MonitorModelSyncRetention struct {
	Automatic bool `json:"automatic"`
	MonitorModelSyncRetentionRule
}

func GetMonitorModelSyncRetention(ctx context.Context) (MonitorModelSyncRetention, error) {
	raw, err := model.ReadMonitorModelSyncRetention(model.DB.WithContext(ctx))
	if err != nil {
		return MonitorModelSyncRetention{}, err
	}
	return decodeMonitorModelSyncRetention(raw)
}

func decodeMonitorModelSyncRetention(raw string) (MonitorModelSyncRetention, error) {
	if raw == "" {
		return MonitorModelSyncRetention{MonitorModelSyncRetentionRule: MonitorModelSyncRetentionRule{Mode: "age", Value: 30}}, nil
	}
	var settings MonitorModelSyncRetention
	if err := common.UnmarshalJsonStr(raw, &settings); err != nil || !settings.MonitorModelSyncRetentionRule.valid() {
		return MonitorModelSyncRetention{}, ErrMonitorModelSyncRetentionRule
	}
	return settings, nil
}

func SaveMonitorModelSyncRetention(ctx context.Context, settings MonitorModelSyncRetention) (MonitorModelSyncRetention, error) {
	if !settings.MonitorModelSyncRetentionRule.valid() {
		return MonitorModelSyncRetention{}, ErrMonitorModelSyncRetentionRule
	}
	encoded, err := common.Marshal(settings)
	if err != nil {
		return MonitorModelSyncRetention{}, err
	}
	return settings, model.SaveMonitorModelSyncRetention(model.DB.WithContext(ctx), string(encoded))
}

func CleanupMonitorModelSyncHistory(ctx context.Context, rule MonitorModelSyncRetentionRule) (int64, error) {
	if !rule.valid() {
		return 0, ErrMonitorModelSyncRetentionRule
	}
	return cleanupMonitorModelSyncHistory(ctx, &rule, time.Now())
}

// An automatic run reads the rule under the same lock as the deletion so a
// settings save can take effect before the run starts or after it finishes.
func cleanupMonitorModelSyncHistory(ctx context.Context, manual *MonitorModelSyncRetentionRule, now time.Time) (int64, error) {
	var deleted int64
	var isolation *sql.TxOptions
	if !common.UsingMainDatabase(common.DatabaseTypeSQLite) {
		isolation = &sql.TxOptions{Isolation: sql.LevelReadCommitted}
	}
	err := model.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		raw, err := model.LockMonitorModelSyncRetention(tx)
		if err != nil {
			return err
		}
		var rule MonitorModelSyncRetentionRule
		if manual != nil {
			rule = *manual
		} else {
			settings, err := decodeMonitorModelSyncRetention(raw)
			if err != nil || !settings.Automatic {
				return err
			}
			rule = settings.MonitorModelSyncRetentionRule
		}

		// Event writers and configuration updates share this row lock.
		var config MonitorConfig
		stored, err := model.LockMonitorConfiguration(tx)
		if err == nil {
			if err := common.UnmarshalJsonStr(string(stored.Content), &config); err != nil {
				return err
			}
		} else if !errors.Is(err, gorm.ErrRecordNotFound) {
			return err
		}

		candidates := tx.Model(&model.MonitorModelSyncEvent{})
		if rule.Mode == "age" {
			cutoff := now.Unix() - int64(rule.Value)*86400
			candidates = candidates.Where("created_at < ?", cutoff)
		} else {
			var cutoff model.MonitorModelSyncEvent
			err := tx.Select("id", "created_at").Order("created_at desc, id desc").Offset(rule.Value - 1).Take(&cutoff).Error
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return nil
			}
			if err != nil {
				return err
			}
			candidates = candidates.Where("created_at < ? OR (created_at = ? AND id < ?)", cutoff.CreatedAt, cutoff.CreatedAt, cutoff.ID)
		}

		protected := make(map[int]bool)
		for policyIDs := range slices.Chunk(monitorModelSyncPolicyIDs(config.Bindings), monitorModelSyncCleanupBatchSize) {
			var latestIDs []int
			if err := monitorModelSyncLatestQuery(tx, policyIDs).Pluck("monitor_model_sync_events.id", &latestIDs).Error; err != nil {
				return err
			}
			for _, id := range latestIDs {
				protected[id] = true
			}
		}

		// Keep the entire operation atomic while bounding IDs and bind parameters
		// per statement. Delete only concrete IDs for MySQL 5.7 compatibility.
		var batch []model.MonitorModelSyncEvent
		return candidates.Select("id").FindInBatches(&batch, monitorModelSyncCleanupBatchSize, func(tx *gorm.DB, _ int) error {
			ids := make([]int, 0, len(batch))
			for _, event := range batch {
				if !protected[event.ID] {
					ids = append(ids, event.ID)
				}
			}
			if len(ids) == 0 {
				return nil
			}
			result := tx.Delete(&model.MonitorModelSyncEvent{}, ids)
			deleted += result.RowsAffected
			return result.Error
		}).Error
	}, isolation)
	if err != nil {
		return 0, err
	}
	return deleted, nil
}
