import {
  act,
  cleanup,
  fireEvent,
  render,
  screen,
  waitFor,
} from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { TgAppPage } from "./tg-app-page";
import { visibleSnippet } from "./tg-inbox-view";
import * as bridge from "./public-app-bridge";

const sdkMocks = vi.hoisted(() => ({
  loadTelegramSDK: vi.fn(),
  getTelegramWebApp: vi.fn(),
  applyTelegramTheme: vi.fn(),
  subscribeTelegramEvents: vi.fn(() => () => {}),
  hapticSuccess: vi.fn(),
  hapticError: vi.fn(),
  hapticImpact: vi.fn(),
  hapticSelection: vi.fn(),
  confirmTelegramAction: vi.fn(async () => true),
  openTelegramDownload: vi.fn(),
}));

vi.mock("./telegram-sdk", () => sdkMocks);

vi.mock("react-i18next", () => ({
  useTranslation: () => ({
    t: (_key: string, opts?: { defaultValue?: string }) =>
      opts?.defaultValue ?? _key,
  }),
}));

vi.mock("@/lib/api/use-api-error-message", () => ({
  useApiErrorMessage: () => (err: unknown) =>
    err instanceof Error ? err.message : "error",
}));

/**
 * Session tokens travel in the access_token query parameter (the host strips
 * Authorization). Mocks match on the URL without it; the dedicated test below
 * asserts the token is actually sent.
 */
function apiPath(input: RequestInfo | URL): string {
  const u = new URL(String(input), "https://urmail.test");
  u.searchParams.delete("access_token");
  return `${u.pathname}${u.search}`;
}

describe("TgAppPage", () => {
  const originalFetch = globalThis.fetch;

  beforeEach(() => {
    window.localStorage.clear();
    sdkMocks.loadTelegramSDK.mockResolvedValue({
      initData:
        "auth_date=1796459000&user=%7B%22id%22%3A5131924767%7D&hash=abc",
      ready: vi.fn(),
      expand: vi.fn(),
      colorScheme: "light",
    });
    sdkMocks.getTelegramWebApp.mockReturnValue(null);
    sdkMocks.subscribeTelegramEvents.mockReturnValue(() => {});
    sdkMocks.confirmTelegramAction.mockResolvedValue(true);
  });

  afterEach(() => {
    cleanup();
    globalThis.fetch = originalFetch;
    vi.restoreAllMocks();
    vi.clearAllMocks();
  });

  it("walks unbound user through bind preview and explicit confirmation into inbox", async () => {
    const fetchMock = vi.fn(async (input: RequestInfo | URL) => {
      const url = apiPath(input);
      if (url === "/_plugin/telegram-bot/app/api/auth") {
        return new Response(
          JSON.stringify({
            token: "urmt_test_token",
            expires_at: "2026-12-05T17:00:00Z",
            telegram_user: { id: 5131924767, username: "tiger" },
            bindings: [],
            ops_authorized: false,
          }),
          { status: 200 },
        );
      }
      if (url === "/_plugin/telegram-bot/app/api/bind/preview") {
        return new Response(
          JSON.stringify({
            mode: "credentials",
            kind: "mailbox",
            confirm_token: "confirm_123",
            mailbox_id: 1,
            mailbox_address: "alice@example.com",
            expires_at: "2026-12-05T16:35:00Z",
          }),
          { status: 200 },
        );
      }
      if (url === "/_plugin/telegram-bot/app/api/bind/confirm") {
        return new Response(
          JSON.stringify({
            kind: "mailbox",
            binding: {
              id: 10,
              tenant_id: 1,
              mailbox_id: 1,
              mailbox_address: "alice@example.com",
              telegram_chat_id: 5131924767,
              locale: "zh-CN",
              is_default: true,
              notify_enabled: true,
              auto_summary_on_match: false,
              delegated_scopes: ["mail:read", "mail:write", "mail:send"],
            },
          }),
          { status: 200 },
        );
      }
      if (url.includes("/messages")) {
        return new Response(
          JSON.stringify({
            mailbox_id: 1,
            mailbox_address: "alice@example.com",
            folder: "INBOX",
            total: 1,
            has_more: false,
            messages: [
              {
                uid: 99,
                uid_validity: 1,
                subject: "Welcome to urMail",
                from: "support@example.com",
                unread: true,
                flagged: false,
                has_attachments: false,
              },
            ],
          }),
          { status: 200 },
        );
      }
      return new Response(JSON.stringify({ folders: [{ name: "INBOX" }] }), {
        status: 200,
      });
    });
    globalThis.fetch = fetchMock as unknown as typeof fetch;

    render(<TgAppPage />);

    await waitFor(() => {
      expect(screen.getByText("使用绑定码绑定邮箱")).toBeTruthy();
    });

    fireEvent.change(
      screen.getByPlaceholderText("粘贴绑定码、/bind ... 或 https://t.me/..."),
      { target: { value: "https://t.me/urmail_bot?start=bind_tok-123" } },
    );
    fireEvent.click(screen.getByRole("button", { name: "下一步：预览并确认" }));

    await waitFor(() => {
      expect(screen.getByText("确认绑定以下账号")).toBeTruthy();
    });
    expect(screen.getByText("alice@example.com")).toBeTruthy();

    fireEvent.click(screen.getByRole("button", { name: "确认绑定" }));

    await waitFor(() => {
      expect(screen.getByText("Welcome to urMail")).toBeTruthy();
    });
    // Non-ops user must NOT see the Ops tab
    expect(screen.queryByRole("button", { name: "运维" })).toBeNull();
  });

  it("marks an unread message as read when opened in Mini App", async () => {
    const fetchMock = vi.fn(async (input: RequestInfo | URL) => {
      const url = apiPath(input);
      if (url === "/_plugin/telegram-bot/app/api/auth") {
        return new Response(
          JSON.stringify({
            token: "urmt_test_token",
            expires_at: "2026-12-05T17:00:00Z",
            telegram_user: { id: 5131924767, username: "tiger" },
            bindings: [
              {
                id: 10,
                tenant_id: 1,
                mailbox_id: 1,
                mailbox_address: "alice@example.com",
                telegram_chat_id: 5131924767,
                locale: "zh-CN",
                is_default: true,
                notify_enabled: true,
                auto_summary_on_match: false,
                delegated_scopes: ["mail:read", "mail:write", "mail:send"],
              },
            ],
            ops_authorized: false,
          }),
          { status: 200 },
        );
      }
      if (url.includes("/messages/99")) {
        return new Response(
          JSON.stringify({
            tenant_id: 1,
            mailbox_id: 1,
            folder: "INBOX",
            uid: 99,
            uid_validity: 1,
            subject: "Unread Notice",
            from: [{ email: "support@example.com" }],
            text: "Hello body",
            unread: false,
            flagged: false,
          }),
          { status: 200 },
        );
      }
      if (url.includes("/messages")) {
        return new Response(
          JSON.stringify({
            mailbox_id: 1,
            mailbox_address: "alice@example.com",
            folder: "INBOX",
            total: 1,
            has_more: false,
            messages: [
              {
                uid: 99,
                uid_validity: 1,
                subject: "Unread Notice",
                from: "support@example.com",
                unread: true,
                flagged: false,
                has_attachments: false,
              },
            ],
          }),
          { status: 200 },
        );
      }
      return new Response(
        JSON.stringify({ folders: [{ name: "INBOX", unseen: 1 }] }),
        {
          status: 200,
        },
      );
    });
    globalThis.fetch = fetchMock as unknown as typeof fetch;

    render(<TgAppPage />);

    const rowSubject = await screen.findByText("Unread Notice");
    expect(rowSubject.className).toContain("font-semibold");

    fireEvent.click(rowSubject);

    await waitFor(() => {
      expect(screen.getByText("Hello body")).toBeTruthy();
      expect(screen.getByRole("button", { name: "标为未读" })).toBeTruthy();
    });

    fireEvent.click(screen.getByRole("button", { name: "返回" }));

    await waitFor(() => {
      const updatedSubject = screen.getByText("Unread Notice");
      expect(updatedSubject.className).not.toContain("font-semibold");
    });
  });

  it("lands ops-authorized panel-only admin directly on read-only Ops view", async () => {
    const fetchMock = vi.fn(async (input: RequestInfo | URL) => {
      const url = apiPath(input);
      if (url === "/_plugin/telegram-bot/app/api/auth") {
        return new Response(
          JSON.stringify({
            token: "urmt_ops_token",
            expires_at: "2026-12-05T17:00:00Z",
            telegram_user: { id: 5131924767, username: "opsadmin" },
            bindings: [],
            ops_authorized: true,
          }),
          { status: 200 },
        );
      }
      if (url === "/_plugin/telegram-bot/app/api/ops/status") {
        return new Response(
          JSON.stringify({
            queue_depth: 3,
            deferred_count: 1,
            last_backup_status: "success (uploaded)",
            last_backup_at: "2026-12-05T08:00:00Z",
            last_backup_bytes: 2048,
            last_backup_duration_ms: 1500,
            domains: 7,
            mailboxes: 47,
            aliases: 12,
            admins: 2,
            tg_bindings: 4,
            mailbox_storage_bytes: 1048576,
            delivery_24h: { sent: 128, deferred: 2, bounced: 1 },
            tls_certs: { total: 5, expiring_soon: 1, error_count: 0 },
            service_health: {
              database: "ok",
              domains: "7 active",
              postfix_queue: "ok",
            },
            checked_at: "2026-12-05T09:00:00Z",
          }),
          { status: 200 },
        );
      }
      return new Response(JSON.stringify({}), { status: 200 });
    });
    globalThis.fetch = fetchMock as unknown as typeof fetch;

    render(<TgAppPage />);

    await waitFor(() => {
      expect(screen.getByText("平台运维状态（只读）")).toBeTruthy();
      expect(screen.getByText("当前为管理员运维会话")).toBeTruthy();
      expect(screen.getByText("数据库")).toBeTruthy();
      expect(screen.getByText("Postfix 投递队列")).toBeTruthy();
      expect(screen.getByText("7 个活跃")).toBeTruthy();
      expect(screen.getByText("成功（已上传异地）")).toBeTruthy();
      expect(screen.getByText("24 小时投递统计")).toBeTruthy();
      expect(screen.getByText("128")).toBeTruthy();
      expect(screen.getByText("平台资源概览")).toBeTruthy();
      expect(screen.getByText("TLS 证书状态")).toBeTruthy();
    });
    expect(screen.queryByText("登录您的邮箱账号")).toBeNull();
  });

  it("supports Unified Inbox switching and multi-select batch actions", async () => {
    const batchCalls: Array<{ url: string; body: unknown }> = [];
    const fetchMock = vi.fn(
      async (input: RequestInfo | URL, init?: RequestInit) => {
        const url = apiPath(input);
        if (url === "/_plugin/telegram-bot/app/api/auth") {
          return new Response(
            JSON.stringify({
              token: "urmt_multi_token",
              expires_at: "2026-12-05T17:00:00Z",
              telegram_user: { id: 5131924767, username: "tiger" },
              bindings: [
                {
                  id: 10,
                  tenant_id: 1,
                  mailbox_id: 1,
                  mailbox_address: "a@example.com",
                  telegram_chat_id: 5131924767,
                  locale: "zh-CN",
                  is_default: true,
                  notify_enabled: true,
                  auto_summary_on_match: false,
                  delegated_scopes: ["mail:read", "mail:write", "mail:send"],
                },
                {
                  id: 11,
                  tenant_id: 1,
                  mailbox_id: 2,
                  mailbox_address: "b@example.com",
                  telegram_chat_id: 5131924767,
                  locale: "zh-CN",
                  is_default: false,
                  notify_enabled: true,
                  auto_summary_on_match: false,
                  delegated_scopes: ["mail:read", "mail:write", "mail:send"],
                },
              ],
              ops_authorized: true,
            }),
            { status: 200 },
          );
        }
        if (url.startsWith("/_plugin/telegram-bot/app/api/messages/unified")) {
          return new Response(
            JSON.stringify({
              folder: "INBOX",
              total: 2,
              has_more: false,
              messages: [
                {
                  uid: 101,
                  uid_validity: 1,
                  mailbox_id: 1,
                  mailbox_address: "a@example.com",
                  folder: "INBOX",
                  subject: "Unified Alpha",
                  from: "alice@example.com",
                  snippet: "Preview alpha",
                  unread: true,
                  flagged: false,
                  has_attachments: false,
                },
                {
                  uid: 202,
                  uid_validity: 1,
                  mailbox_id: 2,
                  mailbox_address: "b@example.com",
                  folder: "INBOX",
                  subject: "Unified Beta",
                  from: "bob@example.com",
                  snippet: "Preview beta",
                  unread: false,
                  flagged: false,
                  has_attachments: false,
                },
              ],
            }),
            { status: 200 },
          );
        }
        if (url.includes("/messages/batch-action")) {
          batchCalls.push({
            url,
            body: init?.body ? JSON.parse(String(init.body)) : null,
          });
          return new Response(JSON.stringify({ ok: true, count: 1 }), {
            status: 200,
          });
        }
        if (url.includes("/messages")) {
          return new Response(
            JSON.stringify({
              mailbox_id: 1,
              mailbox_address: "a@example.com",
              folder: "INBOX",
              total: 1,
              has_more: false,
              messages: [
                {
                  uid: 101,
                  uid_validity: 1,
                  mailbox_id: 1,
                  mailbox_address: "a@example.com",
                  folder: "INBOX",
                  subject: "Single Box Mail",
                  from: "alice@example.com",
                  unread: true,
                  flagged: false,
                  has_attachments: false,
                },
              ],
            }),
            { status: 200 },
          );
        }
        return new Response(
          JSON.stringify({ folders: [{ name: "INBOX", unseen: 1 }] }),
          {
            status: 200,
          },
        );
      },
    );
    globalThis.fetch = fetchMock as unknown as typeof fetch;

    render(<TgAppPage />);

    await screen.findByText("Single Box Mail");
    // Ops tab should be visible since ops_authorized is true
    expect(screen.getByRole("button", { name: "运维" })).toBeTruthy();

    // Switch to Unified Inbox (-1)
    const switcher = screen.getByLabelText("切换邮箱") as HTMLSelectElement;
    fireEvent.change(switcher, { target: { value: "-1" } });

    await waitFor(() => {
      expect(screen.getByText("Unified Alpha")).toBeTruthy();
      expect(screen.getByText("Unified Beta")).toBeTruthy();
    });

    // Enter multi-select mode, select Unified Alpha, and click Mark Read
    fireEvent.click(screen.getByLabelText("批量选择"));
    fireEvent.click(screen.getByText("Unified Alpha"));

    await waitFor(() => {
      expect(screen.getByText("已选 1 封")).toBeTruthy();
    });

    fireEvent.click(screen.getByRole("button", { name: "已读" }));

    await waitFor(() => {
      expect(batchCalls.length).toBe(1);
    });
    expect(batchCalls[0].url).toBe(
      "/_plugin/telegram-bot/app/api/mailboxes/1/messages/batch-action",
    );
    expect(batchCalls[0].body).toEqual({
      folder: "INBOX",
      uids: [101],
      uid_validity: 1,
      action: "read",
    });
  });

  it("clears search without stale query, shows recipients in Sent, prefers Reply-To, and exits detail on error", async () => {
    const requestedUrls: string[] = [];
    const fetchMock = vi.fn(async (input: RequestInfo | URL) => {
      const url = apiPath(input);
      requestedUrls.push(url);
      if (url === "/_plugin/telegram-bot/app/api/auth") {
        return new Response(
          JSON.stringify({
            token: "urmt_test_token",
            expires_at: "2026-12-05T17:00:00Z",
            telegram_user: { id: 5131924767, username: "tiger" },
            bindings: [
              {
                id: 10,
                tenant_id: 1,
                mailbox_id: 1,
                mailbox_address: "alice@example.com",
                telegram_chat_id: 5131924767,
                locale: "zh-CN",
                is_default: true,
                notify_enabled: true,
                auto_summary_on_match: false,
                delegated_scopes: ["mail:read", "mail:write", "mail:send"],
              },
            ],
            ops_authorized: false,
          }),
          { status: 200 },
        );
      }
      if (url.includes("/folders")) {
        return new Response(
          JSON.stringify({
            folders: [
              { name: "INBOX", unseen: 1 },
              { name: "Sent", flags: ["\\Sent"], unseen: 0 },
              { name: "Archive", flags: ["\\Archive"], unseen: 0 },
            ],
          }),
          { status: 200 },
        );
      }
      if (url.includes("/messages/500")) {
        return new Response(
          JSON.stringify({
            error: { code: "NOT_FOUND", message: "Message gone" },
          }),
          { status: 404 },
        );
      }
      if (url.includes("/messages/200")) {
        return new Response(
          JSON.stringify({
            tenant_id: 1,
            mailbox_id: 1,
            folder: "INBOX",
            uid: 200,
            uid_validity: 1,
            subject: "GitHub Alert",
            from: [{ name: "GitHub", email: "noreply@github.com" }],
            reply_to: [
              { name: "Thread Reply", email: "reply+123@reply.github.com" },
            ],
            to: [{ email: "alice@example.com" }],
            text: "Issue updated",
            unread: false,
            flagged: false,
          }),
          { status: 200 },
        );
      }
      if (url.includes("folder=Sent")) {
        return new Response(
          JSON.stringify({
            mailbox_id: 1,
            mailbox_address: "alice@example.com",
            folder: "Sent",
            total: 1,
            has_more: false,
            messages: [
              {
                uid: 300,
                uid_validity: 1,
                subject: "Sent Proposal",
                from: "alice@example.com",
                to: "Client Bob <bob@client.com>",
                unread: false,
                flagged: false,
                has_attachments: false,
              },
            ],
          }),
          { status: 200 },
        );
      }
      return new Response(
        JSON.stringify({
          mailbox_id: 1,
          mailbox_address: "alice@example.com",
          folder: "INBOX",
          total: 2,
          has_more: false,
          messages: [
            {
              uid: 200,
              uid_validity: 1,
              subject: "GitHub Alert",
              from: "GitHub <noreply@github.com>",
              unread: true,
              flagged: false,
              has_attachments: false,
            },
            {
              uid: 500,
              uid_validity: 1,
              subject: "Moved Mail",
              from: "old@example.com",
              unread: false,
              flagged: false,
              has_attachments: false,
            },
          ],
        }),
        { status: 200 },
      );
    });
    globalThis.fetch = fetchMock as unknown as typeof fetch;

    render(<TgAppPage />);
    await screen.findByText("GitHub Alert");

    // 1. Search and clear search -> final request must NOT contain q=invoice
    const searchInput = screen.getByPlaceholderText("搜索主题或发件人...");
    fireEvent.change(searchInput, { target: { value: "invoice" } });
    fireEvent.keyDown(searchInput, { key: "Enter" });
    await waitFor(() => {
      expect(requestedUrls.some((u) => u.includes("q=invoice"))).toBe(true);
    });

    const beforeClearLen = requestedUrls.length;
    fireEvent.click(screen.getByLabelText("清空搜索"));
    await waitFor(() => {
      expect(requestedUrls.length).toBeGreaterThan(beforeClearLen);
    });
    expect(requestedUrls[requestedUrls.length - 1]).not.toContain("q=");

    // 2. Failing detail fetch returns to list with error instead of stuck skeleton
    fireEvent.click(screen.getByText("Moved Mail"));
    await waitFor(() => {
      expect(screen.getByText("Message gone")).toBeTruthy();
      expect(screen.getByText("GitHub Alert")).toBeTruthy();
    });

    // 3. Sent folder displays recipient instead of self address
    fireEvent.click(screen.getByRole("button", { name: "已发送" }));
    await waitFor(() => {
      expect(screen.getByText("Client Bob")).toBeTruthy();
      expect(screen.getByText("Sent Proposal")).toBeTruthy();
    });

    // 4. Back to INBOX -> open GitHub Alert -> click Reply -> pre-fills Reply-To address
    fireEvent.click(screen.getAllByRole("button", { name: /收件箱/ })[0]);
    fireEvent.click(await screen.findByText("GitHub Alert"));
    await screen.findByText("Issue updated");
    fireEvent.click(screen.getByRole("button", { name: "回复" }));
    await waitFor(() => {
      const toInput = document.querySelector(
        'input[value="reply+123@reply.github.com"]',
      );
      expect(toInput).toBeTruthy();
    });
  });

  it.each([false, true])(
    "supports filtering, moving, settings, safe draft handoff and undo (sandbox %s)",
    async (sandbox) => {
      vi.spyOn(bridge, "isSandboxedMiniApp").mockReturnValue(sandbox);
      const requestedUrls: string[] = [];
      const prefPatches: unknown[] = [];
      const moveCalls: unknown[] = [];
      const sendCalls: unknown[] = [];
      let allowAllImages = false;
      let trustedSenders: string[] = [];

      const fetchMock = vi.fn(
        async (input: RequestInfo | URL, init?: RequestInit) => {
          const url = apiPath(input);
          requestedUrls.push(url);
          if (url === "/_plugin/telegram-bot/app/api/auth") {
            return new Response(
              JSON.stringify({
                token: "urmt_test_token",
                expires_at: "2026-12-05T17:00:00Z",
                telegram_user: { id: 5131924767, username: "tiger" },
                bindings: [
                  {
                    id: 10,
                    tenant_id: 1,
                    mailbox_id: 1,
                    mailbox_address: "alice@example.com",
                    telegram_chat_id: 5131924767,
                    locale: "zh-CN",
                    is_default: true,
                    notify_enabled: true,
                    auto_summary_on_match: false,
                    delegated_scopes: ["mail:read", "mail:write", "mail:send"],
                  },
                ],
                ops_authorized: false,
              }),
              { status: 200 },
            );
          }
          if (url.endsWith("/preferences/app")) {
            if (init?.method === "PATCH")
              prefPatches.push(JSON.parse(String(init.body)));
            return Response.json({ autoMarkRead: true });
          }
          if (url === "/_plugin/telegram-bot/app/api/mailboxes/1/preferences") {
            if (init?.method === "PATCH") {
              const patch = JSON.parse(String(init.body)) as {
                allow_all_remote_images?: boolean;
                add_trusted_sender?: string;
                remove_trusted_sender?: string;
              };
              prefPatches.push(patch);
              if (typeof patch.allow_all_remote_images === "boolean") {
                allowAllImages = patch.allow_all_remote_images;
              }
              if (patch.add_trusted_sender) {
                trustedSenders = [...trustedSenders, patch.add_trusted_sender];
              }
              if (patch.remove_trusted_sender) {
                trustedSenders = trustedSenders.filter(
                  (s) => s !== patch.remove_trusted_sender,
                );
              }
            }
            return new Response(
              JSON.stringify({
                allow_all_remote_images: allowAllImages,
                trusted_image_senders: trustedSenders,
                signature_text: "Best,\nTiger",
                quota_used_bytes: 1024 * 1024,
                quota_limit_bytes: 10 * 1024 * 1024,
              }),
              { status: 200 },
            );
          }
          if (url.includes("/folders")) {
            return new Response(
              JSON.stringify({
                folders: [
                  { name: "INBOX", unseen: 1 },
                  { name: "Drafts", flags: ["\\Drafts"], unseen: 0 },
                  { name: "Work", unseen: 0 },
                ],
              }),
              { status: 200 },
            );
          }
          if (url.includes("/messages/101/move")) {
            moveCalls.push(JSON.parse(String(init?.body)));
            return new Response(JSON.stringify({ status: "ok" }), {
              status: 200,
            });
          }
          if (url.includes("/messages/101")) {
            return new Response(
              JSON.stringify({
                tenant_id: 1,
                mailbox_id: 1,
                folder: "INBOX",
                uid: 101,
                uid_validity: 1,
                subject: "Newsletter",
                from: [{ name: "News", email: "news@example.com" }],
                to: [{ email: "alice@example.com" }],
                text: "Plain news",
                html: "<p>Hello</p>",
                has_remote_images: true,
                remote_images_loaded: false,
                unread: false,
                flagged: false,
              }),
              { status: 200 },
            );
          }
          if (url.includes("/messages/401")) {
            return new Response(
              JSON.stringify({
                tenant_id: 1,
                mailbox_id: 1,
                folder: "Drafts",
                uid: 401,
                uid_validity: 1,
                subject: "Draft Subject",
                from: [{ email: "alice@example.com" }],
                to: [{ email: "friend@example.com" }],
                text: "Draft body text",
                attachments: [
                  {
                    part_id: "1",
                    filename: "draft.pdf",
                    size_bytes: 12,
                    content_type: "application/pdf",
                  },
                ],
                unread: false,
                flagged: false,
              }),
              { status: 200 },
            );
          }
          if (url.includes("folder=Drafts")) {
            return new Response(
              JSON.stringify({
                mailbox_id: 1,
                mailbox_address: "alice@example.com",
                folder: "Drafts",
                total: 1,
                has_more: false,
                messages: [
                  {
                    uid: 401,
                    uid_validity: 1,
                    subject: "Draft Subject",
                    from: "alice@example.com",
                    to: "friend@example.com",
                    unread: false,
                    flagged: false,
                    has_attachments: false,
                  },
                ],
              }),
              { status: 200 },
            );
          }
          if (url.includes("/send-queue")) {
            const { action, key } = JSON.parse(String(init?.body));
            if (action === "list")
              return Response.json({
                items: [
                  {
                    id: 74,
                    key: "failed-key",
                    status: "failed",
                    last_error: "COMPOSE_HOOK_REJECTED",
                    server_time: new Date().toISOString(),
                    send_at: new Date().toISOString(),
                  },
                  {
                    id: 75,
                    key: "draft-key",
                    status: "pending",
                    draft_folder: "Drafts",
                    draft_uid: 401,
                    draft_uidvalidity: 1,
                    server_time: new Date().toISOString(),
                    send_at: new Date(Date.now() + 60000).toISOString(),
                  },
                ],
              });
            return Response.json({
              id: 1,
              key,
              status: action === "cancel" ? "cancelled" : "pending",
              cancelled: action === "cancel",
              server_time: new Date().toISOString(),
              send_at: new Date(Date.now() + 5000).toISOString(),
            });
          }
          if (url === "/_plugin/telegram-bot/app/api/mailboxes/1/send") {
            sendCalls.push(JSON.parse(String(init?.body)));
            return new Response(JSON.stringify({ status: "ok" }), {
              status: 200,
            });
          }
          if (url.includes("/contacts")) {
            return new Response(JSON.stringify({ contacts: [] }), {
              status: 200,
            });
          }
          return new Response(
            JSON.stringify({
              mailbox_id: 1,
              mailbox_address: "alice@example.com",
              folder: "INBOX",
              total: 1,
              has_more: false,
              messages: [
                {
                  uid: 101,
                  uid_validity: 1,
                  subject: "Newsletter",
                  from: "News <news@example.com>",
                  unread: true,
                  flagged: true,
                  has_attachments: false,
                },
              ],
            }),
            { status: 200 },
          );
        },
      );
      globalThis.fetch = fetchMock as unknown as typeof fetch;

      render(<TgAppPage />);
      await screen.findByText("Newsletter");

      // 1. Starred filter triggers starred_only=true
      fireEvent.click(screen.getByRole("button", { name: "星标" }));
      await waitFor(() => {
        expect(requestedUrls.some((u) => u.includes("starred_only=true"))).toBe(
          true,
        );
      });

      // 2. Open message -> Trust sender & Move to folder
      fireEvent.click(screen.getByText("Newsletter"));
      await screen.findByText("信任发件人");
      fireEvent.click(screen.getByRole("button", { name: "信任发件人" }));
      await waitFor(() => {
        expect(prefPatches).toContainEqual({
          add_trusted_sender: "news@example.com",
        });
      });

      fireEvent.click(screen.getByRole("button", { name: "移动" }));
      fireEvent.click(await screen.findByRole("button", { name: "Work" }));
      await waitFor(() => {
        expect(moveCalls).toEqual([
          { folder: "INBOX", target_folder: "Work", uid_validity: 1 },
        ]);
      });

      // 3. A queued draft is locked and must never open from the incomplete preview.
      expect(
        await screen.findByText("发送被策略拒绝，请检查网页版草稿箱"),
      ).toBeTruthy();
      fireEvent.click(screen.getByRole("button", { name: "隐藏状态" }));
      fireEvent.click(screen.getByRole("button", { name: "草稿" }));
      fireEvent.click(await screen.findByText("Draft Subject"));
      if (sandbox) {
        expect(
          await screen.findByDisplayValue(
            window.location.origin + "/workspace/mail",
          ),
        ).toBeTruthy();
        expect(
          screen.queryByRole("link", { name: "打开网页版邮箱" }),
        ).toBeNull();
      } else {
        const handoff = await screen.findByRole("link", {
          name: "打开网页版邮箱",
        });
        expect(handoff.getAttribute("href")).toBe("/workspace/mail");
      }
      expect(screen.getByText(/核对发送排期/)).toBeTruthy();
      expect(screen.queryByRole("button", { name: "发送邮件" })).toBeNull();
      expect(screen.queryByRole("button", { name: "继续编辑草稿" })).toBeNull();
      expect(screen.queryByRole("button", { name: "回复" })).toBeNull();
      fireEvent.click(screen.getByRole("button", { name: "返回" }));
      fireEvent.click(await screen.findByRole("button", { name: "写邮件" }));
      expect(screen.queryByDisplayValue("friend@example.com")).toBeNull();
      fireEvent.change(screen.getByPlaceholderText("alice@example.com"), {
        target: { value: "friend@example.com" },
      });
      fireEvent.change(screen.getByPlaceholderText("输入邮件正文..."), {
        target: { value: "Separate message" },
      });

      // 4. Send triggers 5s undo banner; clicking Undo restores compose without calling /send
      fireEvent.click(screen.getByRole("button", { name: "发送邮件" }));
      const confirmNew = await screen.findByRole("button", {
        name: "tg_app.mini_send_new",
      });
      expect((confirmNew as HTMLButtonElement).disabled).toBe(true);
      fireEvent.click(
        screen.getByRole("checkbox", { name: "tg_app.mini_verified" }),
      );
      fireEvent.click(confirmNew);
      await waitFor(() =>
        expect(screen.getAllByRole("button", { name: "撤销" })).toHaveLength(2),
      );
      fireEvent.click(screen.getAllByRole("button", { name: "撤销" })[0]);
      await waitFor(() => {
        const toInput = document.querySelector(
          'input[value="friend@example.com"]',
        );
        expect(toInput).toBeTruthy();
      });
      expect(sendCalls.length).toBe(0);

      // 5. Settings -> toggle Webmail-synced remote images & general auto-mark-read
      fireEvent.click(screen.getByRole("button", { name: "设置" }));
      const remoteToggle = await screen.findByLabelText("默认自动加载远程图片");
      fireEvent.click(remoteToggle);
      await waitFor(() => {
        expect(prefPatches).toContainEqual({ allow_all_remote_images: true });
      });
      const autoReadToggle = screen.getByLabelText("打开邮件自动标为已读");
      fireEvent.click(autoReadToggle);
      await waitFor(() =>
        expect(prefPatches).toContainEqual({ autoMarkRead: false }),
      );
    },
  );

  it("hides bottom nav and anchors opaque reply footer at bottom-0 in detail view, and hides duplicate back button when native BackButton exists", async () => {
    let backCallback: (() => void) | undefined;
    const backButton = {
      show: vi.fn(),
      hide: vi.fn(),
      onClick: vi.fn((cb: () => void) => {
        backCallback = cb;
      }),
      offClick: vi.fn(),
    };
    const nativeWa = {
      initData:
        "auth_date=1796459000&user=%7B%22id%22%3A5131924767%7D&hash=abc",
      ready: vi.fn(),
      expand: vi.fn(),
      colorScheme: "light" as const,
      BackButton: backButton,
    };
    sdkMocks.loadTelegramSDK.mockResolvedValue(nativeWa);
    sdkMocks.getTelegramWebApp.mockReturnValue(nativeWa);

    const fetchMock = vi.fn(async (input: RequestInfo | URL) => {
      const url = apiPath(input);
      if (url === "/_plugin/telegram-bot/app/api/auth") {
        return new Response(
          JSON.stringify({
            token: "urmt_test_token",
            expires_at: "2026-12-05T17:00:00Z",
            telegram_user: { id: 5131924767, username: "tiger" },
            bindings: [
              {
                id: 10,
                tenant_id: 1,
                mailbox_id: 1,
                mailbox_address: "alice@example.com",
                notify_enabled: true,
                notify_filter: [],
                delegated_scopes: ["mail:read", "mail:send", "mail:write"],
              },
            ],
            ops_authorized: false,
          }),
          { status: 200 },
        );
      }
      if (
        url.startsWith("/_plugin/telegram-bot/app/api/mailboxes/1/messages?")
      ) {
        return new Response(
          JSON.stringify({
            mailbox_id: 1,
            folder: "INBOX",
            total: 1,
            has_more: false,
            messages: [
              {
                uid: 99,
                uid_validity: 1,
                subject: "SMART Alert",
                from: "root <root@pve.w>",
                snippet: "Offline uncorrectable sectors",
                date: "2026-12-05T10:00:00Z",
                seen: false,
                flagged: false,
              },
            ],
          }),
          { status: 200 },
        );
      }
      if (
        url.startsWith("/_plugin/telegram-bot/app/api/mailboxes/1/messages/99")
      ) {
        return new Response(
          JSON.stringify({
            mailbox_id: 1,
            folder: "INBOX",
            uid: 99,
            uid_validity: 1,
            subject: "SMART Alert",
            from: [{ name: "root", email: "root@pve.w" }],
            to: [{ email: "alice@example.com" }],
            date: "2026-12-05T10:00:00Z",
            seen: true,
            flagged: false,
            text: "Device: /dev/sdg",
            attachments: [],
          }),
          { status: 200 },
        );
      }
      if (url === "/_plugin/telegram-bot/app/api/mailboxes/1/preferences") {
        return new Response(JSON.stringify({}), { status: 200 });
      }
      return new Response(
        JSON.stringify({ folders: [{ name: "INBOX", unseen: 1 }] }),
        { status: 200 },
      );
    });
    globalThis.fetch = fetchMock as unknown as typeof fetch;

    render(<TgAppPage />);

    const rowSubject = await screen.findByText("SMART Alert");
    expect(
      screen.getByRole("navigation", { name: "Mini App Navigation" }),
    ).toBeTruthy();

    fireEvent.click(rowSubject);

    await waitFor(() => {
      expect(screen.getByText("Device: /dev/sdg")).toBeTruthy();
    });

    // Bottom tab bar is hidden in detail view
    expect(
      screen.queryByRole("navigation", { name: "Mini App Navigation" }),
    ).toBeNull();

    // Duplicate in-page back button is hidden when Telegram BackButton is available
    expect(screen.queryByRole("button", { name: "返回" })).toBeNull();
    expect(backButton.show).toHaveBeenCalled();

    // Reply footer is anchored at bottom-0 with opaque background (no /95)
    const replyBtn = screen.getByRole("button", { name: "回复" });
    const footer = replyBtn.parentElement;
    expect(footer?.className).toContain("bottom-0");
    expect(footer?.className).not.toContain("bottom-14");
    expect(footer?.className).not.toContain("/95");

    // Native BackButton returns to inbox and restores bottom navigation
    expect(backCallback).toBeDefined();
    act(() => {
      backCallback?.();
    });

    await waitFor(() => {
      expect(
        screen.getByRole("navigation", { name: "Mini App Navigation" }),
      ).toBeTruthy();
    });
  });

  it("hides duplicate in-page send button when Telegram native MainButton is available", async () => {
    const mainButton = {
      setText: vi.fn(),
      show: vi.fn(),
      hide: vi.fn(),
      enable: vi.fn(),
      disable: vi.fn(),
      showProgress: vi.fn(),
      hideProgress: vi.fn(),
      onClick: vi.fn(),
      offClick: vi.fn(),
    };
    const nativeWa = {
      initData:
        "auth_date=1796459000&user=%7B%22id%22%3A5131924767%7D&hash=abc",
      ready: vi.fn(),
      expand: vi.fn(),
      colorScheme: "light" as const,
      MainButton: mainButton,
    };
    sdkMocks.loadTelegramSDK.mockResolvedValue(nativeWa);
    sdkMocks.getTelegramWebApp.mockReturnValue(nativeWa);

    const fetchMock = vi.fn(async (input: RequestInfo | URL) => {
      const url = apiPath(input);
      if (url === "/_plugin/telegram-bot/app/api/auth") {
        return new Response(
          JSON.stringify({
            token: "urmt_test_token",
            expires_at: "2026-12-05T17:00:00Z",
            telegram_user: { id: 5131924767, username: "tiger" },
            bindings: [
              {
                id: 10,
                tenant_id: 1,
                mailbox_id: 1,
                mailbox_address: "alice@example.com",
                notify_enabled: true,
                notify_filter: [],
                delegated_scopes: ["mail:read", "mail:send", "mail:write"],
              },
            ],
            ops_authorized: false,
          }),
          { status: 200 },
        );
      }
      if (
        url.startsWith("/_plugin/telegram-bot/app/api/mailboxes/1/messages?")
      ) {
        return new Response(
          JSON.stringify({
            mailbox_id: 1,
            folder: "INBOX",
            total: 0,
            has_more: false,
            messages: [],
          }),
          { status: 200 },
        );
      }
      if (url === "/_plugin/telegram-bot/app/api/mailboxes/1/preferences") {
        return new Response(JSON.stringify({}), { status: 200 });
      }
      return new Response(
        JSON.stringify({ folders: [{ name: "INBOX", unseen: 0 }] }),
        { status: 200 },
      );
    });
    globalThis.fetch = fetchMock as unknown as typeof fetch;

    render(<TgAppPage />);

    const composeTab = await screen.findByRole("button", { name: "写邮件" });
    fireEvent.click(composeTab);

    await waitFor(() => {
      expect(screen.getByText("撰写邮件")).toBeTruthy();
      expect(mainButton.show).toHaveBeenCalled();
    });
    expect(screen.queryByRole("button", { name: "发送邮件" })).toBeNull();
  });

  it("expands HTML email iframe height from contentDocument even before onLoad fires", async () => {
    const fetchMock = vi.fn(async (input: RequestInfo | URL) => {
      const url = apiPath(input);
      if (url === "/_plugin/telegram-bot/app/api/auth") {
        return new Response(
          JSON.stringify({
            token: "urmt_test_token",
            expires_at: "2026-12-05T17:00:00Z",
            telegram_user: { id: 5131924767, username: "tiger" },
            bindings: [
              {
                id: 10,
                tenant_id: 1,
                mailbox_id: 1,
                mailbox_address: "alice@example.com",
                notify_enabled: true,
                notify_filter: [],
                delegated_scopes: ["mail:read", "mail:send", "mail:write"],
              },
            ],
            ops_authorized: false,
          }),
          { status: 200 },
        );
      }
      if (
        url.startsWith("/_plugin/telegram-bot/app/api/mailboxes/1/messages?")
      ) {
        return new Response(
          JSON.stringify({
            mailbox_id: 1,
            folder: "INBOX",
            total: 1,
            has_more: false,
            messages: [
              {
                uid: 77,
                uid_validity: 1,
                subject: "Hilton Honors Promo",
                from: "Hilton Honors <noreply@h5.hilton.com>",
                snippet: "Earn 3000 bonus points",
                date: "2026-12-05T10:00:00Z",
                seen: false,
                flagged: false,
              },
            ],
          }),
          { status: 200 },
        );
      }
      if (
        url.startsWith("/_plugin/telegram-bot/app/api/mailboxes/1/messages/77")
      ) {
        return new Response(
          JSON.stringify({
            mailbox_id: 1,
            folder: "INBOX",
            uid: 77,
            uid_validity: 1,
            subject: "Hilton Honors Promo",
            from: [{ name: "Hilton Honors", email: "noreply@h5.hilton.com" }],
            to: [{ email: "alice@example.com" }],
            date: "2026-12-05T10:00:00Z",
            seen: true,
            flagged: false,
            html: "<div>Long HTML body</div>",
            attachments: [],
          }),
          { status: 200 },
        );
      }
      if (url === "/_plugin/telegram-bot/app/api/mailboxes/1/preferences") {
        return new Response(JSON.stringify({}), { status: 200 });
      }
      return new Response(
        JSON.stringify({ folders: [{ name: "INBOX", unseen: 1 }] }),
        { status: 200 },
      );
    });
    globalThis.fetch = fetchMock as unknown as typeof fetch;

    render(<TgAppPage />);

    fireEvent.click(await screen.findByText("Hilton Honors Promo"));

    const iframe = (await screen.findByTitle(
      "Hilton Honors Promo",
    )) as HTMLIFrameElement;

    const fakeWrap = document.createElement("div");
    fakeWrap.className = "urmail-email-wrap";
    const fakeBody = document.createElement("body");
    fakeBody.appendChild(fakeWrap);
    Object.defineProperty(fakeBody, "scrollHeight", {
      value: 1400,
      configurable: true,
    });
    const fakeDoc = {
      readyState: "interactive",
      body: fakeBody,
      documentElement: fakeBody,
      querySelector: (sel: string) =>
        sel === ".urmail-email-wrap" ? fakeWrap : null,
      querySelectorAll: () => [],
    };
    Object.defineProperty(iframe, "contentDocument", {
      value: fakeDoc,
      configurable: true,
    });

    await waitFor(() => {
      expect(iframe.style.height).toBe("1416px");
    });
  });
  it("checks recovery on a send failure", async () => {
    let attempts = 0;
    const saves: unknown[] = [];
    globalThis.fetch = vi.fn(
      async (input: RequestInfo | URL, init?: RequestInit) => {
        const url = apiPath(input);
        if (url.endsWith("/auth"))
          return Response.json({
            token: "fake",
            telegram_user: { id: 1 },
            content_policy: "allow_send",
            bindings: [
              {
                mailbox_id: 1,
                mailbox_address: "alice@example.com",
                is_default: true,
                content_policy: "allow_send",
                delegated_scopes: ["mail:read", "mail:send"],
              },
            ],
          });
        if (url.endsWith("/drafts")) {
          saves.push(JSON.parse(String(init?.body)));
          return Response.json({
            uid: 9,
            uid_validity: 7,
            draft_version: "v1",
          });
        }
        if (url.includes("/send-queue")) {
          const req = JSON.parse(String(init?.body));
          if (req.action === "list") return Response.json({ items: [] });
          expect(req).toMatchObject({
            draft_uid: 9,
            draft_uid_validity: 7,
            draft_version: "v1",
          });
          attempts++;
          return Response.json({ error: "INVALID_PARAMS" }, { status: 400 });
        }
        return Response.json({
          messages: [],
          folders: [{ name: "INBOX" }],
          contacts: [],
        });
      },
    ) as unknown as typeof fetch;
    render(<TgAppPage />);
    fireEvent.click(await screen.findByRole("button", { name: "写邮件" }));
    fireEvent.change(screen.getByPlaceholderText("alice@example.com"), {
      target: { value: "bob@example.com" },
    });
    fireEvent.change(screen.getByPlaceholderText("输入邮件正文..."), {
      target: { value: "review draft body" },
    });
    await screen.findByText("草稿已自动保存");
    expect(saves).toEqual([
      expect.objectContaining({
        body: "review draft body",
        to: ["bob@example.com"],
      }),
    ]);
    fireEvent.click(screen.getByRole("button", { name: "发送邮件" }));
    await screen.findByText(/未确认入队/);
    expect(attempts).toBeGreaterThan(0);
    expect(saves).toEqual([
      expect.objectContaining({
        body: "review draft body",
        to: ["bob@example.com"],
      }),
    ]);
    expect(
      (screen.getByPlaceholderText("输入邮件正文...") as HTMLTextAreaElement)
        .value,
    ).toBe("review draft body");
  }, 10000);

  it("requires confirmation after an edited submission conflicts and rechecks for a late receipt", async () => {
    const calls: string[] = [];
    const drafts: string[] = [];
    let releaseList!: () => void;
    const list = new Promise<void>((resolve) => {
      releaseList = resolve;
    });
    const listStarted = vi.fn();
    globalThis.fetch = vi.fn(
      async (input: RequestInfo | URL, init?: RequestInit) => {
        const url = apiPath(input);
        if (url.endsWith("/auth"))
          return Response.json({
            token: "fixture",
            telegram_user: { id: 1 },
            content_policy: "allow_send",
            bindings: [
              {
                mailbox_id: 85,
                mailbox_address: "alice@example.com",
                is_default: true,
                content_policy: "allow_send",
                delegated_scopes: ["mail:read", "mail:send"],
              },
            ],
          });
        if (url.endsWith("/drafts") || url.endsWith("/drafts/9")) {
          drafts.push(JSON.parse(String(init?.body)).body);
          return Response.json({
            uid: 8 + drafts.length,
            uid_validity: 7,
            draft_version: "v" + drafts.length,
          });
        }
        if (url.includes("/send-queue")) {
          const { action, key } = JSON.parse(String(init?.body));
          if (action === "list") {
            listStarted();
            await list;
            return Response.json({ items: [] });
          }
          calls.push(action);
          if (calls.length === 1)
            return Response.json(
              { error: "MAIL_QUEUE_ERROR" },
              { status: 503 },
            );
          if (calls.length === 2)
            return Response.json({ error: "NOT_FOUND" }, { status: 404 });
          if (calls.length === 3)
            return Response.json(
              { error: "IDEMPOTENCY_CONFLICT" },
              { status: 409 },
            );
          return Response.json({
            id: 80,
            key,
            status: "sent",
            send_at: new Date().toISOString(),
            server_time: new Date().toISOString(),
          });
        }
        return Response.json({
          messages: [],
          folders: [{ name: "INBOX" }],
          contacts: [],
        });
      },
    ) as unknown as typeof fetch;
    render(<TgAppPage />);
    fireEvent.click(await screen.findByRole("button", { name: "写邮件" }));
    await waitFor(() => expect(listStarted).toHaveBeenCalled());
    await act(async () => releaseList());
    fireEvent.change(screen.getByPlaceholderText("alice@example.com"), {
      target: { value: "friend@example.com" },
    });
    const body = screen.getByPlaceholderText("输入邮件正文...");
    const send = () =>
      fireEvent.click(screen.getByRole("button", { name: "发送邮件" }));
    fireEvent.change(body, { target: { value: "initial" } });
    await screen.findByText("草稿已自动保存");
    send();
    await screen.findByText(/未确认入队/);
    fireEvent.change(body, { target: { value: "edited" } });
    send();
    await screen.findByText(/内容已更改/);
    expect(calls).toEqual(["submit", "query", "submit"]);
    expect(drafts).toEqual(["initial", "edited"]);
    sdkMocks.confirmTelegramAction.mockResolvedValueOnce(false);
    await act(async () => {
      send();
    });
    expect(sdkMocks.confirmTelegramAction).toHaveBeenCalledTimes(1);
    expect(calls).toHaveLength(3);
    send();
    await screen.findByText(/已查到上一次提交/);
    expect(calls).toEqual(["submit", "query", "submit", "query"]);
    expect(screen.getByDisplayValue("edited")).toBeTruthy();
  });

  it("checks touch cancellation", async () => {
    const writes: string[] = [];
    globalThis.fetch = vi.fn(
      async (input: RequestInfo | URL, init: RequestInit) => {
        const url = apiPath(input);
        if (url.endsWith("/auth"))
          return Response.json({
            token: "fake",
            telegram_user: { id: 1 },
            content_policy: "allow_send",
            bindings: [
              {
                mailbox_id: 1,
                mailbox_address: "alice@example.com",
                is_default: true,
                content_policy: "allow_send",
                delegated_scopes: ["mail:read", "mail:write", "mail:send"],
              },
            ],
          });
        if (init?.method === "POST" && !url.includes("/send-queue"))
          writes.push(String(init.body));
        return Response.json({
          messages: [
            {
              uid: 1,
              uid_validity: 1,
              subject: "Review message",
              from: "test@example.org",
              unread: true,
            },
          ],
          total: 1,
          folders: [{ name: "INBOX" }],
          contacts: [],
        });
      },
    ) as unknown as typeof fetch;
    render(<TgAppPage />);
    const row = (await screen.findByText("Review message")).closest(
      '[role="button"]',
    ) as HTMLElement;
    fireEvent.touchStart(row, { touches: [{ clientX: 200, clientY: 100 }] });
    fireEvent.touchMove(row, { touches: [{ clientX: 105, clientY: 100 }] });
    expect(row.style.transform).toBe("translateX(-95px)");
    fireEvent.touchCancel(row);
    await act(async () => {});

    expect(writes.length).toBe(0);
  });

  interface MailCall {
    path: string;
    query: URLSearchParams;
    body: Record<string, unknown>;
    method: string;
  }
  function mailboxFixture(
    scopes: string[],
    reply: (call: MailCall) => Response | Promise<Response> | undefined,
    binding: Record<string, unknown> = {},
  ) {
    const calls: MailCall[] = [];
    globalThis.fetch = vi.fn(
      async (input: RequestInfo | URL, init?: RequestInit) => {
        const { pathname, searchParams } = new URL(
          apiPath(input),
          "https://fixture.invalid",
        );
        const path = pathname.replace("/_plugin/telegram-bot/app/api", "");
        const call = {
          path,
          query: searchParams,
          body: init?.body ? JSON.parse(String(init.body)) : {},
          method: init?.method ?? "GET",
        };
        calls.push(call);
        if (
          path === "/me" ||
          (path === "/auth" &&
            calls.filter((c) => c.path === "/auth").length > 1)
        ) {
          const override = reply(call);
          if (override) return override;
        }
        if (path === "/auth" || path === "/me")
          return Response.json({
            token: "fixture",
            telegram_user: { id: 1 },
            content_policy: "allow_send",
            bindings: [51, 52].map((mailbox_id) => ({
              mailbox_id,
              mailbox_address: "box" + mailbox_id + "@example.org",
              delegated_scopes: scopes,
              content_policy: "allow_send",
              id: 100 + mailbox_id,
              notify_enabled: true,
              ...binding,
            })),
          });
        const result = reply(call);
        if (result) return result;
        if (path.endsWith("/preferences/app"))
          return Response.json({ autoMarkRead: true });
        if (path.endsWith("/folders"))
          return Response.json({
            folders: [{ name: "INBOX" }, { name: "Drafts" }],
          });
        if (path.endsWith("/messages"))
          return Response.json({
            messages: [
              {
                uid: 19,
                uid_validity: 7,
                subject: "Original",
                from: "person@example.org",
                unread: true,
              },
            ],
            total: 2,
            has_more: true,
          });
        if (path.endsWith("/messages/19"))
          return Response.json({
            mailbox_id: 51,
            folder: "INBOX",
            uid: 19,
            uid_validity: 7,
            subject: "Original",
            text: "Body",
            from: [{ email: "person@example.org" }],
            unread: true,
          });
        if (path.endsWith("/action")) return Response.json({ status: "ok" });
        return Response.json({ contacts: [], items: [] });
      },
    ) as typeof fetch;
    render(<TgAppPage />);
    return calls;
  }
  const access = ["mail:read", "mail:send", "mail:write"];
  it.each([false, true])(
    "reads without side effects and checks scoped writes (%s)",
    async (write) => {
      const calls = mailboxFixture(
        write ? access : access.slice(0, 2),
        () => undefined,
      );
      fireEvent.click(await screen.findByText("Original"));
      await screen.findByText("Body");
      const read = calls.find((c) => c.path.endsWith("/messages/19"));
      expect(read?.query.get("mark_seen")).toBe("0");
      expect(read?.query.get("uid_validity")).toBe("7");
      const actions = calls.filter((c) => c.path.endsWith("/action"));
      expect(actions.map((c) => c.body)).toEqual(
        write ? [{ folder: "INBOX", action: "read", uid_validity: 7 }] : [],
      );
      expect(!!screen.queryByRole("button", { name: "标为未读" })).toBe(write);
      expect(!!screen.queryByRole("button", { name: "垃圾" })).toBe(write);
      expect(screen.queryByRole("button", { name: "删除" })).toBeNull();
      fireEvent.click(screen.getByRole("button", { name: "返回" }));
      expect(
        screen.getByText("Original").className.includes("font-semibold"),
      ).toBe(!write);
    },
  );
  it("keeps the active search for pagination, expires changed selections and clears stale rows on switch failure", async () => {
    let replacement = false;
    const calls = mailboxFixture(access, (c) => {
      if (c.path === "/mailboxes/52/messages")
        return Response.json({ error: "OFFLINE" }, { status: 502 });
      if (c.path.endsWith("/messages") && replacement)
        return Response.json({
          messages: [
            {
              uid: 19,
              uid_validity: 8,
              subject: "Replacement",
              from: "new@example.org",
            },
          ],
        });
    });
    await screen.findByText("Original");
    fireEvent.change(screen.getByPlaceholderText(/搜索主题/), {
      target: { value: "not submitted" },
    });
    fireEvent.click(screen.getByText(/加载更多/));
    await waitFor(() =>
      expect(
        calls.some((c) => c.query.get("offset") === "1" && !c.query.has("q")),
      ).toBe(true),
    );
    fireEvent.click(screen.getByRole("button", { name: "批量选择" }));
    fireEvent.click(screen.getByText("Original"));
    await screen.findByText("已选 1 封");
    replacement = true;
    fireEvent.click(screen.getByRole("button", { name: "刷新" }));
    await screen.findByText("Replacement");
    expect(screen.queryByText("已选 1 封")).toBeNull();
    fireEvent.change(screen.getByRole("combobox"), { target: { value: "52" } });
    await screen.findByText("OFFLINE");
    expect(screen.queryByText("Replacement")).toBeNull();
    expect(screen.queryByRole("button", { name: "批量选择" })).toBeNull();
  });
  it("rejects legacy deep links without a generation and does not fetch their UID", async () => {
    history.replaceState(null, "", "?mb=51&folder=INBOX&uid=19");
    try {
      const calls = mailboxFixture(access, () => undefined);
      await screen.findByText("tg_app.mini_stale");
      expect(calls.some((c) => c.path.endsWith("/19"))).toBe(false);
    } finally {
      history.replaceState(null, "", "/");
    }
  });
  it.each([
    ["inherit", "inherit", "default_off"],
    ["inherit", "on", "enabled"],
    ["inherit", "off", "mailbox_off"],
    ["inherit", "unknown", "unknown_off"],
    ["on", "inherit", "enabled"],
    ["on", "on", "enabled"],
    ["on", "off", "mailbox_off"],
    ["on", "unknown", "unknown_off"],
    ["off", "inherit", "binding_off"],
    ["off", "on", "binding_off"],
    ["off", "off", "both_off"],
    ["off", "unknown", "binding_off"],
    ["on", undefined, "unknown_off"],
    [undefined, "on", "unavailable"],
  ] as const)(
    "explains automatic summaries for link %s and mailbox %s",
    async (local, workspace, expected) => {
      mailboxFixture(access, () => undefined, {
        summary_mode: local,
        workspace_summary_mode: workspace,
        auto_summary_on_match: true,
      });
      fireEvent.click(await screen.findByRole("button", { name: "设置" }));
      const select = screen.getByRole("combobox", {
        name: "tg_app.auto_summary_toggle",
      }) as HTMLSelectElement;
      expect(select.value).toBe(local ?? "unknown");
      expect(select.disabled).toBe(!local);
      expect(screen.getByText("tg_app.auto_summary_" + expected)).toBeTruthy();
    },
  );
  it.each([
    [{ notify_enabled: false }, "muted"],
    [{ content_policy: "notify_only" }, "restricted"],
    [{ delegated_scopes: [] }, "restricted"],
  ] as const)(
    "shows policy and mute constraints for %o",
    async (override, result) => {
      mailboxFixture(access, () => undefined, {
        summary_mode: "on",
        workspace_summary_mode: "on",
        ...override,
      });
      fireEvent.click(await screen.findByRole("button", { name: "设置" }));
      expect(screen.getByText("tg_app.auto_summary_" + result)).toBeTruthy();
    },
  );
  it("saves only the current link's summary mode, awaits confirmation and preserves unsaved filters", async () => {
    let finish!: (response: Response) => void;
    const pending = new Promise<Response>((resolve) => {
      finish = resolve;
    });
    const calls = mailboxFixture(
      access,
      (c) => {
        if (c.path === "/bindings/51") return pending;
      },
      { summary_mode: "off", workspace_summary_mode: "on" },
    );
    fireEvent.click(await screen.findByRole("button", { name: "设置" }));
    const filters = screen.getByPlaceholderText(
      "@github.com, billing@example.com",
    );
    fireEvent.change(filters, { target: { value: "pending@example.com" } });
    const select = screen.getByRole("combobox", {
      name: "tg_app.auto_summary_toggle",
    }) as HTMLSelectElement;
    fireEvent.change(select, { target: { value: "inherit" } });
    expect(select.disabled).toBe(true);
    expect(select.value).toBe("off");
    expect(screen.getByText("tg_app.saving")).toBeTruthy();
    const patches = calls.filter((c) => c.method === "PATCH");
    expect(patches.map((c) => c.body)).toEqual([{ summary_mode: "inherit" }]);
    expect(patches[0].query.get("link_id")).toBe("151");
    finish(
      Response.json({
        binding: {
          id: 151,
          mailbox_id: 51,
          mailbox_address: "box51@example.org",
          delegated_scopes: access,
          notify_enabled: true,
          summary_mode: "inherit",
          workspace_summary_mode: "off",
        },
      }),
    );
    await screen.findByText("tg_app.auto_summary_mailbox_off");
    expect(select.disabled).toBe(false);
    expect(select.value).toBe("inherit");
    expect(screen.getByDisplayValue("pending@example.com")).toBe(filters);
    expect(calls.some((c) => c.path.endsWith("/summarize"))).toBe(false);
  });
  it("refreshes a changed workspace mode and ignores a late read after saving", async () => {
    let release!: (response: Response) => void;
    const pending = new Promise<Response>((resolve) => {
      release = resolve;
    });
    const original = {
      id: 151,
      mailbox_id: 51,
      mailbox_address: "box51@example.org",
      delegated_scopes: access,
      notify_enabled: true,
      summary_mode: "inherit",
    };
    let reads = 0;
    mailboxFixture(
      access,
      (c) => {
        if (c.path === "/me")
          return ++reads === 1
            ? Response.json({
                bindings: [{ ...original, workspace_summary_mode: "off" }],
              })
            : pending;
        if (c.path === "/bindings/51")
          return Response.json({
            binding: {
              ...original,
              summary_mode: "off",
              workspace_summary_mode: "on",
            },
          });
      },
      { summary_mode: "inherit", workspace_summary_mode: "on" },
    );
    const settings = await screen.findByRole("button", { name: "设置" });
    fireEvent.click(settings);
    await screen.findByText("tg_app.auto_summary_mailbox_off");
    fireEvent.click(settings);
    const select = screen.getByRole("combobox", {
      name: "tg_app.auto_summary_toggle",
    }) as HTMLSelectElement;
    fireEvent.change(select, { target: { value: "off" } });
    await screen.findByText("tg_app.auto_summary_binding_off");
    await act(async () =>
      release(
        Response.json({
          bindings: [{ ...original, workspace_summary_mode: "on" }],
        }),
      ),
    );
    expect(select.value).toBe("off");
    expect(screen.getByText("tg_app.auto_summary_binding_off")).toBeTruthy();
  });
  it("keeps the confirmed mode when the update fails", async () => {
    mailboxFixture(
      access,
      (c) =>
        c.path === "/bindings/51"
          ? Response.json({ error: "OFFLINE" }, { status: 503 })
          : undefined,
      { summary_mode: "inherit", workspace_summary_mode: "on" },
    );
    fireEvent.click(await screen.findByRole("button", { name: "设置" }));
    const select = screen.getByRole("combobox", {
      name: "tg_app.auto_summary_toggle",
    }) as HTMLSelectElement;
    fireEvent.change(select, { target: { value: "off" } });
    await screen.findByText("OFFLINE");
    expect(select.disabled).toBe(false);
    expect(select.value).toBe("inherit");
    expect(screen.getByText("tg_app.auto_summary_enabled")).toBeTruthy();
  });
  const waitForInitialQueue = async (calls: MailCall[]) => {
    // The second binding is queried only after the first review has finished.
    await waitFor(() =>
      expect(
        calls.some(
          (c) =>
            c.path === "/mailboxes/52/send-queue" && c.body.action === "list",
        ),
      ).toBe(true),
    );
  };
  function receipt(status: string, age = 0) {
    return Response.json({
      items: [
        {
          id: 701,
          key: "receipt",
          status,
          send_at: new Date(1_000_000).toISOString(),
          server_time: new Date(1_000_000 + age).toISOString(),
        },
      ],
    });
  }
  it("clears a stale warning only after a fresh, successful queue check on re-entry", async () => {
    let answer: () => Response | Promise<Response> = () => receipt("sent");
    const calls = mailboxFixture(access, (c) => {
      if (c.path === "/mailboxes/51/send-queue" && c.body.action === "list")
        return answer();
      if (c.path.endsWith("/drafts"))
        return Response.json({ uid: 2, uid_validity: 4, draft_version: "v1" });
    });
    await screen.findByText("邮件已发送");
    const compose = screen.getByRole("button", { name: "写邮件" });
    const inbox = screen.getByRole("navigation").querySelector("button")!;
    fireEvent.click(compose);
    fireEvent.change(screen.getByPlaceholderText("alice@example.com"), {
      target: { value: "a@example.org" },
    });
    fireEvent.change(screen.getByPlaceholderText("输入邮件正文..."), {
      target: { value: "pending" },
    });
    fireEvent.click(screen.getByRole("button", { name: "发送邮件" }));
    const warning = () => screen.queryByText("tg_app.mini_recent");
    expect(warning()).toBeTruthy();
    const reenter = async () => {
      fireEvent.click(inbox);
      await act(async () => {
        fireEvent.click(compose);
      });
    };
    let resolve!: (value: Response) => void;
    answer = () =>
      new Promise((r) => {
        resolve = r;
      });
    await reenter();
    for (const next of [
      () => receipt("held"),
      () => Response.json({}, { status: 503 }),
      () => Response.json({}),
      () => receipt("sent", 299999),
    ]) {
      answer = next;
      await reenter();
      expect(warning()).toBeTruthy();
    }
    await act(async () => resolve(receipt("sent", 300000)));
    expect(warning()).toBeTruthy();
    answer = () => receipt("sent", 300000);
    await reenter();
    expect(warning()).toBeNull();
    expect(
      (screen.getByRole("button", { name: "发送邮件" }) as HTMLButtonElement)
        .disabled,
    ).toBe(false);
    expect(calls.filter((c) => c.body.action === "submit")).toHaveLength(0);
    const reads = calls.filter((c) => c.body.action === "list").length;
    await reenter();
    expect(calls.filter((c) => c.body.action === "list")).toHaveLength(reads);
  });
  it.each([
    ["Drafts", "草稿", "pending"],
    ["Sent", "已发送", "submitting"],
  ])(
    "refreshes visible %s once on sent and preserves the search input",
    async (folder, label, initial) => {
      let status = initial;
      const calls = mailboxFixture(access, (c) => {
        if (c.path === "/mailboxes/51/send-queue") return receipt(status);
        if (c.path.endsWith("/folders"))
          return Response.json({
            folders: [
              { name: "INBOX" },
              { name: folder, unread: status === "sent" ? 0 : 1 },
            ],
          });
        if (c.query.get("folder") === folder && c.path.endsWith("/messages"))
          return Response.json({
            messages: [
              {
                uid: 11,
                uid_validity: 8,
                subject: status === "sent" ? "New result" : "Before delivery",
                from: "fixture@example.org",
              },
            ],
          });
      });
      fireEvent.click(await screen.findByText(label));
      await screen.findByText("Before delivery");
      fireEvent.change(screen.getByPlaceholderText(/搜索主题/), {
        target: { value: "not submitted" },
      });
      status = "sent";
      await act(async () => {
        window.dispatchEvent(new Event("focus"));
      });
      await screen.findByText("New result");
      expect(screen.getByRole("button", { name: label })).toBeTruthy();
      expect(screen.getByDisplayValue("not submitted")).toBeTruthy();
      await act(async () => {
        window.dispatchEvent(new Event("focus"));
      });
      const lists = calls.filter(
        (c) => c.query.get("folder") === folder && c.path.endsWith("/messages"),
      );
      expect(lists).toHaveLength(2);
      expect(lists[1].query.has("q")).toBe(false);
      expect(calls.filter((c) => c.path.endsWith("/folders"))).toHaveLength(2);
    },
  );
  it.each(["failed", "cancelled", "sent"])(
    "keeps drafts for %s without an active-to-sent transition",
    async (final) => {
      let status = final === "sent" ? "sent" : "preparing";
      const calls = mailboxFixture(access, (c) => {
        if (c.path === "/mailboxes/51/send-queue") return receipt(status);
        if (c.query.get("folder") === "Drafts")
          return Response.json({
            messages: [
              {
                uid: 11,
                uid_validity: 8,
                subject: "Retained draft",
                from: "fixture@example.org",
              },
            ],
          });
      });
      fireEvent.click(await screen.findByText("草稿"));
      await screen.findByText("Retained draft");
      status = final;
      await act(async () => {
        window.dispatchEvent(new Event("focus"));
      });
      expect(screen.getByText("Retained draft")).toBeTruthy();
      expect(
        calls.filter((c) => c.query.get("folder") === "Drafts"),
      ).toHaveLength(1);
    },
  );
  const unauthorized = () =>
    Response.json({ error: "TOKEN_EXPIRED" }, { status: 401 });

  it("keeps the saved draft and original key when queue submission and reauthentication expire", async () => {
    sdkMocks.getTelegramWebApp.mockReturnValue({ initData: "stale" });
    const calls = mailboxFixture(
      access,
      (c) => {
        if (c.path === "/auth" || c.body.action === "submit")
          return unauthorized();
        if (c.path === "/mailboxes/51/send-queue" && c.body.action === "list") {
          const now = new Date().toISOString();
          return Response.json({
            items: [
              {
                id: 11,
                key: "recent",
                status: "sent",
                send_at: now,
                server_time: now,
              },
            ],
          });
        }
        if (c.path.endsWith("/drafts"))
          return Response.json({
            uid: 41,
            uid_validity: 7,
            draft_version: "v1",
          });
      },
      { id: 961 },
    );
    await screen.findByText("邮件已发送");
    const compose = screen.getByRole("button", { name: "写邮件" });
    fireEvent.click(compose);
    fireEvent.change(screen.getByPlaceholderText("alice@example.com"), {
      target: { value: "friend@example.org" },
    });
    const body = screen.getByPlaceholderText("输入邮件正文...");
    fireEvent.change(body, { target: { value: "saved content" } });
    await screen.findByText("草稿已自动保存");
    fireEvent.click(screen.getByRole("navigation").querySelector("button")!);
    fireEvent.click(compose);
    fireEvent.click(screen.getByRole("button", { name: "发送邮件" }));
    fireEvent.click(
      await screen.findByRole("checkbox", { name: "tg_app.mini_verified" }),
    );
    fireEvent.click(
      screen.getByRole("button", { name: "tg_app.mini_send_new" }),
    );
    await screen.findByText("tg_app.mini_session_review");
    expect(screen.queryByText("tg_app.mini_session_copy")).toBeNull();
    expect(screen.queryByText(/未确认入队/)).toBeNull();
    expect(screen.getByDisplayValue("saved content")).toBe(body);
    const submit = calls.find((c) => c.body.action === "submit")!;
    expect(submit.body).toMatchObject({
      draft_uid: 41,
      draft_uid_validity: 7,
      draft_version: "v1",
    });
    expect(localStorage.getItem("tg_queue_v1_51_961")).toBe(submit.body.key);
    expect(calls.filter((c) => c.path === "/auth")).toHaveLength(2);
    expect(
      (
        screen.getByRole("button", {
          name: "tg_app.mini_session_expired",
        }) as HTMLButtonElement
      ).disabled,
    ).toBe(true);
    fireEvent.change(body, { target: { value: "keep this copy" } });
    await screen.findByText("tg_app.mini_session_copy");
    fireEvent.keyDown(body, { ctrlKey: true, key: "Enter" });
    fireEvent.click(screen.getByRole("button", { name: "tg_app.mini_close" }));
    fireEvent.click(
      await screen.findByRole("button", { name: "tg_app.mini_keep" }),
    );
    fireEvent.click(screen.getByRole("navigation").querySelector("button")!);
    fireEvent.click(compose);
    expect(screen.getByDisplayValue("keep this copy")).toBe(body);
    expect(calls.filter((c) => c.body.action === "submit")).toHaveLength(1);
    expect(calls.filter((c) => c.path.includes("/drafts"))).toHaveLength(1);
  });

  it.each(["autosave", "submit", "query"])(
    "warns to copy unconfirmed edits after an expired %s",
    async (step) => {
      const id = { autosave: 962, submit: 963, query: 964 }[step]!;
      if (step === "query")
        localStorage.setItem("tg_queue_v1_51_" + id, "outstanding");
      const calls = mailboxFixture(
        step === "autosave" ? access : ["mail:send"],
        (c) => {
          if (c.path.endsWith("/drafts") || c.body.action === step)
            return unauthorized();
        },
        { id },
      );
      await waitForInitialQueue(calls);
      fireEvent.click(await screen.findByRole("button", { name: "写邮件" }));
      fireEvent.change(screen.getByPlaceholderText("alice@example.com"), {
        target: { value: "friend@example.org" },
      });
      const body = screen.getByPlaceholderText("输入邮件正文...");
      fireEvent.change(body, { target: { value: "copy before closing" } });
      if (step !== "autosave")
        fireEvent.click(screen.getByRole("button", { name: "发送邮件" }));
      await screen.findByText("tg_app.mini_session_copy");
      expect(screen.getByText("tg_app.mini_session_review")).toBeTruthy();
      expect(screen.getByDisplayValue("copy before closing")).toBe(body);
      expect(screen.queryByText("tg_app.mini_retry")).toBeNull();
      expect(calls.filter((c) => c.body.action === "submit")).toHaveLength(
        step === "submit" ? 1 : 0,
      );
    },
  );

  it("still accepts a receipt after a successful refresh with the same key", async () => {
    sdkMocks.getTelegramWebApp.mockReturnValue({ initData: "valid" });
    let first = true;
    const calls = mailboxFixture(
      ["mail:send"],
      (c) => {
        if (c.body.action !== "submit") return;
        if (first) {
          first = false;
          return unauthorized();
        }
        const now = new Date().toISOString();
        return Response.json({
          key: c.body.key,
          id: 42,
          status: "sent",
          send_at: now,
          server_time: now,
        });
      },
      { id: 965 },
    );
    await waitForInitialQueue(calls);
    fireEvent.click(await screen.findByRole("button", { name: "写邮件" }));
    fireEvent.change(screen.getByPlaceholderText("alice@example.com"), {
      target: { value: "friend@example.org" },
    });
    fireEvent.change(screen.getByPlaceholderText("输入邮件正文..."), {
      target: { value: "refresh ok" },
    });
    fireEvent.click(screen.getByRole("button", { name: "发送邮件" }));
    await screen.findByText("邮件已发送");
    const keys = calls
      .filter((c) => c.body.action === "submit")
      .map((c) => c.body.key);
    expect(keys).toHaveLength(2);
    expect(keys[1]).toBe(keys[0]);
    expect(screen.queryByText("tg_app.mini_session_review")).toBeNull();
  });
  it("keeps draft progress in the heading and recovery details after the fields", async () => {
    mailboxFixture(access, (c) => {
      if (c.path.endsWith("/drafts"))
        return Response.json({ uid: 1, uid_validity: 7, draft_version: "v1" });
    });
    fireEvent.click(await screen.findByRole("button", { name: "写邮件" }));
    const header = screen.getByRole("heading", {
      name: "撰写邮件",
    }).parentElement!;
    const progress = header.querySelector('[role="status"]');
    expect(progress?.textContent).toBe("");
    const to = screen.getByPlaceholderText("alice@example.com");
    const body = screen.getByPlaceholderText("输入邮件正文...");
    to.focus();
    fireEvent.change(to, { target: { value: "a" } });
    const warning = await screen.findByText("tg_app.mini_draft_incomplete");
    expect(
      body.compareDocumentPosition(warning) & Node.DOCUMENT_POSITION_FOLLOWING,
    ).toBeTruthy();
    fireEvent.change(to, { target: { value: "a@example.org" } });
    expect(progress?.textContent).toBe("tg_app.mini_draft_editing");
    expect(await screen.findByText("草稿已自动保存")).toBe(progress);
    expect(document.activeElement).toBe(to);
  });

  it("keeps the editor interactive when a sent receipt is present and dismissed", async () => {
    mailboxFixture(access, (c) => {
      if (c.path === "/mailboxes/51/send-queue" && c.body.action === "list") {
        const now = new Date().toISOString();
        return Response.json({
          items: [
            {
              id: 771,
              key: "ok",
              status: "sent",
              send_at: now,
              server_time: now,
            },
          ],
        });
      }
    });
    await screen.findByText("邮件已发送");
    fireEvent.click(screen.getByRole("button", { name: "写邮件" }));
    const subject = screen.getByPlaceholderText("邮件主题");
    fireEvent.change(subject, { target: { value: "new subject" } });
    fireEvent.click(screen.getByRole("button", { name: "隐藏状态" }));
    expect(screen.queryByText("邮件已发送")).toBeNull();
    expect(screen.getByDisplayValue("new subject")).toBe(subject);
  });

  it("keeps user edits on a draft conflict and can save a separate copy", async () => {
    let create = 0;
    const calls = mailboxFixture(access, (c) => {
      if (c.path.endsWith("/drafts"))
        return Response.json({
          uid: ++create,
          uid_validity: 9,
          draft_version: "v" + create,
        });
      if (c.path.endsWith("/drafts/1"))
        return Response.json({ error: "DRAFT_CHANGED" }, { status: 409 });
    });
    fireEvent.click(await screen.findByRole("button", { name: "写邮件" }));
    const body = screen.getByPlaceholderText("输入邮件正文...");
    fireEvent.change(body, { target: { value: "first" } });
    await screen.findByText("草稿已自动保存", {}, { timeout: 2400 });
    fireEvent.change(body, { target: { value: "changed here" } });
    await screen.findByText(
      "tg_app.mini_draft_conflict",
      {},
      { timeout: 2400 },
    );
    expect(
      (screen.getByRole("button", { name: "发送邮件" }) as HTMLButtonElement)
        .disabled,
    ).toBe(true);
    expect(calls.find((c) => c.path.endsWith("/drafts/1"))?.body).toMatchObject(
      { uid_validity: 9, draft_version: "v1", body: "changed here" },
    );
    fireEvent.click(screen.getByText("tg_app.mini_save_copy"));
    await screen.findByText("草稿已自动保存", {}, { timeout: 2400 });
    expect(
      calls
        .filter((c) => c.path.endsWith("/drafts"))
        .map((c) => [c.body.body, c.body.draft_version]),
    ).toEqual([
      ["first", undefined],
      ["changed here", undefined],
    ]);
    expect((body as HTMLTextAreaElement).value).toBe("changed here");
  });
  it("retains a later editor while an earlier submit finishes", async () => {
    let resolve!: (r: Response) => void;
    const calls = mailboxFixture(access, (c) => {
      if (c.path.endsWith("/drafts"))
        return Response.json({
          uid: 17,
          uid_validity: 12,
          draft_version: "v1",
        });
      if (c.body.action === "submit")
        return new Promise((r) => {
          resolve = r;
        });
    });
    await waitForInitialQueue(calls);
    fireEvent.click(await screen.findByRole("button", { name: "写邮件" }));
    fireEvent.change(screen.getByPlaceholderText("alice@example.com"), {
      target: { value: "a@example.org" },
    });
    fireEvent.change(screen.getByPlaceholderText("输入邮件正文..."), {
      target: { value: "A" },
    });
    fireEvent.click(screen.getByRole("button", { name: "发送邮件" }));
    await waitFor(() => expect(resolve).toBeDefined());
    fireEvent.click(screen.getByRole("navigation").querySelector("button")!);
    fireEvent.click(screen.getByRole("button", { name: "写邮件" }));
    fireEvent.change(
      screen.getAllByPlaceholderText("输入邮件正文...").at(-1)!,
      { target: { value: "B" } },
    );
    const key = calls.find((c) => c.body.action === "submit")?.body.key;
    await act(async () => {
      resolve(
        Response.json({
          id: 11,
          key,
          status: "pending",
          send_at: new Date(Date.now() + 5000).toISOString(),
          server_time: new Date().toISOString(),
        }),
      );
    });
    await screen.findByText("撤销");
    expect(screen.getByDisplayValue("B")).toBeTruthy();
    expect(screen.queryByDisplayValue("A")).toBeNull();
  });

  it("removes CSS from previews while preserving ordinary prose", () => {
    expect(
      visibleSnippet("<style>p {font-size:12px}</style><p>Read this</p>"),
    ).toBe("Read this");
    expect(visibleSnippet("margin: 0 !important; line-height: 1.6;")).toBe("");
    expect(visibleSnippet("Meet at 18:30; Room 2")).toBe(
      "Meet at 18:30; Room 2",
    );
  });
  it("retries an ambiguous draft save with its original key before newer edits", async () => {
    let attempts = 0;
    const calls = mailboxFixture(access, (c) => {
      if (c.path.endsWith("/drafts") && ++attempts === 1)
        return Response.json({ error: "DRAFT_UNAVAILABLE" }, { status: 409 });
      if (c.path.includes("/drafts"))
        return Response.json({
          uid: 25,
          uid_validity: 7,
          draft_version: "proof",
        });
    });
    fireEvent.click(await screen.findByRole("button", { name: "写邮件" }));
    const body = screen.getByPlaceholderText("输入邮件正文...");
    fireEvent.change(body, { target: { value: "before" } });
    await screen.findByText("tg_app.mini_draft_error", {}, { timeout: 2400 });
    fireEvent.change(body, { target: { value: "after" } });
    await screen.findByText("草稿已自动保存", {}, { timeout: 2400 });
    const saves = calls.filter((c) => c.path.includes("/drafts"));
    expect(saves.map((c) => c.body.body)).toEqual([
      "before",
      "before",
      "after",
    ]);
    expect(saves[0].body.key).toBe(saves[1].body.key);
    expect(saves[2].path).toMatch(/drafts\/25$/);
    expect(saves[2].body.draft_version).toBe("proof");
  });

  it.each(["completed", "uncertain"])(
    "polls a reserved summary read-only until %s",
    async (status) => {
      let attempts = 0;
      const calls = mailboxFixture(access, (c) => {
        if (c.path.endsWith("/summarize")) {
          attempts++;
          if (attempts <= 2)
            return Response.json(
              { status: "reserved", summary_text: "" },
              { status: 202 },
            );
          return Response.json({
            status,
            summary_text: status === "completed" ? "Ready" : "",
          });
        }
      });
      fireEvent.click(await screen.findByText("Original"));
      const button = await screen.findByRole("button", { name: "AI 摘要" });
      vi.useFakeTimers();
      try {
        await act(async () => {
          fireEvent.click(button);
          await vi.advanceTimersByTimeAsync(10000);
        });
        expect(
          calls.filter((c) => c.path.endsWith("/summarize")).map((c) => c.body),
        ).toEqual([
          { language: "zh-CN", uid_validity: 7 },
          { language: "zh-CN", uid_validity: 7, read_only: true },
          { language: "zh-CN", uid_validity: 7, read_only: true },
        ]);
        expect(
          screen.getByText(
            status === "completed" ? "Ready" : "tg_app.mini_summary_unknown",
          ),
        ).toBeTruthy();
      } finally {
        vi.useRealTimers();
      }
    },
  );
});
