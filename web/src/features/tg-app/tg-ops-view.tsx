import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import { useTranslation } from "react-i18next";
import {
  Activity,
  AlertTriangle,
  Bell,
  CheckCircle2,
  ChevronDown,
  ChevronUp,
  Clock,
  Cpu,
  Globe,
  HardDrive,
  Lock,
  MailPlus,
  Puzzle,
  RefreshCw,
  Server,
  ShieldAlert,
  ShieldCheck,
} from "lucide-react";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { useApiErrorMessage } from "@/lib/api/use-api-error-message";
import { formatH23DateTime } from "@/lib/format-h23";
import { hapticImpact, hapticSelection, hapticSuccess } from "./telegram-sdk";
import { getTgOpsStatus, TgOpsStatus } from "./tg-app-api";
import { formatFileSize } from "./tg-app-utils";

export interface TgOpsViewProps {
  hasMailboxes: boolean;
  onBindMailbox: () => void;
  onAccessLost?: () => void;
}

type OpsSectionFilter = "all" | "delivery" | "resources" | "system";

function formatAgeSeconds(seconds: number): string {
  if (!Number.isFinite(seconds) || seconds <= 0) return "0s";
  if (seconds < 60) return `${Math.round(seconds)}s`;
  if (seconds < 3600) return `${Math.round(seconds / 60)}m`;
  if (seconds < 86400) return `${(seconds / 3600).toFixed(1)}h`;
  return `${(seconds / 86400).toFixed(1)}d`;
}

function progressTone(pct: number): string {
  if (pct >= 90) return "bg-destructive";
  if (pct >= 78) return "bg-amber-500";
  return "bg-emerald-500";
}

function daysUntil(iso?: string): number | null {
  if (!iso) return null;
  const ts = Date.parse(iso);
  if (Number.isNaN(ts)) return null;
  return Math.ceil((ts - Date.now()) / 86_400_000);
}

export function TgOpsView({
  hasMailboxes,
  onBindMailbox,
  onAccessLost,
}: TgOpsViewProps) {
  const { t } = useTranslation();
  const errorMessage = useApiErrorMessage();

  const [status, setStatus] = useState<TgOpsStatus | null>(null);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState<string | null>(null);
  const [section, setSection] = useState<OpsSectionFilter>("all");
  const [expandedDomains, setExpandedDomains] = useState(false);
  const [expandedCerts, setExpandedCerts] = useState(false);
  const [expandedBackups, setExpandedBackups] = useState(false);
  const [expandedPlugins, setExpandedPlugins] = useState(false);
  const [expandedErrors, setExpandedErrors] = useState(false);

  const callbacks = useRef({ errorMessage, onAccessLost });
  callbacks.current = { errorMessage, onAccessLost };
  const sequence = useRef(0);
  const revoked = useRef(false);
  const mounted = useRef(false);
  const [denied, setDenied] = useState(false);
  const loadStatus = useCallback(async (withHaptic = false) => {
    if (revoked.current) return;
    const request = ++sequence.current;
    setLoading(true);
    try {
      const result = await getTgOpsStatus();
      if (request !== sequence.current || revoked.current) return;
      setStatus(result);
      setError(null);
      if (withHaptic) hapticSuccess();
    } catch (err: unknown) {
      if (!mounted.current) return;
      const { status: code, code: reason } = (err ?? {}) as {
        status?: number;
        code?: string;
      };
      if (
        code === 401 ||
        code === 403 ||
        reason === "TELEGRAM_NOT_CONFIGURED"
      ) {
        revoked.current = true;
        ++sequence.current;
        setStatus(null);
        setDenied(true);
        setLoading(false);
        callbacks.current.onAccessLost?.();
        return;
      }
      if (request === sequence.current)
        setError(callbacks.current.errorMessage(err));
    } finally {
      if (request === sequence.current) setLoading(false);
    }
  }, []);
  useEffect(() => {
    mounted.current = true;
    const refresh = () => {
      if (!document.hidden) void loadStatus();
    };
    const visibility = () => {
      if (document.hidden) {
        ++sequence.current;
        setStatus(null);
        setLoading(true);
      } else refresh();
    };
    refresh();
    const timer = window.setInterval(refresh, 60_000);
    document.addEventListener("visibilitychange", visibility);
    return () => {
      ++sequence.current;
      mounted.current = false;
      window.clearInterval(timer);
      document.removeEventListener("visibilitychange", visibility);
    };
  }, [loadStatus]);
  const services = useMemo(
    () =>
      Object.entries(status?.service_health ?? {}).sort(([a], [b]) =>
        a.localeCompare(b),
      ),
    [status?.service_health],
  );

  const isHealthyValue = (val: string) => {
    const low = val.toLowerCase();
    if (low === "ok" || low === "healthy" || /^\d+ active$/.test(low))
      return true;
    const outboxMatch = val
      .trim()
      .match(/^(\d+)\s+failed,\s+(\d+)\s+pending$/i);
    if (outboxMatch) return Number(outboxMatch[1]) === 0;
    return false;
  };

  const localizeServiceName = (name: string) => {
    switch (name) {
      case "database":
        return t("tg_app.ops_svc_database", { defaultValue: "数据库" });
      case "gateway":
        return t("tg_app.ops_svc_gateway", { defaultValue: "网关服务" });
      case "plugin_host":
        return t("tg_app.ops_svc_plugin_host", { defaultValue: "插件宿主" });
      case "agent":
        return t("tg_app.ops_svc_agent", { defaultValue: "系统代理" });
      case "postfix":
        return "Postfix (SMTP)";
      case "dovecot":
        return "Dovecot (IMAP)";
      case "caddy":
        return "Caddy (HTTPS)";
      case "rspamd":
        return "Rspamd";
      case "opendkim":
        return "OpenDKIM";
      case "nsd":
        return "NSD (DNS)";
      case "domains":
        return t("tg_app.ops_svc_domains", { defaultValue: "域名服务" });
      case "mailboxes":
        return t("tg_app.ops_svc_mailboxes", { defaultValue: "邮箱服务" });
      case "outbox":
        return t("tg_app.ops_svc_outbox", { defaultValue: "异步事件队列" });
      case "postfix_queue":
        return t("tg_app.ops_svc_postfix_queue", {
          defaultValue: "Postfix 投递队列",
        });
      default:
        return name;
    }
  };

  const localizeServiceValue = (val: string) => {
    const trimmed = val.trim();
    const low = trimmed.toLowerCase();
    if (low === "ok") {
      return t("tg_app.ops_val_ok", { defaultValue: "正常" });
    }
    if (low === "healthy") {
      return t("tg_app.ops_val_healthy", { defaultValue: "健康" });
    }
    if (low === "degraded") {
      return t("tg_app.ops_val_degraded", { defaultValue: "异常" });
    }
    const activeMatch = trimmed.match(/^(\d+)\s+active$/i);
    if (activeMatch) {
      return t("tg_app.ops_val_active_count", {
        count: Number(activeMatch[1]),
        defaultValue: `${activeMatch[1]} 个活跃`,
      });
    }
    const outboxMatch = trimmed.match(/^(\d+)\s+failed,\s+(\d+)\s+pending$/i);
    if (outboxMatch) {
      return t("tg_app.ops_val_outbox_counts", {
        failed: Number(outboxMatch[1]),
        pending: Number(outboxMatch[2]),
        defaultValue: `${outboxMatch[1]} 失败 / ${outboxMatch[2]} 待处理`,
      });
    }
    return t("tg_app.ops_backup_unknown", { defaultValue: "未知" });
  };

  const localizeBackupState = (raw: string) => {
    const trimmed = (raw || "").trim();
    const low = trimmed.toLowerCase();
    if (!trimmed || low === "none") {
      return t("tg_app.ops_no_backup", { defaultValue: "暂无记录" });
    }
    if (low === "unknown") {
      return t("tg_app.ops_backup_unknown", { defaultValue: "未知" });
    }
    const mapState = (s: string) => {
      switch (s.toLowerCase()) {
        case "success":
          return t("tg_app.ops_backup_success", { defaultValue: "成功" });
        case "failed":
        case "error":
          return t("tg_app.ops_backup_failed", { defaultValue: "失败" });
        case "running":
        case "in_progress":
          return t("tg_app.ops_backup_running", { defaultValue: "进行中" });
        case "uploaded":
          return t("tg_app.ops_backup_uploaded", {
            defaultValue: "已上传异地",
          });
        case "skipped":
          return t("tg_app.ops_backup_skipped", { defaultValue: "已跳过" });
        default:
          return t("tg_app.ops_backup_unknown", { defaultValue: "未知" });
      }
    };
    const m = trimmed.match(/^([^(]+?)\s*\(([^)]+)\)$/);
    if (m) {
      return `${mapState(m[1].trim())}（${mapState(m[2].trim())}）`;
    }
    return mapState(trimmed);
  };

  const localizeDomainStatus = (raw: string) => {
    switch ((raw || "").toLowerCase()) {
      case "active":
        return t("tg_app.ops_dom_active", { defaultValue: "正常" });
      case "pending_dns":
        return t("tg_app.ops_dom_pending_dns", { defaultValue: "待验证 DNS" });
      case "failed":
        return t("tg_app.ops_dom_failed", { defaultValue: "异常" });
      case "disabled":
        return t("tg_app.ops_dom_disabled", { defaultValue: "已停用" });
      default:
        return raw;
    }
  };

  const localizeCertStatus = (raw: string) => {
    switch ((raw || "").toLowerCase()) {
      case "active":
        return t("tg_app.ops_cert_active", { defaultValue: "有效" });
      case "expiring":
        return t("tg_app.ops_cert_expiring", { defaultValue: "即将到期" });
      case "expired":
        return t("tg_app.ops_cert_expired", { defaultValue: "已过期" });
      case "error":
        return t("tg_app.ops_cert_error", { defaultValue: "异常" });
      case "pending":
        return t("tg_app.ops_cert_pending", { defaultValue: "签发中" });
      default:
        return raw;
    }
  };

  const hasResources =
    status != null &&
    (typeof status.domains === "number" ||
      typeof status.mailboxes === "number" ||
      typeof status.aliases === "number" ||
      typeof status.admins === "number");

  const delivery = status?.delivery_24h;
  const deliveryTotal = (delivery?.sent ?? 0) + (delivery?.bounced ?? 0);
  const deliverySuccessPct =
    delivery && deliveryTotal > 0 && delivery.unassigned !== undefined
      ? Number(((100 * delivery.sent) / deliveryTotal).toFixed(1))
      : null;
  const storageUsed = status?.mailbox_limited_bytes;
  const storageQuota = status?.mailbox_quota_bytes ?? 0;
  const unknownUsage = (status?.mailbox_usage_unknown ?? 0) > 0;
  const storagePct =
    storageQuota > 0 && storageUsed !== undefined && !unknownUsage
      ? (100 * storageUsed) / storageQuota
      : null;
  const observed = status?.observed_at ?? status?.checked_at;
  const timezone = Intl.DateTimeFormat().resolvedOptions().timeZone;
  const unknown = t("tg_app.ops_backup_unknown", { defaultValue: "未知" });
  const queueAvailable = status?.queue?.available === true;
  const unavailable = Object.entries(status?.sources ?? {}).filter(
    ([, ok]) => !ok,
  );
  const reasons: Record<string, string> = {
    timeout: t("tg_app.ops_timeout", { defaultValue: "操作超时" }),
    storage: t("tg_app.ops_storage_error", { defaultValue: "存储空间不足" }),
    denied: t("tg_app.ops_denied", { defaultValue: "访问被拒绝" }),
    network: t("tg_app.ops_network", { defaultValue: "网络连接失败" }),
  };
  const reasonLabel = (code: string) =>
    Object.hasOwn(reasons, code)
      ? reasons[code]
      : t("tg_app.ops_other", { defaultValue: "请在控制台复核失败原因" });
  const sourceNames: Record<string, string> = {
    queue: t("tg_app.ops_queue_depth"),
    host: t("tg_app.ops_host_resources"),
    config: t("tg_app.ops_config_sync"),
    certificates: t("tg_app.ops_tls_certs"),
    certificate_inventory: t("tg_app.ops_inventory"),
    backups: t("tg_app.ops_last_backup"),
    alerts: t("tg_app.ops_alerts"),
    plugins: t("tg_app.ops_plugins_title"),
    domains: t("tg_app.ops_svc_domains"),
    mailboxes: t("tg_app.ops_svc_mailboxes"),
    resources: t("tg_app.ops_resources"),
    outbox: t("tg_app.ops_svc_outbox"),
    delivery: t("tg_app.ops_delivery_24h"),
  };
  const preview = (shown: number, total?: number) =>
    total !== undefined && shown < total ? (
      <p className="mt-1 text-xs text-muted-foreground">
        {t("tg_app.ops_preview", {
          shown,
          total,
          defaultValue: `已显示 ${shown} / 共 ${total}`,
        })}
      </p>
    ) : null;
  const alertTitle = (kind: string) => {
    switch (kind) {
      case "plugin_incompatible":
        return t("tg_app.ops_plugin");
      case "hook_stage_safe_mode":
        return t("tg_app.ops_hook");
      case "queue_pressure":
        return t("tg_app.ops_pressure");
      default:
        return t(`tg_app.ops_alert.${kind}`, {
          defaultValue: t("tg_app.ops_alerts"),
        });
    }
  };
  const firingAlerts = (status?.alerts?.items ?? []).filter(
    (a) => a.state === "firing",
  );
  const firingCount = status?.alerts?.firing_count ?? firingAlerts.length;
  const resolvedAlerts = (status?.alerts?.items ?? []).filter(
    (a) => a.state === "resolved",
  );
  const resolvedCount = status?.alerts?.resolved_count;

  const showDelivery = section === "all" || section === "delivery";
  const showResources = section === "all" || section === "resources";
  const showSystem = section === "all" || section === "system";

  const filterTabs: { id: OpsSectionFilter; label: string }[] = [
    { id: "all", label: t("tg_app.ops_tab_all", { defaultValue: "全部" }) },
    {
      id: "delivery",
      label: t("tg_app.ops_tab_delivery", { defaultValue: "投递" }),
    },
    {
      id: "resources",
      label: t("tg_app.ops_tab_resources", { defaultValue: "资源" }),
    },
    {
      id: "system",
      label: t("tg_app.ops_tab_system", { defaultValue: "系统" }),
    },
  ];

  if (denied)
    return (
      <p className="p-4" role="alert">
        {t("tg_app.ops_access_lost")}
      </p>
    );
  return (
    <div className="space-y-3 p-3 pb-6">
      <div className="flex items-center justify-between">
        <div className="flex items-center gap-2">
          <Activity className="h-4 w-4 text-[var(--tg-theme-link-color,hsl(var(--primary)))]" />
          <h2 className="text-sm font-semibold">
            {t("tg_app.ops_title", { defaultValue: "平台运维状态（只读）" })}
          </h2>
        </div>
        <Button
          type="button"
          size="sm"
          variant="outline"
          disabled={loading}
          className="min-h-10 rounded-lg text-xs"
          onClick={() => {
            hapticImpact("light");
            void loadStatus(true);
          }}
        >
          <RefreshCw
            className={`mr-1.5 h-3.5 w-3.5 ${loading ? "motion-safe:animate-spin" : ""}`}
          />
          {t("tg_app.refresh", { defaultValue: "刷新" })}
        </Button>
      </div>

      <div
        role="status"
        className="flex items-center gap-1 text-xs text-muted-foreground"
      >
        <Clock className="h-3 w-3" />
        {loading
          ? t("tg_app.ops_refreshing", { defaultValue: "正在获取运维状态…" })
          : null}
        {observed &&
          t("tg_app.ops_checked_at", {
            time: formatH23DateTime(observed) + " " + timezone,
            defaultValue: `更新于 ${formatH23DateTime(observed)} ${timezone}`,
          })}
      </div>
      {/* Section filter pills */}
      <div className="grid grid-cols-4 gap-1 rounded-xl bg-muted/50 p-1">
        {filterTabs.map((tab) => {
          const active = section === tab.id;
          return (
            <button
              key={tab.id}
              aria-pressed={active}
              type="button"
              onClick={() => {
                hapticSelection();
                setSection(tab.id);
              }}
              className={`min-h-10 rounded-lg py-1.5 text-xs font-medium transition-colors ${
                active
                  ? "bg-[var(--tg-theme-section-bg-color,hsl(var(--card)))] text-foreground shadow-sm"
                  : "text-[var(--tg-theme-hint-color,hsl(var(--muted-foreground)))]"
              }`}
            >
              {tab.label}
            </button>
          );
        })}
      </div>

      {error && (
        <div
          role="alert"
          className="flex items-center gap-2 rounded-2xl bg-destructive/10 p-3 text-xs text-destructive"
        >
          <ShieldAlert className="h-4 w-4 shrink-0" />
          <span>
            {error}{" "}
            {status &&
              t("tg_app.ops_stale", {
                defaultValue: "正在显示上次成功读取的内容",
              })}
          </span>
        </div>
      )}

      {loading && !status ? (
        <div className="space-y-2.5">
          <div className="h-14 motion-safe:animate-pulse rounded-2xl bg-[var(--tg-theme-section-bg-color,hsl(var(--card)))]" />
          <div className="grid grid-cols-2 gap-2.5">
            <div className="h-20 motion-safe:animate-pulse rounded-2xl bg-[var(--tg-theme-section-bg-color,hsl(var(--card)))]" />
            <div className="h-20 motion-safe:animate-pulse rounded-2xl bg-[var(--tg-theme-section-bg-color,hsl(var(--card)))]" />
          </div>
          <div className="h-32 motion-safe:animate-pulse rounded-2xl bg-[var(--tg-theme-section-bg-color,hsl(var(--card)))]" />
        </div>
      ) : status ? (
        <>
          {/* Safe mode banner */}
          {status.safe_mode && (
            <div className="flex items-center gap-2 rounded-2xl border border-amber-500/40 bg-amber-500/10 p-3 text-xs text-amber-700 dark:text-amber-300">
              <AlertTriangle className="h-4 w-4 shrink-0" />
              <span>
                {t("tg_app.ops_safe_mode_active", {
                  defaultValue: "安全模式已开启：外部扩展贡献已暂停",
                })}
              </span>
            </div>
          )}

          {unavailable.length > 0 && (
            <p
              role="status"
              className="rounded-xl border p-3 text-xs text-muted-foreground"
            >
              {t("tg_app.ops_unavailable", {
                sources: unavailable
                  .map(([key]) => sourceNames[key] ?? unknown)
                  .join(" / "),
                defaultValue: "部分状态未采集",
              })}
            </p>
          )}
          {/* Alerts & Readiness Summary */}
          <div
            className={`rounded-2xl border p-3.5 ${
              firingCount > 0
                ? "border-destructive/40 bg-destructive/5"
                : "border-border/60 bg-[var(--tg-theme-section-bg-color,hsl(var(--card)))]"
            }`}
          >
            <div className="flex items-center justify-between gap-2">
              <div className="flex items-center gap-2 text-xs font-medium">
                {!status.alerts ? (
                  <>
                    <AlertTriangle className="size-4" />
                    {t("tg_app.ops_alerts_unknown", {
                      defaultValue: "告警状态未知",
                    })}
                  </>
                ) : firingCount > 0 ? (
                  <>
                    <Bell className="h-4 w-4 text-destructive" />
                    <span className="text-destructive">
                      {t("tg_app.ops_alerts_firing", {
                        count: firingCount,
                        defaultValue: `${firingCount} 条活跃告警`,
                      })}
                    </span>
                  </>
                ) : (
                  <>
                    <ShieldCheck className="h-4 w-4 text-emerald-500" />
                    <span>
                      {t("tg_app.ops_alerts_clear", {
                        defaultValue: "无活跃告警",
                      })}
                    </span>
                  </>
                )}
              </div>
              {status.config_status?.available && (
                <Badge
                  variant={
                    status.config_status.converged ? "secondary" : "destructive"
                  }
                  className="rounded-full px-2 py-0.5 text-[10px]"
                >
                  {status.config_status.converged
                    ? t("tg_app.ops_cfg_converged", {
                        defaultValue: "配置已收敛",
                      })
                    : t("tg_app.ops_cfg_drifted", {
                        defaultValue: "配置未同步",
                      })}
                </Badge>
              )}
            </div>

            {status.readiness?.evaluated && (
              <div className="mt-2.5 flex flex-wrap gap-1.5">
                <Badge
                  variant={
                    status.readiness.process_up ? "secondary" : "destructive"
                  }
                  className="gap-1 rounded-full px-2 py-0.5 text-[10px]"
                >
                  {status.readiness.process_up && (
                    <CheckCircle2 className="h-2.5 w-2.5 text-emerald-500" />
                  )}
                  {t("tg_app.ops_ready_process", { defaultValue: "进程就绪" })}
                </Badge>
                <Badge
                  variant={
                    status.readiness.mail_ready ? "secondary" : "destructive"
                  }
                  className="gap-1 rounded-full px-2 py-0.5 text-[10px]"
                >
                  {status.readiness.mail_ready && (
                    <CheckCircle2 className="h-2.5 w-2.5 text-emerald-500" />
                  )}
                  {t("tg_app.ops_ready_mail", { defaultValue: "邮件就绪" })}
                </Badge>
                <Badge
                  variant={
                    status.readiness.config_converged
                      ? "secondary"
                      : "destructive"
                  }
                  className="gap-1 rounded-full px-2 py-0.5 text-[10px]"
                >
                  {status.readiness.config_converged && (
                    <CheckCircle2 className="h-2.5 w-2.5 text-emerald-500" />
                  )}
                  {t("tg_app.ops_ready_config", { defaultValue: "配置收敛" })}
                </Badge>
              </div>
            )}

            {firingAlerts.length > 0 && (
              <div className="mt-2.5 space-y-1.5 border-t border-destructive/20 pt-2">
                {preview(firingAlerts.length, firingCount)}
                {firingAlerts.map((alert) => (
                  <div
                    key={alert.alert_key}
                    className="flex flex-wrap items-start justify-between gap-2 text-[11px]"
                  >
                    <div className="min-w-0">
                      <div className="break-words font-medium text-destructive">
                        {alertTitle(alert.kind)}
                      </div>
                      <div className="break-words text-[10px] text-[var(--tg-theme-hint-color,hsl(var(--muted-foreground)))]">
                        {alert.alert_key.startsWith(alert.kind + ":") &&
                        /^[a-zA-Z0-9_.:-]{1,96}$/.test(alert.alert_key) &&
                        [
                          "plugin_incompatible",
                          "hook_stage_safe_mode",
                        ].includes(alert.kind)
                          ? alert.alert_key.slice(alert.kind.length + 1)
                          : null}{" "}
                        {t("tg_app.ops_review")}
                      </div>
                    </div>
                    <span className="shrink-0 text-[10px] text-[var(--tg-theme-hint-color,hsl(var(--muted-foreground)))]">
                      {t("tg_app.ops_seen")}{" "}
                      {formatH23DateTime(alert.last_seen_at)}
                      {Date.now() - Date.parse(alert.last_seen_at) >=
                        86400000 && (
                        <strong className="block text-amber-600">
                          {t("tg_app.ops_old_alert")}
                        </strong>
                      )}
                    </span>
                  </div>
                ))}
              </div>
            )}
          </div>

          {(resolvedCount ?? resolvedAlerts.length) > 0 && (
            <section
              aria-label={t("tg_app.ops_recently_resolved")}
              className="space-y-1.5 rounded-2xl border border-border/60 bg-[var(--tg-theme-section-bg-color,hsl(var(--card)))] p-3.5"
            >
              <h3 className="flex items-center gap-1.5 text-xs font-medium">
                <CheckCircle2 className="size-4 text-emerald-500" />
                {t("tg_app.ops_recently_resolved")}
              </h3>
              {preview(resolvedAlerts.length, resolvedCount)}
              {resolvedAlerts.map((alert) => (
                <div
                  key={alert.alert_key}
                  className="flex flex-wrap items-baseline justify-between gap-x-2 text-[11px]"
                >
                  <span>
                    {t(`tg_app.ops_resolved.${alert.kind}`, {
                      defaultValue: alertTitle(alert.kind),
                    })}
                  </span>
                  <span className="text-[10px] text-muted-foreground">
                    {alert.resolved_at
                      ? formatH23DateTime(alert.resolved_at)
                      : unknown}
                  </span>
                </div>
              ))}
            </section>
          )}

          {/* Delivery & Queue */}
          {showDelivery && (
            <>
              <div className="grid grid-cols-2 gap-2.5">
                <div className="rounded-2xl border border-border/60 bg-[var(--tg-theme-section-bg-color,hsl(var(--card)))] p-3.5">
                  <div className="text-[11px] text-[var(--tg-theme-hint-color,hsl(var(--muted-foreground)))]">
                    {t("tg_app.ops_queue_depth", {
                      defaultValue: "邮件队列深度",
                    })}
                  </div>
                  <div className="mt-1 flex items-baseline gap-1.5">
                    <span className="text-2xl font-semibold tabular-nums">
                      {queueAvailable
                        ? (status.queue_depth ?? unknown)
                        : unknown}
                    </span>
                    {status.queue?.truncated && (
                      <span className="text-[10px] text-amber-500">+</span>
                    )}
                  </div>
                  {status.queue?.available && (
                    <div className="mt-1 flex flex-wrap gap-2 text-[10px] text-[var(--tg-theme-hint-color,hsl(var(--muted-foreground)))]">
                      <span>
                        {t("tg_app.ops_queue_active", {
                          count: status.queue.active ?? 0,
                          defaultValue: `活跃 ${status.queue.active ?? 0}`,
                        })}
                      </span>
                      {(status.queue.hold ?? 0) > 0 && (
                        <span>
                          {t("tg_app.ops_queue_hold", {
                            count: status.queue.hold ?? 0,
                            defaultValue: `挂起 ${status.queue.hold ?? 0}`,
                          })}
                        </span>
                      )}
                    </div>
                  )}
                </div>
                <div className="rounded-2xl border border-border/60 bg-[var(--tg-theme-section-bg-color,hsl(var(--card)))] p-3.5">
                  <div className="text-[11px] text-[var(--tg-theme-hint-color,hsl(var(--muted-foreground)))]">
                    {t("tg_app.ops_deferred", { defaultValue: "延迟投递" })}
                  </div>
                  <div
                    className={`mt-1 text-2xl font-semibold tabular-nums ${
                      (status.deferred_count ?? 0) > 0 ? "text-amber-500" : ""
                    }`}
                  >
                    {queueAvailable
                      ? (status.deferred_count ?? unknown)
                      : unknown}
                  </div>
                  {(status.queue?.oldest_age_seconds ?? 0) > 0 && (
                    <div className="mt-1 text-[10px] text-[var(--tg-theme-hint-color,hsl(var(--muted-foreground)))]">
                      {t("tg_app.ops_queue_oldest", {
                        age: formatAgeSeconds(
                          status.queue?.oldest_age_seconds ?? 0,
                        ),
                        defaultValue: `最长积压 ${formatAgeSeconds(status.queue?.oldest_age_seconds ?? 0)}`,
                      })}
                    </div>
                  )}
                </div>
              </div>

              {status.delivery_24h && (
                <div className="rounded-2xl border border-border/60 bg-[var(--tg-theme-section-bg-color,hsl(var(--card)))] p-3.5">
                  <div className="mb-2 flex items-center justify-between">
                    <span className="text-[11px] font-medium text-[var(--tg-theme-hint-color,hsl(var(--muted-foreground)))]">
                      {t("tg_app.ops_delivery_24h", {
                        defaultValue: "24 小时投递统计",
                      })}
                    </span>
                    {deliverySuccessPct !== null && (
                      <span className="text-[11px] font-medium tabular-nums text-emerald-600 dark:text-emerald-400">
                        {t("tg_app.ops_delivery_rate", {
                          pct: deliverySuccessPct,
                          defaultValue: `最终成功率 ${deliverySuccessPct}%`,
                        })}
                      </span>
                    )}
                  </div>
                  <div className="grid grid-cols-3 gap-2 text-center">
                    <div className="rounded-xl bg-muted/40 px-2 py-2">
                      <div className="text-[11px] text-[var(--tg-theme-hint-color,hsl(var(--muted-foreground)))]">
                        {t("tg_app.ops_delivery_sent", {
                          defaultValue: "已投递",
                        })}
                      </div>
                      <div className="mt-0.5 text-lg font-semibold tabular-nums text-emerald-600 dark:text-emerald-400">
                        {status.delivery_24h.sent}
                      </div>
                    </div>
                    <div className="rounded-xl bg-muted/40 px-2 py-2">
                      <div className="text-[11px] text-[var(--tg-theme-hint-color,hsl(var(--muted-foreground)))]">
                        {t("tg_app.ops_delivery_deferred", {
                          defaultValue: "延期重试",
                        })}
                      </div>
                      <div
                        className={`mt-0.5 text-lg font-semibold tabular-nums ${
                          status.delivery_24h.deferred > 0
                            ? "text-amber-500"
                            : ""
                        }`}
                      >
                        {status.delivery_24h.deferred}
                      </div>
                    </div>
                    <div className="rounded-xl bg-muted/40 px-2 py-2">
                      <div className="text-[11px] text-[var(--tg-theme-hint-color,hsl(var(--muted-foreground)))]">
                        {t("tg_app.ops_delivery_bounced", {
                          defaultValue: "退信失败",
                        })}
                      </div>
                      <div
                        className={`mt-0.5 text-lg font-semibold tabular-nums ${
                          status.delivery_24h.bounced > 0
                            ? "text-destructive"
                            : ""
                        }`}
                      >
                        {status.delivery_24h.bounced}
                      </div>
                    </div>
                  </div>

                  {delivery?.unassigned !== undefined && (
                    <p className="mt-2 text-xs text-muted-foreground">
                      {t("tg_app.ops_events", {
                        unassigned: delivery.unassigned,
                        attempts: delivery.deferred_attempts ?? 0,
                      })}
                    </p>
                  )}
                  {status.recent_delivery_errors &&
                    status.recent_delivery_errors.length > 0 && (
                      <div className="mt-2.5 border-t border-border/50 pt-2">
                        <button
                          type="button"
                          aria-expanded={expandedErrors}
                          aria-controls={
                            expandedErrors ? "ops-Errors" : undefined
                          }
                          onClick={() => setExpandedErrors((v) => !v)}
                          className="min-h-10 flex w-full items-center justify-between text-[11px] font-medium text-[var(--tg-theme-link-color,hsl(var(--primary)))]"
                        >
                          <span>
                            {t("tg_app.ops_recent_delivery_errors", {
                              count: status.recent_delivery_errors.length,
                              defaultValue: `最近异常投递 (${status.recent_delivery_errors.length})`,
                            })}
                          </span>
                          {expandedErrors ? (
                            <ChevronUp className="h-3.5 w-3.5" />
                          ) : (
                            <ChevronDown className="h-3.5 w-3.5" />
                          )}
                        </button>
                        {expandedErrors && (
                          <div
                            id="ops-Errors"
                            className="mt-2 divide-y divide-border/40"
                          >
                            {status.recent_delivery_errors.map((errItem, i) => (
                              <div
                                key={`${errItem.occurred_at}-${i}`}
                                className="flex items-center justify-between gap-2 py-1.5 text-[11px]"
                              >
                                <div className="min-w-0">
                                  <span className="font-medium">
                                    {errItem.recipient_domain || unknown}
                                  </span>
                                  {errItem.dsn && (
                                    <span className="ml-1.5 text-[10px] text-[var(--tg-theme-hint-color,hsl(var(--muted-foreground)))]">
                                      DSN {errItem.dsn}
                                    </span>
                                  )}
                                </div>
                                <div className="flex shrink-0 items-center gap-1.5">
                                  <Badge
                                    variant={
                                      errItem.status === "bounced" ||
                                      errItem.status === "expired"
                                        ? "destructive"
                                        : "secondary"
                                    }
                                    className="rounded-full px-1.5 py-0 text-[10px]"
                                  >
                                    {errItem.status === "deferred"
                                      ? t("tg_app.ops_delivery_deferred")
                                      : errItem.status === "expired"
                                        ? t("tg_app.ops_delivery_expired")
                                        : t("tg_app.ops_delivery_bounced")}
                                  </Badge>
                                  <span className="text-[10px] text-[var(--tg-theme-hint-color,hsl(var(--muted-foreground)))]">
                                    {formatH23DateTime(errItem.occurred_at)}
                                  </span>
                                </div>
                              </div>
                            ))}
                          </div>
                        )}
                      </div>
                    )}
                </div>
              )}
            </>
          )}

          {/* Resources & Domains */}
          {showResources && (
            <>
              {hasResources && (
                <div className="rounded-2xl border border-border/60 bg-[var(--tg-theme-section-bg-color,hsl(var(--card)))] p-3.5">
                  <div className="mb-2 flex items-center gap-1.5 text-[11px] font-medium text-[var(--tg-theme-hint-color,hsl(var(--muted-foreground)))]">
                    <Globe className="h-3.5 w-3.5" />
                    <span>
                      {t("tg_app.ops_resources", {
                        defaultValue: "平台资源概览",
                      })}
                    </span>
                  </div>
                  <div className="grid grid-cols-2 gap-x-4 gap-y-2 text-xs">
                    {typeof status.domains === "number" && (
                      <div className="flex items-center justify-between">
                        <span className="text-[var(--tg-theme-hint-color,hsl(var(--muted-foreground)))]">
                          {t("tg_app.ops_res_domains", {
                            defaultValue: "域名",
                          })}
                        </span>
                        <span className="font-semibold tabular-nums">
                          {status.domains}
                        </span>
                      </div>
                    )}
                    {typeof status.mailboxes === "number" && (
                      <div className="flex items-center justify-between">
                        <span className="text-[var(--tg-theme-hint-color,hsl(var(--muted-foreground)))]">
                          {t("tg_app.ops_res_mailboxes", {
                            defaultValue: "活跃邮箱",
                          })}
                        </span>
                        <span className="font-semibold tabular-nums">
                          {status.mailboxes}
                          {typeof status.mailboxes_total === "number" &&
                            status.mailboxes_total > status.mailboxes && (
                              <span className="ml-0.5 text-[10px] font-normal text-[var(--tg-theme-hint-color,hsl(var(--muted-foreground)))]">
                                /{status.mailboxes_total}
                              </span>
                            )}
                        </span>
                      </div>
                    )}
                    {typeof status.aliases === "number" && (
                      <div className="flex items-center justify-between">
                        <span className="text-[var(--tg-theme-hint-color,hsl(var(--muted-foreground)))]">
                          {t("tg_app.ops_res_aliases", {
                            defaultValue: "别名",
                          })}
                        </span>
                        <span className="font-semibold tabular-nums">
                          {status.aliases}
                        </span>
                      </div>
                    )}
                    {typeof status.admins === "number" && (
                      <div className="flex items-center justify-between">
                        <span className="text-[var(--tg-theme-hint-color,hsl(var(--muted-foreground)))]">
                          {t("tg_app.ops_res_admins", {
                            defaultValue: "管理员",
                          })}
                        </span>
                        <span className="font-semibold tabular-nums">
                          {status.admins}
                        </span>
                      </div>
                    )}
                    {typeof status.mailbox_storage_bytes === "number" && (
                      <div className="flex items-center justify-between">
                        <span className="text-[var(--tg-theme-hint-color,hsl(var(--muted-foreground)))]">
                          {t("tg_app.ops_res_storage", {
                            defaultValue: "邮箱已用空间",
                          })}
                        </span>
                        <span className="font-semibold tabular-nums">
                          {formatFileSize(status.mailbox_storage_bytes)}
                        </span>
                      </div>
                    )}
                    {typeof (status.own_bindings ?? status.tg_bindings) ===
                      "number" && (
                      <div className="flex items-center justify-between">
                        <span className="text-[var(--tg-theme-hint-color,hsl(var(--muted-foreground)))]">
                          {t("tg_app.ops_res_tg_bindings", {
                            defaultValue: "Telegram 绑定",
                          })}
                        </span>
                        <span className="font-semibold tabular-nums">
                          {status.own_bindings ?? status.tg_bindings}
                        </span>
                      </div>
                    )}
                  </div>

                  {typeof status.mailbox_storage_bytes === "number" && (
                    <div className="mt-3 space-y-1 text-xs">
                      {status.mailbox_unlimited !== undefined && (
                        <p>
                          {t("tg_app.ops_quota_details", {
                            unlimited: status.mailbox_unlimited,
                            zero: status.mailbox_zero_quota ?? 0,
                            over: unknownUsage
                              ? unknown
                              : (status.mailbox_over_quota ?? 0),
                          })}
                        </p>
                      )}
                      {unknownUsage && (
                        <p className="text-amber-600">
                          {t("tg_app.ops_usage_unknown", {
                            count: status.mailbox_usage_unknown,
                          })}
                        </p>
                      )}
                    </div>
                  )}
                  {storagePct !== null && storageUsed !== undefined && (
                    <div className="mt-3 space-y-1">
                      <div className="flex items-center justify-between text-[10px] text-[var(--tg-theme-hint-color,hsl(var(--muted-foreground)))]">
                        <span>
                          {t("tg_app.ops_quota_usage", {
                            defaultValue: "有限额邮箱使用率",
                          })}
                        </span>
                        <span className="tabular-nums">
                          {formatFileSize(storageUsed)} /{" "}
                          {formatFileSize(storageQuota)} (
                          {storagePct > 0 && storagePct < 0.01
                            ? "<0.01"
                            : Number(storagePct.toFixed(2))}
                          %)
                        </span>
                      </div>
                      <div className="h-1.5 w-full overflow-hidden rounded-full bg-muted">
                        <div
                          className={`h-full rounded-full transition-all ${progressTone(storagePct)}`}
                          style={{ width: `${Math.min(100, storagePct)}%` }}
                        />
                      </div>
                    </div>
                  )}

                  {status.domain_list && status.domain_list.length > 0 && (
                    <div className="mt-3 border-t border-border/50 pt-2">
                      <button
                        type="button"
                        aria-expanded={expandedDomains}
                        aria-controls={
                          expandedDomains ? "ops-Domains" : undefined
                        }
                        onClick={() => setExpandedDomains((v) => !v)}
                        className="min-h-10 flex w-full items-center justify-between text-[11px] font-medium text-[var(--tg-theme-link-color,hsl(var(--primary)))]"
                      >
                        <span>
                          {t("tg_app.ops_domain_breakdown", {
                            count: status.domain_list.length,
                            defaultValue: `域名分布详情 (${status.domain_list.length})`,
                          })}
                        </span>
                        {expandedDomains ? (
                          <ChevronUp className="h-3.5 w-3.5" />
                        ) : (
                          <ChevronDown className="h-3.5 w-3.5" />
                        )}
                      </button>
                      {expandedDomains && (
                        <div
                          id="ops-Domains"
                          className="mt-2 divide-y divide-border/40"
                        >
                          {preview(status.domain_list.length, status.domains)}
                          {status.domain_list.map((dom) => (
                            <div
                              key={dom.fqdn}
                              className="flex items-center justify-between gap-2 py-1.5 text-[11px]"
                            >
                              <div className="min-w-0">
                                <div className="truncate font-medium">
                                  {dom.fqdn}
                                </div>
                                <div className="text-[10px] text-[var(--tg-theme-hint-color,hsl(var(--muted-foreground)))]">
                                  {t("tg_app.ops_domain_meta", {
                                    count: dom.mailbox_count,
                                    size: formatFileSize(dom.bytes_used),
                                    defaultValue: `${dom.mailbox_count} 邮箱 · ${formatFileSize(dom.bytes_used)}`,
                                  })}
                                </div>
                              </div>
                              <Badge
                                variant={
                                  dom.status === "active"
                                    ? "secondary"
                                    : "destructive"
                                }
                                className="shrink-0 rounded-full px-2 py-0 text-[10px]"
                              >
                                {localizeDomainStatus(dom.status)}
                              </Badge>
                            </div>
                          ))}
                        </div>
                      )}
                    </div>
                  )}
                </div>
              )}

              {/* Host Resources (Memory & Disk) */}
              {status.host?.available && (
                <div className="rounded-2xl border border-border/60 bg-[var(--tg-theme-section-bg-color,hsl(var(--card)))] p-3.5">
                  <div className="mb-2.5 flex items-center justify-between">
                    <div className="flex items-center gap-1.5 text-[11px] font-medium text-[var(--tg-theme-hint-color,hsl(var(--muted-foreground)))]">
                      <Cpu className="h-3.5 w-3.5" />
                      <span>
                        {t("tg_app.ops_host_resources", {
                          defaultValue: "主机资源监控",
                        })}
                      </span>
                    </div>
                    {status.host.compose_mode && (
                      <Badge
                        variant="secondary"
                        className="rounded-full px-2 py-0 text-[10px]"
                      >
                        Docker Compose
                      </Badge>
                    )}
                  </div>
                  <div className="space-y-2.5">
                    {typeof status.host.memory_total_bytes === "number" &&
                      status.host.memory_total_bytes > 0 && (
                        <div className="space-y-1">
                          <div className="flex items-center justify-between text-[11px]">
                            <span className="text-[var(--tg-theme-hint-color,hsl(var(--muted-foreground)))]">
                              {t("tg_app.ops_host_memory", {
                                defaultValue: "内存使用",
                              })}
                            </span>
                            <span className="font-medium tabular-nums">
                              {formatFileSize(
                                status.host.memory_used_bytes ?? 0,
                              )}{" "}
                              / {formatFileSize(status.host.memory_total_bytes)}{" "}
                              (
                              {Math.round(status.host.memory_used_percent ?? 0)}
                              %)
                            </span>
                          </div>
                          <div className="h-1.5 w-full overflow-hidden rounded-full bg-muted">
                            <div
                              className={`h-full rounded-full ${progressTone(
                                status.host.memory_used_percent ?? 0,
                              )}`}
                              style={{
                                width: `${Math.min(100, Math.round(status.host.memory_used_percent ?? 0))}%`,
                              }}
                            />
                          </div>
                        </div>
                      )}

                    {(status.host.filesystems ?? []).map((fs) => {
                      const pct = Math.min(100, Math.round(fs.used_percent));
                      return (
                        <div key={fs.path} className="space-y-1">
                          <div className="flex items-center justify-between text-[11px]">
                            <span className="flex items-center gap-1 text-[var(--tg-theme-hint-color,hsl(var(--muted-foreground)))]">
                              <HardDrive className="h-3 w-3" />
                              {fs.path}
                            </span>
                            <span className="font-medium tabular-nums">
                              {formatFileSize(fs.used_bytes)} /{" "}
                              {formatFileSize(fs.total_bytes)} ({pct}%)
                            </span>
                          </div>
                          <div className="h-1.5 w-full overflow-hidden rounded-full bg-muted">
                            <div
                              className={`h-full rounded-full ${progressTone(pct)}`}
                              style={{ width: `${pct}%` }}
                            />
                          </div>
                        </div>
                      );
                    })}
                  </div>
                </div>
              )}
            </>
          )}

          {/* System: Backups, TLS Certs, Config, Plugins, Services */}
          {showSystem && (
            <>
              {/* Backup Status */}
              <div className="rounded-2xl border border-border/60 bg-[var(--tg-theme-section-bg-color,hsl(var(--card)))] p-3.5">
                <div className="text-[11px] font-medium text-[var(--tg-theme-hint-color,hsl(var(--muted-foreground)))]">
                  {t("tg_app.ops_last_backup", {
                    defaultValue: "最近备份状态",
                  })}
                </div>
                <div className="mt-1 flex items-center justify-between gap-2">
                  <span className="text-sm font-medium">
                    {localizeBackupState(
                      status.last_backup_status ?? "unknown",
                    )}
                  </span>
                  {status.last_backup_at && (
                    <span className="text-[11px] text-[var(--tg-theme-hint-color,hsl(var(--muted-foreground)))]">
                      {formatH23DateTime(status.last_backup_at)}
                    </span>
                  )}
                </div>
                {(typeof status.last_backup_bytes === "number" &&
                  status.last_backup_bytes > 0) ||
                (typeof status.last_backup_duration_ms === "number" &&
                  status.last_backup_duration_ms > 0) ? (
                  <div className="mt-1.5 flex flex-wrap gap-3 text-[11px] text-[var(--tg-theme-hint-color,hsl(var(--muted-foreground)))]">
                    {typeof status.last_backup_bytes === "number" &&
                      status.last_backup_bytes > 0 && (
                        <span>
                          {t("tg_app.ops_backup_size", {
                            size: formatFileSize(status.last_backup_bytes),
                            defaultValue: `大小 ${formatFileSize(status.last_backup_bytes)}`,
                          })}
                        </span>
                      )}
                    {typeof status.last_backup_duration_ms === "number" &&
                      status.last_backup_duration_ms > 0 && (
                        <span>
                          {t("tg_app.ops_backup_duration", {
                            seconds: (
                              status.last_backup_duration_ms / 1000
                            ).toFixed(1),
                            defaultValue: `耗时 ${(status.last_backup_duration_ms / 1000).toFixed(1)}s`,
                          })}
                        </span>
                      )}
                  </div>
                ) : null}
                {status.last_backup_error && (
                  <div className="mt-1.5 text-[11px] text-destructive">
                    {reasonLabel(status.last_backup_error)}
                  </div>
                )}

                {status.recent_backups && status.recent_backups.length > 1 && (
                  <div className="mt-2.5 border-t border-border/50 pt-2">
                    <button
                      type="button"
                      aria-expanded={expandedBackups}
                      aria-controls={
                        expandedBackups ? "ops-Backups" : undefined
                      }
                      onClick={() => setExpandedBackups((v) => !v)}
                      className="min-h-10 flex w-full items-center justify-between text-[11px] font-medium text-[var(--tg-theme-link-color,hsl(var(--primary)))]"
                    >
                      <span>
                        {t("tg_app.ops_backup_history", {
                          count: status.recent_backups.length,
                          defaultValue: `最近备份记录 (${status.recent_backups.length})`,
                        })}
                      </span>
                      {expandedBackups ? (
                        <ChevronUp className="h-3.5 w-3.5" />
                      ) : (
                        <ChevronDown className="h-3.5 w-3.5" />
                      )}
                    </button>
                    {expandedBackups && (
                      <div
                        id="ops-Backups"
                        className="mt-2 divide-y divide-border/40"
                      >
                        {status.recent_backups.map((run, i) => (
                          <div
                            key={`${run.started_at}-${i}`}
                            className="flex items-center justify-between gap-2 py-1.5 text-[11px]"
                          >
                            <div className="min-w-0">
                              <span className="font-medium">
                                {localizeBackupState(
                                  run.offsite_state &&
                                    run.offsite_state !== "none" &&
                                    run.offsite_state !== "disabled"
                                    ? `${run.state} (${run.offsite_state})`
                                    : run.state,
                                )}
                              </span>
                              {run.bytes > 0 && (
                                <span className="ml-1.5 text-[10px] text-[var(--tg-theme-hint-color,hsl(var(--muted-foreground)))]">
                                  {formatFileSize(run.bytes)}
                                </span>
                              )}
                            </div>
                            <span className="shrink-0 text-[10px] text-[var(--tg-theme-hint-color,hsl(var(--muted-foreground)))]">
                              {formatH23DateTime(
                                run.finished_at || run.started_at,
                              )}
                            </span>
                          </div>
                        ))}
                      </div>
                    )}
                  </div>
                )}
              </div>

              {/* TLS Certificates */}
              {status.tls_certs &&
                (status.sources?.certificates !== false ||
                  status.sources?.certificate_inventory === true) && (
                  <div className="rounded-2xl border border-border/60 bg-[var(--tg-theme-section-bg-color,hsl(var(--card)))] p-3.5">
                    <div className="mb-2 flex items-center gap-1.5 text-[11px] font-medium text-[var(--tg-theme-hint-color,hsl(var(--muted-foreground)))]">
                      <Lock className="h-3.5 w-3.5" />
                      <span>
                        {t("tg_app.ops_tls_certs", {
                          defaultValue: "TLS 证书状态",
                        })}
                      </span>
                    </div>
                    <div className="grid grid-cols-3 gap-2 text-center">
                      <div className="rounded-xl bg-muted/40 px-2 py-2">
                        <div className="text-[11px] text-[var(--tg-theme-hint-color,hsl(var(--muted-foreground)))]">
                          {t("tg_app.ops_tls_total", {
                            defaultValue: "证书总数",
                          })}
                        </div>
                        <div className="mt-0.5 text-base font-semibold tabular-nums">
                          {status.tls_certs.total}
                        </div>
                      </div>
                      <div className="rounded-xl bg-muted/40 px-2 py-2">
                        <div className="text-[11px] text-[var(--tg-theme-hint-color,hsl(var(--muted-foreground)))]">
                          {t("tg_app.ops_tls_expiring", {
                            defaultValue: "14 天内到期",
                          })}
                        </div>
                        <div
                          className={`mt-0.5 text-base font-semibold tabular-nums ${
                            status.tls_certs.expiring_soon > 0
                              ? "text-amber-500"
                              : ""
                          }`}
                        >
                          {status.tls_certs.expiring_soon}
                        </div>
                      </div>
                      <div className="rounded-xl bg-muted/40 px-2 py-2">
                        <div className="text-[11px] text-[var(--tg-theme-hint-color,hsl(var(--muted-foreground)))]">
                          {t("tg_app.ops_tls_errors", {
                            defaultValue: "异常证书",
                          })}
                        </div>
                        <div
                          className={`mt-0.5 text-base font-semibold tabular-nums ${
                            status.tls_certs.error_count > 0
                              ? "text-destructive"
                              : ""
                          }`}
                        >
                          {status.tls_certs.error_count}
                        </div>
                      </div>
                    </div>
                    {status.tls_certs.next_expiry_at && (
                      <div className="mt-2 text-[11px] text-[var(--tg-theme-hint-color,hsl(var(--muted-foreground)))]">
                        {t("tg_app.ops_tls_next_expiry", {
                          date: formatH23DateTime(
                            status.tls_certs.next_expiry_at,
                          ),
                          defaultValue: `最近到期：${formatH23DateTime(status.tls_certs.next_expiry_at)}`,
                        })}
                      </div>
                    )}

                    {status.tls_certs.items &&
                      status.tls_certs.items.length > 0 && (
                        <div className="mt-2.5 border-t border-border/50 pt-2">
                          <button
                            type="button"
                            aria-expanded={expandedCerts}
                            aria-controls={
                              expandedCerts ? "ops-Certs" : undefined
                            }
                            onClick={() => setExpandedCerts((v) => !v)}
                            className="min-h-10 flex w-full items-center justify-between text-[11px] font-medium text-[var(--tg-theme-link-color,hsl(var(--primary)))]"
                          >
                            <span>
                              {t("tg_app.ops_tls_list", {
                                count: status.tls_certs.items.length,
                                defaultValue: `证书明细 (${status.tls_certs.items.length})`,
                              })}
                            </span>
                            {expandedCerts ? (
                              <ChevronUp className="h-3.5 w-3.5" />
                            ) : (
                              <ChevronDown className="h-3.5 w-3.5" />
                            )}
                          </button>
                          {expandedCerts && (
                            <div
                              id="ops-Certs"
                              className="mt-2 divide-y divide-border/40"
                            >
                              {preview(
                                status.tls_certs.items.length,
                                status.tls_certs.total,
                              )}
                              {status.tls_certs.items.map((cert, i) => {
                                const remDays = daysUntil(cert.not_after);
                                const bad =
                                  cert.status === "error" ||
                                  cert.status === "expired";
                                return (
                                  <div
                                    key={`${cert.primary_domain}-${cert.usage} {cert.source}-${i}`}
                                    className="py-1.5 text-[11px]"
                                  >
                                    <div className="flex items-center justify-between gap-2">
                                      <div className="min-w-0">
                                        <span className="truncate font-medium">
                                          {cert.primary_domain}
                                        </span>
                                        <span className="ml-1.5 text-[10px] uppercase text-[var(--tg-theme-hint-color,hsl(var(--muted-foreground)))]">
                                          {cert.usage} {cert.source}
                                        </span>
                                      </div>
                                      <div className="flex shrink-0 items-center gap-1.5">
                                        {remDays !== null && (
                                          <span
                                            className={`text-[10px] tabular-nums ${
                                              remDays <= 14
                                                ? "text-amber-500"
                                                : "text-[var(--tg-theme-hint-color,hsl(var(--muted-foreground)))]"
                                            }`}
                                          >
                                            {remDays}d
                                          </span>
                                        )}
                                        <Badge
                                          variant={
                                            bad ? "destructive" : "secondary"
                                          }
                                          className="rounded-full px-1.5 py-0 text-[10px]"
                                        >
                                          {localizeCertStatus(cert.status)}
                                        </Badge>
                                      </div>
                                    </div>
                                    {cert.last_error && (
                                      <div className="mt-0.5 truncate text-[10px] text-destructive">
                                        {reasonLabel(cert.last_error)}
                                      </div>
                                    )}
                                  </div>
                                );
                              })}
                            </div>
                          )}
                        </div>
                      )}
                  </div>
                )}

              {/* Config Convergence Detail */}
              {status.config_status?.available && (
                <div className="rounded-2xl border border-border/60 bg-[var(--tg-theme-section-bg-color,hsl(var(--card)))] p-3.5">
                  <div className="mb-1.5 flex items-center justify-between">
                    <span className="text-[11px] font-medium text-[var(--tg-theme-hint-color,hsl(var(--muted-foreground)))]">
                      {t("tg_app.ops_config_sync", {
                        defaultValue: "配置同步状态",
                      })}
                    </span>
                    <Badge
                      variant={
                        status.config_status.converged
                          ? "secondary"
                          : "destructive"
                      }
                      className="rounded-full px-2 py-0.5 text-[10px]"
                    >
                      {status.config_status.converged
                        ? t("tg_app.ops_cfg_converged", {
                            defaultValue: "已收敛",
                          })
                        : t("tg_app.ops_cfg_drifted", {
                            defaultValue: "未同步",
                          })}
                    </Badge>
                  </div>
                  <div className="space-y-1 text-[11px] text-[var(--tg-theme-hint-color,hsl(var(--muted-foreground)))]">
                    {status.config_status.applied_generation && (
                      <div className="flex items-center justify-between gap-2">
                        <span>
                          {t("tg_app.ops_cfg_generation", {
                            defaultValue: "当前版本",
                          })}
                        </span>
                        <code className="max-w-[60%] truncate text-[10px] text-foreground/85">
                          {status.config_status.applied_generation}
                        </code>
                      </div>
                    )}
                    {status.config_status.applied_at && (
                      <div className="flex items-center justify-between gap-2">
                        <span>
                          {t("tg_app.ops_cfg_applied_at", {
                            defaultValue: "生效时间",
                          })}
                        </span>
                        <span className="tabular-nums">
                          {formatH23DateTime(status.config_status.applied_at)}
                        </span>
                      </div>
                    )}
                    {status.config_status.error && (
                      <div className="mt-1 text-destructive">
                        {reasonLabel(status.config_status.error)}
                      </div>
                    )}
                  </div>
                </div>
              )}

              {/* Plugins Summary */}
              {status.plugins && status.plugins.total > 0 && (
                <div className="rounded-2xl border border-border/60 bg-[var(--tg-theme-section-bg-color,hsl(var(--card)))] p-3.5">
                  <button
                    type="button"
                    aria-expanded={expandedPlugins}
                    aria-controls={expandedPlugins ? "ops-Plugins" : undefined}
                    onClick={() => setExpandedPlugins((v) => !v)}
                    className="min-h-10 flex w-full items-center justify-between"
                  >
                    <div className="flex items-center gap-1.5 text-[11px] font-medium text-[var(--tg-theme-hint-color,hsl(var(--muted-foreground)))]">
                      <Puzzle className="h-3.5 w-3.5" />
                      <span>
                        {t("tg_app.ops_plugins_title", {
                          defaultValue: "已安装应用 / 插件",
                        })}
                      </span>
                    </div>
                    <div className="flex items-center gap-1.5">
                      <span className="text-xs font-semibold tabular-nums">
                        {status.plugins.enabled}/{status.plugins.total}
                      </span>
                      {expandedPlugins ? (
                        <ChevronUp className="h-3.5 w-3.5 text-[var(--tg-theme-hint-color,hsl(var(--muted-foreground)))]" />
                      ) : (
                        <ChevronDown className="h-3.5 w-3.5 text-[var(--tg-theme-hint-color,hsl(var(--muted-foreground)))]" />
                      )}
                    </div>
                  </button>
                  {expandedPlugins && (
                    <div
                      id="ops-Plugins"
                      className="mt-2 divide-y divide-border/40 border-t border-border/50 pt-1"
                    >
                      {preview(
                        status.plugins.items.length,
                        status.plugins.total,
                      )}
                      {status.plugins.items.map((p) => (
                        <div
                          key={p.id}
                          className="flex items-center justify-between gap-2 py-1.5 text-[11px]"
                        >
                          <div className="min-w-0">
                            <span className="truncate font-medium">{p.id}</span>
                            <span className="ml-1.5 text-[10px] text-[var(--tg-theme-hint-color,hsl(var(--muted-foreground)))]">
                              v{p.version}
                            </span>
                          </div>
                          <Badge
                            variant={p.enabled ? "secondary" : "outline"}
                            className="rounded-full px-2 py-0 text-[10px]"
                          >
                            {p.enabled
                              ? t("tg_app.ops_plugin_enabled", {
                                  defaultValue: "已启用",
                                })
                              : t("tg_app.ops_plugin_disabled", {
                                  defaultValue: "已停用",
                                })}
                          </Badge>
                        </div>
                      ))}
                    </div>
                  )}
                </div>
              )}

              {status.outbox_failed_created_24h !== undefined && (
                <div className="space-y-1 rounded-2xl border p-3.5 text-xs">
                  <h3>{t("tg_app.ops_svc_outbox")}</h3>
                  <p>
                    {t("tg_app.ops_outbox_age", {
                      pending: status.outbox_pending,
                      recent: status.outbox_failed_created_24h,
                      older:
                        (status.outbox_failed ?? 0) -
                        status.outbox_failed_created_24h,
                    })}
                  </p>
                </div>
              )}
              {/* Core Services Health */}
              {services.length > 0 && (
                <div className="rounded-2xl border border-border/60 bg-[var(--tg-theme-section-bg-color,hsl(var(--card)))] p-3.5">
                  <div className="mb-2 flex items-center gap-1.5 text-[11px] font-medium text-[var(--tg-theme-hint-color,hsl(var(--muted-foreground)))]">
                    <Server className="h-3.5 w-3.5" />
                    <span>
                      {t("tg_app.ops_services", {
                        defaultValue: "核心服务健康",
                      })}
                    </span>
                  </div>
                  <div className="divide-y divide-border/50">
                    {services.map(([name, val]) => {
                      const ok = isHealthyValue(val);
                      return (
                        <div
                          key={name}
                          className="flex items-center justify-between py-2 text-xs"
                        >
                          <span className="text-foreground/90">
                            {localizeServiceName(name)}
                          </span>
                          <Badge
                            variant={ok ? "secondary" : "destructive"}
                            className="gap-1 rounded-full px-2 py-0.5 text-[11px]"
                          >
                            {ok && (
                              <CheckCircle2 className="h-3 w-3 text-emerald-500" />
                            )}
                            {localizeServiceValue(val)}
                          </Badge>
                        </div>
                      );
                    })}
                  </div>
                </div>
              )}
            </>
          )}
        </>
      ) : null}

      {status && !hasMailboxes && (
        <div className="rounded-2xl border border-dashed border-border/80 bg-[var(--tg-theme-section-bg-color,hsl(var(--card)))] p-4">
          <div className="text-sm font-medium">
            {t("tg_app.ops_panel_only_title", {
              defaultValue: "当前为管理员运维会话",
            })}
          </div>
          <p className="mt-1 text-xs leading-relaxed text-[var(--tg-theme-hint-color,hsl(var(--muted-foreground)))]">
            {t("tg_app.ops_panel_only_desc", {
              defaultValue:
                "管理员面板身份与个人邮箱相互隔离。如需在 Mini App 中收发邮件，可另外绑定一个邮箱账号。",
            })}
          </p>
          <Button
            type="button"
            variant="outline"
            size="sm"
            className="mt-3 h-9 rounded-xl text-xs"
            onClick={onBindMailbox}
          >
            <MailPlus className="mr-1.5 h-3.5 w-3.5" />
            {t("tg_app.add_mailbox", { defaultValue: "绑定邮箱账号" })}
          </Button>
        </div>
      )}
    </div>
  );
}
