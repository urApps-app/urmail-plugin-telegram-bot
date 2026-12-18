package bot

import (
	"context"
	"encoding/json"
	"net/url"
	"strconv"
	"strings"
)

func invalidMiniInput() PluginHTTPResponse {
	return jsonResp(400, map[string]string{"error": "INVALID_PARAMS"})
}
func draftConflict() PluginHTTPResponse {
	return jsonResp(409, map[string]string{"error": "DRAFT_CHANGED"})
}
func staleMessage() PluginHTTPResponse {
	return jsonResp(409, map[string]string{"error": "MESSAGE_CHANGED"})
}

// Do not forward arbitrary keys to the case-insensitive Go decoder on the
// host. The link and operation are always chosen by the authenticated route.
func validQueueFields(payload map[string]any) bool {
	for key := range payload {
		switch key {
		case "action", "link_id", "key", "to", "cc", "bcc", "subject", "body", "in_reply_to", "references", "parts", "part", "draft_uid", "draft_uid_validity", "draft_version", "uid_validity":
		default:
			return false
		}
	}
	return payload != nil
}

func (h *MiniAppHandler) draft(ctx context.Context, req PluginHTTPRequest, b MailboxBinding, path string) PluginHTTPResponse {
	var uid uint64
	var err error
	if path != "drafts" {
		uid, err = strconv.ParseUint(strings.TrimPrefix(path, "drafts/"), 10, 32)
		if err != nil || uid == 0 {
			return invalidMiniInput()
		}
	}
	payload := map[string]any{}
	switch req.Method {
	case "GET":
		q, _ := url.ParseQuery(req.Query)
		validity, e := strconv.ParseUint(q.Get("uid_validity"), 10, 32)
		if e != nil || validity == 0 || uid == 0 {
			return invalidMiniInput()
		}
		payload["action"] = "draft_get"
		payload["uid_validity"] = validity
		payload["latest"] = q.Get("latest") == "1"
	case "POST":
		if decodeJSONBody(req.BodyB64, &payload) != nil || !validQueueFields(payload) {
			return invalidMiniInput()
		}
		payload["action"] = "draft_save"
	default:
		return invalidMiniInput()
	}
	payload["uid"] = uid
	payload["link_id"] = b.ID
	result, status, err := h.backend.QueueMail(ctx, b.MailboxID, payload)
	if err != nil {
		if status == 409 && err == errDraftChanged {
			return draftConflict()
		}
		if status < 400 || status > 599 {
			status = 502
		}
		return jsonResp(status, map[string]string{"error": "DRAFT_UNAVAILABLE"})
	}
	return jsonResp(200, result)
}

type appPreferences struct {
	AutoMarkRead bool   `json:"autoMarkRead"`
	LightPaper   bool   `json:"lightEmailPaperInDark"`
	Swipe        string `json:"leftSwipeAction"`
	Startup      string `json:"defaultStartupView"`
}

func (h *MiniAppHandler) appPreferences(ctx context.Context, req PluginHTTPRequest, claims *MiniAppClaims) PluginHTTPResponse {
	key := "app-prefs:" + strconv.FormatInt(claims.TelegramUserID, 10)
	v := appPreferences{true, true, "archive", "default_mailbox"}
	data, found, err := h.platform.KVGet(ctx, key)
	if err != nil || found && json.Unmarshal(data, &v) != nil {
		return jsonResp(503, map[string]string{"error": "PREFERENCES_UNAVAILABLE"})
	}
	if req.Method == "PATCH" {
		if decodeJSONBody(req.BodyB64, &v) != nil || (v.Swipe != "archive" && v.Swipe != "delete") || (v.Startup != "default_mailbox" && v.Startup != "unified") {
			return invalidMiniInput()
		}
		raw, _ := json.Marshal(v)
		if h.platform.KVPut(ctx, key, raw, 0) != nil {
			return jsonResp(503, map[string]string{"error": "PREFERENCES_UNAVAILABLE"})
		}
	}
	return jsonResp(200, v)
}
