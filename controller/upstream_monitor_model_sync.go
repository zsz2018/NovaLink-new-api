package controller

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
	"unicode"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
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

// Use the same model endpoints and credentials as the channel page, with an
// explicit model array and full pagination required before changing routing.
func fetchMonitorChannelModels(ctx context.Context, channel *model.Channel) ([]string, error) {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	base := strings.TrimRight(channel.GetBaseURL(), "/")
	if channel.Type == constant.ChannelTypeGemini {
		return fetchMonitorGeminiModels(ctx, channel, base+"/v1beta/models")
	}
	headers, err := buildFetchModelsHeaders(channel, channel.Key)
	if err != nil {
		return nil, err
	}
	body, err := readMonitorModelList(ctx, channel, base+"/v1/models", headers)
	if err != nil {
		return nil, err
	}
	return parseMonitorChannelModels(body)
}

func readMonitorModelList(ctx context.Context, channel *model.Channel, endpoint string, headers http.Header) ([]byte, error) {
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, err
	}
	response, err := doFetchModelsRequest(request, channel, headers, true)
	if err != nil {
		return nil, err
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return nil, errors.New("Model list request failed")
	}
	const limit = 8 << 20
	body, err := io.ReadAll(io.LimitReader(response.Body, limit+1))
	if err != nil || len(body) > limit {
		return nil, errors.New("Model list response is incomplete or too large")
	}
	return body, nil
}

func fetchMonitorGeminiModels(ctx context.Context, channel *model.Channel, endpoint string) ([]string, error) {
	headers := http.Header{}
	headers.Set("x-goog-api-key", channel.Key)
	var ids []string
	seen := map[string]bool{}
	requestURL := endpoint
	for range 100 {
		body, err := readMonitorModelList(ctx, channel, requestURL, headers)
		if err != nil {
			return nil, err
		}
		var page struct {
			Models *[]struct {
				Name string `json:"name"`
			} `json:"models"`
			Next  string            `json:"nextPageToken"`
			Error common.RawMessage `json:"error"`
		}
		if err := common.Unmarshal(body, &page); err != nil || page.Models == nil || len(ids)+len(*page.Models) > 20000 || (len(page.Error) > 0 && string(page.Error) != "null") {
			return nil, errors.New("Invalid or incomplete model list response")
		}
		for _, row := range *page.Models {
			name := strings.TrimPrefix(row.Name, "models/")
			if !validMonitorModelID(name) {
				return nil, errors.New("Invalid model list response")
			}
			ids = append(ids, name)
		}
		if page.Next == "" {
			return normalizeModelNames(ids), nil
		}
		if seen[page.Next] || len(page.Next) > 2048 {
			break
		}
		seen[page.Next] = true
		requestURL = endpoint + "?pageToken=" + url.QueryEscape(page.Next)
	}
	return nil, errors.New("Invalid or incomplete model list pagination")
}

func parseMonitorChannelModels(body []byte) ([]string, error) {
	var result struct {
		Data    *[]OpenAIModel    `json:"data"`
		Object  string            `json:"object"`
		Error   common.RawMessage `json:"error"`
		Success *bool             `json:"success"`
		HasMore *bool             `json:"has_more"`
	}
	if err := common.Unmarshal(body, &result); err != nil || result.Data == nil || len(*result.Data) > 20000 || (len(result.Error) > 0 && string(result.Error) != "null") || result.Success != nil && !*result.Success || result.HasMore != nil && *result.HasMore || result.Object != "" && result.Object != "list" {
		return nil, errors.New("Invalid or incomplete model list response")
	}
	ids := make([]string, 0, len(*result.Data))
	for _, row := range *result.Data {
		if !validMonitorModelID(row.ID) {
			return nil, errors.New("Invalid model list response")
		}
		ids = append(ids, row.ID)
	}
	return normalizeModelNames(ids), nil
}

func validMonitorModelID(name string) bool {
	return name != "" && len(name) <= 255 && strings.TrimSpace(name) == name && !strings.Contains(name, ",") && strings.IndexFunc(name, unicode.IsControl) < 0
}
