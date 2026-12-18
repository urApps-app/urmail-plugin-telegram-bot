package bot

import (
	"encoding/json"
	"strings"
	"testing"
	"time"
)

func TestOpsSummaryHidesDetailsAndShowsLastObservation(t *testing.T) {
	var st OpsStatus
	err := json.Unmarshal([]byte(`{
 "alerts":{"firing_count":13,"items":[{"state":"firing","alert_key":"TEST_ONLY","last_seen_at":"2026-12-11T02:14:08+08:00"}]},
 "queue":{"available":false},"queue_depth":0,"deferred_count":9,
 "service_health":{"database":"degraded","TEST_ONLY":"TEST_ONLY"},
 "last_backup_status":"success (uploaded)","last_backup_at":"2026-12-17T17:10:23+08:00",
 "observed_at":"2026-12-18T01:00:00Z",
 "outbox_failed":8,"outbox_pending":0,"outbox_failed_created_24h":1
 }`), &st)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		locale   string
		expected []string
	}{
		{"zh-CN", []string{"活跃告警：13", "邮件队列：未知", "数据库: 异常", "请复核", "更早创建且失败 7", "已上传异地"}},
		{"en", []string{"Active alerts: 13", "Mail queue: unknown", "Database: Degraded", "verify status", "7 older failed", "Uploaded offsite"}},
	} {
		var sb strings.Builder
		writeOpsSummary(&sb, st, msgBundle(tc.locale), time.Date(2026, 12, 18, 1, 1, 0, 0, time.UTC))
		text := sb.String()
		for _, v := range append(tc.expected, "2026-12-10 18:14:08 UTC", "2026-12-17 09:10:23 UTC", "2026-12-18 01:00:00 UTC") {
			if !strings.Contains(text, v) {
				t.Errorf("missing %q in %q", v, text)
			}
		}
		if strings.Contains(text, "TEST_ONLY") {
			t.Fatal("diagnostic leak")
		}
	}
}

func TestOpsSummarySeparatesRecoveriesWithoutExposingDetails(t *testing.T) {
	var st OpsStatus
	if err := json.Unmarshal([]byte(`{
		"alerts":{"firing_count":0,"resolved_count":14,"items":[
			{"state":"resolved","kind":"onboarding_requires_review","alert_key":"onboarding:1","last_seen_at":"2026-12-11T01:00:00Z","resolved_at":"2026-12-18T01:00:00Z"}
		]}
	}`), &st); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ locale, active, resolved string }{
		{"zh-CN", "活跃告警：0", "近 24 小时已恢复：14"},
		{"en", "Active alerts: 0", "Resolved in the last 24h: 14"},
	} {
		var sb strings.Builder
		writeOpsSummary(&sb, st, msgBundle(tc.locale), time.Date(2026, 12, 18, 2, 0, 0, 0, time.UTC))
		text := sb.String()
		if !strings.Contains(text, tc.active+"\n"+tc.resolved) || strings.Contains(text, "onboarding") || strings.Contains(text, "2026-12-11") {
			t.Errorf("unexpected alert summary: %s", text)
		}
	}
}
