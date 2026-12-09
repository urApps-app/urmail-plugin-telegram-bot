import { useCallback } from "react";
import type { UrMailPluginContext } from "@urmail/sdk";
import { useExtensionTranslation } from "@urmail/i18n";

export interface WorkspaceNavContext {
  sidebarMode?: string;
  isExpanded?: boolean;
  pathname?: string;
}

const SETTINGS_ROUTE = "/workspace/settings?tab=plugin:telegram-bot";

function SendIcon() {
  return (
    <svg
      xmlns="http://www.w3.org/2000/svg"
      viewBox="0 0 24 24"
      fill="none"
      stroke="currentColor"
      strokeWidth={2}
      strokeLinecap="round"
      strokeLinejoin="round"
      className="h-4 w-4 shrink-0"
      aria-hidden="true"
    >
      <path d="M14.536 21.686a.5.5 0 0 0 .937-.024l6.5-19a.496.496 0 0 0-.635-.635l-19 6.5a.5.5 0 0 0-.024.937l7.93 3.18a2 2 0 0 1 1.112 1.11z" />
      <path d="m21.854 2.147-10.94 10.939" />
    </svg>
  );
}

export function TelegramNavItem({
  ctx,
  context,
}: {
  ctx: UrMailPluginContext;
  context?: WorkspaceNavContext;
}) {
  const { t: translate, ready } = useExtensionTranslation(ctx.i18n.textdomain);
  const t = useCallback(
    (key: string, fallback: string) =>
      ready ? translate(key, fallback) : ctx.i18n.t(key, fallback),
    [ready, translate, ctx.i18n],
  );

  const label = t("plugin.telegram.slot.settings_nav", "Telegram Bot");
  const isExpanded = Boolean(context?.isExpanded);
  const isActive =
    typeof window !== "undefined" &&
    window.location.pathname === "/workspace/settings" &&
    new URLSearchParams(window.location.search).get("tab") === "plugin:telegram-bot";

  const handleClick = () => {
    ctx.router.navigate(SETTINGS_ROUTE);
  };

  if (isExpanded) {
    return (
      <button
        type="button"
        onClick={handleClick}
        aria-label={label}
        data-testid="telegram-bot-nav-item"
        className={[
          "flex w-full items-center gap-2.5 rounded-md px-2.5 py-1.5 text-xs font-medium transition-colors",
          isActive
            ? "bg-accent text-accent-foreground shadow-sm"
            : "text-muted-foreground hover:bg-muted hover:text-foreground",
        ].join(" ")}
      >
        <SendIcon />
        <span className="truncate">{label}</span>
      </button>
    );
  }

  return (
    <button
      type="button"
      onClick={handleClick}
      aria-label={label}
      title={label}
      data-testid="telegram-bot-nav-item"
      className={[
        "flex h-9 w-9 items-center justify-center rounded-md transition-colors",
        isActive
          ? "bg-accent text-accent-foreground shadow-sm"
          : "text-muted-foreground hover:bg-muted hover:text-foreground",
      ].join(" ")}
    >
      <SendIcon />
    </button>
  );
}
