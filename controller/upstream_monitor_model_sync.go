package controller

import (
	"context"
	"time"

	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/service"
)

// This task is independent of the channel page's existing update checks.
type monitorModelSyncHandler struct{}

func (monitorModelSyncHandler) Type() string { return "upstream_monitor_model_sync" }
func (monitorModelSyncHandler) Enabled() bool {
	return model.DB.Where("model_sync_pending = ?", true).Select("id").Limit(1).Find(&[]model.MonitorJob{}).RowsAffected > 0
}
func (monitorModelSyncHandler) Interval() time.Duration { return 15 * time.Second }
func (monitorModelSyncHandler) NewPayload() any         { return nil }
func (monitorModelSyncHandler) Run(ctx context.Context, task *model.SystemTask, runnerID string) {
	err := service.RunMonitorModelSync(ctx, fetchMonitorChannelModels, func(channel *model.Channel, upstream []string) ([]string, []string) {
		return collectPendingUpstreamModelChangesFromModels(channel.GetModels(), upstream, channel.GetOtherSettings().UpstreamModelUpdateIgnoredModels, normalizeChannelModelMapping(channel))
	})
	status := model.SystemTaskStatusSucceeded
	if err != nil {
		status = model.SystemTaskStatusFailed
	}
	finishSystemTaskHandler(task, runnerID, status, nil, err)
}

func fetchMonitorChannelModels(ctx context.Context, channel *model.Channel) ([]string, error) {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	return channelModelListFetch{ctx: ctx, channel: channel, complete: true}.models()
}
