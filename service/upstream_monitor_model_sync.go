package service

import (
	"context"
	"database/sql"
	"errors"
	"reflect"
	"slices"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"gorm.io/gorm"
)

// MonitorChannelModelProbe uses the configured channel's normal model-list
// request and returns only a validated list. A successful empty list is valid.
type MonitorChannelModelProbe func(context.Context, *model.Channel) ([]string, error)
type MonitorChannelModelDiff func(*model.Channel, []string) (added, removed []string)

type monitorModelSyncPlan struct {
	channel     model.Channel
	event       model.MonitorModelSyncEvent
	nextModels  string
	applyModels bool
	applyGroup  bool
}

// RunMonitorModelSync consumes durable work queued when a collection commits.
func RunMonitorModelSync(ctx context.Context, fetch MonitorChannelModelProbe, diff MonitorChannelModelDiff) error {
	var jobs []model.MonitorJob
	if err := model.DB.WithContext(ctx).Where("model_sync_pending = ?", true).Order("created_at, id").Limit(10).Find(&jobs).Error; err != nil || len(jobs) == 0 {
		return err
	}
	var failures []error
	for _, job := range jobs {
		if err := ctx.Err(); err != nil {
			return err
		}
		config, err := GetMonitorConfig()
		if err != nil {
			return err
		}
		secrets, err := monitorSecrets()
		if err != nil {
			return err
		}
		if err := runMonitorModelSyncJob(ctx, job, config, secrets, fetch, diff); err != nil {
			failures = append(failures, err)
		}
	}
	return errors.Join(failures...)
}

func runMonitorModelSyncJob(ctx context.Context, job model.MonitorJob, config MonitorConfig, secrets map[string]string, fetch MonitorChannelModelProbe, diff MonitorChannelModelDiff) error {
	var snapshot model.MonitorSnapshot
	if err := model.DB.WithContext(ctx).Where("job_id = ?", job.ID).First(&snapshot).Error; err != nil {
		return err
	}
	var data MonitorData
	if err := common.UnmarshalJsonStr(string(snapshot.Data), &data); err != nil {
		return err
	}
	accountIndex := slices.IndexFunc(config.Accounts, func(account MonitorAccount) bool { return account.ID == job.AccountID })
	var account MonitorAccount
	var site MonitorSite
	if accountIndex >= 0 {
		account = config.Accounts[accountIndex]
		for _, candidate := range config.Sites {
			if candidate.ID == account.SiteID {
				site = candidate
				break
			}
		}
	}
	newer, err := hasNewerMonitorModelCapture(model.DB.WithContext(ctx), job)
	if err != nil {
		return err
	}
	stale := job.ConfigVersion != config.Version || job.FlowID != account.FlowID || newer
	verifiedCapture := snapshot.Complete && snapshot.Confirmed && snapshot.AccountID == job.AccountID &&
		account.ExternalID != "" && data.AccountID == account.ExternalID && data.ExecutionOrigin != ""
	primaryCapture := verifiedCapture && data.ExecutionOrigin == site.Origin
	backupCapture := false
	if !stale && verifiedCapture && !primaryCapture && data.ExecutionOrigin == site.BackupOrigin {
		// Ingestion already verified the sources against the compiled backup flow.
		// Require the saved origin to still identify the same frozen backup and account.
		execution, err := monitorExecution(&job)
		backupCapture = err == nil && job.Mode == "collect" && execution.Mode == "collect" &&
			execution.Site.ID == site.ID && execution.Site.Origin == site.Origin && execution.Site.BackupOrigin == data.ExecutionOrigin &&
			execution.Account.ID == account.ID && execution.Account.SiteID == site.ID && execution.Account.ExternalID == data.AccountID &&
			execution.Flow.ID == job.FlowID && execution.Flow.Revision == job.FlowRevision
	}
	inventory := map[string]map[string]bool{}
	if (primaryCapture || backupCapture) && data.ModelInventoryComplete {
		for _, group := range data.Groups {
			inventory[group.Name] = map[string]bool{}
		}
		for _, entry := range data.Models {
			if members := inventory[entry.Group]; members != nil {
				members[entry.Name] = true
			}
		}
	}
	tokens := map[string]MonitorTokenGroup{}
	for _, token := range data.TokenGroups {
		tokens[token.ID] = token
	}
	plans := make([]monitorModelSyncPlan, 0)
	conflicts := monitorBindingConflicts(config.Bindings)
	for _, binding := range config.Bindings {
		policy := binding.ModelSync
		if job.AccountID != binding.AccountID || policy == nil {
			continue
		}
		event := model.MonitorModelSyncEvent{PolicyID: policy.ID, ChannelID: binding.ChannelID, AccountID: job.AccountID, TokenID: strings.ReplaceAll(policy.TokenID, "-", ""), SnapshotID: snapshot.ID, JobID: job.ID, PreviousGroup: binding.UpstreamGroup, CreatedAt: common.GetTimestamp()}
		plan := monitorModelSyncPlan{event: event}
		switch {
		case stale:
			plan.event.Action, plan.event.Reason = "skipped", "Monitor configuration changed since collection"
		case conflicts[binding.ChannelID]:
			plan.event.Action, plan.event.Reason = "attention", monitorBindingConflictReason
		case !primaryCapture && !backupCapture:
			plan.event.Action, plan.event.Reason = "attention", "Model synchronization requires a verified collection"
		case !data.TokenGroupsComplete:
			plan.event.Action, plan.event.Reason = "attention", "The upstream token list is incomplete"
		default:
			var err error
			plan, err = planMonitorModelSync(ctx, plan, policy, account, site, secrets[monitorSyncSecretPrefix+policy.ID], tokens[policy.TokenID], inventory, fetch, diff)
			if err != nil {
				return err
			}
		}
		plans = append(plans, plan)
	}
	return commitMonitorModelSync(ctx, job, config, plans)
}

func hasNewerMonitorModelCapture(tx *gorm.DB, job model.MonitorJob) (bool, error) {
	var newer int64
	err := tx.Model(&model.MonitorJob{}).Where("account_id = ? AND flow_id = ? AND mode = ? AND status = ? AND model_sync_started_at > ?", job.AccountID, job.FlowID, "collect", "completed", job.ModelSyncStartedAt).Count(&newer).Error
	return newer > 0, err
}

func planMonitorModelSync(ctx context.Context, plan monitorModelSyncPlan, policy *MonitorModelSyncPolicy, account MonitorAccount, site MonitorSite, fingerprint string, token MonitorTokenGroup, inventory map[string]map[string]bool, fetch MonitorChannelModelProbe, diff MonitorChannelModelDiff) (monitorModelSyncPlan, error) {
	event := &plan.event
	if err := model.DB.WithContext(ctx).First(&plan.channel, event.ChannelID).Error; err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
		return plan, err
	}
	channel := &plan.channel
	event.StatusBefore, event.StatusAfter = channel.Status, channel.Status
	ownedPause := channel.Status == common.ChannelStatusAutoDisabled && channel.GetOtherInfo()["status_reason"] == model.ChannelStatusReasonMonitorModelSync
	var settings dto.ChannelOtherSettings
	if channel.OtherSettings != "" && common.UnmarshalJsonStr(channel.OtherSettings, &settings) != nil {
		fingerprint = ""
	}
	switch {
	case fingerprint == "" || monitorSyncChannelFingerprint(*channel, policy, account, site) != fingerprint:
		event.Action, event.Reason = "attention", "Reconfirm the channel and upstream token binding"
	case settings.UpstreamModelUpdateAutoSyncEnabled && settings.UpstreamModelUpdateCheckEnabled:
		event.Action, event.Reason = "attention", "The channel uses the existing automatic model updater"
	case channel.Status != common.ChannelStatusEnabled && !ownedPause:
		event.Action, event.Reason = "skipped", "The channel is disabled outside model synchronization"
	case token.ID == "":
		event.Action, event.Reason = "attention", "The bound upstream token was not found"
	case !token.Enabled || token.Group == "" || token.Group == "auto":
		event.Action, event.Reason = "attention", "The upstream token is disabled or uses a dynamic group"
	default:
		event.ObservedGroup = token.Group
		groupChanged := token.Group != event.PreviousGroup
		expected := inventory[token.Group]
		switch {
		case groupChanged && (!policy.AutoRebind || !policy.Enabled || len(expected) == 0):
			event.Action, event.Reason = "attention", "Upstream token group changed"
		case expected == nil:
			event.Action, event.Reason = "attention", "The upstream model inventory is incomplete"
		default:
			return compareMonitorModelInventory(ctx, plan, policy, expected, ownedPause, fetch, diff), nil
		}
	}
	return plan, nil
}

func compareMonitorModelInventory(ctx context.Context, plan monitorModelSyncPlan, policy *MonitorModelSyncPolicy, expected map[string]bool, ownedPause bool, fetch MonitorChannelModelProbe, diff MonitorChannelModelDiff) monitorModelSyncPlan {
	event := &plan.event
	groupChanged := event.ObservedGroup != event.PreviousGroup
	models, err := fetch(ctx, &plan.channel)
	if err != nil {
		event.Action, event.Reason = "failed", "Could not verify the channel model list"
		return plan
	}
	observed := make(map[string]bool, len(models))
	for _, name := range models {
		observed[name] = true
	}
	var difference monitorModelInventoryDifference
	for name := range observed {
		if !expected[name] {
			difference.APIOnly = append(difference.APIOnly, name)
		}
	}
	for name := range expected {
		if !observed[name] {
			difference.CapturedOnly = append(difference.CapturedOnly, name)
		}
	}
	if len(difference.APIOnly)+len(difference.CapturedOnly) > 0 {
		slices.Sort(difference.APIOnly)
		slices.Sort(difference.CapturedOnly)
		encoded, _ := common.Marshal(difference)
		event.InventoryDifference = model.LongText(encoded)
	}
	// A nonempty credential list can be narrower than its group catalogue.
	// Pausing a channel still requires both sources to confirm an empty list.
	if len(difference.APIOnly) > 0 || (len(models) == 0 && len(expected) > 0) {
		event.Action, event.Reason = "attention", "The channel model list disagrees with the captured group"
		return plan
	}
	if len(models) == 0 {
		switch {
		case !policy.Enabled:
			event.Action, event.Reason = "detected", model.ChannelStatusReasonMonitorModelSync
		case !ownedPause:
			event.Action, event.Reason = "paused", model.ChannelStatusReasonMonitorModelSync
			event.StatusAfter = common.ChannelStatusAutoDisabled
		default:
			event.Action, event.Reason = "unchanged", model.ChannelStatusReasonMonitorModelSync
		}
		return plan
	}
	added, removed := diff(&plan.channel, models)
	plan.nextModels = plan.channel.Models
	if len(added)+len(removed) > 0 {
		next := slices.DeleteFunc(plan.channel.GetModels(), func(name string) bool { return slices.Contains(removed, strings.TrimSpace(name)) })
		plan.nextModels = strings.Join(append(next, added...), ",")
	}
	encoded, _ := common.Marshal(added)
	event.Added = model.LongText(encoded)
	encoded, _ = common.Marshal(removed)
	event.Removed = model.LongText(encoded)
	if !policy.Enabled {
		event.Action, event.Reason = "detected", "Model synchronization is in detection mode"
		return plan
	}
	plan.applyModels = plan.nextModels != plan.channel.Models
	plan.applyGroup = groupChanged
	switch {
	case ownedPause:
		event.Action, event.Reason = "resumed", "The upstream model list has recovered"
		event.StatusAfter = common.ChannelStatusEnabled
	case groupChanged:
		event.Action, event.Reason = "rebound", "Channel binding and models synchronized"
	case plan.applyModels:
		event.Action, event.Reason = "synced", "Channel models synchronized"
	default:
		event.Action, event.Reason = "unchanged", "Channel models are current"
	}
	return plan
}

func commitMonitorModelSync(ctx context.Context, job model.MonitorJob, config MonitorConfig, plans []monitorModelSyncPlan) error {
	channelChanged := false
	var isolation *sql.TxOptions
	if !common.UsingMainDatabase(common.DatabaseTypeSQLite) {
		isolation = &sql.TxOptions{Isolation: sql.LevelSerializable}
	}
	err := model.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		claim := tx.Model(&model.MonitorJob{}).Where("id = ? AND model_sync_pending = ?", job.ID, true).Update("model_sync_pending", false)
		if claim.Error != nil || claim.RowsAffected == 0 || len(plans) == 0 {
			return claim.Error
		}
		stored, err := model.LockMonitorConfiguration(tx)
		if err != nil {
			return err
		}
		newer, err := hasNewerMonitorModelCapture(tx, job)
		if err != nil {
			return err
		}
		configChanged := false
		var before map[model.MonitorModelAvailability]bool
		for _, plan := range plans {
			event := plan.event
			if stored.Version != config.Version || newer {
				event.Action, event.Reason = "skipped", "Monitor configuration changed since collection"
				event.StatusAfter, event.Added, event.Removed, event.ObservedGroup = event.StatusBefore, "", "", ""
				event.InventoryDifference = ""
			} else if event.ObservedGroup != "" {
				channel, readErr := model.LockMonitorSyncChannel(tx, event.ChannelID)
				if readErr != nil && !errors.Is(readErr, gorm.ErrRecordNotFound) {
					return readErr
				}
				if readErr != nil || !sameMonitorSyncChannel(channel, plan.channel) {
					event.Action, event.Reason = "skipped", "Reconfirm the channel and upstream token binding"
					event.StatusAfter, event.Added, event.Removed, event.ObservedGroup = channel.Status, "", "", ""
					event.InventoryDifference = ""
				} else if plan.applyModels || plan.applyGroup || event.StatusBefore != event.StatusAfter {
					if plan.applyGroup {
						for i := range config.Bindings {
							if config.Bindings[i].ChannelID == event.ChannelID {
								config.Bindings[i].UpstreamGroup = event.ObservedGroup
							}
						}
						configChanged = true
					}
					updates := map[string]any{}
					if plan.applyModels {
						channel.Models = plan.nextModels
						updates["models"] = channel.Models
					}
					if event.StatusBefore != event.StatusAfter {
						channel.Status = event.StatusAfter
						info := channel.GetOtherInfo()
						info["status_reason"] = ""
						info["status_time"] = event.CreatedAt
						if event.Action == "paused" {
							info["status_reason"] = model.ChannelStatusReasonMonitorModelSync
						}
						channel.SetOtherInfo(info)
						updates["status"], updates["other_info"] = channel.Status, channel.OtherInfo
					}
					if len(updates) > 0 {
						if before == nil {
							before, err = model.MonitorAvailableModels(tx)
							if err != nil {
								return err
							}
						}
						if err := tx.Model(&model.Channel{}).Where("id = ?", channel.Id).Updates(updates).Error; err != nil {
							return err
						}
						if err := channel.UpdateAbilities(tx); err != nil {
							return err
						}
						channelChanged = true
					}
				}
			}
			if err := tx.Create(&event).Error; err != nil {
				return err
			}
		}
		if configChanged {
			config.Version++
			encoded, err := common.Marshal(config)
			if err != nil {
				return err
			}
			if err := tx.Model(&stored).Updates(map[string]any{"version": config.Version, "content": model.LongText(encoded)}).Error; err != nil {
				return err
			}
		}
		if !channelChanged {
			return nil
		}
		after, err := model.MonitorAvailableModels(tx)
		if err != nil {
			return err
		}
		var availability model.MonitorAvailabilityChanges
		for item := range after {
			if !before[item] {
				availability.Enabled = append(availability.Enabled, item)
			}
		}
		for item := range before {
			if !after[item] {
				availability.Disabled = append(availability.Disabled, item)
			}
		}
		if len(availability.Enabled)+len(availability.Disabled) > 0 {
			encoded, err := common.Marshal(availability)
			if err != nil {
				return err
			}
			if err := tx.Model(&model.MonitorJob{}).Where("id = ?", job.ID).Updates(map[string]any{
				"availability_changes": model.LongText(encoded), "repricing_pending": true,
			}).Error; err != nil {
				return err
			}
		}
		return model.QueueMonitorChannelRefresh(tx)
	}, isolation)
	if err == nil && channelChanged {
		model.InitChannelCache()
	}
	return err
}

type monitorModelInventoryDifference struct {
	CapturedOnly []string `json:"captured_only,omitempty"`
	APIOnly      []string `json:"api_only,omitempty"`
}

type monitorModelSyncHistoryRow struct {
	model.MonitorModelSyncEvent
	Added               []string                         `json:"added"`
	Removed             []string                         `json:"removed"`
	InventoryDifference *monitorModelInventoryDifference `json:"inventory_difference,omitempty"`
}

func monitorModelSyncHistory() ([]monitorModelSyncHistoryRow, error) {
	var events []model.MonitorModelSyncEvent
	if err := model.DB.Order("id desc").Limit(100).Find(&events).Error; err != nil {
		return nil, err
	}
	rows := make([]monitorModelSyncHistoryRow, 0, len(events))
	for _, event := range events {
		// Store UUIDs as 32 hex characters in the existing column, preserving case.
		if id := event.TokenID; len(id) == 32 {
			event.TokenID = id[:8] + "-" + id[8:12] + "-" + id[12:16] + "-" + id[16:20] + "-" + id[20:]
		}
		row := monitorModelSyncHistoryRow{MonitorModelSyncEvent: event, Added: []string{}, Removed: []string{}}
		if event.Added != "" && event.Added != "null" {
			if err := common.UnmarshalJsonStr(string(event.Added), &row.Added); err != nil {
				return nil, err
			}
		}
		if event.Removed != "" && event.Removed != "null" {
			if err := common.UnmarshalJsonStr(string(event.Removed), &row.Removed); err != nil {
				return nil, err
			}
		}
		if event.InventoryDifference != "" {
			if err := common.UnmarshalJsonStr(string(event.InventoryDifference), &row.InventoryDifference); err != nil {
				return nil, err
			}
		}
		rows = append(rows, row)
	}
	return rows, nil
}

func sameMonitorSyncChannel(current, planned model.Channel) bool {
	return current.Status == planned.Status && current.Key == planned.Key && current.Type == planned.Type &&
		current.Group == planned.Group && current.Models == planned.Models && current.OtherInfo == planned.OtherInfo && current.OtherSettings == planned.OtherSettings &&
		current.ChannelInfo.IsMultiKey == planned.ChannelInfo.IsMultiKey && current.GetBaseURL() == planned.GetBaseURL() &&
		reflect.DeepEqual(current.ModelMapping, planned.ModelMapping) && reflect.DeepEqual(current.HeaderOverride, planned.HeaderOverride) && reflect.DeepEqual(current.Setting, planned.Setting)
}
