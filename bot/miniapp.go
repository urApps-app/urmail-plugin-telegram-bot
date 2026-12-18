package bot

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"mime"
	"net/url"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
)

const (
	initDataMaxAge           = 5 * time.Minute
	initDataMaxFutureSkew    = 60 * time.Second
	miniAppTokenPrefix       = "urmt_"
	miniAppSecretDomain      = "urmail-tg-miniapp-v1"
	bindConfirmDomain        = "urmail-tg-bind-confirm-v1"
	attachmentDownloadDomain = "urmail-tg-att-dl-v1"
	// miniAppTokenQueryParam carries the Mini App session token as a query
	// fallback. The Authorization bearer header is preferred: query strings
	// end up in host/proxy/CDN logs, so the header transport wins whenever the
	// host forwards it (F-cf522b9b0f). The token itself is HMAC signed and
	// short-lived.
	miniAppTokenQueryParam = "access_token"
)

var (
	ErrInvalidInitData    = errors.New("telegram-bot: invalid telegram initData")
	ErrExpiredInitData    = errors.New("telegram-bot: expired telegram initData")
	ErrInvalidMiniAppAuth = errors.New("telegram-bot: invalid mini app session token")
)

// TelegramWebAppUser represents the signed user object inside Telegram Mini App initData.
type TelegramWebAppUser struct {
	ID           int64  `json:"id"`
	Username     string `json:"username,omitempty"`
	FirstName    string `json:"first_name,omitempty"`
	LastName     string `json:"last_name,omitempty"`
	LanguageCode string `json:"language_code,omitempty"`
}

// MiniAppClaims holds signed session claims for /app/api/* endpoints.
type MiniAppClaims struct {
	TelegramUserID   int64  `json:"tg_user_id"`
	TelegramUsername string `json:"tg_username,omitempty"`
	Locale           string `json:"locale,omitempty"`
	ExpiresAt        int64  `json:"exp"`
}

// BindConfirmPayload holds signed short-lived preview state for confirming a Mini App mailbox bind.
type BindConfirmPayload struct {
	TelegramUserID int64  `json:"tg_user_id"`
	TenantID       int64  `json:"tenant_id"`
	MailboxID      int64  `json:"mailbox_id"`
	MailboxAddress string `json:"mailbox_address"`
	ExpiresAt      int64  `json:"exp"`
}

// AttachmentDownloadPayload holds a signed short-lived grant for downloading one attachment.
type AttachmentDownloadPayload struct {
	UIDValidity    uint32 `json:"uid_validity"`
	LinkID         int64  `json:"link_id"`
	TelegramUserID int64  `json:"tg_user_id"`
	MailboxID      int64  `json:"mailbox_id"`
	Folder         string `json:"folder,omitempty"`
	UID            int64  `json:"uid"`
	PartID         string `json:"part_id"`
	SignedURL      string `json:"signed_url,omitempty"`
	ExpiresAt      int64  `json:"exp"`
}

// VerifyInitData cryptographically verifies Telegram Mini App WebApp.initData
// using HMAC-SHA256("WebAppData", botToken) and checks auth_date freshness.
func VerifyInitData(initData, botToken string, now time.Time) (*TelegramWebAppUser, error) {
	token := strings.TrimSpace(botToken)
	if token == "" || strings.TrimSpace(initData) == "" {
		return nil, ErrInvalidInitData
	}
	vals, err := url.ParseQuery(initData)
	if err != nil {
		return nil, ErrInvalidInitData
	}
	hashHex := strings.ToLower(strings.TrimSpace(vals.Get("hash")))
	if hashHex == "" {
		return nil, ErrInvalidInitData
	}
	authDateRaw := strings.TrimSpace(vals.Get("auth_date"))
	authSec, err := strconv.ParseInt(authDateRaw, 10, 64)
	if err != nil || authSec <= 0 {
		return nil, ErrInvalidInitData
	}
	authTime := time.Unix(authSec, 0)
	if now.IsZero() {
		now = time.Now().UTC()
	}
	if now.Sub(authTime) > initDataMaxAge || authTime.Sub(now) > initDataMaxFutureSkew {
		return nil, ErrExpiredInitData
	}

	keys := make([]string, 0, len(vals))
	for k := range vals {
		if k == "hash" {
			continue
		}
		keys = append(keys, k)
	}
	sort.Strings(keys)

	parts := make([]string, 0, len(keys))
	for _, k := range keys {
		parts = append(parts, k+"="+vals.Get(k))
	}
	dataCheckString := strings.Join(parts, "\n")

	secretMAC := hmac.New(sha256.New, []byte("WebAppData"))
	_, _ = secretMAC.Write([]byte(token))
	secretKey := secretMAC.Sum(nil)

	checkMAC := hmac.New(sha256.New, secretKey)
	_, _ = checkMAC.Write([]byte(dataCheckString))
	expectedHex := hex.EncodeToString(checkMAC.Sum(nil))

	if len(hashHex) != len(expectedHex) || subtle.ConstantTimeCompare([]byte(expectedHex), []byte(hashHex)) != 1 {
		return nil, ErrInvalidInitData
	}

	userRaw := strings.TrimSpace(vals.Get("user"))
	if userRaw == "" {
		return nil, ErrInvalidInitData
	}
	var user TelegramWebAppUser
	if err := json.Unmarshal([]byte(userRaw), &user); err != nil || user.ID <= 0 {
		return nil, ErrInvalidInitData
	}
	user.Username = strings.TrimPrefix(strings.TrimSpace(user.Username), "@")
	return &user, nil
}

func signTokenPart(secret, domain, payload string) string {
	mac := hmac.New(sha256.New, []byte(secret))
	_, _ = mac.Write([]byte(domain + ":" + payload))
	return base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
}

// SignMiniAppToken creates a short-lived HMAC-signed bearer token for Mini App API calls.
func SignMiniAppToken(secret string, claims MiniAppClaims) (string, error) {
	if strings.TrimSpace(secret) == "" || claims.TelegramUserID <= 0 {
		return "", errors.New("telegram-bot: invalid mini app token arguments")
	}
	raw, err := json.Marshal(claims)
	if err != nil {
		return "", err
	}
	payload := base64.RawURLEncoding.EncodeToString(raw)
	sig := signTokenPart(secret, miniAppSecretDomain, payload)
	return miniAppTokenPrefix + payload + "." + sig, nil
}

// VerifyMiniAppToken validates a Mini App bearer token and checks expiration.
func VerifyMiniAppToken(secret, token string, now time.Time) (*MiniAppClaims, error) {
	if strings.TrimSpace(secret) == "" {
		return nil, ErrInvalidMiniAppAuth
	}
	trimmed := strings.TrimSpace(token)
	if !strings.HasPrefix(trimmed, miniAppTokenPrefix) {
		return nil, ErrInvalidMiniAppAuth
	}
	rest := strings.TrimPrefix(trimmed, miniAppTokenPrefix)
	payload, sig, ok := strings.Cut(rest, ".")
	if !ok || payload == "" || sig == "" {
		return nil, ErrInvalidMiniAppAuth
	}
	expected := signTokenPart(secret, miniAppSecretDomain, payload)
	if subtle.ConstantTimeCompare([]byte(expected), []byte(sig)) != 1 {
		return nil, ErrInvalidMiniAppAuth
	}
	raw, err := base64.RawURLEncoding.DecodeString(payload)
	if err != nil {
		return nil, ErrInvalidMiniAppAuth
	}
	var claims MiniAppClaims
	if err := json.Unmarshal(raw, &claims); err != nil || claims.TelegramUserID <= 0 {
		return nil, ErrInvalidMiniAppAuth
	}
	if now.IsZero() {
		now = time.Now().UTC()
	}
	if claims.ExpiresAt <= now.Unix() {
		return nil, ErrInvalidMiniAppAuth
	}
	return &claims, nil
}

// SignAttachmentDownloadToken signs a short-lived attachment download token.
func SignAttachmentDownloadToken(secret string, p AttachmentDownloadPayload) (string, error) {
	if strings.TrimSpace(secret) == "" || p.TelegramUserID <= 0 || p.MailboxID <= 0 {
		return "", errors.New("telegram-bot: invalid attachment download arguments")
	}
	raw, err := json.Marshal(p)
	if err != nil {
		return "", err
	}
	payload := base64.RawURLEncoding.EncodeToString(raw)
	sig := signTokenPart(secret, attachmentDownloadDomain, payload)
	return "urmdl_" + payload + "." + sig, nil
}

// VerifyAttachmentDownloadToken validates a signed attachment download token.
func VerifyAttachmentDownloadToken(secret, token string, now time.Time) (*AttachmentDownloadPayload, error) {
	const prefix = "urmdl_"
	if strings.TrimSpace(secret) == "" || !strings.HasPrefix(token, prefix) {
		return nil, ErrInvalidMiniAppAuth
	}
	rest := strings.TrimPrefix(token, prefix)
	payload, sig, ok := strings.Cut(rest, ".")
	if !ok || payload == "" || sig == "" {
		return nil, ErrInvalidMiniAppAuth
	}
	expected := signTokenPart(secret, attachmentDownloadDomain, payload)
	if subtle.ConstantTimeCompare([]byte(expected), []byte(sig)) != 1 {
		return nil, ErrInvalidMiniAppAuth
	}
	raw, err := base64.RawURLEncoding.DecodeString(payload)
	if err != nil {
		return nil, ErrInvalidMiniAppAuth
	}
	var out AttachmentDownloadPayload
	if err := json.Unmarshal(raw, &out); err != nil || out.TelegramUserID <= 0 {
		return nil, ErrInvalidMiniAppAuth
	}
	if now.IsZero() {
		now = time.Now().UTC()
	}
	if out.ExpiresAt <= now.Unix() {
		return nil, ErrInvalidMiniAppAuth
	}
	return &out, nil
}

// MiniAppHandler serves /app/api/* endpoints (relative to the plugin namespace) inside the WASM plugin.
type MiniAppHandler struct {
	platform HostPlatform
	backend  *HostAPIBackend
	bot      *Bot
}

// NewMiniAppHandler creates a MiniAppHandler.
func NewMiniAppHandler(platform HostPlatform, backend *HostAPIBackend, b *Bot) *MiniAppHandler {
	return &MiniAppHandler{
		platform: platform,
		backend:  backend,
		bot:      b,
	}
}

func (h *MiniAppHandler) now() time.Time {
	return time.Unix(h.platform.NowUnix(), 0).UTC()
}

func (h *MiniAppHandler) ensureSecret(ctx context.Context) (string, error) {
	if raw, ok, err := h.platform.KVGet(ctx, kvMiniAppSecretKey); err == nil && ok && len(raw) >= 16 {
		return string(raw), nil
	}
	if raw, ok, err := h.platform.KVGet(ctx, legacyMiniAppSecKey); err == nil && ok && len(raw) >= 16 {
		_ = h.platform.KVPut(ctx, kvMiniAppSecretKey, raw, 0)
		_ = h.platform.KVDelete(ctx, legacyMiniAppSecKey)
		return string(raw), nil
	}
	rnd := h.platform.RandomBytes(32)
	if len(rnd) == 0 {
		return "", errors.New("failed to generate miniapp secret")
	}
	secret := hex.EncodeToString(rnd)
	if err := h.platform.KVPut(ctx, kvMiniAppSecretKey, []byte(secret), 0); err != nil {
		return "", err
	}
	return secret, nil
}

// Handle routes /app/api/* HTTP requests (plugin-relative paths).
//
// Identity comes exclusively from (a) Telegram initData verified with an HMAC
// over the bot token (POST /auth) and (b) the plugin-signed session token that
// /auth returns. No cookie, Authorization-only or X-Urmail-* client header is
// trusted for identity.
func (h *MiniAppHandler) Handle(ctx context.Context, req PluginHTTPRequest) PluginHTTPResponse {
	rel := strings.TrimPrefix(req.Path, routeAppAPI)
	if rel == "" {
		rel = "/"
	}

	// Unauthenticated routes: POST /auth and GET /download/:token
	if req.Method == "POST" && rel == "/auth" {
		return h.handleAuth(ctx, req)
	}
	if req.Method == "GET" && strings.HasPrefix(rel, "/download/") {
		tok := strings.TrimPrefix(rel, "/download/")
		return h.handleDownloadByToken(ctx, tok)
	}

	// Require a urmt_... session token for all other /app/api/* routes.
	claims, errResp := h.authenticate(ctx, req)
	if errResp != nil {
		return *errResp
	}

	switch {
	case rel == "/preferences/app" && (req.Method == "GET" || req.Method == "PATCH"):
		return h.appPreferences(ctx, req, claims)
	case req.Method == "GET" && rel == "/me":
		return h.handleMe(ctx, claims)
	case req.Method == "GET" && rel == "/ops/status":
		return h.handleOpsStatus(ctx, claims)
	case req.Method == "GET" && rel == "/messages/unified":
		return h.handleUnifiedMessages(ctx, req, claims)
	case req.Method == "POST" && rel == "/bind/preview":
		return h.handleBindPreview(ctx, req)
	case req.Method == "POST" && rel == "/bind/confirm":
		return h.handleBindConfirm(ctx, req, claims)
	case strings.HasPrefix(rel, "/bindings/"):
		idStr := strings.TrimPrefix(rel, "/bindings/")
		if req.Method == "PATCH" {
			return h.handleUpdateBinding(ctx, req, claims, idStr)
		}
		if req.Method == "DELETE" {
			return h.handleDeleteBinding(ctx, req, claims, idStr)
		}
	case strings.HasPrefix(rel, "/mailboxes/"):
		return h.routeMailboxSubpath(ctx, req, claims, strings.TrimPrefix(rel, "/mailboxes/"))
	}

	return jsonResp(404, map[string]string{"error": "NOT_FOUND"})
}

// miniAppSessionToken extracts the session token from the Authorization
// bearer header when the host forwards it, falling back to the query string
// (access_token) only for hosts that strip request headers. The header is
// preferred so the token stays out of URL logs (F-cf522b9b0f). Mailbox/tenant
// identity headers are never consulted.
func MiniAppSessionToken(req PluginHTTPRequest) string {
	authHeader := strings.TrimSpace(headerIgnoreCase(req.Headers, "Authorization"))
	if len(authHeader) > len("bearer ") && strings.EqualFold(authHeader[:len("bearer ")], "bearer ") {
		return strings.TrimSpace(authHeader[len("bearer "):])
	}
	if q, err := url.ParseQuery(req.Query); err == nil {
		if t := strings.TrimSpace(q.Get(miniAppTokenQueryParam)); t != "" {
			return t
		}
	}
	return ""
}

func (h *MiniAppHandler) authenticate(ctx context.Context, req PluginHTTPRequest) (*MiniAppClaims, *PluginHTTPResponse) {
	token := MiniAppSessionToken(req)
	if token == "" {
		r := jsonResp(401, map[string]string{"error": "UNAUTHORIZED"})
		return nil, &r
	}
	secret, err := h.ensureSecret(ctx)
	if err != nil {
		r := jsonResp(500, map[string]string{"error": "INTERNAL_ERROR"})
		return nil, &r
	}
	claims, err := VerifyMiniAppToken(secret, token, h.now())
	if err != nil {
		r := jsonResp(401, map[string]string{"error": "UNAUTHORIZED"})
		return nil, &r
	}
	rc, err := h.backend.GetRuntimeConfig(ctx)
	if err != nil || !rc.Configured || strings.TrimSpace(rc.BotToken) == "" {
		r := jsonResp(503, map[string]string{"error": "TELEGRAM_NOT_CONFIGURED"})
		return nil, &r
	}
	return claims, nil
}

// maxMiniAppAuthBodyB64 bounds the /auth request body. The route is
// unauthenticated, so it must not decode attacker-controlled unbounded
// input before verification (F-71c43332fb). Telegram initData is a few
// KiB at most; 64 KiB decoded is generous.
const maxMiniAppAuthBodyB64 = ((64 << 10) + 2) / 3 * 4

func (h *MiniAppHandler) handleAuth(ctx context.Context, req PluginHTTPRequest) PluginHTTPResponse {
	if len(req.BodyB64) > maxMiniAppAuthBodyB64 {
		return jsonResp(400, map[string]string{"error": "INVALID_PARAMS"})
	}
	var body struct {
		InitData string `json:"init_data"`
	}
	if err := decodeJSONBody(req.BodyB64, &body); err != nil || strings.TrimSpace(body.InitData) == "" {
		return jsonResp(400, map[string]string{"error": "INVALID_PARAMS"})
	}
	rc, err := h.backend.GetRuntimeConfig(ctx)
	if err != nil || !rc.Configured || strings.TrimSpace(rc.BotToken) == "" {
		return jsonResp(503, map[string]string{"error": "TELEGRAM_NOT_CONFIGURED"})
	}
	h.bot.ApplyRuntimeConfig(rc)
	tgUser, err := VerifyInitData(body.InitData, rc.BotToken, h.now())
	if err != nil {
		return jsonResp(401, map[string]string{"error": "TELEGRAM_INIT_DATA_INVALID"})
	}
	locale := "zh-CN"
	if strings.HasPrefix(strings.ToLower(strings.TrimSpace(tgUser.LanguageCode)), "en") {
		locale = "en"
	}
	secret, err := h.ensureSecret(ctx)
	if err != nil {
		return jsonResp(500, map[string]string{"error": "INTERNAL_ERROR"})
	}
	// Short session lifetime: the query-string fallback puts the token into
	// URLs, so it must expire quickly (F-cf522b9b0f).
	exp := h.now().Add(15 * time.Minute)
	token, err := SignMiniAppToken(secret, MiniAppClaims{
		TelegramUserID:   tgUser.ID,
		TelegramUsername: tgUser.Username,
		Locale:           locale,
		ExpiresAt:        exp.Unix(),
	})
	if err != nil {
		return jsonResp(500, map[string]string{"error": "INTERNAL_ERROR"})
	}
	bindings, err := h.backend.ListMailboxes(ctx, tgUser.ID)
	if err != nil {
		bindings = []MailboxBinding{}
	}
	policy := h.backend.GetSelfContentPolicy(ctx)
	return jsonResp(200, map[string]any{
		"token":          token,
		"expires_at":     exp.Format(time.RFC3339),
		"telegram_user":  tgUser,
		"bot_username":   rc.BotUsername,
		"content_policy": policy,
		"bindings":       h.formatMiniAppBindings(ctx, bindings, policy),
		"ops_authorized": h.backend.authorizedOpsUser(ctx, tgUser.ID),
	})
}

func (h *MiniAppHandler) ensureRuntimeConfig(ctx context.Context) {
	if rc, err := h.backend.GetRuntimeConfig(ctx); err == nil {
		h.bot.ApplyRuntimeConfig(rc)
	}
}

func (h *MiniAppHandler) formatMiniAppBinding(ctx context.Context, b MailboxBinding, fallbackPolicy ContentPolicy) map[string]any {
	tid, _ := strconv.ParseInt(strings.TrimSpace(string(b.TenantID)), 10, 64)
	if tid <= 0 {
		tid = 1
	}
	senders := b.Filters.Senders
	if senders == nil {
		senders = []string{}
	}
	folders := b.Filters.Folders
	if folders == nil {
		folders = []string{}
	}
	pol := EffectiveBindingPolicy(b.ContentPolicy, fallbackPolicy)
	workspace := summaryUnknown
	if prefs, err := h.backend.GetTelegramMailboxPrefs(ctx, b.MailboxID); err == nil {
		workspace = prefs.summaryMode()
	}
	return map[string]any{
		"id":                     b.ID,
		"tenant_id":              tid,
		"mailbox_id":             b.MailboxID,
		"mailbox_address":        b.MailboxAddress,
		"telegram_chat_id":       b.TelegramChatID,
		"telegram_username":      b.TelegramUsername,
		"locale":                 b.Locale,
		"is_default":             b.IsDefault,
		"notify_enabled":         b.NotifyEnabled,
		"auto_summary_on_match":  b.AutoSummaryOnMatch,
		"summary_mode":           b.summaryMode(),
		"workspace_summary_mode": workspace,
		"content_policy":         pol,
		"delegated_scopes":       b.DelegatedScopes,
		"filters": map[string]any{
			"senders": senders,
			"folders": folders,
		},
	}
}

func (h *MiniAppHandler) formatMiniAppBindings(ctx context.Context, bindings []MailboxBinding, fallbackPolicy ContentPolicy) []map[string]any {
	out := make([]map[string]any, 0, len(bindings))
	for _, b := range bindings {
		out = append(out, h.formatMiniAppBinding(ctx, b, fallbackPolicy))
	}
	return out
}

func (h *MiniAppHandler) handleMe(ctx context.Context, claims *MiniAppClaims) PluginHTTPResponse {
	h.ensureRuntimeConfig(ctx)
	bindings, err := h.backend.ListMailboxes(ctx, claims.TelegramUserID)
	if err != nil {
		return jsonResp(500, map[string]string{"error": "BACKEND_ERROR"})
	}
	if bindings == nil {
		bindings = []MailboxBinding{}
	}
	policy := h.backend.GetSelfContentPolicy(ctx)
	return jsonResp(200, map[string]any{
		"telegram_user_id":  claims.TelegramUserID,
		"telegram_username": claims.TelegramUsername,
		"locale":            claims.Locale,
		"content_policy":    policy,
		"bindings":          h.formatMiniAppBindings(ctx, bindings, policy),
		"ops_authorized":    h.backend.authorizedOpsUser(ctx, claims.TelegramUserID),
	})
}

func (h *MiniAppHandler) handleOpsStatus(ctx context.Context, claims *MiniAppClaims) PluginHTTPResponse {
	if !h.backend.authorizedOpsUser(ctx, claims.TelegramUserID) {
		return jsonResp(403, map[string]string{"error": "UNAUTHORIZED_OPS"})
	}
	status, err := h.backend.GetOpsStatusMap(ctx)
	if err != nil {
		return mapBackendError(err)
	}
	if len(status) == 0 {
		return jsonResp(503, map[string]string{"error": "OPS_UNAVAILABLE"})
	}
	filterOpsDiagnostics(status)
	status["checked_at"] = h.now().Format(time.RFC3339)
	return jsonResp(200, status)
}

func mapHostSummaryToMiniAppItem(mbID int64, mbAddr, fallbackFolder string, m HostMailSummary) map[string]any {
	id := mbID
	if m.MailboxID > 0 {
		id = m.MailboxID
	}
	addr := mbAddr
	if m.MailboxAddress != "" {
		addr = m.MailboxAddress
	}
	fld := m.Folder
	if fld == "" {
		fld = fallbackFolder
	}
	var dateVal any
	if m.Date != nil {
		dateVal = m.Date.UTC().Format(time.RFC3339)
	} else if !m.ReceivedAt.IsZero() {
		dateVal = m.ReceivedAt.UTC().Format(time.RFC3339)
	}
	return map[string]any{
		"mailbox_id":      id,
		"mailbox_address": addr,
		"folder":          fld,
		"uid":             m.UID,
		"uid_validity":    m.UIDValidity,
		"subject":         m.Subject,
		"from":            m.From,
		"to":              strings.Join(m.To, ", "),
		"snippet":         m.Snippet,
		"unread":          !m.Seen,
		"flagged":         m.Flagged,
		"has_attachments": m.HasAttachments,
		"date":            dateVal,
	}
}

func (h *MiniAppHandler) handleUnifiedMessages(ctx context.Context, req PluginHTTPRequest, claims *MiniAppClaims) PluginHTTPResponse {
	q, _ := url.ParseQuery(req.Query)
	folder := strings.TrimSpace(q.Get("folder"))
	if folder == "" {
		folder = "INBOX"
	}
	searchQ := strings.TrimSpace(q.Get("q"))
	unreadOnly := q.Get("unread_only") == "true" || q.Get("unread_only") == "1"
	starredOnly := q.Get("starred_only") == "true" || q.Get("starred_only") == "1"
	limit := parseIntQuery(q.Get("limit"), 25, 1, 50)
	offset := parseIntQuery(q.Get("offset"), 0, 0, 10000)

	bindings, err := h.backend.ListMailboxes(ctx, claims.TelegramUserID)
	if err != nil {
		return mapBackendError(err)
	}
	type source struct {
		binding  MailboxBinding
		messages []HostMailSummary
	}
	sort.Slice(bindings, func(i, j int) bool { return bindings[i].MailboxID < bindings[j].MailboxID })
	var scope []int64
	for _, b := range bindings {
		if HasDelegatedScope(b.DelegatedScopes, ScopeMailRead) {
			scope = append(scope, b.ID, b.MailboxID)
		}
	}
	scoped, _ := json.Marshal([]any{claims.TelegramUserID, folder, searchQ, unreadOnly, starredOnly, scope})
	hash := sha256.Sum256(scoped)
	type position struct {
		Offset   int    `json:"o"`
		UID      int64  `json:"u"`
		Validity uint32 `json:"v"`
		Total    int    `json:"t"`
	}
	type continuation struct {
		Scope     string             `json:"s"`
		Positions map[int64]position `json:"p"`
	}
	cursor := continuation{Scope: hex.EncodeToString(hash[:]), Positions: map[int64]position{}}
	stale := func() PluginHTTPResponse { return jsonResp(409, map[string]string{"error": "REFRESH_REQUIRED"}) }
	token := q.Get("cursor")
	if token != "" {
		data, e := base64.RawURLEncoding.DecodeString(token)
		if e != nil || json.Unmarshal(data, &cursor) != nil || cursor.Scope != hex.EncodeToString(hash[:]) || cursor.Positions == nil || offset > 0 {
			return stale()
		}
	}
	// Legacy callers can still request their original first or second page.
	if offset+limit > 99 {
		return stale()
	}
	var sources []source
	var failed []int64
	total := 0
	more := false
	fallback := h.backend.GetSelfContentPolicy(ctx)
	for _, mb := range bindings {
		if !HasDelegatedScope(mb.DelegatedScopes, ScopeMailRead) {
			continue
		}
		pos, found := cursor.Positions[mb.MailboxID]
		if token != "" && (!found || pos.Offset < 0 || pos.Offset > pos.Total) {
			return stale()
		}
		start, n := pos.Offset, limit+offset
		// Anchor every consumed source at the last UID. An insertion, deletion
		// or UIDVALIDITY rollover invalidates the snapshot instead of skipping mail.
		if start > 0 {
			start--
			n++
		}
		res, e := h.backend.ListMessagesFull(ctx, mb.MailboxID, folder, searchQ, unreadOnly, starredOnly, n, start)
		if e != nil {
			failed = append(failed, mb.MailboxID)
			continue
		}
		if found && res.Total != pos.Total {
			return stale()
		}
		pos.Total = res.Total
		if pos.Offset > 0 {
			if len(res.Messages) == 0 || res.Messages[0].UID != pos.UID || res.Messages[0].UIDValidity != pos.Validity {
				return stale()
			}
			res.Messages = res.Messages[1:]
		}
		if len(res.Messages) > 0 {
			if found && pos.Validity != res.Messages[0].UIDValidity {
				return stale()
			}
			pos.Validity = res.Messages[0].UIDValidity
		}
		cursor.Positions[mb.MailboxID] = pos
		total += res.Total
		more = more || res.HasMore
		sources = append(sources, source{mb, res.Messages})
	}
	if len(sources) == 0 && len(failed) > 0 {
		return jsonResp(502, map[string]string{"error": "ALL_SOURCES_FAILED"})
	}
	items := make([]map[string]any, 0, limit)
	// Merge the server-ordered streams without consuming any hidden tail.
	for consumed := 0; consumed < limit+offset; consumed++ {
		best := -1
		var at time.Time
		for i, src := range sources {
			if len(src.messages) == 0 {
				continue
			}
			m := src.messages[0]
			timestamp := m.ReceivedAt
			if m.Date != nil {
				timestamp = *m.Date
			}
			if best < 0 || timestamp.After(at) {
				best = i
				at = timestamp
			}
		}
		if best < 0 {
			break
		}
		src := &sources[best]
		mb := src.binding
		m := src.messages[0]
		src.messages = src.messages[1:]
		pos := cursor.Positions[mb.MailboxID]
		pos.Offset++
		pos.UID = m.UID
		cursor.Positions[mb.MailboxID] = pos
		if consumed < offset {
			continue
		}
		item := mapHostSummaryToMiniAppItem(mb.MailboxID, mb.MailboxAddress, folder, m)
		if !EffectiveBindingPolicy(mb.ContentPolicy, fallback).AllowsFullBody() {
			item["snippet"] = ""
		}
		items = append(items, item)
	}
	for _, src := range sources {
		more = more || len(src.messages) > 0
	}
	next := ""
	if more && len(failed) == 0 && len(items) > 0 {
		data, _ := json.Marshal(cursor)
		next = base64.RawURLEncoding.EncodeToString(data)
	}
	return jsonResp(200, map[string]any{"total": total, "has_more": next != "", "next_cursor": next, "failed_mailboxes": failed, "mailboxes_count": len(bindings), "messages": items})
}

func (h *MiniAppHandler) handleBindPreview(ctx context.Context, req PluginHTTPRequest) PluginHTTPResponse {
	var body struct {
		BindToken string `json:"bind_token"`
	}
	if err := decodeJSONBody(req.BodyB64, &body); err != nil || strings.TrimSpace(body.BindToken) == "" {
		return jsonResp(400, map[string]string{"error": "INVALID_PARAMS"})
	}
	prev, err := h.backend.PreviewBindToken(ctx, strings.TrimSpace(body.BindToken))
	if err != nil {
		return jsonResp(400, map[string]string{"error": "BIND_TOKEN_INVALID"})
	}
	return jsonResp(200, map[string]any{
		"mode":            "token",
		"kind":            prev.Kind,
		"mailbox_id":      prev.MailboxID,
		"mailbox_address": prev.MailboxAddress,
		"email":           prev.Email,
		"display_name":    prev.DisplayName,
		"expires_at":      prev.ExpiresAt.Format(time.RFC3339),
	})
}

func (h *MiniAppHandler) handleBindConfirm(ctx context.Context, req PluginHTTPRequest, claims *MiniAppClaims) PluginHTTPResponse {
	var body struct {
		BindToken string `json:"bind_token"`
	}
	if err := decodeJSONBody(req.BodyB64, &body); err != nil || strings.TrimSpace(body.BindToken) == "" {
		return jsonResp(400, map[string]string{"error": "INVALID_PARAMS"})
	}
	res, err := h.backend.ConsumeBindToken(ctx, BindConsumeRequest{
		Locale:           claims.Locale,
		Token:            strings.TrimSpace(body.BindToken),
		TelegramChatID:   claims.TelegramUserID,
		TelegramUserID:   claims.TelegramUserID,
		TelegramUsername: claims.TelegramUsername,
	})
	if err != nil {
		return mapBackendError(err)
	}
	var binding map[string]any
	if mb := res.binding; mb != nil && mb.ID > 0 && mb.MailboxID > 0 && mb.TelegramChatID == claims.TelegramUserID && mb.TelegramUserID == claims.TelegramUserID {
		binding = h.formatMiniAppBinding(ctx, *mb, h.backend.GetSelfContentPolicy(ctx))
	}
	return jsonResp(200, struct {
		BindConsumeResult
		Binding map[string]any `json:"binding,omitempty"`
	}{res, binding})
}

func requestedLink(req PluginHTTPRequest) (int64, bool) {
	q, err := url.ParseQuery(req.Query)
	if err != nil {
		return 0, true
	}
	ids, found := q["link_id"]
	if len(ids) != 1 {
		return 0, found
	}
	n, err := strconv.ParseInt(ids[0], 10, 64)
	if err != nil || n <= 0 {
		return 0, true
	}
	return n, true
}

func (h *MiniAppHandler) handleUpdateBinding(ctx context.Context, req PluginHTTPRequest, claims *MiniAppClaims, idStr string) PluginHTTPResponse {
	mbID, err := strconv.ParseInt(idStr, 10, 64)
	if err != nil || mbID <= 0 {
		return jsonResp(400, map[string]string{"error": "INVALID_MAILBOX_ID"})
	}
	var body struct {
		IsDefault          *bool               `json:"is_default"`
		NotifyEnabled      *bool               `json:"notify_enabled"`
		SummaryMode        json.RawMessage     `json:"summary_mode"`
		AutoSummaryOnMatch json.RawMessage     `json:"auto_summary_on_match"`
		Filters            *NotificationFilter `json:"filters"`
	}
	if err := decodeJSONBody(req.BodyB64, &body); err != nil {
		return jsonResp(400, map[string]string{"error": "INVALID_PARAMS"})
	}
	links, err := h.backend.ListLinks(ctx, strconv.FormatInt(claims.TelegramUserID, 10))
	if err != nil {
		return mapBackendError(err)
	}
	expected, _ := requestedLink(req)
	for _, link := range links {
		if link.RevokedAt != nil || link.ID != expected {
			continue
		}
		if link.MailboxID == mbID {
			patch := map[string]any{}
			if body.IsDefault != nil {
				patch["is_active_selection"] = *body.IsDefault
			}
			// Host preferences use JSON merge. Never echo unrelated keys read
			// before a concurrent privacy change.
			prefs := map[string]any{}
			if body.NotifyEnabled != nil {
				prefs["notify_enabled"] = *body.NotifyEnabled
			}
			if body.SummaryMode != nil || body.AutoSummaryOnMatch != nil {
				var patchFields map[string]any
				if decodeJSONBody(req.BodyB64, &patchFields) != nil {
					return invalidMiniInput()
				}
				mode, err := requestedSummaryMode(patchFields, "auto_summary_on_match")
				if err != nil {
					return invalidMiniInput()
				}
				if body.SummaryMode == nil && mode == summaryOn && linkToMailboxBinding(link).summaryMode() == summaryOff {
					return jsonResp(409, map[string]string{"error": "PREFERENCES_CHANGED"})
				}
				if mode == summaryInherit {
					prefs["auto_summary_on_match"] = nil
				} else {
					prefs["auto_summary_on_match"] = mode == summaryOn
				}
			}
			if body.Filters != nil {
				prefs["filters"] = body.Filters
			}
			if len(prefs) > 0 {
				patch["preferences"] = prefs
			}
			updated, err := h.backend.PatchLink(ctx, link.ID, patch)
			if err != nil {
				return mapBackendError(err)
			}
			if updated.ID != link.ID || updated.MailboxID != mbID || updated.RevokedAt != nil {
				return jsonResp(404, map[string]string{"error": "BINDING_NOT_FOUND"})
			}
			mb := linkToMailboxBinding(updated)
			policy := h.backend.GetSelfContentPolicy(ctx)
			return jsonResp(200, map[string]any{
				"binding": h.formatMiniAppBinding(ctx, mb, policy),
			})
		}
	}
	return jsonResp(404, map[string]string{"error": "BINDING_NOT_FOUND"})
}

func (h *MiniAppHandler) handleDeleteBinding(ctx context.Context, req PluginHTTPRequest, claims *MiniAppClaims, idStr string) PluginHTTPResponse {
	mbID, err := strconv.ParseInt(idStr, 10, 64)
	if err != nil || mbID <= 0 {
		return jsonResp(400, map[string]string{"error": "INVALID_MAILBOX_ID"})
	}
	expected, _ := requestedLink(req)
	if expected <= 0 {
		return jsonResp(404, map[string]string{"error": "BINDING_NOT_FOUND"})
	}
	res, err := h.backend.Unbind(ctx, UnbindRequest{
		LinkIDs:        []int64{expected},
		TelegramChatID: claims.TelegramUserID,
		Target:         strconv.FormatInt(mbID, 10),
	})
	if err != nil {
		return mapBackendError(err)
	}
	if res.RemovedCount == 0 {
		return jsonResp(404, map[string]string{"error": "BINDING_NOT_FOUND"})
	}
	return jsonResp(200, map[string]any{"status": "ok"})
}

func (h *MiniAppHandler) routeMailboxSubpath(ctx context.Context, req PluginHTTPRequest, claims *MiniAppClaims, sub string) PluginHTTPResponse {
	// sub is "<mailbox_id>/<rest...>"
	mbStr, rest, ok := strings.Cut(sub, "/")
	if !ok {
		return jsonResp(404, map[string]string{"error": "NOT_FOUND"})
	}
	mbID, err := strconv.ParseInt(mbStr, 10, 64)
	if err != nil || mbID <= 0 {
		return jsonResp(400, map[string]string{"error": "INVALID_MAILBOX_ID"})
	}

	// Verify the Telegram user has an active binding for this mailbox.
	links, err := h.backend.ListLinks(ctx, strconv.FormatInt(claims.TelegramUserID, 10))
	if err != nil {
		return mapBackendError(err)
	}
	var activeLink *HostAccountLink
	for i := range links {
		// Never treat a revoked link as an active binding, even if a host list
		// response returns one with revoked_at set.
		if links[i].RevokedAt != nil {
			continue
		}
		if links[i].MailboxID == mbID {
			activeLink = &links[i]
			break
		}
	}
	expected, pinned := requestedLink(req)
	if activeLink == nil || activeLink.RevokedAt != nil || (pinned && activeLink.ID != expected) {
		return jsonResp(404, map[string]string{"error": "BINDING_NOT_FOUND"})
	}

	// Per-link delegated scopes and the effective content policy govern what
	// this route may return or do (F-b292fd9c5d / F-31b57add2c).
	linkBinding := linkToMailboxBinding(*activeLink)
	effectivePolicy := EffectiveBindingPolicy(linkBinding.ContentPolicy, h.backend.GetSelfContentPolicy(ctx))
	requireScope := func(scope string) *PluginHTTPResponse {
		if !HasDelegatedScope(activeLink.DelegatedScopes, scope) {
			r := jsonResp(403, map[string]string{"error": "SCOPE_NOT_DELEGATED"})
			return &r
		}
		return nil
	}

	switch {
	case req.Method == "GET" && rest == "preferences":
		if r := requireScope(ScopeMailRead); r != nil {
			return *r
		}
		prefs, err := h.backend.GetMailboxPreferences(ctx, mbID)
		if err != nil {
			return mapBackendError(err)
		}
		return jsonResp(200, prefs)
	case req.Method == "PATCH" && rest == "preferences":
		if r := requireScope(ScopeMailWrite); r != nil {
			return *r
		}
		var patch map[string]any
		if err := decodeJSONBody(req.BodyB64, &patch); err != nil {
			return jsonResp(400, map[string]string{"error": "INVALID_PARAMS"})
		}
		updated, err := h.backend.UpdateMailboxPreferences(ctx, mbID, patch)
		if err != nil {
			return mapBackendError(err)
		}
		return jsonResp(200, updated)

	case req.Method == "GET" && rest == "folders":
		if r := requireScope(ScopeMailRead); r != nil {
			return *r
		}
		folders, err := h.backend.ListFolders(ctx, mbID)
		if err != nil {
			return mapBackendError(err)
		}
		return jsonResp(200, map[string]any{"folders": folders})

	case req.Method == "GET" && rest == "messages":
		if r := requireScope(ScopeMailRead); r != nil {
			return *r
		}
		q, _ := url.ParseQuery(req.Query)
		folder := strings.TrimSpace(q.Get("folder"))
		if folder == "" {
			folder = "INBOX"
		}
		unreadOnly := q.Get("unread_only") == "true" || q.Get("unread_only") == "1"
		starredOnly := q.Get("starred_only") == "true" || q.Get("starred_only") == "1"
		res, err := h.backend.ListMessagesFull(ctx, mbID, folder, q.Get("q"), unreadOnly, starredOnly, parseIntQuery(q.Get("limit"), 25, 1, 100), parseIntQuery(q.Get("offset"), 0, 0, 10000))
		if err != nil {
			return mapBackendError(err)
		}
		mb := linkToMailboxBinding(*activeLink)
		items := make([]map[string]any, 0, len(res.Messages))
		for _, m := range res.Messages {
			item := mapHostSummaryToMiniAppItem(mb.MailboxID, mb.MailboxAddress, folder, m)
			// Snippets are mail content: only expose them when the effective
			// policy allows full-body access (X-b6c835a74c).
			if !effectivePolicy.AllowsFullBody() {
				item["snippet"] = ""
			}
			items = append(items, item)
		}
		return jsonResp(200, map[string]any{
			"mailbox_id":      mb.MailboxID,
			"mailbox_address": mb.MailboxAddress,
			"folder":          folder,
			"total":           res.Total,
			"has_more":        res.HasMore,
			"messages":        items,
		})

	case req.Method == "POST" && rest == "messages/batch-action":
		if r := requireScope(ScopeMailWrite); r != nil {
			return *r
		}
		var body struct {
			UIDValidity uint32   `json:"uid_validity"`
			Folder      string   `json:"folder"`
			UIDs        []int64  `json:"uids"`
			Action      string   `json:"action"`
			Actions     []string `json:"actions"`
		}
		if err := decodeJSONBody(req.BodyB64, &body); err != nil || len(body.UIDs) == 0 {
			return jsonResp(400, map[string]string{"error": "INVALID_PARAMS"})
		}
		if body.UIDValidity == 0 {
			return staleMessage()
		}
		actions := body.Actions
		if len(actions) == 0 && strings.TrimSpace(body.Action) != "" {
			actions = []string{strings.TrimSpace(body.Action)}
		}
		if len(actions) == 0 {
			return jsonResp(400, map[string]string{"error": "INVALID_PARAMS"})
		}
		for _, act := range actions {
			if strings.EqualFold(strings.TrimSpace(act), "delete") {
				if r := requireScope("mail:delete"); r != nil {
					return *r
				}
			}
		}
		if err := h.backend.ApplyMessageActionsWithFolder(ctx, mbID, body.Folder, body.UIDs, actions, body.UIDValidity); err != nil {
			return mapBackendError(err)
		}
		return jsonResp(200, map[string]any{"status": "ok", "count": len(body.UIDs)})

	case req.Method == "GET" && rest == "contacts":
		if r := requireScope(ScopeMailRead); r != nil {
			return *r
		}
		q, _ := url.ParseQuery(req.Query)
		contacts, err := h.backend.ListContacts(ctx, mbID, q.Get("q"), parseIntQuery(q.Get("limit"), 20, 1, 50))
		if err != nil {
			return mapBackendError(err)
		}
		if contacts == nil {
			contacts = []map[string]any{}
		}
		return jsonResp(200, map[string]any{"contacts": contacts})

	case rest == "drafts" || strings.HasPrefix(rest, "drafts/"):
		if r := requireScope(ScopeMailRead); r != nil {
			return *r
		}
		if r := requireScope(ScopeMailSend); r != nil {
			return *r
		}
		if !effectivePolicy.AllowsFullBody() || !effectivePolicy.AllowsSend() {
			return jsonResp(403, map[string]string{"error": "POLICY_DENIED"})
		}
		return h.draft(ctx, req, linkBinding, rest)
	case req.Method == "POST" && rest == "send":
		// Never silently submit a legacy client request without an undo window.
		return jsonResp(410, map[string]string{"error": "SEND_QUEUE_REQUIRED"})
	case req.Method == "POST" && rest == "send-queue":
		if r := requireScope(ScopeMailSend); r != nil {
			return *r
		}
		if !effectivePolicy.AllowsSend() {
			return jsonResp(403, map[string]string{"error": "POLICY_DENIED"})
		}
		var payload map[string]any
		if err := decodeJSONBody(req.BodyB64, &payload); err != nil {
			return jsonResp(400, map[string]string{"error": "INVALID_PARAMS"})
		}
		if !validQueueFields(payload) {
			return invalidMiniInput()
		}
		if payload["draft_uid"] != nil || payload["draft_version"] != nil || payload["draft_uid_validity"] != nil {
			if r := requireScope(ScopeMailRead); r != nil {
				return *r
			}
		}
		if linkBinding.ID <= 0 {
			return jsonResp(503, map[string]string{"error": "QUEUE_UNAVAILABLE"})
		}
		switch payload["action"] {
		case "stage", "submit", "cancel", "query", "list":
		default:
			return invalidMiniInput()
		}
		payload["link_id"] = linkBinding.ID
		out, status, err := h.backend.QueueMail(ctx, mbID, payload)
		if err != nil {
			if status < 400 || status > 599 {
				status = 502
			}
			if reason, ok := err.(queueFailure); ok && payload["action"] == "submit" {
				return jsonResp(status, map[string]string{"error": string(reason)})
			}
			if status == 409 && errors.Is(err, errDraftChanged) {
				return draftConflict()
			}
			if status == 409 && errors.Is(err, errChangedSubmission) {
				return jsonResp(status, map[string]string{"error": "IDEMPOTENCY_CONFLICT"})
			}
			return jsonResp(status, map[string]string{"error": "MAIL_QUEUE_ERROR"})
		}
		return jsonResp(200, out)

	case strings.HasPrefix(rest, "messages/"):
		return h.routeMessageSubpath(ctx, req, claims, mbID, strings.TrimPrefix(rest, "messages/"), linkBinding, effectivePolicy)
	}

	return jsonResp(404, map[string]string{"error": "NOT_FOUND"})
}

func (h *MiniAppHandler) routeMessageSubpath(ctx context.Context, req PluginHTTPRequest, claims *MiniAppClaims, mbID int64, msgRest string, linkBinding MailboxBinding, effectivePolicy ContentPolicy) PluginHTTPResponse {
	requireScope := func(scope string) *PluginHTTPResponse {
		if !HasDelegatedScope(linkBinding.DelegatedScopes, scope) {
			r := jsonResp(403, map[string]string{"error": "SCOPE_NOT_DELEGATED"})
			return &r
		}
		return nil
	}
	uidStr, tail, hasTail := strings.Cut(msgRest, "/")
	uid, err := strconv.ParseInt(uidStr, 10, 64)
	if err != nil || uid <= 0 || uid > 1<<32-1 {
		return jsonResp(400, map[string]string{"error": "INVALID_UID"})
	}
	if !hasTail {
		if req.Method == "GET" {
			if r := requireScope(ScopeMailRead); r != nil {
				return *r
			}
			// Full message bodies require a policy that allows them
			// (F-31b57add2c); reject before touching the backend.
			if !effectivePolicy.AllowsFullBody() {
				return jsonResp(403, map[string]string{"error": "POLICY_DENIED"})
			}
			q, _ := url.ParseQuery(req.Query)
			folder := strings.TrimSpace(q.Get("folder"))
			if folder == "" {
				folder = "INBOX"
			}
			validity, parseErr := strconv.ParseUint(q.Get("uid_validity"), 10, 32)
			if parseErr != nil || validity == 0 {
				return staleMessage()
			}
			opts := url.Values{"folder": {folder}, "uid_validity": {q.Get("uid_validity")}, "mark_seen": {"0"}}
			for _, key := range []string{"load_images", "theme"} {
				if q.Has(key) {
					opts.Set(key, q.Get(key))
				}
			}
			detail, err := h.backend.GetMessageWithOpts(ctx, mbID, uid, opts)
			if err != nil {
				return mapBackendError(err)
			}
			if detail.UID != uid || detail.UIDValidity != uint32(validity) || detail.Folder != folder {
				return staleMessage()
			}
			fromAddrs := detail.FromAddresses
			if len(fromAddrs) == 0 && strings.TrimSpace(detail.From) != "" {
				fromAddrs = []HostMailAddress{{Email: detail.From}}
			}
			toAddrs := detail.ToAddresses
			if len(toAddrs) == 0 && len(detail.To) > 0 {
				toAddrs = make([]HostMailAddress, 0, len(detail.To))
				for _, addr := range detail.To {
					toAddrs = append(toAddrs, HostMailAddress{Email: addr})
				}
			}
			// Only ever serve host-sanitized HTML. Falling back to the raw
			// HTMLBody would bypass the server sanitizer (X-2baea2b321).
			htmlOut := detail.SanitizedHTML
			var dateVal any
			if detail.Date != nil {
				dateVal = detail.Date.UTC().Format(time.RFC3339)
			} else if !detail.ReceivedAt.IsZero() {
				dateVal = detail.ReceivedAt.UTC().Format(time.RFC3339)
			}
			return jsonResp(200, map[string]any{
				"tenant_id":            1,
				"mailbox_id":           mbID,
				"folder":               folder,
				"uid":                  detail.UID,
				"uid_validity":         detail.UIDValidity,
				"subject":              detail.Subject,
				"from":                 fromAddrs,
				"to":                   toAddrs,
				"cc":                   detail.CcAddresses,
				"reply_to":             detail.ReplyToAddresses,
				"date":                 dateVal,
				"message_id":           detail.MessageID,
				"text":                 detail.TextBody,
				"html":                 htmlOut,
				"has_remote_images":    detail.HasRemoteImages,
				"remote_images_loaded": detail.RemoteImagesLoaded,
				"unread":               !detail.Seen,
				"flagged":              detail.Flagged,
				"attachments":          detail.Attachments,
			})
		}
		return jsonResp(404, map[string]string{"error": "NOT_FOUND"})
	}

	switch {
	case req.Method == "POST" && tail == "summarize":
		if r := requireScope(ScopeMailRead); r != nil {
			return *r
		}
		if !effectivePolicy.AllowsSummary() {
			return jsonResp(403, map[string]string{"error": "POLICY_DENIED"})
		}
		q, _ := url.ParseQuery(req.Query)
		folder := strings.TrimSpace(q.Get("folder"))
		if folder == "" {
			folder = "INBOX"
		}
		var body struct {
			UIDValidity uint32 `json:"uid_validity"`
			ReadOnly    bool   `json:"read_only"`
			Language    string `json:"language"`
			MaxWords    int    `json:"max_words"`
		}
		if decodeJSONBody(req.BodyB64, &body) != nil {
			return invalidMiniInput()
		}
		if body.UIDValidity == 0 {
			return staleMessage()
		}
		if body.Language == "" {
			body.Language = claims.Locale
		}
		res, err := h.backend.summarizeMessage(ctx, mbID, uid, int64(body.UIDValidity), folder, body.Language, body.MaxWords, body.ReadOnly)
		if err != nil {
			return mapBackendError(err)
		}
		if summaryWaiting(res) {
			return jsonResp(202, map[string]any{
				"status":       res.Status,
				"operation_id": res.OperationID,
				"summary":      "",
				"summary_text": "",
			})
		}
		if strings.TrimSpace(res.Summary) == "" {
			return mapBackendError(ErrAIUnavailable)
		}
		return jsonResp(200, map[string]any{
			"status":       "completed",
			"summary":      res.Summary,
			"summary_text": res.Summary,
		})

	case req.Method == "POST" && tail == "action":
		if r := requireScope(ScopeMailWrite); r != nil {
			return *r
		}
		var body struct {
			UIDValidity uint32   `json:"uid_validity"`
			Folder      string   `json:"folder"`
			Action      string   `json:"action"`
			Actions     []string `json:"actions"`
		}
		if err := decodeJSONBody(req.BodyB64, &body); err != nil {
			return jsonResp(400, map[string]string{"error": "INVALID_PARAMS"})
		}
		if body.UIDValidity == 0 {
			return staleMessage()
		}
		actions := body.Actions
		if len(actions) == 0 && strings.TrimSpace(body.Action) != "" {
			actions = []string{strings.TrimSpace(body.Action)}
		}
		if len(actions) == 0 {
			return jsonResp(400, map[string]string{"error": "INVALID_PARAMS"})
		}
		for _, act := range actions {
			if strings.EqualFold(strings.TrimSpace(act), "delete") {
				if r := requireScope("mail:delete"); r != nil {
					return *r
				}
			}
		}
		if err := h.backend.ApplyMessageActionsWithFolder(ctx, mbID, body.Folder, []int64{uid}, actions, body.UIDValidity); err != nil {
			return mapBackendError(err)
		}
		return jsonResp(200, map[string]any{"status": "ok"})

	case req.Method == "POST" && tail == "move":
		if r := requireScope(ScopeMailWrite); r != nil {
			return *r
		}
		var body struct {
			UIDValidity  uint32 `json:"uid_validity"`
			Folder       string `json:"folder"`
			TargetFolder string `json:"target_folder"`
		}
		if err := decodeJSONBody(req.BodyB64, &body); err != nil || strings.TrimSpace(body.TargetFolder) == "" {
			return jsonResp(400, map[string]string{"error": "INVALID_PARAMS"})
		}
		if body.UIDValidity == 0 {
			return staleMessage()
		}
		if err := h.backend.MoveMessageWithFolder(ctx, mbID, uid, body.Folder, strings.TrimSpace(body.TargetFolder), body.UIDValidity); err != nil {
			return mapBackendError(err)
		}
		return jsonResp(200, map[string]any{"status": "ok"})

	case req.Method == "POST" && strings.HasPrefix(tail, "attachments/") && strings.HasSuffix(tail, "/link"):
		if r := requireScope(ScopeMailRead); r != nil {
			return *r
		}
		// Attachments carry full message content: a policy that does not
		// allow full-body access must not mint download links
		// (X-e3412a6d89).
		if !effectivePolicy.AllowsFullBody() {
			return jsonResp(403, map[string]string{"error": "POLICY_DENIED"})
		}
		q, _ := url.ParseQuery(req.Query)
		folder := strings.TrimSpace(q.Get("folder"))
		if folder == "" {
			folder = "INBOX"
		}
		partID := strings.TrimSuffix(strings.TrimPrefix(tail, "attachments/"), "/link")
		if !mimePartID.MatchString(partID) {
			return invalidMiniInput()
		}
		secret, err := h.ensureSecret(ctx)
		if err != nil {
			return jsonResp(500, map[string]string{"error": "INTERNAL_ERROR"})
		}
		exp := h.now().Add(5 * time.Minute)
		validity, parseErr := strconv.ParseUint(q.Get("uid_validity"), 10, 32)
		if parseErr != nil || validity == 0 {
			return staleMessage()
		}
		dlTok, err := SignAttachmentDownloadToken(secret, AttachmentDownloadPayload{
			UIDValidity: uint32(validity), LinkID: linkBinding.ID,
			TelegramUserID: claims.TelegramUserID,
			MailboxID:      mbID,
			Folder:         folder,
			UID:            uid,
			PartID:         partID,
			ExpiresAt:      exp.Unix(),
		})
		if err != nil {
			return jsonResp(500, map[string]string{"error": "INTERNAL_ERROR"})
		}
		return jsonResp(200, map[string]any{
			"url":        basePathFor(req) + routeAppAPI + "/download/" + url.PathEscape(dlTok),
			"expires_at": exp.Format(time.RFC3339),
		})
	}

	return jsonResp(404, map[string]string{"error": "NOT_FOUND"})
}

func (h *MiniAppHandler) handleDownloadByToken(ctx context.Context, rawToken string) PluginHTTPResponse {
	tok, err := url.PathUnescape(rawToken)
	if err != nil {
		return jsonResp(400, map[string]string{"error": "INVALID_TOKEN"})
	}
	secret, err := h.ensureSecret(ctx)
	if err != nil {
		return jsonResp(500, map[string]string{"error": "INTERNAL_ERROR"})
	}
	payload, err := VerifyAttachmentDownloadToken(secret, tok, h.now())
	if err != nil {
		return jsonResp(401, map[string]string{"error": "INVALID_TOKEN"})
	}
	links, linkErr := h.backend.ListLinks(ctx, strconv.FormatInt(payload.TelegramUserID, 10))
	allowed := false
	for _, l := range links {
		if l.ID == payload.LinkID && l.MailboxID == payload.MailboxID && l.RevokedAt == nil && HasDelegatedScope(l.DelegatedScopes, ScopeMailRead) && EffectiveBindingPolicy(l.policy(), h.backend.GetSelfContentPolicy(ctx)).AllowsFullBody() {
			allowed = true
			break
		}
	}
	if linkErr != nil || !allowed || payload.UIDValidity == 0 || payload.LinkID <= 0 {
		return jsonResp(403, map[string]string{"error": "POLICY_DENIED"})
	}
	att, err := h.backend.GetAttachmentData(ctx, payload.MailboxID, payload.UID, payload.Folder, payload.PartID, payload.UIDValidity)
	if errors.Is(err, errMailChanged) {
		return staleMessage()
	}
	if err != nil || att.DataB64 == "" {
		return jsonResp(404, map[string]string{"error": "ATTACHMENT_NOT_FOUND"})
	}
	filename := strings.TrimSpace(att.Filename)
	if filename == "" {
		filename = "attachment.bin"
	}
	ct := SanitizeAttachmentContentType(att.ContentType)
	return PluginHTTPResponse{
		Status: 200,
		Headers: map[string]string{
			"Content-Type":            ct,
			"Content-Disposition":     `attachment; filename*=UTF-8''` + url.PathEscape(filename),
			"Content-Security-Policy": "default-src 'none'; sandbox",
			"X-Content-Type-Options":  "nosniff",
			"Cache-Control":           "no-store",
		},
		BodyB64: att.DataB64,
	}
}

// The mailbox assigns numeric, dot-separated MIME part paths.
var mimePartID = regexp.MustCompile(`^[0-9]+(\.[0-9]+)*$`)

// safeMediaTypeRe accepts only a strict type/subtype media-type token with no
// parameters, control characters, or header-breaking separators.
var safeMediaTypeRe = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9!#$&^_.+-]{0,126}/[a-zA-Z0-9][a-zA-Z0-9!#$&^_.+-]{0,126}$`)

// sanitizeAttachmentContentType reduces attacker-controlled attachment
// metadata to a safe media-type token. Anything that does not parse as a
// plain media type, or carries parameters/control characters, falls back to
// application/octet-stream so it can never inject into a response header
// (F-2089a2a655).
func SanitizeAttachmentContentType(raw string) string {
	ct := strings.TrimSpace(raw)
	if ct != "" {
		if mt, _, err := mime.ParseMediaType(ct); err == nil &&
			safeMediaTypeRe.MatchString(mt) &&
			!strings.ContainsAny(mt, "\r\n\x00") {
			return mt
		}
	}
	return "application/octet-stream"
}

func mapBackendError(err error) PluginHTTPResponse {
	switch {
	case errors.Is(err, errMailChanged):
		return staleMessage()
	case errors.Is(err, ErrNotBound):
		return jsonResp(404, map[string]string{"error": "BINDING_NOT_FOUND"})
	case errors.Is(err, ErrScopeNotDelegated):
		return jsonResp(403, map[string]string{"error": "SCOPE_NOT_DELEGATED"})
	case errors.Is(err, ErrPolicyDenied):
		return jsonResp(403, map[string]string{"error": "POLICY_DENIED"})
	case errors.Is(err, ErrUnauthorizedOps):
		return jsonResp(403, map[string]string{"error": "UNAUTHORIZED_OPS"})
	case errors.Is(err, ErrAIConsentRequired):
		return jsonResp(403, map[string]string{"error": "AI_CLOUD_CONSENT_REQUIRED"})
	case errors.Is(err, ErrAIDelegationRequired):
		return jsonResp(403, map[string]string{"error": "AI_MAIL_DELEGATION_REQUIRED"})
	case errors.Is(err, ErrAINotConfigured):
		return jsonResp(503, map[string]string{"error": "AI_NOT_CONFIGURED"})
	case errors.Is(err, ErrAIUnavailable):
		return jsonResp(503, map[string]string{"error": "AI_UNAVAILABLE"})
	case errors.Is(err, ErrQuotaExceeded):
		return jsonResp(429, map[string]string{"error": "AI_QUOTA_EXCEEDED"})
	default:
		// Never mirror raw backend error text to Mini App clients; it can
		// disclose internal endpoints and KV error details (F-d7ea3f65f9).
		return jsonResp(502, map[string]string{"error": "BACKEND_ERROR"})
	}
}

func decodeJSONBody(bodyB64 string, dst any) error {
	if strings.TrimSpace(bodyB64) == "" {
		return errors.New("empty body")
	}
	raw, err := base64.StdEncoding.DecodeString(bodyB64)
	if err != nil {
		return err
	}
	return json.Unmarshal(raw, dst)
}

func jsonResp(status int, v any) PluginHTTPResponse {
	raw, _ := json.Marshal(v)
	return PluginHTTPResponse{
		Status: status,
		Headers: map[string]string{
			"Content-Type":  "application/json",
			"Cache-Control": "no-store",
		},
		BodyB64: base64.StdEncoding.EncodeToString(raw),
	}
}

func headerIgnoreCase(headers map[string]string, key string) string {
	for k, v := range headers {
		if strings.EqualFold(k, key) {
			return v
		}
	}
	return ""
}

func parseIntQuery(raw string, def, minVal, maxVal int) int {
	n, err := strconv.Atoi(strings.TrimSpace(raw))
	if err != nil {
		return def
	}
	if n < minVal {
		return minVal
	}
	if n > maxVal {
		return maxVal
	}
	return n
}
