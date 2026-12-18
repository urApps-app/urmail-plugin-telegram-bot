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

type opsConfigHost struct {
	*mockHostPlatform
	failWrite bool
}

func (h *opsConfigHost) KVPut(ctx context.Context, key string, value []byte, ttl int64) error {
	if h.failWrite {
		return context.DeadlineExceeded
	}
	return h.mockHostPlatform.KVPut(ctx, key, value, ttl)
}

func TestOpsAuthoritativePermissions(t *testing.T) {
	ctx := context.Background()
	host := &opsConfigHost{mockHostPlatform: newMockHostPlatform()}
	cfg := map[string]any{"bot_token": routesTestToken, "ops_chat_ids": []int64{1001, -2002}, "admin_chat_ids": []int64{888}}
	unavailable := false
	reads := 0
	host.apiHandler = func(req bot.HostAPICallRequest) (bot.HostAPICallResponse, error) {
		switch req.Path {
		case "/api/plugin/v1/self/config":
			if unavailable {
				return bot.HostAPICallResponse{Status: 503}, nil
			}
			return bot.HostAPICallResponse{Status: 200, BodyB64: b64JSON(map[string]any{"config": cfg})}, nil
		case "/api/plugin/v1/ops/status":
			reads++
			return bot.HostAPICallResponse{Status: 200, BodyB64: b64JSON(map[string]any{"queue_depth": 3, "last_backup_error": "TEST_ONLY", "config_status": map[string]string{"error": "TEST_ONLY"}, "recent_backups": []map[string]string{{"error": "TEST_ONLY"}}, "tls_certs": map[string]any{"items": []map[string]string{{"last_error": "TEST_ONLY"}}}})}, nil
		}
		return bot.HostAPICallResponse{Status: 200, BodyB64: b64JSON(map[string]any{"links": []int{}})}, nil
	}
	app, err := bot.NewWASMPlugin(host)
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(cfg)
	if err = app.OnConfigChanged(ctx, raw); err != nil {
		t.Fatal(err)
	}
	login := func(id int64, want bool) string {
		t.Helper()
		init := signTestInitData(routesTestToken, bot.TelegramWebAppUser{ID: id}, host.nowUnix)
		res := app.HandleHTTP(ctx, bot.PluginHTTPRequest{Method: "POST", Path: "/app/api/auth", BodyB64: b64JSON(map[string]string{"init_data": init})})
		var auth struct {
			Token string `json:"token"`
			Ops   bool   `json:"ops_authorized"`
		}
		body, _ := base64.StdEncoding.DecodeString(res.BodyB64)
		if res.Status != 200 || json.Unmarshal(body, &auth) != nil || auth.Token == "" || auth.Ops != want {
			t.Fatalf("login id %d got status %d authorized %v", id, res.Status, auth.Ops)
		}
		return auth.Token
	}
	first := login(1001, true)
	login(888, false)
	request := func(instance *bot.WASMPlugin, token string, want int) {
		t.Helper()
		before := reads
		res := instance.HandleHTTP(ctx, bot.PluginHTTPRequest{Method: "GET", Path: "/app/api/ops/status", Query: "access_token=" + url.QueryEscape(token)})
		raw, _ := base64.StdEncoding.DecodeString(res.BodyB64)
		if strings.Contains(string(raw), "TEST_ONLY") {
			t.Fatal("raw host diagnostics escaped from the Mini App")
		}
		if res.Status != want || (want == 403 && before != reads) {
			t.Fatalf("ops status %d want %d, backend calls %d", res.Status, want, reads-before)
		}
	}
	request(app, first, 200)
	second, err := bot.NewWASMPlugin(host)
	if err != nil {
		t.Fatal(err)
	}
	request(second, first, 200)
	host.failWrite = true
	cfg["ops_user_ids"] = []int64{}
	raw, _ = json.Marshal(cfg)
	if err := app.OnConfigChanged(ctx, raw); err == nil {
		t.Fatal("failed cache write hidden")
	}
	host.failWrite = false
	request(app, first, 403)
	request(second, first, 403)
	login(1001, false)
	backend := bot.NewHostAPIBackend(host)
	if _, err = backend.GetOpsStatus(ctx, -2002); err != nil {
		t.Fatal("group must retain summary")
	}
	if _, err = backend.GetOpsStatus(ctx, 1001); !errors.Is(err, bot.ErrUnauthorizedOps) {
		t.Fatal("old chat grant revived")
	}
	cfg["ops_user_ids"] = []int64{3003, -333}
	cfg["ops_chat_ids"] = []int64{-2002, 1001}
	login(1001, false)
	request(app, login(3003, true), 200)
	if _, err = backend.GetOpsStatus(ctx, -333); !errors.Is(err, bot.ErrUnauthorizedOps) {
		t.Fatal("negative user entry inherited group permissions")
	}
	cfg["ops_user_ids"] = nil
	request(app, first, 403)
	delete(cfg, "ops_user_ids")
	unavailable = true
	request(app, first, 403)
	login(1001, false)
	for _, req := range host.apiCalls {
		if strings.Contains(req.Path, "telegram.org") {
			t.Fatal("unexpected external call")
		}
	}
}
