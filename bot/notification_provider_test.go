package bot_test

import (
	"context"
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
				"preferences": map[string]any{"mailbox_address": "alice@example.com", "notify_enabled": true, "locale": "zh-CN"},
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
	for _, typeID := range []string{"calendar.invitation", "task.assigned", "task.due", "note.comment", "security.alert"} {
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
