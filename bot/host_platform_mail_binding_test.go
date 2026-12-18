package bot_test

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/urApps-app/urmail-plugin-telegram-bot/bot"
)

type mailCallRecorder struct {
	mu    sync.Mutex
	paths []string
}

func (r *mailCallRecorder) record(path string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.paths = append(r.paths, path)
}

func (r *mailCallRecorder) snapshot() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]string(nil), r.paths...)
}

func mailboxLinkFixture(id, mailboxID, chatID int64, active bool, mutate func(map[string]any)) map[string]any {
	chat := fmt.Sprintf("%d", chatID)
	link := map[string]any{
		"id":                  id,
		"plugin_id":           "telegram-bot",
		"mailbox_id":          mailboxID,
		"email":               fmt.Sprintf("mailbox-%d@example.com", mailboxID),
		"external_subject":    chat,
		"external_chat_id":    chat,
		"delegated_scopes":    []string{"mail:read", "mail:send", "mail:write"},
		"is_active_selection": active,
		"preferences":         map[string]any{"notify_enabled": true},
	}
	if mutate != nil {
		mutate(link)
	}
	return link
}

func newMailBindingPlatform(links []map[string]any) (*mockHostPlatform, *mailCallRecorder) {
	rec := &mailCallRecorder{}
	plat := newMockHostPlatform()
	plat.apiHandler = func(req bot.HostAPICallRequest) (bot.HostAPICallResponse, error) {
		if req.Method == "GET" && (req.Path == "/api/plugin/v1/links" || strings.HasPrefix(req.Path, "/api/plugin/v1/links?")) {
			return bot.HostAPICallResponse{Status: 200, BodyB64: b64JSON(map[string]any{"links": links})}, nil
		}
		rec.record(req.Method + " " + req.Path)
		switch {
		case strings.HasSuffix(req.Path, "/send-queue"):
			return bot.HostAPICallResponse{Status: 200, BodyB64: b64JSON(map[string]any{"key": "test-submission-key", "status": "pending"})}, nil
		case strings.HasSuffix(req.Path, "/messages/actions"):
			return bot.HostAPICallResponse{Status: 200, BodyB64: b64JSON(map[string]any{})}, nil
		case strings.Contains(req.Path, "/summarize"):
			return bot.HostAPICallResponse{Status: 200, BodyB64: b64JSON(map[string]any{"summary": "summary text", "quota_remaining": 5})}, nil
		case req.Method == "GET" && strings.Contains(req.Path, "/messages/"):
			return bot.HostAPICallResponse{Status: 200, BodyB64: b64JSON(map[string]any{
				"uid": 7, "uid_validity": 1, "folder": "INBOX", "from": "alice@example.com",
				"to": []string{"me@example.com"}, "subject": "hello", "text_body": "body",
				"received_at": time.Now().UTC().Format(time.RFC3339),
			})}, nil
		default:
			return bot.HostAPICallResponse{Status: 200, BodyB64: b64JSON(map[string]any{})}, nil
		}
	}
	return plat, rec
}

func callMailOp(op string, ctx context.Context, backend *bot.HostAPIBackend, chatID, mailboxID int64) error {
	ref := bot.MailRef{TelegramChatID: chatID, MailboxID: mailboxID, Folder: "INBOX", UID: 7, UIDValidity: 1}
	switch op {
	case "ReadMail":
		msg, err := backend.ReadMail(ctx, ref)
		if err == nil && (msg.Subject != "hello" || msg.MailboxID != mailboxID) {
			return fmt.Errorf("unexpected ReadMail result: %+v", msg)
		}
		return err
	case "SummarizeMail":
		res, err := backend.SummarizeMail(ctx, ref)
		if err == nil && res.Summary != "summary text" {
			return fmt.Errorf("unexpected SummarizeMail result: %+v", res)
		}
		return err
	case "MailAction":
		return backend.MailAction(ctx, "read", ref)
	case "SendMail":
		res, err := backend.SendMail(ctx, bot.SendMailRequest{
			LinkID: 101, Key: "test-submission-key",
			TelegramChatID: chatID, MailboxID: mailboxID,
			To: []string{"to@example.com"}, Subject: "subject", Body: "body",
		})
		if err == nil && res.Status != "pending" {
			return fmt.Errorf("unexpected SendMail result: %+v", res)
		}
		return err
	default:
		return fmt.Errorf("unknown mail operation %q", op)
	}
}

// TestHostAPIBackend_MailOperationsRequireChatBinding verifies that every mail
// operation rejects a mailbox that is not actively bound to the calling chat,
// including another chat's mailbox and revoked/expired links, while the
// chat's own active binding keeps working.
func TestHostAPIBackend_MailOperationsRequireChatBinding(t *testing.T) {
	ctx := context.Background()
	now := time.Now()

	baseLinks := func() []map[string]any {
		return []map[string]any{
			mailboxLinkFixture(101, 42, 1001, true, func(m map[string]any) {
				m["expires_at"] = now.Add(time.Hour).UTC().Format(time.RFC3339)
			}),
			mailboxLinkFixture(102, 99, 2002, true, nil),
		}
	}
	// A chat that has an active mailbox (43) plus a revoked binding for the
	// mailbox under test (42); the revoked one must stay unusable.
	withRevoked := func() []map[string]any {
		return []map[string]any{
			mailboxLinkFixture(201, 43, 1001, true, nil),
			mailboxLinkFixture(202, 42, 1001, true, func(m map[string]any) {
				m["revoked_at"] = now.Add(-time.Minute).UTC().Format(time.RFC3339)
			}),
			mailboxLinkFixture(203, 99, 2002, true, nil),
		}
	}
	withExpired := func() []map[string]any {
		return []map[string]any{
			mailboxLinkFixture(301, 43, 1001, true, nil),
			mailboxLinkFixture(302, 42, 1001, true, func(m map[string]any) {
				m["expires_at"] = now.Add(-time.Minute).UTC().Format(time.RFC3339)
			}),
			mailboxLinkFixture(303, 99, 2002, true, nil),
		}
	}
	withExpiredPreference := func() []map[string]any {
		return []map[string]any{
			mailboxLinkFixture(401, 43, 1001, true, nil),
			mailboxLinkFixture(402, 42, 1001, true, func(m map[string]any) {
				m["preferences"] = map[string]any{
					"notify_enabled": true,
					"expires_at":     now.Add(-time.Minute).UTC().Format(time.RFC3339),
				}
			}),
		}
	}

	scenarios := []struct {
		name      string
		links     func() []map[string]any
		chatID    int64
		mailboxID int64
		wantErr   bool
	}{
		{name: "unbound_chat", links: baseLinks, chatID: 3003, mailboxID: 42, wantErr: true},
		{name: "cross_chat_mailbox", links: baseLinks, chatID: 1001, mailboxID: 99, wantErr: true},
		{name: "revoked_binding", links: withRevoked, chatID: 1001, mailboxID: 42, wantErr: true},
		{name: "expired_binding", links: withExpired, chatID: 1001, mailboxID: 42, wantErr: true},
		{name: "expired_preference_binding", links: withExpiredPreference, chatID: 1001, mailboxID: 42, wantErr: true},
		{name: "own_bound", links: baseLinks, chatID: 1001, mailboxID: 42, wantErr: false},
	}
	ops := []struct {
		name       string
		pathSuffix string
	}{
		{name: "ReadMail", pathSuffix: "messages/7"},
		{name: "SummarizeMail", pathSuffix: "messages/7/summarize"},
		{name: "MailAction", pathSuffix: "messages/actions"},
		{name: "SendMail", pathSuffix: "send-queue"},
	}

	for _, sc := range scenarios {
		for _, op := range ops {
			t.Run(sc.name+"/"+op.name, func(t *testing.T) {
				plat, rec := newMailBindingPlatform(sc.links())
				backend := bot.NewHostAPIBackend(plat)
				err := callMailOp(op.name, ctx, backend, sc.chatID, sc.mailboxID)
				calls := rec.snapshot()
				if sc.wantErr {
					if !errors.Is(err, bot.ErrNotBound) {
						t.Fatalf("expected ErrNotBound, got %v", err)
					}
					if len(calls) != 0 {
						t.Fatalf("rejected operation reached the mail API: %v", calls)
					}
					return
				}
				if err != nil {
					t.Fatalf("own-bound operation failed: %v", err)
				}
				if len(calls) != 1 {
					t.Fatalf("expected exactly one mail API call, got %v", calls)
				}
				want := fmt.Sprintf("/mailboxes/%d/%s", sc.mailboxID, op.pathSuffix)
				if !strings.Contains(calls[0], want) {
					t.Fatalf("mail API call %q does not target %q", calls[0], want)
				}
			})
		}
	}
}

func TestHostAPIBackend_SendMailZeroMailboxUsesBoundDefault(t *testing.T) {
	ctx := context.Background()
	links := []map[string]any{
		// Non-default own mailbox first: resolution must honour is_active_selection,
		// then default only among this chat's active bindings.
		mailboxLinkFixture(501, 43, 1001, false, nil),
		mailboxLinkFixture(502, 42, 1001, true, nil),
		mailboxLinkFixture(503, 99, 2002, true, nil),
	}
	plat, rec := newMailBindingPlatform(links)
	backend := bot.NewHostAPIBackend(plat)
	res, err := backend.SendMail(ctx, bot.SendMailRequest{
		LinkID: 502, Key: "test-submission-key",
		TelegramChatID: 1001, MailboxID: 0,
		To: []string{"to@example.com"}, Subject: "subject", Body: "body",
	})
	if err != nil {
		t.Fatalf("SendMail with default mailbox failed: %v", err)
	}
	if res.Status != "pending" {
		t.Fatalf("unexpected SendMail result: %+v", res)
	}
	calls := rec.snapshot()
	if len(calls) != 1 || !strings.Contains(calls[0], "/mailboxes/42/send-queue") {
		t.Fatalf("expected SendMail to use chat-bound default mailbox 42, got %v", calls)
	}
}

func TestHostAPIBackend_SendMailZeroMailboxUnboundChatRejected(t *testing.T) {
	ctx := context.Background()
	links := []map[string]any{mailboxLinkFixture(601, 42, 1001, true, nil)}
	plat, rec := newMailBindingPlatform(links)
	backend := bot.NewHostAPIBackend(plat)
	_, err := backend.SendMail(ctx, bot.SendMailRequest{
		TelegramChatID: 3003, MailboxID: 0,
		To: []string{"to@example.com"}, Subject: "subject", Body: "body",
	})
	if !errors.Is(err, bot.ErrNotBound) {
		t.Fatalf("expected ErrNotBound, got %v", err)
	}
	if calls := rec.snapshot(); len(calls) != 0 {
		t.Fatalf("unbound SendMail reached the mail API: %v", calls)
	}
}
