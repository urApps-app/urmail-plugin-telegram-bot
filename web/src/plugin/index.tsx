import { Component, type ErrorInfo, type ReactNode } from "react";
import type { UrMailPluginContext } from "@urmail/sdk";
import {
  TelegramNavItem,
  type WorkspaceNavContext,
} from "./telegram-nav-item";
import { TelegramSettingsPanel } from "./telegram-settings-panel";

/**
 * Every export of this module is entered by the same-origin workspace runtime.
 * A throw here must never escape into the workspace shell, so each entry point
 * (activate, deactivate, region predicates, region renderers) is guarded.
 */

function reportError(scope: string, err: unknown): void {
  try {
    console.error(`[telegram-bot] ${scope} failed`, err);
  } catch {
    // Logging must never throw.
  }
}

function guard<T>(scope: string, fn: () => T, fallback: T): T {
  try {
    return fn();
  } catch (err) {
    reportError(scope, err);
    return fallback;
  }
}

class PluginErrorBoundary extends Component<
  { scope: string; children?: ReactNode },
  { failed: boolean }
> {
  state = { failed: false };

  static getDerivedStateFromError(): { failed: boolean } {
    return { failed: true };
  }

  componentDidCatch(error: unknown, info: ErrorInfo): void {
    reportError(`${this.props.scope} render`, { error, info });
  }

  render(): ReactNode {
    return this.state.failed ? null : this.props.children;
  }
}

function detectLocale(): string {
  if (typeof document !== "undefined" && document.documentElement?.lang) {
    return document.documentElement.lang;
  }
  if (typeof navigator !== "undefined" && navigator.language) {
    return navigator.language.toLowerCase().startsWith("zh") ? "zh-CN" : "en";
  }
  return "zh-CN";
}

const noop = (): void => {};

function activateUnsafe(ctx: UrMailPluginContext): () => void {
  const cleanups: Array<() => void> = [];
  const track = (scope: string, register: () => () => void): void => {
    cleanups.push(guard(`register ${scope}`, register, noop));
  };

  guard(
    "i18n.load",
    () => {
      void Promise.resolve(ctx.i18n.load(detectLocale())).catch(() => {});
    },
    undefined,
  );

  track("workspace.settings.tabs", () =>
    ctx.regions.register("workspace.settings.tabs", {
      id: "telegram-bot-settings",
      priority: 50,
      when: (regionCtx) =>
        guard(
          "settings.when",
          () => !regionCtx?.pluginId || regionCtx.pluginId === "telegram-bot",
          false,
        ),
      render: () => (
        <PluginErrorBoundary scope="settings">
          <TelegramSettingsPanel ctx={ctx} />
        </PluginErrorBoundary>
      ),
    }),
  );

  track("workspace.shell.nav", () =>
    ctx.regions.register<WorkspaceNavContext>("workspace.shell.nav", {
      id: "telegram-bot-nav",
      priority: 60,
      render: (context) => (
        <PluginErrorBoundary scope="nav">
          <TelegramNavItem ctx={ctx} context={context} />
        </PluginErrorBoundary>
      ),
    }),
  );

  track("workspace.app.telegram-bot", () =>
    ctx.regions.register("workspace.app.telegram-bot", {
      id: "telegram-bot-app",
      priority: 50,
      render: () => (
        <PluginErrorBoundary scope="app">
          <TelegramSettingsPanel ctx={ctx} />
        </PluginErrorBoundary>
      ),
    }),
  );

  return () => {
    for (const unregister of cleanups.splice(0)) {
      guard("unregister", () => unregister(), undefined);
    }
    guard("regions.removeAll", () => ctx.regions.removeAll(), undefined);
    guard("hooks.removeAll", () => ctx.hooks.removeAll(), undefined);
  };
}

/** Workspace entry point; never throws into the shell. */
export function activate(ctx: UrMailPluginContext): () => void {
  try {
    return activateUnsafe(ctx);
  } catch (err) {
    reportError("activate", err);
    return noop;
  }
}

export default activate;
