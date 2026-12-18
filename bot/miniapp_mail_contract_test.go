package bot_test

import (
	"encoding/base64"
	"encoding/json"
	"strings"
	"testing"

	"github.com/urApps-app/urmail-plugin-telegram-bot/bot"
)

func miniRequest(t *testing.T, app *bot.WASMPlugin, query, method, path string, data any, status int) map[string]any {
	t.Helper()
	req := bot.PluginHTTPRequest{Method: method, Path: "/app/api/" + path, Query: query}
	if data != nil {
		req.BodyB64 = b64JSON(data)
	}
	resp := app.HandleHTTP(t.Context(), req)
	raw, err := base64.StdEncoding.DecodeString(resp.BodyB64)
	var out map[string]any
	if err != nil || resp.Status != status || json.Unmarshal(raw, &out) != nil {
		t.Fatalf("%s %s status %d, expected %d, body %s", method, path, resp.Status, status, raw)
	}
	return out
}

func TestMiniAppOldGrantBoundaries(t *testing.T) {
	link := mailboxLinkFixture(941, 42, 1001, true, nil)
	link["delegated_scopes"] = []string{"mail:read", "mail:send"}
	app, plat, token, calls := newMiniAppMailPolicyApp(t, link)
	invoke := func(method, path string, body any, status int) {
		t.Helper()
		miniRequest(t, app, token+"&uid_validity=11", method, "mailboxes/42/"+path, body, status)
	}
	patch := map[string]any{"uid_validity": 11, "actions": []string{"mark_read"}, "uids": []int{7}}
	submit := map[string]any{"action": "submit", "key": "sample-delivery-key", "body": "Test", "to": []string{"test@example.test"}}
	invoke("POST", "send", submit, 410)
	invoke("PATCH", "preferences", map[string]any{"allow_all_remote_images": true}, 403)
	invoke("POST", "messages/7/action", patch, 403)
	invoke("POST", "messages/batch-action", patch, 403)
	invoke("POST", "messages/7/move", map[string]any{"uid_validity": 11, "target_folder": "Archive"}, 403)
	if *calls != 0 {
		t.Fatal("legacy binding changed mailbox state")
	}
	invoke("GET", "messages/7", nil, 200)
	req := plat.apiCalls[len(plat.apiCalls)-1]
	if !strings.Contains(req.Path, "mark_seen=0") || !strings.Contains(req.Path, "uid_validity=11") {
		t.Fatalf("unsafe detail path: %s", req.Path)
	}
	invoke("GET", "preferences", nil, 200)
	invoke("POST", "send-queue", submit, 200)
	link["delegated_scopes"] = []string{"mail:send"}
	invoke("POST", "send-queue", submit, 200)
	before := *calls
	invoke("GET", "preferences", nil, 403)
	invoke("GET", "drafts/7", nil, 403)
	invoke("POST", "drafts", submit, 403)
	submit["draft_uid"] = 7
	invoke("POST", "send-queue", submit, 403)
	link["delegated_scopes"] = []string{"mail:read"}
	invoke("GET", "drafts/7", nil, 403)
	invoke("POST", "drafts", submit, 403)
	invoke("POST", "send-queue", submit, 403)
	link["delegated_scopes"] = []string{"mail:read", "mail:send"}
	link["content_policy"] = "full_body"
	invoke("GET", "drafts/7", nil, 403)
	invoke("POST", "drafts", submit, 403)
	link["external_subject"] = "1002"
	invoke("GET", "messages/7", nil, 404)
	if before != *calls {
		t.Fatal("denied operation reached host")
	}
}

func TestMiniAppDraftAndSubmissionContracts(t *testing.T) {
	link := mailboxLinkFixture(941, 42, 1001, true, nil)
	link["delegated_scopes"] = []string{"mail:read", "mail:send"}
	app, plat, token, _ := newMiniAppMailPolicyApp(t, link)
	fallback := plat.apiHandler
	var seen map[string]any
	var conflict string
	plat.apiHandler = func(req bot.HostAPICallRequest) (bot.HostAPICallResponse, error) {
		if req.Path != "/api/plugin/v1/mailboxes/42/send-queue" {
			return fallback(req)
		}
		raw, _ := base64.StdEncoding.DecodeString(req.BodyB64)
		seen = nil
		if json.Unmarshal(raw, &seen) != nil || seen["link_id"] != float64(941) {
			t.Fatalf("invalid queue request %s", raw)
		}
		if conflict != "" {
			return bot.HostAPICallResponse{Status: 409, BodyB64: b64JSON(map[string]any{"error": map[string]string{"code": conflict}})}, nil
		}
		return bot.HostAPICallResponse{Status: 200, BodyB64: b64JSON(map[string]any{"uid": 8, "uid_validity": 11, "draft_version": "proof", "bcc": []string{"other@example.test"}, "attachments": []any{"part"}, "references": "<msg@test>"})}, nil
	}
	q := token + "&link_id=941"
	drafts := "mailboxes/42/drafts"
	queue := "mailboxes/42/send-queue"
	save := map[string]any{"key": "sample-delivery-key", "link_id": 123, "body": "body", "parts": [][]string{{"part"}}, "bcc": []string{"other@example.test"}, "references": "<msg@test>"}
	miniRequest(t, app, q, "GET", drafts+"/7", nil, 400)
	miniRequest(t, app, q, "POST", queue, map[string]any{"action": "draft_get"}, 400)
	miniRequest(t, app, q, "POST", queue, map[string]any{"action": "query", "Link_id": 9}, 400)
	miniRequest(t, app, q, "POST", drafts, map[string]any{"Action": "submit"}, 400)
	miniRequest(t, app, token+"&link_id=943", "POST", queue, save, 404)
	miniRequest(t, app, token+"&link_id=943", "POST", drafts, save, 404)
	if seen != nil {
		t.Fatal("invalid requests reached queue")
	}
	miniRequest(t, app, q, "POST", drafts, save, 200)
	if seen["action"] != "draft_save" || seen["uid"] != float64(0) || seen["parts"] == nil || seen["bcc"] == nil || seen["references"] != "<msg@test>" {
		t.Fatalf("new draft: %v", seen)
	}
	read := miniRequest(t, app, q+"&uid_validity=11&latest=1", "GET", drafts+"/7", nil, 200)
	if seen["action"] != "draft_get" || seen["uid"] != float64(7) || seen["uid_validity"] != float64(11) || seen["latest"] != true || read["draft_version"] != "proof" || read["bcc"] == nil || read["attachments"] == nil {
		t.Fatalf("get draft: %v -> %v", seen, read)
	}
	save["uid_validity"], save["draft_version"] = 11, read["draft_version"]
	miniRequest(t, app, q, "POST", drafts+"/8", save, 200)
	if seen["action"] != "draft_save" || seen["uid"] != float64(8) || seen["draft_version"] != "proof" {
		t.Fatalf("replace draft %v", seen)
	}
	submit := map[string]any{"key": "sample-delivery-key", "action": "submit", "draft_uid": 8, "draft_uid_validity": 11, "draft_version": "proof"}
	for _, tc := range []struct{ code, want string }{{"IDEMPOTENCY_CONFLICT", "IDEMPOTENCY_CONFLICT"}, {"DRAFT_CHANGED", "DRAFT_CHANGED"}, {"DRAFT_SAVE_UNCERTAIN", "MAIL_QUEUE_ERROR"}} {
		conflict = tc.code
		if got := miniRequest(t, app, q, "POST", queue, submit, 409)["error"]; got != tc.want {
			t.Fatalf("%s returned %s", tc.code, got)
		}
	}
	if got := miniRequest(t, app, q, "POST", drafts+"/8", save, 409)["error"]; got != "DRAFT_UNAVAILABLE" {
		t.Fatalf("unknown draft outcome: %v", got)
	}
}

func TestMiniAppPreferencesArePerUser(t *testing.T) {
	link := mailboxLinkFixture(941, 42, 1001, true, nil)
	link["delegated_scopes"] = []string{}
	app, plat, token, calls := newMiniAppMailPolicyApp(t, link)
	const prefs = "preferences/app"
	miniRequest(t, app, "", "GET", prefs, nil, 401)
	miniRequest(t, app, token, "PATCH", prefs, map[string]any{"autoMarkRead": false, "defaultStartupView": "unified"}, 200)
	miniRequest(t, app, token, "PATCH", prefs, map[string]any{"leftSwipeAction": "delete"}, 200)
	miniRequest(t, app, token, "PATCH", prefs, map[string]any{"leftSwipeAction": "move"}, 400)
	out := miniRequest(t, app, token, "GET", prefs, nil, 200)
	if out["autoMarkRead"] != false || out["defaultStartupView"] != "unified" || out["leftSwipeAction"] != "delete" || out["lightEmailPaperInDark"] != true {
		t.Fatalf("lost preferences %v", out)
	}
	other := miniAppSession(t, app, plat, 1002)
	out = miniRequest(t, app, other, "GET", prefs, nil, 200)
	if out["autoMarkRead"] != true || out["leftSwipeAction"] != "archive" || *calls > 0 {
		t.Fatalf("preferences escaped user scope %v", out)
	}
}

func TestMiniAppAttachmentRevalidatesLinkAndGeneration(t *testing.T) {
	link := mailboxLinkFixture(941, 42, 1001, true, nil)
	app, plat, token, _ := newMiniAppMailPolicyApp(t, link)
	lookup := "mailboxes/42/messages/7/attachments/2.1/link"
	miniRequest(t, app, token, "POST", lookup, nil, 409)
	out := miniRequest(t, app, token+"&uid_validity=11&folder=Archive", "POST", lookup, nil, 200)
	path := strings.TrimPrefix(out["url"].(string), bot.DefaultBasePath)
	fallback := plat.apiHandler
	calls := 0
	plat.apiHandler = func(req bot.HostAPICallRequest) (bot.HostAPICallResponse, error) {
		if !strings.Contains(req.Path, "/attachments/") {
			return fallback(req)
		}
		calls++
		if req.Path != "/api/plugin/v1/mailboxes/42/messages/7/attachments/2.1?folder=Archive&uid_validity=11" {
			t.Fatal(req.Path)
		}
		if calls == 2 {
			return bot.HostAPICallResponse{Status: 409, BodyB64: b64JSON(map[string]string{"code": "MESSAGE_CHANGED"})}, nil
		}
		return bot.HostAPICallResponse{Status: 200, BodyB64: b64JSON(map[string]string{"filename": "part", "data_b64": "YQ=="})}, nil
	}
	download := func(status int) {
		t.Helper()
		resp := app.HandleHTTP(t.Context(), bot.PluginHTTPRequest{Method: "GET", Path: path})
		if resp.Status != status || status == 200 && (resp.BodyB64 != "YQ==" || resp.Headers["Cache-Control"] != "no-store") {
			t.Fatalf("download status %d, want %d", resp.Status, status)
		}
	}
	download(200)
	download(409)
	link["id"] = 942
	download(403)
	link["id"] = 941
	link["delegated_scopes"] = []string{"mail:send"}
	download(403)
	plat.nowUnix += 301
	download(401)
	if calls != 2 {
		t.Fatal("blocked downloads fetched mail")
	}
}

func TestMiniAppBindingChangesPinOriginalLink(t *testing.T) {
	link := mailboxLinkFixture(941, 42, 1001, true, nil)
	app, plat, token, _ := newMiniAppMailPolicyApp(t, link)
	fallback := plat.apiHandler
	writes := 0
	plat.apiHandler = func(req bot.HostAPICallRequest) (bot.HostAPICallResponse, error) {
		if req.Method == "DELETE" || req.Method == "PATCH" {
			if req.Path != "/api/plugin/v1/links/941" {
				t.Fatal(req.Path)
			}
			writes++
			return bot.HostAPICallResponse{Status: 200, BodyB64: b64JSON(link)}, nil
		}
		return fallback(req)
	}
	for _, method := range []string{"PATCH", "DELETE"} {
		for _, suffix := range []string{"", "&link_id=942", "&link_id=941&link_id=942"} {
			miniRequest(t, app, token+suffix, method, "bindings/42", map[string]any{"notify_enabled": false}, 404)
		}
		miniRequest(t, app, token+"&link_id=941", method, "bindings/42", map[string]any{"notify_enabled": false}, 200)
	}
	if writes != 2 {
		t.Fatalf("unexpected writes: %d", writes)
	}
}

func TestMiniAppStatusPollIsReadOnlyAndPolicyScoped(t *testing.T) {
	link := mailboxLinkFixture(941, 42, 1001, true, nil)
	link["content_policy"] = "allow_send"
	link["preferences"] = map[string]any{"content_policy": "summary"}
	app, plat, token, calls := newMiniAppMailPolicyApp(t, link)
	q := token + "&uid_validity=11&folder=Archive"
	miniRequest(t, app, q, "GET", "mailboxes/42/messages/7", nil, 403)
	miniRequest(t, app, q, "POST", "mailboxes/42/messages/7/action", map[string]any{"action": "delete", "uid_validity": 11}, 403)
	if *calls != 0 {
		t.Fatal("policy or delete scope bypass")
	}
	seen := 0
	fallback := plat.apiHandler
	plat.apiHandler = func(req bot.HostAPICallRequest) (bot.HostAPICallResponse, error) {
		if !strings.Contains(req.Path, "/summarize") {
			return fallback(req)
		}
		seen++
		var body map[string]any
		if json.Unmarshal([]byte(payload64(req.BodyB64)), &body) != nil || body["read_only"] != true || body["uid_validity"] != float64(11) || body["folder"] != "Archive" || body["language"] != "en" {
			t.Fatalf("invalid poll %v", body)
		}
		return bot.HostAPICallResponse{Status: 202, BodyB64: b64JSON(map[string]any{"status": "uncertain", "operation_id": "op1"})}, nil
	}
	data := map[string]any{"uid_validity": 11, "language": "en", "read_only": true}
	out := miniRequest(t, app, q, "POST", "mailboxes/42/messages/7/summarize", data, 202)
	if out["status"] != "uncertain" || out["operation_id"] != "op1" {
		t.Fatalf("unexpected poll result %v", out)
	}
	link["preferences"] = map[string]any{"content_policy": "notify_only"}
	miniRequest(t, app, q, "POST", "mailboxes/42/messages/7/summarize", data, 403)
	if seen != 1 {
		t.Fatal("denied poll reached core")
	}
}
