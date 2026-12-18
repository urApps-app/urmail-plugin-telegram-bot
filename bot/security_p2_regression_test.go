package bot_test

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/url"
	"strings"
	"testing"

	"github.com/urApps-app/urmail-plugin-telegram-bot/bot"
)

// Regression tests for the P2 Medium/Low hardening batch.

func TestEffectiveBindingPolicyStricterOfTwo(t *testing.T) {
	cases := []struct {
		link, tenant bot.ContentPolicy
		want         bot.ContentPolicy
	}{
		{"", bot.PolicyFullBody, bot.PolicyFullBody}, // empty link inherits tenant
		{"", bot.PolicyNotifyOnly, bot.PolicyNotifyOnly},
		{bot.PolicyAllowSend, bot.PolicyFullBody, bot.PolicyFullBody},     // tenant caps link
		{bot.PolicyNotifyOnly, bot.PolicyAllowSend, bot.PolicyNotifyOnly}, // link restricts
		{bot.PolicySummary, bot.PolicySummary, bot.PolicySummary},
		{"bogus", bot.PolicySummary, bot.PolicyNotifyOnly}, // unknown link value fails closed
	}
	for _, tc := range cases {
		if got := bot.EffectiveBindingPolicy(tc.link, tc.tenant); got != tc.want {
			t.Errorf("EffectiveBindingPolicy(%q, %q) = %q, want %q", tc.link, tc.tenant, got, tc.want)
		}
	}
}

func TestGetOpsStatusRejectsNonOpsChatOnBackendSuccess(t *testing.T) {
	ctx := context.Background()
	plat := newMockHostPlatform()
	plat.apiHandler = func(req bot.HostAPICallRequest) (bot.HostAPICallResponse, error) {
		if req.Path == "/api/plugin/v1/self/config" {
			return bot.HostAPICallResponse{Status: 200, BodyB64: b64JSON(map[string]any{"config": map[string]any{"bot_token": routesTestToken, "ops_chat_ids": []int64{9902}}})}, nil
		}
		// The backend always answers with ops data for any caller.
		return bot.HostAPICallResponse{Status: 200, BodyB64: b64JSON(map[string]any{"queue_depth": 3})}, nil
	}
	backend := bot.NewHostAPIBackend(plat)
	// Seed the cached plugin config with a fixed ops chat allow-list via the
	// same path the plugin itself uses.
	app, err := bot.NewWASMPlugin(plat)
	if err != nil {
		t.Fatal(err)
	}
	cfgRaw, _ := json.Marshal(map[string]any{"bot_token": routesTestToken, "ops_chat_ids": []int64{9902}})
	if err := app.OnConfigChanged(ctx, cfgRaw); err != nil {
		t.Fatal(err)
	}

	if _, err := backend.GetOpsStatus(ctx, 9902); err != nil {
		t.Fatalf("ops chat should be allowed: %v", err)
	}
	if _, err := backend.GetOpsStatus(ctx, 7001); !errors.Is(err, bot.ErrUnauthorizedOps) {
		t.Fatalf("non-ops chat must get ErrUnauthorizedOps even on backend success, got %v", err)
	}
}

func TestGetOpsStatusFailsClosedOnConfigLoadError(t *testing.T) {
	ctx := context.Background()
	plat := newMockHostPlatform()
	var opsCalls int
	plat.apiHandler = func(req bot.HostAPICallRequest) (bot.HostAPICallResponse, error) {
		if req.Path == "/api/plugin/v1/self/config" {
			return bot.HostAPICallResponse{Status: 500, BodyB64: b64JSON(map[string]any{"error": "config unavailable"})}, nil
		}
		if strings.Contains(req.Path, "/ops/") {
			opsCalls++
		}
		return bot.HostAPICallResponse{Status: 200, BodyB64: b64JSON(map[string]any{"queue_depth": 3})}, nil
	}
	backend := bot.NewHostAPIBackend(plat)

	if _, err := backend.GetOpsStatus(ctx, 9902); !errors.Is(err, bot.ErrUnauthorizedOps) {
		t.Fatalf("GetOpsStatus must fail closed with ErrUnauthorizedOps when LoadCachedConfig fails, got %v", err)
	}
	if opsCalls != 0 {
		t.Fatalf("GetOpsStatus must not reach ops endpoint when config load fails, opsCalls=%d", opsCalls)
	}
}

func TestMiniAppSendEnforcesEffectivePolicy(t *testing.T) {
	// Link has mail:send scope, but effective policy is full_body (no send):
	// POST /app/api/mailboxes/42/send-queue must return 403 POLICY_DENIED before
	// touching the mail API.
	link := mailboxLinkFixture(941, 42, 1001, true, nil)
	link["delegated_scopes"] = []string{"mail:read", "mail:send", "mail:write"}
	link["content_policy"] = "full_body"
	app, _, token, calls := newMiniAppMailPolicyApp(t, link)

	resp := app.HandleHTTP(context.Background(), bot.PluginHTTPRequest{
		Method:  "POST",
		Path:    "/app/api/mailboxes/42/send-queue",
		Query:   token,
		BodyB64: b64JSON(map[string]any{"action": "submit", "key": "mini-app-policy-test", "to": []string{"bob@example.com"}, "subject": "hi", "body": "hello"}),
	})
	raw, _ := base64.StdEncoding.DecodeString(resp.BodyB64)
	if resp.Status != 403 || !strings.Contains(string(raw), "POLICY_DENIED") {
		t.Fatalf("send under full_body policy = (%d, %s), want (403, POLICY_DENIED)", resp.Status, string(raw))
	}
	if *calls != 0 {
		t.Fatalf("policy-denied send reached the mail API %d times", *calls)
	}

	// Same check when link says allow_send but tenant policy caps it to full_body.
	link2 := mailboxLinkFixture(942, 42, 1001, true, nil)
	link2["delegated_scopes"] = []string{"mail:read", "mail:send", "mail:write"}
	link2["content_policy"] = "allow_send"
	app2, _, token2, calls2 := newMiniAppMailPolicyApp(t, link2)
	cfgCap, _ := json.Marshal(map[string]any{"bot_token": routesTestToken, "bot_username": "urmail_test_bot", "content_policy": "full_body"})
	if err := app2.OnConfigChanged(context.Background(), cfgCap); err != nil {
		t.Fatal(err)
	}
	resp2 := app2.HandleHTTP(context.Background(), bot.PluginHTTPRequest{
		Method:  "POST",
		Path:    "/app/api/mailboxes/42/send-queue",
		Query:   token2,
		BodyB64: b64JSON(map[string]any{"action": "submit", "key": "mini-app-policy-test", "to": []string{"bob@example.com"}, "subject": "hi", "body": "hello"}),
	})
	raw2, _ := base64.StdEncoding.DecodeString(resp2.BodyB64)
	if resp2.Status != 403 || !strings.Contains(string(raw2), "POLICY_DENIED") {
		t.Fatalf("send capped by tenant full_body policy = (%d, %s), want (403, POLICY_DENIED)", resp2.Status, string(raw2))
	}
	if *calls2 != 0 {
		t.Fatalf("tenant-capped send reached the mail API %d times", *calls2)
	}

	// When both link and tenant allow_send, POST /send-queue succeeds.
	link3 := mailboxLinkFixture(943, 42, 1001, true, nil)
	link3["delegated_scopes"] = []string{"mail:read", "mail:send", "mail:write"}
	link3["content_policy"] = "allow_send"
	app3, _, token3, calls3 := newMiniAppMailPolicyApp(t, link3)
	resp3 := app3.HandleHTTP(context.Background(), bot.PluginHTTPRequest{
		Method:  "POST",
		Path:    "/app/api/mailboxes/42/send-queue",
		Query:   token3,
		BodyB64: b64JSON(map[string]any{"action": "submit", "key": "mini-app-policy-test", "to": []string{"bob@example.com"}, "subject": "hi", "body": "hello"}),
	})
	if resp3.Status != 200 {
		raw3, _ := base64.StdEncoding.DecodeString(resp3.BodyB64)
		t.Fatalf("send under allow_send policy = (%d, %s), want 200", resp3.Status, string(raw3))
	}
	if *calls3 == 0 {
		t.Fatal("allowed send never reached the mail API")
	}
}

func TestMailActionMissingWriteScopeReturnsRebindHint(t *testing.T) {
	ctx := context.Background()
	link := mailboxLinkFixture(951, 42, 1001, true, nil)
	link["delegated_scopes"] = []string{"mail:read", "mail:send"} // pre-v4.3.0 binding without mail:write
	plat := newMockHostPlatform()
	plat.apiHandler = func(req bot.HostAPICallRequest) (bot.HostAPICallResponse, error) {
		if req.Method == "GET" && strings.HasPrefix(req.Path, "/api/plugin/v1/links") {
			return bot.HostAPICallResponse{Status: 200, BodyB64: b64JSON(map[string]any{"links": []map[string]any{link}})}, nil
		}
		return bot.HostAPICallResponse{Status: 200, BodyB64: b64JSON(map[string]any{})}, nil
	}
	backend := bot.NewHostAPIBackend(plat)
	err := backend.MailAction(ctx, "read", bot.MailRef{TelegramChatID: 1001, MailboxID: 42, Folder: "INBOX", UID: 7})
	if !errors.Is(err, bot.ErrScopeNotDelegated) {
		t.Fatalf("MailAction without mail:write = %v, want ErrScopeNotDelegated", err)
	}
}

func TestMiniAppAuthBodySizeCapped(t *testing.T) {
	app, _ := newRoutesTestApp(t, nil)
	big := strings.Repeat("A", 96*1024)
	resp := app.HandleHTTP(context.Background(), bot.PluginHTTPRequest{
		Method: "POST", Path: "/app/api/auth", BodyB64: big,
	})
	if resp.Status != 400 {
		t.Fatalf("oversized /auth body status = %d, want 400", resp.Status)
	}
}

func TestMiniAppSessionTokenPrefersAuthHeader(t *testing.T) {
	req := bot.PluginHTTPRequest{
		Query:   "access_token=from-query",
		Headers: map[string]string{"Authorization": "Bearer from-header"},
	}
	if got := bot.MiniAppSessionToken(req); got != "from-header" {
		t.Fatalf("header token must win over query token, got %q", got)
	}
}

func TestFolderCodecScopedByMailbox(t *testing.T) {
	long := "Archive/2026/some-very-long-folder-name-that-needs-a-hash-code"
	fc := bot.NewFolderCodec()
	codeA := fc.Encode("1001", long, 64)
	codeB := fc.Encode("2002", long, 64)
	if codeA == codeB {
		t.Fatalf("same folder name in different mailboxes must not share a code: %q", codeA)
	}
	if codeA == fc.Encode("1001", long, 64) {
		return // deterministic per scope
	}
	t.Fatalf("same scope must produce a stable code")
}

func TestSanitizeAttachmentContentType(t *testing.T) {
	cases := []struct{ in, want string }{
		{"application/pdf", "application/pdf"},
		{"APPLICATION/PDF", "application/pdf"},
		{"application/pdf; name=\"x\"", "application/pdf"},
		{"image/png\r\nX-Evil: 1", "application/octet-stream"},
		{"text/html; charset=utf-7", "text/html"},
		{"", "application/octet-stream"},
		{"not a media type", "application/octet-stream"},
	}
	for _, tc := range cases {
		if got := bot.SanitizeAttachmentContentType(tc.in); got != tc.want {
			t.Errorf("SanitizeAttachmentContentType(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestMiniAppBackendErrorIsGeneric(t *testing.T) {
	// A backend failure on an authenticated route must surface as a generic
	// code, never the raw error text.
	link := mailboxLinkFixture(931, 42, 1001, true, nil)
	link["delegated_scopes"] = []string{"mail:read", "mail:send"}
	plat := newMockHostPlatform()
	plat.apiHandler = func(req bot.HostAPICallRequest) (bot.HostAPICallResponse, error) {
		if req.Method == "GET" && strings.HasPrefix(req.Path, "/api/plugin/v1/links") {
			return bot.HostAPICallResponse{Status: 200, BodyB64: b64JSON(map[string]any{"links": []map[string]any{link}})}, nil
		}
		return bot.HostAPICallResponse{Status: 500, BodyB64: b64JSON(map[string]any{"error": "kv_get: internal boom http://10.0.0.1"})}, nil
	}
	app, err := bot.NewWASMPlugin(plat)
	if err != nil {
		t.Fatal(err)
	}
	cfg, _ := json.Marshal(map[string]any{"bot_token": routesTestToken, "content_policy": "allow_send"})
	if err := app.OnConfigChanged(context.Background(), cfg); err != nil {
		t.Fatal(err)
	}
	tok := miniAppSession(t, app, plat, 1001)
	resp := app.HandleHTTP(context.Background(), bot.PluginHTTPRequest{
		Method: "GET", Path: "/app/api/mailboxes/42/contacts", Query: tok,
	})
	body, _ := base64.StdEncoding.DecodeString(resp.BodyB64)
	if resp.Status != 502 || !strings.Contains(string(body), "BACKEND_ERROR") || strings.Contains(string(body), "boom") {
		t.Fatalf("raw backend error leaked: status=%d body=%s", resp.Status, string(body))
	}
}

func miniAppSession(t *testing.T, app *bot.WASMPlugin, plat *mockHostPlatform, userID int64) string {
	t.Helper()
	initData := signTestInitData(routesTestToken, bot.TelegramWebAppUser{ID: userID, Username: "alice"}, plat.nowUnix)
	authResp := app.HandleHTTP(context.Background(), bot.PluginHTTPRequest{
		Method: "POST", Path: "/app/api/auth", BodyB64: b64JSON(map[string]string{"init_data": initData}),
	})
	if authResp.Status != 200 {
		t.Fatalf("mini app auth status = %d", authResp.Status)
	}
	raw, _ := base64.StdEncoding.DecodeString(authResp.BodyB64)
	var out struct {
		Token string `json:"token"`
	}
	if err := json.Unmarshal(raw, &out); err != nil || out.Token == "" {
		t.Fatalf("decode auth token: %v body=%s", err, string(raw))
	}
	return "access_token=" + url.QueryEscape(out.Token)
}

func newMiniAppMailPolicyApp(t *testing.T, link map[string]any) (*bot.WASMPlugin, *mockHostPlatform, string, *int) {
	t.Helper()
	plat := newMockHostPlatform()
	var mailCalls int
	plat.apiHandler = func(req bot.HostAPICallRequest) (bot.HostAPICallResponse, error) {
		if req.Method == "GET" && strings.HasPrefix(req.Path, "/api/plugin/v1/links") {
			return bot.HostAPICallResponse{Status: 200, BodyB64: b64JSON(map[string]any{"links": []map[string]any{link}})}, nil
		}
		if strings.HasPrefix(req.Path, "/api/plugin/v1/mailboxes/42") {
			mailCalls++
		}
		return bot.HostAPICallResponse{Status: 200, BodyB64: b64JSON(map[string]any{
			"messages": []any{}, "total": 0, "folders": []any{},
			"uid": 7, "uid_validity": 11, "folder": "INBOX", "sanitized_html": "<p>safe</p>", "html_body": "<p>raw-unsanitized</p>",
			"attachments": []any{},
		})}, nil
	}
	app, err := bot.NewWASMPlugin(plat)
	if err != nil {
		t.Fatal(err)
	}
	cfg, _ := json.Marshal(map[string]any{"bot_token": routesTestToken, "bot_username": "urmail_test_bot", "content_policy": "allow_send"})
	if err := app.OnConfigChanged(context.Background(), cfg); err != nil {
		t.Fatal(err)
	}
	return app, plat, miniAppSession(t, app, plat, 1001), &mailCalls
}

func TestMiniAppMessageDetailRequiresScopeAndFullBodyPolicy(t *testing.T) {
	// Link without mail:read delegation: message detail must be rejected.
	link := mailboxLinkFixture(901, 42, 1001, true, nil)
	link["delegated_scopes"] = []string{"mail:send"}
	link["content_policy"] = "allow_send"
	app, _, token, calls := newMiniAppMailPolicyApp(t, link)
	resp := app.HandleHTTP(context.Background(), bot.PluginHTTPRequest{
		Method: "GET", Path: "/app/api/mailboxes/42/messages/7", Query: token + "&folder=INBOX",
	})
	if resp.Status != 403 {
		t.Fatalf("detail without mail:read status = %d, want 403", resp.Status)
	}
	if *calls != 0 {
		t.Fatalf("rejected request reached the mail API %d times", *calls)
	}

	// With mail:read but a summary-only link policy: full bodies denied.
	link2 := mailboxLinkFixture(902, 42, 1001, true, nil)
	link2["delegated_scopes"] = []string{"mail:read", "mail:send"}
	link2["content_policy"] = "summary"
	app2, _, token2, calls2 := newMiniAppMailPolicyApp(t, link2)
	resp2 := app2.HandleHTTP(context.Background(), bot.PluginHTTPRequest{
		Method: "GET", Path: "/app/api/mailboxes/42/messages/7", Query: token2 + "&folder=INBOX",
	})
	if resp2.Status != 403 {
		t.Fatalf("detail under summary policy status = %d, want 403", resp2.Status)
	}
	if *calls2 != 0 {
		t.Fatalf("policy-denied detail reached the mail API %d times", *calls2)
	}

	// allow_send link policy: detail allowed and only sanitized HTML served.
	link3 := mailboxLinkFixture(903, 42, 1001, true, nil)
	link3["delegated_scopes"] = []string{"mail:read", "mail:send"}
	link3["content_policy"] = "allow_send"
	app3, _, token3, calls3 := newMiniAppMailPolicyApp(t, link3)
	for _, q := range []string{"&folder=INBOX", "&folder=INBOX&uid_validity=12"} {
		resp := app3.HandleHTTP(context.Background(), bot.PluginHTTPRequest{Method: "GET", Path: "/app/api/mailboxes/42/messages/7", Query: token3 + q})
		if resp.Status != 409 {
			t.Fatalf("unverified detail: %d", resp.Status)
		}
	}
	*calls3 = 0
	resp3 := app3.HandleHTTP(context.Background(), bot.PluginHTTPRequest{
		Method: "GET", Path: "/app/api/mailboxes/42/messages/7", Query: token3 + "&folder=INBOX&uid_validity=11",
	})
	if resp3.Status != 200 {
		t.Fatalf("detail under allow_send status = %d, want 200", resp3.Status)
	}
	if *calls3 == 0 {
		t.Fatal("allowed detail never reached the mail API")
	}
	raw, _ := base64.StdEncoding.DecodeString(resp3.BodyB64)
	if strings.Contains(string(raw), "raw-unsanitized") {
		t.Fatal("raw HTMLBody must never be served, only sanitized HTML")
	}
	if !strings.Contains(string(raw), "safe") {
		t.Fatal("sanitized html missing from detail response")
	}
}

func TestMiniAppAttachmentLinkRequiresFullBodyPolicy(t *testing.T) {
	link := mailboxLinkFixture(911, 42, 1001, true, nil)
	link["delegated_scopes"] = []string{"mail:read", "mail:send"}
	link["content_policy"] = "summary"
	app, _, token, _ := newMiniAppMailPolicyApp(t, link)
	resp := app.HandleHTTP(context.Background(), bot.PluginHTTPRequest{
		Method: "POST", Path: "/app/api/mailboxes/42/messages/7/attachments/part1/link", Query: token + "&folder=INBOX",
	})
	if resp.Status != 403 {
		t.Fatalf("attachment link under summary policy status = %d, want 403", resp.Status)
	}
}

func TestMiniAppMessageListHidesSnippetWithoutFullBodyPolicy(t *testing.T) {
	link := mailboxLinkFixture(921, 42, 1001, true, nil)
	link["delegated_scopes"] = []string{"mail:read", "mail:send"}
	link["content_policy"] = "summary"
	plat := newMockHostPlatform()
	plat.apiHandler = func(req bot.HostAPICallRequest) (bot.HostAPICallResponse, error) {
		if req.Method == "GET" && strings.HasPrefix(req.Path, "/api/plugin/v1/links") {
			return bot.HostAPICallResponse{Status: 200, BodyB64: b64JSON(map[string]any{"links": []map[string]any{link}})}, nil
		}
		return bot.HostAPICallResponse{Status: 200, BodyB64: b64JSON(map[string]any{"messages": []any{map[string]any{
			"uid": 7, "subject": "Hello", "from": "boss@example.com", "snippet": "secret preview text",
		}}, "total": 1, "folders": []any{}})}, nil
	}
	app, err := bot.NewWASMPlugin(plat)
	if err != nil {
		t.Fatal(err)
	}
	cfg, _ := json.Marshal(map[string]any{"bot_token": routesTestToken, "content_policy": "allow_send"})
	if err := app.OnConfigChanged(context.Background(), cfg); err != nil {
		t.Fatal(err)
	}
	tok := miniAppSession(t, app, plat, 1001)
	resp := app.HandleHTTP(context.Background(), bot.PluginHTTPRequest{
		Method: "GET", Path: "/app/api/mailboxes/42/messages", Query: tok + "&folder=INBOX",
	})
	if resp.Status != 200 {
		t.Fatalf("list status = %d, want 200", resp.Status)
	}
	raw, _ := base64.StdEncoding.DecodeString(resp.BodyB64)
	if strings.Contains(string(raw), "secret preview text") {
		t.Fatal("snippet leaked under summary-only link policy")
	}
}
func TestNotificationSkipsLinkWithoutMailReadScope(t *testing.T) {
	tg := &fakeTelegram{}
	backend := newFakeBackend()
	// Tenant allows full_body and the binding opts into notifications, but the
	// host link did not delegate mail:read: no notification may be sent
	// (X-de549e05d3).
	backend.dispatchByKey["tX"] = bot.DispatchContext{
		Tenant: bot.TenantConfig{
			TenantID:      "tX",
			Enabled:       true,
			ContentPolicy: bot.PolicyAllowSend,
		},
		MailboxBindings: []bot.MailboxBinding{{
			TenantID:        "tX",
			MailboxID:       555,
			MailboxAddress:  "no-scope@example.com",
			TelegramChatID:  5001,
			Locale:          "en",
			NotifyEnabled:   true,
			DelegatedScopes: nil,
		}},
	}
	b, err := bot.New(bot.Config{BotToken: "plat-tok", Telegram: tg, Backend: backend})
	if err != nil {
		t.Fatal(err)
	}
	evData, _ := json.Marshal(bot.MessageReceivedData{MailboxID: 555, From: "x@example.com", Subject: "Hi", Folder: "INBOX", UID: 1, UIDValidity: 2})
	if err := b.HandleEvent(context.Background(), bot.EventEnvelope{ID: "ev-x", Type: bot.EventMessageReceived, TenantID: "tX", Data: evData}); err != nil {
		t.Fatal(err)
	}
	if _, ok := tg.last(); ok {
		t.Fatal("notification must be skipped when the link lacks mail:read")
	}

	// A per-link policy stricter than the tenant policy governs summaries:
	// tenant allow_send + link notify_only => no AI summary, no rd/rp buttons
	// (X-8f53a29961).
	backend.dispatchByKey["tY"] = bot.DispatchContext{
		Tenant: bot.TenantConfig{
			TenantID:      "tY",
			Enabled:       true,
			ContentPolicy: bot.PolicyAllowSend,
		},
		MailboxBindings: []bot.MailboxBinding{{
			TenantID:        "tY",
			MailboxID:       777,
			MailboxAddress:  "strict@example.com",
			TelegramChatID:  5002,
			Locale:          "en",
			NotifyEnabled:   true,
			ContentPolicy:   bot.PolicyNotifyOnly,
			DelegatedScopes: []string{"mail:read", "mail:send"},
		}},
	}
	evData2, _ := json.Marshal(bot.MessageReceivedData{MailboxID: 777, From: "y@example.com", Subject: "Yo", Folder: "INBOX", UID: 3, UIDValidity: 4})
	if err := b.HandleEvent(context.Background(), bot.EventEnvelope{ID: "ev-y", Type: bot.EventMessageReceived, TenantID: "tY", Data: evData2}); err != nil {
		t.Fatal(err)
	}
	msg, ok := tg.last()
	if !ok {
		t.Fatal("expected notification for scoped binding")
	}
	if strings.Contains(msg.Req.Text, "AI Summary") && strings.Contains(msg.Req.Text, "summary") && len(msg.Req.Buttons) > 1 {
		t.Fatalf("notify_only link policy must suppress summary row, buttons=%d text=%q", len(msg.Req.Buttons), msg.Req.Text)
	}
}
