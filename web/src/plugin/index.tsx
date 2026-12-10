import type { UrMailPluginContext } from "@urmail/sdk";
import {
  TelegramNavItem,
  type WorkspaceNavContext,
} from "./telegram-nav-item";
import { TelegramSettingsPanel } from "./telegram-settings-panel";

function detectLocale(): string {
  if (typeof document !== "undefined" && document.documentElement?.lang) {
    return document.documentElement.lang;
  }
  if (typeof navigator !== "undefined" && navigator.language) {
    return navigator.language.toLowerCase().startsWith("zh") ? "zh-CN" : "en";
  }
  return "zh-CN";
}

export function activate(ctx: UrMailPluginContext): () => void {
  void ctx.i18n.load(detectLocale()).catch(() => {});

  const unregisterSettingsTab = ctx.regions.register("workspace.settings.tabs", {
    id: "telegram-bot-settings",
    priority: 50,
    when: (regionCtx) =>
      !regionCtx?.pluginId || regionCtx.pluginId === "telegram-bot",
    render: () => <TelegramSettingsPanel ctx={ctx} />,
  });

  const unregisterShellNav = ctx.regions.register<WorkspaceNavContext>(
    "workspace.shell.nav",
    {
      id: "telegram-bot-nav",
      priority: 60,
      render: (context) => <TelegramNavItem ctx={ctx} context={context} />,
    },
  );

  const unregisterApp = ctx.regions.register("workspace.app.telegram-bot", {
    id: "telegram-bot-app",
    priority: 50,
    render: () => <TelegramSettingsPanel ctx={ctx} />,
  });

  return () => {
    unregisterSettingsTab();
    unregisterShellNav();
    unregisterApp();
    ctx.regions.removeAll();
    ctx.hooks.removeAll();
  };
}

export default activate;
