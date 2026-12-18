import {
  act,
  fireEvent,
  render,
  screen,
  waitFor,
} from "@testing-library/react";
import { beforeEach, describe, expect, it, vi } from "vitest";
import { buildSandboxedEmailSrcDoc, formatFileSize } from "./tg-app-utils";
import { TgOpsView } from "./tg-ops-view";
import * as api from "./tg-app-api";

vi.mock("react-i18next", () => ({
  useTranslation: () => ({
    t: (key: string, opts?: Record<string, unknown>) =>
      String(opts?.defaultValue ?? key),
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
    expect(doc).not.toContain(
      "https://box.urmail.cn/api/v1/mailbox/images/proxy",
    );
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
      delivery_24h: {
        sent: 95,
        deferred: 3,
        bounced: 2,
        unassigned: 0,
        deferred_attempts: 5,
      },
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
    expect(screen.getByText("最终成功率 97.9%")).toBeTruthy();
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

  it.each([401, 403])(
    "clears an expanded private panel and reports access loss on %s",
    async (status) => {
      const lost = vi.fn();
      vi.spyOn(api, "getTgOpsStatus")
        .mockResolvedValueOnce({
          domains: 1,
          domain_list: [
            {
              fqdn: "private.test",
              status: "active",
              mode: "managed",
              mailbox_count: 1,
              bytes_used: 0,
            },
          ],
        })
        .mockRejectedValueOnce(Object.assign(new Error("denied"), { status }));
      render(
        <TgOpsView
          hasMailboxes={false}
          onAccessLost={lost}
          onBindMailbox={vi.fn()}
        />,
      );
      const trigger = (await screen.findByText("域名分布详情 (1)")).closest(
        "button",
      )!;
      expect(trigger.getAttribute("aria-expanded")).toBe("false");
      fireEvent.click(trigger);
      expect(trigger.getAttribute("aria-expanded")).toBe("true");
      expect(screen.getByText("private.test")).toBeTruthy();
      fireEvent.click(screen.getByText("刷新"));
      await waitFor(() => expect(lost).toHaveBeenCalledTimes(1));
      expect(screen.queryByText("private.test")).toBeNull();
      expect(screen.queryByText("域名分布详情 (1)")).toBeNull();
      expect(screen.queryByText("当前为管理员运维会话")).toBeNull();
    },
  );

  it("ignores late successful responses after permission denial", async () => {
    let finish!: (result: api.TgOpsStatus) => void;
    const pending = new Promise<api.TgOpsStatus>((resolve) => {
      finish = resolve;
    });
    const get = vi
      .spyOn(api, "getTgOpsStatus")
      .mockReturnValueOnce(pending)
      .mockRejectedValueOnce(
        Object.assign(new Error("denied"), { status: 403 }),
      );
    render(<TgOpsView hasMailboxes={false} onBindMailbox={vi.fn()} />);
    fireEvent(document, new Event("visibilitychange"));
    await screen.findByRole("alert");
    expect(get).toHaveBeenCalledTimes(2);
    await act(async () => {
      finish({ domains: 42 });
    });
    expect(screen.queryByText("42")).toBeNull();
    expect(screen.queryByText("刷新")).toBeNull();
  });

  it("keeps a labeled snapshot on transient failure and does not invent healthy or empty observations", async () => {
    vi.spyOn(api, "getTgOpsStatus")
      .mockResolvedValueOnce({
        queue: { available: false },
        queue_depth: 0,
        deferred_count: 80,
        service_health: { database: "degraded" },
        last_backup_status: "failed",
        last_backup_error: "TEST_ONLY",
        domains: 42,
      })
      .mockRejectedValueOnce(
        Object.assign(new Error("offline"), { status: 503 }),
      );
    render(<TgOpsView hasMailboxes={true} onBindMailbox={vi.fn()} />);
    await screen.findByText("告警状态未知");
    expect(screen.getAllByText("未知").length).toBeGreaterThanOrEqual(2);
    expect(screen.queryByText("80")).toBeNull();
    expect(screen.queryByText(/运行正常/)).toBeNull();
    expect(screen.queryByText("TEST_ONLY")).toBeNull();
    fireEvent.click(screen.getByText("刷新"));
    await screen.findByText(/正在显示上次成功读取的内容/);
    expect(screen.getByText("42")).toBeTruthy();
  });

  it.each([
    [6689710, 1610612736, 0, "0.42%"],
    [125, 100, 0, "125%"],
    [1, 100000, 0, "<0.01%"],
    [0, 0, 0, null],
    [125, 100, 1, null],
  ] as const)(
    "uses limited storage %d / %d with unknown count %d",
    async (used, quota, unknown, pct) => {
      vi.spyOn(api, "getTgOpsStatus").mockResolvedValue({
        mailboxes: 48,
        mailbox_storage_bytes: 2314473400,
        mailbox_limited_bytes: used,
        mailbox_quota_bytes: quota,
        mailbox_usage_unknown: unknown,
        mailbox_unlimited: 45,
        delivery_24h: {
          sent: 90,
          bounced: 1,
          deferred: 4,
          unassigned: 1,
          deferred_attempts: 6,
        },
      });
      render(<TgOpsView hasMailboxes={true} onBindMailbox={vi.fn()} />);
      await screen.findByText("最终成功率 98.9%");
      if (pct)
        expect(
          screen.getByText((s) => s.includes("(" + pct + ")")),
        ).toBeTruthy();
      else expect(screen.queryByText("有限额邮箱使用率")).toBeNull();
    },
  );
});
