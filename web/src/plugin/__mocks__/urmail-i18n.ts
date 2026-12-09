export function useExtensionTranslation() {
  return {
    t: (_key: string, fallback?: string) => fallback ?? _key,
    locale: "en",
    ready: true,
    textdomain: "plugin:telegram-bot",
  };
}
