package service

import (
	"errors"
	"maps"
	"net/url"
	"reflect"
	"slices"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"gorm.io/gorm"
)

// monitorBackupSite uses the backup as the sole first-party origin.
// Extra authorized sources remain available, but the primary can never be used by
// a backup attempt, even if an operator explicitly repeated it in allowed_origins.
func monitorBackupSite(site MonitorSite) (MonitorSite, error) {
	origin, err := monitorOrigin(site.BackupOrigin)
	if err != nil || origin != site.BackupOrigin || origin == site.Origin {
		return MonitorSite{}, errors.New("Invalid monitor site")
	}
	allowed := make([]string, 0, len(site.AllowedOrigins))
	for _, origin := range site.AllowedOrigins {
		if origin != site.Origin && origin != site.BackupOrigin {
			allowed = append(allowed, origin)
		}
	}
	site.Origin, site.BackupOrigin, site.AllowedOrigins = site.BackupOrigin, "", allowed
	return site, nil
}

// Only URL-bearing protocol fields are remapped. Never rewrite selectors, text,
// query values, mapping constants or URLs belonging to extra authorized sources.
func monitorBackupURL(raw, primary, backup string) string {
	origin, err := monitorOrigin(raw)
	if err != nil || origin != primary {
		return raw
	}
	parsed, err := url.Parse(raw)
	if err != nil {
		return raw
	}
	// The validated parsed authority determines the boundary, not a string prefix
	// of the primary host. Preserve the exact escaped path, query and fragment.
	return backup + raw[len(parsed.Scheme)+3+len(parsed.Host):]
}

func monitorBackupSteps(steps []MonitorStep, primary, backup string) {
	for i := range steps {
		step := &steps[i]
		step.URL = monitorBackupURL(step.URL, primary, backup)
		if step.Condition != nil {
			step.Condition.URL = monitorBackupURL(step.Condition.URL, primary, backup)
		}
		monitorBackupSteps(step.Steps, primary, backup)
		monitorBackupSteps(step.Otherwise, primary, backup)
	}
}

// Derive from the immutable primary plan, without retaining aliases to its tree.
// This is shared by collect polling and result validation; backup_flow supplied
// by a caller is never an authority for expected source URLs.
func monitorBackupFlow(flow MonitorFlow, site MonitorSite) (MonitorFlow, error) {
	backupSite, err := monitorBackupSite(site)
	if err != nil {
		return MonitorFlow{}, err
	}
	if err := validateMonitorFlowSteps(flow, site); err != nil {
		return MonitorFlow{}, err
	}
	if err := validateMonitorExtraction(flow.Extraction, site); err != nil {
		return MonitorFlow{}, err
	}
	backup, err := remapMonitorFlow(flow, site.Origin, backupSite.Origin)
	if err != nil {
		return MonitorFlow{}, err
	}
	if err := validateMonitorFlowSteps(backup, backupSite); err != nil {
		return MonitorFlow{}, err
	}
	if err := validateMonitorExtraction(backup.Extraction, backupSite); err != nil {
		return MonitorFlow{}, err
	}
	return backup, nil
}

// Copy the flow before rewriting structured URL fields in either direction.
func remapMonitorFlow(flow MonitorFlow, from, to string) (MonitorFlow, error) {
	encoded, err := common.Marshal(flow)
	if err != nil {
		return MonitorFlow{}, err
	}
	var backup MonitorFlow
	if err := common.Unmarshal(encoded, &backup); err != nil {
		return MonitorFlow{}, err
	}
	monitorBackupSteps(backup.Steps, from, to)
	if backup.Login != nil {
		backup.Login.URL = monitorBackupURL(backup.Login.URL, from, to)
		monitorBackupSteps(backup.Login.Steps, from, to)
		if backup.Login.Success != nil {
			backup.Login.Success.URL = monitorBackupURL(backup.Login.Success.URL, from, to)
		}
	}
	if backup.Extraction != nil {
		for i := range backup.Extraction.Requests {
			rule := &backup.Extraction.Requests[i]
			rule.URL = monitorBackupURL(rule.URL, from, to)
			for j := range rule.PageURLs {
				rule.PageURLs[j] = monitorBackupURL(rule.PageURLs[j], from, to)
			}
		}
	}
	return backup, nil
}

// A token preview can only replace the optional list rule and its classified
// GET bindings. All other requests and mappings remain part of the core.
func splitMonitorExtraction(extraction *MonitorExtraction) (MonitorExtraction, []MonitorRequestRule) {
	core := *extraction
	core.TokenList = nil
	core.Requests = nil
	var tokens []MonitorRequestRule
	for _, rule := range extraction.Requests {
		if monitorTokenListRequest(extraction, rule) {
			tokens = append(tokens, rule)
		} else {
			core.Requests = append(core.Requests, rule)
		}
	}
	return core, tokens
}

func validateMonitorTokenPreview(preview MonitorTokenPreview, execution MonitorExecution, since, now int64, secrets []string) error {
	if preview.ExecutionOrigin != execution.Site.Origin {
		return errors.New("Invalid monitor execution origin")
	}
	if preview.AccountID == "" || len(preview.AccountID) > 255 || preview.AccountID != execution.Account.ExternalID {
		return errors.New("Captured account identity does not match the configured account")
	}
	invalid := errors.New("Invalid monitor token list preview evidence")
	if len(preview.Sources) == 0 || len(preview.Sources) > 300 {
		return invalid
	}
	if err := validateMonitorSecretFields(preview.AccountID, secrets); err != nil {
		return invalid
	}

	type proofRequest struct {
		rule      MonitorRequestRule
		tokenList bool
		pages     map[string]bool
	}
	extraction := execution.Flow.Extraction
	requests := make(map[string]proofRequest)
	for _, rule := range extraction.Requests {
		tokenList := monitorTokenListRequest(extraction, rule)
		origin, _ := monitorOrigin(rule.URL)
		if !tokenList && !monitorAccountProofRequest(extraction, rule) {
			continue
		}
		if origin != execution.Site.Origin || rule.Method != "GET" || len(rule.PageURLs) == 0 {
			if tokenList {
				return invalid
			}
			continue
		}
		pages := make(map[string]bool, len(rule.PageURLs))
		for _, page := range rule.PageURLs {
			pageOrigin, _ := monitorOrigin(page)
			if pageOrigin == execution.Site.Origin {
				pages[page] = false
			}
		}
		if len(pages) == len(rule.PageURLs) {
			requests[rule.ID] = proofRequest{rule, tokenList, pages}
		}
	}
	for _, source := range preview.Sources {
		request, exists := requests[source.RequestID]
		if !exists || source.Method != request.rule.Method || source.URL != request.rule.URL ||
			source.CapturedAt <= 0 || source.CapturedAt < since || source.CapturedAt > now+300 || !monitorSyncGroup(source.Group) {
			return invalid
		}
		page, err := monitorCollectionPage(source.PageURL, execution.Site, request.tokenList)
		if _, bound := request.pages[page]; err != nil || !bound {
			return invalid
		}
		if err := validateMonitorSecretFields([]any{source.PageURL, source.Group}, secrets); err != nil {
			return invalid
		}
		request.pages[page] = true
	}
	accountCovered := false
	for _, request := range requests {
		covered := true
		for _, seen := range request.pages {
			covered = covered && seen
		}
		if request.tokenList && !covered {
			return invalid
		}
		accountCovered = accountCovered || !request.tokenList && covered
	}
	if !accountCovered {
		return invalid
	}
	return nil
}

// SaveMonitorBrowserFlow grants an active browser recording only the right to
// save its assigned flow. Other configuration and encrypted secrets stay intact.
func SaveMonitorBrowserFlow(device *model.MonitorDevice, id string, request MonitorFlowSaveRequest) (MonitorFlow, error) {
	flow := request.Flow
	now := common.GetTimestamp()
	var job model.MonitorJob
	if request.LeaseToken == "" {
		return flow, errors.New("Invalid or expired monitor execution lease")
	}
	if err := model.DB.Where("id = ? AND device_id = ? AND mode = ? AND status IN ? AND lease_hash = ? AND lease_until >= ?", id, device.ID, "record", []string{"running", "awaiting_user"}, monitorHash(request.LeaseToken), now).First(&job).Error; err != nil {
		return flow, errors.New("Invalid or expired monitor execution lease")
	}
	execution, err := monitorExecution(&job)
	if err != nil {
		return flow, err
	}
	if flow.ID != execution.Flow.ID || flow.SiteID != execution.Site.ID {
		return flow, errors.New("Monitor flow does not belong to this browser task")
	}
	if flow.Revision != job.FlowRevision {
		return flow, ErrMonitorConflict
	}
	if err := validateMonitorFlowSteps(flow, execution.Site); err != nil {
		return flow, err
	}
	flow.Name = strings.TrimSpace(flow.Name)
	if flow.Name == "" || len(flow.Name) > 128 || flow.CaptureSeconds < 1 {
		return flow, errors.New("Invalid monitor flow")
	}
	config, err := GetMonitorConfig()
	if err != nil {
		return flow, err
	}
	index := -1
	for i, candidate := range config.Flows {
		if candidate.ID == flow.ID {
			if candidate.SiteID != flow.SiteID || candidate.Revision != flow.Revision {
				return flow, ErrMonitorConflict
			}
			index = i
			break
		}
	}
	if index < 0 && flow.Revision != 0 {
		return flow, ErrMonitorConflict
	}
	accountIndex := slices.IndexFunc(config.Accounts, func(account MonitorAccount) bool { return account.ID == job.AccountID })
	if accountIndex < 0 {
		return flow, errors.New("Monitor account not found")
	}
	if config.Accounts[accountIndex].SiteID != execution.Site.ID {
		return flow, ErrMonitorConflict
	}
	var primarySite MonitorSite
	if execution.RecordTarget == "backup" {
		// An edit to the site's origins or account while this task was open
		// must not redirect publication of the task's verified draft.
		if config.Version != job.ConfigVersion {
			return flow, ErrMonitorConflict
		}
		for _, site := range config.Sites {
			if site.ID == execution.Site.ID {
				primarySite = site
				break
			}
		}
		if primarySite.BackupOrigin != execution.Site.Origin {
			return flow, ErrMonitorConflict
		}
	}
	if request.Preview != nil && request.TokenPreview != nil {
		return flow, errors.New("Provide only one monitor flow preview")
	}
	// Compare before page URL normalization, against both the task and the
	// current revision. Page steps and the protected login may still be edited.
	retainCore, tokenChanged, hasToken := false, false, false
	if index >= 0 && job.FlowRevision > 0 && execution.Flow.Revision == job.FlowRevision &&
		flow.Extraction != nil && execution.Flow.Extraction != nil && config.Flows[index].Extraction != nil &&
		execution.Account.ExternalID != "" && execution.Account.ExternalID == config.Accounts[accountIndex].ExternalID {
		current := config.Flows[index]
		if execution.RecordTarget == "backup" {
			current, err = remapMonitorFlow(current, primarySite.Origin, execution.Site.Origin)
			if err != nil {
				return flow, err
			}
		}
		proposedCore, proposedTokens := splitMonitorExtraction(flow.Extraction)
		frozenCore, frozenTokens := splitMonitorExtraction(execution.Flow.Extraction)
		currentCore, currentTokens := splitMonitorExtraction(current.Extraction)
		retainCore = reflect.DeepEqual(proposedCore, frozenCore) && reflect.DeepEqual(proposedCore, currentCore)
		tokenChanged = !reflect.DeepEqual(proposedTokens, frozenTokens) || !reflect.DeepEqual(proposedTokens, currentTokens) ||
			!reflect.DeepEqual(flow.Extraction.TokenList, execution.Flow.Extraction.TokenList) || !reflect.DeepEqual(flow.Extraction.TokenList, current.Extraction.TokenList)
		hasToken = len(proposedTokens) != 0
	}
	// A configured ordinary directory always needs a fresh full-site preview;
	// neither unchanged-core reuse nor the token-only shortcut can publish it.
	hasInventory := flow.Extraction != nil && flow.Extraction.ModelInventory != nil
	if hasInventory && request.Preview == nil {
		return flow, errors.New("Preview the complete structured result before saving mappings")
	}
	needsTokenPreview := !hasInventory && retainCore && tokenChanged && hasToken
	if request.TokenPreview != nil && !needsTokenPreview {
		return flow, errors.New("Preview the complete structured result before saving mappings")
	}
	if needsTokenPreview && request.TokenPreview == nil {
		return flow, errors.New("Preview the complete token list before saving its mapping")
	}
	if request.TokenPreview == nil && ((request.Preview == nil && !(retainCore && execution.RecordTarget == "")) ||
		(request.Preview != nil && !request.Preview.Complete)) {
		return flow, errors.New("Preview the complete structured result before saving mappings")
	}
	if flow.Extraction == nil {
		return flow, errors.New("Map account identity, balances and groups before collecting")
	}
	for i := range flow.Extraction.Requests {
		rule := &flow.Extraction.Requests[i]
		if len(rule.PageURLs) == 0 {
			return flow, errors.New("Associate each selected request with its source page before saving")
		}
		for j, raw := range rule.PageURLs {
			page, err := monitorCollectionPage(raw, execution.Site, monitorTokenListRequest(flow.Extraction, *rule))
			if err != nil {
				return flow, err
			}
			rule.PageURLs[j] = page
		}
	}
	execution.Flow = flow
	if request.Preview != nil {
		preview, err := validateMonitorBatch(*request.Preview, execution, job.CreatedAt)
		if err != nil {
			return flow, err
		}
		if flow.Extraction.ModelInventory != nil && (preview.ModelInventory == nil || preview.ModelInventory.Status != "verified") {
			return flow, errors.New(monitorCapturedModelInventory(preview, flow.Extraction).unavailableReason)
		}
		if expected := config.Accounts[accountIndex].ExternalID; expected != "" && expected != preview.AccountID {
			return flow, errors.New("Captured account identity does not match the configured account")
		}
		config.Accounts[accountIndex].ExternalID = preview.AccountID
		execution.Account.ExternalID = preview.AccountID
	}
	secrets, err := monitorSecrets()
	if err != nil {
		return flow, err
	}
	// Include the frozen credential when an account password changed during the
	// task. Neither the current nor the old password may become workflow text.
	secrets["task_password"] = execution.Account.Password
	passwords := slices.Collect(maps.Values(secrets))
	if err := validateMonitorFlowSecrets(flow, passwords); err != nil {
		return flow, err
	}
	if request.TokenPreview != nil {
		if err := validateMonitorExtraction(flow.Extraction, execution.Site); err != nil {
			return flow, err
		}
		if err := validateMonitorTokenPreview(*request.TokenPreview, execution, job.CreatedAt, now, passwords); err != nil {
			return flow, err
		}
	}
	flow.Revision++
	storedFlow := flow
	if execution.RecordTarget == "backup" {
		storedFlow, err = remapMonitorFlow(flow, execution.Site.Origin, primarySite.Origin)
		if err != nil {
			return flow, err
		}
	}
	if index < 0 {
		config.Flows = append(config.Flows, storedFlow)
	} else {
		config.Flows[index] = storedFlow
	}
	sites, err := validateMonitorConfigStructure(config)
	if err != nil {
		return flow, err
	}
	// An unchanged flow may need an explicit rebuild of its obsolete mappings.
	// Validate this recording against the current site without rewriting or
	// admitting the unrelated extraction rules for execution.
	site := sites[flow.SiteID]
	if err := validateMonitorExtraction(storedFlow.Extraction, site); err != nil {
		return flow, err
	}
	if site.BackupOrigin != "" {
		if _, err := monitorBackupFlow(storedFlow, site); err != nil {
			return flow, err
		}
	}
	expectedVersion := config.Version
	config.Version++
	encoded, err := common.Marshal(config)
	if err != nil {
		return flow, err
	}
	if len(encoded) > monitorMaxConfigBytes {
		return flow, errors.New("Monitor configuration is too large")
	}
	execution.Flow = flow
	execution.Account.OfficialEstimate = nil
	frozenJSON, err := common.Marshal(execution)
	if err != nil {
		return flow, err
	}
	frozen, err := monitorEncrypt(string(frozenJSON))
	if err != nil {
		return flow, err
	}
	steps, err := common.Marshal(flow.Steps)
	if err != nil {
		return flow, err
	}
	err = model.DB.Transaction(func(tx *gorm.DB) error {
		if err := monitorBrowserOwner(tx, device.ID, now); err != nil {
			return err
		}
		if expectedVersion == 0 {
			if err := model.CreateMonitorConfiguration(tx, &model.MonitorConfiguration{ID: 1, Version: config.Version, Content: model.LongText(encoded)}); err != nil {
				return ErrMonitorConflict
			}
		} else {
			updated := tx.Model(&model.MonitorConfiguration{}).Where("id = 1 AND version = ?", expectedVersion).Updates(map[string]any{"version": config.Version, "content": model.LongText(encoded)})
			if updated.Error != nil {
				return updated.Error
			}
			if updated.RowsAffected != 1 {
				return ErrMonitorConflict
			}
		}
		updated := tx.Model(&model.MonitorJob{}).Where("id = ? AND device_id = ? AND mode = ? AND status IN ? AND lease_hash = ? AND lease_until >= ? AND flow_revision = ?", id, device.ID, "record", []string{"running", "awaiting_user"}, monitorHash(request.LeaseToken), common.GetTimestamp(), job.FlowRevision).Updates(map[string]any{"flow_id": flow.ID, "flow_revision": flow.Revision, "config_version": config.Version, "frozen": frozen, "recorded_steps": model.LongText(steps), "updated_at": common.GetTimestamp()})
		if updated.Error != nil {
			return updated.Error
		}
		if updated.RowsAffected != 1 {
			return errors.New("Monitor execution lease changed")
		}
		return nil
	})
	return flow, err
}
