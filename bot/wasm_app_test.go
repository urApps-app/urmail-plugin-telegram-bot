package bot_test

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/urApps-app/urmail-plugin-telegram-bot/bot"
)

type mockHostPlatform struct {
	mu       sync.Mutex
	kv       map[string][]byte
	nowUnix  int64
	apiCalls []bot.HostAPICallRequest
	httpReqs []bot.HostHTTPRequest

	apiHandler  func(req bot.HostAPICallRequest) (bot.HostAPICallResponse, error)
	httpHandler func(req bot.HostHTTPRequest) (bot.HostHTTPResponse, error)
}

func newMockHostPlatform() *mockHostPlatform {
	return &mockHostPlatform{
		kv:      make(map[string][]byte),
		nowUnix: 1700000000,
	}
}

func (m *mockHostPlatform) HostAPICall(_ context.Context, req bot.HostAPICallRequest) (bot.HostAPICallResponse, error) {
	m.mu.Lock()
	m.apiCalls = append(m.apiCalls, req)
	fn := m.apiHandler
	m.mu.Unlock()
	if fn != nil {
		return fn(req)
	}
	return bot.HostAPICallResponse{Status: 200, BodyB64: base64.StdEncoding.EncodeToString([]byte(`{}`))}, nil
}

func (m *mockHostPlatform) DoHTTPRequest(_ context.Context, req bot.HostHTTPRequest) (bot.HostHTTPResponse, error) {
	m.mu.Lock()
	m.httpReqs = append(m.httpReqs, req)
	fn := m.httpHandler
	m.mu.Unlock()
	if fn != nil {
		return fn(req)
	}
	return bot.HostHTTPResponse{Status: 200, BodyB64: base64.StdEncoding.EncodeToString([]byte(`{"ok":true,"result":true}`))}, nil
}

func (m *mockHostPlatform) KVGet(_ context.Context, key string) ([]byte, bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	v, ok := m.kv[key]
	if !ok {
		return nil, false, nil
	}
	cp := append([]byte(nil), v...)
	return cp, true, nil
}

func (m *mockHostPlatform) KVPut(_ context.Context, key string, val []byte, _ int64) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.kv[key] = append([]byte(nil), val...)
	return nil
}

func (m *mockHostPlatform) KVDelete(_ context.Context, key string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.kv, key)
	return nil
}

func (m *mockHostPlatform) KVList(_ context.Context, prefix string, _ int) ([]string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var keys []string
	for k := range m.kv {
		if strings.HasPrefix(k, prefix) {
			keys = append(keys, k)
		}
	}
	sort.Strings(keys)
	return keys, nil
}

func (m *mockHostPlatform) Log(_, _ string, _ map[string]any) {}
func (m *mockHostPlatform) NowUnix() int64                    { return m.nowUnix }
func (m *mockHostPlatform) RandomBytes(n int) []byte {
	b := make([]byte, n)
	for i := range b {
		b[i] = byte(i + 1)
	}
	return b
}

func signTestInitData(botToken string, user bot.TelegramWebAppUser, authDate int64) string {
	userJSON, _ := json.Marshal(user)
	vals := url.Values{}
	vals.Set("auth_date", strconv.FormatInt(authDate, 10))
	vals.Set("user", string(userJSON))

	keys := []string{"auth_date", "user"}
	sort.Strings(keys)
	parts := make([]string, 0, len(keys))
	for _, k := range keys {
		parts = append(parts, k+"="+vals.Get(k))
	}
	dataCheck := strings.Join(parts, "\n")

	secretMAC := hmac.New(sha256.New, []byte("WebAppData"))
	_, _ = secretMAC.Write([]byte(botToken))
	checkMAC := hmac.New(sha256.New, secretMAC.Sum(nil))
	_, _ = checkMAC.Write([]byte(dataCheck))
	vals.Set("hash", hex.EncodeToString(checkMAC.Sum(nil)))
	return vals.Encode()
}

func b64JSON(v any) string {
	raw, _ := json.Marshal(v)
	return base64.StdEncoding.EncodeToString(raw)
}

func TestWASMPlugin_ConfigActionWebhookAndMiniApp(t *testing.T) {
	ctx := context.Background()
	plat := newMockHostPlatform()
	const botToken = "123456:TEST_TOKEN"

	plat.httpHandler = func(req bot.HostHTTPRequest) (bot.HostHTTPResponse, error) {
		switch {
		case strings.HasSuffix(req.URL, "/getMe"):
			return bot.HostHTTPResponse{
				Status:  200,
				BodyB64: b64JSON(map[string]any{"ok": true, "result": map[string]any{"id": 999, "is_bot": true, "username": "urmail_test_bot"}}),
			}, nil
		default:
			return bot.HostHTTPResponse{
				Status:  200,
				BodyB64: b64JSON(map[string]any{"ok": true, "result": true}),
			}, nil
		}
	}

	plat.apiHandler = func(req bot.HostAPICallRequest) (bot.HostAPICallResponse, error) {
		switch {
		case req.Method == "GET" && strings.HasPrefix(req.Path, "/api/plugin/v1/links"):
			return bot.HostAPICallResponse{
				Status: 200,
				BodyB64: b64JSON(map[string]any{
					"links": []map[string]any{
						{
							"id":                  10,
							"plugin_id":           "telegram-bot",
							"mailbox_id":          42,
							"email":               "alice@example.com",
							"external_subject":    "1001",
							"external_chat_id":    "1001",
							"delegated_scopes":    []string{"mail:read", "mail:send", "ai:summarize"},
							"content_policy":      "allow_send",
							"is_active_selection": true,
							"preferences":         map[string]any{"notify_enabled": true, "locale": "en"},
						},
					},
				}),
			}, nil
		case req.Method == "GET" && req.Path == "/api/plugin/v1/mailboxes/42/folders":
			return bot.HostAPICallResponse{
				Status:  200,
				BodyB64: b64JSON(map[string]any{"folders": []map[string]any{{"name": "INBOX", "unread_count": 1, "total_count": 5}}}),
			}, nil
		case req.Method == "GET" && strings.HasPrefix(req.Path, "/api/plugin/v1/mailboxes/42/messages?"):
			return bot.HostAPICallResponse{
				Status: 200,
				BodyB64: b64JSON(map[string]any{
					"messages": []map[string]any{
						{"uid": 7, "folder": "INBOX", "from": "bob@example.com", "subject": "Hello", "received_at": time.Unix(1700000000, 0).UTC()},
					},
				}),
			}, nil
		case req.Method == "GET" && req.Path == "/api/plugin/v1/ops/status":
			return bot.HostAPICallResponse{
				Status:  200,
				BodyB64: b64JSON(map[string]any{"queue_depth": 3, "deferred_count": 0}),
			}, nil
		case req.Method == "POST" && req.Path == "/api/plugin/v1/approvals/ch-1/respond":
			return bot.HostAPICallResponse{
				Status:  200,
				BodyB64: b64JSON(map[string]any{"challenge_id": "ch-1", "status": "approved", "decision": "approve"}),
			}, nil
		default:
			return bot.HostAPICallResponse{Status: 200, BodyB64: b64JSON(map[string]any{"ok": true})}, nil
		}
	}

	app, err := bot.NewWASMPlugin(plat)
	if err != nil {
		t.Fatalf("NewWASMPlugin: %v", err)
	}

	cfgBytes, _ := json.Marshal(map[string]any{
		"bot_token":      botToken,
		"bot_username":   "urmail_test_bot",
		"mode":           "webhook",
		"webhook_url":    "https://mail.example.com/hooks/telegram/webhook", // legacy path: must be migrated
		"ops_chat_ids":   []int64{1001},
		"content_policy": "allow_send",
	})
	if err := app.OnConfigChanged(ctx, cfgBytes); err != nil {
		t.Fatalf("OnConfigChanged: %v", err)
	}

	// 1. Test on_action ("test")
	actResp := app.OnAction(ctx, bot.PluginActionRequest{ActionID: "test"})
	if !actResp.OK {
		t.Fatalf("OnAction(test) failed: %s", actResp.Error)
	}

	// setWebhook must target the namespaced route with the secret in the path.
	wantWebhook := "https://mail.example.com/_plugin/telegram-bot/webhook/" + bot.DeriveWebhookSecret(botToken)
	foundSetWebhook := false
	for _, hr := range plat.httpReqs {
		if strings.HasSuffix(hr.URL, "/setWebhook") {
			rawBody, _ := base64.StdEncoding.DecodeString(hr.BodyB64)
			if strings.Contains(string(rawBody), wantWebhook) {
				foundSetWebhook = true
			}
		}
	}
	if !foundSetWebhook {
		t.Fatalf("setWebhook was not called with %q; calls: %+v", wantWebhook, plat.httpReqs)
	}

	// 2. Test webhook secret verification & update handling.
	// The host strips X-Telegram-Bot-Api-Secret-Token, so the secret is a path segment.
	badWebhook := app.HandleHTTP(ctx, bot.PluginHTTPRequest{
		Method:  "POST",
		Path:    "/webhook/wrong",
		BodyB64: b64JSON(bot.TelegramUpdate{UpdateID: 1}),
	})
	if badWebhook.Status != 401 {
		t.Fatalf("expected 401 for bad webhook secret, got %d", badWebhook.Status)
	}

	goodWebhook := app.HandleHTTP(ctx, bot.PluginHTTPRequest{
		Method:   "POST",
		Path:     "/webhook/" + bot.DeriveWebhookSecret(botToken),
		BasePath: "/_plugin/telegram-bot",
		BodyB64: b64JSON(bot.TelegramUpdate{
			UpdateID: 2,
			Message: &bot.TelegramMessage{
				MessageID: 10,
				From:      &bot.TelegramUser{ID: 1001, Username: "alice", LanguageCode: "en"},
				Chat:      bot.TelegramChat{ID: 1001, Type: "private"},
				Text:      "/start",
			},
		}),
	})
	if goodWebhook.Status != 200 {
		t.Fatalf("expected 200 for valid webhook, got %d", goodWebhook.Status)
	}

	// 3. Test Mini App /app/api/auth & authenticated endpoints
	initData := signTestInitData(botToken, bot.TelegramWebAppUser{
		ID:           1001,
		Username:     "alice",
		LanguageCode: "en",
	}, plat.nowUnix)
	authResp := app.HandleHTTP(ctx, bot.PluginHTTPRequest{
		Method:   "POST",
		Path:     "/app/api/auth",
		BasePath: "/_plugin/telegram-bot",
		BodyB64:  b64JSON(map[string]string{"init_data": initData}),
	})
	if authResp.Status != 200 {
		t.Fatalf("expected 200 for /app/api/auth, got %d", authResp.Status)
	}
	var authOut struct {
		Token         string `json:"token"`
		OpsAuthorized bool   `json:"ops_authorized"`
	}
	rawAuth, _ := base64.StdEncoding.DecodeString(authResp.BodyB64)
	_ = json.Unmarshal(rawAuth, &authOut)
	if !strings.HasPrefix(authOut.Token, "urmt_") || !authOut.OpsAuthorized {
		t.Fatalf("unexpected auth output: %+v", authOut)
	}

	// Call /app/api/ops/status; the session token travels in the query string
	// because the host strips the Authorization header.
	opsResp := app.HandleHTTP(ctx, bot.PluginHTTPRequest{
		Method: "GET",
		Path:   "/app/api/ops/status",
		Query:  "access_token=" + url.QueryEscape(authOut.Token),
	})
	if opsResp.Status != 200 {
		t.Fatalf("expected 200 for /app/api/ops/status, got %d", opsResp.Status)
	}

	// Call /app/api/messages/unified
	uniResp := app.HandleHTTP(ctx, bot.PluginHTTPRequest{
		Method: "GET",
		Path:   "/app/api/messages/unified",
		Query:  "access_token=" + url.QueryEscape(authOut.Token),
	})
	if uniResp.Status != 200 {
		t.Fatalf("expected 200 for /app/api/messages/unified, got %d", uniResp.Status)
	}

	// 4. Test OnEvent auth.login_challenge.v1 + approval callback
	challengePayload, _ := json.Marshal(bot.LoginChallengeData{
		ChallengeID: "ch-1",
		Token:       "one-time-tok",
		Email:       "alice@example.com",
		IP:          "1.2.3.4",
	})
	if err := app.OnEvent(ctx, bot.PluginEventEnvelope{
		DeliveryID: "deliv-1",
		EventType:  bot.EventAuthLoginChallenge,
		Timestamp:  plat.nowUnix,
		Payload:    challengePayload,
	}); err != nil {
		t.Fatalf("OnEvent(login_challenge): %v", err)
	}

	approveResp := app.HandleHTTP(ctx, bot.PluginHTTPRequest{
		Method: "POST",
		Path:   "/webhook/" + bot.DeriveWebhookSecret(botToken),
		BodyB64: b64JSON(bot.TelegramUpdate{
			UpdateID: 3,
			CallbackQuery: &bot.TelegramCallbackQuery{
				ID:   "cb-1",
				From: bot.TelegramUser{ID: 1001, LanguageCode: "en"},
				Message: &bot.TelegramMessage{
					MessageID: 20,
					Chat:      bot.TelegramChat{ID: 1001, Type: "private"},
				},
				Data: "mfa:y:ch-1",
			},
		}),
	})
	if approveResp.Status != 200 {
		t.Fatalf("expected 200 for approval callback, got %d", approveResp.Status)
	}

	// Extract cf:y:<id> from editMessageText and confirm on a second WASMPlugin instance sharing KV.
	var confirmCB string
	for _, hreq := range plat.httpReqs {
		if strings.HasSuffix(hreq.URL, "/editMessageText") {
			raw, _ := base64.StdEncoding.DecodeString(hreq.BodyB64)
			var payload struct {
				ReplyMarkup struct {
					InlineKeyboard [][]bot.InlineButton `json:"inline_keyboard"`
				} `json:"reply_markup"`
			}
			if json.Unmarshal(raw, &payload) == nil && len(payload.ReplyMarkup.InlineKeyboard) > 0 && len(payload.ReplyMarkup.InlineKeyboard[0]) > 0 {
				confirmCB = payload.ReplyMarkup.InlineKeyboard[0][0].CallbackData
			}
		}
	}
	if !strings.HasPrefix(confirmCB, "cf:y:") {
		t.Fatalf("expected cf:y: confirmation button in editMessageText, got %q", confirmCB)
	}

	app2, err := bot.NewWASMPlugin(plat)
	if err != nil {
		t.Fatalf("NewWASMPlugin app2: %v", err)
	}
	confirmResp := app2.HandleHTTP(ctx, bot.PluginHTTPRequest{
		Method: "POST",
		Path:   "/webhook/" + bot.DeriveWebhookSecret(botToken),
		BodyB64: b64JSON(bot.TelegramUpdate{
			UpdateID: 4,
			CallbackQuery: &bot.TelegramCallbackQuery{
				ID:   "cb-2",
				From: bot.TelegramUser{ID: 1001, LanguageCode: "en"},
				Message: &bot.TelegramMessage{
					MessageID: 20,
					Chat:      bot.TelegramChat{ID: 1001, Type: "private"},
				},
				Data: confirmCB,
			},
		}),
	})
	if confirmResp.Status != 200 {
		t.Fatalf("expected 200 for confirm callback on app2, got %d", confirmResp.Status)
	}

	// Verify /api/plugin/v1/approvals/ch-1/respond was called with one-time token
	foundApproval := false
	for _, c := range plat.apiCalls {
		if c.Path == "/api/plugin/v1/approvals/ch-1/respond" {
			foundApproval = true
			raw, _ := base64.StdEncoding.DecodeString(c.BodyB64)
			if !strings.Contains(string(raw), `"token":"one-time-tok"`) || !strings.Contains(string(raw), `"decision":"approve"`) {
				t.Fatalf("unexpected approval payload: %s", string(raw))
			}
		}
	}
	if !foundApproval {
		t.Fatalf("expected /api/plugin/v1/approvals/ch-1/respond call")
	}
}

func TestWASMPlugin_PollingTick(t *testing.T) {
	ctx := context.Background()
	plat := newMockHostPlatform()
	const botToken = "123456:POLL_TOKEN"

	plat.httpHandler = func(req bot.HostHTTPRequest) (bot.HostHTTPResponse, error) {
		if strings.Contains(req.URL, "/getUpdates") {
			return bot.HostHTTPResponse{
				Status: 200,
				BodyB64: b64JSON(map[string]any{
					"ok": true,
					"result": []bot.TelegramUpdate{
						{
							UpdateID: 55,
							Message: &bot.TelegramMessage{
								MessageID: 1,
								From:      &bot.TelegramUser{ID: 2002, LanguageCode: "en"},
								Chat:      bot.TelegramChat{ID: 2002, Type: "private"},
								Text:      "/help",
							},
						},
					},
				}),
			}, nil
		}
		return bot.HostHTTPResponse{Status: 200, BodyB64: b64JSON(map[string]any{"ok": true, "result": true})}, nil
	}

	app, err := bot.NewWASMPlugin(plat)
	if err != nil {
		t.Fatalf("NewWASMPlugin: %v", err)
	}
	cfgBytes, _ := json.Marshal(map[string]any{
		"bot_token": botToken,
		"mode":      "polling",
	})
	if err := app.OnConfigChanged(ctx, cfgBytes); err != nil {
		t.Fatalf("OnConfigChanged: %v", err)
	}
	if err := app.OnTick(ctx, bot.PluginTickRequest{TickName: "poll_updates", NowUnix: plat.nowUnix}); err != nil {
		t.Fatalf("OnTick: %v", err)
	}
	rawOff, ok, _ := plat.KVGet(ctx, "poll_offset")
	if !ok || string(rawOff) != "56" {
		t.Fatalf("expected poll_offset=56, got %q (ok=%v)", string(rawOff), ok)
	}
}

func TestWASMPlugin_LinkCodeRequiresUserAuthenticatedCoreEndpoint(t *testing.T) {
	ctx := context.Background()
	plat := newMockHostPlatform()
	plat.apiHandler = func(req bot.HostAPICallRequest) (bot.HostAPICallResponse, error) {
		if req.Method == "POST" && req.Path == "/api/plugin/v1/bind-tokens" {
			t.Fatalf("unexpected plugin client_credentials call to /api/plugin/v1/bind-tokens")
		}
		return bot.HostAPICallResponse{Status: 200, BodyB64: b64JSON(map[string]any{})}, nil
	}

	app, err := bot.NewWASMPlugin(plat)
	if err != nil {
		t.Fatalf("NewWASMPlugin: %v", err)
	}
	cfgBytes, _ := json.Marshal(map[string]any{
		"bot_token":    "123456:LINK_TOKEN",
		"bot_username": "@urmail_test_bot",
	})
	_ = app.OnConfigChanged(ctx, cfgBytes)

	resp := app.HandleHTTP(ctx, bot.PluginHTTPRequest{
		Method:  "POST",
		Path:    "/link-code",
		Headers: map[string]string{"X-Urmail-Mailbox-ID": "42"},
	})
	if resp.Status != 403 {
		t.Fatalf("expected 403 BIND_TOKEN_USER_AUTH_REQUIRED, got %d (%s)", resp.Status, resp.BodyB64)
	}
	rawBody, _ := base64.StdEncoding.DecodeString(resp.BodyB64)
	var out map[string]any
	_ = json.Unmarshal(rawBody, &out)
	if out["code"] != "BIND_TOKEN_USER_AUTH_REQUIRED" {
		t.Fatalf("expected code=BIND_TOKEN_USER_AUTH_REQUIRED, got %v", out["code"])
	}
	if out["action_endpoint"] != "/api/v1/mailbox/connected-apps/telegram-bot/bind-token" {
		t.Fatalf("unexpected action_endpoint: %v", out["action_endpoint"])
	}

	backend := bot.NewHostAPIBackend(plat)
	if _, err := backend.CreateBindToken(ctx, 42); err == nil || !strings.Contains(err.Error(), "BIND_TOKEN_USER_AUTH_REQUIRED") {
		t.Fatalf("expected CreateBindToken to reject plugin client_credentials flow, got %v", err)
	}
}

func TestWASMPlugin_KVPreferencesAndDelivery(t *testing.T) {
	ctx := context.Background()
	plat := newMockHostPlatform()
	var tgSentCount int

	plat.apiHandler = func(req bot.HostAPICallRequest) (bot.HostAPICallResponse, error) {
		if strings.Contains(req.Path, "/preferences") {
			t.Fatalf("unexpected Core webmail preferences call: %s %s", req.Method, req.Path)
		}
		if req.Method == "GET" && strings.HasPrefix(req.Path, "/api/plugin/v1/links") {
			return bot.HostAPICallResponse{
				Status: 200,
				BodyB64: b64JSON(map[string]any{
					"links": []map[string]any{
						{
							"id":               1,
							"mailbox_id":       42,
							"external_subject": "7001",
							"is_default":       true,
							"preferences": map[string]any{
								"mailbox_address": "alice@example.com",
								"notify_enabled":  true,
								"locale":          "en",
							},
						},
					},
				}),
			}, nil
		}
		return bot.HostAPICallResponse{Status: 200, BodyB64: b64JSON(map[string]any{})}, nil
	}
	plat.httpHandler = func(req bot.HostHTTPRequest) (bot.HostHTTPResponse, error) {
		if strings.Contains(req.URL, "/sendMessage") {
			tgSentCount++
		}
		return bot.HostHTTPResponse{Status: 200, BodyB64: b64JSON(map[string]any{"ok": true, "result": map[string]any{"message_id": 1}})}, nil
	}

	app, err := bot.NewWASMPlugin(plat)
	if err != nil {
		t.Fatalf("NewWASMPlugin: %v", err)
	}
	cfgBytes, _ := json.Marshal(map[string]any{
		"bot_token":      "123456:PREF_TOKEN",
		"content_policy": "full_summary",
	})
	_ = app.OnConfigChanged(ctx, cfgBytes)

	// Default status preferences
	stResp := app.HandleHTTP(ctx, bot.PluginHTTPRequest{
		Method:  "GET",
		Path:    "/status",
		Headers: map[string]string{"X-Urmail-Mailbox-ID": "42"},
	})
	if stResp.Status != 200 {
		t.Fatalf("expected 200, got %d", stResp.Status)
	}
	rawSt, _ := base64.StdEncoding.DecodeString(stResp.BodyB64)
	var stOut struct {
		Preferences bot.TelegramMailboxPrefs `json:"preferences"`
	}
	_ = json.Unmarshal(rawSt, &stOut)
	if !stOut.Preferences.NotifyNewMail || stOut.Preferences.IncludeAISummary || !stOut.Preferences.NotifyLoginAlerts {
		t.Fatalf("unexpected default preferences: %+v", stOut.Preferences)
	}

	// Update preferences in KV
	patchResp := app.HandleHTTP(ctx, bot.PluginHTTPRequest{
		Method:  "PATCH",
		Path:    "/preferences",
		Headers: map[string]string{"X-Urmail-Mailbox-ID": "42"},
		BodyB64: b64JSON(map[string]any{
			"notify_new_mail":     false,
			"include_ai_summary":  true,
			"notify_login_alerts": false,
		}),
	})
	if patchResp.Status != 200 {
		t.Fatalf("expected 200 on PATCH /preferences, got %d", patchResp.Status)
	}
	if _, ok, _ := plat.KVGet(ctx, "prefs:mailbox:42"); !ok {
		t.Fatalf("expected prefs:mailbox:42 in KV")
	}

	// Verify OnEvent respects notify_new_mail=false and notify_login_alerts=false
	msgPayload, _ := json.Marshal(bot.MessageReceivedData{
		MailboxID: 42,
		Folder:    "INBOX",
		UID:       10,
		From:      "bob@example.com",
		Subject:   "Hello",
	})
	if err := app.OnEvent(ctx, bot.PluginEventEnvelope{
		EventType: bot.EventMessageReceived,
		Timestamp: plat.nowUnix,
		Payload:   msgPayload,
	}); err != nil {
		t.Fatalf("OnEvent message.received: %v", err)
	}
	loginPayload, _ := json.Marshal(bot.LoginAnomalyData{
		Email:    "alice@example.com",
		IP:       "1.2.3.4",
		Attempts: 5,
		Reason:   "bad_password",
	})
	if err := app.OnEvent(ctx, bot.PluginEventEnvelope{
		EventType: bot.EventAuthLoginFailedAnomaly,
		Timestamp: plat.nowUnix,
		Payload:   loginPayload,
	}); err != nil {
		t.Fatalf("OnEvent login_anomaly: %v", err)
	}
	if tgSentCount != 0 {
		t.Fatalf("expected 0 Telegram notifications when KV prefs disable them, got %d", tgSentCount)
	}
}

func TestWASMPluginWebhookFailsClosed(t *testing.T) {
	ctx := context.Background()

	// 1. Unconfigured / EnsureConfigured error -> 503 before decoding/dispatching.
	platFail := newMockHostPlatform()
	platFail.apiHandler = func(_ bot.HostAPICallRequest) (bot.HostAPICallResponse, error) {
		return bot.HostAPICallResponse{Status: 500, BodyB64: b64JSON(map[string]string{"error": "boom"})}, nil
	}
	appFail, err := bot.NewWASMPlugin(platFail)
	if err != nil {
		t.Fatalf("NewWASMPlugin: %v", err)
	}
	resp503 := appFail.HandleHTTP(ctx, bot.PluginHTTPRequest{
		Method:  "POST",
		Path:    "/webhook",
		BodyB64: b64JSON(map[string]any{"update_id": 1}),
	})
	if resp503.Status != 503 {
		t.Fatalf("expected 503 when EnsureConfigured fails, got %d", resp503.Status)
	}

	// 2. Configured without webhook secret -> 401 before decoding/dispatching.
	platNoSecret := newMockHostPlatform()
	appNoSecret, err := bot.NewWASMPlugin(platNoSecret)
	if err != nil {
		t.Fatalf("NewWASMPlugin: %v", err)
	}
	cfgBytes, _ := json.Marshal(bot.PluginConfigData{
		BotToken: "123:abc",
		Mode:     "webhook",
	})
	if err := appNoSecret.OnConfigChanged(ctx, cfgBytes); err != nil {
		t.Fatalf("OnConfigChanged: %v", err)
	}
	resp401 := appNoSecret.HandleHTTP(ctx, bot.PluginHTTPRequest{
		Method:  "POST",
		Path:    "/webhook",
		BodyB64: b64JSON(map[string]any{"update_id": 1}),
	})
	if resp401.Status != 401 {
		t.Fatalf("expected 401 when webhook secret is empty, got %d", resp401.Status)
	}
}

func TestWASMPluginWidget_HideWhenLinked(t *testing.T) {
	ctx := context.Background()
	plat := newMockHostPlatform()
	linked := true
	plat.apiHandler = func(req bot.HostAPICallRequest) (bot.HostAPICallResponse, error) {
		if strings.HasPrefix(req.Path, "/api/plugin/v1/links") {
			var links []bot.HostAccountLink
			if linked {
				links = []bot.HostAccountLink{{
					ID:              1,
					MailboxID:       42,
					ExternalSubject: "999",
					ExternalChatID:  "999",
					Preferences: map[string]any{
						"telegram_username": "alice_tg",
						"notify_enabled":    true,
					},
				}}
			}
			return bot.HostAPICallResponse{
				Status: 200,
				BodyB64: b64JSON(map[string]any{
					"links": links,
				}),
			}, nil
		}
		return bot.HostAPICallResponse{Status: 200, BodyB64: b64JSON(map[string]any{})}, nil
	}

	app, err := bot.NewWASMPlugin(plat)
	if err != nil {
		t.Fatalf("NewWASMPlugin: %v", err)
	}
	cfgBytes, _ := json.Marshal(bot.PluginConfigData{
		BotToken:    "123:abc",
		BotUsername: "urmail_test_bot",
	})
	if err := app.OnConfigChanged(ctx, cfgBytes); err != nil {
		t.Fatalf("OnConfigChanged: %v", err)
	}

	headers := map[string]string{"X-Urmail-Mailbox-ID": "42"}

	// 1. Linked + hide_when_linked=true -> visible: false
	resp := app.HandleHTTP(ctx, bot.PluginHTTPRequest{
		Method:  "GET",
		Path:    "/widget",
		Query:   "config=" + url.QueryEscape(`{"hide_when_linked":true}`),
		Headers: headers,
	})
	if resp.Status != 200 {
		t.Fatalf("expected 200, got %d", resp.Status)
	}
	raw, _ := base64.StdEncoding.DecodeString(resp.BodyB64)
	var body map[string]any
	if err := json.Unmarshal(raw, &body); err != nil {
		t.Fatalf("unmarshal widget response: %v", err)
	}
	if vis, ok := body["visible"].(bool); !ok || vis {
		t.Fatalf("expected visible=false when hide_when_linked=true and linked, got %v", body)
	}

	// 2. Linked + hide_when_linked=false -> structured DeclarativeWidgetPayload with i18n keys & items
	resp = app.HandleHTTP(ctx, bot.PluginHTTPRequest{
		Method:  "GET",
		Path:    "/widget",
		Query:   "config=" + url.QueryEscape(`{"hide_when_linked":false}`),
		Headers: headers,
	})
	if resp.Status != 200 {
		t.Fatalf("expected 200, got %d", resp.Status)
	}
	raw, _ = base64.StdEncoding.DecodeString(resp.BodyB64)
	body = nil
	if err := json.Unmarshal(raw, &body); err != nil {
		t.Fatalf("unmarshal widget response: %v", err)
	}
	if body["badge_key"] != "plugin.telegram-bot.widget.badge.connected" {
		t.Fatalf("expected badge_key=connected, got %v", body)
	}
	if body["action_route"] != "/workspace/settings?tab=plugin:telegram-bot" {
		t.Fatalf("expected action_route=/workspace/settings?tab=plugin:telegram-bot, got %v", body["action_route"])
	}
	if body["action_label_key"] != "plugin.telegram-bot.widget.action.manage" {
		t.Fatalf("expected action_label_key, got %v", body["action_label_key"])
	}
	if _, hasHardcoded := body["value"]; hasHardcoded {
		t.Fatalf("expected no hardcoded value field, got %v", body["value"])
	}
	if _, hasHardcoded := body["badge"]; hasHardcoded {
		t.Fatalf("expected no hardcoded badge field, got %v", body["badge"])
	}
	items, ok := body["items"].([]any)
	if !ok || len(items) != 3 {
		t.Fatalf("expected 3 items, got %v", body["items"])
	}
	botItem, _ := items[0].(map[string]any)
	if botItem["label_key"] != "plugin.telegram-bot.widget.item.bot" ||
		botItem["meta_key"] != "plugin.telegram-bot.widget.item.bot_handle" ||
		botItem["status"] != "ok" {
		t.Fatalf("unexpected bot item: %v", botItem)
	}
	botParams, _ := botItem["meta_params"].(map[string]any)
	if botParams["username"] != "urmail_test_bot" {
		t.Fatalf("unexpected bot meta_params: %v", botParams)
	}
	acctItem, _ := items[1].(map[string]any)
	if acctItem["label_key"] != "plugin.telegram-bot.widget.item.account" ||
		acctItem["meta_key"] != "plugin.telegram-bot.widget.item.account_handle" ||
		acctItem["status"] != "ok" {
		t.Fatalf("unexpected account item: %v", acctItem)
	}
	acctParams, _ := acctItem["meta_params"].(map[string]any)
	if acctParams["username"] != "alice_tg" {
		t.Fatalf("unexpected account meta_params: %v", acctParams)
	}

	// 3. Unlinked + hide_when_linked=true -> empty state payload (still visible)
	linked = false
	resp = app.HandleHTTP(ctx, bot.PluginHTTPRequest{
		Method:  "GET",
		Path:    "/widget",
		Query:   "config=" + url.QueryEscape(`{"hide_when_linked":true}`),
		Headers: headers,
	})
	if resp.Status != 200 {
		t.Fatalf("expected 200, got %d", resp.Status)
	}
	raw, _ = base64.StdEncoding.DecodeString(resp.BodyB64)
	body = nil
	if err := json.Unmarshal(raw, &body); err != nil {
		t.Fatalf("unmarshal widget response: %v", err)
	}
	if body["badge_key"] != "plugin.telegram-bot.widget.badge.unlinked" {
		t.Fatalf("expected badge_key=unlinked, got %v", body)
	}
	emptyObj, ok := body["empty"].(map[string]any)
	if !ok {
		t.Fatalf("expected empty object when unlinked, got %v", body)
	}
	if emptyObj["title_key"] != "plugin.telegram-bot.widget.empty.title" ||
		emptyObj["description_key"] != "plugin.telegram-bot.widget.empty.description" ||
		emptyObj["action_label_key"] != "plugin.telegram-bot.widget.empty.action" ||
		emptyObj["action_route"] != "/workspace/settings?tab=plugin:telegram-bot" {
		t.Fatalf("unexpected empty state: %v", emptyObj)
	}

	// 4. Unconfigured + unlinked -> unconfigured badge & empty state
	if err := app.OnConfigChanged(ctx, []byte(`{}`)); err != nil {
		t.Fatalf("OnConfigChanged empty: %v", err)
	}
	resp = app.HandleHTTP(ctx, bot.PluginHTTPRequest{
		Method:  "GET",
		Path:    "/widget",
		Headers: headers,
	})
	if resp.Status != 200 {
		t.Fatalf("expected 200, got %d", resp.Status)
	}
	raw, _ = base64.StdEncoding.DecodeString(resp.BodyB64)
	body = nil
	if err := json.Unmarshal(raw, &body); err != nil {
		t.Fatalf("unmarshal widget response: %v", err)
	}
	if body["badge_key"] != "plugin.telegram-bot.widget.badge.unconfigured" {
		t.Fatalf("expected badge_key=unconfigured, got %v", body)
	}
	emptyObj, _ = body["empty"].(map[string]any)
	if emptyObj["title_key"] != "plugin.telegram-bot.widget.empty.unconfigured_title" ||
		emptyObj["description_key"] != "plugin.telegram-bot.widget.empty.unconfigured_desc" {
		t.Fatalf("unexpected unconfigured empty state: %v", emptyObj)
	}
}

func TestWASMPluginLifecycle_BestEffortDeleteWebhook(t *testing.T) {
	ctx := context.Background()
	plat := newMockHostPlatform()
	var deleteCalls int
	var failDelete bool
	plat.httpHandler = func(req bot.HostHTTPRequest) (bot.HostHTTPResponse, error) {
		if strings.HasSuffix(req.URL, "/deleteWebhook") {
			deleteCalls++
			if failDelete {
				return bot.HostHTTPResponse{Status: 500, BodyB64: b64JSON(map[string]any{"ok": false, "description": "upstream error"})}, nil
			}
		}
		return bot.HostHTTPResponse{Status: 200, BodyB64: b64JSON(map[string]any{"ok": true, "result": true})}, nil
	}

	app, err := bot.NewWASMPlugin(plat)
	if err != nil {
		t.Fatalf("NewWASMPlugin: %v", err)
	}

	// Without bot token, OnDeactivate / OnUninstall must not call deleteWebhook.
	if err := app.OnActivate(ctx, bot.PluginLifecycleRequest{Event: "on_activate"}); err != nil {
		t.Fatalf("OnActivate: %v", err)
	}
	if err := app.OnDeactivate(ctx, bot.PluginLifecycleRequest{Event: "on_deactivate"}); err != nil {
		t.Fatalf("OnDeactivate without token: %v", err)
	}
	if deleteCalls != 0 {
		t.Fatalf("expected 0 deleteWebhook calls without token, got %d", deleteCalls)
	}

	// Configure bot token.
	cfgBytes, _ := json.Marshal(bot.PluginConfigData{
		BotToken: "123:abc",
		Mode:     "webhook",
	})
	if err := app.OnConfigChanged(ctx, cfgBytes); err != nil {
		t.Fatalf("OnConfigChanged: %v", err)
	}

	if err := app.OnDeactivate(ctx, bot.PluginLifecycleRequest{Event: "on_deactivate"}); err != nil {
		t.Fatalf("OnDeactivate: %v", err)
	}
	if deleteCalls != 1 {
		t.Fatalf("expected 1 deleteWebhook call after OnDeactivate, got %d", deleteCalls)
	}

	// Even when deleteWebhook fails, OnUninstall must still succeed (best-effort).
	failDelete = true
	if err := app.OnUninstall(ctx, bot.PluginLifecycleRequest{Event: "on_uninstall", PurgeData: true}); err != nil {
		t.Fatalf("OnUninstall best-effort failed: %v", err)
	}
	if deleteCalls != 2 {
		t.Fatalf("expected 2 deleteWebhook calls after OnUninstall, got %d", deleteCalls)
	}
}
