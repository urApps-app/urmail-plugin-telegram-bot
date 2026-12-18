package bot

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
)

func unbindSnapshot(boxes []MailboxBinding, target string) []int64 {
	var result []int64
	for _, mb := range boxes {
		if strings.EqualFold(target, "all") || strings.EqualFold(mb.MailboxAddress, target) || strconv.FormatInt(mb.MailboxID, 10) == target {
			result = append(result, mb.ID)
		}
	}
	slices.Sort(result)
	return result
}

func (b *Bot) expireCard(ctx context.Context, token string, cb *TelegramCallbackQuery, msg i18nBundle) error {
	_ = b.telegram.AnswerCallbackQuery(ctx, token, cb.ID, msg.ConfirmExpired)
	if cb.Message.MessageID <= 0 {
		return nil
	}
	return b.replyOrEdit(ctx, token, cb.Message.Chat.ID, cb.Message.MessageID, msg.ConfirmExpired, nil)
}

func (b *Bot) staleMessage(ctx context.Context, token string, cb *TelegramCallbackQuery, msg i18nBundle) error {
	_ = b.telegram.AnswerCallbackQuery(ctx, token, cb.ID, msg.MailChanged)
	var buttons [][]InlineButton
	if open := b.miniAppButton(msg.BtnOpenMiniApp, ""); open != nil {
		buttons = [][]InlineButton{{*open}}
	}
	return b.replyOrEdit(ctx, token, cb.Message.Chat.ID, cb.Message.MessageID, msg.MailChanged, buttons)
}

func summaryQueryCode(language string) string {
	if isEN(language) {
		return "sqe"
	}
	return "sqz"
}

func summaryWaiting(res SummarizeResult) bool {
	return res.Status == "reserved" || res.Status == "uncertain"
}
func summaryWaitingText(res SummarizeResult, msg i18nBundle) string {
	if res.Status == "reserved" {
		return msg.SummaryPending
	}
	return msg.SummaryUncertain
}

func summaryFailure(err error, msg i18nBundle) string {
	switch {
	case errors.Is(err, ErrScopeNotDelegated):
		return msg.ScopeRebindRequired
	case errors.Is(err, ErrAINotConfigured):
		return msg.AISummaryNotConfigured
	case errors.Is(err, ErrPolicyDenied):
		return msg.AISummaryDisabled
	case errors.Is(err, ErrQuotaExceeded):
		return msg.AISummaryQuotaExceed
	case errors.Is(err, errMailChanged):
		return msg.MailChanged
	default:
		return msg.AISummaryUnavailable
	}
}

func (b *Bot) handleSummarizeMail(ctx context.Context, token string, chatID int64, ref MailRef, msg i18nBundle) error {
	res, err := b.backend.SummarizeMail(ctx, ref)
	if errors.Is(err, ErrNotBound) {
		return b.sendBindRequired(ctx, token, chatID, msg)
	}
	if !ref.ReadOnly && (errors.Is(err, ErrAIConsentRequired) || errors.Is(err, ErrAIDelegationRequired)) {
		mb, e := b.chatMailbox(ctx, chatID, ref.MailboxID)
		if e != nil || mb.ID <= 0 {
			return b.reply(ctx, token, chatID, msg.AISummaryUnavailable)
		}
		id := newConfirmID()
		if !b.savePendingConfirm(ctx, id, pendingConfirmEntry{Kind: "ai", ChatID: chatID, TGUserID: chatID, MailRef: &ref, Locale: ref.Language, LinkIDs: []int64{mb.ID}, ExpiresAt: b.nowFunc().Add(confirmActionTTL)}) {
			return b.reply(ctx, token, chatID, msg.TemporaryFailure)
		}
		return b.replyWithButtons(ctx, token, chatID, mb.MailboxAddress+"\n"+msg.AISummaryConsentPrompt, [][]InlineButton{{{Text: msg.BtnConfirmAIConsent, CallbackData: "cf:y:" + id}, {Text: msg.BtnCancelBind, CallbackData: "cf:n:" + id}}})
	}
	if summaryWaiting(res) || (ref.ReadOnly && !errors.Is(err, errMailChanged) && err != nil && !errors.Is(err, ErrPolicyDenied) && !errors.Is(err, ErrScopeNotDelegated)) {
		cb := b.buildMailCallback(summaryQueryCode(ref.Language), ref.MailboxID, ref.Folder, ref.UID, ref.UIDValidity)
		return b.replyWithButtons(ctx, token, chatID, summaryWaitingText(res, msg), [][]InlineButton{{{Text: msg.CheckStatus, CallbackData: cb}}})
	}
	if err != nil || strings.TrimSpace(res.Summary) == "" {
		return b.reply(ctx, token, chatID, summaryFailure(err, msg))
	}
	return b.replyHTML(ctx, token, chatID, fmt.Sprintf("<b>%s</b>\n<blockquote>%s</blockquote>", msg.LabelAISummary, escHTML(truncateRunes(strings.TrimSpace(res.Summary), 3500))))
}

func (b *Bot) confirmSummary(ctx context.Context, token string, cb *TelegramCallbackQuery, entry pendingConfirmEntry, msg i18nBundle) error {
	granter, ok := b.backend.(AISummaryConsentGranter)
	if !ok || entry.MailRef == nil {
		return b.expireCard(ctx, token, cb, msg)
	}
	ref := *entry.MailRef
	mb, err := b.chatMailbox(ctx, entry.ChatID, ref.MailboxID)
	if err != nil || !slices.Equal(entry.LinkIDs, []int64{mb.ID}) || !b.chatPolicy(ctx, mb).AllowsSummary() {
		return b.expireCard(ctx, token, cb, msg)
	}
	if err = granter.GrantAISummaryConsent(ctx, entry.ChatID, ref.MailboxID); err != nil {
		_ = b.telegram.AnswerCallbackQuery(ctx, token, cb.ID, msg.AISummaryUnavailable)
		return b.replyOrEdit(ctx, token, entry.ChatID, cb.Message.MessageID, summaryFailure(err, msg), nil)
	}
	_ = b.telegram.AnswerCallbackQuery(ctx, token, cb.ID, msg.AISummaryConsentGranted)
	_ = b.replyOrEdit(ctx, token, entry.ChatID, cb.Message.MessageID, msg.AISummaryConsentGranted, nil)
	return b.handleSummarizeMail(ctx, token, entry.ChatID, ref, msg)
}
