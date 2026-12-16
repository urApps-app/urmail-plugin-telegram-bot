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

const testResponderScope = "auth:challenge:respond"

func responderBinding(chatID, mailboxID int64, email string, scopes ...string) bot.MailboxBinding {
	return bot.MailboxBinding{
		TenantID:        "1",
		MailboxID:       mailboxID,
		MailboxAddress:  email,
		TelegramChatID:  chatID,
		TelegramUserID:  chatID,
		Locale:          "en",
		IsDefault:       true,
		NotifyEnabled:   true,
		DelegatedScopes: scopes,
	}
}

func newChallengeResponderBot(t *testing.T, now time.Time) (*bot.Bot, *fakeTelegram, *fakeBackend, int64) {
	t.Helper()
	tg := &fakeTelegram{}
	backend := newFakeBackend()
	const chatID int64 = 8001
	active := responderBinding(chatID, 42, "alice@example.com", "mail:read", testResponderScope)
	backend.dispatchByKey[bot.EventAuthLoginChallenge+":1:"] = bot.DispatchContext{
		Tenant:          bot.TenantConfig{TenantID: "1", Enabled: true},
		MailboxBindings: []bot.MailboxBinding{active},
	}
	backend.mailboxesByChat[chatID] = []bot.MailboxBinding{active}
	b, err := bot.New(bot.Config{
		BotToken: "tok",
		Telegram: tg,
		Backend:  backend,
		Now:      func() time.Time { return now },
	})
	if err != nil {
		t.Fatal(err)
	}
	return b, tg, backend, chatID
}

func emitLoginChallenge(t *testing.T, b *bot.Bot, challengeID string, mailboxID int64, email string) {
	t.Helper()
	raw, _ := json.Marshal(bot.LoginChallengeData{
		ChallengeID: challengeID,
		MailboxID:   mailboxID,
		Email:       email,
	})
	if err := b.HandleEvent(context.Background(), bot.EventEnvelope{
		Type:     bot.EventAuthLoginChallenge,
		TenantID: "1",
		Data:     raw,
	}); err != nil {
		t.Fatalf("emit login challenge %s: %v", challengeID, err)
	}
}

func clickChallengeCallback(t *testing.T, b *bot.Bot, tg *fakeTelegram, chatID int64, msgID int64, data string) {
	t.Helper()
	if err := b.HandleUpdate(context.Background(), bot.TelegramUpdate{
		CallbackQuery: &bot.TelegramCallbackQuery{
			ID:   "cb-" + data,
			From: bot.TelegramUser{ID: chatID, LanguageCode: "en"},
			Message: &bot.TelegramMessage{
				MessageID: msgID,
				Chat:      bot.TelegramChat{ID: chatID, Type: "private"},
				Text:      "login challenge",
			},
			Data: data,
		},
	}); err != nil {
		t.Fatalf("click %q: %v", data, err)
	}
}

func lastCallbackAck(t *testing.T, tg *fakeTelegram) string {
	t.Helper()
	if len(tg.callbacks) == 0 {
		t.Fatal("expected a callback answer")
	}
	return tg.callbacks[len(tg.callbacks)-1]
}

func approveConfirmCallback(t *testing.T, tg *fakeTelegram, editsBefore int) string {
	t.Helper()
	if len(tg.edits) <= editsBefore {
		t.Fatalf("expected an approve confirmation card, edits before=%d after=%d", editsBefore, len(tg.edits))
	}
	edit := tg.edits[len(tg.edits)-1]
	if len(edit.Buttons) == 0 || len(edit.Buttons[0]) == 0 {
		t.Fatalf("confirmation edit has no buttons: %+v", edit.Buttons)
	}
	cb := edit.Buttons[0][0].CallbackData
	if !strings.HasPrefix(cb, "cf:y:") {
		t.Fatalf("expected cf:y confirmation callback, got %q", cb)
	}
	return cb
}

// F-b2b4c613f8: approve must re-check the chat's current delegated responder
// binding both when showing the confirmation card and when confirming it.
func TestLoginChallengeApproveRechecksResponderBinding(t *testing.T) {
	now := time.Date(2026, 12, 16, 12, 0, 0, 0, time.UTC)
	b, tg, backend, chatID := newChallengeResponderBot(t, now)

	// Unknown challenge messages fail closed.
	clickChallengeCallback(t, b, tg, chatID, 100, "mfa:y:chal-unknown")
	if len(backend.challenges) != 0 || len(tg.edits) != 0 {
		t.Fatalf("unknown challenge must be rejected without a confirm card: challenges=%+v edits=%d", backend.challenges, len(tg.edits))
	}
	if ack := lastCallbackAck(t, tg); !strings.Contains(strings.ToLower(ack), "bind") {
		t.Fatalf("expected bind-required ack for unknown challenge, got %q", ack)
	}

	// Active delegated responder can still approve after two-step confirmation.
	emitLoginChallenge(t, b, "chal-ok", 42, "alice@example.com")
	editsBefore := len(tg.edits)
	clickChallengeCallback(t, b, tg, chatID, 101, "mfa:y:chal-ok")
	confirmCB := approveConfirmCallback(t, tg, editsBefore)
	clickChallengeCallback(t, b, tg, chatID, 101, confirmCB)
	if len(backend.challenges) != 1 || !backend.challenges[0].Approved || backend.challenges[0].ChallengeID != "chal-ok" {
		t.Fatalf("expected active responder approval, got %+v", backend.challenges)
	}

	// Delegated scope removed after the challenge: no confirm card.
	emitLoginChallenge(t, b, "chal-scope-gone", 42, "alice@example.com")
	backend.mailboxesByChat[chatID] = []bot.MailboxBinding{
		responderBinding(chatID, 42, "alice@example.com", "mail:read"),
	}
	editsBefore = len(tg.edits)
	clickChallengeCallback(t, b, tg, chatID, 102, "mfa:y:chal-scope-gone")
	if len(tg.edits) != editsBefore || len(backend.challenges) != 1 {
		t.Fatalf("scope-less responder must be rejected: edits=%d challenges=%+v", len(tg.edits), backend.challenges)
	}
	if ack := lastCallbackAck(t, tg); !strings.Contains(strings.ToLower(ack), "bind") {
		t.Fatalf("expected bind-required ack for missing scope, got %q", ack)
	}

	// Binding revoked between the approval card and its confirmation.
	backend.mailboxesByChat[chatID] = []bot.MailboxBinding{
		responderBinding(chatID, 42, "alice@example.com", "mail:read", testResponderScope),
	}
	emitLoginChallenge(t, b, "chal-revoked", 42, "alice@example.com")
	editsBefore = len(tg.edits)
	clickChallengeCallback(t, b, tg, chatID, 103, "mfa:y:chal-revoked")
	confirmCB = approveConfirmCallback(t, tg, editsBefore)
	backend.mailboxesByChat[chatID] = nil
	clickChallengeCallback(t, b, tg, chatID, 103, confirmCB)
	if len(backend.challenges) != 1 {
		t.Fatalf("revoked responder must not approve: %+v", backend.challenges)
	}
	if ack := lastCallbackAck(t, tg); !strings.Contains(strings.ToLower(ack), "bind") {
		t.Fatalf("expected bind-required ack for revoked responder, got %q", ack)
	}

	// Unbound chat cannot even open a new approval confirmation.
	emitLoginChallenge(t, b, "chal-unbound", 42, "alice@example.com")
	editsBefore = len(tg.edits)
	clickChallengeCallback(t, b, tg, chatID, 104, "mfa:y:chal-unbound")
	if len(tg.edits) != editsBefore || len(backend.challenges) != 1 {
		t.Fatalf("unbound chat must be rejected: edits=%d challenges=%+v", len(tg.edits), backend.challenges)
	}
}

// F-b2b4c613f8: deny must re-check the chat's current binding and scope before
// calling RespondLoginChallenge.
func TestLoginChallengeDenyRechecksResponderBinding(t *testing.T) {
	now := time.Date(2026, 12, 16, 12, 0, 0, 0, time.UTC)
	b, tg, backend, chatID := newChallengeResponderBot(t, now)

	emitLoginChallenge(t, b, "chal-deny", 42, "alice@example.com")
	// Scope removed before deny: rejected.
	backend.mailboxesByChat[chatID] = []bot.MailboxBinding{
		responderBinding(chatID, 42, "alice@example.com", "mail:read"),
	}
	clickChallengeCallback(t, b, tg, chatID, 201, "mfa:n:chal-deny")
	if len(backend.challenges) != 0 {
		t.Fatalf("scope-less responder must not deny: %+v", backend.challenges)
	}
	if ack := lastCallbackAck(t, tg); !strings.Contains(strings.ToLower(ack), "bind") {
		t.Fatalf("expected bind-required ack for missing scope, got %q", ack)
	}

	// Restored scope lets an active responder deny.
	backend.mailboxesByChat[chatID] = []bot.MailboxBinding{
		responderBinding(chatID, 42, "alice@example.com", "mail:read", testResponderScope),
	}
	clickChallengeCallback(t, b, tg, chatID, 201, "mfa:n:chal-deny")
	if len(backend.challenges) != 1 || backend.challenges[0].Approved || backend.challenges[0].ChallengeID != "chal-deny" {
		t.Fatalf("expected active responder denial, got %+v", backend.challenges)
	}

	// Unbound chat cannot deny a later challenge.
	emitLoginChallenge(t, b, "chal-deny-unbound", 42, "alice@example.com")
	backend.mailboxesByChat[chatID] = nil
	clickChallengeCallback(t, b, tg, chatID, 202, "mfa:n:chal-deny-unbound")
	if len(backend.challenges) != 1 {
		t.Fatalf("unbound chat must not deny: %+v", backend.challenges)
	}

	// Unknown challenge deny is rejected too.
	clickChallengeCallback(t, b, tg, chatID, 203, "mfa:n:chal-never-sent")
	if len(backend.challenges) != 1 {
		t.Fatalf("unknown challenge deny must be rejected: %+v", backend.challenges)
	}
}

// F-b2b4c613f8 end-to-end: a challenge delivered while the link was active
// cannot be approved after the host marks the link revoked.
func TestLoginChallengeApproveRejectsRevokedHostLink(t *testing.T) {
	chatID := int64(8001)
	links := []map[string]any{
		mailboxLinkFixture(901, 42, chatID, true, func(m map[string]any) {
			m["delegated_scopes"] = []string{"mail:read", testResponderScope}
		}),
	}
	plat, rec := newMailBindingPlatform(links)
	backend := bot.NewHostAPIBackend(plat)
	tg := &fakeTelegram{}
	b, err := bot.New(bot.Config{BotToken: "tok", Telegram: tg, Backend: backend})
	if err != nil {
		t.Fatal(err)
	}
	emitLoginChallenge(t, b, "chal-host-revoked", 42, "mailbox-42@example.com")
	editsBefore := len(tg.edits)
	clickChallengeCallback(t, b, tg, chatID, 301, "mfa:y:chal-host-revoked")
	confirmCB := approveConfirmCallback(t, tg, editsBefore)

	// Host revokes the link before the user confirms approval.
	links[0]["revoked_at"] = time.Now().Add(-time.Minute).UTC().Format(time.RFC3339)
	clickChallengeCallback(t, b, tg, chatID, 301, confirmCB)
	for _, call := range rec.snapshot() {
		if strings.Contains(call, "/approvals/") {
			t.Fatalf("revoked responder reached approval endpoint: %v", rec.snapshot())
		}
	}
	if ack := lastCallbackAck(t, tg); !strings.Contains(strings.ToLower(ack), "bind") {
		t.Fatalf("expected bind-required ack after host revocation, got %q", ack)
	}
}

// X-e66a779807 / X-30b4eaf48e: revoked and expired links must not become
// ListLinks, ListMailboxes, ChatStatus, dispatch-context mailbox or panel bindings.
func TestHostAPIBackend_RevokedLinksExcludedFromAllBindings(t *testing.T) {
	ctx := context.Background()
	now := time.Now()
	links := []map[string]any{
		mailboxLinkFixture(701, 42, 1001, true, nil),
		mailboxLinkFixture(702, 43, 1002, true, func(m map[string]any) {
			m["delegated_scopes"] = []string{"mail:read", "mail:send", testResponderScope}
			m["revoked_at"] = now.Add(-time.Minute).UTC().Format(time.RFC3339)
		}),
		mailboxLinkFixture(703, 44, 1003, true, func(m map[string]any) {
			m["expires_at"] = now.Add(-time.Minute).UTC().Format(time.RFC3339)
		}),
	}
	plat, _ := newMailBindingPlatform(links)
	backend := bot.NewHostAPIBackend(plat)

	activeLinks, err := backend.ListLinks(ctx, "")
	if err != nil {
		t.Fatal(err)
	}
	if len(activeLinks) != 1 || activeLinks[0].MailboxID != 42 {
		t.Fatalf("ListLinks must return only active links, got %+v", activeLinks)
	}
	if mbs, err := backend.ListMailboxes(ctx, 1002); err != nil || len(mbs) != 0 {
		t.Fatalf("ListMailboxes for revoked chat = %+v err=%v, want empty", mbs, err)
	}
	if st, err := backend.GetChatStatus(ctx, 1002); err != nil || len(st.Mailboxes) != 0 {
		t.Fatalf("GetChatStatus for revoked chat = %+v err=%v, want no mailboxes", st, err)
	}

	dc, err := backend.GetDispatchContext(ctx, "", "", "", 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(dc.MailboxBindings) != 1 || dc.MailboxBindings[0].MailboxID != 42 || dc.MailboxBindings[0].TelegramChatID != 1001 {
		t.Fatalf("dispatch mailbox bindings must exclude revoked/expired links, got %+v", dc.MailboxBindings)
	}
	if len(dc.PanelBindings) != 1 || dc.PanelBindings[0].MailboxID != 42 || dc.PanelBindings[0].TelegramChatID != 1001 {
		t.Fatalf("dispatch panel bindings must exclude revoked/expired links, got %+v", dc.PanelBindings)
	}
	revokedOnly := []map[string]any{
		mailboxLinkFixture(704, 43, 1002, true, func(m map[string]any) {
			m["delegated_scopes"] = []string{"mail:read", "mail:send", testResponderScope}
			m["revoked_at"] = now.Add(-time.Minute).UTC().Format(time.RFC3339)
		}),
	}
	platRevoked, _ := newMailBindingPlatform(revokedOnly)
	backendRevoked := bot.NewHostAPIBackend(platRevoked)
	dcRevoked, err := backendRevoked.GetDispatchContext(ctx, "", "", "", 43)
	if err != nil {
		t.Fatal(err)
	}
	if len(dcRevoked.MailboxBindings) != 0 || len(dcRevoked.PanelBindings) != 0 {
		t.Fatalf("dispatch must not build bindings from revoked link: mailboxes=%+v panels=%+v", dcRevoked.MailboxBindings, dcRevoked.PanelBindings)
	}
}

// X-30b4eaf48e: notification delivery must not send anything for a revoked link.
func TestDeliverNotificationSkipsRevokedBinding(t *testing.T) {
	ctx := context.Background()
	plat := newMockHostPlatform()
	sent := 0
	plat.apiHandler = func(req bot.HostAPICallRequest) (bot.HostAPICallResponse, error) {
		if req.Method == "GET" && strings.HasPrefix(req.Path, "/api/plugin/v1/links") {
			return bot.HostAPICallResponse{Status: 200, BodyB64: b64JSON(map[string]any{"links": []map[string]any{{
				"id": 1, "mailbox_id": 42, "external_subject": "7001", "external_chat_id": "7001",
				"delegated_scopes":    []string{"mail:read", testResponderScope},
				"is_active_selection": true,
				"revoked_at":          time.Now().Add(-time.Minute).UTC().Format(time.RFC3339),
				"preferences":         map[string]any{"mailbox_address": "alice@example.com", "notify_enabled": true, "locale": "en"},
			}}})}, nil
		}
		return bot.HostAPICallResponse{Status: 200, BodyB64: b64JSON(map[string]any{})}, nil
	}
	plat.httpHandler = func(req bot.HostHTTPRequest) (bot.HostHTTPResponse, error) {
		if strings.Contains(req.URL, "/sendMessage") {
			sent++
		}
		return bot.HostHTTPResponse{Status: 200, BodyB64: b64JSON(map[string]any{"ok": true, "result": map[string]any{"message_id": 1}})}, nil
	}
	app, err := bot.NewWASMPlugin(plat)
	if err != nil {
		t.Fatal(err)
	}
	cfg, _ := json.Marshal(map[string]any{"bot_token": "123456:NOTIFY_TOKEN"})
	if err := app.OnConfigChanged(ctx, cfg); err != nil {
		t.Fatal(err)
	}
	params, _ := json.Marshal(map[string]any{"folder": "INBOX", "uid": 10, "uid_validity": 3, "from": "bob@example.com", "subject": "Hi"})
	var delivery bot.NotificationDelivery
	delivery.Notification.TypeID = "mail.received"
	delivery.Notification.Params = params
	delivery.BindingID, delivery.ExternalSubject = 1, "7001"
	if err := app.DeliverNotification(ctx, 42, "req-revoked-1", delivery); err != nil {
		t.Fatalf("revoked delivery should be ignored without error: %v", err)
	}
	if sent != 0 {
		t.Fatalf("revoked binding received %d Telegram notifications, want 0", sent)
	}
}

// X-e66a779807: Mini App mailbox routes and binding updates must reject a
// revoked link rather than treat it as an active binding.
func TestMiniAppRoutesRejectRevokedLink(t *testing.T) {
	ctx := context.Background()
	plat := newMockHostPlatform()
	links := []map[string]any{
		mailboxLinkFixture(801, 42, 1001, true, func(m map[string]any) {
			m["delegated_scopes"] = []string{"mail:read", testResponderScope}
		}),
	}
	var mailCalls, linkPatches int
	plat.apiHandler = func(req bot.HostAPICallRequest) (bot.HostAPICallResponse, error) {
		switch {
		case req.Method == "GET" && strings.HasPrefix(req.Path, "/api/plugin/v1/links"):
			raw, _ := json.Marshal(map[string]any{"links": links})
			return bot.HostAPICallResponse{Status: 200, BodyB64: base64.StdEncoding.EncodeToString(raw)}, nil
		}
		if req.Method == "PATCH" && strings.HasPrefix(req.Path, "/api/plugin/v1/links/") {
			linkPatches++
		}
		if strings.HasPrefix(req.Path, "/api/plugin/v1/mailboxes/42/messages") {
			mailCalls++
		}
		return bot.HostAPICallResponse{Status: 200, BodyB64: b64JSON(map[string]any{"messages": []any{}, "total": 0, "folders": []any{}})}, nil
	}
	plat.httpHandler = func(req bot.HostHTTPRequest) (bot.HostHTTPResponse, error) {
		return bot.HostHTTPResponse{Status: 200, BodyB64: b64JSON(map[string]any{"ok": true, "result": true})}, nil
	}
	app, err := bot.NewWASMPlugin(plat)
	if err != nil {
		t.Fatal(err)
	}
	cfg, _ := json.Marshal(map[string]any{"bot_token": routesTestToken, "bot_username": "urmail_test_bot", "mode": "webhook"})
	if err := app.OnConfigChanged(ctx, cfg); err != nil {
		t.Fatal(err)
	}
	initData := signTestInitData(routesTestToken, bot.TelegramWebAppUser{ID: 1001, Username: "alice"}, plat.nowUnix)
	authResp := app.HandleHTTP(ctx, bot.PluginHTTPRequest{
		Method: "POST", Path: "/app/api/auth", BodyB64: b64JSON(map[string]string{"init_data": initData}),
	})
	if authResp.Status != 200 {
		t.Fatalf("mini app auth status = %d", authResp.Status)
	}
	rawResp, err := base64.StdEncoding.DecodeString(authResp.BodyB64)
	if err != nil {
		t.Fatal(err)
	}
	var authOut struct {
		Token string `json:"token"`
	}
	if err := json.Unmarshal(rawResp, &authOut); err != nil || authOut.Token == "" {
		t.Fatalf("decode auth token: %v body=%s", err, string(rawResp))
	}
	tokenQuery := "access_token=" + url.QueryEscape(authOut.Token)

	// Active link still works.
	activeResp := app.HandleHTTP(ctx, bot.PluginHTTPRequest{
		Method: "GET", Path: "/app/api/mailboxes/42/messages", Query: tokenQuery,
	})
	if activeResp.Status != 200 {
		t.Fatalf("active mailbox route status = %d, want 200", activeResp.Status)
	}
	activeMailCalls := mailCalls

	// Revoke the link; subpath routes and binding updates must now be rejected.
	links[0]["revoked_at"] = time.Now().Add(-time.Minute).UTC().Format(time.RFC3339)
	revokedResp := app.HandleHTTP(ctx, bot.PluginHTTPRequest{
		Method: "GET", Path: "/app/api/mailboxes/42/messages", Query: tokenQuery,
	})
	if revokedResp.Status != 404 {
		t.Fatalf("revoked mailbox route status = %d, want 404", revokedResp.Status)
	}
	if mailCalls != activeMailCalls {
		t.Fatalf("revoked link reached mail API: before=%d after=%d", activeMailCalls, mailCalls)
	}
	patchResp := app.HandleHTTP(ctx, bot.PluginHTTPRequest{
		Method: "PATCH", Path: "/app/api/bindings/42", Query: tokenQuery,
		BodyB64: b64JSON(map[string]any{"notify_enabled": false}),
	})
	if patchResp.Status != 404 {
		t.Fatalf("revoked binding update status = %d, want 404", patchResp.Status)
	}
	if linkPatches != 0 {
		t.Fatalf("revoked binding update reached link PATCH API %d times", linkPatches)
	}
}
