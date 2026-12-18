import { useEffect, useRef, useState } from "react";
import { useTranslation } from "react-i18next";
import { ArrowLeft, CheckCircle2, Mail, ShieldCheck } from "lucide-react";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { useApiErrorMessage } from "@/lib/api/use-api-error-message";
import { getTelegramWebApp, hapticError, hapticSuccess } from "./telegram-sdk";
import {
  confirmMailboxBind,
  previewMailboxBind,
  TgBindPreviewResponse,
  TgMailboxBinding,
} from "./tg-app-api";

export interface TgBindViewProps {
  tgUsername: string;
  hasExistingBindings: boolean;
  initialBindToken?: string;
  onCancel?: () => void;
  onBound: (binding?: TgMailboxBinding) => void;
}

export function extractBindToken(raw: string): string {
  const trimmed = raw.trim();
  if (!trimmed) return "";
  if (trimmed.startsWith("http://") || trimmed.startsWith("https://")) {
    try {
      const u = new URL(trimmed);
      const start =
        u.searchParams.get("start") ?? u.searchParams.get("bind_token") ?? "";
      if (start) {
        return start.replace(/^bind_/, "").trim();
      }
    } catch {
      // Fall through to string prefix stripping
    }
  }
  const withoutCmd = trimmed.replace(/^\/bind(@\S+)?\s+/i, "").trim();
  return withoutCmd.replace(/^bind_/, "").trim();
}

export function TgBindView({
  tgUsername,
  hasExistingBindings,
  initialBindToken,
  onCancel,
  onBound,
}: TgBindViewProps) {
  const { t } = useTranslation();
  const errorMessage = useApiErrorMessage();

  const [bindInput, setBindInput] = useState("");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const [preview, setPreview] = useState<TgBindPreviewResponse | null>(null);
  const [activeBindToken, setActiveBindToken] = useState<string>(
    initialBindToken ?? "",
  );

  // Auto-preview if opened via ?bind_token=...
  useEffect(() => {
    const tok = extractBindToken(initialBindToken ?? "");
    if (!tok) return;
    let cancelled = false;
    setBusy(true);
    setError(null);
    void previewMailboxBind({ bind_token: tok })
      .then((res) => {
        if (!cancelled) {
          setActiveBindToken(tok);
          setPreview(res);
        }
      })
      .catch((err: unknown) => {
        if (!cancelled) setError(errorMessage(err));
      })
      .finally(() => {
        if (!cancelled) setBusy(false);
      });
    return () => {
      cancelled = true;
    };
  }, [initialBindToken, errorMessage]);

  const submitPreview = async () => {
    const tok = extractBindToken(bindInput);
    if (busy || !tok) return;
    setBusy(true);
    setError(null);
    try {
      const prev = await previewMailboxBind({ bind_token: tok });
      setActiveBindToken(tok);
      setPreview(prev);
      hapticSuccess();
    } catch (err: unknown) {
      hapticError();
      setError(errorMessage(err));
    } finally {
      setBusy(false);
    }
  };

  const handleConfirm = async () => {
    if (busy || !preview || !activeBindToken) return;
    setBusy(true);
    setError(null);
    try {
      const res = await confirmMailboxBind({ bind_token: activeBindToken });
      hapticSuccess();
      setPreview(null);
      setBindInput("");
      setActiveBindToken("");
      onBound(res.binding);
    } catch (err: unknown) {
      hapticError();
      setError(errorMessage(err));
    } finally {
      setBusy(false);
    }
  };

  const confirmRef = useRef(handleConfirm);
  confirmRef.current = handleConfirm;

  // Sync native Telegram MainButton during the confirmation step.
  useEffect(() => {
    const wa = getTelegramWebApp();
    const mb = wa?.MainButton;
    if (!mb) return;
    if (!preview) {
      mb.hide();
      return;
    }
    const onClick = () => void confirmRef.current();
    mb.setText(t("tg_app.confirm_bind_btn", { defaultValue: "确认绑定" }));
    if (busy) {
      mb.showProgress?.(false);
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
  }, [preview, busy, t]);

  return (
    <div className="mx-auto flex min-h-screen max-w-md flex-col px-4 py-5 pb-[max(1.5rem,env(safe-area-inset-bottom))]">
      {hasExistingBindings && onCancel && (
        <button
          type="button"
          onClick={onCancel}
          className="mb-3 inline-flex w-fit items-center gap-1.5 rounded-lg px-2 py-1 text-sm font-medium text-[var(--tg-theme-link-color,hsl(var(--primary)))] active:opacity-70"
        >
          <ArrowLeft className="h-4 w-4" />
          {t("tg_app.back", { defaultValue: "返回" })}
        </button>
      )}

      <div className="mb-5 flex items-center gap-3">
        <div
          className="flex h-11 w-11 shrink-0 items-center justify-center rounded-2xl text-white shadow-sm"
          style={{
            background: "var(--tg-theme-button-color, hsl(var(--primary)))",
          }}
        >
          <Mail className="h-5 w-5" />
        </div>
        <div className="min-w-0">
          <h1 className="text-lg font-semibold tracking-tight">urMail</h1>
          <p className="truncate text-xs text-[var(--tg-theme-hint-color,hsl(var(--muted-foreground)))]">
            {tgUsername
              ? t("tg_app.signed_in_as", {
                  username: tgUsername,
                  defaultValue: `Telegram @${tgUsername}`,
                })
              : t("tg_app.subtitle", { defaultValue: "Telegram 邮箱工作台" })}
          </p>
        </div>
      </div>

      {!preview ? (
        <div className="rounded-2xl border border-border/60 bg-[var(--tg-theme-section-bg-color,hsl(var(--card)))] p-4 shadow-sm">
          <h2 className="text-base font-semibold">
            {hasExistingBindings
              ? t("tg_app.bind_additional_title", {
                  defaultValue: "绑定更多邮箱",
                })
              : t("tg_app.bind_token_title", {
                  defaultValue: "使用绑定码绑定邮箱",
                })}
          </h2>
          <p className="mt-1 text-xs leading-relaxed text-[var(--tg-theme-hint-color,hsl(var(--muted-foreground)))]">
            {t("tg_app.bind_token_desc", {
              defaultValue:
                "请在 urMail 网页端「工作台设置 → 已连接应用 → Telegram Bot」中生成一次性绑定码，然后粘贴绑定码、/bind 命令或 Deep Link。",
            })}
          </p>

          <div className="mt-4 space-y-3">
            <div className="space-y-1.5">
              <label className="text-xs font-medium text-[var(--tg-theme-hint-color,hsl(var(--muted-foreground)))]">
                {t("tg_app.bind_token_label", {
                  defaultValue: "绑定码或绑定链接",
                })}
              </label>
              <Input
                type="text"
                autoComplete="off"
                autoCapitalize="none"
                autoCorrect="off"
                value={bindInput}
                onKeyDown={(e) => {
                  if (e.key === "Enter" && !e.nativeEvent.isComposing)
                    void submitPreview();
                }}
                onChange={(e) => setBindInput(e.target.value)}
                placeholder={t("tg_app.bind_token_placeholder", {
                  defaultValue: "粘贴绑定码、/bind ... 或 https://t.me/...",
                })}
                required
                className="h-11 rounded-xl bg-[var(--tg-theme-bg-color,hsl(var(--background)))] font-mono text-xs"
              />
            </div>

            {error && (
              <div className="rounded-xl bg-destructive/10 px-3 py-2 text-xs text-destructive">
                {error}
              </div>
            )}

            <Button
              type="button"
              onClick={() => void submitPreview()}
              disabled={busy || !extractBindToken(bindInput)}
              className="h-11 w-full rounded-xl font-medium"
              style={{
                backgroundColor:
                  "var(--tg-theme-button-color, hsl(var(--primary)))",
                color:
                  "var(--tg-theme-button-text-color, hsl(var(--primary-foreground)))",
              }}
            >
              {busy
                ? t("tg_app.verifying", { defaultValue: "验证中..." })
                : t("tg_app.preview_bind_btn", {
                    defaultValue: "下一步：预览并确认",
                  })}
            </Button>
          </div>

          <div className="mt-4 flex items-start gap-2 rounded-xl bg-[var(--tg-theme-secondary-bg-color,hsl(var(--muted)/0.5))] px-3 py-2.5 text-[11px] leading-relaxed text-[var(--tg-theme-hint-color,hsl(var(--muted-foreground)))]">
            <ShieldCheck className="mt-0.5 h-3.5 w-3.5 shrink-0 text-emerald-600 dark:text-emerald-400" />
            <span>
              {t("tg_app.bind_token_security_note", {
                defaultValue:
                  "绑定过程无需输入邮箱密码；一次性绑定码 15 分钟内有效，可为同一 Telegram 账号绑定多个邮箱并随时在设置中解绑。",
              })}
            </span>
          </div>
        </div>
      ) : (
        <div className="rounded-2xl border border-border/60 bg-[var(--tg-theme-section-bg-color,hsl(var(--card)))] p-4 shadow-sm">
          <div className="flex items-center gap-2 text-base font-semibold">
            <CheckCircle2 className="h-5 w-5 text-emerald-500" />
            <h2>
              {t("tg_app.confirm_title", { defaultValue: "确认绑定以下账号" })}
            </h2>
          </div>

          <div className="mt-3 rounded-xl bg-[var(--tg-theme-secondary-bg-color,hsl(var(--muted)/0.5))] p-3.5">
            <div className="text-[11px] text-[var(--tg-theme-hint-color,hsl(var(--muted-foreground)))]">
              {preview.kind === "panel"
                ? t("tg_app.confirm_panel_account", {
                    defaultValue: "管理员面板账号",
                  })
                : t("tg_app.confirm_mailbox", { defaultValue: "邮箱账号" })}
            </div>
            <div className="mt-0.5 break-all text-base font-semibold">
              {preview.mailbox_address || preview.email || preview.display_name}
            </div>
            <p className="mt-2 text-xs leading-relaxed text-[var(--tg-theme-hint-color,hsl(var(--muted-foreground)))]">
              {preview.kind === "panel"
                ? t("tg_app.confirm_panel_desc", {
                    defaultValue:
                      "确认后将启用登录审批推送与运维告警；控制面与邮箱身份严格隔离。",
                  })
                : t("tg_app.confirm_desc", {
                    defaultValue:
                      "确认后将接收新邮件推送，并可在 Telegram Mini App 中安全查看、回复与管理此邮箱。",
                  })}
            </p>
          </div>

          {error && (
            <div className="mt-3 rounded-xl bg-destructive/10 px-3 py-2 text-xs text-destructive">
              {error}
            </div>
          )}

          <div className="mt-4 flex gap-2.5">
            <Button
              type="button"
              variant="outline"
              disabled={busy}
              className="h-11 flex-1 rounded-xl"
              onClick={() => {
                setPreview(null);
                setError(null);
              }}
            >
              {t("tg_app.cancel", { defaultValue: "取消" })}
            </Button>
            <Button
              type="button"
              disabled={busy}
              className="h-11 flex-1 rounded-xl font-medium"
              style={{
                backgroundColor:
                  "var(--tg-theme-button-color, hsl(var(--primary)))",
                color:
                  "var(--tg-theme-button-text-color, hsl(var(--primary-foreground)))",
              }}
              onClick={handleConfirm}
            >
              {busy
                ? t("tg_app.binding", { defaultValue: "绑定中..." })
                : t("tg_app.confirm_bind_btn", { defaultValue: "确认绑定" })}
            </Button>
          </div>
        </div>
      )}
    </div>
  );
}
