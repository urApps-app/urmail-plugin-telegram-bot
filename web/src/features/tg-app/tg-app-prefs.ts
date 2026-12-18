export type LeftSwipeAction = "archive" | "delete";
export type DefaultStartupView = "default_mailbox" | "unified";

export interface TgAppPrefs {
  autoMarkRead: boolean;
  lightEmailPaperInDark: boolean;
  leftSwipeAction: LeftSwipeAction;
  defaultStartupView: DefaultStartupView;
}

export const DEFAULT_TG_APP_PREFS: TgAppPrefs = {
  autoMarkRead: true,
  lightEmailPaperInDark: true,
  leftSwipeAction: "archive",
  defaultStartupView: "default_mailbox",
};

export function parseAppPrefs(prefs: Partial<TgAppPrefs>): TgAppPrefs {
  return {
    autoMarkRead: prefs.autoMarkRead === true,
    lightEmailPaperInDark: prefs.lightEmailPaperInDark !== false,
    leftSwipeAction: prefs.leftSwipeAction === "delete" ? "delete" : "archive",
    defaultStartupView:
      prefs.defaultStartupView === "unified" ? "unified" : "default_mailbox",
  };
}
