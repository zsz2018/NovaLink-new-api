package service

import (
	"context"
	"errors"
	"maps"
	"math"
	"slices"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/shopspring/decimal"
	"gorm.io/gorm"
)

const (
	maxMonitorRepricingRatio    = 1e15
	monitorRepricingRatioPlaces = 6
)

var monitorMissingLocalPriceReasons = []string{
	"Local model pricing is not configured",
	"Configure an input price before converting this model.",
	"Local model expression is missing",
}

type monitorRepricingQuote struct {
	Quote      *MonitorModelPrice `json:"quote,omitempty"`
	GroupRatio *float64           `json:"group_ratio,omitempty"`
}

type monitorRepricingQuoteChange struct {
	Model              string                 `json:"model"`
	UpstreamGroup      string                 `json:"upstream_group"`
	SnapshotID         string                 `json:"snapshot_id,omitempty"`
	PreviousSnapshotID string                 `json:"previous_snapshot_id,omitempty"`
	Before             *monitorRepricingQuote `json:"before,omitempty"`
	After              *monitorRepricingQuote `json:"after,omitempty"`
}

type monitorRepricingHistoryRow struct {
	model.MonitorRepricingEvent
	QuoteChanges []monitorRepricingQuoteChange `json:"quote_changes,omitempty"`
}

func runMonitorRepricing(ctx context.Context) error {
	var pending model.MonitorJob
	probe := model.DB.WithContext(ctx).Where("repricing_pending = ?", true).Select("id").Limit(1).Find(&pending)
	if probe.Error != nil || probe.RowsAffected == 0 {
		return probe.Error
	}
	config, err := GetMonitorConfig()
	if err != nil {
		return err
	}
	var operating *MonitorOperatingEstimate
	if len(config.Repricing) > 0 {
		operating, err = monitorOperatingEstimate(config.Scenario, time.Now())
		if err != nil {
			return err
		}
	}
	return model.ApplyMonitorRepricingBatch(ctx, func(tx *gorm.DB, jobs []model.MonitorJob, stored model.MonitorConfiguration, ratios map[string]float64, ambiguous bool) ([]model.MonitorRepricingEvent, error) {
		if config.Version != stored.Version {
			return nil, ErrMonitorConflict
		}
		if len(config.Repricing) == 0 {
			return nil, nil
		}
		return evaluateMonitorRepricing(tx, config, jobs, ratios, ambiguous, operating)
	})
}

func evaluateMonitorRepricing(tx *gorm.DB, config MonitorConfig, jobs []model.MonitorJob, ratios map[string]float64, ambiguous bool, operating *MonitorOperatingEstimate) ([]model.MonitorRepricingEvent, error) {
	pendingIDs := make(map[string]bool, len(jobs))
	for _, job := range jobs {
		pendingIDs[job.ID] = true
	}
	accounts := make(map[string]MonitorAccount, len(config.Accounts))
	for _, account := range config.Accounts {
		accounts[account.ID] = account
	}
	// Use the latest capture (including failures to produce a complete result)
	// as the baseline for publication. The display can still show its older quote.
	observed, current, previous := map[string]model.MonitorSnapshot{}, map[string]model.MonitorSnapshot{}, map[string]model.MonitorSnapshot{}
	currentData, previousData := map[string]MonitorData{}, map[string]MonitorData{}
	changed := map[string]bool{}
	for accountID, account := range accounts {
		var candidates []model.MonitorSnapshot
		if err := tx.Where("account_id = ?", accountID).Order("created_at desc, id desc").Limit(1).Find(&candidates).Error; err != nil {
			return nil, err
		}
		if len(candidates) == 0 {
			continue
		}
		snapshot := candidates[0]
		observed[accountID] = snapshot
		changed[accountID] = pendingIDs[snapshot.JobID]
		data, valid, err := monitorRepricingCapture(tx, config, account, snapshot)
		if err != nil {
			return nil, err
		}
		if valid {
			current[accountID], currentData[accountID] = snapshot, data
		}
		if !changed[accountID] {
			if valid {
				previous[accountID], previousData[accountID] = snapshot, data
			}
			continue
		}
		var older []model.MonitorSnapshot
		// Compare with the last processed capture, so multiple arrivals before
		// this scheduler tick transmit their cumulative change exactly once.
		query := tx.Where("account_id = ? AND confirmed = ? AND complete = ?", accountID, true, true).
			Where("job_id NOT IN (?)", tx.Model(&model.MonitorJob{}).Select("id").Where("repricing_pending = ?", true)).
			Where("created_at < ? OR (created_at = ? AND id < ?)", snapshot.CreatedAt, snapshot.CreatedAt, snapshot.ID)
		if err := query.Order("created_at desc, id desc").Limit(1).Find(&older).Error; err != nil {
			return nil, err
		}
		if len(older) != 0 {
			oldData, valid, err := monitorRepricingCapture(tx, config, account, older[0])
			if err != nil {
				return nil, err
			}
			if valid {
				previous[accountID], previousData[accountID] = older[0], oldData
			}
		}
	}
	currentRows, err := monitorProfitRowsWithRatios(tx, config, slices.Collect(maps.Values(current)), nil, nil, operating, ratios)
	if err != nil {
		return nil, err
	}
	previousRows, err := monitorProfitRowsWithRatios(tx, config, slices.Collect(maps.Values(previous)), nil, nil, operating, ratios)
	if err != nil {
		return nil, err
	}
	var events []model.MonitorRepricingEvent
	for _, group := range slices.Sorted(maps.Keys(config.Repricing)) {
		var trigger model.MonitorSnapshot
		for _, row := range currentRows {
			if row.LocalGroup == group && changed[row.AccountID] {
				snapshot := observed[row.AccountID]
				if trigger.ID == "" || snapshot.CreatedAt > trigger.CreatedAt || snapshot.CreatedAt == trigger.CreatedAt && snapshot.ID > trigger.ID {
					trigger = snapshot
				}
			}
		}
		if trigger.ID == "" {
			continue
		}
		oldRatio, exists := ratios[group]
		if !exists {
			oldRatio = 1
		}
		event := model.MonitorRepricingEvent{
			ID: monitorID("rate_"), DecisionKey: monitorHash(group + "\x00" + trigger.ID), Group: group,
			SnapshotID: trigger.ID, PreviousSnapshotID: previous[trigger.AccountID].ID,
			OldRatio: oldRatio, NewRatio: oldRatio, Threshold: config.Repricing[group],
			IncludeOperating: config.Scenario.IncludeOperatingCosts, CreatedAt: common.GetTimestamp(),
		}
		changes := monitorQuoteChanges(currentRows, group, current, previous, currentData, previousData)
		event = monitorRepricingCandidate(event, currentRows, previousRows, len(changes) > 0, ambiguous)
		// The live pricing warning already shows local configuration gaps.
		if event.Action == "blocked" && slices.Contains(monitorMissingLocalPriceReasons, event.Reason) {
			continue
		}
		if len(changes) > 0 {
			encoded, err := common.Marshal(changes)
			if err != nil {
				return nil, err
			}
			event.QuoteChanges = model.LongText(encoded)
		}
		if event.Action == "raised" || event.Action == "lowered" {
			candidateRatios := maps.Clone(ratios)
			var verified []MonitorProfitRow
			var margin float64
			var floorErr error
			for attempt := range 2 {
				candidateRatios[group] = event.NewRatio
				verified, err = monitorProfitRowsWithRatios(tx, config, slices.Collect(maps.Values(current)), nil, nil, operating, candidateRatios)
				if err != nil {
					return nil, err
				}
				_, margin, _, floorErr = monitorGroupFloor(verified, group, event.Threshold, event.IncludeOperating)
				if floorErr != nil || margin >= event.Threshold || attempt == 1 {
					break
				}
				// Try the next decimal step when rounding leaves a tier below the floor.
				next := nextMonitorRepricingRatio(event.NewRatio)
				if next <= event.NewRatio || next > maxMonitorRepricingRatio || (event.Action == "lowered" && next >= oldRatio) {
					break
				}
				event.NewRatio = next
			}
			if floorErr != nil || margin < event.Threshold {
				event.Action, event.Reason, event.NewRatio, event.AfterMargin = "blocked", "Candidate group ratio did not pass the final per-model margin verification", oldRatio, event.BeforeMargin
			} else {
				event.AfterMargin = &margin
				models := make(map[string]bool)
				for _, row := range verified {
					if row.LocalGroup == group {
						models[row.LocalModel] = true
					}
				}
				event.AffectedModels = slices.Sorted(maps.Keys(models))
			}
		}
		if len(changes) > 0 || event.Action != "unchanged" {
			events = append(events, event)
		}
	}
	return events, nil
}

func monitorRepricingCapture(tx *gorm.DB, config MonitorConfig, account MonitorAccount, snapshot model.MonitorSnapshot) (MonitorData, bool, error) {
	var data MonitorData
	if !snapshot.Confirmed || !snapshot.Complete || !account.Enabled {
		return data, false, nil
	}
	var job model.MonitorJob
	if err := tx.Select("mode", "flow_id", "flow_revision", "status").First(&job, "id = ?", snapshot.JobID).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return data, false, nil
		}
		return data, false, err
	}
	flow := slices.IndexFunc(config.Flows, func(flow MonitorFlow) bool { return flow.ID == account.FlowID })
	site := slices.IndexFunc(config.Sites, func(site MonitorSite) bool { return site.ID == account.SiteID })
	if flow < 0 || site < 0 || job.Mode != "collect" || job.Status != "completed" || job.FlowID != account.FlowID || job.FlowRevision != config.Flows[flow].Revision {
		return data, false, nil
	}
	if err := common.UnmarshalJsonStr(string(snapshot.Data), &data); err != nil {
		return data, false, err
	}
	source := config.Sites[site]
	return data, data.AccountID == account.ExternalID && data.ExecutionOrigin != "" && (data.ExecutionOrigin == source.Origin || data.ExecutionOrigin == source.BackupOrigin), nil
}

func monitorQuoteChanges(rows []MonitorProfitRow, group string, current, previous map[string]model.MonitorSnapshot, currentData, previousData map[string]MonitorData) []monitorRepricingQuoteChange {
	changes := []monitorRepricingQuoteChange{}
	seen := map[[3]string]bool{}
	for _, row := range rows {
		if row.LocalGroup != group || row.AccountID == "" || current[row.AccountID].ID == previous[row.AccountID].ID {
			continue
		}
		key := [3]string{row.AccountID, row.UpstreamGroup, row.UpstreamModel}
		if seen[key] {
			continue
		}
		seen[key] = true
		before := monitorQuoteEvidence(previousData[row.AccountID], row.UpstreamGroup, row.UpstreamModel)
		after := monitorQuoteEvidence(currentData[row.AccountID], row.UpstreamGroup, row.UpstreamModel)
		if monitorHashJSON(before) != monitorHashJSON(after) {
			changes = append(changes, monitorRepricingQuoteChange{Model: row.UpstreamModel, UpstreamGroup: row.UpstreamGroup,
				SnapshotID: current[row.AccountID].ID, PreviousSnapshotID: previous[row.AccountID].ID, Before: before, After: after})
		}
	}
	return changes
}

func monitorQuoteEvidence(data MonitorData, group, name string) *monitorRepricingQuote {
	var evidence monitorRepricingQuote
	for _, quote := range data.Models {
		if quote.Name == name && quote.Group == group {
			// Descriptive changes are not price changes.
			quote.Notes = ""
			evidence.Quote = &quote
			break
		}
	}
	for _, value := range data.Groups {
		if value.Name == group {
			evidence.GroupRatio = value.Ratio
			break
		}
	}
	if evidence.Quote == nil && evidence.GroupRatio == nil {
		return nil
	}
	return &evidence
}

func monitorHashJSON(value any) string {
	encoded, _ := common.Marshal(value)
	return monitorHash(string(encoded))
}

func monitorRepricingCandidate(event model.MonitorRepricingEvent, current, previous []MonitorProfitRow, priceChanged, ambiguous bool) model.MonitorRepricingEvent {
	event.Action, event.Reason = "unchanged", "No price change requires a group ratio update"
	if ambiguous {
		event.Action, event.Reason = "blocked", "Conflicting saved group ratio configurations"
		return event
	}
	for _, row := range current {
		if row.LocalGroup == event.Group && row.specialRatio {
			event.Action, event.Reason = "blocked", "Pricing user group has a special ratio that overrides this group ratio"
			return event
		}
	}
	floor, margin, limiting, err := monitorGroupFloor(current, event.Group, event.Threshold, event.IncludeOperating)
	if err != nil {
		event.Action, event.Reason = "blocked", err.Error()
		event.LimitingModel, event.LimitingTier, event.LimitingChannelID = limiting.model, limiting.tier, limiting.channel
		return event
	}
	event.NewFloor, event.BeforeMargin, event.AfterMargin = &floor, &margin, &margin
	event.LimitingModel, event.LimitingTier, event.LimitingChannelID = limiting.model, limiting.tier, limiting.channel
	oldFloor, _, _, oldErr := monitorGroupFloor(previous, event.Group, event.Threshold, event.IncludeOperating)
	if oldErr == nil {
		event.OldFloor = &oldFloor
	}
	candidate := event.OldRatio
	if margin < event.Threshold {
		candidate = floor
		event.Action, event.Reason = "raised", "Raised to keep every displayed model tier above the configured margin floor"
	} else if priceChanged && oldErr == nil && oldFloor > 0 && floor > 0 && floor < oldFloor*(1-1e-10) {
		candidate = max(floor, event.OldRatio*(floor/oldFloor))
		event.Action, event.Reason = "lowered", "Followed the upstream price decrease while preserving the margin floor"
	} else {
		return event
	}
	if !monitorFinite(candidate) || candidate <= 0 || candidate > maxMonitorRepricingRatio {
		event.Action, event.Reason = "blocked", "Required group ratio is outside the supported range"
		return event
	}
	// Snap to a decimal step before verifying and storing the new ratio.
	candidate = decimal.NewFromFloat(candidate).RoundCeil(monitorRepricingRatioPlaces).InexactFloat64()
	if event.Action == "raised" && candidate <= event.OldRatio {
		candidate = nextMonitorRepricingRatio(event.OldRatio)
	}
	if candidate > maxMonitorRepricingRatio || (event.Action == "raised" && candidate <= event.OldRatio) {
		event.Action, event.Reason = "blocked", "Required group ratio is outside the supported range"
		return event
	}
	if event.Action == "lowered" && candidate >= event.OldRatio {
		event.Action, event.Reason = "unchanged", "No price change requires a group ratio update"
		return event
	}
	event.NewRatio = candidate
	return event
}

func nextMonitorRepricingRatio(ratio float64) float64 {
	return decimal.NewFromFloat(ratio).RoundFloor(monitorRepricingRatioPlaces).
		Add(decimal.New(1, -monitorRepricingRatioPlaces)).InexactFloat64()
}

type monitorLimitingTier struct {
	model, tier string
	channel     int
}

// The list shows tier samples if present, otherwise the base scenario. Every
// returned route in the site group is required, not just the visible filter.
func monitorGroupFloor(rows []MonitorProfitRow, group string, threshold float64, operating bool) (float64, float64, monitorLimitingTier, error) {
	floor, margin := 0.0, math.Inf(1)
	var limiting monitorLimitingTier
	for _, row := range rows {
		if row.LocalGroup != group {
			continue
		}
		samples := row.TierSamples
		if len(samples) == 0 {
			samples = []MonitorProfitTierSample{{
				Revenue: row.Revenue, Cost: row.Cost, Margin: row.Margin, Operating: row.Operating,
				Status: row.Status, Reason: row.Reason, LocalTier: row.LocalTier, UpstreamTier: row.UpstreamTier,
			}}
		}
		for _, sample := range samples {
			tier := strings.Trim(strings.Join([]string{sample.LocalTier, sample.UpstreamTier}, " / "), " /")
			if tier == "" {
				tier = "base"
			}
			location := monitorLimitingTier{row.LocalModel, tier, row.ChannelID}
			if !row.Estimated && sample.Status != "ready" {
				// Only surface known pricing diagnostics, not arbitrary comparison errors.
				if slices.Contains(monitorMissingLocalPriceReasons, sample.Reason) {
					return 0, 0, location, errors.New(sample.Reason)
				}
				switch sample.Reason {
				case "Upstream model price is missing", "Upstream request price is unknown", "A required upstream unit price is unknown":
					return 0, 0, location, errors.New(sample.Reason)
				}
			}
			if row.Estimated || row.SnapshotID == "" {
				return 0, 0, location, errors.New("At least one model in this group has no verifiable procurement price")
			}
			if sample.Status != "ready" {
				return 0, 0, location, errors.New("A displayed model price tier cannot be verified")
			}
			revenue, rate := sample.Revenue, sample.Margin
			if operating {
				if sample.Operating == nil {
					return 0, 0, location, errors.New("Operating margin is unavailable for a displayed model tier")
				}
				revenue, rate = &sample.Operating.NetRevenue, sample.Operating.Margin
			}
			if revenue == nil || sample.Cost == nil || rate == nil || *revenue <= 0 || row.LocalRatio <= 0 {
				return 0, 0, location, errors.New("A displayed model tier has no defined margin")
			}
			required := (*sample.Cost / *revenue) * row.LocalRatio / (1 - threshold)
			if !monitorFinite(required) || required > maxMonitorRepricingRatio {
				return 0, 0, location, errors.New("Required group ratio is outside the supported range")
			}
			if *rate < margin {
				margin, limiting = *rate, location
			}
			floor = max(floor, required)
		}
	}
	if math.IsInf(margin, 1) {
		return 0, 0, limiting, errors.New("No verified models are available in this group")
	}
	return floor, margin, limiting, nil
}

func monitorRepricingHistory() ([]monitorRepricingHistoryRow, error) {
	var events []model.MonitorRepricingEvent
	if err := model.DB.Where("NOT (action = ? AND reason IN ?)", "blocked", monitorMissingLocalPriceReasons).
		Order("created_at desc, id desc").Limit(200).Find(&events).Error; err != nil {
		return nil, err
	}
	rows := make([]monitorRepricingHistoryRow, 0, len(events))
	for _, event := range events {
		row := monitorRepricingHistoryRow{MonitorRepricingEvent: event}
		if event.QuoteChanges != "" {
			if err := common.UnmarshalJsonStr(string(event.QuoteChanges), &row.QuoteChanges); err != nil {
				return nil, err
			}
		}
		rows = append(rows, row)
	}
	return rows, nil
}
