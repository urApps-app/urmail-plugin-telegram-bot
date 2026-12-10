import { readFileSync } from "node:fs";
import path from "node:path";
import { renderToStaticMarkup } from "react-dom/server";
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

import { TelegramNavItem } from "./telegram-nav-item";
import { TelegramSettingsPanel } from "./telegram-settings-panel";

// ESM panels render in the workspace document, so they may only reference
// `workspace`-scoped contract variables (sdk/ui-contract.json) or the
// extension-owned `--um-ext-*` namespace; variables that exist only in
// plugin-page iframes are not defined there, so the allow-list below rejects
// them.
const WORKSPACE_VARS = new Set([
  "--um-surface",
  "--um-surface-muted",
  "--um-border",
  "--um-row-hover",
  "--um-ink",
  "--um-ink-secondary",
  "--um-color-danger",
  "--um-radius-sm",
  "--um-radius-md",
]);

function varNames(text: string): string[] {
  return [...text.matchAll(/--[a-z][a-z0-9-]*/g)].map((m) => m[0]);
}

function isAllowed(name: string): boolean {
  return WORKSPACE_VARS.has(name) || name.startsWith("--um-ext-");
}

function makeCtx(): UrMailPluginContext {
  return {
    pluginId: "telegram-bot",
    namespace: "plugin:telegram-bot",
    i18n: {
      textdomain: "plugin:telegram-bot",
      load: vi.fn().mockResolvedValue({}),
      t: (_k: string, d?: string) => d ?? _k,
    },
    api: { request: vi.fn(), get: vi.fn(), post: vi.fn() },
    router: { navigate: vi.fn(), getCurrentPath: vi.fn(() => "/workspace") },
  } as unknown as UrMailPluginContext;
}

describe("telegram-bot ESM panel UI contract", () => {
  for (const file of ["telegram-nav-item.tsx", "telegram-settings-panel.tsx"]) {
    it(`${file} references only workspace-scoped or --um-ext-* variables`, () => {
      const source = readFileSync(path.join(import.meta.dirname, file), "utf8");
      const names = varNames(source);
      expect(names.length).toBeGreaterThan(0);
      for (const name of names) {
        expect(isAllowed(name), `${file}: ${name}`).toBe(true);
      }
    });
  }

  it("nav item renders workspace-scoped variables in inline styles", () => {
    const html = renderToStaticMarkup(
      <TelegramNavItem ctx={makeCtx()} context={{ isExpanded: true }} />,
    );
    expect(html).toContain("var(--um-ink-secondary)");
    expect(html).toContain("var(--um-radius-sm)");
    for (const name of varNames(html)) {
      expect(isAllowed(name), name).toBe(true);
    }
  });

  it("settings panel renders workspace-scoped variables in inline styles", () => {
    const html = renderToStaticMarkup(<TelegramSettingsPanel ctx={makeCtx()} />);
    expect(html).toContain("var(--um-ink-secondary)");
    for (const name of varNames(html)) {
      expect(isAllowed(name), name).toBe(true);
    }
  });
});
