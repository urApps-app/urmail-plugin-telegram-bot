import { describe, expect, it, vi } from "vitest";
import type { UrMailPluginContext } from "@urmail/sdk";

vi.mock("@urmail/i18n", () => ({
  useExtensionTranslation: () => ({
    t: (_key: string, fallback?: string) => fallback ?? _key,
    locale: "en",
    ready: true,
    textdomain: "plugin:telegram-bot",
  }),
}));

vi.mock("@urmail/ui", () => ({
  Badge: ({ children }: { children?: unknown }) => children,
  Button: ({ children }: { children?: unknown }) => children,
  Card: ({ children }: { children?: unknown }) => children,
  CardContent: ({ children }: { children?: unknown }) => children,
  CardDescription: ({ children }: { children?: unknown }) => children,
  CardHeader: ({ children }: { children?: unknown }) => children,
  CardTitle: ({ children }: { children?: unknown }) => children,
  Switch: () => null,
}));

import activate from "./index";

describe("telegram-bot ESM plugin entry", () => {
  it("registers workspace.settings.tabs, workspace.shell.nav, and workspace.app.telegram-bot and loads i18n", () => {
    const unregisterSettings = vi.fn();
    const unregisterNav = vi.fn();
    const unregisterApp = vi.fn();
    const register = vi
      .fn()
      .mockReturnValueOnce(unregisterSettings)
      .mockReturnValueOnce(unregisterNav)
      .mockReturnValueOnce(unregisterApp);
    const removeAllRegions = vi.fn().mockReturnValue(3);
    const removeAllHooks = vi.fn().mockReturnValue(0);
    const loadI18n = vi.fn().mockResolvedValue({});

    const ctx: UrMailPluginContext = {
      pluginId: "telegram-bot",
      namespace: "plugin:telegram-bot",
      hooks: {
        addFilter: vi.fn(),
        removeFilter: vi.fn(),
        applyFilters: vi.fn((_h, v) => v),
        addAction: vi.fn(),
        removeAction: vi.fn(),
        doAction: vi.fn(),
        removeAll: removeAllHooks,
      },
      regions: {
        register,
        removeAll: removeAllRegions,
      },
      i18n: {
        textdomain: "plugin:telegram-bot",
        load: loadI18n,
        t: (_k, d) => (typeof d === "string" ? d : _k),
      },
      api: {
        request: vi.fn(),
        get: vi.fn(),
        post: vi.fn(),
      },
      router: {
        navigate: vi.fn(),
        getCurrentPath: vi.fn(() => "/workspace"),
      },
    };

    const deactivate = activate(ctx);
    expect(loadI18n).toHaveBeenCalledTimes(1);
    expect(register).toHaveBeenCalledWith(
      "workspace.settings.tabs",
      expect.objectContaining({ id: "telegram-bot-settings" }),
    );
    expect(register).toHaveBeenCalledWith(
      "workspace.shell.nav",
      expect.objectContaining({ id: "telegram-bot-nav" }),
    );
    expect(register).toHaveBeenCalledWith(
      "workspace.app.telegram-bot",
      expect.objectContaining({ id: "telegram-bot-app" }),
    );

    deactivate();
    expect(unregisterSettings).toHaveBeenCalledTimes(1);
    expect(unregisterNav).toHaveBeenCalledTimes(1);
    expect(unregisterApp).toHaveBeenCalledTimes(1);
    expect(removeAllRegions).toHaveBeenCalledTimes(1);
    expect(removeAllHooks).toHaveBeenCalledTimes(1);
  });

  it("never throws into the workspace shell (activate, deactivate, predicates)", () => {
    const boom = () => {
      throw new Error("host exploded");
    };
    const errorSpy = vi.spyOn(console, "error").mockImplementation(() => {});
    const ctx = {
      pluginId: "telegram-bot",
      namespace: "plugin:telegram-bot",
      hooks: { removeAll: boom },
      regions: { register: boom, removeAll: boom },
      i18n: { textdomain: "plugin:telegram-bot", load: boom, t: boom },
      api: { request: boom, get: boom, post: boom },
      router: { navigate: boom, getCurrentPath: boom },
    } as unknown as UrMailPluginContext;

    let deactivate: () => void = () => {};
    expect(() => {
      deactivate = activate(ctx);
    }).not.toThrow();
    expect(() => deactivate()).not.toThrow();
    // A fully broken context object must not escape either.
    expect(() => activate(null as unknown as UrMailPluginContext)()).not.toThrow();
    errorSpy.mockRestore();
  });

  it("guards region predicates", () => {
    let when: ((c: Record<string, unknown>) => boolean) | undefined;
    const ctx = {
      pluginId: "telegram-bot",
      namespace: "plugin:telegram-bot",
      hooks: { removeAll: vi.fn() },
      regions: {
        register: vi.fn((name: string, item: { when?: typeof when }) => {
          if (name === "workspace.settings.tabs") when = item.when;
          return vi.fn();
        }),
        removeAll: vi.fn(),
      },
      i18n: { textdomain: "plugin:telegram-bot", load: vi.fn().mockResolvedValue({}), t: vi.fn() },
      api: {},
      router: {},
    } as unknown as UrMailPluginContext;
    activate(ctx);
    expect(when?.({ pluginId: "telegram-bot" })).toBe(true);
    expect(when?.({ pluginId: "other" })).toBe(false);
    expect(when?.(undefined as unknown as Record<string, unknown>)).toBe(true);
  });
});
