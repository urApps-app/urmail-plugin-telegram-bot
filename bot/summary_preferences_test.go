package bot_test

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/url"
	"strings"
	"sync"
	"testing"

	"github.com/urApps-app/urmail-plugin-telegram-bot/bot"
)

const prefsKey = "prefs:mailbox:42"

func prefRequest(t *testing.T, app *bot.WASMPlugin, patch map[string]any, status int) map[string]any {
	t.Helper()
	req := bot.PluginHTTPRequest{Method: "GET", Path: "/preferences", Headers: map[string]string{"X-Urmail-Mailbox-ID": "42"}}
	if patch != nil {
		req.Method = "PATCH"
		req.BodyB64 = b64JSON(patch)
	}
	resp := app.HandleHTTP(t.Context(), req)
	raw, e := base64.StdEncoding.DecodeString(resp.BodyB64)
	var obj map[string]any
	if e != nil || resp.Status != status || json.Unmarshal(raw, &obj) != nil {
		t.Fatalf("preferences status=%d want=%d body=%s", resp.Status, status, raw)
	}
	if status == 200 && patch != nil {
		if obj["preferences"] == nil {
			t.Fatal("missing compatibility response")
		}
		obj = obj["settings"].(map[string]any)
	}
	return obj
}

func TestSummaryPreferencesNotificationMatrix(t *testing.T) {
	for _, tc := range []struct {
		workspace, link string
		enabled         bool
	}{
		{"inherit", "inherit", false}, {"inherit", "on", true}, {"inherit", "off", false},
		{"on", "inherit", true}, {"on", "on", true}, {"on", "off", false},
		{"off", "inherit", false}, {"off", "on", false}, {"off", "off", false},
	} {
		t.Run(tc.workspace+"-"+tc.link, func(t *testing.T) {
			p := newChatFixture(t)
			p.summaryStatus = "completed"
			link := mailboxLinkFixture(12, 42, 7001, true, nil)
			link["content_policy"] = "allow_send"
			if tc.link != "inherit" {
				link["preferences"].(map[string]any)["auto_summary_on_match"] = tc.link == "on"
			}
			p.apiHandler = func(req bot.HostAPICallRequest) (bot.HostAPICallResponse, error) {
				if strings.HasPrefix(req.Path, "/api/plugin/v1/links") {
					return bot.HostAPICallResponse{Status: 200, BodyB64: b64JSON(map[string]any{"links": []any{link}})}, nil
				}
				return p.serve(req)
			}
			settings := prefRequest(t, p.app, nil, 200)
			if settings["summary_binding_state"] != tc.link || settings["summary_mode"] != "inherit" || settings["prefs_revision"] != "absent" {
				t.Fatal(settings)
			}
			// The workspace posts all fields, including the legacy false and read-only binding state.
			settings["summary_mode"] = tc.workspace
			settings["notify_task_due"] = true
			settings["summary_binding_state"] = "on"
			saved := prefRequest(t, p.app, settings, 200)
			if saved["summary_binding_state"] != tc.link || saved["summary_mode"] != tc.workspace || saved["prefs_revision"] == "absent" {
				t.Fatal(saved)
			}
			p.deliver(t, "mail")
			if len(p.httpReqs) != 1 || strings.Contains(p.callsText(), "/summarize") != tc.enabled || strings.Contains(p.last(t), "Hello") != tc.enabled {
				t.Fatalf("calls=%v card=%s", p.calls, p.last(t))
			}
			if !tc.enabled {
				p.do(t, "card", "sum:42:I:10:3")
				if !strings.Contains(p.callsText(), "/summarize") {
					t.Fatal("manual summary blocked")
				}
			}
		})
	}
}

func TestSummaryPreferencesWorkspaceVersions(t *testing.T) {
	p := newChatFixture(t)
	disabled := prefRequest(t, p.app, map[string]any{"include_ai_summary": false}, 200)
	if disabled["summary_mode"] != "off" {
		t.Fatal(disabled)
	}
	prefRequest(t, p.app, map[string]any{"include_ai_summary": true}, 409)
	for _, raw := range []string{`{"include_ai_summary":false}`, `{"notify_note_comment":true}`, `{}`} {
		p.kv[prefsKey] = []byte(raw)
		v := prefRequest(t, p.app, map[string]any{"notify_calendar_invitation": true}, 200)
		if v["summary_mode"] != "off" {
			t.Fatal(v)
		}
	}
	old := prefRequest(t, p.app, nil, 200)
	prefRequest(t, p.app, map[string]any{"summary_mode": "on"}, 409)
	prefRequest(t, p.app, map[string]any{"summary_mode": "other", "prefs_revision": old["prefs_revision"]}, 400)
	old["summary_mode"] = "on"
	newer := prefRequest(t, p.app, old, 200)
	newer["include_ai_summary"] = false
	if current := prefRequest(t, p.app, newer, 200); current["summary_mode"] != "off" {
		t.Fatalf("legacy opt-out ignored: %v", current)
	}
	newer["summary_mode"] = "on"
	newer["notify_note_comment"] = false
	if obj := prefRequest(t, p.app, newer, 409); obj["error"] != "PREFERENCES_CHANGED" {
		t.Fatal(obj)
	}
	if v := prefRequest(t, p.app, nil, 200); v["summary_mode"] != "off" {
		t.Fatal(v)
	}
	p.kv[prefsKey] = []byte("null")
	prefRequest(t, p.app, nil, 500)
}

// Both instances read an absent KV revision before racing at the host.
type competingPrefs struct {
	*mockHostPlatform
	gate sync.WaitGroup
}

func (p *competingPrefs) KVCompareAndPut(ctx context.Context, key string, val []byte, expected string) (bool, error) {
	p.gate.Done()
	p.gate.Wait()
	return p.mockHostPlatform.KVCompareAndPut(ctx, key, val, expected)
}

func TestSummaryPreferencesConcurrentWrite(t *testing.T) {
	p := &competingPrefs{mockHostPlatform: newMockHostPlatform()}
	p.gate.Add(2)
	statuses := make(chan int, 2)
	for _, mode := range []string{"on", "off"} {
		app, err := bot.NewWASMPlugin(p)
		if err != nil {
			t.Fatal(err)
		}
		req := bot.PluginHTTPRequest{Method: "PATCH", Path: "/preferences", Headers: map[string]string{"X-Urmail-Mailbox-ID": "42"}, BodyB64: b64JSON(map[string]string{"prefs_revision": "absent", "summary_mode": mode})}
		go func() { statuses <- app.HandleHTTP(t.Context(), req).Status }()
	}
	a, b := <-statuses, <-statuses
	if !(a == 200 && b == 409 || a == 409 && b == 200) {
		t.Fatalf("wanted a conflict, got %d,%d", a, b)
	}
}

func TestSummaryPreferencesBindingContract(t *testing.T) {
	link := mailboxLinkFixture(941, 42, 1001, true, nil)
	prefs := link["preferences"].(map[string]any)
	prefs["auto_summary_on_match"] = false
	app, p, _, _ := newMiniAppMailPolicyApp(t, link)
	fallback := p.apiHandler
	var delta map[string]any
	p.apiHandler = func(req bot.HostAPICallRequest) (bot.HostAPICallResponse, error) {
		switch {
		case req.Method == "PATCH" && req.Path == "/api/plugin/v1/links/941":
			var body struct {
				Preferences map[string]any `json:"preferences"`
			}
			if e := json.Unmarshal([]byte(payload64(req.BodyB64)), &body); e != nil {
				t.Fatal(e)
			}
			delta = body.Preferences
			for k, v := range delta {
				prefs[k] = v
			}
		case req.Method == "POST" && req.Path == "/api/plugin/v1/bind-tokens/consume":
		default:
			return fallback(req)
		}
		return bot.HostAPICallResponse{Status: 200, BodyB64: b64JSON(link)}, nil
	}
	p.kv[prefsKey] = []byte(`{"include_ai_summary":true}`)
	initData := signTestInitData(routesTestToken, bot.TelegramWebAppUser{ID: 1001}, p.nowUnix)
	auth := miniRequest(t, app, "", "POST", "auth", map[string]string{"init_data": initData}, 200)
	token := "access_token=" + url.QueryEscape(auth["token"].(string))
	first := func(obj map[string]any) map[string]any { return obj["bindings"].([]any)[0].(map[string]any) }
	check := func(obj map[string]any, mode, workspace string) {
		t.Helper()
		if obj["summary_mode"] != mode || obj["workspace_summary_mode"] != workspace || obj["auto_summary_on_match"] != (mode == "on") {
			t.Fatal(obj)
		}
	}
	check(first(auth), "off", "on")
	check(first(miniRequest(t, app, token, "GET", "me", nil, 200)), "off", "on")
	confirm := miniRequest(t, app, token, "POST", "bind/confirm", map[string]any{"bind_token": "sample"}, 200)
	check(confirm["binding"].(map[string]any), "off", "on")
	miniRequest(t, app, token+"&link_id=941", "PATCH", "bindings/42", map[string]any{"auto_summary_on_match": true}, 409)
	for _, mode := range []string{"on", "off", "inherit"} {
		patch := map[string]any{"summary_mode": mode, "workspace_summary_mode": "off"}
		obj := miniRequest(t, app, token+"&link_id=941", "PATCH", "bindings/42", patch, 200)
		check(obj["binding"].(map[string]any), mode, "on")
		if len(delta) != 1 {
			t.Fatal(delta)
		}
	}
	miniRequest(t, app, token+"&link_id=941", "PATCH", "bindings/42", map[string]any{"summary_mode": "unknown"}, 400)
	obj := miniRequest(t, app, token+"&link_id=941", "PATCH", "bindings/42", map[string]any{"auto_summary_on_match": true}, 200)
	check(obj["binding"].(map[string]any), "on", "on")
	miniRequest(t, app, token+"&link_id=941", "PATCH", "bindings/42", map[string]any{"notify_enabled": false}, 200)
	if len(delta) != 1 || delta["notify_enabled"] != false {
		t.Fatal(delta)
	}
	if _, err := bot.NewHostAPIBackend(p).ToggleMailboxNotify(t.Context(), 1001, 42, true); err != nil || len(delta) != 1 || delta["notify_enabled"] != true {
		t.Fatal(delta, err)
	}
	p.kv[prefsKey] = []byte("{")
	check(first(miniRequest(t, app, token, "GET", "me", nil, 200)), "on", "unknown")
	delete(p.kv, prefsKey)
	other := mailboxLinkFixture(942, 42, 1002, false, nil)
	p.apiHandler = func(req bot.HostAPICallRequest) (bot.HostAPICallResponse, error) {
		if strings.Contains(req.Path, "/links?") {
			return bot.HostAPICallResponse{Status: 200, BodyB64: b64JSON(map[string]any{"links": []any{link, other}})}, nil
		}
		return fallback(req)
	}
	if v := prefRequest(t, app, nil, 200); v["summary_binding_state"] != "mixed" {
		t.Fatal(v)
	}
	p.apiHandler = func(req bot.HostAPICallRequest) (bot.HostAPICallResponse, error) {
		return bot.HostAPICallResponse{Status: 200, BodyB64: b64JSON(map[string]any{"links": []any{}})}, nil
	}
	if v := prefRequest(t, app, nil, 200); v["summary_binding_state"] != "unknown" {
		t.Fatal(v)
	}
	p.apiHandler = func(req bot.HostAPICallRequest) (bot.HostAPICallResponse, error) {
		return bot.HostAPICallResponse{}, fmt.Errorf("unavailable")
	}
	if v := prefRequest(t, app, nil, 200); v["summary_binding_state"] != "unknown" {
		t.Fatal(v)
	}
}

func TestAutomaticSummaryRechecksBindingBeforeRequestAndDelivery(t *testing.T) {
	for _, phase := range []string{"before", "during"} {
		for _, change := range []string{"workspace-off", "binding-off", "workspace-muted", "binding-muted", "rebound", "scope", "policy", "filter", "binding-error", "prefs-error"} {
			t.Run(phase+"/"+change, func(t *testing.T) {
				p := newChatFixture(t)
				p.summaryStatus = "completed"
				p.kv[prefsKey] = []byte(`{"include_ai_summary":true}`)
				entry := mailboxLinkFixture(12, 42, 7001, true, nil)
				entry["content_policy"] = "allow_send"
				prefs := entry["preferences"].(map[string]any)
				prefs["auto_summary_on_match"] = true
				reads, calls := 0, 0
				p.apiHandler = func(req bot.HostAPICallRequest) (bot.HostAPICallResponse, error) {
					if strings.Contains(req.Path, "/summarize") {
						calls++
					}
					if !strings.HasPrefix(req.Path, "/api/plugin/v1/links") {
						return p.serve(req)
					}
					reads++
					if (phase == "before" && reads >= 2) || (phase == "during" && calls > 0) {
						switch change {
						case "workspace-off":
							p.kv[prefsKey] = []byte(`{"include_ai_summary":false}`)
						case "binding-off":
							prefs["auto_summary_on_match"] = false
						case "workspace-muted":
							p.kv[prefsKey] = []byte(`{"notify_new_mail":false,"include_ai_summary":true}`)
						case "binding-muted":
							prefs["notify_enabled"] = false
						case "rebound":
							entry["id"] = 13
						case "scope":
							entry["delegated_scopes"] = []string{"mail:send"}
						case "policy":
							entry["content_policy"] = "notify_only"
						case "filter":
							prefs["filters"] = map[string]any{"folders": []string{"Other"}}
						case "binding-error":
							return bot.HostAPICallResponse{Status: 503}, nil
						case "prefs-error":
							p.failPrefs = true
						}
					}
					return bot.HostAPICallResponse{Status: 200, BodyB64: b64JSON(map[string]any{"links": []any{entry}})}, nil
				}
				var d bot.NotificationDelivery
				d.BindingID, d.ExternalSubject = 12, "7001"
				d.Notification.TypeID = "mail.received"
				d.Notification.Params = json.RawMessage(`{"folder":"INBOX","uid":10,"uid_validity":3,"subject":"Topic"}`)
				err := p.app.DeliverNotification(t.Context(), 42, "mail", d)
				if (err != nil) != strings.HasSuffix(change, "-error") {
					t.Fatalf("unexpected error: %v", err)
				}
				want := 0
				if phase == "during" {
					want = 1
				}
				if calls != want {
					t.Fatalf("summary requests=%d, want %d", calls, want)
				}
				if strings.HasSuffix(change, "-off") || change == "policy" {
					if len(p.httpReqs) != 1 || !strings.Contains(p.last(t), "Topic") || strings.Contains(p.last(t), "Hello") {
						t.Fatal("expected only the original notification")
					}
				} else if len(p.httpReqs) != 0 {
					t.Fatal("a muted, invalid, or unverified link was notified")
				}
			})
		}
	}
}
