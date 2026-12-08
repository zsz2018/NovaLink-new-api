package service

import (
	"errors"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/google/uuid"
)

func monitorSyncTokenID(id string) bool {
	if len(id) == 36 {
		_, err := uuid.Parse(id)
		return err == nil
	}
	parsed, err := strconv.ParseUint(id, 10, 53)
	return err == nil && parsed > 0 && strconv.FormatUint(parsed, 10) == id
}

func monitorSyncGroup(group string) bool {
	return utf8.ValidString(group) && len(group) <= 128 && strings.TrimSpace(group) == group && strings.IndexFunc(group, unicode.IsControl) < 0 && !strings.Contains(strings.ToLower(group), "[redacted]")
}

func validateMonitorSyncPolicies(bindings []MonitorBinding) error {
	ids := map[string]bool{}
	channels := map[int]bool{}
	for _, binding := range bindings {
		policy := binding.ModelSync
		if policy == nil {
			continue
		}
		if len(ids) >= 500 || policy.ID == "" || len(policy.ID) > 64 || strings.TrimSpace(policy.ID) != policy.ID || strings.IndexFunc(policy.ID, unicode.IsControl) >= 0 || ids[policy.ID] || channels[binding.ChannelID] || !monitorSyncGroup(binding.UpstreamGroup) || !monitorSyncTokenID(policy.TokenID) {
			return errors.New("Invalid channel model synchronization policy")
		}
		if err := validateMonitorAllowedModels(policy.AllowedModels); err != nil {
			return err
		}
		ids[policy.ID], channels[binding.ChannelID] = true, true
	}
	return nil
}

func validateMonitorAllowedModels(models *[]string) error {
	if models == nil {
		return nil
	}
	invalid := errors.New("Invalid model synchronization allowlist")
	if len(*models) > 20000 {
		return invalid
	}
	seen := make(map[string]bool, len(*models))
	for _, name := range *models {
		if !validMonitorSyncModelName(name) || seen[name] {
			return invalid
		}
		seen[name] = true
	}
	return nil
}

func validMonitorSyncModelName(name string) bool {
	return name != "" && len(name) <= 255 && utf8.ValidString(name) && strings.TrimSpace(name) == name &&
		!strings.ContainsRune(name, ',') && strings.IndexFunc(name, unicode.IsControl) < 0
}

func monitorTokenListRequest(extraction *MonitorExtraction, request MonitorRequestRule) bool {
	if request.Method != http.MethodGet {
		return false
	}
	if extraction.Adapter == "" {
		return extraction.TokenList != nil && extraction.TokenList.RequestID == request.ID
	}
	target, err := url.Parse(request.URL)
	if err != nil {
		return false
	}
	path := target.EscapedPath()
	return extraction.Adapter == "newapi" && path == "/api/token/" || extraction.Adapter == "sub2api" && path == "/api/v1/keys"
}

func monitorDirectAccountMapping(mapping MonitorMapping) bool {
	field := mapping.Fields["value"]
	return mapping.Target == "account_id" && mapping.Iterate == "single" && field.Kind == "path" && field.Source == "" &&
		field.Translate == nil && field.Scale == nil && field.Multiply == nil && field.Divide == nil && field.FallbackPath == "" &&
		(mapping.Root == "" || validMonitorNestedPointer(mapping.Root)) && (field.Path == "" || validMonitorNestedPointer(field.Path))
}

// Identify the response that can corroborate the current account in token proof.
// Callers additionally require a same-origin GET and all declared source pages.
func monitorAccountProofRequest(extraction *MonitorExtraction, request MonitorRequestRule) bool {
	if extraction.Adapter == "" {
		return slices.ContainsFunc(extraction.Mappings, func(mapping MonitorMapping) bool {
			return mapping.RequestID == request.ID && monitorDirectAccountMapping(mapping)
		})
	}
	if len(request.Query) != 0 {
		return false
	}
	target, err := url.Parse(request.URL)
	if err != nil {
		return false
	}
	path := strings.TrimSuffix(target.EscapedPath(), "/")
	return extraction.Adapter == "newapi" && path == "/api/user/self" || extraction.Adapter == "sub2api" && path == "/api/v1/auth/me"
}

func validateMonitorTokenListRule(rule *MonitorTokenListRule, requests map[string]MonitorRequestRule) error {
	invalid := errors.New("Invalid monitor token list rules")
	request := requests[rule.RequestID]
	if request.ID == "" || request.Method != http.MethodGet {
		return invalid
	}
	origin, _ := monitorOrigin(request.URL)
	// A duplicate GET rule would let a generic mapping select the very same
	// response by another ID, even if it declared a narrower query.
	target, _ := url.Parse(request.URL)
	for id, other := range requests {
		if id == request.ID || other.Method != http.MethodGet {
			continue
		}
		otherOrigin, _ := monitorOrigin(other.URL)
		otherURL, _ := url.Parse(other.URL)
		if otherOrigin == origin && otherURL.Path == target.Path {
			return invalid
		}
	}
	validTokenPath := func(path string) bool {
		if path == "" || strings.Count(path, "/") > 40 || !validMonitorPointer(path) || strings.IndexFunc(path, unicode.IsControl) >= 0 {
			return false
		}
		unescape := strings.NewReplacer("~1", "/", "~0", "~")
		for part := range strings.SplitSeq(path[1:], "/") {
			part = unescape.Replace(part)
			name := strings.NewReplacer("_", "", "-", "").Replace(strings.ToLower(part))
			if monitorSensitiveKey(part) && !slices.Contains([]string{"tokenid", "apikeyid", "apikeys"}, name) {
				return false
			}
		}
		return true
	}
	if rule.Items != "" && !validTokenPath(rule.Items) {
		return invalid
	}
	pathSets := [][3]string{{rule.ID, rule.Group, rule.Enabled}}
	if rule.Pagination != nil {
		pathSets = append(pathSets, [3]string{rule.Pagination.Page, rule.Pagination.PageSize, rule.Pagination.Total})
	}
	for _, paths := range pathSets {
		if paths[0] == paths[1] || paths[0] == paths[2] || paths[1] == paths[2] {
			return invalid
		}
		for _, path := range paths {
			if !validTokenPath(path) {
				return invalid
			}
		}
	}
	if rule.ActiveValues == nil && rule.InactiveValues == nil {
		return nil
	}
	if len(rule.ActiveValues) == 0 || len(rule.ActiveValues) > 20 || len(rule.InactiveValues) == 0 || len(rule.InactiveValues) > 20 {
		return invalid
	}
	seen := map[string]bool{}
	for _, values := range [][]string{rule.ActiveValues, rule.InactiveValues} {
		for _, value := range values {
			if !validMonitorTranslation(value, 64) || strings.TrimSpace(value) != value || seen[value] {
				return invalid
			}
			seen[value] = true
		}
	}
	return nil
}

// Directory pages are unfiltered. A reviewed scope is a group assertion, not a
// licence to retain arbitrary request or page filters.
func monitorInventoryPage(raw string, site MonitorSite, rule *MonitorModelInventoryRule) (string, error) {
	page, err := monitorCollectionPage(raw, site, false)
	if err != nil {
		return "", err
	}
	parsed, _ := url.Parse(page)
	origin, _ := monitorOrigin(page)
	if origin != site.Origin || parsed.ForceQuery {
		return "", errors.New("The model directory data is invalid")
	}
	for key, values := range parsed.Query() {
		if rule.Pagination == nil || len(values) != 1 || !slices.Contains([]string{"page", "p", "pageSize", "page_size", "size", "ps", "offset", "limit"}, key) {
			return "", errors.New("The model directory data is invalid")
		}
		number, err := strconv.ParseUint(values[0], 10, 53)
		if err != nil || strconv.FormatUint(number, 10) != values[0] || number == 0 && key != "offset" {
			return "", errors.New("The model directory data is invalid")
		}
	}
	return page, nil
}

var (
	monitorInventoryOrderKey   = regexp.MustCompile(`^[A-Za-z_-]+$`)
	monitorInventoryOrderValue = regexp.MustCompile(`^[A-Za-z0-9_-][A-Za-z0-9_.,:-]{0,47}$`)
)

// Ordering does not narrow the request binding; the executor checks every actual capture.
func validateMonitorInventoryRule(rule *MonitorModelInventoryRule, requests map[string]MonitorRequestRule, site MonitorSite) error {
	invalid := errors.New("The model directory data is invalid")
	if len(rule.RequestOrder) > 4 {
		return invalid
	}
	seen := make(map[string]bool, len(rule.RequestOrder))
	for key, value := range rule.RequestOrder {
		if !monitorInventoryOrderKey.MatchString(key) {
			return invalid
		}
		key = strings.ToLower(key)
		// Mirror the browser's ordering vocabulary; no general fixed query filters.
		switch key {
		case "sort", "sortby", "sort_by", "sort-by", "sortorder", "sort_order", "sort-order",
			"order", "orderby", "order_by", "order-by", "ordering", "direction",
			"sortdirection", "sort_direction", "sort-direction", "orderdirection", "order_direction", "order-direction":
		default:
			return invalid
		}
		if seen[key] || !monitorInventoryOrderValue.MatchString(value) || strings.Contains(strings.ToLower(value), "redacted") {
			return invalid
		}
		seen[key] = true
	}
	request := requests[rule.RequestID]
	origin, _ := monitorOrigin(request.URL)
	if request.ID == "" || request.Method != http.MethodGet || origin != site.Origin || len(request.Query) != 0 || len(request.PageURLs) == 0 {
		return invalid
	}
	if _, err := monitorInventoryPage(request.URL, site, rule); err != nil {
		return invalid
	}
	for _, page := range request.PageURLs {
		if _, err := monitorInventoryPage(page, site, rule); err != nil {
			return invalid
		}
	}
	if rule.ScopeGroup != "" && (!monitorSyncGroup(rule.ScopeGroup) || slices.Contains([]string{"auto", "__proto__", "prototype", "constructor"}, rule.ScopeGroup) || strings.Contains(strings.ToLower(rule.ScopeGroup), "[depth limit]")) ||
		rule.Group == "" && (rule.Models != nil || rule.ScopeGroup == "") {
		return invalid
	}
	paths := []string{rule.Items, rule.Name, rule.Group}
	if rule.Models != nil {
		if *rule.Models == "" {
			return invalid
		}
		paths = append(paths, *rule.Models)
	}
	if rule.Pagination != nil {
		p := rule.Pagination
		if p.Page == "" || p.PageSize == "" || p.Total == "" || p.Page == p.PageSize || p.Page == p.Total || p.PageSize == p.Total {
			return invalid
		}
		paths = append(paths, p.Page, p.PageSize, p.Total)
	}
	for _, path := range paths {
		if !utf8.ValidString(path) || strings.IndexFunc(path, unicode.IsControl) >= 0 || path != "" && !validMonitorNestedPointer(path) {
			return invalid
		}
	}
	return nil
}

// A directory source is optional only if none of the ordinary core mappings
// (including their cross-response operands) reads that response.
func monitorDirectoryOnlyRequest(extraction *MonitorExtraction, id string) bool {
	if extraction.Adapter != "" || extraction.ModelInventory == nil || extraction.ModelInventory.RequestID != id {
		return false
	}
	for _, mapping := range extraction.Mappings {
		if mapping.RequestID == id {
			return false
		}
		for _, field := range mapping.Fields {
			if monitorFieldUsesRequest(field, id) {
				return false
			}
		}
		if mapping.Tiers != nil {
			for _, field := range mapping.Tiers.Fields {
				if monitorFieldUsesRequest(field, id) {
					return false
				}
			}
		}
	}
	return true
}

func monitorFieldUsesRequest(field MonitorFieldMapping, id string) bool {
	return field.Source == id || field.Multiply != nil && monitorFieldUsesRequest(*field.Multiply, id) || field.Divide != nil && monitorFieldUsesRequest(*field.Divide, id)
}

func monitorFlowHasStage(steps []MonitorStep, stage string) bool {
	for _, step := range steps {
		if step.Group == stage || monitorFlowHasStage(step.Steps, stage) || monitorFlowHasStage(step.Otherwise, stage) {
			return true
		}
	}
	return false
}

func validateMonitorInventoryEvidence(data MonitorData, execution MonitorExecution, proofRequests map[string]bool) error {
	inventory := data.ModelInventory
	if inventory == nil {
		return nil
	}
	invalid := errors.New("The model directory data is invalid")
	extraction := execution.Flow.Extraction
	rule := extraction.ModelInventory
	if extraction.Adapter != "" || rule == nil || data.ModelInventoryComplete {
		return invalid
	}
	switch inventory.Status {
	case "source_missing", "account_unverified", "pagination_incomplete", "invalid_catalogue":
		if inventory.Groups != nil {
			return invalid
		}
		return nil
	case "verified":
	default:
		return invalid
	}
	if len(inventory.Groups) == 0 || len(inventory.Groups) > 500 || !proofRequests[rule.RequestID] {
		return invalid
	}
	accountCovered := false
	for _, request := range extraction.Requests {
		accountCovered = accountCovered || proofRequests[request.ID] && monitorAccountProofRequest(extraction, request)
	}
	if !accountCovered || rule.ScopeGroup != "" && (len(inventory.Groups) != 1 || inventory.Groups[0].Group != rule.ScopeGroup) {
		return invalid
	}
	known := make(map[string]bool, len(data.Groups))
	for _, group := range data.Groups {
		known[group.Name] = true
	}
	seen, count := map[string]bool{}, 0
	for _, group := range inventory.Groups {
		if group.Group == "" || group.Group == "auto" || !monitorSyncGroup(group.Group) || slices.Contains([]string{"__proto__", "prototype", "constructor"}, group.Group) || strings.Contains(strings.ToLower(group.Group), "[depth limit]") || !known[group.Group] || seen[group.Group] || group.Models == nil {
			return invalid
		}
		seen[group.Group] = true
		count += len(group.Models)
		if count > 20000 {
			return invalid
		}
		models := make(map[string]bool, len(group.Models))
		for _, name := range group.Models {
			if !validMonitorSyncModelName(name) || slices.Contains([]string{"__proto__", "prototype", "constructor"}, name) || strings.Contains(strings.ToLower(name), "[redacted]") || strings.Contains(strings.ToLower(name), "[depth limit]") || models[name] {
				return invalid
			}
			models[name] = true
		}
	}
	return nil
}

func validateMonitorSyncEvidence(data MonitorData, execution MonitorExecution, proofRequests map[string]bool) error {
	if !data.ModelInventoryComplete && !data.TokenGroupsComplete && len(data.TokenGroups) == 0 {
		return nil
	}
	invalid := errors.New("Invalid channel model synchronization evidence")
	if data.TokenGroupsComplete && (execution.Mode != "collect" || len(execution.ModelSyncTokenIDs) == 0) ||
		len(data.TokenGroups) > len(execution.ModelSyncTokenIDs) || !data.TokenGroupsComplete && len(data.TokenGroups) != 0 {
		return invalid
	}
	extraction := execution.Flow.Extraction
	accountSource, inventorySource := false, false
	tokenSelected, tokenCovered := false, true
	for _, request := range extraction.Requests {
		if monitorTokenListRequest(extraction, request) {
			tokenSelected = true
			tokenCovered = tokenCovered && proofRequests[request.ID] && len(request.Query) == 0
			continue
		}
		if !proofRequests[request.ID] {
			continue
		}
		accountSource = accountSource || monitorAccountProofRequest(extraction, request)
		if extraction.Adapter == "newapi" && len(request.Query) == 0 {
			target, err := url.Parse(request.URL)
			if err != nil {
				return invalid
			}
			inventorySource = inventorySource || strings.TrimSuffix(target.EscapedPath(), "/") == "/api/pricing"
		}
	}
	if !accountSource || data.ModelInventoryComplete && !inventorySource || data.TokenGroupsComplete && (!tokenSelected || !tokenCovered) {
		return invalid
	}
	seen := map[string]bool{}
	for _, token := range data.TokenGroups {
		if !monitorSyncTokenID(token.ID) || !slices.Contains(execution.ModelSyncTokenIDs, token.ID) || seen[token.ID] || !monitorSyncGroup(token.Group) {
			return invalid
		}
		seen[token.ID] = true
	}
	return nil
}

const monitorSyncSecretPrefix = "model-sync:"

// Operators identify the upstream token in its own portal. Bind that
// confirmation to this exact local credential and destination without exposing
// the key or its fingerprint to the browser or dashboard.
func monitorSyncChannelFingerprint(channel model.Channel, policy *MonitorModelSyncPolicy, account MonitorAccount, site MonitorSite) string {
	if channel.ChannelInfo.IsMultiKey || len(channel.GetKeys()) != 1 || channel.Key == "" || strings.IndexFunc(channel.Key, unicode.IsSpace) >= 0 || strings.ContainsAny(channel.Key, "[]") || len(channel.GetHeaderOverride()) != 0 {
		return ""
	}
	base := channel.GetBaseURL()
	origin, err := monitorOrigin(base)
	if err != nil || origin != site.Origin {
		return ""
	}
	u, err := url.Parse(base)
	if err != nil || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" {
		return ""
	}
	encoded, _ := common.Marshal([]string{
		policy.ID, strconv.Itoa(channel.Id), strconv.Itoa(channel.Type), policy.TokenID,
		account.ID, account.ExternalID, site.ID, site.Origin, base, channel.Key,
	})
	return monitorHash(string(encoded))
}

// MonitorModelEndpointMatches checks the resolved model-list destination before sending the bound key.
func MonitorModelEndpointMatches(base string, endpoint *url.URL) bool {
	if endpoint.User != nil || endpoint.Opaque != "" || endpoint.Fragment != "" || strings.Contains(endpoint.Path, "\\") {
		return false
	}
	baseOrigin, err := monitorOrigin(base)
	if err != nil {
		return false
	}
	origin, err := monitorOrigin(endpoint.Scheme + "://" + endpoint.Host)
	return err == nil && origin == baseOrigin
}

// Report only whether the saved confirmation still matches the current key and
// destination. Read credential fields only for channels with a saved policy.
func monitorSyncConfirmations(config MonitorConfig) (map[string]bool, error) {
	confirmed := map[string]bool{}
	var channelIDs []int
	for _, binding := range config.Bindings {
		if binding.ModelSync != nil {
			channelIDs = append(channelIDs, binding.ChannelID)
		}
	}
	if len(channelIDs) == 0 {
		return confirmed, nil
	}
	secrets, err := monitorSecrets()
	if err != nil {
		// Confirmation is unavailable if the stored secrets cannot be read.
		return confirmed, nil
	}
	var rows []model.Channel
	if err := model.DB.Where("id IN ?", channelIDs).Find(&rows).Error; err != nil {
		return nil, err
	}
	channels := make(map[int]model.Channel, len(rows))
	for _, channel := range rows {
		channels[channel.Id] = channel
	}
	accounts := make(map[string]MonitorAccount, len(config.Accounts))
	for _, account := range config.Accounts {
		accounts[account.ID] = account
	}
	sites := make(map[string]MonitorSite, len(config.Sites))
	for _, site := range config.Sites {
		sites[site.ID] = site
	}
	for _, binding := range config.Bindings {
		policy := binding.ModelSync
		if policy == nil {
			continue
		}
		fingerprint := secrets[monitorSyncSecretPrefix+policy.ID]
		account := accounts[binding.AccountID]
		confirmed[policy.ID] = fingerprint != "" && monitorSyncChannelFingerprint(channels[binding.ChannelID], policy, account, sites[account.SiteID]) == fingerprint
	}
	return confirmed, nil
}

func retainMonitorSyncSecrets(config MonitorConfig, secrets, keep map[string]string) error {
	var previousByPolicy map[string]MonitorBinding
	for _, binding := range config.Bindings {
		policy := binding.ModelSync
		if policy == nil {
			continue
		}
		key := monitorSyncSecretPrefix + policy.ID
		if value := secrets[key]; value != "" {
			if previousByPolicy == nil {
				previous, err := GetMonitorConfig()
				if err != nil {
					return err
				}
				if previous.Version != config.Version {
					return ErrMonitorConflict
				}
				previousByPolicy = make(map[string]MonitorBinding)
				for _, existing := range previous.Bindings {
					if existing.ModelSync != nil {
						previousByPolicy[existing.ModelSync.ID] = existing
					}
				}
			}
			previous := previousByPolicy[policy.ID]
			if previous.ModelSync == nil || previous.ChannelID != binding.ChannelID || previous.AccountID != binding.AccountID || previous.UpstreamGroup != binding.UpstreamGroup || previous.ModelSync.TokenID != policy.TokenID {
				return errors.New("Reconfirm the channel and upstream token binding")
			}
			keep[key] = value
			continue
		}
		accountIndex := slices.IndexFunc(config.Accounts, func(account MonitorAccount) bool { return account.ID == binding.AccountID })
		account := config.Accounts[accountIndex]
		siteIndex := slices.IndexFunc(config.Sites, func(site MonitorSite) bool { return site.ID == account.SiteID })
		channel, err := model.GetChannelById(binding.ChannelID, true)
		if err != nil {
			return errors.New("Select an existing channel for model synchronization")
		}
		fingerprint := monitorSyncChannelFingerprint(*channel, policy, account, config.Sites[siteIndex])
		if fingerprint == "" {
			return errors.New("Model synchronization requires a same-origin single-key channel without request header overrides")
		}
		if policy.Enabled && channel.GetOtherSettings().UpstreamModelUpdateAutoSyncEnabled && channel.GetOtherSettings().UpstreamModelUpdateCheckEnabled {
			return errors.New("The channel uses the existing automatic model updater")
		}
		keep[key] = fingerprint
	}
	return nil
}
