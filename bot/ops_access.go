package bot

import (
	"context"
	"encoding/json"
	"strings"
)

// Positive IDs previously entered as private chats are the only unambiguous
// legacy user grants. An explicitly empty list must never revive those grants.
func (c PluginConfigData) opsRecipients() []int64 {
	ids := make([]int64, 0, len(c.OpsChatIDs)+len(c.OpsUserIDs))
	for _, id := range c.OpsChatIDs {
		if id < 0 || (id > 0 && c.OpsUserIDs == nil) {
			ids = append(ids, id)
		}
	}
	for _, id := range c.OpsUserIDs {
		if id > 0 {
			ids = append(ids, id)
		}
	}
	return ids
}

// The shared KV can outlive a rejected config callback. It cannot authorize
// access. Read the store for each privileged operation and deny on ambiguity.
func (b *HostAPIBackend) currentOpsRecipients(ctx context.Context) []int64 {
	var self HostSelfConfigResponse
	if _, err := b.doAPI(ctx, "GET", "/api/plugin/v1/self/config", nil, &self); err != nil {
		return nil
	}
	var cfg PluginConfigData
	var fields map[string]json.RawMessage
	if json.Unmarshal(self.Config, &cfg) != nil || strings.TrimSpace(cfg.BotToken) == "" || json.Unmarshal(self.Config, &fields) != nil {
		return nil
	}
	if _, exists := fields["ops_user_ids"]; exists && cfg.OpsUserIDs == nil {
		return nil
	}
	return cfg.opsRecipients()
}

func (b *HostAPIBackend) authorizedOpsUser(ctx context.Context, id int64) bool {
	return id > 0 && containsInt64(b.currentOpsRecipients(ctx), id)
}

// Older hosts may return raw diagnostics in the summary and history.
func filterOpsDiagnostics(status map[string]any) {
	filter := func(obj map[string]any, key string) {
		if _, exists := obj[key]; !exists {
			return
		}
		switch obj[key] {
		case "timeout", "storage", "denied", "network", "other":
			return
		default:
			obj[key] = "other"
		}
	}
	filter(status, "last_backup_error")
	cfg, _ := status["config_status"].(map[string]any)
	filter(cfg, "error")
	backups, _ := status["recent_backups"].([]any)
	for _, entry := range backups {
		row, _ := entry.(map[string]any)
		filter(row, "error")
	}
	tls, _ := status["tls_certs"].(map[string]any)
	certs, _ := tls["items"].([]any)
	for _, entry := range certs {
		row, _ := entry.(map[string]any)
		filter(row, "last_error")
	}
}
