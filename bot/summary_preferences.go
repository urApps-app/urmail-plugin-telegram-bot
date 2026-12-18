package bot

import (
	"context"
	"errors"
)

const (
	summaryInherit = "inherit"
	summaryOn      = "on"
	summaryOff     = "off"
	summaryUnknown = "unknown"
	summaryMixed   = "mixed"
)

var (
	errInvalidPreferences = errors.New("invalid notification preferences")
	errPreferenceConflict = errors.New("notification preferences changed")
)

// Missing data in a saved legacy object cannot establish consent. Only an
// absent object or an explicit inheritance flag delegates to the other side.
func (p TelegramMailboxPrefs) summaryMode() string {
	if !p.Saved || p.InheritSummary {
		return summaryInherit
	}
	if p.IncludeAISummary {
		return summaryOn
	}
	return summaryOff
}

func (b MailboxBinding) summaryMode() string {
	if b.AutoSummaryOnMatch {
		return summaryOn
	}
	if b.summaryExplicit {
		return summaryOff
	}
	return summaryInherit
}

func autoSummaryEnabled(workspace, link string) bool {
	return (workspace == summaryOn && (link == summaryOn || link == summaryInherit)) ||
		(workspace == summaryInherit && link == summaryOn)
}

func requestedSummaryMode(patch map[string]any, legacy string) (string, error) {
	if mode, exists := patch["summary_mode"]; exists {
		switch mode {
		case summaryOn, summaryOff, summaryInherit:
			return mode.(string), nil
		default:
			return "", errInvalidPreferences
		}
	}
	if v, exists := patch[legacy]; exists {
		switch v {
		case true:
			return summaryOn, nil
		case false:
			return summaryOff, nil
		default:
			return "", errInvalidPreferences
		}
	}
	return "", nil
}

type workspacePreferences struct {
	TelegramMailboxPrefs
	SummaryMode  string `json:"summary_mode"`
	BindingState string `json:"summary_binding_state"`
	Revision     string `json:"prefs_revision"`
}

func (p *WASMPlugin) workspacePreferences(ctx context.Context, mailboxID int64, prefs TelegramMailboxPrefs) workspacePreferences {
	result := workspacePreferences{TelegramMailboxPrefs: prefs, SummaryMode: prefs.summaryMode(), BindingState: summaryUnknown, Revision: prefs.revision}
	dispatch, err := p.backend.GetDispatchContext(ctx, "", "", "", mailboxID)
	if err != nil {
		return result
	}
	for i, mb := range dispatch.MailboxBindings {
		mode := mb.summaryMode()
		if i > 0 && mode != result.BindingState {
			result.BindingState = summaryMixed
			break
		}
		result.BindingState = mode
	}
	return result
}

func (b *Bot) notificationPrefsForMessage(ctx context.Context, tenant TenantConfig, binding MailboxBinding, data MessageReceivedData, folder string) (TelegramMailboxPrefs, error) {
	if !tenant.Enabled || !HasDelegatedScope(binding.DelegatedScopes, ScopeMailRead) {
		return TelegramMailboxPrefs{}, nil
	}
	filter := tenant.DefaultFilters
	if len(binding.Filters.Senders) > 0 || len(binding.Filters.Folders) > 0 || len(binding.Filters.RuleIDs) > 0 {
		filter = binding.Filters
	}
	if !filter.Matches(data.From, folder, data.RuleIDs) {
		return TelegramMailboxPrefs{}, nil
	}
	return b.mailboxNotificationPrefs(ctx, binding)
}

func (b *Bot) recheckSummaryNotice(ctx context.Context, ev EventEnvelope, original MailboxBinding, data MessageReceivedData, folder string) (MailboxBinding, ContentPolicy, TelegramMailboxPrefs, error) {
	dc, err := b.backend.GetDispatchContext(ctx, ev.Type, string(ev.TenantID), string(ev.UserID), original.MailboxID)
	if err != nil {
		return MailboxBinding{}, PolicyNotifyOnly, TelegramMailboxPrefs{}, err
	}
	for _, live := range dc.MailboxBindings {
		if live.ID <= 0 || live.ID != original.ID || live.MailboxID != original.MailboxID || live.TenantID != original.TenantID ||
			live.TelegramChatID != original.TelegramChatID || live.TelegramUserID != original.TelegramUserID {
			continue
		}
		prefs, err := b.notificationPrefsForMessage(ctx, dc.Tenant, live, data, folder)
		return live, EffectiveBindingPolicy(live.ContentPolicy, dc.Tenant.ContentPolicy), prefs, err
	}
	return MailboxBinding{}, PolicyNotifyOnly, TelegramMailboxPrefs{}, nil
}
