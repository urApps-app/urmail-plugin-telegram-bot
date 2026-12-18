import { afterEach, describe, expect, it, vi } from "vitest";
import {
  TG_API_BASE,
  getTgOpsStatus,
  authenticateMiniApp,
  enqueueTgMail,
  getTgDraft,
  saveTgDraft,
  updateTgBinding,
  deleteTgBinding,
  queueFailureKey,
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
    globalThis.fetch = vi.fn(
      async (input: RequestInfo | URL, init?: RequestInit) => {
        calls.push({ url: String(input), init: init ?? {} });
        return new Response(JSON.stringify({ ok: true }), { status: 200 });
      },
    ) as typeof fetch;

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
      return new Response(JSON.stringify({ token: "urmt_x.y" }), {
        status: 200,
      });
    }) as typeof fetch;
    setTgToken("urmt_stale.tok");
    await authenticateMiniApp("auth_date=1&hash=h");
    expect(calls[0]).toBe(`${TG_API_BASE}/auth`);
  });

  it("parses both string and object error payloads", async () => {
    globalThis.fetch = vi.fn(
      async () =>
        new Response(JSON.stringify({ error: "BIND_TOKEN_INVALID" }), {
          status: 400,
        }),
    ) as typeof fetch;
    await expect(getTgOpsStatus()).rejects.toMatchObject({
      status: 400,
      code: "BIND_TOKEN_INVALID",
    });

    globalThis.fetch = vi.fn(
      async () =>
        new Response(
          JSON.stringify({
            error: { code: "AI_QUOTA_EXCEEDED", message: "Quota full" },
          }),
          { status: 429 },
        ),
    ) as typeof fetch;
    await expect(getTgOpsStatus()).rejects.toMatchObject({
      status: 429,
      code: "AI_QUOTA_EXCEEDED",
      message: "Quota full",
    });
  });

  it.each(["QUEUE_REJECTED", "QUEUE_DEFERRED", "QUEUE_CHECK_UNAVAILABLE"])(
    "preserves the saved draft key after %s",
    async (code) => {
      const payload = {
        to: ["bob@example.com"],
        subject: "Hello",
        body: "Message",
      };
      const calls: { key: string; action: string }[] = [];
      globalThis.fetch = vi.fn(async (_input, init) => {
        const req = JSON.parse(String(init?.body));
        calls.push(req);
        if (req.action === "query")
          return Response.json({ error: "NOT_FOUND" }, { status: 404 });
        if (calls.length === 1)
          return Response.json(
            { error: code },
            { status: code === "QUEUE_CHECK_UNAVAILABLE" ? 503 : 400 },
          );
        return Response.json({
          id: 7,
          key: req.key,
          status: "pending",
          server_time: "2026-12-18T09:00:00Z",
          send_at: "2026-12-18T09:00:05Z",
        });
      });
      const reason = await enqueueTgMail(82, payload).catch(queueFailureKey);
      expect(reason).toBe("tg_app." + code.toLowerCase());
      expect(calls).toHaveLength(1);
      await enqueueTgMail(82, payload);
      expect(calls.map((c) => c.action)).toEqual(["submit", "query", "submit"]);
      expect(new Set(calls.map((c) => c.key)).size).toBe(1);
    },
  );

  it("checks an unknown receipt before attempting another submit", async () => {
    const calls: { action: string; key: string }[] = [];
    const payload = {
      to: ["bob@example.com"],
      subject: "Hello",
      body: "Message",
    };
    globalThis.fetch = vi.fn(async (_input, init) => {
      const req = JSON.parse(String(init?.body));
      calls.push(req);
      if (req.action === "submit") throw new Error("response lost");
      return Response.json({
        id: 7,
        key: req.key,
        status: "sent",
        server_time: "2026-12-15T00:00:10Z",
        send_at: "2026-12-15T00:00:09Z",
      });
    });
    await expect(enqueueTgMail(70, payload)).rejects.toThrow();
    const result = await enqueueTgMail(70, { ...payload, body: "Local edits" });
    expect(result.recovered).toBe(true);
    expect(calls.map((c) => c.action)).toEqual(["submit", "query"]);
    expect(calls[1].key).toBe(calls[0].key);
    expect(localStorage.getItem("tg_queue_v1_70")).toBeNull();
  });

  it.each([true, false])(
    "checks the earlier receipt before replacing a conflicted key (late receipt %s)",
    async (late) => {
      const payload = {
        to: ["bob@example.com"],
        subject: "draft",
        body: "original",
      };
      const actions: string[] = [];
      let earlier = "";
      globalThis.fetch = vi.fn(async (_input, init) => {
        const req = JSON.parse(String(init?.body));
        actions.push(req.action);
        const receipt = () =>
          Response.json({
            id: 8,
            key: req.key,
            status: "pending",
            server_time: new Date().toISOString(),
            send_at: new Date().toISOString(),
          });
        if (actions.length === 1) {
          earlier = req.key;
          return Response.json({ error: "MAIL_QUEUE_ERROR" }, { status: 503 });
        }
        if (req.action === "query")
          return late && actions.length === 4
            ? receipt()
            : Response.json({ error: "NOT_FOUND" }, { status: 404 });
        if (req.key === earlier)
          return Response.json(
            { error: "IDEMPOTENCY_CONFLICT" },
            { status: 409 },
          );
        return receipt();
      });
      await expect(enqueueTgMail(77, payload)).rejects.toMatchObject({
        status: 503,
      });
      payload.body = "edited";
      await expect(enqueueTgMail(77, payload)).rejects.toMatchObject({
        key: earlier,
      });
      expect(actions).toEqual(["submit", "query", "submit"]);
      expect(localStorage.getItem("tg_queue_v1_77")).toBe(earlier);
      const result = await enqueueTgMail(77, payload, earlier);
      expect(result.recovered).toBe(late);
      expect(result.row.key === earlier).toBe(late);
      expect(actions.slice(3)).toEqual(late ? ["query"] : ["query", "submit"]);
      expect(localStorage.getItem("tg_queue_v1_77")).toBeNull();
    },
  );
  it.each([[5], [4, 4], Array(10).fill(1)])(
    "uses bounded chunks for %j MiB uploads",
    async (...sizes: number[]) => {
      const attachments = sizes.map((size, i) => ({
        filename: "file" + i,
        content_type: "application/octet-stream",
        content_base64: "A".repeat(4 * Math.ceil((size * 1024 * 1024) / 3)),
      }));
      const commands: string[] = [];
      globalThis.fetch = vi.fn(async (_input, init) => {
        const body = String(init?.body);
        if (body.length > 530000) throw new Error("oversized bridge message");
        const request = JSON.parse(body);
        commands.push(request.action);
        if (request.action === "stage")
          return Response.json({ part_id: "0".repeat(64) });
        if (request.parts.length !== sizes.length || request.attachments)
          throw new Error("incorrect attachment references");
        return Response.json({
          id: 7,
          key: request.key,
          status: "pending",
          server_time: "2026-12-15T00:00:00Z",
          send_at: "2026-12-15T00:00:05Z",
        });
      });
      const payload = {
        to: ["bob@example.com"],
        subject: "Hello",
        body: "中文",
        attachments,
      };
      const receipt = await enqueueTgMail(72, payload);
      expect(receipt.recovered).toBe(false);
      expect(commands.at(-1)).toBe("submit");
      expect(commands.filter((a) => a === "stage")).toHaveLength(
        attachments.reduce(
          (total, a) => total + Math.ceil(a.content_base64.length / 524288),
          0,
        ),
      );
    },
  );
  it("rejects an oversized UTF-8 message before staging", async () => {
    globalThis.fetch = vi.fn();
    await expect(
      enqueueTgMail(71, {
        to: ["bob@example.com"],
        subject: "Hello",
        body: "邮".repeat(3 * 1024 * 1024),
        attachments: [
          { filename: "x", content_type: "text/plain", content_base64: "QQ==" },
        ],
      }),
    ).rejects.toThrow("MAILBOX_MESSAGE_TOO_LARGE");
    expect(globalThis.fetch).not.toHaveBeenCalled();
  });

  it("pins settings and draft operations to the original link and stages complete attachments", async () => {
    const calls: {
      url: URL;
      method?: string;
      body: Record<string, unknown>;
    }[] = [];
    globalThis.fetch = vi.fn(async (input, init) => {
      const url = new URL(String(input), "https://fixture.invalid");
      const body = JSON.parse(String(init?.body ?? "{}"));
      calls.push({ url, method: init?.method, body });
      if (body.action === "stage") return Response.json({ part_id: "part" });
      return Response.json({
        uid: 5,
        uid_validity: 11,
        draft_version: "proof",
        subject: "Reply",
        body: "complete",
        to: [],
        cc: [],
        bcc: [],
        attachments: [],
      });
    });
    await updateTgBinding(9, 73, { notify_enabled: false });
    await deleteTgBinding(9, 73);
    const attachment = {
      filename: "a.txt",
      content_type: "text/plain",
      content_base64: "YWI=",
    };
    await saveTgDraft(
      9,
      "once",
      { to: [], subject: "Reply", body: "complete", attachments: [attachment] },
      undefined,
      73,
    );
    await getTgDraft(9, { uid: 5, uid_validity: 11 }, true, 73);
    expect(calls.map((c) => c.url.searchParams.get("link_id"))).toEqual(
      Array(5).fill("73"),
    );
    expect(calls.map((c) => c.method)).toEqual([
      "PATCH",
      "DELETE",
      "POST",
      "POST",
      "GET",
    ]);
    expect(calls[2].body).toMatchObject({
      action: "stage",
      key: "once",
      part: attachment,
    });
    expect(calls[3].body).toMatchObject({ parts: [["part"]], key: "once" });
    expect(calls[4].url.searchParams.get("latest")).toBe("1");
    expect(calls[4].url.searchParams.get("uid_validity")).toBe("11");
  });
  it("never turns an incomplete preview into an editable draft", async () => {
    globalThis.fetch = vi.fn(async () =>
      Response.json({
        uid: 7,
        uid_validity: 5,
        draft_version: "proof",
        body: "preview",
        to: [],
      }),
    );
    await expect(getTgDraft(9, { uid: 7, uid_validity: 5 })).rejects.toThrow(
      "DRAFT_INCOMPLETE",
    );
  });
  it("queries the same key on ambiguous conflicts before calling the draft writer", async () => {
    const actions: { key: string; action: string }[] = [];
    globalThis.fetch = vi.fn(async (_input, init) => {
      const body = JSON.parse(String(init?.body));
      actions.push(body);
      if (body.action === "submit")
        return Response.json({ error: "MAIL_QUEUE_ERROR" }, { status: 409 });
      return Response.json({
        id: 5,
        key: body.key,
        status: "sent",
        server_time: new Date().toISOString(),
        send_at: new Date().toISOString(),
      });
    });
    const msg = { to: ["friend@example.org"], subject: "sample", body: "one" };
    await expect(enqueueTgMail(321, msg)).rejects.toMatchObject({
      status: 409,
    });
    const save = vi.fn();
    const result = await enqueueTgMail(321, msg, undefined, save);
    expect(result.recovered).toBe(true);
    expect(save).not.toHaveBeenCalled();
    expect(actions.map((c) => c.action)).toEqual(["submit", "query"]);
    expect(actions[0].key).toBe(actions[1].key);
  });
});
