import { isSandboxedMiniApp } from "./public-app-bridge";

export interface TelegramThemeParams {
  bg_color?: string;
  text_color?: string;
  hint_color?: string;
  link_color?: string;
  button_color?: string;
  button_text_color?: string;
  secondary_bg_color?: string;
  header_bg_color?: string;
  accent_text_color?: string;
  section_bg_color?: string;
  section_header_text_color?: string;
  subtitle_text_color?: string;
  destructive_text_color?: string;
}

export interface TelegramSafeAreaInset {
  top?: number;
  bottom?: number;
  left?: number;
  right?: number;
}

export interface TelegramMainButton {
  text?: string;
  isVisible?: boolean;
  setText: (text: string) => void;
  show: () => void;
  hide: () => void;
  enable?: () => void;
  disable?: () => void;
  showProgress?: (leaveActive?: boolean) => void;
  hideProgress?: () => void;
  onClick: (cb: () => void) => void;
  offClick: (cb: () => void) => void;
  setParams?: (params: {
    text?: string;
    color?: string;
    text_color?: string;
    is_active?: boolean;
    is_visible?: boolean;
  }) => void;
}

export interface TelegramWebApp {
  initData: string;
  version?: string;
  platform?: string;
  colorScheme?: "light" | "dark";
  themeParams?: TelegramThemeParams;
  isExpanded?: boolean;
  isFullscreen?: boolean;
  viewportHeight?: number;
  viewportStableHeight?: number;
  safeAreaInset?: TelegramSafeAreaInset;
  contentSafeAreaInset?: TelegramSafeAreaInset;
  ready: () => void;
  expand: () => void;
  requestFullscreen?: () => void;
  exitFullscreen?: () => void;
  close?: () => void;
  setHeaderColor?: (color: string) => void;
  setBackgroundColor?: (color: string) => void;
  disableVerticalSwipes?: () => void;
  enableVerticalSwipes?: () => void;
  onEvent?: (eventType: string, cb: () => void) => void;
  offEvent?: (eventType: string, cb: () => void) => void;
  showConfirm?: (message: string, cb: (confirmed: boolean) => void) => void;
  showAlert?: (message: string, cb?: () => void) => void;
  openLink?: (url: string, options?: { try_instant_view?: boolean }) => void;
  downloadFile?: (
    params: { url: string; file_name: string },
    cb?: (accepted: boolean) => void,
  ) => void;
  MainButton?: TelegramMainButton;
  BackButton?: {
    show: () => void;
    hide: () => void;
    onClick: (cb: () => void) => void;
    offClick: (cb: () => void) => void;
  };
  HapticFeedback?: {
    impactOccurred?: (
      style: "light" | "medium" | "heavy" | "rigid" | "soft",
    ) => void;
    notificationOccurred?: (type: "error" | "success" | "warning") => void;
    selectionChanged?: () => void;
  };
}

declare global {
  interface Window {
    Telegram?: {
      WebApp?: TelegramWebApp;
    };
  }
}

const SCRIPT_SRC = "https://telegram.org/js/telegram-web-app.js";

export function getTelegramWebApp(): TelegramWebApp | null {
  if (isSandboxedMiniApp()) {
    // The enclosing core page carries Telegram's launch fragment into the frame.
    // Native dialogs and toolbar callbacks target the top WebView, so this
    // isolated page uses its own buttons and browser dialogs.
    const launch = new URLSearchParams(window.location.hash.slice(1));
    const initData = launch.get("tgWebAppData");
    if (!initData) return null;
    let themeParams: TelegramThemeParams = {};
    try {
      const raw = JSON.parse(launch.get("tgWebAppThemeParams") ?? "{}");
      if (raw && typeof raw === "object") {
        themeParams = Object.fromEntries(Object.entries(raw).filter(([name, value]) =>
          /^[a-z_]+_color$/.test(name) && typeof value === "string" && /^#[0-9a-f]{6}$/i.test(value),
        ));
      }
    } catch {
      // The page still uses its default palette.
    }
    const red = themeParams.bg_color?.slice(1, 3);
    const green = themeParams.bg_color?.slice(3, 5);
    const blue = themeParams.bg_color?.slice(5, 7);
    const light = red && green && blue
      ? parseInt(red, 16) * 0.299 + parseInt(green, 16) * 0.587 + parseInt(blue, 16) * 0.114 >= 128
      : !window.matchMedia?.("(prefers-color-scheme: dark)").matches;
    return {
      initData,
      platform: launch.get("tgWebAppPlatform") ?? undefined,
      version: launch.get("tgWebAppVersion") ?? undefined,
      themeParams,
      colorScheme: light ? "light" : "dark",
      ready: () => {},
      expand: () => {},
    };
  }
  return window.Telegram?.WebApp ?? null;
}

export function applyTelegramTheme(wa: TelegramWebApp | null): void {
  if (!wa) return;
  const root = document.documentElement;
  if (wa.colorScheme === "dark") {
    root.classList.add("dark");
  } else if (wa.colorScheme === "light") {
    root.classList.remove("dark");
  }
  const tp = wa.themeParams ?? {};
  const setVar = (name: string, value?: string) => {
    if (value) root.style.setProperty(name, value);
  };
  setVar("--tg-theme-bg-color", tp.bg_color);
  setVar("--tg-theme-secondary-bg-color", tp.secondary_bg_color);
  setVar("--tg-theme-section-bg-color", tp.section_bg_color ?? tp.bg_color);
  setVar(
    "--tg-theme-header-bg-color",
    tp.header_bg_color ?? tp.secondary_bg_color ?? tp.bg_color,
  );
  setVar("--tg-theme-text-color", tp.text_color);
  setVar("--tg-theme-hint-color", tp.hint_color);
  setVar("--tg-theme-link-color", tp.link_color);
  setVar("--tg-theme-button-color", tp.button_color);
  setVar("--tg-theme-button-text-color", tp.button_text_color);
  setVar(
    "--tg-theme-accent-text-color",
    tp.accent_text_color ?? tp.link_color ?? tp.button_color,
  );
  setVar(
    "--tg-theme-subtitle-text-color",
    tp.subtitle_text_color ?? tp.hint_color,
  );
  setVar("--tg-theme-destructive-text-color", tp.destructive_text_color);

  if (
    typeof wa.viewportStableHeight === "number" &&
    wa.viewportStableHeight > 0
  ) {
    root.style.setProperty(
      "--tg-viewport-stable-height",
      `${wa.viewportStableHeight}px`,
    );
  }
  const safeTop =
    (wa.safeAreaInset?.top ?? 0) + (wa.contentSafeAreaInset?.top ?? 0);
  const safeBottom =
    (wa.safeAreaInset?.bottom ?? 0) + (wa.contentSafeAreaInset?.bottom ?? 0);
  root.style.setProperty("--tg-safe-top", `${safeTop}px`);
  root.style.setProperty("--tg-safe-bottom", `${safeBottom}px`);

  try {
    if (tp.secondary_bg_color) {
      wa.setBackgroundColor?.(tp.secondary_bg_color);
    } else if (tp.bg_color) {
      wa.setBackgroundColor?.(tp.bg_color);
    }
    if (tp.header_bg_color) {
      wa.setHeaderColor?.(tp.header_bg_color);
    } else if (tp.secondary_bg_color) {
      wa.setHeaderColor?.(tp.secondary_bg_color);
    }
  } catch {
    // Older Telegram clients may ignore custom hex header/bg colors.
  }
}

export function subscribeTelegramEvents(
  wa: TelegramWebApp | null,
  onThemeChange?: (scheme: "light" | "dark") => void,
): () => void {
  if (!wa?.onEvent) return () => {};
  const handleTheme = () => {
    applyTelegramTheme(wa);
    onThemeChange?.(wa.colorScheme === "dark" ? "dark" : "light");
  };
  const handleViewport = () => {
    applyTelegramTheme(wa);
  };
  wa.onEvent("themeChanged", handleTheme);
  wa.onEvent("viewportChanged", handleViewport);
  wa.onEvent("safeAreaChanged", handleViewport);
  wa.onEvent("contentSafeAreaChanged", handleViewport);
  wa.onEvent("fullscreenChanged", handleViewport);
  return () => {
    wa.offEvent?.("themeChanged", handleTheme);
    wa.offEvent?.("viewportChanged", handleViewport);
    wa.offEvent?.("safeAreaChanged", handleViewport);
    wa.offEvent?.("contentSafeAreaChanged", handleViewport);
    wa.offEvent?.("fullscreenChanged", handleViewport);
  };
}

export function isMobileTelegramClient(wa: TelegramWebApp): boolean {
  const p = (wa.platform ?? "").toLowerCase();
  if (p !== "android" && p !== "android_x" && p !== "ios") {
    return false;
  }
  if (typeof navigator !== "undefined") {
    const ua = navigator.userAgent ?? "";
    if (
      /Macintosh|Mac OS X|Windows NT|X11|CrOS/i.test(ua) &&
      !/iPhone|iPod|Android/i.test(ua)
    ) {
      return false;
    }
    if (
      typeof navigator.maxTouchPoints === "number" &&
      navigator.maxTouchPoints === 0
    ) {
      return false;
    }
  }
  if (
    typeof window !== "undefined" &&
    typeof window.matchMedia === "function" &&
    window.matchMedia("(hover: hover) and (pointer: fine)").matches
  ) {
    return false;
  }
  return true;
}

function ensureMobileFullscreen(wa: TelegramWebApp): void {
  if (!isMobileTelegramClient(wa)) {
    if (wa.isFullscreen) {
      try {
        wa.exitFullscreen?.();
      } catch {
        // Optional on older Telegram clients.
      }
    }
    return;
  }
  if (!wa.isFullscreen) {
    try {
      wa.requestFullscreen?.();
    } catch {
      // Optional on Telegram clients before Bot API 8.0.
    }
  }
}

export async function loadTelegramSDK(
  timeoutMs = 2500,
): Promise<TelegramWebApp | null> {
  const existing = getTelegramWebApp();
  if (isSandboxedMiniApp()) {
    applyTelegramTheme(existing);
    return existing;
  }
  if (existing) {
    existing.ready();
    existing.expand();
    try {
      existing.disableVerticalSwipes?.();
    } catch {
      // Optional on older WebApp versions.
    }
    ensureMobileFullscreen(existing);
    applyTelegramTheme(existing);
    return existing;
  }

  await new Promise<void>((resolve) => {
    const script = document.createElement("script");
    script.src = SCRIPT_SRC;
    script.async = true;
    const timer = window.setTimeout(() => resolve(), timeoutMs);
    script.onload = () => {
      window.clearTimeout(timer);
      resolve();
    };
    script.onerror = () => {
      window.clearTimeout(timer);
      resolve();
    };
    document.head.appendChild(script);
  });

  const wa = getTelegramWebApp();
  if (wa) {
    wa.ready();
    wa.expand();
    try {
      wa.disableVerticalSwipes?.();
    } catch {
      // Optional on older WebApp versions.
    }
    ensureMobileFullscreen(wa);
    applyTelegramTheme(wa);
  }
  return wa;
}

export function hapticSuccess(): void {
  getTelegramWebApp()?.HapticFeedback?.notificationOccurred?.("success");
}

export function hapticError(): void {
  getTelegramWebApp()?.HapticFeedback?.notificationOccurred?.("error");
}

export function hapticImpact(
  style: "light" | "medium" | "heavy" = "light",
): void {
  getTelegramWebApp()?.HapticFeedback?.impactOccurred?.(style);
}

export function hapticSelection(): void {
  getTelegramWebApp()?.HapticFeedback?.selectionChanged?.();
}

export function confirmTelegramAction(message: string): Promise<boolean> {
  const wa = getTelegramWebApp();
  if (wa?.showConfirm) {
    return new Promise<boolean>((resolve) => {
      try {
        wa.showConfirm?.(message, (ok) => resolve(Boolean(ok)));
      } catch {
        resolve(window.confirm(message));
      }
    });
  }
  return Promise.resolve(window.confirm(message));
}

export function openTelegramDownload(
  relativeOrAbsoluteUrl: string,
  filename: string,
): void {
  const absUrl = new URL(
    relativeOrAbsoluteUrl,
    window.location.origin,
  ).toString();
  const wa = getTelegramWebApp();
  if (wa?.downloadFile) {
    try {
      wa.downloadFile({ url: absUrl, file_name: filename || "attachment" });
      return;
    } catch {
      // Fall through to openLink.
    }
  }
  if (wa?.openLink) {
    try {
      wa.openLink(absUrl);
      return;
    } catch {
      // Fall through to browser link.
    }
  }
  const a = document.createElement("a");
  a.href = absUrl;
  a.download = filename || "attachment";
  if (!isSandboxedMiniApp()) a.target = "_blank";
  a.rel = "noopener noreferrer";
  document.body.appendChild(a);
  a.click();
  a.remove();
}
