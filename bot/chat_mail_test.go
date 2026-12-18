package bot_test

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/urApps-app/urmail-plugin-telegram-bot/bot"
)

type chatFixture struct {
	*mockHostPlatform
	app                                            *bot.WASMPlugin
	link                                           int64
	canWrite, muted, loseSubmit, failEdit, changed bool
	failClaim, failPrefs                           bool
	status                                         string
	actions                                        []string
	submits                                        int
	receiptKey                                     string
	calls                                          []string
	summaryStatus                                  string
	gate                                           *sync.WaitGroup
}

// Both workers observe the same unconsumed confirmation before either can
// claim it. This tests cross-instance coordination instead of scheduling luck.
func (p *chatFixture) KVGet(ctx context.Context, key string) ([]byte, bool, error) {
	if p.failPrefs && strings.HasPrefix(key, "prefs:mailbox:") {
		return nil, false, errors.New("synthetic KV read failure")
	}
	v, ok, e := p.mockHostPlatform.KVGet(ctx, key)
	if p.gate != nil && strings.HasPrefix(key, "pending:cf:") {
		p.gate.Done()
		p.gate.Wait()
	}
	return v, ok, e
}

func payload64(b64 string) string {
	raw, _ := base64.StdEncoding.DecodeString(b64)
	return string(raw)
}

func (p *chatFixture) serve(req bot.HostAPICallRequest) (bot.HostAPICallResponse, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	response := func(code int, data any) (bot.HostAPICallResponse, error) {
		return bot.HostAPICallResponse{Status: code, BodyB64: b64JSON(data)}, nil
	}
	body := payload64(req.BodyB64)
	p.calls = append(p.calls, req.Path+" "+body)
	switch {
	case req.Method == "GET" && strings.HasPrefix(req.Path, "/api/plugin/v1/links"):
		scopes := []string{"mail:read", "mail:send"}
		if p.canWrite {
			scopes = append(scopes, "mail:write")
		}
		return response(200, map[string]any{"links": []any{map[string]any{"id": p.link, "mailbox_id": 42, "email": "box@example.test", "external_subject": "7001", "is_active_selection": true, "content_policy": "allow_send", "delegated_scopes": scopes, "preferences": map[string]any{"locale": "zh-CN", "notify_enabled": !p.muted}}}})
	case strings.HasSuffix(req.Path, "/send-queue"):
		var payload struct {
			Action string
			Key    string
			LinkID int64 `json:"link_id"`
			Body   string
		}
		if json.Unmarshal([]byte(body), &payload) != nil || payload.LinkID != p.link || len(payload.Key) < 16 {
			return response(400, nil)
		}
		if p.receiptKey != "" && payload.Key != p.receiptKey {
			return response(409, nil)
		}
		p.receiptKey = payload.Key
		p.actions = append(p.actions, payload.Action)
		if payload.Action == "submit" {
			p.submits++
			if payload.Body == "" {
				return response(400, nil)
			}
			if p.loseSubmit {
				return bot.HostAPICallResponse{}, errors.New("synthetic lost response")
			}
		} else if payload.Body != "" {
			return response(400, nil)
		}
		if payload.Action == "cancel" && p.status == "pending" {
			p.status = "cancelled"
		}
		return response(200, map[string]any{"key": payload.Key, "status": p.status, "send_at": "2026-12-18T05:01:05Z", "server_time": "2026-12-18T05:01:00Z", "draft_folder": "Drafts", "draft_uid": 7, "draft_uidvalidity": 9})
	case strings.HasSuffix(req.Path, "/messages/actions"):
		if p.changed {
			return response(409, map[string]any{"error": map[string]string{"code": "MESSAGE_CHANGED"}})
		}
		return response(200, map[string]bool{"ok": true})
	case strings.Contains(req.Path, "/summarize"):
		switch p.summaryStatus {
		case "completed":
			return response(200, map[string]string{"status": "completed", "summary": "Hello"})
		case "consent":
			return response(403, map[string]string{"code": "AI_CLOUD_CONSENT_REQUIRED"})
		}
		return response(202, map[string]string{"operation_id": "one", "status": p.summaryStatus})
	case strings.Contains(req.Path, "/messages?"):
		if !strings.Contains(req.Path, "unread_only=true") {
			return response(200, map[string]any{"messages": []any{}, "total": 6})
		}
		return response(200, map[string]any{"messages": []any{map[string]any{"uid": 6, "uid_validity": 3, "subject": "Sixth", "has_attachments": true}}, "total": 1})
	case strings.Contains(req.Path, "/messages/10?"):
		return response(200, map[string]any{"uid": 10, "uid_validity": 3, "folder": "Work", "message_id": "<thread@example.test>", "from": "source@example.test", "reply_to_addresses": []any{map[string]string{"email": "reply@example.test"}}})
	}
	return response(200, map[string]any{})
}
func newChatFixture(t *testing.T) *chatFixture {
	p := &chatFixture{mockHostPlatform: newMockHostPlatform(), canWrite: true, status: "pending", link: 12, summaryStatus: "uncertain"}
	p.apiHandler = p.serve
	p.httpHandler = func(req bot.HostHTTPRequest) (bot.HostHTTPResponse, error) {
		if p.failEdit && strings.HasSuffix(req.URL, "/editMessageText") {
			return bot.HostHTTPResponse{Status: 400}, nil
		}
		return bot.HostHTTPResponse{Status: 200, BodyB64: b64JSON(map[string]any{"ok": true, "result": true})}, nil
	}
	var err error
	p.app, err = bot.NewWASMPlugin(p)
	if err != nil {
		t.Fatal(err)
	}
	cfg, _ := json.Marshal(map[string]any{"content_policy": "allow_send", "bot_token": "123456:TEST", "mini_app_url": "https://local.example.test/app"})
	if e := p.app.OnConfigChanged(context.Background(), cfg); e != nil {
		t.Fatal(e)
	}
	return p
}
func (p *chatFixture) deliver(t *testing.T, id string) {
	t.Helper()
	var d bot.NotificationDelivery
	d.BindingID, d.ExternalSubject = 12, "7001"
	d.Notification.TypeID = "mail.received"
	d.Notification.Params, _ = json.Marshal(map[string]any{"folder": "INBOX", "uid": 10, "uid_validity": 3, "from": "relay@example.test", "subject": "Topic"})
	if err := p.app.DeliverNotification(context.Background(), 42, id, d); err != nil {
		t.Fatal(err)
	}
}
func (p *chatFixture) update(instance *bot.WASMPlugin, text, action string) error {
	user := bot.TelegramUser{ID: 7001, LanguageCode: "en"}
	m := &bot.TelegramMessage{MessageID: 7, From: &user, Text: text, Chat: bot.TelegramChat{ID: 7001, Type: "private"}, Entities: []bot.TelegramEntity{{Type: "bold", Offset: 3, Length: 5}}}
	u := bot.TelegramUpdate{Message: m}
	if action != "" {
		u = bot.TelegramUpdate{CallbackQuery: &bot.TelegramCallbackQuery{ID: "fixture", Message: m, Data: action, From: user}}
	}
	return instance.Bot().HandleUpdate(context.Background(), u)
}
func (p *chatFixture) do(t *testing.T, text, action string) {
	t.Helper()
	if e := p.update(p.app, text, action); e != nil {
		t.Fatal(e)
	}
}
func (p *chatFixture) last(t *testing.T) string {
	t.Helper()
	if len(p.httpReqs) == 0 {
		t.Fatal("no Telegram response")
	}
	return payload64(p.httpReqs[len(p.httpReqs)-1].BodyB64)
}
func (p *chatFixture) pending(t *testing.T) string {
	t.Helper()
	for key := range p.kv {
		if strings.HasPrefix(key, "pending:cf:") {
			return strings.TrimPrefix(key, "pending:cf:")
		}
	}
	t.Fatal("no active confirmation")
	return ""
}

func TestChatQueueClaimsOnceAcrossInstancesAndUndoes(t *testing.T) {
	p := newChatFixture(t)
	p.do(t, "/compose to@example.test | Test | body", "")
	id := p.pending(t)
	other, err := bot.NewWASMPlugin(p)
	if err != nil {
		t.Fatal(err)
	}
	if e := other.EnsureConfigured(context.Background()); e != nil {
		t.Fatal(e)
	}
	p.gate = &sync.WaitGroup{}
	p.gate.Add(2)
	done := make(chan error, 2)
	for _, instance := range []*bot.WASMPlugin{p.app, other} {
		go func() { done <- p.update(instance, "confirm", "cf:y:"+id) }()
	}
	for range 2 {
		if e := <-done; e != nil {
			t.Fatal(e)
		}
	}
	p.gate = nil
	if p.submits != 1 || p.receiptKey != id {
		t.Fatalf("unexpected queue calls: %v", p.actions)
	}
	if strings.Contains(strings.Join(p.calls, " "), "/send ") {
		t.Fatal("direct send reached")
	}
	var hasUndo bool
	for _, req := range p.httpReqs {
		hasUndo = hasUndo || strings.Contains(payload64(req.BodyB64), "q:c:"+id)
	}
	if !hasUndo {
		t.Fatal("no undo action")
	}
	p.do(t, "confirm", "cf:y:"+id)
	if strings.Contains(p.last(t), "inline_keyboard") || p.submits != 1 {
		t.Fatal("replay replaced receipt or resubmitted")
	}
	p.do(t, "queued", "q:c:"+id)
	if p.status != "cancelled" || !strings.Contains(p.last(t), "uid_validity=9") || !strings.Contains(p.last(t), "Drafts") {
		t.Fatalf("undo: %s", p.last(t))
	}
	p.link++
	p.do(t, "undo", "q:q:"+id)
	if len(p.actions) != 2 {
		t.Fatal("a new binding accessed an old receipt")
	}
}
func TestChatQueueFailuresAndLateUndo(t *testing.T) {
	p := newChatFixture(t)
	p.loseSubmit = true
	p.do(t, "/send to@example.test | Subject | body", "")
	id := p.pending(t)
	p.do(t, "confirm", "cf:y:"+id)
	if !slices.Equal(p.actions, []string{"submit", "query"}) || !strings.Contains(p.last(t), "q:c:"+id) {
		t.Fatal(p.actions, p.last(t))
	}
	p.status = "sent"
	p.do(t, "pending", "q:c:"+id)
	if !strings.Contains(p.last(t), "Message sent.") || p.submits != 1 {
		t.Fatal(p.last(t))
	}
	p = newChatFixture(t)
	p.do(t, "/compose to@example.test | Subject | body", "")
	id = p.pending(t)
	p.do(t, "/cancel", "")
	if !strings.Contains(p.last(t), "No active reply") {
		t.Fatal(p.last(t))
	}
	p.do(t, "confirm", "cf:n:"+id)
	p.do(t, "confirm", "cf:y:"+id)
	if p.submits != 0 {
		t.Fatal("cancelled confirmation submitted")
	}
}
func TestChatCardGenerationFormattingAndLateUpdates(t *testing.T) {
	p := newChatFixture(t)
	p.deliver(t, "one")
	if !strings.Contains(p.last(t), "uid_validity=3") {
		t.Fatal(p.last(t))
	}
	for _, code := range []string{"r", "s"} {
		p.do(t, "📩 Topic\nrelay@example.test", "ac:"+code+":42:I:10:3")
		if !strings.Contains(p.callsText(), `"uid_validity":3`) {
			t.Fatal(p.calls)
		}
	}
	var edit struct{ Text string }
	if json.Unmarshal([]byte(p.last(t)), &edit) != nil || !strings.Contains(edit.Text, "<b>Topic</b>") || !strings.Contains(edit.Text, "Marked as read · ⭐ Starred") || !strings.Contains(p.last(t), "sum:42:") {
		t.Fatal(p.last(t))
	}
	p.failEdit = true
	p.do(t, "📩 Topic", "ac:r:42:I:10:3")
	if !strings.Contains(p.last(t), "could not refresh") {
		t.Fatal(p.last(t))
	}
	p.failEdit = false
	p.changed = true
	p.do(t, "📩 Topic", "ac:r:42:I:10:3")
	if !strings.Contains(p.last(t), "stale") || strings.Contains(p.last(t), "ac:r") {
		t.Fatal(p.last(t))
	}
}
func (p *chatFixture) callsText() string { return strings.Join(p.calls, "\n") }

func TestChatUnreadAndMutedBinding(t *testing.T) {
	p := newChatFixture(t)
	p.muted = true
	p.deliver(t, "first")
	_, e := bot.NewHostAPIBackend(p).UpdateTelegramMailboxPrefs(context.Background(), 42, map[string]any{"notify_task_due": true})
	if e != nil {
		t.Fatal(e)
	}
	p.deliver(t, "second")
	if len(p.httpReqs) != 0 {
		t.Fatal("saving an unrelated preference overrode mute")
	}
	p.muted = false
	p.canWrite = false
	p.deliver(t, "third")
	if strings.Contains(p.last(t), "ac:") || !strings.Contains(p.last(t), "grant:write") || !strings.Contains(p.last(t), "rp:") {
		t.Fatal(p.last(t))
	}
	p.do(t, "list", "inb:42:0:1")
	if !strings.Contains(p.callsText(), "unread_only=true") || !strings.Contains(p.last(t), "Sixth") || !strings.Contains(p.last(t), "📎") {
		t.Fatal(p.last(t))
	}
}

func TestChatSummaryStateAndConsent(t *testing.T) {
	p := newChatFixture(t)
	p.do(t, "card", "sum:42:I:10:3")
	if !strings.Contains(p.callsText(), `"language":"en"`) || !strings.Contains(p.last(t), "sqe:") || strings.Contains(p.last(t), "blockquote") {
		t.Fatal(p.calls, p.last(t))
	}
	p.summaryStatus = "completed"
	p.do(t, "status", "sqe:42:I:10:3")
	if !strings.Contains(p.callsText(), `"read_only":true`) || !strings.Contains(p.last(t), "Hello") {
		t.Fatal(p.calls, p.last(t))
	}
	p.summaryStatus = "consent"
	p.do(t, "card", "sum:42:I:10:3")
	id := p.pending(t)
	p.link++
	p.do(t, "authorize", "cf:y:"+id)
	if strings.Contains(p.callsText(), "/ai/consent") {
		t.Fatal("stale grant executed")
	}
}
func TestChatReplyAndStaleUnbind(t *testing.T) {
	p := newChatFixture(t)
	p.do(t, "card", "rp:42:bV29yaw:10:3")
	p.do(t, "Thanks", "")
	id := p.pending(t)
	p.do(t, "confirm", "cf:y:"+id)
	for _, v := range []string{"mark_seen=0", "folder=Work", "uid_validity=3", "thread@example.test", "reply@example.test"} {
		if !strings.Contains(p.callsText(), v) {
			t.Fatal(v, p.calls)
		}
	}
	p.do(t, "/unbind all", "")
	id = p.pending(t)
	p.link++
	p.do(t, "confirm", "cf:y:"+id)
	for _, r := range p.apiCalls {
		if r.Method == "DELETE" {
			t.Fatal("changed binding unbound")
		}
	}
	p.do(t, "card", "ac:j:42:I:10:3")
	id = p.pending(t)
	delete(p.kv, "pending:cf:"+id)
	p.do(t, "confirm", "cf:y:"+id)
	if strings.Contains(p.last(t), "cf:y") || !strings.Contains(p.last(t), "expired") {
		t.Fatal(fmt.Sprintf("unhandled expiry: %s", p.last(t)))
	}
}

func (p *chatFixture) KVClaim(ctx context.Context, key string, ttl int64) (bool, error) {
	if p.failClaim {
		return false, errors.New("synthetic KV claim failure")
	}
	return p.mockHostPlatform.KVClaim(ctx, key, ttl)
}

func TestChatKVFailureDoesNotConsumeOrAcknowledge(t *testing.T) {
	p := newChatFixture(t)
	p.failClaim = true
	p.do(t, "/compose to@example.test | subject | text", "")
	id := p.pending(t)
	p.do(t, "confirm", "cf:y:"+id)
	if p.pending(t) != id || p.submits > 0 || strings.Contains(p.last(t), "expired") {
		t.Fatal("claim error consumed confirmation")
	}
	p.failClaim = false
	p.do(t, "confirm", "cf:y:"+id)
	if p.submits != 1 {
		t.Fatal("retry lost")
	}
	p.failPrefs = true
	var d bot.NotificationDelivery
	d.BindingID, d.ExternalSubject = 12, "7001"
	d.Notification.TypeID = "mail.received"
	d.Notification.Params, _ = json.Marshal(map[string]any{"uid": 10, "uid_validity": 3})
	n := len(p.httpReqs)
	if p.app.DeliverNotification(t.Context(), 42, "retry", d) == nil || n != len(p.httpReqs) {
		t.Fatal("preference failure was acknowledged")
	}
	p.failPrefs = false
	p.deliver(t, "retry")
	if len(p.httpReqs) != n+1 {
		t.Fatal("delivery retry skipped")
	}
}

func TestChatPendingSummarySurvivesCardEdit(t *testing.T) {
	p := newChatFixture(t)
	var cb bot.TelegramCallbackQuery
	raw := map[string]any{"id": "cb", "from": map[string]any{"id": 7001, "language_code": "en"}, "data": "ac:r:42:I:10:3", "message": map[string]any{
		"message_id": 7, "chat": map[string]any{"id": 7001, "type": "private"}, "text": "Topic\n\n✓ Marked as read",
		"reply_markup": map[string]any{"inline_keyboard": [][]any{{map[string]any{"callback_data": "sqz:42:I:10:3"}}}},
	}}
	b, _ := json.Marshal(raw)
	if json.Unmarshal(b, &cb) != nil {
		t.Fatal("callback json")
	}
	if err := p.app.Bot().HandleUpdate(t.Context(), bot.TelegramUpdate{CallbackQuery: &cb}); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(p.last(t), "sqz:42:I:10:3") || strings.Count(p.last(t), "Marked as read") != 2 {
		t.Fatal(p.last(t))
	}
}

func TestChatLateStatusCannotReplaceUndoneReceipt(t *testing.T) {
	p := newChatFixture(t)
	p.do(t, "/compose to@example.test | subject | text", "")
	id := p.pending(t)
	p.do(t, "confirm", "cf:y:"+id)
	original := p.httpHandler
	started, release := make(chan struct{}), make(chan struct{})
	p.httpHandler = func(req bot.HostHTTPRequest) (bot.HostHTTPResponse, error) {
		if strings.Contains(payload64(req.BodyB64), "q:c:"+id) {
			close(started)
			<-release
		}
		return original(req)
	}
	done := make(chan error, 1)
	go func() { done <- p.update(p.app, "queued", "q:q:"+id) }()
	<-started
	p.do(t, "queued", "q:c:"+id)
	close(release)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(p.last(t), "Drafts") || strings.Contains(p.last(t), "q:c:") || p.submits != 1 {
		t.Fatal(p.last(t))
	}
}
