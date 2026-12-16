package bot_test

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"strings"
	"testing"

	"github.com/urApps-app/urmail-plugin-telegram-bot/bot"
)

func TestDeliverNotificationFollowsPluginPreferences(t *testing.T) {
	ctx := context.Background()
	plat := newMockHostPlatform()
	var sent []string
	plat.apiHandler = func(req bot.HostAPICallRequest) (bot.HostAPICallResponse, error) {
		if req.Method == "GET" && strings.HasPrefix(req.Path, "/api/plugin/v1/links") {
			return bot.HostAPICallResponse{Status: 200, BodyB64: b64JSON(map[string]any{"links": []map[string]any{{
				"id": 1, "mailbox_id": 42, "external_subject": "7001", "is_default": true,
				"delegated_scopes": []string{"mail:read", "mail:send", "mail:write"},
				"preferences":      map[string]any{"mailbox_address": "alice@example.com", "notify_enabled": true, "locale": "zh-CN"},
			}}})}, nil
		}
		return bot.HostAPICallResponse{Status: 200, BodyB64: b64JSON(map[string]any{})}, nil
	}
	plat.httpHandler = func(req bot.HostHTTPRequest) (bot.HostHTTPResponse, error) {
		if strings.Contains(req.URL, "/sendMessage") {
			sent = append(sent, req.URL)
		}
		return bot.HostHTTPResponse{Status: 200, BodyB64: b64JSON(map[string]any{"ok": true, "result": map[string]any{"message_id": 1}})}, nil
	}
	app, err := bot.NewWASMPlugin(plat)
	if err != nil {
		t.Fatal(err)
	}
	cfg, _ := json.Marshal(map[string]any{"bot_token": "123456:NOTIFY_TOKEN", "content_policy": "full_summary"})
	if err := app.OnConfigChanged(ctx, cfg); err != nil {
		t.Fatal(err)
	}

	seq := 0
	deliver := func(typeID string, params any) {
		t.Helper()
		seq++
		raw, _ := json.Marshal(params)
		var d bot.NotificationDelivery
		d.Notification.TypeID = typeID
		d.Notification.Params = raw
		d.BindingID, d.ExternalSubject = 1, "7001"
		if err := app.DeliverNotification(ctx, 42, "req-"+typeID+string(rune('a'+seq)), d); err != nil {
			t.Fatalf("deliver %s: %v", typeID, err)
		}
	}

	// Workspace notifications are off until the member turns them on in the plugin.
	for _, typeID := range []string{
		"calendar.invitation", "task.assigned", "task.due", "note.comment", "security.alert",
		"sync.notify_failed", "sync.notify_uncertain", "sync.scheduling_locked", "sync.scheduling_unverified",
	} {
		deliver(typeID, map[string]any{})
	}
	if len(sent) != 0 {
		t.Fatalf("default preferences forwarded %d messages, want 0", len(sent))
	}

	// Mail follows the plugin's own default (on) without any saved preference.
	deliver("mail.received", map[string]any{"folder": "INBOX", "uid": 10, "uid_validity": 3, "from": "bob@example.com", "subject": "Hi"})
	if len(sent) != 1 {
		t.Fatalf("new mail not forwarded by default: %d", len(sent))
	}

	backend := bot.NewHostAPIBackend(plat)
	if _, err := backend.UpdateTelegramMailboxPrefs(ctx, 42, map[string]any{
		"notify_task_assigned": true, "notify_calendar_invitation": true, "notify_new_mail": false,
	}); err != nil {
		t.Fatal(err)
	}
	deliver("task.assigned", map[string]any{})
	deliver("calendar.invitation", map[string]any{})
	deliver("task.due", map[string]any{})
	deliver("security.alert", map[string]any{})
	if len(sent) != 3 {
		t.Fatalf("enabled types forwarded %d total messages, want 3", len(sent))
	}
	deliver("mail.received", map[string]any{"folder": "INBOX", "uid": 11, "uid_validity": 3, "from": "bob@example.com", "subject": "Hi"})
	if len(sent) != 3 {
		t.Fatalf("mail was forwarded although notify_new_mail=false: %d", len(sent))
	}
}

func TestDeliverNotification_SyncAlertsAndWorkspaceDeepLinks(t *testing.T) {
	ctx := context.Background()
	plat := newMockHostPlatform()
	type tgSentPayload struct {
		ChatID      int64  `json:"chat_id"`
		Text        string `json:"text"`
		ReplyMarkup struct {
			InlineKeyboard [][]bot.InlineButton `json:"inline_keyboard"`
		} `json:"reply_markup"`
	}
	var sent []tgSentPayload
	plat.apiHandler = func(req bot.HostAPICallRequest) (bot.HostAPICallResponse, error) {
		switch {
		case req.Method == "GET" && strings.HasPrefix(req.Path, "/api/plugin/v1/links"):
			return bot.HostAPICallResponse{Status: 200, BodyB64: b64JSON(map[string]any{"links": []map[string]any{{
				"id": 1, "mailbox_id": 42, "external_subject": "7001", "is_default": true,
				"preferences": map[string]any{"mailbox_address": "alice@example.com", "notify_enabled": true, "locale": "en"},
			}}})}, nil
		case req.Method == "GET" && req.Path == "/api/plugin/v1/self/site":
			return bot.HostAPICallResponse{Status: 200, BodyB64: b64JSON(map[string]any{"base_url": "https://mail.example.com/"})}, nil
		default:
			return bot.HostAPICallResponse{Status: 200, BodyB64: b64JSON(map[string]any{})}, nil
		}
	}
	plat.httpHandler = func(req bot.HostHTTPRequest) (bot.HostHTTPResponse, error) {
		if strings.Contains(req.URL, "/sendMessage") {
			raw, _ := base64.StdEncoding.DecodeString(req.BodyB64)
			var p tgSentPayload
			_ = json.Unmarshal(raw, &p)
			sent = append(sent, p)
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
	backend := bot.NewHostAPIBackend(plat)
	if _, err := backend.UpdateTelegramMailboxPrefs(ctx, 42, map[string]any{
		"notify_calendar_invitation": true,
		"notify_sync_alerts":         true,
	}); err != nil {
		t.Fatal(err)
	}

	deliver := func(reqID, typeID, link string, params any) {
		t.Helper()
		raw, _ := json.Marshal(params)
		var d bot.NotificationDelivery
		d.Notification.TypeID = typeID
		d.Notification.Params = raw
		d.Notification.Link = link
		d.BindingID, d.ExternalSubject = 1, "7001"
		if err := app.DeliverNotification(ctx, 42, reqID, d); err != nil {
			t.Fatalf("deliver %s: %v", typeID, err)
		}
	}

	// 1. Workspace calendar invitation with safe relative /workspace/... link attaches inline URL button.
	deliver("req-cal-1", "calendar.invitation", "/workspace/calendar?event=99&date=2026-12-16", map[string]any{})
	// 2. M5 sync alert forwards metadata-only text + /workspace/calendar deep link (no PII from params).
	deliver("req-sync-1", "sync.scheduling_locked", "/workspace/calendar", map[string]any{"source_id": 9, "reason": "BREAKER", "attendee": "secret@example.com"})
	// 3. Unsafe links must NOT attach an inline URL button.
	deliver("req-sync-2", "sync.notify_failed", "https://evil.example/phish", map[string]any{"source_id": 9, "failed": 2})
	deliver("req-sync-3", "sync.notify_uncertain", "/workspace/../console", map[string]any{"source_id": 9})

	if len(sent) != 4 {
		t.Fatalf("expected 4 forwarded notifications, got %d", len(sent))
	}
	if len(sent[0].ReplyMarkup.InlineKeyboard) != 1 || sent[0].ReplyMarkup.InlineKeyboard[0][0].URL != "https://mail.example.com/workspace/calendar?event=99&date=2026-12-16" {
		t.Fatalf("expected workspace deep-link button on calendar.invitation, got %+v", sent[0].ReplyMarkup)
	}
	if strings.Contains(sent[1].Text, "secret@example.com") {
		t.Fatalf("sync alert must not leak PII, got %q", sent[1].Text)
	}
	if len(sent[1].ReplyMarkup.InlineKeyboard) != 1 || sent[1].ReplyMarkup.InlineKeyboard[0][0].URL != "https://mail.example.com/workspace/calendar" {
		t.Fatalf("expected workspace deep-link button on sync.scheduling_locked, got %+v", sent[1].ReplyMarkup)
	}
	if len(sent[2].ReplyMarkup.InlineKeyboard) != 0 || len(sent[3].ReplyMarkup.InlineKeyboard) != 0 {
		t.Fatalf("unsafe links must not attach buttons: %+v / %+v", sent[2].ReplyMarkup, sent[3].ReplyMarkup)
	}
}
