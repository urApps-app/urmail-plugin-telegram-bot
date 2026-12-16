import { fireEvent, render, screen, waitFor } from "@testing-library/react";
import { beforeEach, describe, expect, it, vi } from "vitest";
import { buildSandboxedEmailSrcDoc, formatFileSize } from "./tg-app-utils";
import { TgOpsView } from "./tg-ops-view";
import * as api from "./tg-app-api";

vi.mock("react-i18next", () => ({
  useTranslation: () => ({
    t: (_key: string, opts?: { defaultValue?: string }) =>
      opts?.defaultValue ?? _key,
  }),
}));

vi.mock("@/lib/api/use-api-error-message", () => ({
  useApiErrorMessage: () => (err: unknown) => String(err),
}));

vi.mock("./telegram-sdk", () => ({
  hapticImpact: vi.fn(),
  hapticSelection: vi.fn(),
  hapticSuccess: vi.fn(),
}));

describe("buildSandboxedEmailSrcDoc", () => {
  it("resolves root-relative image proxy URLs to host origin when remote images are allowed", () => {
    const html =
      '<img src="/api/v1/mailbox/images/proxy?u=abc&sig=def" alt="Kraken Pro">';
    const doc = buildSandboxedEmailSrcDoc(html, {
      dark: false,
      allowRemoteImages: true,
      hostOrigin: "https://box.urmail.cn",
    });
    expect(doc).toContain(
      'src="https://box.urmail.cn/api/v1/mailbox/images/proxy?u=abc&sig=def"',
    );
    expect(doc).toContain("img-src 'self' https: http: data:");
  });

  it("keeps img-src restricted to data: when remote images are blocked", () => {
    const html =
      '<img src="/api/v1/mailbox/images/proxy?u=abc&sig=def" alt="Kraken Pro">';
    const doc = buildSandboxedEmailSrcDoc(html, {
      dark: false,
      allowRemoteImages: false,
      hostOrigin: "https://box.urmail.cn",
    });
    expect(doc).toContain("img-src data:");
    expect(doc).not.toContain("https://box.urmail.cn/api/v1/mailbox/images/proxy");
  });
});

describe("formatFileSize", () => {
  it("formats GB and TB cleanly", () => {
    expect(formatFileSize(1770.4 * 1024 * 1024)).toBe("1.73 GB");
    expect(formatFileSize(2 * 1024 * 1024 * 1024 * 1024)).toBe("2.00 TB");
  });
});

describe("TgOpsView", () => {
  beforeEach(() => {
    vi.restoreAllMocks();
  });

  it("renders expanded ops telemetry and filters sections", async () => {
    vi.spyOn(api, "getTgOpsStatus").mockResolvedValue({
      queue_depth: 3,
      deferred_count: 1,
      queue: {
        available: true,
        total: 3,
        active: 2,
        deferred: 1,
        hold: 0,
        oldest_age_seconds: 120,
      },
      delivery_24h: { sent: 95, deferred: 3, bounced: 2 },
      recent_delivery_errors: [
        {
          status: "bounced",
          recipient_domain: "example.org",
          dsn: "5.1.1",
          occurred_at: "2026-12-16T13:00:00Z",
        },
      ],
      domains: 2,
      mailboxes: 10,
      mailboxes_total: 12,
      aliases: 5,
      admins: 2,
      tg_bindings: 1,
      mailbox_storage_bytes: 2 * 1024 * 1024 * 1024,
      mailbox_quota_bytes: 10 * 1024 * 1024 * 1024,
      domain_list: [
        {
          fqdn: "urmail.cn",
          status: "active",
          mode: "delegated",
          mailbox_count: 8,
          bytes_used: 1800 * 1024 * 1024,
        },
      ],
      host: {
        available: true,
        compose_mode: true,
        memory_total_bytes: 8 * 1024 * 1024 * 1024,
        memory_used_bytes: 4 * 1024 * 1024 * 1024,
        memory_used_percent: 50,
        filesystems: [
          {
            path: "/var/mail",
            total_bytes: 100 * 1024 * 1024 * 1024,
            used_bytes: 42 * 1024 * 1024 * 1024,
            available_bytes: 58 * 1024 * 1024 * 1024,
            used_percent: 42,
          },
        ],
      },
      config_status: {
        available: true,
        desired_generation: "gen-abc123",
        applied_generation: "gen-abc123",
        ready: true,
        degraded: false,
        converged: true,
      },
      readiness: {
        evaluated: true,
        process_up: true,
        mail_ready: true,
        config_converged: true,
      },
      alerts: {
        firing_count: 1,
        items: [
          {
            alert_key: "telemetry_queue_pressure",
            kind: "queue_pressure",
            state: "firing",
            first_seen_at: "2026-12-16T12:00:00Z",
            last_seen_at: "2026-12-16T13:00:00Z",
          },
        ],
      },
      last_backup_status: "success (uploaded)",
      last_backup_at: "2026-12-16T03:00:00Z",
      last_backup_bytes: 512 * 1024 * 1024,
      last_backup_duration_ms: 14200,
      tls_certs: {
        total: 2,
        expiring_soon: 0,
        error_count: 0,
        items: [
          {
            primary_domain: "box.urmail.cn",
            usage: "mail",
            status: "active",
            not_after: "2027-03-01T00:00:00Z",
          },
        ],
      },
      plugins: {
        total: 3,
        enabled: 2,
        items: [
          {
            id: "telegram-bot",
            version: "4.3.2",
            enabled: true,
            approved: true,
          },
        ],
      },
      service_health: {
        database: "ok",
        postfix: "ok",
        dovecot: "ok",
      },
      checked_at: "2026-12-16T13:30:00Z",
    });

    render(<TgOpsView hasMailboxes={true} onBindMailbox={vi.fn()} />);

    await waitFor(() => {
      expect(screen.getByText("1 条活跃告警")).toBeTruthy();
    });
    expect(screen.getByText("成功率 95%")).toBeTruthy();
    expect(screen.getByText("主机资源监控")).toBeTruthy();
    expect(screen.getByText("/var/mail")).toBeTruthy();
    expect(screen.getByText("成功（已上传异地）")).toBeTruthy();
    expect(screen.getByText("Postfix (SMTP)")).toBeTruthy();

    // Expand domain breakdown
    fireEvent.click(screen.getByText("域名分布详情 (1)"));
    expect(screen.getByText("urmail.cn")).toBeTruthy();

    // Switch to Delivery tab -> host resources hidden
    fireEvent.click(screen.getByText("投递"));
    expect(screen.queryByText("主机资源监控")).toBeNull();
    expect(screen.getByText("24 小时投递统计")).toBeTruthy();
  });
});
