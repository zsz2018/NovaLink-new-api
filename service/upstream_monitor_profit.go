package service

import (
	"errors"
	"math"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/setting/ratio_setting"
	"gorm.io/gorm"
)

func MonitorState() (map[string]any, error) {
	config, err := GetMonitorConfig()
	if err != nil {
		return nil, err
	}
	devices := []model.MonitorDevice{}
	channels := []model.Channel{}
	if err := model.DB.Order("created_at desc, id desc").Find(&devices).Error; err != nil {
		return nil, err
	}
	activeJobs := model.DB.Select("id").Where("status IN ?", []string{"queued", "running", "awaiting_user"}).Limit(1).Find(&[]model.MonitorJob{})
	if activeJobs.Error != nil {
		return nil, activeJobs.Error
	}
	snapshots, err := monitorLatestVerifiedSnapshots(config.Accounts)
	if err != nil {
		return nil, err
	}
	if err := model.DB.Select("id", "name", commonGroupColumnMonitor(), "models", "model_mapping", "channel_info", "status", "other_info").Find(&channels).Error; err != nil {
		return nil, err
	}
	channelRows := make([]map[string]any, 0, len(channels))
	for _, channel := range channels {
		channelRows = append(channelRows, map[string]any{
			"id": channel.Id, "name": channel.Name, "group": channel.Group, "models": channel.Models,
			"model_mapping": channel.ModelMapping, "status": channel.Status, "model_sync_single_key": !channel.ChannelInfo.IsMultiKey,
			"model_sync_paused": channel.PausedByMonitorModelSync(),
		})
	}
	operating, err := monitorOperatingEstimate(config.Scenario, time.Now())
	if err != nil {
		return nil, err
	}
	rows, err := monitorProfitRows(config, snapshots, nil, nil, operating)
	if err != nil {
		return nil, err
	}
	catalogs, latestVersion, err := monitorComparisonCatalogs(config.Accounts)
	if err != nil {
		return nil, err
	}
	latestSync, err := monitorModelSyncLatest(config.Bindings)
	if err != nil {
		return nil, err
	}
	confirmations, err := monitorSyncConfirmations(config)
	if err != nil {
		return nil, err
	}
	repricingEvents, err := monitorRepricingHistory()
	if err != nil {
		return nil, err
	}
	state := map[string]any{
		"config": config, "devices": devices, "has_active_jobs": activeJobs.RowsAffected > 0,
		"snapshots": monitorSnapshotRows(snapshots), "channels": channelRows, "groups": ratio_setting.GetGroupRatioCopy(),
		"profit_rows": rows, "key_ready": MonitorKeyReady(), "official_catalogs": catalogs,
		"official_catalog_latest_version": latestVersion, "model_sync_latest": latestSync,
		"model_sync_confirmations": confirmations, "repricing_history": repricingEvents,
	}
	if operating != nil {
		state["operating_estimate"] = operating
	}
	return state, nil
}

func monitorLatestVerifiedSnapshots(accounts []MonitorAccount) ([]model.MonitorSnapshot, error) {
	if len(accounts) == 0 {
		return nil, nil
	}
	accountIDs := make([]string, 0, len(accounts))
	for _, account := range accounts {
		accountIDs = append(accountIDs, account.ID)
	}
	// Look up one winning ID per account and load only those snapshot payloads.
	configured := model.DB.Model(&model.MonitorSnapshot{}).Distinct("account_id").Where("account_id IN ?", accountIDs)
	latestID := model.DB.Model(&model.MonitorSnapshot{}).Select("id").
		Where("account_id = configured.account_id AND confirmed = ? AND complete = ?", true, true).
		Order("created_at desc, id desc").Limit(1)
	var snapshots []model.MonitorSnapshot
	err := model.DB.Joins("JOIN (?) AS configured ON monitor_snapshots.id = (?)", configured, latestID).
		Order("monitor_snapshots.created_at desc, monitor_snapshots.id desc").Find(&snapshots).Error
	return snapshots, err
}

func commonGroupColumnMonitor() string {
	if common.UsingMainDatabase(common.DatabaseTypePostgreSQL) {
		return `"group"`
	}
	return "`group`"
}

func monitorProfitRows(config MonitorConfig, snapshots []model.MonitorSnapshot, selection *MonitorProfitSelection, detail *MonitorProfitDetail, operating *MonitorOperatingEstimate) ([]MonitorProfitRow, error) {
	return monitorProfitRowsWithRatios(model.DB, config, snapshots, selection, detail, operating, nil)
}

func monitorProfitRowsWithRatios(db *gorm.DB, config MonitorConfig, snapshots []model.MonitorSnapshot, selection *MonitorProfitSelection, detail *MonitorProfitDetail, operating *MonitorOperatingEstimate, ratios map[string]float64) ([]MonitorProfitRow, error) {
	rows := []MonitorProfitRow{}
	latest := map[string]model.MonitorSnapshot{}
	for _, snapshot := range snapshots {
		if snapshot.Confirmed && snapshot.Complete {
			if _, exists := latest[snapshot.AccountID]; !exists {
				latest[snapshot.AccountID] = snapshot
			}
		}
	}
	accounts := map[string]MonitorAccount{}
	sites := map[string]MonitorSite{}
	for _, account := range config.Accounts {
		accounts[account.ID] = account
	}
	for _, site := range config.Sites {
		sites[site.ID] = site
	}
	var abilities []model.Ability
	if err := db.Where("enabled = ?", true).Order("channel_id, model").Find(&abilities).Error; err != nil {
		return nil, err
	}
	channels := map[int]model.Channel{}
	var channelList []model.Channel
	if err := db.Select("id", "name", "model_mapping", "status").Find(&channelList).Error; err != nil {
		return nil, err
	}
	for _, channel := range channelList {
		channels[channel.Id] = channel
	}
	pricingNames := []string{}
	for _, ability := range abilities {
		if selection == nil || (ability.Group == selection.LocalGroup && ability.Model == selection.LocalModel) {
			pricingNames = append(pricingNames, ability.Model)
		}
	}
	if selection != nil && len(pricingNames) == 0 {
		return rows, nil
	}
	pricing, err := model.MonitorPricingInputs(db, pricingNames)
	if err != nil {
		return nil, err
	}
	entries := map[string]model.ModelPricingEntry{}
	for _, entry := range pricing.Entries {
		entries[entry.ModelName] = entry
	}
	conflicts := monitorBindingConflicts(config.Bindings)
	for _, ability := range abilities {
		if selection != nil && (ability.Group != selection.LocalGroup || ability.Model != selection.LocalModel) {
			continue
		}
		channel, exists := channels[ability.ChannelId]
		if !exists || channel.Status != common.ChannelStatusEnabled {
			continue
		}
		matched := false
		for _, binding := range config.Bindings {
			if selection != nil && binding.ID != selection.BindingID {
				continue
			}
			if binding.ChannelID != ability.ChannelId || (binding.LocalModel != "" && binding.LocalModel != ability.Model) {
				continue
			}
			matched = true
			account, exists := accounts[binding.AccountID]
			if !exists {
				continue
			}
			site := sites[account.SiteID]
			upstream := monitorBoundModelName(binding, channel, ability.Model)
			ratio := 1.0
			if ratios == nil {
				ratio = ratio_setting.GetGroupRatio(ability.Group)
			} else if value, ok := ratios[ability.Group]; ok {
				ratio = value
			}
			special, hasSpecial := ratio_setting.GetGroupGroupRatio(config.Scenario.UserGroup, ability.Group)
			hasSpecial = config.Scenario.UserGroup != "" && hasSpecial
			if hasSpecial {
				ratio = special
			}
			row := MonitorProfitRow{BindingID: binding.ID, LocalGroup: ability.Group, LocalRatio: ratio, ChannelID: channel.Id, ChannelName: channel.Name, AccountID: account.ID, SiteName: site.Name, UpstreamGroup: binding.UpstreamGroup, LocalModel: ability.Model, UpstreamModel: upstream, Status: "pending", Reason: "No confirmed complete upstream snapshot", specialRatio: hasSpecial}
			if conflicts[binding.ChannelID] {
				row.Reason = monitorBindingConflictReason
				rows = append(rows, row)
				continue
			}
			var matchedPrice *MonitorModelPrice
			snapshot, exists := latest[account.ID]
			if exists {
				row.SnapshotID, row.CapturedAt = snapshot.ID, snapshot.CreatedAt
				var data MonitorData
				if err := common.UnmarshalJsonStr(string(snapshot.Data), &data); err != nil {
					return nil, err
				}
				for _, group := range data.Groups {
					if group.Name == binding.UpstreamGroup {
						row.UpstreamRatio = group.Ratio
						break
					}
				}
				matchedPrice, row.Reason = monitorComparisonPrice(data, account, site, upstream, binding.UpstreamGroup)
			}
			if detail != nil {
				*detail = monitorExplainProfit(row, config.Scenario, account, site, matchedPrice, entries[ability.Model])
				row = detail.Row
				operating.apply(&detail.Row, detail.TierSamples)
				detail.OperatingEstimate = operating
			} else if matchedPrice != nil {
				expression, localErr := monitorLocalExpressionOn(db, entries[ability.Model])
				row.TierSamples = monitorCompareProfit(&row, config.Scenario, account, site, *matchedPrice, expression, localErr, false)
			}
			operating.apply(&row, row.TierSamples)
			rows = append(rows, row)
		}
		if !matched && selection == nil {
			rows = append(rows, MonitorProfitRow{LocalGroup: ability.Group, LocalRatio: ratio_setting.GetGroupRatio(ability.Group), ChannelID: channel.Id, ChannelName: channel.Name, LocalModel: ability.Model, Status: "pending", Reason: "Missing upstream binding"})
		}
	}
	return rows, nil
}

func monitorCalculateProfit(row *MonitorProfitRow, scenario MonitorScenario, account MonitorAccount, site MonitorSite, price MonitorModelPrice, local model.ModelPricingEntry) {
	monitorCalculateProfitOn(model.DB, row, scenario, account, site, price, local)
}

func monitorCalculateProfitOn(db *gorm.DB, row *MonitorProfitRow, scenario MonitorScenario, account MonitorAccount, site MonitorSite, price MonitorModelPrice, local model.ModelPricingEntry) {
	expression, err := monitorLocalExpressionOn(db, local)
	monitorCalculateProfitWithExpression(row, scenario, account, site, price, expression, err)
}

func monitorCalculateProfitWithExpression(row *MonitorProfitRow, scenario MonitorScenario, account MonitorAccount, site MonitorSite, price MonitorModelPrice, expression string, localErr error) {
	row.Revenue, row.Cost, row.Profit, row.Margin, row.nominalSale = nil, nil, nil, nil, nil
	row.LocalTier, row.UpstreamTier, row.Status = "", "", "pending"
	row.Estimated, row.PriceSource = price.PriceSource != nil, price.PriceSource
	if scenario.FeeBearer == "unknown" || account.FeeBearer == "unknown" {
		row.Reason = "Confirm which party bears the recharge fees"
		return
	}
	if price.PricingPending {
		row.Reason = "Upstream pricing rules need confirmation"
		return
	}
	if price.Currency != site.Currency || price.IncludesGroup == nil {
		row.Reason = "Confirm upstream price currency and whether it includes the group ratio"
		return
	}
	cost, purchase, err := monitorUpstreamPrice(price, scenario)
	if err != nil {
		row.Reason = err.Error()
		return
	}
	if localErr != nil {
		row.Reason = localErr.Error()
		return
	}
	revenue, sale, err := monitorScenarioExpression(expression, scenario, false)
	if err != nil {
		row.Reason = err.Error()
		return
	}
	row.LocalTier, row.UpstreamTier = sale.MatchedTier, purchase.MatchedTier
	if sale.BillingUnit != purchase.BillingUnit {
		row.Reason = "Local and upstream billing units differ"
		return
	}
	localFactors, upstreamFactors := monitorProfitFactors(*row, scenario, account, site, &price)
	if upstreamFactors.GroupRatio == nil {
		row.Reason = "Upstream group ratio is unknown"
		return
	}
	if scenario.IncludeOperatingCosts {
		row.nominalSale = monitorKnownAmount(revenue * row.LocalRatio * scenario.USDExchange)
	}
	revenue = localFactors.convert(revenue)
	cost = upstreamFactors.convert(cost)
	if !monitorFinite(revenue) || !monitorFinite(cost) {
		row.Reason = "Scenario amount is outside the supported range"
		return
	}
	profit := revenue - cost
	var margin *float64
	if revenue > 0 {
		ratio := profit / revenue
		if math.IsInf(ratio, 0) {
			row.Reason = "Scenario amount is outside the supported range"
			return
		}
		margin = &ratio
	}
	row.Revenue, row.Cost, row.Profit, row.Margin = &revenue, &cost, &profit, margin
	row.Status, row.Reason = "ready", ""
}

func monitorLocalExpression(entry model.ModelPricingEntry) (string, error) {
	return monitorLocalExpressionOn(model.DB, entry)
}

func monitorLocalExpressionOn(db *gorm.DB, entry model.ModelPricingEntry) (string, error) {
	if entry.ModelName == "" {
		return "", errors.New("Local model pricing is not configured")
	}
	pricing := entry.Effective
	expression, _ := pricing["billing_setting.billing_expr"].(string)
	if pricing["billing_setting.billing_mode"] != "tiered_expr" {
		conversion, err := model.PreviewModelPricingConversionOn(db, entry.ModelName, entry.Configured)
		if err != nil {
			return "", err
		}
		if conversion.UnsupportedReason != "" {
			return "", errors.New(conversion.UnsupportedReason)
		}
		expression = conversion.Expression
	}
	if expression == "" {
		return "", errors.New("Local model expression is missing")
	}
	return expression, nil
}
