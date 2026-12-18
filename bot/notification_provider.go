package bot

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
)

// NotificationDelivery carries one already authorized core notification.
type NotificationDelivery struct {
	Notification struct {
		TypeID string          `json:"type_id"`
		Params json.RawMessage `json:"params"`
		Link   string          `json:"link,omitempty"`
	} `json:"notification"`
	BindingID       int64  `json:"binding_id"`
	ExternalSubject string `json:"external_subject"`
}

func (p *WASMPlugin) DeliverNotification(ctx context.Context, mailboxID int64, requestID string, delivery NotificationDelivery) error {
	chatID, err := strconv.ParseInt(delivery.ExternalSubject, 10, 64)
	if err != nil || chatID == 0 || mailboxID <= 0 || delivery.BindingID <= 0 || requestID == "" || len(requestID) > 100 {
		return errors.New("invalid notification binding or request")
	}
	if err := p.EnsureConfigured(ctx); err != nil {
		return err
	}
	token := p.bot.currentBotToken()
	if token == "" {
		return errors.New("Telegram Bot is unavailable")
	}
	dc, err := p.backend.GetDispatchContext(ctx, "", "1", "", mailboxID)
	if err != nil {
		return err
	}
	if !dc.Tenant.Enabled {
		return nil
	}
	var binding *MailboxBinding
	for _, candidate := range dc.MailboxBindings {
		if candidate.MailboxID == mailboxID && candidate.TelegramChatID == chatID && candidate.ID == delivery.BindingID {
			binding = &candidate
			break
		}
	}
	if binding == nil {
		return nil
	}
	dc.MailboxBindings = []MailboxBinding{*binding}
	key := fmt.Sprintf("notification:sent:%d:%s", delivery.BindingID, requestID)
	if _, found, err := p.platform.KVGet(ctx, key); err != nil || found {
		return err
	}

	if delivery.Notification.TypeID == "mail.received" {
		var data MessageReceivedData
		if err := json.Unmarshal(delivery.Notification.Params, &data); err != nil || data.UID <= 0 || data.UIDValidity <= 0 {
			return errors.New("invalid mail notification")
		}
		data.MailboxID = mailboxID
		raw, err := json.Marshal(data)
		if err != nil {
			return err
		}
		if err := p.bot.handleMessageReceived(ctx, token, EventEnvelope{ID: requestID, Type: EventMessageReceived, Data: raw}, dc); err != nil {
			return err
		}
	} else {
		allowed, err := p.forwardsWorkspaceNotification(ctx, mailboxID, delivery.Notification.TypeID)
		if err != nil {
			return err
		}
		if !allowed {
			return nil
		}
		text := workspaceNotificationText(delivery.Notification.TypeID, binding.Locale)
		req := SendMessageRequest{ChatID: chatID, Text: text, DisableLink: true}
		if deepURL := workspaceNotificationURL(p.backend.GetSiteBaseURL(ctx), delivery.Notification.Link); deepURL != "" {
			req.Buttons = [][]InlineButton{{{Text: workspaceOpenButtonLabel(binding.Locale), URL: deepURL}}}
		}
		if err := p.tg.SendMessage(ctx, token, req); err != nil {
			return err
		}
	}
	return p.platform.KVPut(ctx, key, []byte("1"), 7*24*60*60)
}

func workspaceNotificationText(typeID, locale string) string {
	zh := strings.HasPrefix(NormalizeLocale(locale), "zh")
	switch typeID {
	case "calendar.invitation":
		if zh {
			return "urMail 收到新的日历邀请"
		}
		return "New calendar invitation in urMail"
	case "task.assigned":
		if zh {
			return "urMail 有新任务指派给你"
		}
		return "A new task was assigned to you in urMail"
	case "task.due":
		if zh {
			return "urMail 有任务到期"
		}
		return "A task is due in urMail"
	case "note.comment":
		if zh {
			return "urMail 笔记有新评论"
		}
		return "New note comment in urMail"
	case "sync.notify_failed":
		if zh {
			return "urMail 日历同步通知发送失败，请前往工作台检查同步状态"
		}
		return "urMail calendar sync notification failed; check sync status in Workspace"
	case "sync.notify_uncertain":
		if zh {
			return "urMail 日历同步通知状态待确认，请前往工作台检查同步状态"
		}
		return "urMail calendar sync notification status is uncertain; check sync status in Workspace"
	case "sync.scheduling_locked":
		if zh {
			return "urMail 日历外部调度已被暂停保护，请前往工作台检查同步设置"
		}
		return "urMail external calendar scheduling is paused for protection; check sync settings in Workspace"
	case "sync.scheduling_unverified":
		if zh {
			return "urMail 外部日历调度权限未验证，请前往工作台检查来源配置"
		}
		return "urMail external calendar scheduling is unverified; check source settings in Workspace"
	default:
		if zh {
			return "urMail 有新通知"
		}
		return "New notification in urMail"
	}
}

func workspaceOpenButtonLabel(locale string) string {
	if strings.HasPrefix(NormalizeLocale(locale), "zh") {
		return "在工作台中打开"
	}
	return "Open in Workspace"
}

func workspaceNotificationURL(siteBaseURL, link string) string {
	base := strings.TrimRight(strings.TrimSpace(siteBaseURL), "/")
	if !strings.HasPrefix(base, "https://") && !strings.HasPrefix(base, "http://") {
		return ""
	}
	rel := strings.TrimSpace(link)
	if rel != "/workspace" && !strings.HasPrefix(rel, "/workspace/") && !strings.HasPrefix(rel, "/workspace?") {
		return ""
	}
	if strings.Contains(rel, "//") || strings.Contains(rel, "..") || strings.ContainsAny(rel, " \t\r\n") {
		return ""
	}
	return base + rel
}

// forwardsWorkspaceNotification applies the plugin's own per-mailbox switches.
// The core delivers every workspace notification to the bound channel and
// leaves the decision to the plugin. Mail is filtered separately in
// handleMessageReceived. Security alerts are not forwarded here: the plugin
// already sends them from its own login-anomaly event subscription, gated by
// notify_login_alerts, and forwarding them again would duplicate the message.
func (p *WASMPlugin) forwardsWorkspaceNotification(ctx context.Context, mailboxID int64, typeID string) (bool, error) {
	prefs, err := p.backend.GetTelegramMailboxPrefs(ctx, mailboxID)
	if err != nil {
		return false, err
	}
	switch typeID {
	case "calendar.invitation":
		return prefs.NotifyCalendarInvitation, nil
	case "task.assigned":
		return prefs.NotifyTaskAssigned, nil
	case "task.due":
		return prefs.NotifyTaskDue, nil
	case "note.comment":
		return prefs.NotifyNoteComment, nil
	case "sync.notify_failed", "sync.notify_uncertain", "sync.scheduling_locked", "sync.scheduling_unverified":
		return prefs.NotifySyncAlerts, nil
	default:
		return false, err
	}
}
