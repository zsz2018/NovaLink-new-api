package service

import (
	"bytes"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/relaykit/dto"
)

const (
	NotifyWeCom    = "wecom"
	NotifyFeishu   = "feishu"
	NotifyTelegram = "telegram"
	NotifyDingTalk = "dingtalk"
	NotifySlack    = "slack"
	NotifyDiscord  = "discord"
	NotifyNtfy     = "ntfy"
	NotifyPushover = "pushover"
)

var (
	ErrNotificationConfig      = errors.New("invalid notification channel configuration")
	ErrNotificationCredentials = errors.New("notification credentials unavailable")
	ErrNotificationTestLimit   = errors.New("notification test rate limit reached")
	ErrNotificationDelivery    = errors.New("notification delivery failed")
	telegramToken              = regexp.MustCompile(`^[0-9]{1,20}:[A-Za-z0-9_-]{16,128}$`)
	ntfyTopic                  = regexp.MustCompile(`^[A-Za-z0-9_-]{1,64}$`)
	providerKey                = regexp.MustCompile(`^[A-Za-z0-9_-]{1,256}$`)
	pushoverKey                = regexp.MustCompile(`^[A-Za-z0-9]{30}$`)
)

type NotificationProviderConfig struct {
	URL    string `json:"url,omitempty"`
	Secret string `json:"secret,omitempty"`
	Token  string `json:"token,omitempty"`
	Target string `json:"target,omitempty"`
}

func IsNativeNotificationProvider(kind string) bool {
	switch kind {
	case NotifyWeCom, NotifyFeishu, NotifyTelegram, NotifyDingTalk, NotifySlack, NotifyDiscord, NotifyNtfy, NotifyPushover:
		return true
	}
	return false
}

func (config NotificationProviderConfig) validate(kind string) (*url.URL, error) {
	if len(config.URL) > 2048 || len(config.Secret) > 256 || len(config.Token) > 512 || len(config.Target) > 128 || strings.ContainsAny(config.Token, "\r\n\t ") {
		return nil, ErrNotificationConfig
	}
	switch kind {
	case NotifyTelegram:
		chat, err := strconv.ParseInt(config.Target, 10, 64)
		if err != nil || chat == 0 || strconv.FormatInt(chat, 10) != config.Target || !telegramToken.MatchString(config.Token) || config.URL != "" || config.Secret != "" {
			return nil, ErrNotificationConfig
		}
		return &url.URL{Scheme: "https", Host: "api.telegram.org", Path: "/bot" + config.Token + "/sendMessage"}, nil
	case NotifyPushover:
		if !pushoverKey.MatchString(config.Token) || !pushoverKey.MatchString(config.Target) || config.URL != "" || config.Secret != "" {
			return nil, ErrNotificationConfig
		}
		return &url.URL{Scheme: "https", Host: "api.pushover.net", Path: "/1/messages.json"}, nil
	case NotifyNtfy:
		if !ntfyTopic.MatchString(config.Target) || config.Secret != "" {
			return nil, ErrNotificationConfig
		}
		if config.URL == "" {
			config.URL = "https://ntfy.sh"
		}
	default:
		if config.Token != "" || config.Target != "" || (config.Secret != "" && kind != NotifyFeishu && kind != NotifyDingTalk) {
			return nil, ErrNotificationConfig
		}
	}
	u, err := url.Parse(config.URL)
	if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil || u.Fragment != "" || u.RawPath != "" || (u.Port() != "" && u.Port() != "443") {
		return nil, ErrNotificationConfig
	}
	host := strings.ToLower(u.Hostname())
	query, err := url.ParseQuery(u.RawQuery)
	if err != nil {
		return nil, ErrNotificationConfig
	}
	parts := strings.Split(strings.TrimPrefix(u.Path, "/"), "/")
	valid := false
	switch kind {
	case NotifyWeCom:
		valid = host == "qyapi.weixin.qq.com" && u.Path == "/cgi-bin/webhook/send" && len(query) == 1 && len(query["key"]) == 1 && providerKey.MatchString(query.Get("key"))
	case NotifyFeishu:
		valid = (host == "open.feishu.cn" || host == "open.larksuite.com") && len(query) == 0 && len(parts) == 5 && strings.HasPrefix(u.Path, "/open-apis/bot/v2/hook/") && providerKey.MatchString(parts[4])
	case NotifyDingTalk:
		valid = host == "oapi.dingtalk.com" && u.Path == "/robot/send" && len(query) == 1 && len(query["access_token"]) == 1 && providerKey.MatchString(query.Get("access_token"))
	case NotifySlack:
		valid = (host == "hooks.slack.com" || host == "hooks.slack-gov.com") && len(query) == 0 && len(parts) == 4 && parts[0] == "services" && providerKey.MatchString(parts[1]) && providerKey.MatchString(parts[2]) && providerKey.MatchString(parts[3])
	case NotifyDiscord:
		valid = (host == "discord.com" || host == "discordapp.com") && len(query) == 0 && len(parts) == 4 && parts[0] == "api" && parts[1] == "webhooks" && providerKey.MatchString(parts[2]) && providerKey.MatchString(parts[3])
	case NotifyNtfy:
		valid = len(query) == 0 && (u.Path == "" || u.Path == "/") && host != "localhost" && strings.Contains(host, ".") && net.ParseIP(host) == nil
	}
	if !valid {
		return nil, ErrNotificationConfig
	}
	u.ForceQuery = false
	return u, nil
}

// The deployment key must survive restarts and be shared by all nodes.
func notificationProviderAEAD() (cipher.AEAD, error) {
	secret := os.Getenv("NOTIFICATION_CREDENTIAL_KEY")
	if secret == "" {
		if os.Getenv("CRYPTO_SECRET") == "" && os.Getenv("SESSION_SECRET") == "" {
			return nil, ErrNotificationCredentials
		}
		secret = common.CryptoSecret
	}
	key := sha256.Sum256([]byte("notification-provider-v1\x00" + secret))
	block, err := aes.NewCipher(key[:])
	if err != nil {
		return nil, ErrNotificationCredentials
	}
	return cipher.NewGCMWithRandomNonce(block)
}

func SealNotificationProvider(userID int, kind string, config NotificationProviderConfig) (string, error) {
	if _, err := config.validate(kind); err != nil {
		return "", err
	}
	aead, err := notificationProviderAEAD()
	if err != nil {
		return "", err
	}
	data, err := common.Marshal(config)
	if err != nil {
		return "", ErrNotificationConfig
	}
	return base64.RawURLEncoding.EncodeToString(aead.Seal(nil, nil, data, []byte(fmt.Sprintf("%d:%s", userID, kind)))), nil
}

func openNotificationProvider(userID int, settings dto.UserSetting) (NotificationProviderConfig, error) {
	var config NotificationProviderConfig
	aead, err := notificationProviderAEAD()
	if err != nil {
		return config, err
	}
	sealed, err := base64.RawURLEncoding.DecodeString(settings.NotificationProviderCiphertext)
	if err != nil {
		return config, ErrNotificationCredentials
	}
	data, err := aead.Open(nil, nil, sealed, []byte(fmt.Sprintf("%d:%s", userID, settings.NotifyType)))
	if err != nil || common.Unmarshal(data, &config) != nil {
		return config, ErrNotificationCredentials
	}
	return config, nil
}

// Fixed vendor hosts may use a deployment's outbound proxy. User-selected ntfy
// hosts resolve and dial only public addresses, independently of relay options.
var fixedNotificationClient = &http.Client{
	Transport:     &http.Transport{Proxy: http.ProxyFromEnvironment, MaxIdleConns: 32, IdleConnTimeout: 60 * time.Second},
	Timeout:       10 * time.Second,
	CheckRedirect: rejectNotificationRedirect,
}

var ntfyNotificationClient = &http.Client{
	Transport: &http.Transport{DialContext: (&protectedFetchDialer{
		resolver:    net.DefaultResolver,
		dialContext: (&net.Dialer{Timeout: 5 * time.Second}).DialContext,
		getProtection: func() (*common.SSRFProtection, bool, error) {
			return &common.SSRFProtection{ApplyIPFilterForDomain: true, AllowedPorts: []int{443}}, true, nil
		},
	}).DialContext, MaxIdleConns: 32, IdleConnTimeout: 60 * time.Second},
	Timeout:       10 * time.Second,
	CheckRedirect: rejectNotificationRedirect,
}

func rejectNotificationRedirect(*http.Request, []*http.Request) error {
	return http.ErrUseLastResponse
}

func providerNotificationRequest(ctx context.Context, kind string, config NotificationProviderConfig, title, text string, now time.Time) (*http.Request, error) {
	u, err := config.validate(kind)
	if err != nil {
		return nil, err
	}
	text = strings.TrimSpace(text)
	message := title
	if text != "" && text != title {
		message += "\n" + text
	}
	if kind == NotifyPushover {
		form := url.Values{
			"token": {config.Token}, "user": {config.Target},
			"title": {truncateNotification(title, 250)}, "message": {truncateNotification(message, 1024)},
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, u.String(), strings.NewReader(form.Encode()))
		if err != nil {
			return nil, ErrNotificationConfig
		}
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		return req, nil
	}
	var payload any
	switch kind {
	case NotifyWeCom, NotifyDingTalk:
		payload = map[string]any{"msgtype": "text", "text": map[string]string{"content": truncateNotification(message, 2000)}}
		if kind == NotifyDingTalk && config.Secret != "" {
			timestamp := strconv.FormatInt(now.UnixMilli(), 10)
			mac := hmac.New(sha256.New, []byte(config.Secret))
			mac.Write([]byte(timestamp + "\n" + config.Secret))
			query := u.Query()
			query.Set("timestamp", timestamp)
			query.Set("sign", base64.StdEncoding.EncodeToString(mac.Sum(nil)))
			u.RawQuery = query.Encode()
		}
	case NotifyFeishu:
		body := map[string]any{"msg_type": "text", "content": map[string]string{"text": truncateNotification(message, 4000)}}
		if config.Secret != "" {
			timestamp := strconv.FormatInt(now.Unix(), 10)
			mac := hmac.New(sha256.New, []byte(timestamp+"\n"+config.Secret))
			body["timestamp"], body["sign"] = timestamp, base64.StdEncoding.EncodeToString(mac.Sum(nil))
		}
		payload = body
	case NotifyTelegram:
		payload = map[string]any{"chat_id": config.Target, "text": truncateNotification(message, 4000), "link_preview_options": map[string]bool{"is_disabled": true}}
	case NotifySlack:
		payload = map[string]any{"text": truncateNotification(message, 4000), "mrkdwn": false, "unfurl_links": false, "unfurl_media": false}
	case NotifyDiscord:
		u.RawQuery = "wait=true"
		payload = map[string]any{"content": truncateNotification(message, 2000), "allowed_mentions": map[string]any{"parse": []string{}}, "flags": 4}
	case NotifyNtfy:
		payload = map[string]string{"topic": config.Target, "title": truncateNotification(title, 250), "message": truncateNotification(message, 4000)}
	}
	body, err := common.Marshal(payload)
	if err != nil {
		return nil, ErrNotificationDelivery
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, u.String(), bytes.NewReader(body))
	if err != nil {
		return nil, ErrNotificationConfig
	}
	req.Header.Set("Content-Type", "application/json")
	if kind == NotifyNtfy && config.Token != "" {
		req.Header.Set("Authorization", "Bearer "+config.Token)
	}
	return req, nil
}

// Truncate by bytes without splitting UTF-8 sequences. This also fits APIs that
// impose the same (or a higher) limit in characters instead of bytes.
func truncateNotification(text string, maxBytes int) string {
	if len(text) <= maxBytes {
		return text
	}
	end := maxBytes - 3
	for !utf8.RuneStart(text[end]) {
		end--
	}
	return text[:end] + "..."
}

func sendProviderNotification(ctx context.Context, userID int, settings dto.UserSetting, data dto.Notify) error {
	config, err := openNotificationProvider(userID, settings)
	if err != nil {
		return err
	}
	text := data.Content
	for _, value := range data.Values {
		text = strings.Replace(text, dto.ContentValueParam, fmt.Sprint(value), 1)
	}
	req, err := providerNotificationRequest(ctx, settings.NotifyType, config, data.Title, text, time.Now())
	if err != nil {
		return err
	}
	client := fixedNotificationClient
	if settings.NotifyType == NotifyNtfy {
		client = ntfyNotificationClient
	}
	resp, err := client.Do(req)
	if err != nil {
		return ErrNotificationDelivery // The underlying error may include a credential-bearing URL.
	}
	defer resp.Body.Close()
	return notificationProviderReceipt(settings.NotifyType, resp)
}

func notificationProviderReceipt(kind string, resp *http.Response) error {
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("%w: HTTP %d", ErrNotificationDelivery, resp.StatusCode)
	}
	const maxReceiptSize = 64 << 10
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxReceiptSize+1))
	if err != nil || len(body) > maxReceiptSize {
		return ErrNotificationDelivery
	}
	if kind == NotifySlack {
		if strings.TrimSpace(string(body)) == "ok" {
			return nil
		}
		return ErrNotificationDelivery
	}
	var result struct {
		ErrCode    *int   `json:"errcode"`
		Code       *int   `json:"code"`
		StatusCode *int   `json:"StatusCode"`
		OK         bool   `json:"ok"`
		Status     int    `json:"status"`
		ID         string `json:"id"`
		Event      string `json:"event"`
	}
	if common.Unmarshal(body, &result) != nil {
		return ErrNotificationDelivery
	}
	success := false
	switch kind {
	case NotifyWeCom, NotifyDingTalk:
		success = result.ErrCode != nil && *result.ErrCode == 0
	case NotifyFeishu:
		codes := []*int{result.Code, result.StatusCode}
		success = (result.Code != nil || result.StatusCode != nil) && !slices.ContainsFunc(codes, func(code *int) bool { return code != nil && *code != 0 })
	case NotifyTelegram:
		success = result.OK
	case NotifyDiscord:
		success = result.ID != ""
	case NotifyNtfy:
		success = result.ID != "" && result.Event == "message"
	case NotifyPushover:
		success = result.Status == 1
	}
	if !success {
		return ErrNotificationDelivery
	}
	return nil
}
