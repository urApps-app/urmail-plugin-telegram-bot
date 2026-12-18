import { ChangeEvent, useEffect, useMemo, useRef, useState } from "react";
import { useTranslation } from "react-i18next";
import {
  ChevronDown,
  ChevronUp,
  Paperclip,
  Send,
  Trash2,
  X,
} from "lucide-react";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { Switch } from "@/components/ui/switch";
import {
  confirmTelegramAction,
  getTelegramWebApp,
  hapticError,
  hapticSelection,
  hapticSuccess,
} from "./telegram-sdk";
import {
  listTgContacts,
  hasScope,
  DraftRef,
  TgOutgoing,
  getTgDraft,
  enqueueTgMail,
  ChangedSubmissionError,
  queueFailureKey,
  QueuedMail,
  TgContactItem,
  TgMailboxBinding,
  TgContentPolicy,
  TgSendAttachment,
  tgEffectiveBindingPolicy,
  tgPolicyAllows,
} from "./tg-app-api";
import { ApiRequestError } from "@/lib/api/client";
import { useTgDraft } from "./use-tg-draft";
import { formatFileSize } from "./tg-app-utils";

const MAX_ATTACHMENT_BYTES = 5 * 1024 * 1024;
const MAX_TOTAL_ATTACHMENT_BYTES = 10 * 1024 * 1024;
const MAX_ATTACHMENTS = 10;

export interface ComposeSeed {
  draft?: DraftRef;
  mailboxId?: number;
  to?: string;
  cc?: string;
  bcc?: string;
  subject?: string;
  body?: string;
  quotedText?: string;
  inReplyTo?: string;
  references?: string;
  attachments?: AttachedFile[];
  skipSignature?: boolean;
  nonce: number;
}

export interface PendingTgSend {
  mailboxId: number;
  payload: {
    to: string[];
    cc?: string[];
    bcc?: string[];
    subject: string;
    body: string;
    in_reply_to?: string;
    references?: string;
    attachments?: TgSendAttachment[];
  };
  restoreSeed: Omit<ComposeSeed, "nonce">;
}

export interface TgComposeViewProps {
  bindings: TgMailboxBinding[];
  defaultMailboxId: number;
  /** Tenant-level content policy used when a binding sets none. */
  tenantPolicy?: TgContentPolicy | string;
  signatureByMailbox?: Record<number, string>;
  seed: ComposeSeed;
  active: boolean;
  recent: boolean;
  onClose: () => void;
  onSwitch: (id: number) => void;
  onReload: (seed: Omit<ComposeSeed, "nonce">) => void;
  onBusy: (busy: boolean) => void;
  onQueueSend: (
    pending: PendingTgSend,
    row: QueuedMail,
    recovered: boolean,
  ) => void;
}

export interface AttachedFile extends TgSendAttachment {
  size: number;
}

function readFileAsBase64(file: File): Promise<string> {
  return new Promise((resolve, reject) => {
    const reader = new FileReader();
    reader.onload = () => {
      const res = typeof reader.result === "string" ? reader.result : "";
      const idx = res.indexOf(",");
      resolve(idx >= 0 ? res.slice(idx + 1) : res);
    };
    reader.onerror = () => reject(reader.error ?? new Error("read failed"));
    reader.readAsDataURL(file);
  });
}

export function draftSeed(
  mailboxId: number,
  draft: DraftRef & TgOutgoing,
): Omit<ComposeSeed, "nonce"> {
  return {
    mailboxId,
    draft: {
      uid: draft.uid,
      uid_validity: draft.uid_validity,
      draft_version: draft.draft_version,
      folder: draft.folder,
    },
    to: (draft.to ?? []).join(", "),
    cc: draft.cc?.join(", "),
    bcc: draft.bcc?.join(", "),
    subject: draft.subject,
    body: draft.body,
    inReplyTo: draft.in_reply_to,
    references: draft.references,
    skipSignature: true,
    attachments: draft.attachments?.map((a) => ({
      ...a,
      size: atob(a.content_base64).length,
    })),
  };
}

function recipients(v: string) {
  return v
    .split(/[,\n;]/)
    .map((s) => s.trim())
    .filter(Boolean);
}

export function TgComposeView({
  bindings,
  defaultMailboxId,
  tenantPolicy,
  signatureByMailbox,
  seed,
  active,
  recent,
  onSwitch,
  onClose,
  onReload,
  onBusy,
  onQueueSend,
}: TgComposeViewProps) {
  const { t } = useTranslation();
  const sendingRef = useRef(false);
  const conflict = useRef<{ mailboxId: number; key: string } | null>(null);

  const mailboxId =
    seed.mailboxId || defaultMailboxId || bindings[0]?.mailbox_id || 0;
  const [to, setTo] = useState(seed.to ?? "");
  const [cc, setCc] = useState(seed.cc ?? "");
  const [bcc, setBcc] = useState(seed.bcc ?? "");
  const [showCc, setShowCc] = useState(!!seed.cc);
  const [showBcc, setShowBcc] = useState(!!seed.bcc);
  const [subject, setSubject] = useState(seed.subject ?? "");
  const [body, setBody] = useState(seed.body ?? "");
  const { quotedText = "", inReplyTo = "", references = "" } = seed;
  const [showQuoted, setShowQuoted] = useState(false);
  const [includeSignature, setIncludeSignature] = useState(!seed.skipSignature);
  const [attachments, setAttachments] = useState<AttachedFile[]>(
    seed.attachments ?? [],
  );
  const [readingFiles, setReadingFiles] = useState(false);
  const [requestedReview, setReviewPrompt] = useState(false);
  const [recoveredReceipt, setRecoveredReceipt] = useState(false);
  const reviewPrompt = requestedReview && (recent || recoveredReceipt);
  const [reviewed, setReviewed] = useState(false);
  const [unknown, setUnknown] = useState(false);
  const [closeRequested, setCloseRequested] = useState(false);
  const [loadingDraft, setLoadingDraft] = useState(false);
  const [sending, setSending] = useState(false);
  const [statusMsg, setStatusMsg] = useState<{
    kind: "ok" | "err";
    text: string;
  } | null>(null);

  const signatureText = (signatureByMailbox?.[mailboxId] ?? "").trim();

  // Recent contacts autocomplete
  const [contacts, setContacts] = useState<TgContactItem[]>([]);
  const [toFocused, setToFocused] = useState(false);
  const fileInputRef = useRef<HTMLInputElement | null>(null);

  const binding = bindings.find((b) => b.mailbox_id === mailboxId);
  const linkId = useRef(binding?.id).current;
  const canSend =
    linkId === binding?.id &&
    hasScope(binding, "mail:send") &&
    tgPolicyAllows(
      tgEffectiveBindingPolicy(binding?.content_policy, tenantPolicy),
      "send",
    );
  const content = useMemo(
    () =>
      attachments.map(({ filename, content_type, content_base64 }) => ({
        filename,
        content_type,
        content_base64,
      })),
    [attachments],
  );
  const payload = useMemo<TgOutgoing>(() => {
    const ccList = recipients(cc),
      bccList = recipients(bcc);
    const appendSig =
      includeSignature && signatureText && !body.includes(signatureText);
    const signed = appendSig
      ? [body, "-- \n" + signatureText].filter(Boolean).join("\n\n")
      : body;
    return {
      to: recipients(to),
      cc: ccList.length ? ccList : undefined,
      bcc: bccList.length ? bccList : undefined,
      subject,
      body: [signed, quotedText].filter(Boolean).join("\n\n"),
      in_reply_to: inReplyTo || undefined,
      references: references || undefined,
      attachments: content.length ? content : undefined,
    };
  }, [
    to,
    cc,
    bcc,
    subject,
    body,
    includeSignature,
    signatureText,
    quotedText,
    inReplyTo,
    references,
    content,
  ]);
  const hasInput = !!(
    to ||
    cc ||
    bcc ||
    subject ||
    body ||
    attachments.length ||
    quotedText
  );
  const draft = useTgDraft(
    mailboxId,
    seed.draft,
    payload,
    hasInput,
    canSend && hasScope(binding, "mail:read"),
    sending || readingFiles || unknown || recoveredReceipt,
    linkId,
  );
  const expired = draft.status === "expired";
  const reloadLatest = async () => {
    if (!draft.version.current || loadingDraft) return;
    setLoadingDraft(true);
    try {
      const result = await getTgDraft(
        mailboxId,
        draft.version.current,
        true,
        linkId,
      );
      onReload(draftSeed(mailboxId, result));
    } catch (error) {
      if (error instanceof ApiRequestError && error.status === 401)
        draft.expire();
      else setStatusMsg({ kind: "err", text: t("tg_app.mini_use_web") });
    } finally {
      setLoadingDraft(false);
    }
  };
  const disabled =
    expired ||
    sending ||
    readingFiles ||
    loadingDraft ||
    draft.status === "conflict" ||
    (reviewPrompt && !reviewed);

  // Load recent contacts for selected mailbox.
  useEffect(() => {
    if (!mailboxId) return;
    let cancelled = false;
    void listTgContacts(mailboxId, "", 30)
      .then((res) => {
        if (!cancelled) setContacts(res.contacts ?? []);
      })
      .catch(() => {});
    return () => {
      cancelled = true;
    };
  }, [mailboxId]);

  const filteredContacts = useMemo(() => {
    const tokens = to.split(/[,\s;]+/);
    const last = (tokens[tokens.length - 1] ?? "").trim().toLowerCase();
    const existing = new Set(
      tokens
        .slice(0, -1)
        .map((s) => s.trim().toLowerCase())
        .filter(Boolean),
    );
    return contacts
      .filter((c) => !existing.has(c.email.toLowerCase()))
      .filter(
        (c) =>
          !last ||
          c.email.toLowerCase().includes(last) ||
          (c.display_name ?? "").toLowerCase().includes(last),
      )
      .slice(0, 6);
  }, [contacts, to]);

  const pickContact = (email: string) => {
    hapticSelection();
    const parts = to
      .split(",")
      .map((s) => s.trim())
      .filter(Boolean);
    if (parts.length > 0 && !parts[parts.length - 1].includes("@")) {
      parts[parts.length - 1] = email;
    } else {
      parts.push(email);
    }
    setTo(parts.join(", ") + ", ");
    setToFocused(false);
  };

  const handleFileChange = async (e: ChangeEvent<HTMLInputElement>) => {
    const files = Array.from(e.target.files ?? []);
    e.target.value = "";
    if (files.length === 0) return;

    setReadingFiles(true);
    let currentTotal = attachments.reduce((acc, a) => acc + a.size, 0);
    const next = [...attachments];
    for (const file of files) {
      if (next.length >= MAX_ATTACHMENTS) {
        setStatusMsg({
          kind: "err",
          text: t("tg_app.att_limit_count", {
            max: MAX_ATTACHMENTS,
            defaultValue: `最多可添加 ${MAX_ATTACHMENTS} 个附件`,
          }),
        });
        break;
      }
      if (!file.size) {
        setStatusMsg({ kind: "err", text: t("tg_app.mini_file_error") });
        continue;
      }
      if (file.size > MAX_ATTACHMENT_BYTES) {
        setStatusMsg({
          kind: "err",
          text: t("tg_app.att_limit_single", {
            name: file.name,
            defaultValue: `${file.name} 超过 5 MB 限制`,
          }),
        });
        continue;
      }
      if (currentTotal + file.size > MAX_TOTAL_ATTACHMENT_BYTES) {
        setStatusMsg({
          kind: "err",
          text: t("tg_app.att_limit_total", {
            defaultValue: "附件总大小不能超过 10 MB",
          }),
        });
        break;
      }
      try {
        const b64 = await readFileAsBase64(file);
        next.push({
          filename: file.name || "attachment.bin",
          content_type: file.type || "application/octet-stream",
          content_base64: b64,
          size: file.size,
        });
        currentTotal += file.size;
      } catch {
        setStatusMsg({ kind: "err", text: t("tg_app.mini_file_error") });
      }
    }
    setAttachments(next);
    setReadingFiles(false);
  };

  const submitSend = async () => {
    if (!mailboxId || sendingRef.current || disabled || !active) return;
    if (!canSend) {
      setStatusMsg({
        kind: "err",
        text: t("tg_app.send_disabled", {
          defaultValue: "当前策略不允许发送邮件",
        }),
      });
      return;
    }
    if (payload.to.length === 0) {
      setStatusMsg({
        kind: "err",
        text: t("tg_app.to_required", { defaultValue: "请填写至少一个收件人" }),
      });
      return;
    }
    if (!payload.body.trim()) {
      setStatusMsg({
        kind: "err",
        text: t("tg_app.body_required", { defaultValue: "请输入邮件正文" }),
      });
      return;
    }

    if ((recent || recoveredReceipt) && !reviewed && !unknown) {
      setReviewPrompt(true);
      setStatusMsg(null);
      return;
    }
    onBusy(true);
    let started = false;
    let preparing = false;
    sendingRef.current = true;
    setSending(true);
    setStatusMsg(null);
    try {
      const restoreSeed: Omit<ComposeSeed, "nonce"> = {
        mailboxId,
        to,
        cc,
        bcc,
        subject,
        body,
        quotedText,
        inReplyTo,
        references,
        attachments: [...attachments],
        skipSignature: !includeSignature,
      };
      const previousKey =
        conflict.current?.mailboxId === mailboxId
          ? conflict.current.key
          : undefined;
      if (
        previousKey &&
        !(await confirmTelegramAction(
          t("tg_app.queue_new_confirm", {
            defaultValue:
              "上次提交可能仍在处理。确认已核对网页版发送排期，并将当前内容作为新邮件发送？",
          }),
        ))
      )
        return;
      const { row, recovered } = await enqueueTgMail(
        mailboxId,
        payload,
        previousKey,
        async () => {
          preparing = true;
          const ref = recoveredReceipt ? undefined : await draft.beforeSend();
          restoreSeed.draft = ref;
          started = true;
          return ref;
        },
        linkId,
      );
      conflict.current = null;
      setUnknown(false);
      if (recovered) {
        setRecoveredReceipt(true);
        setReviewPrompt(true);
        setReviewed(false);
        onQueueSend({ mailboxId, payload, restoreSeed }, row, true);
        setStatusMsg({
          kind: "err",
          text: t("tg_app.queue_recovered", {
            defaultValue: "已查到上一次提交，请先核对状态，再决定是否另发。",
          }),
        });
        return;
      }
      hapticSuccess();
      onQueueSend({ mailboxId, payload, restoreSeed }, row, false);
    } catch (error) {
      hapticError();
      if (error instanceof ApiRequestError && error.status === 401) {
        // The token refresh already failed. Keep the original key and all
        // editor fields intact, including changes after an earlier attempt.
        draft.expire();
        return;
      }
      if (error instanceof ApiRequestError && error.code === "DRAFT_CHANGED") {
        setUnknown(false);
        draft.conflict();
        return;
      }
      if (!started && preparing) return;
      if (
        error instanceof Error &&
        error.message === "SUBMISSION_IN_PROGRESS"
      ) {
        setStatusMsg({ kind: "err", text: t("tg_app.mini_sending_other") });
        return;
      }
      const reason = queueFailureKey(error);
      if (reason) {
        setUnknown(true);
        setStatusMsg({ kind: "err", text: t(reason) });
        return;
      }
      if (error instanceof ChangedSubmissionError) {
        setUnknown(true);
        conflict.current = { mailboxId, key: error.key };
        setStatusMsg({
          kind: "err",
          text: t("tg_app.queue_changed", {
            defaultValue:
              "内容已更改，上次提交尚未确认。请先在网页版核对发送排期，确认后再另发。",
          }),
        });
        return;
      }
      if (
        started &&
        !(error instanceof RangeError) &&
        !(
          error instanceof ApiRequestError &&
          [400, 403, 413, 422].includes(error.status)
        )
      )
        setUnknown(true);
      setStatusMsg({
        kind: "err",
        text:
          error instanceof RangeError
            ? t("tg_app.queue_too_large", {
                defaultValue: "邮件内容过长，请缩短正文后重试。",
              })
            : t("tg_app.queue_unconfirmed", {
                defaultValue: "未确认入队。请勿关闭，重试时将先核对原提交。",
              }),
      });
    } finally {
      onBusy(false);
      sendingRef.current = false;
      setSending(false);
    }
  };

  const sendRef = useRef(submitSend);
  sendRef.current = submitSend;

  // Sync Telegram native MainButton with send action.
  useEffect(() => {
    const wa = getTelegramWebApp();
    const mb = wa?.MainButton;
    if (!mb || !active) return;
    const onClick = () => void sendRef.current();
    mb.setText(
      expired
        ? t("tg_app.mini_session_expired")
        : t("tg_app.send_btn", { defaultValue: "发送邮件" }),
    );
    if (disabled) {
      if (expired) mb.hideProgress?.();
      else mb.showProgress?.(false);
      mb.disable?.();
    } else {
      mb.hideProgress?.();
      mb.enable?.();
    }
    mb.show();
    mb.onClick(onClick);
    return () => {
      mb.offClick(onClick);
      mb.hideProgress?.();
      mb.hide();
    };
  }, [disabled, active, expired, t]);

  const showDraft =
    hasInput &&
    !expired &&
    !unknown &&
    !recoveredReceipt &&
    draft.status !== "empty";
  const shortStatus =
    draft.status === "saved"
      ? t("tg_app.draft_saved", { defaultValue: "草稿已自动保存" })
      : draft.status === "editing" || draft.status === "saving"
        ? t("tg_app.mini_draft_" + draft.status)
        : null;

  const hasNativeMainButton = Boolean(getTelegramWebApp()?.MainButton);

  return (
    <div
      role="form"
      onKeyDown={(e) => {
        if (
          e.key === "Enter" &&
          !e.nativeEvent.isComposing &&
          (e.ctrlKey || e.metaKey)
        ) {
          e.preventDefault();
          void submitSend();
        }
      }}
      inert={sending || loadingDraft}
      className={`space-y-3 p-3 ${hasNativeMainButton ? "pb-6" : "pb-24"}`}
    >
      {/* Keep the editor fields stationary while draft status changes. */}
      <div className="flex min-h-8 items-center gap-2">
        <h2 className="shrink-0 text-sm font-semibold">
          {t("tg_app.compose_title", { defaultValue: "撰写邮件" })}
        </h2>
        <span
          role="status"
          className="min-w-0 flex-1 text-[11px] leading-4 text-[var(--tg-theme-hint-color,hsl(var(--muted-foreground)))]"
        >
          {expired
            ? t("tg_app.mini_session_expired")
            : showDraft && shortStatus}
        </span>
        {(to || cc || bcc || subject || body || attachments.length > 0) && (
          <Button
            type="button"
            variant="ghost"
            size="sm"
            className="h-8 shrink-0 rounded-lg px-2 text-xs text-muted-foreground"
            disabled={readingFiles || draft.status === "saving"}
            onClick={() => {
              if (
                !hasInput ||
                (!unknown && !recoveredReceipt && draft.status === "saved")
              )
                onClose();
              else setCloseRequested(true);
            }}
          >
            <Trash2 className="mr-1 h-3.5 w-3.5" />
            {t("tg_app.mini_close")}
          </Button>
        )}
      </div>

      {closeRequested && (
        <div className="space-y-2 rounded-lg border p-3 text-sm" role="alert">
          <p>{t("tg_app.mini_discard")}</p>
          <Button
            type="button"
            variant="outline"
            onClick={() => setCloseRequested(false)}
          >
            {t("tg_app.mini_keep")}
          </Button>
          <Button type="button" variant="ghost" onClick={onClose}>
            {t("tg_app.mini_confirm_close")}
          </Button>
        </div>
      )}
      <div className="space-y-2.5 rounded-2xl border border-border/60 bg-[var(--tg-theme-section-bg-color,hsl(var(--card)))] p-3.5">
        {bindings.length > 1 && (
          <div className="flex items-center gap-2 border-b border-border/50 pb-2">
            <span className="w-12 shrink-0 text-xs text-[var(--tg-theme-hint-color,hsl(var(--muted-foreground)))]">
              {t("tg_app.from", { defaultValue: "发件" })}
            </span>
            <select
              value={mailboxId}
              onChange={(e) => onSwitch(Number(e.target.value))}
              className="h-8 flex-1 bg-transparent text-xs font-medium outline-none"
            >
              {bindings.map((b) => (
                <option key={b.mailbox_id} value={b.mailbox_id}>
                  {b.mailbox_address}
                </option>
              ))}
            </select>
          </div>
        )}

        {/* To + Recent Contacts Autocomplete */}
        <div className="relative">
          <div className="flex items-center gap-2 border-b border-border/50 pb-2">
            <span className="w-12 shrink-0 text-xs text-[var(--tg-theme-hint-color,hsl(var(--muted-foreground)))]">
              {t("tg_app.to", { defaultValue: "收件人" })}
            </span>
            <Input
              value={to}
              onFocus={() => setToFocused(true)}
              onBlur={() => setTimeout(() => setToFocused(false), 180)}
              onChange={(e) => setTo(e.target.value)}
              placeholder="alice@example.com"
              className="h-8 border-0 bg-transparent px-0 text-sm shadow-none focus-visible:ring-0"
              required
            />
            <div className="flex shrink-0 items-center gap-2">
              {!showCc && (
                <button
                  type="button"
                  onClick={() => setShowCc(true)}
                  className="shrink-0 text-xs text-[var(--tg-theme-link-color,hsl(var(--primary)))]"
                >
                  Cc
                </button>
              )}
              {!showBcc && (
                <button
                  type="button"
                  onClick={() => setShowBcc(true)}
                  className="shrink-0 text-xs text-[var(--tg-theme-link-color,hsl(var(--primary)))]"
                >
                  Bcc
                </button>
              )}
            </div>
          </div>

          {toFocused && filteredContacts.length > 0 && (
            <div className="absolute left-0 right-0 top-full z-20 mt-1 overflow-hidden rounded-xl border border-border bg-[var(--tg-theme-bg-color,hsl(var(--popover)))] shadow-lg">
              {filteredContacts.map((c) => (
                <button
                  key={c.email}
                  type="button"
                  onMouseDown={(e) => {
                    e.preventDefault();
                    pickContact(c.email);
                  }}
                  className="flex w-full items-center justify-between px-3 py-2 text-left text-xs hover:bg-muted/60"
                >
                  <div className="min-w-0">
                    {c.display_name && (
                      <div className="truncate font-medium">
                        {c.display_name}
                      </div>
                    )}
                    <div className="truncate text-[var(--tg-theme-hint-color,hsl(var(--muted-foreground)))]">
                      {c.email}
                    </div>
                  </div>
                </button>
              ))}
            </div>
          )}
        </div>

        {showCc && (
          <div className="flex items-center gap-2 border-b border-border/50 pb-2">
            <span className="w-12 shrink-0 text-xs text-[var(--tg-theme-hint-color,hsl(var(--muted-foreground)))]">
              {t("tg_app.cc", { defaultValue: "抄送" })}
            </span>
            <Input
              value={cc}
              onChange={(e) => setCc(e.target.value)}
              placeholder="cc@example.com"
              className="h-8 border-0 bg-transparent px-0 text-sm shadow-none focus-visible:ring-0"
            />
          </div>
        )}

        {showBcc && (
          <div className="flex items-center gap-2 border-b border-border/50 pb-2">
            <span className="w-12 shrink-0 text-xs text-[var(--tg-theme-hint-color,hsl(var(--muted-foreground)))]">
              {t("tg_app.bcc", { defaultValue: "密送" })}
            </span>
            <Input
              value={bcc}
              onChange={(e) => setBcc(e.target.value)}
              placeholder="bcc@example.com"
              className="h-8 border-0 bg-transparent px-0 text-sm shadow-none focus-visible:ring-0"
            />
          </div>
        )}

        <div className="flex items-center gap-2 border-b border-border/50 pb-2">
          <span className="w-12 shrink-0 text-xs text-[var(--tg-theme-hint-color,hsl(var(--muted-foreground)))]">
            {t("tg_app.subject", { defaultValue: "主题" })}
          </span>
          <Input
            value={subject}
            onChange={(e) => setSubject(e.target.value)}
            placeholder={t("tg_app.subject_placeholder", {
              defaultValue: "邮件主题",
            })}
            className="h-8 border-0 bg-transparent px-0 text-sm shadow-none focus-visible:ring-0"
          />
        </div>

        <textarea
          value={body}
          onChange={(e) => setBody(e.target.value)}
          rows={7}
          placeholder={t("tg_app.body_placeholder", {
            defaultValue: "输入邮件正文...",
          })}
          className="w-full resize-none bg-transparent pt-1 text-sm leading-relaxed outline-none placeholder:text-[var(--tg-theme-hint-color,hsl(var(--muted-foreground)))]"
        />

        {signatureText && (
          <div className="space-y-1.5 rounded-xl bg-[var(--tg-theme-secondary-bg-color,hsl(var(--muted)/0.4))] p-2.5 text-xs">
            <div className="flex items-center justify-between">
              <span className="font-medium text-[var(--tg-theme-hint-color,hsl(var(--muted-foreground)))]">
                {t("tg_app.include_signature", { defaultValue: "附带签名" })}
              </span>
              <Switch
                aria-label={t("tg_app.include_signature", {
                  defaultValue: "附带签名",
                })}
                checked={includeSignature}
                onCheckedChange={(checked) => {
                  hapticSelection();
                  setIncludeSignature(checked);
                }}
              />
            </div>
            {includeSignature && (
              <pre className="whitespace-pre-wrap break-words font-sans text-[11px] opacity-75">
                -- {"\n"}
                {signatureText}
              </pre>
            )}
          </div>
        )}

        {quotedText && (
          <div className="rounded-xl bg-[var(--tg-theme-secondary-bg-color,hsl(var(--muted)/0.5))] p-2.5 text-xs">
            <button
              type="button"
              onClick={() => setShowQuoted((v) => !v)}
              className="flex w-full items-center justify-between font-medium text-[var(--tg-theme-hint-color,hsl(var(--muted-foreground)))]"
            >
              <span>
                {t("tg_app.quoted_original", {
                  defaultValue: "引用原邮件内容",
                })}
              </span>
              {showQuoted ? (
                <ChevronUp className="h-3.5 w-3.5" />
              ) : (
                <ChevronDown className="h-3.5 w-3.5" />
              )}
            </button>
            {showQuoted && (
              <pre className="mt-2 max-h-40 overflow-auto whitespace-pre-wrap break-words font-sans text-[11px] opacity-80">
                {quotedText}
              </pre>
            )}
          </div>
        )}
      </div>

      {expired && (
        <div
          role="alert"
          className="space-y-1 rounded-lg bg-destructive/10 px-3 py-2 text-xs leading-5 text-destructive"
        >
          {!draft.savedCurrent && (
            <p className="font-semibold">{t("tg_app.mini_session_copy")}</p>
          )}
          <p>{t("tg_app.mini_session_review")}</p>
        </div>
      )}
      {showDraft && !shortStatus && (
        <div
          role="status"
          className="space-y-2 rounded-lg bg-muted px-3 py-2 text-xs leading-5"
        >
          <p>{t("tg_app.mini_draft_" + draft.status)}</p>
          {draft.status === "error" && (
            <Button type="button" size="sm" onClick={draft.retry}>
              {t("tg_app.mini_retry")}
            </Button>
          )}
          {draft.status === "conflict" && (
            <div className="flex flex-wrap gap-2">
              <Button
                type="button"
                size="sm"
                onClick={() => {
                  setUnknown(false);
                  draft.saveCopy();
                }}
              >
                {t("tg_app.mini_save_copy")}
              </Button>
              {draft.version.current && (
                <Button
                  type="button"
                  size="sm"
                  variant="outline"
                  onClick={() => void reloadLatest()}
                >
                  {t("tg_app.mini_latest")}
                </Button>
              )}
            </div>
          )}
        </div>
      )}

      {/* Attachment picker + chips */}
      <div className="space-y-2">
        <input
          ref={fileInputRef}
          type="file"
          multiple
          onChange={(e) => void handleFileChange(e)}
          className="hidden"
        />
        <Button
          type="button"
          variant="outline"
          size="sm"
          className="h-9 rounded-xl text-xs"
          disabled={readingFiles}
          onClick={() => fileInputRef.current?.click()}
        >
          <Paperclip className="mr-1.5 h-3.5 w-3.5" />
          {t("tg_app.add_attachment", { defaultValue: "添加附件 / 图片" })}
        </Button>

        {attachments.length > 0 && (
          <div className="flex flex-wrap gap-1.5">
            {attachments.map((att, idx) => (
              <span
                key={`${att.filename}-${idx}`}
                className="inline-flex max-w-full items-center gap-1.5 rounded-full border border-border/70 bg-[var(--tg-theme-section-bg-color,hsl(var(--card)))] px-2.5 py-1 text-xs"
              >
                <span className="truncate max-w-[160px]">{att.filename}</span>
                <span className="shrink-0 text-[10px] opacity-65">
                  {formatFileSize(att.size)}
                </span>
                <button
                  type="button"
                  disabled={readingFiles}
                  aria-label={t("tg_app.remove_attachment", {
                    defaultValue: "移除附件",
                  })}
                  onClick={() =>
                    setAttachments((prev) => prev.filter((_, i) => i !== idx))
                  }
                  className="text-muted-foreground hover:text-destructive"
                >
                  <X className="h-3 w-3" />
                </button>
              </span>
            ))}
          </div>
        )}
      </div>

      {!expired && statusMsg && (
        <div
          className={`rounded-xl px-3 py-2 text-xs ${
            statusMsg.kind === "ok"
              ? "bg-emerald-500/10 text-emerald-700 dark:text-emerald-300"
              : "bg-destructive/10 text-destructive"
          }`}
        >
          {statusMsg.text}
        </div>
      )}

      {!expired &&
        reviewPrompt &&
        !recoveredReceipt &&
        !unknown &&
        !statusMsg && (
          <p role="status" className="rounded-xl bg-muted px-3 py-2 text-xs">
            {t("tg_app.mini_recent")}
          </p>
        )}
      {!expired && reviewPrompt && (
        <label className="flex items-center gap-2 rounded-lg border p-3 text-sm">
          <input
            type="checkbox"
            checked={reviewed}
            onChange={(e) => setReviewed(e.target.checked)}
          />
          {t("tg_app.mini_verified")}
        </label>
      )}
      {!hasNativeMainButton && (
        <Button
          type="button"
          onClick={() => void submitSend()}
          disabled={disabled}
          className="h-11 w-full rounded-xl font-medium"
          style={{
            backgroundColor:
              "var(--tg-theme-button-color, hsl(var(--primary)))",
            color:
              "var(--tg-theme-button-text-color, hsl(var(--primary-foreground)))",
          }}
        >
          <Send className="mr-1.5 h-4 w-4" />
          {expired
            ? t("tg_app.mini_session_expired")
            : sending
              ? t("tg_app.sending", { defaultValue: "发送中..." })
              : reviewPrompt && !unknown
                ? t("tg_app.mini_send_new")
                : t("tg_app.send_btn", { defaultValue: "发送邮件" })}
        </Button>
      )}
    </div>
  );
}
