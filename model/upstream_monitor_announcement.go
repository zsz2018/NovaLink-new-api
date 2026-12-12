package model

import (
	"context"
	"maps"
	"slices"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"gorm.io/gorm"
)

// MonitorAnnouncement is one completed monitor batch as seen by site users.
// Its payload contains only local groups, model names and selling multipliers.
type MonitorAnnouncement struct {
	ID              string    `gorm:"type:varchar(64);primaryKey"`
	CreatedAt       int64     `gorm:"index"`
	Content         LongText  `json:"-"`
	DisplayOverride *LongText `json:"-"`
}

type MonitorModelAvailability struct {
	Group string `json:"group"`
	Model string `json:"model"`
}

type MonitorAvailabilityChanges struct {
	Enabled  []MonitorModelAvailability `json:"enabled,omitempty"`
	Disabled []MonitorModelAvailability `json:"disabled,omitempty"`
}

type MonitorAnnouncedGroup struct {
	Group    string   `json:"group"`
	OldRatio *float64 `json:"old_ratio,omitempty"`
	NewRatio *float64 `json:"new_ratio,omitempty"`
	Repriced []string `json:"repriced,omitempty"`
	Enabled  []string `json:"enabled,omitempty"`
	Disabled []string `json:"disabled,omitempty"`
}

func RecentMonitorAnnouncements(ctx context.Context, limit int) ([]MonitorAnnouncement, error) {
	if DB == nil {
		return nil, nil
	}
	var announcements []MonitorAnnouncement
	err := DB.WithContext(ctx).Order("created_at DESC, id DESC").Limit(limit).Find(&announcements).Error
	return announcements, err
}

// SetMonitorAnnouncementDisplay changes only the published prose. Nil restores
// the original batch rendering without changing its facts or publication time.
func SetMonitorAnnouncementDisplay(ctx context.Context, id string, content *string) error {
	query := DB.WithContext(ctx).Model(&MonitorAnnouncement{}).Where("id = ?", id)
	result := query.UpdateColumn("display_override", content)
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected == 0 {
		// MySQL can report zero affected rows for an unchanged value.
		return query.Select("id").Take(&MonitorAnnouncement{}).Error
	}
	return nil
}

// MonitorAvailableModels reads distinct local model availability, using the
// same enabled ability and channel criteria as the profit comparison.
func MonitorAvailableModels(tx *gorm.DB) (map[MonitorModelAvailability]bool, error) {
	var rows []struct {
		Group string
		Model string
	}
	err := tx.Model(&Ability{}).
		Distinct("abilities."+commonGroupCol+", abilities.model").
		Joins("JOIN channels ON channels.id = abilities.channel_id").
		Where("abilities.enabled = ? AND channels.status = ?", true, common.ChannelStatusEnabled).
		Scan(&rows).Error
	if err != nil {
		return nil, err
	}
	available := make(map[MonitorModelAvailability]bool, len(rows))
	for _, row := range rows {
		if strings.TrimSpace(row.Group) != "" && strings.TrimSpace(row.Model) != "" {
			available[MonitorModelAvailability{Group: row.Group, Model: row.Model}] = true
		}
	}
	return available, nil
}

// AppendMonitorAnnouncement runs while the batch jobs are locked. Publication
// and consumption commit together, so retries cannot duplicate the notice.
func AppendMonitorAnnouncement(tx *gorm.DB, jobs []MonitorJob, events []MonitorRepricingEvent) error {
	groups := make(map[string]*MonitorAnnouncedGroup)
	group := func(name string) *MonitorAnnouncedGroup {
		if groups[name] == nil {
			groups[name] = &MonitorAnnouncedGroup{Group: name}
		}
		return groups[name]
	}
	net := make(map[MonitorModelAvailability]int)
	for _, job := range jobs {
		if job.AvailabilityChanges == "" {
			continue
		}
		var changes MonitorAvailabilityChanges
		if err := common.UnmarshalJsonStr(string(job.AvailabilityChanges), &changes); err != nil {
			return err
		}
		for _, model := range changes.Enabled {
			net[model]++
		}
		for _, model := range changes.Disabled {
			net[model]--
		}
	}
	for model, delta := range net {
		if delta > 0 {
			entry := group(model.Group)
			entry.Enabled = append(entry.Enabled, model.Model)
		} else if delta < 0 {
			entry := group(model.Group)
			entry.Disabled = append(entry.Disabled, model.Model)
		}
	}
	for _, event := range events {
		if (event.Action != "raised" && event.Action != "lowered") || event.OldRatio == event.NewRatio {
			continue
		}
		entry := group(event.Group)
		entry.OldRatio, entry.NewRatio = new(event.OldRatio), new(event.NewRatio)
		entry.Repriced = event.AffectedModels
	}
	if len(groups) == 0 {
		return nil
	}
	payload := make([]MonitorAnnouncedGroup, 0, len(groups))
	for _, name := range slices.Sorted(maps.Keys(groups)) {
		entry := groups[name]
		slices.Sort(entry.Enabled)
		slices.Sort(entry.Disabled)
		payload = append(payload, *entry)
	}
	encoded, err := common.Marshal(payload)
	if err != nil {
		return err
	}
	return tx.Create(&MonitorAnnouncement{ID: jobs[0].ID, CreatedAt: common.GetTimestamp(), Content: LongText(encoded)}).Error
}
