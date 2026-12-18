package bot

import (
	"context"
	"errors"
	"fmt"
	"math"
	"net/url"
	"sort"
	"strings"
	"unicode/utf16"
)

var errMailChanged = errors.New("mail target changed")

func validMailRef(ref MailRef) bool {
	return ref.MailboxID > 0 && ref.UID > 0 && ref.UID <= math.MaxUint32 && ref.UIDValidity > 0 && ref.UIDValidity <= math.MaxUint32 && ref.Folder != ""
}

func mailDeepLink(mb int64, folder string, uid, validity int64) string {
	q := fmt.Sprintf("mb=%d&folder=%s", mb, url.QueryEscape(folder))
	if uid > 0 && validity > 0 {
		q += fmt.Sprintf("&uid=%d&uid_validity=%d", uid, validity)
	}
	return q
}

func (b *Bot) replyAcknowledged(ctx context.Context, token string, cb *TelegramCallbackQuery, text string) error {
	_ = b.telegram.AnswerCallbackQuery(ctx, token, cb.ID, "")
	return b.reply(ctx, token, cb.Message.Chat.ID, text)
}

// Telegram reports entity offsets in UTF-16 code units. Only restore the
// formatting emitted by our notification renderer; never interpret mail HTML.
type TelegramEntity struct {
	Type   string `json:"type"`
	Offset int    `json:"offset"`
	Length int    `json:"length"`
}

func cardHTML(text string, entities []TelegramEntity) string {
	if len(entities) == 0 {
		return escHTML(text)
	}
	chars := utf16.Encode([]rune(text))
	entities = append([]TelegramEntity(nil), entities...)
	sort.SliceStable(entities, func(i, j int) bool { return entities[i].Offset < entities[j].Offset })
	offset := 0
	var out strings.Builder
	for _, e := range entities {
		tag := map[string]string{"bold": "b", "code": "code", "italic": "i", "blockquote": "blockquote"}[e.Type]
		if tag == "" || e.Offset < offset || e.Offset >= len(chars) || e.Length <= 0 || e.Length > len(chars)-e.Offset {
			continue
		}
		out.WriteString(escHTML(string(utf16.Decode(chars[offset:e.Offset]))))
		fmt.Fprintf(&out, "<%s>%s</%s>", tag, escHTML(string(utf16.Decode(chars[e.Offset:e.Offset+e.Length]))), tag)
		offset = e.Offset + e.Length
	}
	out.WriteString(escHTML(string(utf16.Decode(chars[offset:]))))
	return out.String()
}

func (b *Bot) cardButtons(base string, ref MailRef, mb MailboxBinding, policy ContentPolicy, done map[string]bool, msg i18nBundle) [][]InlineButton {
	if done["a"] || done["j"] || !validMailRef(ref) {
		if open := b.miniAppButtonWithBase(base, msg.BtnOpenMiniApp, fmt.Sprintf("mb=%d", ref.MailboxID)); open != nil {
			return [][]InlineButton{{*open}}
		}
		return nil
	}
	action := func(label, prefix string) InlineButton {
		return InlineButton{Text: label, CallbackData: b.buildMailCallback(prefix, ref.MailboxID, ref.Folder, ref.UID, ref.UIDValidity)}
	}
	var rows [][]InlineButton
	var triage, view []InlineButton
	if HasDelegatedScope(mb.DelegatedScopes, ScopeMailWrite) {
		if !done["r"] {
			triage = append(triage, action(msg.BtnMarkRead, "ac:r"))
		}
		if !done["s"] {
			triage = append(triage, action(msg.BtnStar, "ac:s"))
		}
		triage = append(triage, action(msg.BtnArchive, "ac:a"), action(msg.BtnSpam, "ac:j"))
	} else {
		triage = append(triage, InlineButton{Text: msg.MissingWrite, CallbackData: "grant:write"})
	}
	rows = append(rows, triage)
	if HasDelegatedScope(mb.DelegatedScopes, ScopeMailRead) {
		if policy.AllowsSummary() {
			if ref.ReadOnly {
				view = append(view, action(msg.CheckStatus, summaryQueryCode(ref.Language)))
			} else {
				view = append(view, action(msg.BtnAISummary, "sum"))
			}
		}
		if open := b.miniAppButtonWithBase(base, msg.BtnOpenMsgMiniApp, mailDeepLink(ref.MailboxID, ref.Folder, ref.UID, ref.UIDValidity)); open != nil {
			view = append(view, *open)
		}
		if policy.AllowsSend() && HasDelegatedScope(mb.DelegatedScopes, ScopeMailSend) {
			view = append(view, action(msg.BtnReply, "rp"))
		}
	}
	if len(view) > 0 {
		rows = append(rows, view)
	}
	return rows
}

func (b *Bot) chatPolicy(ctx context.Context, mb MailboxBinding) ContentPolicy {
	if source, ok := b.backend.(interface {
		GetSelfContentPolicy(context.Context) ContentPolicy
	}); ok {
		return EffectiveBindingPolicy(mb.ContentPolicy, source.GetSelfContentPolicy(ctx))
	}
	return mb.ContentPolicy.Effective()
}

// Commit one independent marker per completed action so simultaneous edits
// cannot overwrite one another. Re-read after editing to repair late replies.
func (b *Bot) refreshCard(ctx context.Context, token string, cb *TelegramCallbackQuery, ref MailRef, action string, msg i18nBundle) error {
	m := cb.Message
	mb, err := b.chatMailbox(ctx, m.Chat.ID, ref.MailboxID)
	if err != nil {
		return b.reply(ctx, token, m.Chat.ID, msg.RefreshFailed)
	}
	policy := b.chatPolicy(ctx, mb)
	kv, stored := b.backend.(pendingStateKV)
	key := fmt.Sprintf("card:%d:%d:%d:%d:%d:%d:", m.Chat.ID, m.MessageID, mb.ID, ref.MailboxID, ref.UID, ref.UIDValidity)
	if stored && action != "" {
		if err = kv.PutPendingState(ctx, key+action, []byte("1"), 30*24*3600); err != nil {
			return b.reply(ctx, token, m.Chat.ID, msg.RefreshFailed)
		}
	}
	read := func() (string, error) {
		var state string
		for _, k := range []string{"r", "s", "a", "j"} {
			if !stored {
				continue
			}
			_, ok, e := kv.GetPendingState(ctx, key+k)
			if e != nil {
				return "", e
			}
			if ok {
				state += k
			}
		}
		return state, nil
	}
	state, err := read()
	if err != nil {
		return b.reply(ctx, token, m.Chat.ID, msg.RefreshFailed)
	}
	for pass := 0; pass < 4; pass++ {
		body, _, done := splitActionBadgeFooter(m.Text)
		if stored {
			// The renderer adds an italic footer. A sender can include the
			// same words in a subject or summary even for the current action.
			if len(done) > 0 {
				offset := len(utf16.Encode([]rune(body))) + 2
				length := len(utf16.Encode([]rune(m.Text))) - offset
				formatted := false
				for _, e := range m.Entities {
					if e.Type == "italic" && e.Offset == offset && e.Length == length {
						formatted = true
						break
					}
				}
				if !formatted {
					body = m.Text
				}
			}
			// Text from a sender (including a matching footer) is never a receipt.
			for k := range done {
				if !strings.Contains(state, k) {
					body = m.Text
					break
				}
			}
			done = map[string]bool{}
		}
		if action != "" {
			done[action] = true
		}
		for _, k := range state {
			done[string(k)] = true
		}
		var badges []string
		for _, k := range []string{"r", "s", "a", "j"} {
			if done[k] {
				badges = append(badges, actionBadgeFor(k, msg))
			}
		}
		text := cardHTML(body, m.Entities)
		if len(badges) > 0 {
			text += "\n\n<i>" + escHTML(strings.Join(badges, " · ")) + "</i>"
		}
		buttons := b.cardButtons("", ref, mb, policy, done, msg)
		err = b.telegram.EditMessageText(ctx, token, EditMessageRequest{ChatID: m.Chat.ID, MessageID: m.MessageID, Text: text, ParseMode: parseModeHTML, Buttons: buttons, DisableLink: true})
		if err != nil && !strings.Contains(strings.ToLower(err.Error()), "message is not modified") {
			if action == "" {
				return b.reply(ctx, token, m.Chat.ID, msg.TemporaryFailure)
			}
			return b.reply(ctx, token, m.Chat.ID, msg.RefreshFailed)
		}
		next, e := read()
		if e != nil {
			return b.reply(ctx, token, m.Chat.ID, msg.RefreshFailed)
		}
		if state == next {
			return nil
		}
		state = next
	}
	return b.reply(ctx, token, m.Chat.ID, msg.RefreshFailed)
}
