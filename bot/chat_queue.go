package bot

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"time"
)

// A confirmation is consumed before any side effect. All WASM instances
// compete on the same create-only key, including concurrent cancellation.
func (b *Bot) claimConfirmation(ctx context.Context, id string) (bool, error) {
	if h, ok := b.backend.(interface {
		ClaimConfirmation(context.Context, string) (bool, error)
	}); ok {
		claimed, err := h.ClaimConfirmation(ctx, id)
		if err != nil || !claimed {
			return false, err
		}
		b.deletePendingConfirm(ctx, id)
		return true, nil
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if _, ok := b.pendingConfirms[id]; !ok {
		return false, nil
	}
	delete(b.pendingConfirms, id)
	return true, nil
}

func (b *HostAPIBackend) ClaimConfirmation(ctx context.Context, id string) (bool, error) {
	return b.platform.KVClaim(ctx, "pending:claimed:"+id, 600)
}

func (b *Bot) chatMailbox(ctx context.Context, chatID, mailboxID int64) (MailboxBinding, error) {
	boxes, e := b.backend.ListMailboxes(ctx, chatID)
	if e != nil {
		return MailboxBinding{}, e
	}
	for _, mb := range boxes {
		if mb.MailboxID == mailboxID {
			return mb, nil
		}
	}
	return MailboxBinding{}, ErrNotBound
}

// SendMail uses the same durable queue as the Mini App. A receipt is bound
// to the original link even if the user changes their default mailbox.
func (b *HostAPIBackend) SendMail(ctx context.Context, req SendMailRequest) (SendMailResult, error) {
	var row SendMailResult
	if req.TelegramChatID <= 0 {
		return row, ErrNotBound
	}
	boxes, err := b.ListMailboxes(ctx, req.TelegramChatID)
	if err != nil {
		return row, err
	}
	var mb MailboxBinding
	if req.MailboxID == 0 && len(boxes) > 0 {
		mb = activeMailboxForStatus(ChatStatus{Mailboxes: boxes})
	} else {
		for _, x := range boxes {
			if x.MailboxID == req.MailboxID {
				mb = x
				break
			}
		}
	}
	if mb.ID <= 0 || mb.ID != req.LinkID {
		return row, ErrNotBound
	}
	if mb.ContentPolicy != "" && !mb.ContentPolicy.AllowsSend() {
		return row, ErrPolicyDenied
	}
	if !HasDelegatedScope(mb.DelegatedScopes, ScopeMailSend) {
		return row, ErrScopeNotDelegated
	}
	if len(req.Key) < 16 || len(req.Key) > 128 {
		return row, errChangedSubmission
	}
	action := req.Action
	if action == "" {
		action = "submit"
	}
	payload := map[string]any{"action": action, "key": req.Key, "link_id": mb.ID}
	switch action {
	case "submit":
		payload["to"], payload["subject"], payload["body"] = req.To, req.Subject, req.Body
		if req.InReplyToMsgID != "" {
			payload["in_reply_to"] = req.InReplyToMsgID
		}
	case "query", "cancel":
	default:
		return row, errChangedSubmission
	}
	raw, _, err := b.QueueMail(ctx, mb.MailboxID, payload)
	if err != nil {
		return row, err
	}
	if json.Unmarshal(raw, &row) != nil || row.Key != req.Key || row.Status == "" {
		return SendMailResult{}, errors.New("invalid queue receipt")
	}
	return row, nil
}

func (b *Bot) submitChatMail(ctx context.Context, token string, cb *TelegramCallbackQuery, req SendMailRequest, msg i18nBundle) error {
	if req.Key == "" {
		return b.replyAcknowledged(ctx, token, cb, msg.ConfirmExpired)
	}
	if kv, ok := b.backend.(pendingStateKV); ok {
		// Retain only the scope and idempotency key, never the body or addresses.
		receipt, _ := json.Marshal(SendMailRequest{Key: req.Key, TelegramChatID: req.TelegramChatID, MailboxID: req.MailboxID, LinkID: req.LinkID})
		if kv.PutPendingState(ctx, "queue:"+req.Key, receipt, 7*24*3600) != nil {
			return b.replyAcknowledged(ctx, token, cb, msg.TemporaryFailure)
		}
	}
	_ = b.telegram.AnswerCallbackQuery(ctx, token, cb.ID, "")
	row, err := b.backend.SendMail(ctx, req)
	if err != nil {
		var failure queueFailure
		if errors.As(err, &failure) {
			return b.replyOrEdit(ctx, token, req.TelegramChatID, cb.Message.MessageID, msg.SendRejected, nil)
		}
		if errors.Is(err, ErrNotBound) || errors.Is(err, ErrScopeNotDelegated) || errors.Is(err, ErrPolicyDenied) {
			return b.replyOrEdit(ctx, token, req.TelegramChatID, cb.Message.MessageID, msg.SendDisabled, nil)
		}
		// A timeout can happen after the server saved or queued the draft.
		// An absent query result is not proof of non-delivery.
		req.Action = "query"
		row, err = b.backend.SendMail(ctx, req)
		if err != nil {
			row = SendMailResult{}
		}
	}
	return b.showChatReceipt(ctx, token, cb, req, row, msg)
}

func (b *Bot) handleChatQueue(ctx context.Context, token string, cb *TelegramCallbackQuery, parts []string, msg i18nBundle) error {
	kv, ok := b.backend.(pendingStateKV)
	if !ok || len(parts) != 3 || (parts[1] != "q" && parts[1] != "c") {
		return b.telegram.AnswerCallbackQuery(ctx, token, cb.ID, msg.InvalidAction)
	}
	raw, found, err := kv.GetPendingState(ctx, "queue:"+parts[2])
	if err != nil {
		return b.telegram.AnswerCallbackQuery(ctx, token, cb.ID, msg.TemporaryFailure)
	}
	var req SendMailRequest
	if !found {
		return b.expireCard(ctx, token, cb, msg)
	}
	if json.Unmarshal(raw, &req) != nil || req.TelegramChatID != cb.Message.Chat.ID || req.Key != parts[2] {
		return b.telegram.AnswerCallbackQuery(ctx, token, cb.ID, msg.ConfirmExpired)
	}
	req.Action = "query"
	if parts[1] == "c" {
		req.Action = "cancel"
	}
	row, err := b.backend.SendMail(ctx, req)
	if errors.Is(err, ErrNotBound) || errors.Is(err, ErrScopeNotDelegated) || errors.Is(err, ErrPolicyDenied) {
		return b.expireCard(ctx, token, cb, msg)
	}
	if err != nil && req.Action == "cancel" {
		req.Action = "query"
		row, err = b.backend.SendMail(ctx, req)
	}
	if err != nil {
		return b.telegram.AnswerCallbackQuery(ctx, token, cb.ID, msg.SendUnknown)
	}
	_ = b.telegram.AnswerCallbackQuery(ctx, token, cb.ID, "")
	return b.showChatReceipt(ctx, token, cb, req, row, msg)
}

func (b *Bot) showChatReceipt(ctx context.Context, token string, cb *TelegramCallbackQuery, req SendMailRequest, row SendMailResult, msg i18nBundle) error {
	text := msg.SendUnknown
	var controls []InlineButton
	refresh := true
	switch row.Status {
	case "pending":
		text = msg.SendProcessing
		at, e1 := time.Parse(time.RFC3339Nano, row.SendAt)
		now, e2 := time.Parse(time.RFC3339Nano, row.ServerTime)
		if e1 == nil && e2 == nil && now.Before(at) {
			text = msg.SendPending
			controls = append(controls, InlineButton{Text: msg.UndoSend, CallbackData: "q:c:" + req.Key})
		}
	case "preparing", "submitting":
		text = msg.SendProcessing
	case "uncertain":
		text = msg.SendUnknown
	case "held":
		text = msg.SendReview
	case "sent":
		text = msg.SendDone
		refresh = false
	case "failed", "cancelled":
		text = msg.SendStopped
		refresh = false
		if row.Status == "cancelled" {
			text = msg.SendUndone
		}
		if row.DraftUID > 0 && row.DraftValidity > 0 && strings.TrimSpace(row.DraftFolder) != "" {
			if btn := b.miniAppButton(msg.DraftOpen, mailDeepLink(req.MailboxID, row.DraftFolder, int64(row.DraftUID), int64(row.DraftValidity))); btn != nil {
				controls = append(controls, *btn)
			}
		}
	}
	if refresh {
		controls = append(controls, InlineButton{Text: msg.CheckStatus, CallbackData: "q:q:" + req.Key})
	}
	var buttons [][]InlineButton
	if len(controls) > 0 {
		buttons = append(buttons, controls)
	}
	// A slow status refresh can finish after an undo. Publish the terminal
	// receipt before editing and recheck after every non-terminal edit.
	kv, stored := b.backend.(pendingStateKV)
	key := "queue-final:" + req.Key
	if stored && !refresh {
		row.MessageID = ""
		data, _ := json.Marshal(row)
		_ = kv.PutPendingState(ctx, key, data, 7*24*3600)
	}
	if err := b.replyOrEdit(ctx, token, req.TelegramChatID, cb.Message.MessageID, text, buttons); err != nil {
		return err
	}
	if stored && refresh {
		raw, found, err := kv.GetPendingState(ctx, key)
		var latest SendMailResult
		if err == nil && found && json.Unmarshal(raw, &latest) == nil && latest.Key == req.Key {
			switch latest.Status {
			case "sent", "failed", "cancelled":
				return b.showChatReceipt(ctx, token, cb, req, latest, msg)
			}
		}
	}
	return nil
}
