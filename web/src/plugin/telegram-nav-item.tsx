import { useCallback, useState, type CSSProperties } from "react";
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
      width={16}
      height={16}
      style={{ flexShrink: 0 }}
      aria-hidden="true"
    >
      <path d="M14.536 21.686a.5.5 0 0 0 .937-.024l6.5-19a.496.496 0 0 0-.635-.635l-19 6.5a.5.5 0 0 0-.024.937l7.93 3.18a2 2 0 0 1 1.112 1.11z" />
      <path d="m21.854 2.147-10.94 10.939" />
    </svg>
  );
}

/**
 * Styles use only workspace-scoped UI contract variables (this ESM panel runs
 * in the workspace document, not in a plugin-page iframe) plus the
 * extension-owned namespace with literal fallbacks.
 */
function navButtonStyle({
  isActive,
  isExpanded,
  hover,
}: {
  isActive: boolean;
  isExpanded: boolean;
  hover: boolean;
}): CSSProperties {
  return {
    display: "flex",
    alignItems: "center",
    justifyContent: isExpanded ? "flex-start" : "center",
    gap: 10,
    width: isExpanded ? "100%" : 36,
    height: isExpanded ? undefined : 36,
    padding: isExpanded ? "6px 10px" : 0,
    border: 0,
    borderRadius: "var(--um-radius-sm)",
    cursor: "pointer",
    fontSize: 12,
    fontWeight: 500,
    fontFamily: "inherit",
    background: isActive
      ? "var(--um-surface-muted)"
      : hover
        ? "var(--um-row-hover)"
        : "transparent",
    color: isActive
      ? "var(--um-ink)"
      : hover
        ? "var(--um-ink)"
        : "var(--um-ink-secondary)",
    boxShadow: isActive ? "var(--um-ext-telegram-shadow-sm, 0 1px 2px rgba(15, 23, 42, 0.08))" : undefined,
    transition: "background-color 120ms ease, color 120ms ease",
  };
}

export function TelegramNavItem({
  ctx,
  context,
}: {
  ctx: UrMailPluginContext;
  context?: WorkspaceNavContext;
}) {
  const [hover, setHover] = useState(false);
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

  const style = navButtonStyle({ isActive, isExpanded, hover });
  const hoverProps = {
    onMouseEnter: () => setHover(true),
    onMouseLeave: () => setHover(false),
    onFocus: () => setHover(true),
    onBlur: () => setHover(false),
  };

  if (isExpanded) {
    return (
      <button
        type="button"
        onClick={handleClick}
        aria-label={label}
        data-testid="telegram-bot-nav-item"
        style={style}
        {...hoverProps}
      >
        <SendIcon />
        <span
          style={{
            overflow: "hidden",
            textOverflow: "ellipsis",
            whiteSpace: "nowrap",
          }}
        >
          {label}
        </span>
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
      style={style}
      {...hoverProps}
    >
      <SendIcon />
    </button>
  );
}
