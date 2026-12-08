package bot

import (
	"context"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"sync"
	"time"
)

// PluginHTTPRequest mirrors sdk/plugin-go.HTTPRequest.
type PluginHTTPRequest struct {
	Method  string            `json:"method"`
	Path    string            `json:"path"`
	Query   string            `json:"query,omitempty"`
	Headers map[string]string `json:"headers,omitempty"`
	BodyB64 string            `json:"body_b64,omitempty"`
}

// PluginHTTPResponse mirrors sdk/plugin-go.HTTPResponse.
type PluginHTTPResponse struct {
	Status  int               `json:"status"`
	Headers map[string]string `json:"headers,omitempty"`
	BodyB64 string            `json:"body_b64,omitempty"`
}

// PluginEventEnvelope mirrors sdk/plugin-go.EventEnvelope.
type PluginEventEnvelope struct {
	DeliveryID string          `json:"delivery_id,omitempty"`
	EventType  string          `json:"event_type"`
	Timestamp  int64           `json:"timestamp"`
	Payload    json.RawMessage `json:"payload"`
}

// PluginTickRequest mirrors sdk/plugin-go.TickRequest.
type PluginTickRequest struct {
	TickName string `json:"tick_name"`
	NowUnix  int64  `json:"now_unix"`
}

// PluginActionRequest mirrors sdk/plugin-go.ActionRequest.
type PluginActionRequest struct {
	ActionID string          `json:"action_id"`
	Params   json.RawMessage `json:"params,omitempty"`
}

// PluginActionResponse mirrors sdk/plugin-go.ActionResponse.
type PluginActionResponse struct {
	OK         bool            `json:"ok"`
	MessageKey string          `json:"message_key,omitempty"`
	Data       json.RawMessage `json:"data,omitempty"`
	Error      string          `json:"error,omitempty"`
}

// WASMPlugin coordinates the Bot, MiniAppHandler, HostAPIBackend, and WASMTelegramClient
// for all 5 WASM exports: handle_http, on_event, on_tick, on_action, on_config_changed.
type WASMPlugin struct {
	platform HostPlatform
	backend  *HostAPIBackend
	tg       *WASMTelegramClient
	bot      *Bot
	miniApp  *MiniAppHandler

	mu         sync.Mutex
	configured bool
}

// NewWASMPlugin constructs a WASMPlugin backed by platform.
func NewWASMPlugin(platform HostPlatform) (*WASMPlugin, error) {
	backend := NewHostAPIBackend(platform)
	tg := NewWASMTelegramClient("", platform)
	b, err := New(Config{
		Telegram: tg,
		Backend:  backend,
		Now: func() time.Time {
			return time.Unix(platform.NowUnix(), 0).UTC()
		},
	})
	if err != nil {
		return nil, err
	}
	miniApp := NewMiniAppHandler(platform, backend, b)
	return &WASMPlugin{
		platform: platform,
		backend:  backend,
		tg:       tg,
		bot:      b,
		miniApp:  miniApp,
	}, nil
}

// Bot returns the underlying Bot instance (primarily for testing).
func (p *WASMPlugin) Bot() *Bot {
	return p.bot
}

// EnsureConfigured loads the latest config from KV (or /api/plugin/v1/self/config)
// into this WASM instance if not yet loaded.
func (p *WASMPlugin) EnsureConfigured(ctx context.Context) error {
	p.mu.Lock()
	already := p.configured
	p.mu.Unlock()
	if already {
		return nil
	}

	cfg, err := p.backend.LoadCachedConfig(ctx)
	if err != nil {
		return err
	}
	p.applyPluginConfig(cfg)
	return nil
}

func (p *WASMPlugin) applyPluginConfig(cfg PluginConfigData) {
	rc := cfg.ToRuntimeConfig()
	p.tg.SetBaseURL(rc.APIBaseURL)
	p.bot.ApplyRuntimeConfig(rc)
	p.mu.Lock()
	p.configured = true
	p.mu.Unlock()
}

// OnConfigChanged handles the on_config_changed WASM export.
func (p *WASMPlugin) OnConfigChanged(ctx context.Context, rawConfig []byte) error {
	var cfg PluginConfigData
	if len(rawConfig) > 0 {
		if err := json.Unmarshal(rawConfig, &cfg); err != nil {
			return err
		}
	}
	if err := p.backend.SaveCachedConfig(ctx, cfg); err != nil {
		p.platform.Log("warn", "failed to cache plugin config in KV", map[string]any{"error": err.Error()})
	}
	p.applyPluginConfig(cfg)

	rc := cfg.ToRuntimeConfig()
	if rc.BotToken != "" {
		hasMiniApp := strings.HasPrefix(rc.MiniAppURL, "https://")
		zhCmds := defaultMenuCommands("zh-CN", hasMiniApp)
		enCmds := defaultMenuCommands("en", hasMiniApp)
		_ = p.tg.SetMyCommands(ctx, rc.BotToken, "", zhCmds)
		_ = p.tg.SetMyCommands(ctx, rc.BotToken, "zh", zhCmds)
		_ = p.tg.SetMyCommands(ctx, rc.BotToken, "en", enCmds)
		_ = p.tg.SetChatMenuButton(ctx, rc.BotToken, "", "")
	}
	return nil
}

// HandleHTTP handles the handle_http WASM export.
func (p *WASMPlugin) HandleHTTP(ctx context.Context, req PluginHTTPRequest) PluginHTTPResponse {
	_ = p.EnsureConfigured(ctx)

	switch {
	case req.Method == "GET" && req.Path == "/healthz":
		configured, mode := p.bot.StatusSnapshot()
		return jsonResp(200, map[string]any{
			"status":     "ok",
			"plugin":     "telegram-bot",
			"configured": configured,
			"mode":       mode,
		})

	case req.Method == "POST" && (req.Path == "/hooks/telegram/webhook" || req.Path == "/telegram/webhook"):
		return p.handleWebhook(ctx, req)

	case strings.HasPrefix(req.Path, tgAppAPIPrefix):
		return p.miniApp.Handle(ctx, req)

	case req.Method == "GET" && req.Path == "/status":
		return p.handleMailboxStatus(ctx, req)

	case req.Method == "GET" && req.Path == "/widget":
		return p.handleMailboxWidget(ctx, req)

	case req.Method == "POST" && req.Path == "/link-code":
		return p.handleMailboxLinkCode(ctx, req)

	case req.Method == "POST" && req.Path == "/unlink":
		return p.handleMailboxUnlinkAll(ctx, req)

	case req.Method == "DELETE" && strings.HasPrefix(req.Path, "/links/"):
		return p.handleMailboxUnlink(ctx, req)

	case req.Method == "GET" && req.Path == "/preferences":
		return p.handleGetMailboxPreferences(ctx, req)

	case (req.Method == "PATCH" || req.Method == "PUT") && req.Path == "/preferences":
		return p.handleMailboxPreferences(ctx, req)
	}

	return jsonResp(404, map[string]string{"error": "NOT_FOUND"})
}

func mailboxIDFromHeaders(headers map[string]string) int64 {
	raw := strings.TrimSpace(headerIgnoreCase(headers, "X-Urmail-Mailbox-ID"))
	if raw == "" {
		return 0
	}
	id, err := strconv.ParseInt(raw, 10, 64)
	if err != nil || id <= 0 {
		return 0
	}
	return id
}

func (p *WASMPlugin) handleMailboxWidget(ctx context.Context, req PluginHTTPRequest) PluginHTTPResponse {
	mailboxID := mailboxIDFromHeaders(req.Headers)
	if mailboxID <= 0 {
		return jsonResp(401, map[string]string{"error": "mailbox authorization required"})
	}
	configured, _ := p.bot.StatusSnapshot()
	cfg, _ := p.backend.LoadCachedConfig(ctx)
	dctx, err := p.backend.GetDispatchContext(ctx, "", "", "", mailboxID)
	var bindings []MailboxBinding
	if err == nil {
		bindings = dctx.MailboxBindings
	}
	value := "Not Linked"
	badge := "Unlinked"
	if !configured {
		badge = "Unconfigured"
	}
	subtitle := "Link your Telegram account"
	if cfg.BotUsername != "" {
		subtitle = "@" + strings.TrimPrefix(cfg.BotUsername, "@")
	}
	if len(bindings) > 0 {
		value = "Linked"
		badge = "Connected"
		if bindings[0].TelegramUsername != "" {
			value = "@" + strings.TrimPrefix(bindings[0].TelegramUsername, "@")
		}
	}
	return jsonResp(200, map[string]any{
		"value":        value,
		"subtitle":     subtitle,
		"badge":        badge,
		"action_route": "/workspace/settings?tab=plugin:telegram-bot",
	})
}

func (p *WASMPlugin) handleMailboxUnlinkAll(ctx context.Context, req PluginHTTPRequest) PluginHTTPResponse {
	mailboxID := mailboxIDFromHeaders(req.Headers)
	if mailboxID <= 0 {
		return jsonResp(401, map[string]string{"error": "mailbox authorization required"})
	}
	dctx, err := p.backend.GetDispatchContext(ctx, "", "", "", mailboxID)
	if err != nil {
		return jsonResp(500, map[string]string{"error": err.Error()})
	}
	unlinked := 0
	for _, b := range dctx.MailboxBindings {
		if b.MailboxID == mailboxID && b.ID > 0 {
			if err := p.backend.DeleteLink(ctx, b.ID); err != nil {
				return jsonResp(500, map[string]string{"error": err.Error()})
			}
			unlinked++
		}
	}
	return jsonResp(200, map[string]any{"ok": true, "unlinked": unlinked})
}

func (p *WASMPlugin) handleGetMailboxPreferences(ctx context.Context, req PluginHTTPRequest) PluginHTTPResponse {
	mailboxID := mailboxIDFromHeaders(req.Headers)
	if mailboxID <= 0 {
		return jsonResp(401, map[string]string{"error": "mailbox authorization required"})
	}
	prefs, err := p.backend.GetTelegramMailboxPrefs(ctx, mailboxID)
	if err != nil {
		return jsonResp(500, map[string]string{"error": err.Error()})
	}
	return jsonResp(200, prefs)
}

func (p *WASMPlugin) handleMailboxStatus(ctx context.Context, req PluginHTTPRequest) PluginHTTPResponse {
	mailboxID := mailboxIDFromHeaders(req.Headers)
	if mailboxID <= 0 {
		return jsonResp(401, map[string]string{"error": "mailbox authorization required"})
	}
	configured, mode := p.bot.StatusSnapshot()
	cfg, _ := p.backend.LoadCachedConfig(ctx)
	dctx, err := p.backend.GetDispatchContext(ctx, "", "", "", mailboxID)
	var bindings []MailboxBinding
	if err == nil {
		bindings = dctx.MailboxBindings
	}
	prefs, _ := p.backend.GetTelegramMailboxPrefs(ctx, mailboxID)
	return jsonResp(200, map[string]any{
		"configured":   configured,
		"mode":         mode,
		"bot_username": cfg.BotUsername,
		"links":        bindings,
		"preferences":  prefs,
	})
}

func (p *WASMPlugin) handleMailboxLinkCode(ctx context.Context, req PluginHTTPRequest) PluginHTTPResponse {
	mailboxID := mailboxIDFromHeaders(req.Headers)
	if mailboxID <= 0 {
		return jsonResp(401, map[string]string{"error": "mailbox authorization required"})
	}
	res, err := p.backend.CreateBindToken(ctx, mailboxID)
	if err != nil {
		return jsonResp(502, map[string]string{"error": err.Error()})
	}
	cfg, _ := p.backend.LoadCachedConfig(ctx)
	deepLink := ""
	if cfg.BotUsername != "" {
		deepLink = "https://t.me/" + strings.TrimPrefix(cfg.BotUsername, "@") + "?start=bind_" + res.Token
	}
	return jsonResp(200, map[string]any{
		"code":               res.Token,
		"bot_username":       cfg.BotUsername,
		"deep_link":          deepLink,
		"expires_in_seconds": res.ExpiresInSeconds,
		"expires_at":         res.ExpiresAt,
	})
}

func (p *WASMPlugin) handleMailboxUnlink(ctx context.Context, req PluginHTTPRequest) PluginHTTPResponse {
	mailboxID := mailboxIDFromHeaders(req.Headers)
	if mailboxID <= 0 {
		return jsonResp(401, map[string]string{"error": "mailbox authorization required"})
	}
	idStr := strings.TrimSpace(strings.TrimPrefix(req.Path, "/links/"))
	linkID, err := strconv.ParseInt(idStr, 10, 64)
	if err != nil || linkID <= 0 {
		return jsonResp(400, map[string]string{"error": "invalid link id"})
	}
	dctx, err := p.backend.GetDispatchContext(ctx, "", "", "", mailboxID)
	if err != nil {
		return jsonResp(500, map[string]string{"error": err.Error()})
	}
	owned := false
	for _, b := range dctx.MailboxBindings {
		if b.ID == linkID && b.MailboxID == mailboxID {
			owned = true
			break
		}
	}
	if !owned {
		return jsonResp(403, map[string]string{"error": "forbidden link access"})
	}
	if err := p.backend.DeleteLink(ctx, linkID); err != nil {
		return jsonResp(500, map[string]string{"error": err.Error()})
	}
	return jsonResp(200, map[string]any{"ok": true})
}

func (p *WASMPlugin) handleMailboxPreferences(ctx context.Context, req PluginHTTPRequest) PluginHTTPResponse {
	mailboxID := mailboxIDFromHeaders(req.Headers)
	if mailboxID <= 0 {
		return jsonResp(401, map[string]string{"error": "mailbox authorization required"})
	}
	var patch map[string]any
	if err := decodeJSONBody(req.BodyB64, &patch); err != nil {
		return jsonResp(400, map[string]string{"error": "invalid json"})
	}
	updated, err := p.backend.UpdateTelegramMailboxPrefs(ctx, mailboxID, patch)
	if err != nil {
		return jsonResp(500, map[string]string{"error": err.Error()})
	}
	return jsonResp(200, map[string]any{"preferences": updated})
}

func (p *WASMPlugin) handleWebhook(ctx context.Context, req PluginHTTPRequest) PluginHTTPResponse {
	if secret := p.bot.currentWebhookSecret(); secret != "" {
		got := headerIgnoreCase(req.Headers, "X-Telegram-Bot-Api-Secret-Token")
		if !constantTimeEqualStr(got, secret) {
			return jsonResp(401, map[string]string{"error": "UNAUTHORIZED"})
		}
	}
	var upd TelegramUpdate
	if err := decodeJSONBody(req.BodyB64, &upd); err != nil {
		return jsonResp(400, map[string]string{"error": "INVALID_UPDATE"})
	}
	if err := p.bot.HandleUpdate(ctx, upd); err != nil {
		p.platform.Log("error", "failed to handle telegram webhook update", map[string]any{
			"update_id": upd.UpdateID,
			"error":     err.Error(),
		})
		return jsonResp(500, map[string]string{"error": err.Error()})
	}
	return jsonResp(200, map[string]any{"ok": true})
}

// OnEvent handles the on_event WASM export.
func (p *WASMPlugin) OnEvent(ctx context.Context, env PluginEventEnvelope) error {
	if err := p.EnsureConfigured(ctx); err != nil {
		return err
	}
	if strings.TrimSpace(env.EventType) == "" {
		return fmt.Errorf("missing event_type")
	}
	ts := time.Unix(env.Timestamp, 0).UTC()
	if env.Timestamp <= 0 {
		ts = time.Unix(p.platform.NowUnix(), 0).UTC()
	}
	ev := EventEnvelope{
		ID:         env.DeliveryID,
		Type:       env.EventType,
		TenantID:   "1",
		OccurredAt: ts,
		Data:       env.Payload,
	}
	if err := p.bot.HandleEvent(ctx, ev); err != nil {
		return err
	}
	if env.DeliveryID != "" {
		_ = p.backend.AckEvent(ctx, env.DeliveryID)
	}
	return nil
}

// OnTick handles the on_tick WASM export.
func (p *WASMPlugin) OnTick(ctx context.Context, req PluginTickRequest) error {
	if req.TickName != "poll_updates" {
		return nil
	}
	if err := p.EnsureConfigured(ctx); err != nil {
		return err
	}
	configured, mode := p.bot.StatusSnapshot()
	if !configured || mode != ModePolling {
		return nil
	}
	botToken := p.bot.currentBotToken()
	if botToken == "" {
		return nil
	}

	var offset int64
	if raw, ok, err := p.platform.KVGet(ctx, kvPollOffsetKey); err == nil && ok {
		if v, err := strconv.ParseInt(strings.TrimSpace(string(raw)), 10, 64); err == nil {
			offset = v
		}
	}

	updates, err := p.tg.GetUpdates(ctx, botToken, offset, 25)
	if err != nil {
		return err
	}
	if len(updates) == 0 {
		return nil
	}

	newOffset := offset
	for _, upd := range updates {
		if upd.UpdateID >= newOffset {
			newOffset = upd.UpdateID + 1
		}
		if err := p.bot.HandleUpdate(ctx, upd); err != nil {
			p.platform.Log("error", "failed to handle polled update", map[string]any{
				"update_id": upd.UpdateID,
				"error":     err.Error(),
			})
		}
	}
	if newOffset > offset {
		_ = p.platform.KVPut(ctx, kvPollOffsetKey, []byte(strconv.FormatInt(newOffset, 10)), 0)
	}
	return nil
}

// OnAction handles the on_action WASM export.
func (p *WASMPlugin) OnAction(ctx context.Context, req PluginActionRequest) PluginActionResponse {
	if err := p.EnsureConfigured(ctx); err != nil {
		return PluginActionResponse{OK: false, Error: err.Error()}
	}

	switch req.ActionID {
	case "test", "test_connection":
		rc, err := p.backend.GetRuntimeConfig(ctx)
		if err != nil {
			return PluginActionResponse{OK: false, Error: err.Error()}
		}
		if strings.TrimSpace(rc.BotToken) == "" {
			return PluginActionResponse{
				OK:         false,
				MessageKey: "plugin.telegram.action.test.missing_token",
				Error:      "bot_token is not configured",
			}
		}
		me, err := p.tg.GetMe(ctx, rc.BotToken)
		if err != nil {
			return PluginActionResponse{
				OK:         false,
				MessageKey: "plugin.telegram.action.test.failed",
				Error:      err.Error(),
			}
		}
		if rc.Mode == ModeWebhook && rc.WebhookURL != "" {
			if err := p.tg.SetWebhook(ctx, rc.BotToken, rc.WebhookURL, rc.WebhookSecret); err != nil {
				return PluginActionResponse{
					OK:         false,
					MessageKey: "plugin.telegram.action.test.webhook_failed",
					Error:      err.Error(),
				}
			}
		} else if rc.Mode == ModePolling {
			if err := p.tg.DeleteWebhook(ctx, rc.BotToken); err != nil {
				return PluginActionResponse{
					OK:         false,
					MessageKey: "plugin.telegram.action.test.webhook_failed",
					Error:      err.Error(),
				}
			}
		}
		data, _ := json.Marshal(map[string]any{
			"bot_id":       me.ID,
			"bot_username": me.Username,
			"first_name":   me.FirstName,
			"mode":         rc.Mode,
			"webhook_url":  rc.WebhookURL,
		})
		return PluginActionResponse{
			OK:         true,
			MessageKey: "plugin.telegram.action.test.ok",
			Data:       data,
		}

	default:
		return PluginActionResponse{
			OK:    false,
			Error: fmt.Sprintf("unknown action: %s", req.ActionID),
		}
	}
}
