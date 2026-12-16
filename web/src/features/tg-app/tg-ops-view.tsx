import { useCallback, useEffect, useMemo, useState } from "react";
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
import { formatH23DateTime, formatH23Time } from "@/lib/format-h23";
import { hapticImpact, hapticSelection, hapticSuccess } from "./telegram-sdk";
import { getTgOpsStatus, TgOpsStatus } from "./tg-app-api";
import { formatFileSize } from "./tg-app-utils";

export interface TgOpsViewProps {
  hasMailboxes: boolean;
  onBindMailbox: () => void;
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

export function TgOpsView({ hasMailboxes, onBindMailbox }: TgOpsViewProps) {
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

  const loadStatus = useCallback(
    async (withHaptic = false) => {
      setLoading(true);
      setError(null);
      try {
        const res = await getTgOpsStatus();
        setStatus(res);
        if (withHaptic) hapticSuccess();
      } catch (err: unknown) {
        setError(errorMessage(err));
      } finally {
        setLoading(false);
      }
    },
    [errorMessage],
  );

  useEffect(() => {
    void loadStatus(false);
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
    if (low === "ok" || low === "healthy" || low.includes("active")) return true;
    const outboxMatch = val.trim().match(/^(\d+)\s+failed,\s+(\d+)\s+pending$/i);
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
    return trimmed;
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
          return s;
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

  const deliveryTotal =
    (status?.delivery_24h?.sent ?? 0) +
    (status?.delivery_24h?.deferred ?? 0) +
    (status?.delivery_24h?.bounced ?? 0);
  const deliverySuccessPct =
    deliveryTotal > 0
      ? Math.round(((status?.delivery_24h?.sent ?? 0) / deliveryTotal) * 100)
      : null;

  const storageUsed = status?.mailbox_storage_bytes ?? 0;
  const storageQuota = status?.mailbox_quota_bytes ?? 0;
  const storagePct =
    storageQuota > 0
      ? Math.min(100, Math.round((storageUsed / storageQuota) * 100))
      : null;

  const firingAlerts = (status?.alerts?.items ?? []).filter(
    (a) => a.state === "firing",
  );
  const firingCount = status?.alerts?.firing_count ?? firingAlerts.length;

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
          className="h-8 rounded-lg text-xs"
          onClick={() => {
            hapticImpact("light");
            void loadStatus(true);
          }}
        >
          <RefreshCw
            className={`mr-1.5 h-3.5 w-3.5 ${loading ? "animate-spin" : ""}`}
          />
          {t("tg_app.refresh", { defaultValue: "刷新" })}
        </Button>
      </div>

      {/* Section filter pills */}
      <div className="grid grid-cols-4 gap-1 rounded-xl bg-muted/50 p-1">
        {filterTabs.map((tab) => {
          const active = section === tab.id;
          return (
            <button
              key={tab.id}
              type="button"
              onClick={() => {
                hapticSelection();
                setSection(tab.id);
              }}
              className={`rounded-lg py-1.5 text-xs font-medium transition-colors ${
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
        <div className="flex items-center gap-2 rounded-2xl bg-destructive/10 p-3 text-xs text-destructive">
          <ShieldAlert className="h-4 w-4 shrink-0" />
          <span>{error}</span>
        </div>
      )}

      {loading && !status ? (
        <div className="space-y-2.5">
          <div className="h-14 animate-pulse rounded-2xl bg-[var(--tg-theme-section-bg-color,hsl(var(--card)))]" />
          <div className="grid grid-cols-2 gap-2.5">
            <div className="h-20 animate-pulse rounded-2xl bg-[var(--tg-theme-section-bg-color,hsl(var(--card)))]" />
            <div className="h-20 animate-pulse rounded-2xl bg-[var(--tg-theme-section-bg-color,hsl(var(--card)))]" />
          </div>
          <div className="h-32 animate-pulse rounded-2xl bg-[var(--tg-theme-section-bg-color,hsl(var(--card)))]" />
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
                {firingCount > 0 ? (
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
                        defaultValue: "运行正常 · 无活跃告警",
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
                    ? t("tg_app.ops_cfg_converged", { defaultValue: "配置已收敛" })
                    : t("tg_app.ops_cfg_drifted", { defaultValue: "配置未同步" })}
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
                {firingAlerts.map((alert) => (
                  <div
                    key={alert.alert_key}
                    className="flex items-start justify-between gap-2 text-[11px]"
                  >
                    <div className="min-w-0">
                      <div className="truncate font-medium text-destructive">
                        {alert.kind || alert.alert_key}
                      </div>
                      <div className="truncate text-[10px] text-[var(--tg-theme-hint-color,hsl(var(--muted-foreground)))]">
                        {alert.alert_key}
                      </div>
                    </div>
                    <span className="shrink-0 text-[10px] text-[var(--tg-theme-hint-color,hsl(var(--muted-foreground)))]">
                      {formatH23Time(alert.last_seen_at)}
                    </span>
                  </div>
                ))}
              </div>
            )}
          </div>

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
                      {status.queue_depth ?? 0}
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
                    {status.deferred_count ?? 0}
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
                          defaultValue: `成功率 ${deliverySuccessPct}%`,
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

                  {status.recent_delivery_errors &&
                    status.recent_delivery_errors.length > 0 && (
                      <div className="mt-2.5 border-t border-border/50 pt-2">
                        <button
                          type="button"
                          onClick={() => setExpandedErrors((v) => !v)}
                          className="flex w-full items-center justify-between text-[11px] font-medium text-[var(--tg-theme-link-color,hsl(var(--primary)))]"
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
                          <div className="mt-2 divide-y divide-border/40">
                            {status.recent_delivery_errors.map((errItem, i) => (
                              <div
                                key={`${errItem.occurred_at}-${i}`}
                                className="flex items-center justify-between gap-2 py-1.5 text-[11px]"
                              >
                                <div className="min-w-0">
                                  <span className="font-medium">
                                    {errItem.recipient_domain || "—"}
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
                                    {errItem.status}
                                  </Badge>
                                  <span className="text-[10px] text-[var(--tg-theme-hint-color,hsl(var(--muted-foreground)))]">
                                    {formatH23Time(errItem.occurred_at)}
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
                    {typeof status.tg_bindings === "number" && (
                      <div className="flex items-center justify-between">
                        <span className="text-[var(--tg-theme-hint-color,hsl(var(--muted-foreground)))]">
                          {t("tg_app.ops_res_tg_bindings", {
                            defaultValue: "Telegram 绑定",
                          })}
                        </span>
                        <span className="font-semibold tabular-nums">
                          {status.tg_bindings}
                        </span>
                      </div>
                    )}
                  </div>

                  {storagePct !== null && (
                    <div className="mt-3 space-y-1">
                      <div className="flex items-center justify-between text-[10px] text-[var(--tg-theme-hint-color,hsl(var(--muted-foreground)))]">
                        <span>
                          {t("tg_app.ops_quota_usage", {
                            defaultValue: "总配额使用率",
                          })}
                        </span>
                        <span className="tabular-nums">
                          {formatFileSize(storageUsed)} /{" "}
                          {formatFileSize(storageQuota)} ({storagePct}%)
                        </span>
                      </div>
                      <div className="h-1.5 w-full overflow-hidden rounded-full bg-muted">
                        <div
                          className={`h-full rounded-full transition-all ${progressTone(storagePct)}`}
                          style={{ width: `${storagePct}%` }}
                        />
                      </div>
                    </div>
                  )}

                  {status.domain_list && status.domain_list.length > 0 && (
                    <div className="mt-3 border-t border-border/50 pt-2">
                      <button
                        type="button"
                        onClick={() => setExpandedDomains((v) => !v)}
                        className="flex w-full items-center justify-between text-[11px] font-medium text-[var(--tg-theme-link-color,hsl(var(--primary)))]"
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
                        <div className="mt-2 divide-y divide-border/40">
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
                    {localizeBackupState(status.last_backup_status)}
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
                    {status.last_backup_error}
                  </div>
                )}

                {status.recent_backups && status.recent_backups.length > 1 && (
                  <div className="mt-2.5 border-t border-border/50 pt-2">
                    <button
                      type="button"
                      onClick={() => setExpandedBackups((v) => !v)}
                      className="flex w-full items-center justify-between text-[11px] font-medium text-[var(--tg-theme-link-color,hsl(var(--primary)))]"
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
                      <div className="mt-2 divide-y divide-border/40">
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
              {status.tls_certs && (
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
                          onClick={() => setExpandedCerts((v) => !v)}
                          className="flex w-full items-center justify-between text-[11px] font-medium text-[var(--tg-theme-link-color,hsl(var(--primary)))]"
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
                          <div className="mt-2 divide-y divide-border/40">
                            {status.tls_certs.items.map((cert, i) => {
                              const remDays = daysUntil(cert.not_after);
                              const bad =
                                cert.status === "error" ||
                                cert.status === "expired";
                              return (
                                <div
                                  key={`${cert.primary_domain}-${cert.usage}-${i}`}
                                  className="py-1.5 text-[11px]"
                                >
                                  <div className="flex items-center justify-between gap-2">
                                    <div className="min-w-0">
                                      <span className="truncate font-medium">
                                        {cert.primary_domain}
                                      </span>
                                      <span className="ml-1.5 text-[10px] uppercase text-[var(--tg-theme-hint-color,hsl(var(--muted-foreground)))]">
                                        {cert.usage}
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
                                      {cert.last_error}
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
                        {status.config_status.error}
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
                    onClick={() => setExpandedPlugins((v) => !v)}
                    className="flex w-full items-center justify-between"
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
                    <div className="mt-2 divide-y divide-border/40 border-t border-border/50 pt-1">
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

          {status.checked_at && (
            <div className="flex items-center justify-center gap-1 text-[11px] text-[var(--tg-theme-hint-color,hsl(var(--muted-foreground)))]">
              <Clock className="h-3 w-3" />
              <span>
                {t("tg_app.ops_checked_at", {
                  time: formatH23Time(status.checked_at),
                  defaultValue: `更新于 ${formatH23Time(status.checked_at)}`,
                })}
              </span>
            </div>
          )}
        </>
      ) : null}

      {!hasMailboxes && (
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
