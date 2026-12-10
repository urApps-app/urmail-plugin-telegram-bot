package bot

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
)

// PluginHTTPRequest mirrors sdk/plugin-go.HTTPRequest.
//
// Path is relative to the plugin namespace (e.g. "/webhook" for the external
// URL "/_plugin/telegram-bot/webhook"). BasePath is the external namespace
// prefix ("/_plugin/telegram-bot"); it is empty for host-internal calls (the
// mailbox bridge), which carry host-authenticated X-Urmail-* identity headers.
//
// Header contract: for public routes the host forwards only a fixed allowlist
// (Content-Type, Content-Length, Accept, Accept-Language, User-Agent,
// X-Request-Id, If-None-Match, If-Modified-Since, Range, Origin, Referer).
// Cookie, Authorization, X-Forwarded-* and X-Urmail-* never reach the plugin on
// public routes, so no public route may depend on them.
type PluginHTTPRequest struct {
	Method   string            `json:"method"`
	Path     string            `json:"path"`
	BasePath string            `json:"base_path,omitempty"`
	Query    string            `json:"query,omitempty"`
	Headers  map[string]string `json:"headers,omitempty"`
	BodyB64  string            `json:"body_b64,omitempty"`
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

// PluginLifecycleRequest mirrors sdk/plugin-go.LifecycleEventRequest.
type PluginLifecycleRequest struct {
	Event     string `json:"event"`
	PurgeData bool   `json:"purge_data,omitempty"`
	Timestamp int64  `json:"timestamp"`
}

// PluginLifecycleResponse mirrors sdk/plugin-go.LifecycleEventResponse.
type PluginLifecycleResponse struct {
	OK    bool   `json:"ok"`
	Error string `json:"error,omitempty"`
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

	mu                 sync.Mutex
	configured         bool
	lastConfigLoadUnix int64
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
	now := p.platform.NowUnix()
	p.mu.Lock()
	fresh := p.configured && (now-p.lastConfigLoadUnix) < 30
	p.mu.Unlock()
	if fresh {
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
	now := p.platform.NowUnix()
	p.mu.Lock()
	p.configured = true
	p.lastConfigLoadUnix = now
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
	return nil
}

// HandleHTTP handles the handle_http WASM export.
//
// Public (external) routes are declared in manifest.json and matched by the
// host on the plugin-relative path:
//
//	POST /webhook[/<secret>]  Telegram webhook
//	GET  /app                 Mini App static page (served by the host)
//	*    /app/api/...         Mini App API (session token, see miniapp.go)
//
// Every other path (/status, /widget, /preferences, /links/..., /link-code,
// /unlink) is only reachable through the host-internal mailbox bridge, which
// sets X-Urmail-Mailbox-ID after authenticating the mailbox session.
func (p *WASMPlugin) HandleHTTP(ctx context.Context, req PluginHTTPRequest) PluginHTTPResponse {
	_ = p.EnsureConfigured(ctx)
	if req.Query == "" {
		req.Query = rawQueryFromPath(req)
	}
	pathOnly := relativeRequestPath(req)
	req.Path = pathOnly

	switch {
	case req.Method == "GET" && pathOnly == "/healthz":
		configured, mode := p.bot.StatusSnapshot()
		return jsonResp(200, map[string]any{
			"status":     "ok",
			"plugin":     "telegram-bot",
			"configured": configured,
			"mode":       mode,
		})

	case req.Method == "POST" && underPath(pathOnly, routeWebhook):
		return p.handleWebhook(ctx, req, strings.TrimPrefix(strings.TrimPrefix(pathOnly, routeWebhook), "/"))

	case underPath(pathOnly, routeAppAPI):
		return p.miniApp.Handle(ctx, req)

	case req.Method == "GET" && pathOnly == "/status":
		return p.handleMailboxStatus(ctx, req)

	case req.Method == "GET" && pathOnly == "/widget":
		return p.handleMailboxWidget(ctx, req)

	case req.Method == "POST" && pathOnly == "/link-code":
		return p.handleMailboxLinkCode(ctx, req)

	case req.Method == "POST" && pathOnly == "/bind-info":
		return p.handleMailboxBindInfo(ctx, req)

	case req.Method == "POST" && pathOnly == "/unlink":
		return p.handleMailboxUnlinkAll(ctx, req)

	case req.Method == "DELETE" && strings.HasPrefix(pathOnly, "/links/"):
		return p.handleMailboxUnlink(ctx, req)

	case req.Method == "GET" && pathOnly == "/preferences":
		return p.handleGetMailboxPreferences(ctx, req)

	case (req.Method == "PATCH" || req.Method == "PUT") && pathOnly == "/preferences":
		return p.handleMailboxPreferences(ctx, req)
	}

	return jsonResp(404, map[string]string{"error": "NOT_FOUND"})
}

// Plugin-relative route paths (manifest routes[].path) and the external
// namespace prefix. The prefix is fixed by plugin id; req.BasePath is preferred
// when the host supplies it.
const (
	DefaultBasePath = "/_plugin/telegram-bot"
	routeWebhook    = "/webhook"
	routeApp        = "/app"
	routeAppAPI     = "/app/api"
)

// underPath reports whether p equals prefix or is a sub-path of it.
func underPath(p, prefix string) bool {
	return p == prefix || strings.HasPrefix(p, prefix+"/")
}

// relativeRequestPath returns the query-less, plugin-relative request path.
// Hosts pass relative paths; as a hedge, a leading BasePath is stripped.
func relativeRequestPath(req PluginHTTPRequest) string {
	p, _, _ := strings.Cut(req.Path, "?")
	if base := strings.TrimRight(strings.TrimSpace(req.BasePath), "/"); base != "" && underPath(p, base) {
		p = strings.TrimPrefix(p, base)
	}
	if p == "" {
		p = "/"
	}
	return p
}

func rawQueryFromPath(req PluginHTTPRequest) string {
	if _, after, ok := strings.Cut(req.Path, "?"); ok {
		return after
	}
	return ""
}

var basePathPattern = regexp.MustCompile(`^/_plugin/[A-Za-z0-9._~-]+$`)

// basePathFor returns the external namespace prefix for req.
func basePathFor(req PluginHTTPRequest) string {
	base := strings.TrimRight(strings.TrimSpace(req.BasePath), "/")
	if basePathPattern.MatchString(base) {
		return base
	}
	return DefaultBasePath
}

// mailboxIDFromHeaders reads the mailbox identity set by the host-internal
// mailbox bridge (after it authenticated the mailbox session and stripped any
// client-supplied X-Urmail-* headers). It must only be used by handlers that
// are NOT declared as public routes; the host removes X-Urmail-* from public
// route requests, so a forged header can never satisfy it there.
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

type widgetConfig struct {
	HideWhenLinked bool `json:"hide_when_linked"`
}

func parseWidgetConfig(req PluginHTTPRequest) widgetConfig {
	rawQuery := req.Query
	if rawQuery == "" {
		if _, after, ok := strings.Cut(req.Path, "?"); ok {
			rawQuery = after
		}
	}
	if rawQuery == "" {
		return widgetConfig{}
	}
	vals, err := url.ParseQuery(rawQuery)
	if err != nil {
		return widgetConfig{}
	}
	rawCfg := strings.TrimSpace(vals.Get("config"))
	if rawCfg == "" {
		return widgetConfig{}
	}
	var cfg widgetConfig
	if err := json.Unmarshal([]byte(rawCfg), &cfg); err != nil {
		return widgetConfig{}
	}
	return cfg
}

const telegramSettingsRoute = "/workspace/settings?tab=plugin:telegram-bot"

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
	wcfg := parseWidgetConfig(req)
	if wcfg.HideWhenLinked && len(bindings) > 0 {
		return jsonResp(200, map[string]any{
			"visible": false,
		})
	}

	if len(bindings) == 0 {
		badgeKey := "plugin.telegram-bot.widget.badge.unlinked"
		emptyTitleKey := "plugin.telegram-bot.widget.empty.title"
		emptyDescKey := "plugin.telegram-bot.widget.empty.description"
		if !configured {
			badgeKey = "plugin.telegram-bot.widget.badge.unconfigured"
			emptyTitleKey = "plugin.telegram-bot.widget.empty.unconfigured_title"
			emptyDescKey = "plugin.telegram-bot.widget.empty.unconfigured_desc"
		}
		return jsonResp(200, map[string]any{
			"badge_key":     badgeKey,
			"badge_variant": "secondary",
			"empty": map[string]any{
				"title_key":        emptyTitleKey,
				"description_key":  emptyDescKey,
				"action_label_key": "plugin.telegram-bot.widget.empty.action",
				"action_route":     telegramSettingsRoute,
			},
		})
	}

	botItem := map[string]any{
		"id":        "bot",
		"label_key": "plugin.telegram-bot.widget.item.bot",
		"status":    "ok",
	}
	if !configured {
		botItem["status"] = "warn"
		botItem["meta_key"] = "plugin.telegram-bot.widget.badge.unconfigured"
	} else if uname := strings.TrimPrefix(strings.TrimSpace(cfg.BotUsername), "@"); uname != "" {
		botItem["meta_key"] = "plugin.telegram-bot.widget.item.bot_handle"
		botItem["meta_params"] = map[string]any{"username": uname}
	} else {
		botItem["meta_key"] = "plugin.telegram-bot.widget.item.bot_active"
	}

	primary := bindings[0]
	accountItem := map[string]any{
		"id":        "account",
		"label_key": "plugin.telegram-bot.widget.item.account",
		"status":    "ok",
	}
	if uname := strings.TrimPrefix(strings.TrimSpace(primary.TelegramUsername), "@"); uname != "" {
		accountItem["meta_key"] = "plugin.telegram-bot.widget.item.account_handle"
		accountItem["meta_params"] = map[string]any{"username": uname}
	} else {
		accountItem["meta_key"] = "plugin.telegram-bot.widget.item.account_chat_id"
		accountItem["meta_params"] = map[string]any{"chat_id": primary.TelegramChatID}
	}

	notifItem := map[string]any{
		"id":        "notifications",
		"label_key": "plugin.telegram-bot.widget.item.notifications",
		"status":    "ok",
		"meta_key":  "plugin.telegram-bot.widget.item.notifications_on",
	}
	if !primary.NotifyEnabled {
		notifItem["status"] = "idle"
		notifItem["meta_key"] = "plugin.telegram-bot.widget.item.notifications_paused"
	}

	return jsonResp(200, map[string]any{
		"badge_key":        "plugin.telegram-bot.widget.badge.connected",
		"badge_variant":    "success",
		"items":            []map[string]any{botItem, accountItem, notifItem},
		"action_route":     telegramSettingsRoute,
		"action_label_key": "plugin.telegram-bot.widget.action.manage",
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
	out := map[string]any{
		"configured":   configured,
		"mode":         mode,
		"bot_username": cfg.BotUsername,
		"links":        bindings,
		"preferences":  prefs,
	}
	// Presentation data supplied by the plugin so the core/frontend stay
	// generic: a plain chat link (no token) and a short usage hint.
	if link := botChatURL(cfg.BotUsername, ""); link != "" {
		out["deep_link_url"] = link
	}
	out["bind_hint"] = bindHint(cfg.BotUsername)
	return jsonResp(200, out)
}

// bindTokenPattern bounds what /bind-info will echo back into a URL: the core
// mints lowercase-hex tokens, so anything else is rejected rather than escaped.
var bindTokenPattern = regexp.MustCompile(`^[A-Za-z0-9_-]{8,128}$`)

// botUsernamePattern matches a Telegram bot handle without the leading "@".
var botUsernamePattern = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_]{3,31}$`)

// botChatURL builds the t.me link for the configured bot. With a non-empty
// bindToken it is a deep link that starts the bind flow (/start bind_<token>).
// It returns "" when no valid bot username is configured.
func botChatURL(botUsername, bindToken string) string {
	uname := strings.TrimPrefix(strings.TrimSpace(botUsername), "@")
	if !botUsernamePattern.MatchString(uname) {
		return ""
	}
	link := "https://t.me/" + uname
	if bindToken != "" {
		link += "?start=bind_" + url.QueryEscape(bindToken)
	}
	return link
}

func bindHint(botUsername string) string {
	uname := strings.TrimPrefix(strings.TrimSpace(botUsername), "@")
	if botUsernamePattern.MatchString(uname) {
		return "Open @" + uname + " in Telegram and send /bind <token>, or use the deep link."
	}
	return "Open the Telegram bot and send /bind <token>."
}

// handleMailboxBindInfo answers the core's POST /bind-info RPC: given a freshly
// minted bind token it returns how to present it (deep link, command, hint).
// Only reachable through the host-internal mailbox bridge/call path.
func (p *WASMPlugin) handleMailboxBindInfo(ctx context.Context, req PluginHTTPRequest) PluginHTTPResponse {
	if mailboxIDFromHeaders(req.Headers) <= 0 {
		return jsonResp(401, map[string]string{"error": "mailbox authorization required"})
	}
	var in struct {
		Token string `json:"token"`
	}
	if err := decodeJSONBody(req.BodyB64, &in); err != nil {
		return jsonResp(400, map[string]string{"error": "invalid body"})
	}
	token := strings.TrimSpace(in.Token)
	if !bindTokenPattern.MatchString(token) {
		return jsonResp(400, map[string]string{"error": "invalid token"})
	}
	cfg, _ := p.backend.LoadCachedConfig(ctx)
	out := map[string]any{
		"bind_command": "/bind " + token,
		"bind_hint":    bindHint(cfg.BotUsername),
	}
	if link := botChatURL(cfg.BotUsername, token); link != "" {
		out["deep_link_url"] = link
	}
	return jsonResp(200, out)
}

func (p *WASMPlugin) handleMailboxLinkCode(_ context.Context, req PluginHTTPRequest) PluginHTTPResponse {
	mailboxID := mailboxIDFromHeaders(req.Headers)
	if mailboxID <= 0 {
		return jsonResp(401, map[string]string{"error": "mailbox authorization required"})
	}
	return jsonResp(403, map[string]any{
		"code":            "BIND_TOKEN_USER_AUTH_REQUIRED",
		"error":           "bind tokens must be issued by user-authenticated /api/v1/mailbox/connected-apps/telegram-bot/bind-token",
		"action_endpoint": "/api/v1/mailbox/connected-apps/telegram-bot/bind-token",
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

// handleWebhook authenticates a Telegram update. The host strips every header
// outside its allowlist (including X-Telegram-Bot-Api-Secret-Token), so the
// webhook URL registered with Telegram embeds the secret as the last path
// segment (/webhook/<secret>). The header is still honoured when a host (or a
// reverse proxy in front of a self-hosted runtime) forwards it.
func (p *WASMPlugin) handleWebhook(ctx context.Context, req PluginHTTPRequest, urlSecret string) PluginHTTPResponse {
	if err := p.EnsureConfigured(ctx); err != nil {
		return jsonResp(503, map[string]string{"error": "BOT_NOT_CONFIGURED"})
	}
	secret := p.bot.currentWebhookSecret()
	if secret == "" {
		return jsonResp(401, map[string]string{"error": "WEBHOOK_SECRET_NOT_CONFIGURED"})
	}
	got := headerIgnoreCase(req.Headers, "X-Telegram-Bot-Api-Secret-Token")
	if !constantTimeEqualStr(urlSecret, secret) && !constantTimeEqualStr(got, secret) {
		return jsonResp(401, map[string]string{"error": "UNAUTHORIZED"})
	}
	var upd TelegramUpdate
	if err := decodeJSONBody(req.BodyB64, &upd); err != nil {
		return jsonResp(400, map[string]string{"error": "INVALID_UPDATE"})
	}
	if err := p.bot.HandleUpdate(ctx, upd); err != nil {
		// Log the real cause server-side; never echo it to the caller (the
		// webhook endpoint is public and error text can leak internals).
		p.platform.Log("error", "failed to handle telegram webhook update", map[string]any{
			"update_id": upd.UpdateID,
			"error":     err.Error(),
		})
		return jsonResp(500, map[string]string{"error": "WEBHOOK_PROCESSING_FAILED"})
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
		if rc.Mode == ModeWebhook && rc.WebhookURL == "" {
			rc.WebhookURL = p.backend.DefaultWebhookURL(ctx, rc.WebhookSecret)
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
			"webhook_url":  redactWebhookURL(rc.WebhookURL, rc.WebhookSecret),
			"mini_app_url": rc.MiniAppURL,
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

// OnActivate handles the on_activate WASM export.
func (p *WASMPlugin) OnActivate(ctx context.Context, _ PluginLifecycleRequest) error {
	if err := p.EnsureConfigured(ctx); err != nil {
		p.platform.Log("warn", "telegram-bot on_activate ensure configured failed", map[string]any{"error": err.Error()})
	}
	return nil
}

// OnDeactivate handles the on_deactivate WASM export.
// Best-effort deletes any active Telegram webhook when a bot token is configured.
func (p *WASMPlugin) OnDeactivate(ctx context.Context, _ PluginLifecycleRequest) error {
	p.bestEffortDeleteWebhook(ctx)
	return nil
}

// OnUninstall handles the on_uninstall WASM export.
// Best-effort deletes any active Telegram webhook when a bot token is configured.
func (p *WASMPlugin) OnUninstall(ctx context.Context, _ PluginLifecycleRequest) error {
	p.bestEffortDeleteWebhook(ctx)
	return nil
}

func (p *WASMPlugin) bestEffortDeleteWebhook(ctx context.Context) {
	if err := p.EnsureConfigured(ctx); err != nil {
		p.platform.Log("warn", "telegram-bot lifecycle ensure configured failed", map[string]any{"error": err.Error()})
	}
	rc, err := p.backend.GetRuntimeConfig(ctx)
	if err != nil {
		p.platform.Log("warn", "telegram-bot lifecycle get runtime config failed", map[string]any{"error": err.Error()})
		return
	}
	if strings.TrimSpace(rc.BotToken) == "" {
		return
	}
	if err := p.tg.DeleteWebhook(ctx, rc.BotToken); err != nil {
		p.platform.Log("warn", "telegram-bot lifecycle deleteWebhook failed", map[string]any{"error": err.Error()})
	}
}
