package bot

import (
	"fmt"
	"sort"
	"strings"
	"time"
)

func opsDate(t time.Time) string { return t.UTC().Format("2006-01-02 15:04:05") }

func writeOpsSummary(sb *strings.Builder, st OpsStatus, msg i18nBundle, now time.Time) {
	// Telegram messages do not supply a viewer time zone.
	zh := msg.OpsStatusHeader == bundleZH.OpsStatusHeader
	tr := func(cn, en string) string {
		if zh {
			return cn
		}
		return en
	}
	labels := map[string]string{
		"database": tr("数据库", "Database"), "gateway": tr("网关服务", "Gateway"), "plugin_host": tr("插件宿主", "Plugin host"), "agent": tr("系统代理", "Agent"),
		"outbox": tr("异步事件队列", "Event outbox"), "postfix": "Postfix", "dovecot": "Dovecot", "caddy": "Caddy", "rspamd": "Rspamd", "opendkim": "OpenDKIM", "nsd": "NSD",
		"degraded": tr("异常", "Degraded"), "ok": tr("正常", "OK"), "healthy": tr("健康", "Healthy"), "none": tr("暂无记录", "No records"),
		"success": tr("成功", "Successful"), "failed": tr("失败", "Failed"), "running": tr("进行中", "In progress"), "skipped": tr("已跳过", "Skipped"), "uploaded": tr("已上传异地", "Uploaded offsite"),
	}
	label := func(key string) string {
		if v := labels[key]; v != "" {
			return v
		}
		return msg.UnknownValue
	}
	sb.WriteString(msg.OpsStatusHeader)
	if st.Queue != nil && st.Queue.Available || st.Queue == nil && st.QueueDepth > 0 && st.Sources == nil {
		sb.WriteString("\n" + fmt.Sprintf(msg.OpsQueueDepth, st.QueueDepth, st.DeferredCount))
		if st.Queue != nil && st.Queue.Truncated {
			sb.WriteString(tr("（部分）", " (partial)"))
		}
	} else {
		sb.WriteString("\n" + tr("邮件队列：未知", "Mail queue: unknown"))
	}
	if st.Alerts == nil {
		sb.WriteString("\n" + tr("告警状态未知", "Alert status unknown"))
	} else {
		sb.WriteString(fmt.Sprintf(tr("\n活跃告警：%d", "\nActive alerts: %d"), st.Alerts.FiringCount))
		var latest time.Time
		for _, item := range st.Alerts.Items {
			if item.State == "firing" && item.LastSeenAt.After(latest) {
				latest = item.LastSeenAt
			}
		}
		if !latest.IsZero() {
			sb.WriteString(tr("，最近观测 ", " · Last observed ") + opsDate(latest) + " UTC")
			if now.Sub(latest) >= 24*time.Hour {
				sb.WriteString(tr("（请复核）", " (verify status)"))
			}
		}
		// Older hosts omit this total. The shared preview can be truncated.
		if count := st.Alerts.ResolvedCount; count != nil && *count > 0 {
			sb.WriteString(fmt.Sprintf(tr("\n近 24 小时已恢复：%d", "\nResolved in the last 24h: %d"), *count))
		}
	}
	state, offsite, ok := strings.Cut(st.LastBackupStatus, " (")
	backup := label(state)
	if ok {
		backup += " (" + label(strings.TrimSuffix(offsite, ")")) + ")"
	}
	sb.WriteString("\n" + fmt.Sprintf(msg.OpsLastBackup, backup))
	if !st.LastBackupAt.IsZero() {
		sb.WriteString(" (" + opsDate(st.LastBackupAt) + " UTC)")
	}
	if len(st.ServiceHealth) > 0 {
		sb.WriteString("\n" + msg.OpsServices)
		var names []string
		for key := range st.ServiceHealth {
			names = append(names, key)
		}
		sort.Strings(names)
		for _, svc := range names {
			sb.WriteString("\n• " + label(svc) + ": " + label(st.ServiceHealth[svc]))
		}
	}
	if st.OutboxRecent != nil {
		sb.WriteString(fmt.Sprintf(tr("\n异步事件：待处理 %d，近 24 小时创建且失败 %d，更早创建且失败 %d", "\nEvents: %d pending, %d failed created in 24h, %d older failed"), st.OutboxPending, *st.OutboxRecent, st.OutboxFailed-*st.OutboxRecent))
	}
	if !st.ObservedAt.IsZero() {
		now = st.ObservedAt
	}
	sb.WriteString("\n\n<i>" + fmt.Sprintf(msg.OpsUpdatedAt, opsDate(now)) + "</i>")
}
