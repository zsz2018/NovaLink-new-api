package service

import (
	"context"
	"errors"
	"maps"
	"reflect"
	"slices"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"gorm.io/gorm"
)

type MonitorModelSyncPreviewRequest struct {
	Version       int64     `json:"version"`
	PolicyID      string    `json:"policy_id"`
	Enabled       bool      `json:"enabled"`
	AutoRebind    bool      `json:"auto_rebind"`
	AllowedModels *[]string `json:"allowed_models"`
}

type MonitorModelSyncPreview struct {
	Group     string   `json:"group"`
	Catalogue []string `json:"catalogue"`
	Available []string `json:"available"`
	Added     []string `json:"added"`
	Removed   []string `json:"removed"`
	Action    string   `json:"action"`
	Reason    string   `json:"reason"`
}

// PreviewMonitorModelSync uses the latest completed collection to forecast the
// next run. The worker still requires a new collection for the saved revision.
func PreviewMonitorModelSync(ctx context.Context, request MonitorModelSyncPreviewRequest, fetch MonitorChannelModelProbe, diff MonitorChannelModelDiff) (MonitorModelSyncPreview, error) {
	preview := MonitorModelSyncPreview{Catalogue: []string{}, Added: []string{}, Removed: []string{}, Action: "attention", Reason: "Model synchronization requires a verified collection"}
	if err := validateMonitorAllowedModels(request.AllowedModels); err != nil {
		return preview, err
	}
	config, err := GetMonitorConfig()
	if err != nil {
		return preview, err
	}
	if config.Version != request.Version {
		return preview, ErrMonitorConflict
	}
	index := slices.IndexFunc(config.Bindings, func(binding MonitorBinding) bool {
		return binding.ModelSync != nil && binding.ModelSync.ID == request.PolicyID
	})
	if index < 0 {
		return preview, errors.New("The model synchronization policy was not found")
	}
	binding := config.Bindings[index]
	preview.Group = binding.UpstreamGroup
	if monitorBindingConflicts(config.Bindings)[binding.ChannelID] {
		preview.Reason = monitorBindingConflictReason
		return preview, nil
	}
	accountIndex := slices.IndexFunc(config.Accounts, func(account MonitorAccount) bool { return account.ID == binding.AccountID })
	if accountIndex < 0 {
		return preview, nil
	}
	account := config.Accounts[accountIndex]
	siteIndex := slices.IndexFunc(config.Sites, func(site MonitorSite) bool { return site.ID == account.SiteID })
	flowIndex := slices.IndexFunc(config.Flows, func(flow MonitorFlow) bool { return flow.ID == account.FlowID && flow.SiteID == account.SiteID })
	if siteIndex < 0 || flowIndex < 0 {
		return preview, nil
	}
	site, flow := config.Sites[siteIndex], config.Flows[flowIndex]
	db := model.DB.WithContext(ctx)
	// Include incomplete results from this revision so an older success cannot mask them.
	// Start time provides sub-second ordering when a job was queued for model sync.
	completedCaptures := db.Where("account_id = ? AND flow_id = ? AND flow_revision = ? AND mode = ? AND status = ?",
		account.ID, flow.ID, flow.Revision, "collect", "completed").
		Order("created_at DESC, COALESCE(model_sync_started_at, 0) DESC, id DESC").Session(&gorm.Session{})
	var job model.MonitorJob
	if err := completedCaptures.Take(&job).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return preview, nil
		}
		return preview, err
	}
	var snapshot model.MonitorSnapshot
	if err := db.Where("job_id = ?", job.ID).First(&snapshot).Error; err != nil {
		return preview, err
	}
	var data MonitorData
	if err := common.UnmarshalJsonStr(string(snapshot.Data), &data); err != nil {
		return preview, err
	}
	if !verifiedMonitorModelCapture(job, snapshot, data, account, site) {
		return preview, nil
	}
	// Configuration saves can change bindings without collecting again. Never
	// reuse ordinary directory evidence for a different extraction with the same
	// revision number, including different scope, pages or direct identity source.
	if flow.Extraction != nil && flow.Extraction.Adapter == "" {
		frozen, err := monitorExecution(&job)
		if err != nil {
			return preview, err
		}
		capturedFlow := frozen.Flow
		if data.ExecutionOrigin == site.BackupOrigin {
			capturedFlow, err = monitorBackupFlow(capturedFlow, frozen.Site)
			if err != nil {
				return preview, err
			}
			flow, err = monitorBackupFlow(flow, site)
			if err != nil {
				return preview, err
			}
		}
		if !reflect.DeepEqual(capturedFlow.Extraction, flow.Extraction) {
			return preview, nil
		}
	}
	inventory := monitorCapturedModelInventory(data, flow.Extraction)
	policy := *binding.ModelSync
	policy.Enabled, policy.AutoRebind, policy.AllowedModels = request.Enabled, request.AutoRebind, request.AllowedModels
	var token MonitorTokenGroup
	for _, candidate := range data.TokenGroups {
		if candidate.ID == policy.TokenID {
			token = candidate
			break
		}
	}
	if data.TokenGroupsComplete && token.Enabled && policy.Enabled && policy.AutoRebind && token.Group != "" && token.Group != "auto" &&
		(!inventory.completeUsableGroups || inventory.groups[token.Group] != nil) &&
		(policy.AllowedModels != nil || len(inventory.groups[token.Group]) > 0) {
		preview.Group = token.Group
	}
	for name := range maps.Keys(inventory.groups[preview.Group]) {
		if validMonitorSyncModelName(name) {
			preview.Catalogue = append(preview.Catalogue, name)
		}
	}
	slices.Sort(preview.Catalogue)
	if !data.TokenGroupsComplete {
		preview.Reason = "The upstream token list is incomplete"
		return preview, nil
	}
	secrets, err := monitorSecrets()
	if err != nil {
		return preview, err
	}
	plan, err := planMonitorModelSync(ctx, monitorModelSyncPlan{event: model.MonitorModelSyncEvent{
		ChannelID: binding.ChannelID, PreviousGroup: binding.UpstreamGroup,
	}}, &policy, account, site, secrets[monitorSyncSecretPrefix+policy.ID], token, inventory, fetch, diff)
	if err != nil {
		return preview, err
	}
	if plan.available != nil {
		// The read-only preview must not present a result for changes made during the probe.
		var current model.Channel
		if err := db.First(&current, binding.ChannelID).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return preview, ErrMonitorConflict
			}
			return preview, err
		}
		var latest model.MonitorJob
		if err := completedCaptures.Select("id").Take(&latest).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return preview, ErrMonitorConflict
			}
			return preview, err
		}
		var version int64
		if err := db.Model(&model.MonitorConfiguration{}).Select("version").Where("id = ?", 1).Scan(&version).Error; err != nil {
			return preview, err
		}
		if version != config.Version || latest.ID != job.ID || !sameMonitorSyncChannel(current, plan.channel) {
			return preview, ErrMonitorConflict
		}
	}
	preview.Available = plan.available
	preview.Action, preview.Reason = plan.event.Action, plan.event.Reason
	if plan.event.Added != "" && plan.event.Added != "null" {
		if err := common.UnmarshalJsonStr(string(plan.event.Added), &preview.Added); err != nil {
			return preview, err
		}
	}
	if plan.event.Removed != "" && plan.event.Removed != "null" {
		if err := common.UnmarshalJsonStr(string(plan.event.Removed), &preview.Removed); err != nil {
			return preview, err
		}
	}
	return preview, nil
}
