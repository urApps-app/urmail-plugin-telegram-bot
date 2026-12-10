package bot_test

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/urApps-app/urmail-plugin-telegram-bot/bot"
)

const routesTestToken = "123456:ROUTES_TOKEN"

func newRoutesTestApp(t *testing.T, cfg map[string]any) (*bot.WASMPlugin, *mockHostPlatform) {
	t.Helper()
	plat := newMockHostPlatform()
	plat.apiHandler = func(req bot.HostAPICallRequest) (bot.HostAPICallResponse, error) {
		return bot.HostAPICallResponse{Status: 200, BodyB64: b64JSON(map[string]any{})}, nil
	}
	app, err := bot.NewWASMPlugin(plat)
	if err != nil {
		t.Fatalf("NewWASMPlugin: %v", err)
	}
	if cfg == nil {
		cfg = map[string]any{}
	}
	if _, ok := cfg["bot_token"]; !ok {
		cfg["bot_token"] = routesTestToken
	}
	raw, _ := json.Marshal(cfg)
	if err := app.OnConfigChanged(context.Background(), raw); err != nil {
		t.Fatalf("OnConfigChanged: %v", err)
	}
	return app, plat
}

func emptyUpdateBody() string { return b64JSON(bot.TelegramUpdate{UpdateID: 7}) }

// The host forwards only an allowlist of headers, so the webhook secret has to
// be accepted from the URL path; the header stays an optional fallback.
func TestWebhookRelativeRoutesAndSecret(t *testing.T) {
	app, _ := newRoutesTestApp(t, map[string]any{"mode": "webhook"})
	secret := bot.DeriveWebhookSecret(routesTestToken)
	ctx := context.Background()

	cases := []struct {
		name string
		req  bot.PluginHTTPRequest
		want int
	}{
		{"path secret", bot.PluginHTTPRequest{Method: "POST", Path: "/webhook/" + secret, BasePath: "/_plugin/telegram-bot", BodyB64: emptyUpdateBody()}, 200},
		{"path secret, no base path (older host)", bot.PluginHTTPRequest{Method: "POST", Path: "/webhook/" + secret, BodyB64: emptyUpdateBody()}, 200},
		{"path secret with query string in Path", bot.PluginHTTPRequest{Method: "POST", Path: "/webhook/" + secret + "?x=1", BodyB64: emptyUpdateBody()}, 200},
		{"header secret fallback", bot.PluginHTTPRequest{Method: "POST", Path: "/webhook", Headers: map[string]string{"x-telegram-bot-api-secret-token": secret}, BodyB64: emptyUpdateBody()}, 200},
		{"host mistakenly passes full path", bot.PluginHTTPRequest{Method: "POST", Path: "/_plugin/telegram-bot/webhook/" + secret, BasePath: "/_plugin/telegram-bot", BodyB64: emptyUpdateBody()}, 200},
		{"no secret", bot.PluginHTTPRequest{Method: "POST", Path: "/webhook", BodyB64: emptyUpdateBody()}, 401},
		{"wrong path secret", bot.PluginHTTPRequest{Method: "POST", Path: "/webhook/" + strings.Repeat("0", len(secret)), BodyB64: emptyUpdateBody()}, 401},
		{"wrong header secret", bot.PluginHTTPRequest{Method: "POST", Path: "/webhook", Headers: map[string]string{"X-Telegram-Bot-Api-Secret-Token": "nope"}, BodyB64: emptyUpdateBody()}, 401},
		{"forged mailbox header is not a credential", bot.PluginHTTPRequest{Method: "POST", Path: "/webhook", Headers: map[string]string{"X-Urmail-Mailbox-ID": "1", "Cookie": "s=1", "Authorization": "Bearer x"}, BodyB64: emptyUpdateBody()}, 401},
		{"GET is not a webhook", bot.PluginHTTPRequest{Method: "GET", Path: "/webhook/" + secret}, 404},
		{"legacy absolute path is gone", bot.PluginHTTPRequest{Method: "POST", Path: "/hooks/telegram/webhook", Headers: map[string]string{"X-Telegram-Bot-Api-Secret-Token": secret}, BodyB64: emptyUpdateBody()}, 404},
		{"legacy alias is gone", bot.PluginHTTPRequest{Method: "POST", Path: "/telegram/webhook", Headers: map[string]string{"X-Telegram-Bot-Api-Secret-Token": secret}, BodyB64: emptyUpdateBody()}, 404},
		{"/webhookx is not under /webhook", bot.PluginHTTPRequest{Method: "POST", Path: "/webhookx/" + secret, BodyB64: emptyUpdateBody()}, 404},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := app.HandleHTTP(ctx, tc.req).Status; got != tc.want {
				t.Fatalf("status = %d, want %d", got, tc.want)
			}
		})
	}
}

// Mailbox-scoped handlers trust X-Urmail-Mailbox-ID, which only the host-internal
// bridge sets. They are not declared as public routes, and without the header
// they must refuse.
func TestMailboxHandlersRequireHostIdentity(t *testing.T) {
	app, _ := newRoutesTestApp(t, nil)
	ctx := context.Background()
	for _, tc := range []struct{ method, path string }{
		{"GET", "/status"}, {"GET", "/widget"}, {"POST", "/link-code"}, {"POST", "/unlink"},
		{"DELETE", "/links/1"}, {"GET", "/preferences"}, {"PATCH", "/preferences"},
	} {
		resp := app.HandleHTTP(ctx, bot.PluginHTTPRequest{Method: tc.method, Path: tc.path, Headers: map[string]string{
			"Cookie": "urmail_session=abc", "Authorization": "Bearer abc",
		}})
		if resp.Status != 401 {
			t.Errorf("%s %s without host identity: status = %d, want 401", tc.method, tc.path, resp.Status)
		}
	}
	// Garbage identity values are not accepted either.
	for _, v := range []string{"", "0", "-5", "abc", "1;2"} {
		resp := app.HandleHTTP(ctx, bot.PluginHTTPRequest{Method: "GET", Path: "/status", Headers: map[string]string{"X-Urmail-Mailbox-ID": v}})
		if resp.Status != 401 {
			t.Errorf("X-Urmail-Mailbox-ID=%q: status = %d, want 401", v, resp.Status)
		}
	}
}

// Mini App API identity is derived only from the signed session token. A forged
// X-Urmail-Mailbox-ID / Cookie / mailbox header on a public route must not help.
func TestMiniAppAPIIgnoresClientIdentityHeaders(t *testing.T) {
	app, plat := newRoutesTestApp(t, map[string]any{"ops_chat_ids": []int64{1001}})
	ctx := context.Background()

	forged := map[string]string{
		"X-Urmail-Mailbox-ID": "1", "X-Urmail-Tenant-ID": "1", "X-Mailbox-ID": "1",
		"X-Forwarded-For": "127.0.0.1", "Cookie": "urmail_session=abc; urmail_csrf=zzz",
	}
	for _, path := range []string{"/app/api/me", "/app/api/ops/status", "/app/api/messages/unified", "/app/api/mailboxes/1/folders", "/app/api/mailboxes/1/messages"} {
		resp := app.HandleHTTP(ctx, bot.PluginHTTPRequest{Method: "GET", Path: path, BasePath: "/_plugin/telegram-bot", Headers: forged})
		if resp.Status != 401 {
			t.Errorf("GET %s with forged headers: status = %d, want 401", path, resp.Status)
		}
	}
	for _, q := range []string{"access_token=urmt_bogus.sig", "access_token=", "token=whatever"} {
		resp := app.HandleHTTP(ctx, bot.PluginHTTPRequest{Method: "GET", Path: "/app/api/me", Query: q})
		if resp.Status != 401 {
			t.Errorf("query %q: status = %d, want 401", q, resp.Status)
		}
	}

	// Real flow: initData -> token -> query-string token accepted; header token accepted too.
	initData := signTestInitData(routesTestToken, bot.TelegramWebAppUser{ID: 1001, Username: "alice"}, plat.nowUnix)
	authResp := app.HandleHTTP(ctx, bot.PluginHTTPRequest{Method: "POST", Path: "/app/api/auth", BodyB64: b64JSON(map[string]string{"init_data": initData})})
	if authResp.Status != 200 {
		t.Fatalf("auth status = %d", authResp.Status)
	}
	var out struct {
		Token string `json:"token"`
	}
	raw, _ := base64.StdEncoding.DecodeString(authResp.BodyB64)
	_ = json.Unmarshal(raw, &out)
	if !strings.HasPrefix(out.Token, "urmt_") {
		t.Fatalf("unexpected token %q", out.Token)
	}
	if got := app.HandleHTTP(ctx, bot.PluginHTTPRequest{Method: "GET", Path: "/app/api/me", Query: "access_token=" + url.QueryEscape(out.Token)}).Status; got != 200 {
		t.Errorf("query token: status = %d, want 200", got)
	}
	if got := app.HandleHTTP(ctx, bot.PluginHTTPRequest{Method: "GET", Path: "/app/api/me?access_token=" + url.QueryEscape(out.Token)}).Status; got != 200 {
		t.Errorf("token embedded in Path: status = %d, want 200", got)
	}
	if got := app.HandleHTTP(ctx, bot.PluginHTTPRequest{Method: "GET", Path: "/app/api/me", Headers: map[string]string{"authorization": "Bearer " + out.Token}}).Status; got != 200 {
		t.Errorf("bearer header fallback: status = %d, want 200", got)
	}
	// Token for the user, forged mailbox header for someone else: identity stays the token's.
	resp := app.HandleHTTP(ctx, bot.PluginHTTPRequest{Method: "GET", Path: "/app/api/me", Query: "access_token=" + url.QueryEscape(out.Token), Headers: forged})
	var me struct {
		TelegramUserID int64 `json:"telegram_user_id"`
	}
	raw, _ = base64.StdEncoding.DecodeString(resp.BodyB64)
	_ = json.Unmarshal(raw, &me)
	if resp.Status != 200 || me.TelegramUserID != 1001 {
		t.Errorf("identity must come from the session token only, got status=%d body=%s", resp.Status, string(raw))
	}
	if cc := resp.Headers["Cache-Control"]; cc != "no-store" {
		t.Errorf("API responses must be no-store, got %q", cc)
	}
}

func TestMiniAppAuthRejectsInvalidInitData(t *testing.T) {
	app, plat := newRoutesTestApp(t, nil)
	ctx := context.Background()
	post := func(initData string) int {
		return app.HandleHTTP(ctx, bot.PluginHTTPRequest{Method: "POST", Path: "/app/api/auth", BodyB64: b64JSON(map[string]string{"init_data": initData})}).Status
	}
	user := bot.TelegramWebAppUser{ID: 42, Username: "bob"}
	good := signTestInitData(routesTestToken, user, plat.nowUnix)
	if got := post(good); got != 200 {
		t.Fatalf("valid initData: status = %d", got)
	}
	if got := post(signTestInitData("999:OTHER_BOT", user, plat.nowUnix)); got != 401 {
		t.Errorf("initData signed with another bot token: status = %d, want 401", got)
	}
	if got := post(signTestInitData(routesTestToken, user, plat.nowUnix-int64((10*time.Minute).Seconds()))); got != 401 {
		t.Errorf("expired initData: status = %d, want 401", got)
	}
	tampered := strings.Replace(good, "bob", "eve", 1)
	if got := post(tampered); got != 401 {
		t.Errorf("tampered initData: status = %d, want 401", got)
	}
	if got := post(""); got != 400 {
		t.Errorf("empty initData: status = %d, want 400", got)
	}
}

func TestVerifyInitData(t *testing.T) {
	now := time.Unix(1700000000, 0)
	user := bot.TelegramWebAppUser{ID: 7, Username: "@carol"}
	good := signTestInitData(routesTestToken, user, now.Unix())

	got, err := bot.VerifyInitData(good, routesTestToken, now)
	if err != nil || got.ID != 7 || got.Username != "carol" {
		t.Fatalf("valid initData: user=%+v err=%v", got, err)
	}
	if _, err := bot.VerifyInitData(good, "", now); err == nil {
		t.Error("empty bot token must fail")
	}
	if _, err := bot.VerifyInitData(good, "1:WRONG", now); err == nil {
		t.Error("wrong bot token must fail")
	}
	if _, err := bot.VerifyInitData(good, routesTestToken, now.Add(6*time.Minute)); err != bot.ErrExpiredInitData {
		t.Errorf("stale initData: err = %v, want ErrExpiredInitData", err)
	}
	if _, err := bot.VerifyInitData(good, routesTestToken, now.Add(-2*time.Minute)); err != bot.ErrExpiredInitData {
		t.Errorf("future initData: err = %v, want ErrExpiredInitData", err)
	}
	noHash := strings.Join(filterParams(strings.Split(good, "&"), "hash="), "&")
	if _, err := bot.VerifyInitData(noHash, routesTestToken, now); err == nil {
		t.Error("missing hash must fail")
	}
	if _, err := bot.VerifyInitData("not a query %zz", routesTestToken, now); err == nil {
		t.Error("garbage must fail")
	}
}

func filterParams(parts []string, dropPrefix string) []string {
	out := parts[:0:0]
	for _, p := range parts {
		if !strings.HasPrefix(p, dropPrefix) {
			out = append(out, p)
		}
	}
	return out
}

// Config written by plugin <= 3.0.x holds legacy URLs; they must be migrated
// to the namespaced routes, with the webhook secret embedded in the path.
func TestRuntimeConfigMigratesLegacyURLs(t *testing.T) {
	secret := bot.DeriveWebhookSecret(routesTestToken)
	cases := []struct {
		name                 string
		cfg                  bot.PluginConfigData
		wantMiniApp, wantWeb string
	}{
		{
			name:        "legacy explicit urls",
			cfg:         bot.PluginConfigData{BotToken: routesTestToken, WebhookURL: "https://mail.example.com/hooks/telegram/webhook", MiniAppURL: "https://mail.example.com/tg-app"},
			wantMiniApp: "https://mail.example.com/_plugin/telegram-bot/app",
			wantWeb:     "https://mail.example.com/_plugin/telegram-bot/webhook/" + secret,
		},
		{
			name:        "legacy mini app with trailing slash and query",
			cfg:         bot.PluginConfigData{BotToken: routesTestToken, MiniAppURL: "https://mail.example.com/tg-app/?tab=compose"},
			wantMiniApp: "https://mail.example.com/_plugin/telegram-bot/app?tab=compose",
		},
		{
			name:        "mini app derived from webhook host",
			cfg:         bot.PluginConfigData{BotToken: routesTestToken, WebhookURL: "https://mail.example.com/_plugin/telegram-bot/webhook"},
			wantMiniApp: "https://mail.example.com/_plugin/telegram-bot/app",
			wantWeb:     "https://mail.example.com/_plugin/telegram-bot/webhook/" + secret,
		},
		{
			name:        "already migrated stays untouched",
			cfg:         bot.PluginConfigData{BotToken: routesTestToken, WebhookURL: "https://mail.example.com/_plugin/telegram-bot/webhook/" + secret, MiniAppURL: "https://mail.example.com/_plugin/telegram-bot/app"},
			wantMiniApp: "https://mail.example.com/_plugin/telegram-bot/app",
			wantWeb:     "https://mail.example.com/_plugin/telegram-bot/webhook/" + secret,
		},
		{
			name:        "custom proxy path untouched",
			cfg:         bot.PluginConfigData{BotToken: routesTestToken, WebhookURL: "https://hooks.example.org/custom/tg", MiniAppURL: "https://app.example.org/mail"},
			wantMiniApp: "https://app.example.org/mail",
			wantWeb:     "https://hooks.example.org/custom/tg",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rc := tc.cfg.ToRuntimeConfig()
			if rc.MiniAppURL != tc.wantMiniApp {
				t.Errorf("MiniAppURL = %q, want %q", rc.MiniAppURL, tc.wantMiniApp)
			}
			if rc.WebhookURL != tc.wantWeb {
				t.Errorf("WebhookURL = %q, want %q", rc.WebhookURL, tc.wantWeb)
			}
		})
	}
}

// With no webhook_url configured, "test connection" derives it from the platform
// site URL using the namespaced route, and never echoes the secret back.
func TestTestActionDerivesWebhookFromSiteURL(t *testing.T) {
	plat := newMockHostPlatform()
	plat.apiHandler = func(req bot.HostAPICallRequest) (bot.HostAPICallResponse, error) {
		if req.Path == "/api/plugin/v1/self/site" {
			return bot.HostAPICallResponse{Status: 200, BodyB64: b64JSON(map[string]any{"base_url": "https://mail.example.com/"})}, nil
		}
		return bot.HostAPICallResponse{Status: 200, BodyB64: b64JSON(map[string]any{})}, nil
	}
	plat.httpHandler = func(req bot.HostHTTPRequest) (bot.HostHTTPResponse, error) {
		body := `{"ok":true,"result":true}`
		if strings.HasSuffix(req.URL, "/getMe") {
			body = `{"ok":true,"result":{"id":9,"is_bot":true,"first_name":"B","username":"b_bot"}}`
		}
		return bot.HostHTTPResponse{Status: 200, BodyB64: base64.StdEncoding.EncodeToString([]byte(body))}, nil
	}
	app, err := bot.NewWASMPlugin(plat)
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(map[string]any{"bot_token": routesTestToken, "mode": "webhook"})
	ctx := context.Background()
	if err := app.OnConfigChanged(ctx, raw); err != nil {
		t.Fatal(err)
	}
	resp := app.OnAction(ctx, bot.PluginActionRequest{ActionID: "test"})
	if !resp.OK {
		t.Fatalf("test action failed: %s", resp.Error)
	}
	want := "https://mail.example.com/_plugin/telegram-bot/webhook/" + bot.DeriveWebhookSecret(routesTestToken)
	var sawSet bool
	for _, hr := range plat.httpReqs {
		if strings.HasSuffix(hr.URL, "/setWebhook") {
			b, _ := base64.StdEncoding.DecodeString(hr.BodyB64)
			sawSet = strings.Contains(string(b), want)
		}
	}
	if !sawSet {
		t.Fatalf("setWebhook not called with %q", want)
	}
	if strings.Contains(string(resp.Data), bot.DeriveWebhookSecret(routesTestToken)) {
		t.Errorf("action response leaks webhook secret: %s", resp.Data)
	}
}

func decodeJSONResp(t *testing.T, resp bot.PluginHTTPResponse) map[string]any {
	t.Helper()
	raw, err := base64.StdEncoding.DecodeString(resp.BodyB64)
	if err != nil {
		t.Fatalf("decode body: %v", err)
	}
	var out map[string]any
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatalf("unmarshal body %q: %v", raw, err)
	}
	return out
}

// POST /bind-info is the generic "how do I present this bind token" RPC the
// core calls; the t.me deep link lives here, not in the core.
func TestBindInfoReturnsDeepLinkAndHint(t *testing.T) {
	app, _ := newRoutesTestApp(t, map[string]any{"bot_username": "@urmail_test_bot"})
	token := strings.Repeat("ab12", 12)
	resp := app.HandleHTTP(context.Background(), bot.PluginHTTPRequest{
		Method:  "POST",
		Path:    "/bind-info",
		Headers: map[string]string{"X-Urmail-Mailbox-ID": "42"},
		BodyB64: b64JSON(map[string]string{"token": token}),
	})
	if resp.Status != 200 {
		t.Fatalf("status=%d body=%s", resp.Status, resp.BodyB64)
	}
	out := decodeJSONResp(t, resp)
	if want := "https://t.me/urmail_test_bot?start=bind_" + token; out["deep_link_url"] != want {
		t.Fatalf("deep_link_url=%v want %s", out["deep_link_url"], want)
	}
	if out["bind_command"] != "/bind "+token {
		t.Fatalf("bind_command=%v", out["bind_command"])
	}
	if hint, _ := out["bind_hint"].(string); !strings.Contains(hint, "@urmail_test_bot") {
		t.Fatalf("bind_hint=%v", out["bind_hint"])
	}
}

func TestBindInfoWithoutBotUsernameOmitsDeepLink(t *testing.T) {
	app, _ := newRoutesTestApp(t, nil)
	resp := app.HandleHTTP(context.Background(), bot.PluginHTTPRequest{
		Method:  "POST",
		Path:    "/bind-info",
		Headers: map[string]string{"X-Urmail-Mailbox-ID": "42"},
		BodyB64: b64JSON(map[string]string{"token": "abcdef0123456789"}),
	})
	if resp.Status != 200 {
		t.Fatalf("status=%d", resp.Status)
	}
	out := decodeJSONResp(t, resp)
	if _, ok := out["deep_link_url"]; ok {
		t.Fatalf("deep_link_url must be omitted without a bot username: %v", out)
	}
	if out["bind_command"] != "/bind abcdef0123456789" || out["bind_hint"] == "" {
		t.Fatalf("unexpected body: %v", out)
	}
}

func TestBindInfoRejectsBadInput(t *testing.T) {
	app, _ := newRoutesTestApp(t, map[string]any{"bot_username": "urmail_test_bot"})
	call := func(headers map[string]string, body string) int {
		return app.HandleHTTP(context.Background(), bot.PluginHTTPRequest{
			Method: "POST", Path: "/bind-info", Headers: headers, BodyB64: body,
		}).Status
	}
	mb := map[string]string{"X-Urmail-Mailbox-ID": "42"}
	if got := call(nil, b64JSON(map[string]string{"token": "abcdef0123456789"})); got != 401 {
		t.Fatalf("missing mailbox header: status=%d want 401", got)
	}
	if got := call(mb, b64JSON(map[string]string{"token": "abc"})); got != 400 {
		t.Fatalf("short token: status=%d want 400", got)
	}
	if got := call(mb, b64JSON(map[string]string{"token": "abcdef01&evil=1 23456"})); got != 400 {
		t.Fatalf("token with URL metacharacters: status=%d want 400", got)
	}
	if got := call(mb, base64.StdEncoding.EncodeToString([]byte("not json"))); got != 400 {
		t.Fatalf("invalid json: status=%d want 400", got)
	}
}

func TestMailboxStatusCarriesGenericBindPresentation(t *testing.T) {
	app, _ := newRoutesTestApp(t, map[string]any{"bot_username": "@urmail_test_bot"})
	resp := app.HandleHTTP(context.Background(), bot.PluginHTTPRequest{
		Method:  "GET",
		Path:    "/status",
		Headers: map[string]string{"X-Urmail-Mailbox-ID": "42"},
	})
	if resp.Status != 200 {
		t.Fatalf("status=%d", resp.Status)
	}
	out := decodeJSONResp(t, resp)
	if out["deep_link_url"] != "https://t.me/urmail_test_bot" {
		t.Fatalf("deep_link_url=%v", out["deep_link_url"])
	}
	if out["bind_hint"] == "" || out["bot_username"] != "@urmail_test_bot" {
		t.Fatalf("unexpected body: %v", out)
	}
}
