import { useCallback, useEffect, useState, type CSSProperties } from "react";
import type { UrMailPluginContext } from "@urmail/sdk";
import { useExtensionTranslation } from "@urmail/i18n";
import {
  Badge,
  Button,
  Card,
  CardContent,
  CardDescription,
  CardHeader,
  CardTitle,
  Switch,
} from "@urmail/ui";

// Layout uses only inline styles built from workspace-scoped UI contract
// variables (this ESM panel runs in the workspace document) plus the
// extension-owned namespace with literal fallbacks; no host utility classes or
// undefined variables.
const ui = {
  stack: (gap: number): CSSProperties => ({
    display: "flex",
    flexDirection: "column",
    gap,
  }),
  rowBetween: {
    display: "flex",
    alignItems: "flex-start",
    justifyContent: "space-between",
    gap: 12,
  } as CSSProperties,
  rowCenter: (justify = "flex-start"): CSSProperties => ({
    display: "flex",
    alignItems: "center",
    justifyContent: justify,
    gap: 12,
    flexWrap: "wrap",
  }),
  linkItem: {
    display: "flex",
    alignItems: "center",
    justifyContent: "space-between",
    gap: 12,
    padding: "8px 12px",
    border: "1px solid var(--um-border)",
    borderRadius: "var(--um-radius-md)",
  } as CSSProperties,
  title: { fontSize: 14, fontWeight: 500 } as CSSProperties,
  muted: { fontSize: 12, color: "var(--um-ink-secondary)", margin: 0 } as CSSProperties,
  label: { fontSize: 14, cursor: "pointer" } as CSSProperties,
  codeBox: {
    padding: 12,
    border: "1px dashed var(--um-border)",
    borderRadius: "var(--um-radius-md)",
    background: "var(--um-surface-muted)",
    fontFamily: "var(--um-ext-telegram-font-mono, ui-monospace, SFMono-Regular, Menlo, Consolas, monospace)",
    fontSize: 12,
    wordBreak: "break-all",
  } as CSSProperties,
  status: (error: boolean): CSSProperties => ({
    fontSize: 12,
    margin: 0,
    color: error ? "var(--um-color-danger, #dc2626)" : "var(--um-ink-secondary)",
  }),
};

const RPC_BASE = "/api/v1/mailbox/plugins/telegram-bot/rpc";

interface TelegramLink {
  id: number | string;
  telegram_username?: string;
  telegram_chat_id?: number | string;
  notify_enabled?: boolean;
}

interface TelegramPreferences {
  notify_new_mail?: boolean;
  include_ai_summary?: boolean;
  notify_login_alerts?: boolean;
}

interface TelegramStatusResponse {
  configured?: boolean;
  bot_username?: string;
  links?: TelegramLink[];
  preferences?: TelegramPreferences;
}

interface LinkCodeResponse {
  code?: string;
  bot_username?: string;
  deep_link?: string;
}

export function TelegramSettingsPanel({ ctx }: { ctx: UrMailPluginContext }) {
  const { t: translate, ready } = useExtensionTranslation(ctx.i18n.textdomain);
  const t = useCallback(
    (key: string, fallback: string) =>
      ready ? translate(key, fallback) : ctx.i18n.t(key, fallback),
    [ready, translate, ctx.i18n],
  );

  const [loading, setLoading] = useState(true);
  const [configured, setConfigured] = useState(false);
  const [botUsername, setBotUsername] = useState("");
  const [links, setLinks] = useState<TelegramLink[]>([]);
  const [notifyNewMail, setNotifyNewMail] = useState(true);
  const [includeAiSummary, setIncludeAiSummary] = useState(false);
  const [notifyLoginAlerts, setNotifyLoginAlerts] = useState(true);

  const [linkCodeText, setLinkCodeText] = useState("");
  const [linkStatus, setLinkStatus] = useState<{ text: string; error: boolean } | null>(null);
  const [prefsStatus, setPrefsStatus] = useState<{ text: string; error: boolean } | null>(null);
  const [generatingCode, setGeneratingCode] = useState(false);
  const [savingPrefs, setSavingPrefs] = useState(false);
  const [confirmUnlinkId, setConfirmUnlinkId] = useState<string | null>(null);
  const [unlinkingId, setUnlinkingId] = useState<string | null>(null);

  const loadStatus = useCallback(async () => {
    setLoading(true);
    try {
      const res = await ctx.api.get<TelegramStatusResponse>(`${RPC_BASE}/status`);
      setConfigured(Boolean(res?.configured));
      setBotUsername(res?.bot_username ? res.bot_username.replace(/^@/, "") : "");
      setLinks(Array.isArray(res?.links) ? res.links : []);
      const prefs = res?.preferences ?? {};
      if (typeof prefs.notify_new_mail === "boolean") {
        setNotifyNewMail(prefs.notify_new_mail);
      }
      if (typeof prefs.include_ai_summary === "boolean") {
        setIncludeAiSummary(prefs.include_ai_summary);
      }
      if (typeof prefs.notify_login_alerts === "boolean") {
        setNotifyLoginAlerts(prefs.notify_login_alerts);
      }
    } catch (err) {
      setLinkStatus({
        text: err instanceof Error ? err.message : String(err),
        error: true,
      });
    } finally {
      setLoading(false);
    }
  }, [ctx.api]);

  useEffect(() => {
    void loadStatus();
  }, [loadStatus]);

  const handleGenerateCode = async () => {
    setGeneratingCode(true);
    setLinkStatus({
      text: t("plugin.telegram.ui.generating_code", "Generating link code..."),
      error: false,
    });
    try {
      const res = await ctx.api.post<LinkCodeResponse>(
        "/api/v1/mailbox/connected-apps/telegram-bot/bind-token",
      );
      const botHandle = res?.bot_username
        ? `@${res.bot_username.replace(/^@/, "")}`
        : t("plugin.telegram.ui.the_bot", "the bot");
      const instruction =
        `${t("plugin.telegram.ui.send_bind_prefix", "Send")} /bind ${res?.code ?? ""} ` +
        `${t("plugin.telegram.ui.send_bind_to", "to")} ${botHandle}` +
        (res?.deep_link
          ? ` ${t("plugin.telegram.ui.or_open", "or open:")} ${res.deep_link}`
          : "");
      setLinkCodeText(instruction);
      setLinkStatus({
        text: t(
          "plugin.telegram.ui.code_valid_status",
          "One-time link code generated (valid for 15 minutes).",
        ),
        error: false,
      });
    } catch (err) {
      setLinkStatus({
        text: err instanceof Error ? err.message : String(err),
        error: true,
      });
    } finally {
      setGeneratingCode(false);
    }
  };

  const handleConfirmUnlink = async (id: string) => {
    setUnlinkingId(id);
    setLinkStatus({
      text: t("plugin.telegram.ui.unlinking", "Unlinking..."),
      error: false,
    });
    try {
      await ctx.api.request(`${RPC_BASE}/links/${encodeURIComponent(id)}`, {
        method: "DELETE",
      });
      setConfirmUnlinkId(null);
      setLinkStatus({
        text: t("plugin.telegram.ui.unlinked_status", "Telegram account unlinked."),
        error: false,
      });
      await loadStatus();
    } catch (err) {
      setConfirmUnlinkId(null);
      setLinkStatus({
        text: err instanceof Error ? err.message : String(err),
        error: true,
      });
    } finally {
      setUnlinkingId(null);
    }
  };

  const handleSavePrefs = async () => {
    setSavingPrefs(true);
    setPrefsStatus({
      text: t("plugin.telegram.ui.saving", "Saving..."),
      error: false,
    });
    try {
      await ctx.api.request(`${RPC_BASE}/preferences`, {
        method: "PATCH",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify({
          notify_new_mail: notifyNewMail,
          include_ai_summary: includeAiSummary,
          notify_login_alerts: notifyLoginAlerts,
        }),
      });
      setPrefsStatus({
        text: t("plugin.telegram.ui.preferences_saved_status", "Preferences saved."),
        error: false,
      });
    } catch (err) {
      setPrefsStatus({
        text: err instanceof Error ? err.message : String(err),
        error: true,
      });
    } finally {
      setSavingPrefs(false);
    }
  };

  return (
    <div style={ui.stack(16)}>
      <Card>
        <CardHeader>
          <div style={ui.rowBetween}>
          <div style={ui.stack(4)}>
            <CardTitle>
              {t("plugin.telegram.slot.app_title", "Telegram Bot Connection")}
            </CardTitle>
            <CardDescription>
              {loading
                ? t("plugin.telegram.ui.loading", "Loading...")
                : configured
                  ? botUsername
                    ? `${t("plugin.telegram.ui.connected_bot", "Connected bot:")} @${botUsername}`
                    : t("plugin.telegram.ui.bot_running", "Bot is configured and running.")
                  : t(
                      "plugin.telegram.ui.ask_admin_token",
                      "Ask an administrator to configure the Telegram Bot token in Console.",
                    )}
            </CardDescription>
          </div>
          <Badge variant={configured ? "default" : "secondary"}>
            {loading
              ? t("plugin.telegram.ui.loading", "Loading...")
              : configured
                ? t("plugin.telegram.ui.bot_active", "Bot Active")
                : t("plugin.telegram.ui.not_configured", "Not Configured")}
          </Badge>
          </div>
        </CardHeader>
        <CardContent>
          <div style={ui.stack(12)}>
          {links.length === 0 ? (
            <p style={ui.muted}>
              {t(
                "plugin.telegram.ui.no_linked_accounts",
                "No Telegram account linked to this mailbox yet.",
              )}
            </p>
          ) : (
            <div style={ui.stack(8)}>
              {links.map((link) => {
                const idStr = String(link.id);
                const isConfirming = confirmUnlinkId === idStr;
                const isUnlinking = unlinkingId === idStr;
                return (
                  <div
                    key={idStr}
                    style={ui.linkItem}
                  >
                    <div style={{ minWidth: 0 }}>
                      <div style={ui.title}>
                        {link.telegram_username
                          ? `@${link.telegram_username}`
                          : `Chat #${link.telegram_chat_id ?? link.id}`}
                      </div>
                      <div style={ui.muted}>
                        {t("plugin.telegram.ui.chat_id_prefix", "Chat ID:")}{" "}
                        {link.telegram_chat_id ?? "-"}{" "}
                        {link.notify_enabled === false
                          ? t("plugin.telegram.ui.notifications_paused", "(notifications paused)")
                          : t("plugin.telegram.ui.notifications_active", "(notifications active)")}
                      </div>
                    </div>
                    <div style={{ ...ui.rowCenter(), gap: 8, flexShrink: 0 }}>
                      {isConfirming ? (
                        <>
                          <Button
                            type="button"
                            size="sm"
                            variant="destructive"
                            disabled={isUnlinking}
                            onClick={() => void handleConfirmUnlink(idStr)}
                          >
                            {t("plugin.telegram.ui.confirm_unlink", "Confirm Unlink")}
                          </Button>
                          <Button
                            type="button"
                            size="sm"
                            variant="outline"
                            disabled={isUnlinking}
                            onClick={() => setConfirmUnlinkId(null)}
                          >
                            {t("plugin.telegram.ui.cancel", "Cancel")}
                          </Button>
                        </>
                      ) : (
                        <Button
                          type="button"
                          size="sm"
                          variant="outline"
                          onClick={() => setConfirmUnlinkId(idStr)}
                        >
                          {t("plugin.telegram.ui.unlink", "Unlink")}
                        </Button>
                      )}
                    </div>
                  </div>
                );
              })}
            </div>
          )}

          <div style={{ ...ui.rowCenter(), gap: 8 }}>
            <Button
              type="button"
              size="sm"
              disabled={generatingCode || !configured}
              onClick={() => void handleGenerateCode()}
            >
              {t("plugin.telegram.ui.generate_link_code", "Generate Link Code")}
            </Button>
            <Button
              type="button"
              size="sm"
              variant="outline"
              disabled={loading}
              onClick={() => {
                setLinkStatus(null);
                void loadStatus();
              }}
            >
              {t("plugin.telegram.ui.refresh", "Refresh")}
            </Button>
          </div>

          {linkCodeText ? (
            <div style={ui.codeBox}>
              {linkCodeText}
            </div>
          ) : null}

          {linkStatus ? (
            <p style={ui.status(linkStatus.error)}>
              {linkStatus.text}
            </p>
          ) : null}
          </div>
        </CardContent>
      </Card>

      <Card>
        <CardHeader>
          <CardTitle>
            {t("plugin.telegram.ui.notification_preferences", "Notification Preferences")}
          </CardTitle>
        </CardHeader>
        <CardContent>
          <div style={ui.stack(16)}>
          <div style={ui.rowCenter("space-between")}>
            <label htmlFor="tg-pref-new-mail" style={ui.label}>
              {t("plugin.telegram.ui.pref_new_mail", "Notify on new incoming email")}
            </label>
            <Switch
              id="tg-pref-new-mail"
              checked={notifyNewMail}
              onCheckedChange={setNotifyNewMail}
            />
          </div>

          <div style={ui.rowCenter("space-between")}>
            <label htmlFor="tg-pref-ai-summary" style={ui.label}>
              {t(
                "plugin.telegram.ui.pref_ai_summary",
                "Include AI summary in notifications",
              )}
            </label>
            <Switch
              id="tg-pref-ai-summary"
              checked={includeAiSummary}
              onCheckedChange={setIncludeAiSummary}
            />
          </div>

          <div style={ui.rowCenter("space-between")}>
            <label htmlFor="tg-pref-login-alerts" style={ui.label}>
              {t(
                "plugin.telegram.ui.pref_login_alerts",
                "Receive 2FA approvals and login alerts",
              )}
            </label>
            <Switch
              id="tg-pref-login-alerts"
              checked={notifyLoginAlerts}
              onCheckedChange={setNotifyLoginAlerts}
            />
          </div>

          <div style={{ ...ui.rowCenter(), gap: 8, paddingTop: 4 }}>
            <Button
              type="button"
              size="sm"
              disabled={savingPrefs}
              onClick={() => void handleSavePrefs()}
            >
              {t("plugin.telegram.ui.save_preferences", "Save Preferences")}
            </Button>
          </div>

          {prefsStatus ? (
            <p style={ui.status(prefsStatus.error)}>
              {prefsStatus.text}
            </p>
          ) : null}
          </div>
        </CardContent>
      </Card>
    </div>
  );
}
