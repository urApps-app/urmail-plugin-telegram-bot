import { afterEach, describe, expect, it, vi } from "vitest";
import {
  TG_API_BASE,
  getTgOpsStatus,
  authenticateMiniApp,
  setTgToken,
} from "./tg-app-api";

vi.mock("./telegram-sdk", () => ({ getTelegramWebApp: () => null }));

describe("Mini App API transport", () => {
  const originalFetch = globalThis.fetch;
  afterEach(() => {
    globalThis.fetch = originalFetch;
    setTgToken("");
    document.cookie = "urmail_csrf=core-csrf; path=/";
  });

  it("lives under the plugin namespace route", () => {
    expect(TG_API_BASE).toBe("/_plugin/telegram-bot/app/api");
  });

  it("sends the session token as a query parameter and no core credentials", async () => {
    document.cookie = "urmail_csrf=core-csrf; path=/";
    window.localStorage.setItem("urmail.session-token", "core-secret");
    const calls: Array<{ url: string; init: RequestInit }> = [];
    globalThis.fetch = vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
      calls.push({ url: String(input), init: init ?? {} });
      return new Response(JSON.stringify({ ok: true }), { status: 200 });
    }) as typeof fetch;

    setTgToken("urmt_abc.def");
    await getTgOpsStatus();

    expect(calls).toHaveLength(1);
    const { url, init } = calls[0];
    expect(url).toBe(`${TG_API_BASE}/ops/status?access_token=urmt_abc.def`);
    const headers = (init.headers ?? {}) as Record<string, string>;
    expect(Object.keys(headers).map((h) => h.toLowerCase())).not.toContain(
      "authorization",
    );
    expect(Object.keys(headers).map((h) => h.toLowerCase())).not.toContain(
      "x-csrf-token",
    );
    expect(init.credentials).toBe("omit");
    expect(JSON.stringify(init)).not.toContain("core-secret");
    expect(JSON.stringify(init)).not.toContain("core-csrf");
    window.localStorage.removeItem("urmail.session-token");
  });

  it("does not attach a token to the initData auth call", async () => {
    const calls: string[] = [];
    globalThis.fetch = vi.fn(async (input: RequestInfo | URL) => {
      calls.push(String(input));
      return new Response(JSON.stringify({ token: "urmt_x.y" }), { status: 200 });
    }) as typeof fetch;
    setTgToken("urmt_stale.tok");
    await authenticateMiniApp("auth_date=1&hash=h");
    expect(calls[0]).toBe(`${TG_API_BASE}/auth`);
  });

  it("parses both string and object error payloads", async () => {
    globalThis.fetch = vi.fn(async () =>
      new Response(JSON.stringify({ error: "BIND_TOKEN_INVALID" }), { status: 400 }),
    ) as typeof fetch;
    await expect(getTgOpsStatus()).rejects.toMatchObject({
      status: 400,
      code: "BIND_TOKEN_INVALID",
    });

    globalThis.fetch = vi.fn(async () =>
      new Response(
        JSON.stringify({ error: { code: "AI_QUOTA_EXCEEDED", message: "Quota full" } }),
        { status: 429 },
      ),
    ) as typeof fetch;
    await expect(getTgOpsStatus()).rejects.toMatchObject({
      status: 429,
      code: "AI_QUOTA_EXCEEDED",
      message: "Quota full",
    });
  });
});
