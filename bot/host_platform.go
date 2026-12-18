package bot

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	plugingo "github.com/urApps-app/urmail/sdk/plugin-go"
)

// HostHTTPRequest represents an outbound HTTP request executed by the plugin host.
type HostHTTPRequest struct {
	Method    string            `json:"method"`
	URL       string            `json:"url"`
	Headers   map[string]string `json:"headers,omitempty"`
	BodyB64   string            `json:"body_b64,omitempty"`
	TimeoutMS int               `json:"timeout_ms,omitempty"`
}

// HostHTTPResponse represents an outbound HTTP response returned by the plugin host.
type HostHTTPResponse struct {
	Status  int               `json:"status"`
	Headers map[string]string `json:"headers,omitempty"`
	BodyB64 string            `json:"body_b64,omitempty"`
	Error   string            `json:"error,omitempty"`
}

// HostAPICallRequest represents a call to /api/plugin/v1/* on urmail-gateway.
type HostAPICallRequest struct {
	Method  string            `json:"method"`
	Path    string            `json:"path"`
	Headers map[string]string `json:"headers,omitempty"`
	BodyB64 string            `json:"body_b64,omitempty"`
}

// HostAPICallResponse represents the response from /api/plugin/v1/*.
type HostAPICallResponse struct {
	Status  int               `json:"status"`
	Headers map[string]string `json:"headers,omitempty"`
	BodyB64 string            `json:"body_b64,omitempty"`
	Error   string            `json:"error,omitempty"`
}

// HostPlatform abstracts the WASM host functions (sdk/plugin-go) so that all
// plugin logic can be unit-tested natively without wasip1.
type HostPlatform interface {
	HostAPICall(ctx context.Context, req HostAPICallRequest) (HostAPICallResponse, error)
	DoHTTPRequest(ctx context.Context, req HostHTTPRequest) (HostHTTPResponse, error)
	KVGet(ctx context.Context, key string) ([]byte, bool, error)
	KVPut(ctx context.Context, key string, val []byte, ttlSeconds int64) error
	KVCompareAndPut(ctx context.Context, key string, val []byte, expected string) (bool, error)
	KVClaim(ctx context.Context, key string, ttlSeconds int64) (bool, error)
	KVDelete(ctx context.Context, key string) error
	KVList(ctx context.Context, prefix string, limit int) ([]string, error)
	Log(level, msg string, fields map[string]any)
	NowUnix() int64
	RandomBytes(n int) []byte
}

// PluginConfigData mirrors the unified config_schema in manifest.json.
type PluginConfigData struct {
	BotToken              string             `json:"bot_token"`
	BotUsername           string             `json:"bot_username,omitempty"`
	Mode                  string             `json:"mode,omitempty"`
	WebhookURL            string             `json:"webhook_url,omitempty"`
	APIBaseURL            string             `json:"api_base_url,omitempty"`
	MiniAppURL            string             `json:"mini_app_url,omitempty"`
	OpsUserIDs            []int64            `json:"ops_user_ids"`
	OpsChatIDs            []int64            `json:"ops_chat_ids,omitempty"`
	AdminChatIDs          []int64            `json:"admin_chat_ids,omitempty"`
	ContentPolicy         ContentPolicy      `json:"content_policy,omitempty"`
	DefaultFilters        NotificationFilter `json:"default_filters,omitempty"`
	NotifyAnomalousLogins *bool              `json:"notify_anomalous_logins,omitempty"`
	NotifyAlerts          *bool              `json:"notify_alerts,omitempty"`
	NotifyTenantAlerts    *bool              `json:"notify_tenant_alerts,omitempty"`
}

func (c PluginConfigData) EffectiveNotifyAnomalousLogins() bool {
	if c.NotifyAnomalousLogins == nil {
		return true
	}
	return *c.NotifyAnomalousLogins
}

func (c PluginConfigData) EffectiveNotifyAlerts() bool {
	if c.NotifyAlerts != nil {
		return *c.NotifyAlerts
	}
	if c.NotifyTenantAlerts != nil {
		return *c.NotifyTenantAlerts
	}
	return true
}

// Legacy (plugin <= 3.0.x) public paths. Plugin 3.1.0 moved every public route
// into the host's "/_plugin/<id>" namespace with plugin-relative paths.
var (
	legacyMiniAppPaths = map[string]bool{"/tg-app": true}
	legacyWebhookPaths = map[string]bool{
		"/hooks/telegram/webhook": true,
		"/telegram/webhook":       true,
	}
)

// normalizeMiniAppURL rewrites a legacy ".../tg-app" Mini App URL to
// ".../_plugin/telegram-bot/app" (query and fragment are preserved).
func normalizeMiniAppURL(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" {
		return raw
	}
	if legacyMiniAppPaths[strings.TrimRight(u.Path, "/")] {
		u.Path = DefaultBasePath + routeApp
		u.RawPath = ""
		return u.String()
	}
	return raw
}

// normalizeWebhookURL maps legacy webhook paths to the namespaced route and
// appends the webhook secret as the final path segment. The host drops the
// X-Telegram-Bot-Api-Secret-Token header, so the secret travels in the URL.
// URLs with a custom path (self-managed reverse proxy) are returned unchanged.
func normalizeWebhookURL(raw, secret string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" {
		return raw
	}
	p := strings.TrimRight(u.Path, "/")
	if legacyWebhookPaths[p] {
		p = DefaultBasePath + routeWebhook
	}
	if secret != "" && strings.HasSuffix(p, DefaultBasePath+routeWebhook) {
		p += "/" + secret
	} else if p == strings.TrimRight(u.Path, "/") {
		return raw
	}
	u.Path = p
	u.RawPath = ""
	return u.String()
}

// redactWebhookURL hides the secret path segment for display/logging.
func redactWebhookURL(raw, secret string) string {
	if secret == "" {
		return raw
	}
	return strings.ReplaceAll(raw, "/"+secret, "")
}

// DeriveWebhookSecret deterministically derives a Telegram webhook secret_token
// from the configured bot_token when no explicit secret is provided.
func DeriveWebhookSecret(botToken string) string {
	tok := strings.TrimSpace(botToken)
	if tok == "" {
		return ""
	}
	sum := sha256.Sum256([]byte("urmail-tg-webhook-v2:" + tok))
	return hex.EncodeToString(sum[:16])
}

func (c PluginConfigData) ToRuntimeConfig() RuntimeConfig {
	mode := normalizeMode(c.Mode)
	baseURL := strings.TrimRight(strings.TrimSpace(c.APIBaseURL), "/")
	if baseURL == "" {
		baseURL = "https://api.telegram.org"
	}
	miniApp := normalizeMiniAppURL(c.MiniAppURL)
	if miniApp == "" && strings.TrimSpace(c.WebhookURL) != "" {
		if u, err := url.Parse(strings.TrimSpace(c.WebhookURL)); err == nil && u.Scheme != "" && u.Host != "" {
			miniApp = u.Scheme + "://" + u.Host + DefaultBasePath + routeApp
		}
	}
	webhookSecret := DeriveWebhookSecret(c.BotToken)
	return RuntimeConfig{
		Configured:    strings.TrimSpace(c.BotToken) != "",
		BotToken:      strings.TrimSpace(c.BotToken),
		BotUsername:   strings.TrimSpace(c.BotUsername),
		Mode:          mode,
		WebhookURL:    normalizeWebhookURL(c.WebhookURL, webhookSecret),
		WebhookSecret: webhookSecret,
		APIBaseURL:    baseURL,
		MiniAppURL:    miniApp,
		OpsChatIDs:    c.opsRecipients(),
	}
}

// HostSelfConfigResponse mirrors /api/plugin/v1/self/config.
type HostSelfConfigResponse struct {
	PluginID       string          `json:"plugin_id"`
	Enabled        bool            `json:"enabled"`
	ApprovedScopes []string        `json:"approved_scopes,omitempty"`
	ApprovedHosts  []string        `json:"approved_hosts,omitempty"`
	ContentPolicy  string          `json:"content_policy"`
	Config         json.RawMessage `json:"config"`
}

// HostAccountLink mirrors PluginAccountLink from /api/plugin/v1/links.
type HostAccountLink struct {
	ID                int64          `json:"id"`
	PluginID          string         `json:"plugin_id"`
	MailboxID         int64          `json:"mailbox_id"`
	Email             string         `json:"email,omitempty"`
	ExternalSubject   string         `json:"external_subject"`
	ExternalChatID    string         `json:"external_chat_id,omitempty"`
	DelegatedScopes   []string       `json:"delegated_scopes"`
	ContentPolicy     string         `json:"content_policy,omitempty"`
	IsActiveSelection bool           `json:"is_active_selection"`
	Preferences       map[string]any `json:"preferences,omitempty"`
	CreatedAt         time.Time      `json:"created_at"`
	RevokedAt         *time.Time     `json:"revoked_at,omitempty"`
	ExpiresAt         *time.Time     `json:"expires_at,omitempty"`
}

// HostMailFolder mirrors PluginMailFolder from /api/plugin/v1/mailboxes/:id/folders.
type HostMailFolder struct {
	Name        string   `json:"name"`
	Delimiter   string   `json:"delimiter,omitempty"`
	Flags       []string `json:"flags,omitempty"`
	UnreadCount int      `json:"unread_count"`
	TotalCount  int      `json:"total_count"`
	Unread      int      `json:"unread"`
	Unseen      int      `json:"unseen"`
	Total       int      `json:"total"`
	Messages    int      `json:"messages"`
}

// HostMailListResponse mirrors PluginMailListResult from /api/plugin/v1/mailboxes/:id/messages.
type HostMailListResponse struct {
	MailboxID      int64             `json:"mailbox_id,omitempty"`
	MailboxAddress string            `json:"mailbox_address,omitempty"`
	Folder         string            `json:"folder,omitempty"`
	Total          int               `json:"total"`
	HasMore        bool              `json:"has_more"`
	Messages       []HostMailSummary `json:"messages"`
}

// HostMailAddress mirrors PluginMailAddress.
type HostMailAddress struct {
	Name  string `json:"name,omitempty"`
	Email string `json:"email"`
}

// HostMailSummary mirrors PluginMailMessageSummary.
type HostMailSummary struct {
	MailboxID      int64      `json:"mailbox_id,omitempty"`
	MailboxAddress string     `json:"mailbox_address,omitempty"`
	UID            int64      `json:"uid"`
	UIDValidity    uint32     `json:"uid_validity,omitempty"`
	Folder         string     `json:"folder"`
	From           string     `json:"from"`
	To             []string   `json:"to,omitempty"`
	Subject        string     `json:"subject"`
	Snippet        string     `json:"snippet,omitempty"`
	Seen           bool       `json:"seen"`
	Unread         bool       `json:"unread"`
	Flagged        bool       `json:"flagged"`
	HasAttachments bool       `json:"has_attachments"`
	ReceivedAt     time.Time  `json:"received_at"`
	Date           *time.Time `json:"date,omitempty"`
}

// HostMailDetail mirrors PluginMailMessageDetail.
type HostMailDetail struct {
	HostMailSummary
	TenantID           int64                `json:"tenant_id,omitempty"`
	FromAddresses      []HostMailAddress    `json:"from_addresses,omitempty"`
	ToAddresses        []HostMailAddress    `json:"to_addresses,omitempty"`
	CcAddresses        []HostMailAddress    `json:"cc_addresses,omitempty"`
	ReplyToAddresses   []HostMailAddress    `json:"reply_to_addresses,omitempty"`
	MessageID          string               `json:"message_id,omitempty"`
	TextBody           string               `json:"text_body,omitempty"`
	HTMLBody           string               `json:"html_body,omitempty"`
	SanitizedHTML      string               `json:"sanitized_html,omitempty"`
	HasRemoteImages    bool                 `json:"has_remote_images,omitempty"`
	RemoteImagesLoaded bool                 `json:"remote_images_loaded,omitempty"`
	Attachments        []HostAttachmentMeta `json:"attachments,omitempty"`
}

// HostAttachmentData mirrors PluginAttachmentData.
type HostAttachmentData struct {
	Filename    string `json:"filename"`
	ContentType string `json:"content_type"`
	DataB64     string `json:"data_b64"`
}

// HostAttachmentMeta mirrors PluginAttachmentMeta.
type HostAttachmentMeta struct {
	PartID      string `json:"part_id"`
	Filename    string `json:"filename"`
	ContentType string `json:"content_type"`
	SizeBytes   int64  `json:"size_bytes"`
}

// HostAttachmentLink mirrors PluginAttachmentLink.
type HostAttachmentLink struct {
	PartID    string    `json:"part_id"`
	Filename  string    `json:"filename"`
	URL       string    `json:"url"`
	ExpiresAt time.Time `json:"expires_at"`
}

// TelegramBotInfo is returned by Telegram getMe.
type TelegramBotInfo struct {
	ID        int64  `json:"id"`
	IsBot     bool   `json:"is_bot"`
	FirstName string `json:"first_name"`
	Username  string `json:"username"`
}

// WASMTelegramClient implements TelegramClient using HostPlatform.DoHTTPRequest.
type WASMTelegramClient struct {
	mu       sync.RWMutex
	baseURL  string
	platform HostPlatform
}

// NewWASMTelegramClient creates a Telegram Bot API client backed by HostPlatform.
func NewWASMTelegramClient(baseURL string, platform HostPlatform) *WASMTelegramClient {
	b := strings.TrimRight(strings.TrimSpace(baseURL), "/")
	if b == "" {
		b = "https://api.telegram.org"
	}
	return &WASMTelegramClient{
		baseURL:  b,
		platform: platform,
	}
}

func (c *WASMTelegramClient) SetBaseURL(baseURL string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	b := strings.TrimRight(strings.TrimSpace(baseURL), "/")
	if b == "" {
		b = "https://api.telegram.org"
	}
	c.baseURL = b
}

func (c *WASMTelegramClient) currentBaseURL() string {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.baseURL
}

func (c *WASMTelegramClient) SendMessage(ctx context.Context, botToken string, req SendMessageRequest) error {
	payload := map[string]any{
		"chat_id":                  req.ChatID,
		"text":                     req.Text,
		"disable_web_page_preview": req.DisableLink,
	}
	if strings.TrimSpace(req.ParseMode) != "" {
		payload["parse_mode"] = strings.TrimSpace(req.ParseMode)
	}
	if len(req.Buttons) > 0 {
		payload["reply_markup"] = map[string]any{
			"inline_keyboard": req.Buttons,
		}
	}
	return c.postJSON(ctx, botToken, "sendMessage", payload, nil)
}

func (c *WASMTelegramClient) EditMessageText(ctx context.Context, botToken string, req EditMessageRequest) error {
	payload := map[string]any{
		"chat_id":                  req.ChatID,
		"message_id":               req.MessageID,
		"text":                     req.Text,
		"disable_web_page_preview": req.DisableLink,
	}
	if strings.TrimSpace(req.ParseMode) != "" {
		payload["parse_mode"] = strings.TrimSpace(req.ParseMode)
	}
	if req.Buttons != nil {
		payload["reply_markup"] = map[string]any{
			"inline_keyboard": req.Buttons,
		}
	} else {
		payload["reply_markup"] = map[string]any{
			"inline_keyboard": [][]InlineButton{},
		}
	}
	return c.postJSON(ctx, botToken, "editMessageText", payload, nil)
}

func (c *WASMTelegramClient) DeleteMessage(ctx context.Context, botToken string, chatID, messageID int64) error {
	return c.postJSON(ctx, botToken, "deleteMessage", map[string]any{
		"chat_id":    chatID,
		"message_id": messageID,
	}, nil)
}

func (c *WASMTelegramClient) SetMyCommands(ctx context.Context, botToken, languageCode string, commands []BotCommand) error {
	payload := map[string]any{"commands": commands}
	if strings.TrimSpace(languageCode) != "" {
		payload["language_code"] = strings.TrimSpace(languageCode)
	}
	return c.postJSON(ctx, botToken, "setMyCommands", payload, nil)
}

func (c *WASMTelegramClient) SetChatCommands(ctx context.Context, botToken string, chatID int64, languageCode string, commands []BotCommand) error {
	payload := map[string]any{
		"commands": commands,
		"scope": map[string]any{
			"type":    "chat",
			"chat_id": chatID,
		},
	}
	if strings.TrimSpace(languageCode) != "" {
		payload["language_code"] = strings.TrimSpace(languageCode)
	}
	return c.postJSON(ctx, botToken, "setMyCommands", payload, nil)
}

func (c *WASMTelegramClient) SetChatMenuButton(ctx context.Context, botToken, text, webAppURL string) error {
	trimmedURL := strings.TrimSpace(webAppURL)
	if trimmedURL == "" {
		return c.postJSON(ctx, botToken, "setChatMenuButton", map[string]any{
			"menu_button": map[string]any{"type": "commands"},
		}, nil)
	}
	return c.postJSON(ctx, botToken, "setChatMenuButton", map[string]any{
		"menu_button": map[string]any{
			"type":    "web_app",
			"text":    fallbackStr(text, "urMail"),
			"web_app": map[string]string{"url": trimmedURL},
		},
	}, nil)
}

func (c *WASMTelegramClient) AnswerCallbackQuery(ctx context.Context, botToken, callbackID, text string) error {
	return c.postJSON(ctx, botToken, "answerCallbackQuery", map[string]any{
		"callback_query_id": callbackID,
		"text":              text,
	}, nil)
}

func (c *WASMTelegramClient) GetUpdates(ctx context.Context, botToken string, offset int64, timeoutSec int) ([]TelegramUpdate, error) {
	q := url.Values{}
	if offset > 0 {
		q.Set("offset", strconv.FormatInt(offset, 10))
	}
	if timeoutSec > 0 {
		q.Set("timeout", strconv.Itoa(timeoutSec))
	}
	endpoint := fmt.Sprintf("%s/bot%s/getUpdates?%s", c.currentBaseURL(), botToken, q.Encode())
	timeoutMS := (timeoutSec + 5) * 1000
	if timeoutMS < 10000 {
		timeoutMS = 10000
	}
	resp, err := c.platform.DoHTTPRequest(ctx, HostHTTPRequest{
		Method:    "GET",
		URL:       endpoint,
		TimeoutMS: timeoutMS,
	})
	if err != nil {
		return nil, err
	}
	if resp.Error != "" {
		return nil, errors.New(resp.Error)
	}
	rawBody, err := base64.StdEncoding.DecodeString(resp.BodyB64)
	if err != nil {
		return nil, err
	}
	if resp.Status >= 300 {
		return nil, fmt.Errorf("telegram api getUpdates: status %d: %s", resp.Status, strings.TrimSpace(string(rawBody)))
	}
	var out struct {
		OK     bool             `json:"ok"`
		Result []TelegramUpdate `json:"result"`
	}
	if err := json.Unmarshal(rawBody, &out); err != nil {
		return nil, err
	}
	return out.Result, nil
}

// GetMe calls Telegram getMe to verify the bot token and fetch its username.
func (c *WASMTelegramClient) GetMe(ctx context.Context, botToken string) (TelegramBotInfo, error) {
	var out TelegramBotInfo
	err := c.postJSON(ctx, botToken, "getMe", map[string]any{}, &out)
	return out, err
}

// SetWebhook registers the webhook URL and secret_token with Telegram.
func (c *WASMTelegramClient) SetWebhook(ctx context.Context, botToken, webhookURL, secretToken string) error {
	payload := map[string]any{
		"url":             webhookURL,
		"allowed_updates": []string{"message", "callback_query"},
	}
	if strings.TrimSpace(secretToken) != "" {
		payload["secret_token"] = strings.TrimSpace(secretToken)
	}
	return c.postJSON(ctx, botToken, "setWebhook", payload, nil)
}

// DeleteWebhook removes any active webhook (used when switching to polling mode).
func (c *WASMTelegramClient) DeleteWebhook(ctx context.Context, botToken string) error {
	return c.postJSON(ctx, botToken, "deleteWebhook", map[string]any{"drop_pending_updates": false}, nil)
}

func (c *WASMTelegramClient) postJSON(ctx context.Context, botToken, method string, payload, out any) error {
	raw, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	endpoint := fmt.Sprintf("%s/bot%s/%s", c.currentBaseURL(), botToken, method)
	resp, err := c.platform.DoHTTPRequest(ctx, HostHTTPRequest{
		Method: "POST",
		URL:    endpoint,
		Headers: map[string]string{
			"Content-Type": "application/json",
			"Accept":       "application/json",
		},
		BodyB64:   base64.StdEncoding.EncodeToString(raw),
		TimeoutMS: 15000,
	})
	if err != nil {
		return err
	}
	if resp.Error != "" {
		return errors.New(resp.Error)
	}
	rawBody, err := base64.StdEncoding.DecodeString(resp.BodyB64)
	if err != nil {
		return err
	}
	if resp.Status >= 300 {
		return fmt.Errorf("telegram api %s: status %d: %s", method, resp.Status, strings.TrimSpace(string(rawBody)))
	}
	var envelope struct {
		OK          bool            `json:"ok"`
		Description string          `json:"description,omitempty"`
		Result      json.RawMessage `json:"result,omitempty"`
	}
	if err := json.Unmarshal(rawBody, &envelope); err != nil {
		return err
	}
	if !envelope.OK {
		return fmt.Errorf("telegram api %s: %s", method, envelope.Description)
	}
	if out != nil && len(envelope.Result) > 0 {
		return json.Unmarshal(envelope.Result, out)
	}
	return nil
}

// HostAPIBackend implements BackendClient and Mini App backend calls via /api/plugin/v1/* and Host KV.
type HostAPIBackend struct {
	platform HostPlatform
}

// NewHostAPIBackend creates a HostAPIBackend.
func NewHostAPIBackend(platform HostPlatform) *HostAPIBackend {
	return &HostAPIBackend{platform: platform}
}

const (
	kvConfigKey         = "secret:__config__"
	legacyKVConfigKey   = "__config__"
	kvPollOffsetKey     = "poll_offset"
	kvMiniAppSecretKey  = "secret:__miniapp_secret__"
	legacyMiniAppSecKey = "__miniapp_secret__"
)

func (b *HostAPIBackend) doAPI(ctx context.Context, method, path string, reqBody, respBody any) (int, error) {
	var bodyB64 string
	headers := map[string]string{"Accept": "application/json"}
	if reqBody != nil {
		raw, err := json.Marshal(reqBody)
		if err != nil {
			return 0, err
		}
		bodyB64 = base64.StdEncoding.EncodeToString(raw)
		headers["Content-Type"] = "application/json"
	}
	resp, err := b.platform.HostAPICall(ctx, HostAPICallRequest{
		Method:  method,
		Path:    path,
		Headers: headers,
		BodyB64: bodyB64,
	})
	if err != nil {
		return 0, err
	}
	if resp.Error != "" {
		return resp.Status, errors.New(resp.Error)
	}
	var rawResp []byte
	if resp.BodyB64 != "" {
		rawResp, err = base64.StdEncoding.DecodeString(resp.BodyB64)
		if err != nil {
			return resp.Status, err
		}
	}
	if strings.HasSuffix(path, "/send-queue") && (resp.Status == 400 || resp.Status == 503) {
		if reason := queuePreflightFailure(resp.Status, rawResp); reason != "" {
			return resp.Status, reason
		}
	}
	switch resp.Status {
	case 409:
		var result struct {
			Code  string `json:"code"`
			Error struct {
				Code string `json:"code"`
			} `json:"error"`
		}
		if json.Unmarshal(rawResp, &result) == nil && (result.Code == "MESSAGE_CHANGED" || result.Error.Code == "MESSAGE_CHANGED") {
			return resp.Status, errMailChanged
		}
		if result.Code == "DRAFT_CHANGED" || result.Error.Code == "DRAFT_CHANGED" {
			return resp.Status, errDraftChanged
		}
		if result.Code == "IDEMPOTENCY_CONFLICT" || result.Error.Code == "IDEMPOTENCY_CONFLICT" {
			return resp.Status, errChangedSubmission
		}
	case 429:
		return resp.Status, ErrQuotaExceeded
	case 403:
		rawText := string(rawResp)
		lower := strings.ToLower(rawText)
		if strings.Contains(rawText, "AI_CLOUD_CONSENT_REQUIRED") {
			return resp.Status, ErrAIConsentRequired
		}
		if strings.Contains(rawText, "AI_MAIL_DELEGATION_REQUIRED") {
			return resp.Status, ErrAIDelegationRequired
		}
		if strings.Contains(lower, "ops") {
			return resp.Status, ErrUnauthorizedOps
		}
		return resp.Status, ErrPolicyDenied
	case 503:
		rawText := string(rawResp)
		if strings.Contains(rawText, "AI_NOT_CONFIGURED") {
			return resp.Status, ErrAINotConfigured
		}
		if strings.Contains(rawText, "AI_UNAVAILABLE") || strings.Contains(rawText, "AI_BUDGET_IMPORT_REQUIRED") {
			return resp.Status, ErrAIUnavailable
		}
		return resp.Status, fmt.Errorf("host api %s %s: status %d: %s", method, path, resp.Status, strings.TrimSpace(rawText))
	case 404:
		if strings.Contains(string(rawResp), "LINK_NOT_FOUND") || strings.Contains(string(rawResp), "BINDING_NOT_FOUND") {
			return resp.Status, ErrNotBound
		}
		return resp.Status, fmt.Errorf("host api %s %s: status %d: %s", method, path, resp.Status, strings.TrimSpace(string(rawResp)))
	}
	if resp.Status >= 300 {
		return resp.Status, fmt.Errorf("host api %s %s: status %d: %s", method, path, resp.Status, strings.TrimSpace(string(rawResp)))
	}
	if respBody != nil && len(rawResp) > 0 {
		if err := json.Unmarshal(rawResp, respBody); err != nil {
			return resp.Status, err
		}
	}
	return resp.Status, nil
}

// LoadCachedConfig reads the plugin config from Host KV or falls back to /api/plugin/v1/self/config.
func (b *HostAPIBackend) LoadCachedConfig(ctx context.Context) (PluginConfigData, error) {
	if raw, ok, err := b.platform.KVGet(ctx, kvConfigKey); err == nil && ok && len(raw) > 0 {
		var cfg PluginConfigData
		if err := json.Unmarshal(raw, &cfg); err == nil {
			return cfg, nil
		}
	}
	var self HostSelfConfigResponse
	if _, err := b.doAPI(ctx, "GET", "/api/plugin/v1/self/config", nil, &self); err != nil {
		return PluginConfigData{}, err
	}
	var cfg PluginConfigData
	if len(self.Config) > 0 {
		if err := json.Unmarshal(self.Config, &cfg); err != nil {
			return PluginConfigData{}, err
		}
	}
	if cfg.ContentPolicy == "" && self.ContentPolicy != "" {
		cfg.ContentPolicy = ContentPolicy(self.ContentPolicy)
	}
	if strings.TrimSpace(cfg.MiniAppURL) == "" {
		var site struct {
			BaseURL string `json:"base_url"`
		}
		if _, siteErr := b.doAPI(ctx, "GET", "/api/plugin/v1/self/site", nil, &site); siteErr == nil {
			base := strings.TrimRight(strings.TrimSpace(site.BaseURL), "/")
			if strings.HasPrefix(base, "https://") {
				cfg.MiniAppURL = base + DefaultBasePath + routeApp
			}
		}
	}
	_ = b.SaveCachedConfig(ctx, cfg)
	return cfg, nil
}

// GetSiteBaseURL fetches the platform site base URL (without trailing slash) from /api/plugin/v1/self/site.
func (b *HostAPIBackend) GetSiteBaseURL(ctx context.Context) string {
	var site struct {
		BaseURL string `json:"base_url"`
	}
	if _, err := b.doAPI(ctx, "GET", "/api/plugin/v1/self/site", nil, &site); err != nil {
		return ""
	}
	base := strings.TrimRight(strings.TrimSpace(site.BaseURL), "/")
	if !strings.HasPrefix(base, "https://") && !strings.HasPrefix(base, "http://") {
		return ""
	}
	return base
}

// DefaultWebhookURL derives "<site base_url>/_plugin/telegram-bot/webhook/<secret>"
// from the platform site URL; it returns "" when no https base URL is known.
func (b *HostAPIBackend) DefaultWebhookURL(ctx context.Context, secret string) string {
	base := b.GetSiteBaseURL(ctx)
	if !strings.HasPrefix(base, "https://") {
		return ""
	}
	return normalizeWebhookURL(base+DefaultBasePath+routeWebhook, secret)
}

// SaveCachedConfig persists PluginConfigData into Host KV for sibling WASM instances.
func (b *HostAPIBackend) SaveCachedConfig(ctx context.Context, cfg PluginConfigData) error {
	raw, err := json.Marshal(cfg)
	if err != nil {
		return err
	}
	if err := b.platform.KVPut(ctx, kvConfigKey, raw, 0); err != nil {
		return err
	}
	_ = b.platform.KVDelete(ctx, legacyKVConfigKey)
	return nil
}

func (b *HostAPIBackend) GetSelfContentPolicy(ctx context.Context) ContentPolicy {
	if cfg, err := b.LoadCachedConfig(ctx); err == nil && cfg.ContentPolicy != "" {
		return cfg.ContentPolicy.Effective()
	}
	var self HostSelfConfigResponse
	if _, err := b.doAPI(ctx, "GET", "/api/plugin/v1/self/config", nil, &self); err == nil && self.ContentPolicy != "" {
		return ContentPolicy(self.ContentPolicy).Effective()
	}
	return PolicyNotifyOnly
}

func (b *HostAPIBackend) GetRuntimeConfig(ctx context.Context) (RuntimeConfig, error) {
	cfg, err := b.LoadCachedConfig(ctx)
	if err != nil {
		return RuntimeConfig{}, err
	}
	return cfg.ToRuntimeConfig(), nil
}

func (b *HostAPIBackend) GetDispatchContext(ctx context.Context, eventType string, _, _ string, mailboxID int64) (DispatchContext, error) {
	cfg, err := b.LoadCachedConfig(ctx)
	if err != nil {
		return DispatchContext{}, err
	}
	path := "/api/plugin/v1/links"
	if mailboxID > 0 {
		path += "?mailbox_id=" + strconv.FormatInt(mailboxID, 10)
	}
	var res struct {
		Links []HostAccountLink `json:"links"`
	}
	if _, err := b.doAPI(ctx, "GET", path, nil, &res); err != nil {
		return DispatchContext{}, err
	}
	var opsIDs []int64
	if eventType == EventBackupFailed {
		opsIDs = b.currentOpsRecipients(ctx)
	}
	bindings := make([]MailboxBinding, 0, len(res.Links))
	panelBindings := make([]PanelBinding, 0, len(res.Links))
	now := time.Now()
	for _, link := range res.Links {
		// This endpoint fetches /api/plugin/v1/links directly rather than via
		// ListLinks, so revoked/expired links must be filtered here as well;
		// otherwise notifications, alerts and login challenges are routed to a
		// revoked Telegram binding.
		if !hostAccountLinkActive(link, now) {
			continue
		}
		mb := linkToMailboxBinding(link)
		if (mailboxID > 0 && mb.MailboxID != mailboxID) || mb.TelegramChatID <= 0 || mb.TelegramUserID != mb.TelegramChatID {
			continue
		}
		bindings = append(bindings, mb)
		panelBindings = append(panelBindings, PanelBinding{
			MailboxID:           mb.MailboxID,
			Email:               mb.MailboxAddress,
			DelegatedScopes:     append([]string(nil), mb.DelegatedScopes...),
			TelegramChatID:      mb.TelegramChatID,
			TelegramUserID:      mb.TelegramUserID,
			TelegramUsername:    mb.TelegramUsername,
			Locale:              mb.Locale,
			ReceiveOpsAlerts:    containsInt64(opsIDs, mb.TelegramChatID),
			ReceiveTenantAlerts: containsInt64(cfg.AdminChatIDs, mb.TelegramChatID),
		})
	}
	rc := cfg.ToRuntimeConfig()
	return DispatchContext{
		Tenant: TenantConfig{
			TenantID:              "1",
			Enabled:               true,
			ContentPolicy:         cfg.ContentPolicy.Effective(),
			AdminChatIDs:          append([]int64(nil), cfg.AdminChatIDs...),
			DefaultFilters:        cfg.DefaultFilters,
			NotifyAnomalousLogins: cfg.EffectiveNotifyAnomalousLogins(),
			NotifyTenantAlerts:    cfg.EffectiveNotifyAlerts(),
		},
		MailboxBindings: bindings,
		PanelBindings:   panelBindings,
		OpsChatIDs:      opsIDs,
		MiniAppURL:      rc.MiniAppURL,
	}, nil
}

type BindTokenCreateResult struct {
	Token            string `json:"token"`
	ExpiresAt        string `json:"expires_at,omitempty"`
	ExpiresInSeconds int64  `json:"expires_in_seconds,omitempty"`
}

func (b *HostAPIBackend) CreateBindToken(_ context.Context, _ int64) (BindTokenCreateResult, error) {
	return BindTokenCreateResult{}, fmt.Errorf("BIND_TOKEN_USER_AUTH_REQUIRED: bind tokens must be issued by user-authenticated /api/v1/mailbox/connected-apps/telegram-bot/bind-token")
}

func (b *HostAPIBackend) PreviewBindToken(ctx context.Context, token string) (BindPreviewResult, error) {
	var res struct {
		Token           string    `json:"token"`
		MailboxID       int64     `json:"mailbox_id"`
		Email           string    `json:"email"`
		DelegatedScopes []string  `json:"delegated_scopes"`
		ExpiresAt       time.Time `json:"expires_at"`
	}
	if _, err := b.doAPI(ctx, "POST", "/api/plugin/v1/bind-tokens/preview", map[string]string{"token": token}, &res); err != nil {
		return BindPreviewResult{}, err
	}
	return BindPreviewResult{
		Kind:           "mailbox",
		TenantID:       1,
		MailboxID:      res.MailboxID,
		MailboxAddress: res.Email,
		Email:          res.Email,
		ExpiresAt:      res.ExpiresAt,
	}, nil
}

func (b *HostAPIBackend) CancelBindToken(ctx context.Context, token string) error {
	_, err := b.doAPI(ctx, "POST", "/api/plugin/v1/bind-tokens/cancel", map[string]string{"token": token}, nil)
	return err
}

func (b *HostAPIBackend) ConsumeBindToken(ctx context.Context, req BindConsumeRequest) (BindConsumeResult, error) {
	var link HostAccountLink
	payload := map[string]any{
		"token":            req.Token,
		"external_subject": strconv.FormatInt(req.TelegramUserID, 10),
		"external_chat_id": strconv.FormatInt(req.TelegramChatID, 10),
		"preferences": map[string]any{
			"telegram_username": req.TelegramUsername,
			"locale":            NormalizeLocale(req.Locale),
			"notify_enabled":    true,
		},
	}
	if _, err := b.doAPI(ctx, "POST", "/api/plugin/v1/bind-tokens/consume", payload, &link); err != nil {
		return BindConsumeResult{}, err
	}
	mb := linkToMailboxBinding(link)
	return BindConsumeResult{
		binding:        &mb,
		Kind:           "mailbox",
		TenantID:       "1",
		MailboxID:      link.MailboxID,
		MailboxAddress: link.Email,
	}, nil
}

func (b *HostAPIBackend) ListLinks(ctx context.Context, externalSubject string) ([]HostAccountLink, error) {
	path := "/api/plugin/v1/links"
	if strings.TrimSpace(externalSubject) != "" {
		path += "?external_subject=" + url.QueryEscape(strings.TrimSpace(externalSubject))
	}
	var res struct {
		Links []HostAccountLink `json:"links"`
	}
	if _, err := b.doAPI(ctx, "GET", path, nil, &res); err != nil {
		return nil, err
	}
	// The host filters revoked links, but do not rely on that alone: treat a
	// link with an explicit revocation or expiry as unusable everywhere the
	// plugin resolves a chat's mailbox bindings.
	now := time.Now()
	links := make([]HostAccountLink, 0, len(res.Links))
	for _, link := range res.Links {
		if !hostAccountLinkActive(link, now) {
			continue
		}
		if externalSubject != "" {
			mb := linkToMailboxBinding(link)
			if mb.ID <= 0 || mb.TelegramUserID <= 0 || mb.TelegramChatID != mb.TelegramUserID || strconv.FormatInt(mb.TelegramUserID, 10) != externalSubject {
				continue
			}
		}
		links = append(links, link)
	}
	return links, nil
}

func (b *HostAPIBackend) PatchLink(ctx context.Context, linkID int64, patch map[string]any) (HostAccountLink, error) {
	var out HostAccountLink
	_, err := b.doAPI(ctx, "PATCH", fmt.Sprintf("/api/plugin/v1/links/%d", linkID), patch, &out)
	return out, err
}

func (b *HostAPIBackend) DeleteLink(ctx context.Context, linkID int64) error {
	_, err := b.doAPI(ctx, "DELETE", fmt.Sprintf("/api/plugin/v1/links/%d", linkID), nil, nil)
	return err
}

func (b *HostAPIBackend) GetChatStatus(ctx context.Context, chatID int64) (ChatStatus, error) {
	bindings, err := b.ListMailboxes(ctx, chatID)
	if err != nil {
		return ChatStatus{}, err
	}
	return ChatStatus{
		Mailboxes:     bindings,
		OpsAuthorized: containsInt64(b.currentOpsRecipients(ctx), chatID),
	}, nil
}

func (b *HostAPIBackend) ListMailboxes(ctx context.Context, chatID int64) ([]MailboxBinding, error) {
	links, err := b.ListLinks(ctx, strconv.FormatInt(chatID, 10))
	if err != nil {
		return nil, err
	}
	out := make([]MailboxBinding, 0, len(links))
	for _, link := range links {
		mb := linkToMailboxBinding(link)
		// Never trust a link returned for another chat even if the host list
		// endpoint ignores or misapplies the external_subject filter.
		if chatID <= 0 || mb.TelegramChatID != chatID {
			continue
		}
		if mb.MailboxID <= 0 {
			continue
		}
		out = append(out, mb)
	}
	return out, nil
}

func (b *HostAPIBackend) UseMailbox(ctx context.Context, req UseMailboxRequest) (MailboxBinding, error) {
	links, err := b.ListLinks(ctx, strconv.FormatInt(req.TelegramChatID, 10))
	if err != nil {
		return MailboxBinding{}, err
	}
	for _, link := range links {
		if (req.MailboxID > 0 && link.MailboxID == req.MailboxID) ||
			(req.Email != "" && strings.EqualFold(link.Email, req.Email)) {
			updated, err := b.PatchLink(ctx, link.ID, map[string]any{"is_active_selection": true})
			if err != nil {
				return MailboxBinding{}, err
			}
			return linkToMailboxBinding(updated), nil
		}
	}
	return MailboxBinding{}, ErrNotBound
}

func (b *HostAPIBackend) ToggleMailboxNotify(ctx context.Context, chatID, mailboxID int64, notifyEnabled bool) (MailboxBinding, error) {
	links, err := b.ListLinks(ctx, strconv.FormatInt(chatID, 10))
	if err != nil {
		return MailboxBinding{}, err
	}
	for _, link := range links {
		if link.MailboxID == mailboxID {
			prefs := map[string]any{"notify_enabled": notifyEnabled}
			updated, err := b.PatchLink(ctx, link.ID, map[string]any{"preferences": prefs})
			if err != nil {
				return MailboxBinding{}, err
			}
			return linkToMailboxBinding(updated), nil
		}
	}
	return MailboxBinding{}, ErrNotBound
}

func (b *HostAPIBackend) Unbind(ctx context.Context, req UnbindRequest) (UnbindResult, error) {
	bindings, err := b.ListMailboxes(ctx, req.TelegramChatID)
	if err != nil {
		return UnbindResult{}, err
	}
	ids := unbindSnapshot(bindings, strings.TrimSpace(req.Target))
	if len(ids) == 0 || !slices.Equal(ids, req.LinkIDs) {
		return UnbindResult{}, ErrNotBound
	}
	removed := 0
	for _, id := range ids {
		if err := b.DeleteLink(ctx, id); err != nil {
			return UnbindResult{RemovedCount: removed}, err
		}
		removed++
	}
	return UnbindResult{RemovedCount: removed}, nil
}

func (b *HostAPIBackend) GetSession(ctx context.Context, chatID int64) (*ChatSession, error) {
	raw, ok, err := b.platform.KVGet(ctx, "session:"+strconv.FormatInt(chatID, 10))
	if err != nil || !ok || len(raw) == 0 {
		return nil, err
	}
	var sess ChatSession
	if err := json.Unmarshal(raw, &sess); err != nil {
		return nil, err
	}
	return &sess, nil
}

func (b *HostAPIBackend) PutSession(ctx context.Context, sess ChatSession) error {
	raw, err := json.Marshal(sess)
	if err != nil {
		return err
	}
	return b.platform.KVPut(ctx, "session:"+strconv.FormatInt(sess.TelegramChatID, 10), raw, 3600)
}

func (b *HostAPIBackend) DeleteSession(ctx context.Context, chatID int64) error {
	return b.platform.KVDelete(ctx, "session:"+strconv.FormatInt(chatID, 10))
}

func (b *HostAPIBackend) resolveActiveMailboxID(ctx context.Context, chatID, mailboxID int64) (int64, string, error) {
	bindings, err := b.ListMailboxes(ctx, chatID)
	if err != nil {
		return 0, "", err
	}
	if len(bindings) == 0 {
		return 0, "", ErrNotBound
	}
	for _, mb := range bindings {
		if mailboxID > 0 && mb.MailboxID == mailboxID {
			return mb.MailboxID, mb.MailboxAddress, nil
		}
	}
	if mailboxID == 0 {
		for _, mb := range bindings {
			if mb.IsDefault {
				return mb.MailboxID, mb.MailboxAddress, nil
			}
		}
		return bindings[0].MailboxID, bindings[0].MailboxAddress, nil
	}
	return 0, "", ErrNotBound
}

// requireMailboxBinding verifies that mailboxID is actively bound to chatID
// before any mail operation forwards caller-controlled identifiers to the host.
// Resolving bindings here is essential because the host mailbox API authorizes
// the plugin's service credentials, not the Telegram chat.
func (b *HostAPIBackend) requireMailboxBinding(ctx context.Context, chatID, mailboxID int64) error {
	return b.requireMailboxBindingScope(ctx, chatID, mailboxID)
}

// requireMailboxBindingScope resolves the chat's active binding for mailboxID
// and, when requiredScope is non-empty, additionally requires that the host
// link delegated that scope. All chat-scoped mail operations funnel through
// here so a binding whose host link lacks mail:read/mail:send/mail:write
// cannot drive the corresponding operations (X-30b5c1486f).
func (b *HostAPIBackend) requireMailboxBindingScope(ctx context.Context, chatID, mailboxID int64, requiredScope ...string) error {
	return b.requireMailboxPolicy(ctx, chatID, mailboxID, PolicyNotifyOnly, requiredScope...)
}

func (b *HostAPIBackend) requireMailboxPolicy(ctx context.Context, chatID, mailboxID int64, minimum ContentPolicy, requiredScope ...string) error {
	if chatID <= 0 || mailboxID <= 0 {
		return ErrNotBound
	}
	bindings, err := b.ListMailboxes(ctx, chatID)
	if err != nil {
		return err
	}
	for _, mb := range bindings {
		if mb.MailboxID != mailboxID {
			continue
		}
		if mb.ContentPolicy != "" && contentPolicyPermissiveness[mb.ContentPolicy.Effective()] < contentPolicyPermissiveness[minimum] {
			return ErrPolicyDenied
		}
		for _, scope := range requiredScope {
			if !HasDelegatedScope(mb.DelegatedScopes, scope) {
				return ErrScopeNotDelegated
			}
		}
		return nil
	}
	return ErrNotBound
}

func (b *HostAPIBackend) ListInbox(ctx context.Context, chatID, mailboxID int64, unreadOnly bool, limit, offset int) (InboxPageResult, error) {
	mbID, mbAddr, err := b.resolveActiveMailboxID(ctx, chatID, mailboxID)
	if err != nil {
		return InboxPageResult{}, err
	}
	if err := b.requireMailboxBindingScope(ctx, chatID, mbID, ScopeMailRead); err != nil {
		return InboxPageResult{}, err
	}
	if limit <= 0 {
		limit = 5
	}
	page, err := b.ListMessagesFull(ctx, mbID, "INBOX", "", unreadOnly, false, limit, offset)
	if err != nil {
		return InboxPageResult{}, err
	}
	msgs := page.Messages
	items := make([]InboxMessageSummary, 0, len(msgs))
	for _, m := range msgs {
		received := m.ReceivedAt
		items = append(items, InboxMessageSummary{
			UID:            uint32(m.UID),
			UIDValidity:    m.UIDValidity,
			HasAttachments: m.HasAttachments,
			Subject:        m.Subject,
			From:           m.From,
			Unread:         !m.Seen,
			Date:           &received,
		})
	}
	return InboxPageResult{
		MailboxID:      mbID,
		MailboxAddress: mbAddr,
		Folder:         "INBOX",
		Total:          page.Total,
		HasMore:        page.HasMore,
		Messages:       items,
	}, nil
}

func (b *HostAPIBackend) ReadMail(ctx context.Context, ref MailRef) (MailMessage, error) {
	if err := b.requireMailboxPolicy(ctx, ref.TelegramChatID, ref.MailboxID, PolicyFullBody, ScopeMailRead); err != nil {
		return MailMessage{}, err
	}
	if !validMailRef(ref) {
		return MailMessage{}, errMailChanged
	}
	detail, err := b.GetMessageWithOpts(ctx, ref.MailboxID, ref.UID, url.Values{"folder": {ref.Folder}, "uid_validity": {strconv.FormatInt(ref.UIDValidity, 10)}, "mark_seen": {"0"}})
	if err != nil {
		return MailMessage{}, err
	}
	if detail.UID != ref.UID || int64(detail.UIDValidity) != ref.UIDValidity || detail.Folder != ref.Folder {
		return MailMessage{}, errMailChanged
	}
	atts := make([]AttachmentMeta, 0, len(detail.Attachments))
	for _, a := range detail.Attachments {
		atts = append(atts, AttachmentMeta{
			Filename:  a.Filename,
			SizeBytes: a.SizeBytes,
		})
	}
	bodyText := detail.TextBody
	if bodyText == "" {
		bodyText = detail.Snippet
	}
	from := detail.From
	if len(detail.ReplyToAddresses) > 0 {
		from = detail.ReplyToAddresses[0].Email
	} else if len(detail.FromAddresses) > 0 {
		from = detail.FromAddresses[0].Email
	}
	return MailMessage{
		ID:          detail.MessageID,
		TenantID:    "1",
		MailboxID:   ref.MailboxID,
		Folder:      detail.Folder,
		UID:         detail.UID,
		UIDValidity: ref.UIDValidity,
		From:        from,
		To:          detail.To,
		Subject:     detail.Subject,
		BodyText:    bodyText,
		Attachments: atts,
		ReceivedAt:  detail.ReceivedAt,
	}, nil
}

func (b *HostAPIBackend) SummarizeMail(ctx context.Context, ref MailRef) (SummarizeResult, error) {
	if err := b.requireMailboxPolicy(ctx, ref.TelegramChatID, ref.MailboxID, PolicySummary, ScopeMailRead); err != nil {
		return SummarizeResult{}, err
	}
	return b.summarizeAuthorizedMail(ctx, ref)
}

func (b *HostAPIBackend) summarizeAuthorizedMail(ctx context.Context, ref MailRef) (SummarizeResult, error) {
	if !validMailRef(ref) {
		return SummarizeResult{}, errMailChanged
	}
	return b.summarizeMessage(ctx, ref.MailboxID, ref.UID, ref.UIDValidity, ref.Folder, NormalizeLocale(ref.Language), 0, ref.ReadOnly)
}

func (b *HostAPIBackend) GrantAISummaryConsent(ctx context.Context, chatID, mailboxID int64) error {
	if err := b.requireMailboxPolicy(ctx, chatID, mailboxID, PolicySummary, ScopeMailRead); err != nil {
		return err
	}
	path := fmt.Sprintf("/api/plugin/v1/mailboxes/%d/ai/consent", mailboxID)
	_, err := b.doAPI(ctx, "POST", path, map[string]any{}, nil)
	return err
}

// GetPendingState reads a short-lived pending confirmation/bind entry from Host KV.
func (b *HostAPIBackend) GetPendingState(ctx context.Context, key string) ([]byte, bool, error) {
	return b.platform.KVGet(ctx, "pending:"+key)
}

// PutPendingState stores a short-lived pending confirmation/bind entry in Host KV.
func (b *HostAPIBackend) PutPendingState(ctx context.Context, key string, val []byte, ttlSeconds int64) error {
	return b.platform.KVPut(ctx, "pending:"+key, val, ttlSeconds)
}

// DeletePendingState deletes a short-lived pending confirmation/bind entry from Host KV.
func (b *HostAPIBackend) DeletePendingState(ctx context.Context, key string) error {
	return b.platform.KVDelete(ctx, "pending:"+key)
}

// GetFolderCode reads a persisted long-folder mapping from Host KV.
func (b *HostAPIBackend) GetFolderCode(ctx context.Context, code string) (string, bool, error) {
	raw, ok, err := b.platform.KVGet(ctx, "folder:"+code)
	if err != nil || !ok || len(raw) == 0 {
		return "", false, err
	}
	return string(raw), true, nil
}

// PutFolderCode persists a long-folder code mapping in Host KV across WASM instances.
func (b *HostAPIBackend) PutFolderCode(ctx context.Context, code, folder string) error {
	return b.platform.KVPut(ctx, "folder:"+code, []byte(folder), 30*24*3600)
}

func (b *HostAPIBackend) MailAction(ctx context.Context, action string, ref MailRef) error {
	if err := b.requireMailboxBindingScope(ctx, ref.TelegramChatID, ref.MailboxID, ScopeMailWrite); err != nil {
		return err
	}
	if !validMailRef(ref) {
		return errMailChanged
	}
	return b.ApplyMessageActionsWithFolder(ctx, ref.MailboxID, ref.Folder, []int64{ref.UID}, []string{action}, uint32(ref.UIDValidity))
}

// StoreApprovalToken caches the one-time approval token from auth.login_challenge.v1 in KV.
func (b *HostAPIBackend) StoreApprovalToken(ctx context.Context, challengeID, token string) error {
	if strings.TrimSpace(challengeID) == "" || strings.TrimSpace(token) == "" {
		return nil
	}
	return b.platform.KVPut(ctx, "approval_token:"+challengeID, []byte(token), 600)
}

func (b *HostAPIBackend) RespondLoginChallenge(ctx context.Context, req LoginChallengeResponse) error {
	var token string
	if raw, ok, err := b.platform.KVGet(ctx, "approval_token:"+req.ChallengeID); err == nil && ok {
		token = strings.TrimSpace(string(raw))
	}
	if token == "" {
		token = req.ChallengeID
	}
	decision := "reject"
	if req.Approved {
		decision = "approve"
	}
	_, err := b.doAPI(ctx, "POST", "/api/plugin/v1/approvals/"+url.PathEscape(req.ChallengeID)+"/respond", map[string]any{
		"token":            token,
		"external_subject": strconv.FormatInt(req.TelegramChatID, 10),
		"decision":         decision,
	}, nil)
	return err
}

func (b *HostAPIBackend) GetOpsStatus(ctx context.Context, chatID int64) (OpsStatus, error) {
	// Platform ops status carries the service credentials' view of the
	// deployment; a chat that is not on the ops allow-list must never see it,
	// regardless of what the backend endpoint returns (F-9b4a26cff4).
	if !containsInt64(b.currentOpsRecipients(ctx), chatID) {
		return OpsStatus{}, ErrUnauthorizedOps
	}
	m, err := b.GetOpsStatusMap(ctx)
	if err != nil {
		return OpsStatus{}, err
	}
	raw, err := json.Marshal(m)
	if err != nil {
		return OpsStatus{}, err
	}
	var out OpsStatus
	_ = json.Unmarshal(raw, &out)
	return out, nil
}

// --- Direct /api/plugin/v1/* helpers used by MiniAppHandler & WASMPlugin ---

func (b *HostAPIBackend) ListFolders(ctx context.Context, mailboxID int64) ([]HostMailFolder, error) {
	var res struct {
		Folders []HostMailFolder `json:"folders"`
	}
	if _, err := b.doAPI(ctx, "GET", fmt.Sprintf("/api/plugin/v1/mailboxes/%d/folders", mailboxID), nil, &res); err != nil {
		return nil, err
	}
	return res.Folders, nil
}

func (b *HostAPIBackend) ListMessages(ctx context.Context, mailboxID int64, folder, query string, limit, offset int) ([]HostMailSummary, error) {
	res, err := b.ListMessagesFull(ctx, mailboxID, folder, query, false, false, limit, offset)
	if err != nil {
		return nil, err
	}
	return res.Messages, nil
}

func (b *HostAPIBackend) ListMessagesFull(ctx context.Context, mailboxID int64, folder, query string, unreadOnly, starredOnly bool, limit, offset int) (HostMailListResponse, error) {
	q := url.Values{}
	if strings.TrimSpace(folder) != "" {
		q.Set("folder", strings.TrimSpace(folder))
	}
	if strings.TrimSpace(query) != "" {
		q.Set("q", strings.TrimSpace(query))
	}
	if unreadOnly {
		q.Set("unread_only", "true")
	}
	if starredOnly {
		q.Set("starred_only", "true")
	}
	if limit > 0 {
		q.Set("limit", strconv.Itoa(limit))
	}
	if offset > 0 {
		q.Set("offset", strconv.Itoa(offset))
	}
	var res HostMailListResponse
	path := fmt.Sprintf("/api/plugin/v1/mailboxes/%d/messages?%s", mailboxID, q.Encode())
	if _, err := b.doAPI(ctx, "GET", path, nil, &res); err != nil {
		return HostMailListResponse{}, err
	}
	return res, nil
}

func (b *HostAPIBackend) GetMessageWithOpts(ctx context.Context, mailboxID, uid int64, query url.Values) (HostMailDetail, error) {
	var out HostMailDetail
	path := fmt.Sprintf("/api/plugin/v1/mailboxes/%d/messages/%d", mailboxID, uid)
	if enc := query.Encode(); enc != "" {
		path += "?" + enc
	}
	_, err := b.doAPI(ctx, "GET", path, nil, &out)
	return out, err
}

func (b *HostAPIBackend) ApplyMessageActionsWithFolder(ctx context.Context, mailboxID int64, folder string, uids []int64, actions []string, uidValidity uint32) error {
	if uidValidity == 0 {
		return errMailChanged
	}
	_, err := b.doAPI(ctx, "POST", fmt.Sprintf("/api/plugin/v1/mailboxes/%d/messages/actions", mailboxID), map[string]any{
		"folder":       folder,
		"uids":         uids,
		"uid_validity": uidValidity,
		"actions":      actions,
	}, nil)
	return err
}

func (b *HostAPIBackend) MoveMessageWithFolder(ctx context.Context, mailboxID, uid int64, folder, targetFolder string, uidValidity uint32) error {
	if uidValidity == 0 {
		return errMailChanged
	}
	_, err := b.doAPI(ctx, "POST", fmt.Sprintf("/api/plugin/v1/mailboxes/%d/messages/%d/move", mailboxID, uid), map[string]any{
		"folder":        folder,
		"target_folder": targetFolder,
		"uid_validity":  uidValidity,
	}, nil)
	return err
}

func (b *HostAPIBackend) summarizeMessage(ctx context.Context, mailboxID, uid, uidValidity int64, folder, language string, maxWords int, readOnly bool) (SummarizeResult, error) {
	req := map[string]any{}
	if readOnly {
		req["read_only"] = true
	}
	if uidValidity > 0 {
		req["uid_validity"] = uidValidity
	}
	if strings.TrimSpace(folder) != "" {
		req["folder"] = strings.TrimSpace(folder)
	}
	if strings.TrimSpace(language) != "" {
		req["language"] = strings.TrimSpace(language)
	}
	if maxWords > 0 {
		req["max_words"] = maxWords
	}
	var out SummarizeResult
	path := fmt.Sprintf("/api/plugin/v1/mailboxes/%d/messages/%d/summarize", mailboxID, uid)
	if strings.TrimSpace(folder) != "" {
		path += "?folder=" + url.QueryEscape(strings.TrimSpace(folder))
	}
	_, err := b.doAPI(ctx, "POST", path, req, &out)
	return out, err
}

func (b *HostAPIBackend) GetAttachmentData(ctx context.Context, mailboxID, uid int64, folder, partID string, validity uint32) (HostAttachmentData, error) {
	q := url.Values{}
	q.Set("uid_validity", fmt.Sprint(validity))
	if strings.TrimSpace(folder) != "" {
		q.Set("folder", strings.TrimSpace(folder))
	}
	path := fmt.Sprintf("/api/plugin/v1/mailboxes/%d/messages/%d/attachments/%s", mailboxID, uid, url.PathEscape(partID))
	if enc := q.Encode(); enc != "" {
		path += "?" + enc
	}
	var out HostAttachmentData
	_, err := b.doAPI(ctx, "GET", path, nil, &out)
	return out, err
}

type TelegramMailboxPrefs struct {
	NotifyNewMail    bool `json:"notify_new_mail"`
	IncludeAISummary bool `json:"include_ai_summary"`
	// Older saved settings have an explicit value, including false.
	InheritSummary    bool `json:"inherit_binding_summary,omitempty"`
	NotifyLoginAlerts bool `json:"notify_login_alerts"`
	// Forwarding of workspace notifications. The core hands every workspace
	// notification to the bound channel; these switches decide what is sent.
	NotifyCalendarInvitation bool `json:"notify_calendar_invitation"`
	NotifyTaskAssigned       bool `json:"notify_task_assigned"`
	NotifyTaskDue            bool `json:"notify_task_due"`
	NotifyNoteComment        bool `json:"notify_note_comment"`
	NotifySyncAlerts         bool `json:"notify_sync_alerts"`
	Saved                    bool `json:"-"`
	revision                 string
}

func defaultTelegramMailboxPrefs() TelegramMailboxPrefs {
	return TelegramMailboxPrefs{
		NotifyNewMail:     true,
		IncludeAISummary:  false,
		NotifyLoginAlerts: true,
	}
}

func telegramMailboxPrefsKVKey(mailboxID int64) string {
	return fmt.Sprintf("prefs:mailbox:%d", mailboxID)
}

func (b *HostAPIBackend) GetTelegramMailboxPrefs(ctx context.Context, mailboxID int64) (TelegramMailboxPrefs, error) {
	prefs := defaultTelegramMailboxPrefs()
	if mailboxID <= 0 {
		return prefs, nil
	}
	raw, ok, err := b.platform.KVGet(ctx, telegramMailboxPrefsKVKey(mailboxID))
	if err != nil {
		return prefs, err
	}
	prefs.revision = plugingo.KVDigest(raw, ok)
	if !ok {
		return prefs, nil
	}
	if strings.TrimSpace(string(raw)) == "null" {
		return prefs, errInvalidPreferences
	}
	if err := json.Unmarshal(raw, &prefs); err != nil {
		return defaultTelegramMailboxPrefs(), err
	}
	prefs.Saved = true
	return prefs, nil
}

func (b *HostAPIBackend) UpdateTelegramMailboxPrefs(ctx context.Context, mailboxID int64, patch map[string]any) (TelegramMailboxPrefs, error) {
	prefs, err := b.GetTelegramMailboxPrefs(ctx, mailboxID)
	if err != nil {
		return prefs, err
	}
	mode, err := requestedSummaryMode(patch, "include_ai_summary")
	if err != nil {
		return prefs, err
	}
	if revision, supplied := patch["prefs_revision"]; supplied {
		if revision != prefs.revision {
			return prefs, errPreferenceConflict
		}
	} else if _, hasMode := patch["summary_mode"]; hasMode || (mode == summaryOn && prefs.summaryMode() == summaryOff) {
		// A stale legacy form must not undo an explicit opt-out.
		return prefs, errPreferenceConflict
	}
	if v, ok := patch["notify_new_mail"].(bool); ok {
		prefs.NotifyNewMail = v
	}
	if mode == "" {
		mode = prefs.summaryMode()
	} else if mode == summaryOn && prefs.summaryMode() == summaryOn && patch["include_ai_summary"] == false {
		// An older schema may edit only the boolean and echo the new
		// mode unchanged. A legacy opt-out must still take effect.
		mode = summaryOff
	}
	prefs.IncludeAISummary = mode == summaryOn
	prefs.InheritSummary = mode == summaryInherit
	if v, ok := patch["notify_login_alerts"].(bool); ok {
		prefs.NotifyLoginAlerts = v
	}
	for key, field := range map[string]*bool{
		"notify_calendar_invitation": &prefs.NotifyCalendarInvitation,
		"notify_task_assigned":       &prefs.NotifyTaskAssigned,
		"notify_task_due":            &prefs.NotifyTaskDue,
		"notify_note_comment":        &prefs.NotifyNoteComment,
		"notify_sync_alerts":         &prefs.NotifySyncAlerts,
	} {
		if v, ok := patch[key].(bool); ok {
			*field = v
		}
	}
	raw, err := json.Marshal(prefs)
	if err != nil {
		return prefs, err
	}
	written, err := b.platform.KVCompareAndPut(ctx, telegramMailboxPrefsKVKey(mailboxID), raw, prefs.revision)
	if err != nil {
		return prefs, err
	}
	if !written {
		return prefs, errPreferenceConflict
	}
	prefs.revision = plugingo.KVDigest(raw, true)
	prefs.Saved = true
	return prefs, nil
}

func (b *HostAPIBackend) GetMailboxPreferences(ctx context.Context, mailboxID int64) (map[string]any, error) {
	var out map[string]any
	_, err := b.doAPI(ctx, "GET", fmt.Sprintf("/api/plugin/v1/mailboxes/%d/preferences", mailboxID), nil, &out)
	return out, err
}

func (b *HostAPIBackend) UpdateMailboxPreferences(ctx context.Context, mailboxID int64, patch map[string]any) (map[string]any, error) {
	var out map[string]any
	_, err := b.doAPI(ctx, "PATCH", fmt.Sprintf("/api/plugin/v1/mailboxes/%d/preferences", mailboxID), patch, &out)
	return out, err
}

func (b *HostAPIBackend) ListContacts(ctx context.Context, mailboxID int64, query string, limit int) ([]map[string]any, error) {
	q := url.Values{}
	if strings.TrimSpace(query) != "" {
		q.Set("q", strings.TrimSpace(query))
	}
	if limit > 0 {
		q.Set("limit", strconv.Itoa(limit))
	}
	path := fmt.Sprintf("/api/plugin/v1/mailboxes/%d/contacts", mailboxID)
	if enc := q.Encode(); enc != "" {
		path += "?" + enc
	}
	var res struct {
		Contacts []map[string]any `json:"contacts"`
	}
	_, err := b.doAPI(ctx, "GET", path, nil, &res)
	return res.Contacts, err
}

func (b *HostAPIBackend) CreateAttachmentLinks(ctx context.Context, mailboxID, uid int64, partIDs []string) ([]HostAttachmentLink, error) {
	var res struct {
		Attachments []HostAttachmentLink `json:"attachments"`
	}
	_, err := b.doAPI(ctx, "POST", fmt.Sprintf("/api/plugin/v1/mailboxes/%d/attachments/links", mailboxID), map[string]any{
		"uid":      uid,
		"part_ids": partIDs,
	}, &res)
	return res.Attachments, err
}

func (b *HostAPIBackend) GetOpsStatusMap(ctx context.Context) (map[string]any, error) {
	var out map[string]any
	_, err := b.doAPI(ctx, "GET", "/api/plugin/v1/ops/status", nil, &out)
	return out, err
}

func (b *HostAPIBackend) AckEvent(ctx context.Context, deliveryID string) error {
	if strings.TrimSpace(deliveryID) == "" {
		return nil
	}
	_, err := b.doAPI(ctx, "POST", "/api/plugin/v1/events/"+url.PathEscape(deliveryID)+"/ack", nil, nil)
	return err
}

// hostAccountLinkActive reports whether a binding may still authorize actions.
// Revoked links and links past their expiry (top-level expires_at or the
// preferences.expires_at fallback used by older link records) must be treated
// as absent rather than merely hidden from the UI.
func hostAccountLinkActive(link HostAccountLink, now time.Time) bool {
	if link.RevokedAt != nil {
		return false
	}
	if link.ExpiresAt != nil && !now.Before(*link.ExpiresAt) {
		return false
	}
	if link.Preferences != nil {
		if raw, ok := link.Preferences["expires_at"]; ok {
			if expiry, ok := accountLinkExpiry(raw); ok && !now.Before(expiry) {
				return false
			}
		}
	}
	return true
}

func accountLinkExpiry(v any) (time.Time, bool) {
	switch x := v.(type) {
	case time.Time:
		return x, true
	case string:
		s := strings.TrimSpace(x)
		if s == "" {
			return time.Time{}, false
		}
		if t, err := time.Parse(time.RFC3339Nano, s); err == nil {
			return t, true
		}
		if f, err := strconv.ParseFloat(s, 64); err == nil {
			return unixTimeFromSeconds(f), true
		}
		return time.Time{}, false
	case float64:
		return unixTimeFromSeconds(x), true
	case float32:
		return unixTimeFromSeconds(float64(x)), true
	case int:
		return time.Unix(int64(x), 0), true
	case int64:
		return time.Unix(x, 0), true
	case json.Number:
		if f, err := x.Float64(); err == nil {
			return unixTimeFromSeconds(f), true
		}
	}
	return time.Time{}, false
}

func unixTimeFromSeconds(sec float64) time.Time {
	if sec >= 1e12 {
		return time.UnixMilli(int64(sec))
	}
	return time.Unix(int64(sec), 0)
}

// Older gateways only exposed the per-link policy in preferences. A
// channel must never elevate a restrictive link to the plugin-wide policy.
func (link HostAccountLink) policy() ContentPolicy {
	base := ContentPolicy(link.ContentPolicy)
	if raw, ok := link.Preferences["content_policy"]; ok {
		p, valid := raw.(string)
		if !valid {
			return PolicyNotifyOnly
		}
		if p != "" {
			if base == "" {
				return ContentPolicy(p).Effective()
			}
			return EffectiveBindingPolicy(ContentPolicy(p), base)
		}
	}
	return base
}

func linkToMailboxBinding(link HostAccountLink) MailboxBinding {
	// A revoked link never authorizes a binding, even if a caller passes it in
	// without going through ListLinks/GetDispatchContext filtering.
	if link.RevokedAt != nil {
		return MailboxBinding{}
	}
	chatID, _ := strconv.ParseInt(strings.TrimSpace(link.ExternalChatID), 10, 64)
	userID, _ := strconv.ParseInt(strings.TrimSpace(link.ExternalSubject), 10, 64)
	if chatID == 0 {
		chatID = userID
	}
	if userID == 0 {
		userID = chatID
	}
	mb := MailboxBinding{
		ID:              link.ID,
		TenantID:        "1",
		MailboxID:       link.MailboxID,
		MailboxAddress:  link.Email,
		TelegramChatID:  chatID,
		TelegramUserID:  userID,
		IsDefault:       link.IsActiveSelection,
		NotifyEnabled:   true,
		ContentPolicy:   link.policy(),
		DelegatedScopes: append([]string(nil), link.DelegatedScopes...),
	}
	if mb.MailboxAddress == "" && link.Preferences != nil {
		if v, ok := link.Preferences["mailbox_address"].(string); ok {
			mb.MailboxAddress = v
		}
	}
	if link.Preferences != nil {
		if v, ok := link.Preferences["telegram_username"].(string); ok {
			mb.TelegramUsername = v
		}
		if v, ok := link.Preferences["locale"].(string); ok {
			mb.Locale = v
		}
		if v, ok := link.Preferences["notify_enabled"].(bool); ok {
			mb.NotifyEnabled = v
		}
		// The host merges JSON keys. An explicit null resets a link to inheritance.
		if value := link.Preferences["auto_summary_on_match"]; value != nil {
			mb.summaryExplicit = true
			mb.AutoSummaryOnMatch, _ = value.(bool)
		}
		if fRaw, ok := link.Preferences["filters"]; ok && fRaw != nil {
			if b, err := json.Marshal(fRaw); err == nil {
				_ = json.Unmarshal(b, &mb.Filters)
			}
		}
	}
	return mb
}

func containsInt64(list []int64, target int64) bool {
	for _, v := range list {
		if v == target {
			return true
		}
	}
	return false
}

var errDraftChanged = errors.New("draft has changed")
var errChangedSubmission = errors.New("the submission key belongs to a different draft")

// QueueMail forwards a staged attachment, submission or status lookup.
func (b *HostAPIBackend) QueueMail(ctx context.Context, mailboxID int64, payload map[string]any) (json.RawMessage, int, error) {
	var out json.RawMessage
	status, err := b.doAPI(ctx, "POST", fmt.Sprintf("/api/plugin/v1/mailboxes/%d/send-queue", mailboxID), payload, &out)
	return out, status, err
}

// Expose only host-defined failure categories, never the text of a plugin
// verdict. Missing or inconsistent metadata leaves the outcome unconfirmed.
type queueFailure string

func (q queueFailure) Error() string { return string(q) }
func queuePreflightFailure(status int, raw []byte) queueFailure {
	var response struct {
		Error struct {
			Code    string `json:"code"`
			Details struct {
				Stage    string `json:"stage"`
				Category string `json:"category"`
				Queued   *bool  `json:"queued"`
			} `json:"details"`
		} `json:"error"`
	}
	if json.Unmarshal(raw, &response) != nil || response.Error.Code != "COMPOSE_HOOK_REJECTED" {
		return ""
	}
	details := response.Error.Details
	if details.Stage != "preflight" || details.Queued == nil || *details.Queued {
		return ""
	}
	switch {
	case status == 400 && details.Category == "reject":
		return "QUEUE_REJECTED"
	case status == 400 && details.Category == "defer":
		return "QUEUE_DEFERRED"
	case status == 503 && details.Category == "unavailable":
		return "QUEUE_CHECK_UNAVAILABLE"
	}
	return ""
}
