package service

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/i18n"
	"github.com/QuantumNous/new-api/model"
)

// MonitorAnnouncementEntries adapts completed monitor batches to the existing
// console announcement format without including private procurement data.
func MonitorAnnouncementEntries(ctx context.Context, lang string, includeOriginal bool) ([]map[string]any, error) {
	const recentLimit = 100
	stored, err := model.RecentMonitorAnnouncements(ctx, recentLimit)
	if err != nil {
		return nil, err
	}
	entries := make([]map[string]any, 0, len(stored))
	for _, item := range stored {
		var groups []model.MonitorAnnouncedGroup
		if err := common.UnmarshalJsonStr(string(item.Content), &groups); err != nil {
			return nil, err
		}
		var body strings.Builder
		body.WriteString(i18n.Translate(lang, i18n.MsgMonitorAnnouncementTitle))
		category := "default"
		for _, group := range groups {
			fmt.Fprintf(&body, "\n\n**%s**\n\n", i18n.Translate(lang, i18n.MsgMonitorAnnouncementGroup, map[string]any{"Group": monitorAnnouncementName(group.Group)}))
			if group.OldRatio != nil && group.NewRatio != nil {
				if *group.NewRatio > *group.OldRatio {
					category = "warning"
				}
				body.WriteString("- ")
				body.WriteString(i18n.Translate(lang, i18n.MsgMonitorAnnouncementRepriced, map[string]any{
					"Before": formatMonitorAnnouncementRatio(*group.OldRatio),
					"After":  formatMonitorAnnouncementRatio(*group.NewRatio),
					"Models": monitorAnnouncementNames(group.Repriced),
				}))
				body.WriteByte('\n')
			}
			if len(group.Disabled) > 0 {
				category = "warning"
				fmt.Fprintf(&body, "- %s\n", i18n.Translate(lang, i18n.MsgMonitorAnnouncementDisabled, map[string]any{"Models": monitorAnnouncementNames(group.Disabled)}))
			}
			if len(group.Enabled) > 0 {
				fmt.Fprintf(&body, "- %s\n", i18n.Translate(lang, i18n.MsgMonitorAnnouncementEnabled, map[string]any{"Models": monitorAnnouncementNames(group.Enabled)}))
			}
		}
		original := strings.TrimSpace(body.String())
		entry := map[string]any{
			"id":          "monitor:" + item.ID,
			"content":     original,
			"publishDate": time.Unix(item.CreatedAt, 0).UTC().Format(time.RFC3339),
			"type":        category,
		}
		if item.DisplayOverride != nil {
			entry["content"] = string(*item.DisplayOverride)
			if includeOriginal {
				entry["originalContent"] = original
			}
		}
		entries = append(entries, entry)
	}
	return entries, nil
}

func formatMonitorAnnouncementRatio(ratio float64) string {
	return strings.TrimRight(strings.TrimRight(strconv.FormatFloat(ratio, 'f', monitorRepricingRatioPlaces, 64), "0"), ".")
}

func monitorAnnouncementNames(models []string) string {
	var names []string
	for _, name := range models {
		names = append(names, monitorAnnouncementName(name))
	}
	return strings.Join(names, ", ")
}

// Names are plain text inside Markdown. Encode punctuation that could create a
// link, raw HTML, code, or other markup, and flatten line breaks and controls.
func monitorAnnouncementName(name string) string {
	var safe strings.Builder
	for _, r := range name {
		switch {
		case unicode.IsControl(r) || unicode.IsSpace(r):
			safe.WriteByte(' ')
		case strings.ContainsRune("!\"#$%&'()*+,:;<=>?@[\\]^_`{|}~", r):
			fmt.Fprintf(&safe, "&#%d;", r)
		default:
			safe.WriteRune(r)
		}
	}
	return safe.String()
}
