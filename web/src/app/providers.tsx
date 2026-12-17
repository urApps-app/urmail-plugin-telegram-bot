import {
  createContext,
  useContext,
  useEffect,
  useMemo,
  useState,
  type ReactNode,
} from "react";
import i18n from "i18next";
import { initReactI18next } from "react-i18next";
import { request } from "@/lib/api/client";
import { isSandboxedMiniApp } from "@/features/tg-app/public-app-bridge";
import { adaptCatalogue } from "./catalogue";
import english from "../../../i18n/en.json";
import chinese from "../../../i18n/zh-CN.json";

export const FALLBACK_LOCALE = "zh-CN";
// Plugin-owned key: the page shares an origin with urMail, so it must never use
// (or overwrite) core storage keys such as "urmail.locale".
export const LOCALE_STORAGE_KEY = "urmail_tg_app_locale";

interface I18nContextValue {
  locale: string;
  setLocale: (locale: string) => void;
}

function preferredLocale(): string {
  try {
    const stored = window.localStorage.getItem(LOCALE_STORAGE_KEY);
    if (stored) return stored;
  } catch {
    // Opaque frames cannot access storage but still expose the browser locale.
  }
  return window.navigator.language.toLowerCase().startsWith("en") ? "en" : FALLBACK_LOCALE;
}

const I18nContext = createContext<I18nContextValue | null>(null);

async function loadCatalogue(locale: string): Promise<Record<string, string>> {
  if (isSandboxedMiniApp()) {
    // The opaque frame cannot open connections. Use the signed package catalogs.
    return adaptCatalogue(locale === "en" ? english : chinese);
  }
  const encoded = encodeURIComponent(locale);
  const [coreRes, pluginRes] = await Promise.allSettled([
    request<Record<string, string>>(`/api/v1/i18n/${encoded}`, {
      cache: "no-cache",
    }),
    request<Record<string, string>>(
      `/api/v1/i18n/plugins/telegram-bot/${encoded}`,
      { cache: "no-cache" },
    ),
  ]);
  const merged: Record<string, string> = {};
  if (coreRes.status === "fulfilled" && coreRes.value) {
    Object.assign(merged, adaptCatalogue(coreRes.value));
  }
  if (pluginRes.status === "fulfilled" && pluginRes.value) {
    Object.assign(merged, adaptCatalogue(pluginRes.value));
  }
  return merged;
}

export function I18nProvider({
  children,
  initialLocale = FALLBACK_LOCALE,
}: {
  children: ReactNode;
  initialLocale?: string;
}) {
  const [locale, setLocaleState] = useState(() =>
    initialLocale === FALLBACK_LOCALE ? preferredLocale() : initialLocale,
  );
  const [ready, setReady] = useState(() => i18n.isInitialized);
  const setLocale = (next: string) => {
    try {
      window.localStorage.setItem(LOCALE_STORAGE_KEY, next);
    } catch {
      // Storage is optional.
    }
    setLocaleState(next);
  };

  useEffect(() => {
    let cancelled = false;

    async function load() {
      const catalogue = await loadCatalogue(locale);
      if (cancelled) return;

      if (!i18n.isInitialized) {
        await i18n.use(initReactI18next).init({
          lng: locale,
          fallbackLng: FALLBACK_LOCALE,
          keySeparator: false,
          nsSeparator: false,
          resources: { [locale]: { translation: catalogue } },
          interpolation: { escapeValue: false },
        });
        if (!cancelled) setReady(true);
        return;
      }

      if (Object.keys(catalogue).length > 0) {
        i18n.addResourceBundle(locale, "translation", catalogue, true, true);
      }
      await i18n.changeLanguage(locale);
      if (!cancelled) setReady(true);
    }

    void load();
    return () => {
      cancelled = true;
    };
  }, [locale]);

  useEffect(() => {
    document.documentElement.lang = locale;
  }, [locale]);
  const value = useMemo(() => ({ locale, setLocale }), [locale]);

  return (
    <I18nContext.Provider value={value}>
      {ready ? (
        children
      ) : (
        <div
          aria-busy="true"
          className="min-h-screen flex items-center justify-center bg-background text-sm text-muted-foreground"
        >
          {locale === "en" ? english["state.loading"] : chinese["state.loading"]}
        </div>
      )}
    </I18nContext.Provider>
  );
}

export function useI18nLocale(): I18nContextValue {
  const context = useContext(I18nContext);
  if (!context) {
    throw new Error("useI18nLocale must be used inside I18nProvider");
  }
  return context;
}
