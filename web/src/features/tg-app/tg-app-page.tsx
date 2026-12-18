import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import { useTranslation } from "react-i18next";
import {
  Activity,
  Inbox,
  Mail,
  PenSquare,
  Settings,
  ShieldAlert,
} from "lucide-react";
import {
  Card,
  CardContent,
  CardDescription,
  CardHeader,
  CardTitle,
} from "@/components/ui/card";
import { useApiErrorMessage } from "@/lib/api/use-api-error-message";
import {
  getTelegramWebApp,
  hapticError,
  hapticSelection,
  hapticSuccess,
  loadTelegramSDK,
  subscribeTelegramEvents,
} from "./telegram-sdk";
import {
  appPreferences,
  hasScope,
  validGeneration,
  authenticateMiniApp,
  batchTgMailAction,
  deleteTgBinding,
  getTgMailboxPreferences,
  getTgDraft,
  listTgFolders,
  listTgMessages,
  listTgUnifiedMessages,
  moveTgMessage,
  performTgMailAction,
  readTgMessage,
  listQueuedMail,
  cancelQueuedMail,
  QueuedMail,
  setTgToken,
  summarizeTgMessage,
  getTgBindings,
  TgBindingPatch,
  TgContentPolicy,
  TgFolder,
  TgMailAction,
  TgMailboxBinding,
  TgMailboxPreferences,
  TgMessageDetail,
  TgMessageItem,
  tgEffectiveBindingPolicy,
  tgPolicyAllows,
  updateTgBinding,
  updateTgMailboxPreferences,
} from "./tg-app-api";
import { TgBindView } from "./tg-bind-view";
import {
  ComposeSeed,
  PendingTgSend,
  TgComposeView,
  draftSeed,
} from "./tg-compose-view";
import { TgInboxView, UNIFIED_MAILBOX_ID } from "./tg-inbox-view";
import { TgMessageDetailView } from "./tg-message-detail";
import { TgOpsView } from "./tg-ops-view";
import {
  DEFAULT_TG_APP_PREFS,
  TgAppPrefs,
  parseAppPrefs,
} from "./tg-app-prefs";
import { TgSettingsView } from "./tg-settings-view";
import {
  formatMailDetailDate,
  getFolderUnread,
  isArchiveFolder,
  isDraftsFolder,
  isSentOrDraftsFolder,
  isSpamFolder,
  TG_SAFE_BOTTOM,
  TG_SAFE_TOP,
} from "./tg-app-utils";

type ActiveTab = "inbox" | "compose" | "ops" | "settings";

const PAGE_SIZE = 25;

function inFlight(row: QueuedMail) {
  return ["pending", "preparing", "submitting"].includes(row.status);
}

function recentSend(row: QueuedMail) {
  if (row.status !== "sent") return false;
  const age =
    Date.parse(row.server_time) - Date.parse(row.sent_at || row.send_at);
  return !Number.isFinite(age) || age < 300_000;
}

function requiresQueueReview(rows: QueuedMail[]) {
  return rows.some(
    (row) =>
      !row ||
      !["sent", "cancelled", "failed"].includes(row.status) ||
      recentSend(row),
  );
}

interface MailSubmission {
  row: QueuedMail;
  mailboxId: number;
  deadline: number;
  restoreSeed?: PendingTgSend["restoreSeed"];
}
function submission(
  row: QueuedMail,
  mailboxId: number,
  restoreSeed?: PendingTgSend["restoreSeed"],
): MailSubmission {
  return {
    row,
    mailboxId,
    restoreSeed,
    deadline:
      Date.now() + Date.parse(row.send_at) - Date.parse(row.server_time),
  };
}

export function TgAppPage() {
  const { t, i18n } = useTranslation();
  const [bootAttempt, setBootAttempt] = useState(0);
  const errorMessage = useApiErrorMessage();
  const errorMessageRef = useRef(errorMessage);
  errorMessageRef.current = errorMessage;

  const [bootState, setBootState] = useState<
    "loading" | "ready" | "no_sdk" | "error"
  >("loading");
  const [bootError, setBootError] = useState<string | null>(null);
  const [dark, setDark] = useState<boolean>(false);
  const [tgUsername, setTgUsername] = useState("");
  const [opsAuthorized, setOpsAuthorized] = useState(false);
  const [contentPolicy, setContentPolicy] = useState<
    TgContentPolicy | undefined
  >(undefined);
  const [bindings, setBindings] = useState<TgMailboxBinding[]>([]);
  const [activeMailboxId, setActiveMailboxId] = useState<number>(0);

  const [activeTab, setActiveTab] = useState<ActiveTab>("inbox");
  const [showBindForm, setShowBindForm] = useState(false);
  const [initialBindToken, setInitialBindToken] = useState<string | undefined>(
    undefined,
  );
  const [toast, setToast] = useState<string | null>(null);
  const [opsRevoked, setOpsRevoked] = useState(false);
  const revokeOps = useCallback(() => {
    setOpsAuthorized(false);
    setOpsRevoked(true);
    setActiveTab((tab) => (tab === "ops" ? "inbox" : tab));
  }, []);
  useEffect(() => {
    const update = (event: Event) => {
      if ((event as CustomEvent<boolean>).detail === true) {
        setOpsAuthorized(true);
        setOpsRevoked(false);
      } else if (opsAuthorized) revokeOps();
    };
    window.addEventListener("tg-ops-authorization", update);
    return () => window.removeEventListener("tg-ops-authorization", update);
  }, [opsAuthorized, revokeOps]);
  useEffect(() => {
    if (!opsRevoked) return;
    if (bindings.length) setToast(t("tg_app.ops_access_lost"));
    const focus = document.querySelector<HTMLElement>("[data-ops-fallback]");
    if (focus && document.activeElement === document.body) focus.focus();
  }, [opsRevoked, bindings.length, t]);

  // Inbox state
  const [folders, setFolders] = useState<TgFolder[]>([]);
  const [folder, setFolder] = useState("INBOX");
  const [unreadOnly, setUnreadOnly] = useState(false);
  const unreadOnlyRef = useRef(unreadOnly);
  unreadOnlyRef.current = unreadOnly;
  const [starredOnly, setStarredOnly] = useState(false);
  const [searchQuery, setSearchQuery] = useState("");
  const [appliedQuery, setAppliedQuery] = useState("");
  const [messages, setMessages] = useState<TgMessageItem[]>([]);
  const [total, setTotal] = useState(0);
  const [hasMore, setHasMore] = useState(false);
  const [listLoading, setListLoading] = useState(false);
  const [loadingMore, setLoadingMore] = useState(false);
  const [listError, setListError] = useState<string | null>(null);

  // Message detail state
  const [selectedRef, setSelectedRef] = useState<{
    mailboxId: number;
    folder: string;
    uid: number;
    validity: number;
  } | null>(null);
  const [detail, setDetail] = useState<TgMessageDetail | null>(null);
  const [detailLoading, setDetailLoading] = useState(false);
  const [imagesLoaded, setImagesLoaded] = useState(false);
  const [summaryText, setSummaryText] = useState<string | null>(null);
  const [summaryLoading, setSummaryLoading] = useState(false);
  const [actionBusy, setActionBusy] = useState(false);

  // Compose seed & preferences
  const [editors, setEditors] = useState<ComposeSeed[]>([]);
  const [editorId, setEditorId] = useState(0);
  const [reviewQueue, setReviewQueue] = useState<Record<number, boolean>>({});
  const sendingEditors = useRef(new Set<number>());
  const editorIdSeq = useRef(0);
  const editor = editors.find((e) => e.nonce === editorId) ?? editors.at(-1);
  const currentView = useRef({
    activeTab,
    editor: editor?.nonce,
    selectedRef,
    showBindForm,
  });
  currentView.current = {
    activeTab,
    editor: editor?.nonce,
    selectedRef,
    showBindForm,
  };
  const addEditor = useCallback(
    (seed: Omit<ComposeSeed, "nonce">, focus = true) => {
      const nonce = ++editorIdSeq.current;
      setEditors((prev) => [...prev, { ...seed, nonce }]);
      if (focus) {
        detailReqRef.current++;
        setSelectedRef(null);
        setDetail(null);
        setEditorId(nonce);
        setActiveTab("compose");
      }
    },
    [],
  );
  const closeEditor = (nonce: number) => {
    setEditors((prev) => prev.filter((e) => e.nonce !== nonce));
    const view = currentView.current;
    if (view.editor === nonce && view.activeTab === "compose")
      setActiveTab("inbox");
  };
  const [appPrefs, setAppPrefs] = useState(DEFAULT_TG_APP_PREFS);
  const prefsWrite = useRef(Promise.resolve());
  const updateAppPrefs = (patch: Partial<TgAppPrefs>) => {
    setAppPrefs((prev) => ({ ...prev, ...patch }));
    prefsWrite.current = prefsWrite.current.then(async () => {
      try {
        await appPreferences(patch);
      } catch {
        setToast(t("tg_app.mini_prefs_failed"));
      }
    });
  };
  const policyRef = useRef(contentPolicy);
  policyRef.current = contentPolicy;
  const bindingsRef = useRef(bindings);
  bindingsRef.current = bindings;
  const messagesRef = useRef(messages);
  messagesRef.current = messages;
  const appPrefsRef = useRef(appPrefs);
  appPrefsRef.current = appPrefs;
  const [mailboxPrefsById, setMailboxPrefsById] = useState<
    Record<number, TgMailboxPreferences>
  >({});
  const receiptList = useRef<HTMLDivElement>(null);
  const revealReceipt = useRef(false);
  const hiddenReceipts = useRef(new Map<number, string>());
  const [submissions, setSubmissions] = useState<MailSubmission[]>([]);
  const [now, setNow] = useState(Date.now);
  const unifiedCursor = useRef("");
  const tRef = useRef(t);
  tRef.current = t;

  // Monotonic request IDs to prevent stale async responses from overwriting newer selections.
  const inboxReqRef = useRef(0);
  const foldersReqRef = useRef(0);
  const detailReqRef = useRef(0);
  const summaryReqRef = useRef(0);

  useEffect(() => {
    summaryReqRef.current += 1;
    setSummaryLoading(false);
  }, [selectedRef?.mailboxId, selectedRef?.folder, selectedRef?.uid]);

  const adjustFolderUnread = useCallback(
    (targetFolder: string, delta: number) => {
      if (!delta) return;
      const lowerTarget = targetFolder.toLowerCase().trim();
      setFolders((prev) =>
        prev.map((f) => {
          if (f.name.toLowerCase().trim() !== lowerTarget) return f;
          const cur = getFolderUnread(f);
          const next = Math.max(0, cur + delta);
          if (next === cur) return f;
          return { ...f, unread: next, unseen: next };
        }),
      );
    },
    [],
  );

  const loadFoldersForMailbox = useCallback((mbId: number) => {
    const reqId = ++foldersReqRef.current;
    setFolders([]);
    if (mbId <= 0) {
      setFolders([]);
      return;
    }
    void listTgFolders(mbId)
      .then((r) => {
        if (reqId !== foldersReqRef.current) return;
        setFolders(r.folders ?? []);
      })
      .catch(() => {});
  }, []);

  const showToast = useCallback((text: string) => {
    setToast(text);
  }, []);

  useEffect(() => {
    if (!toast) return;
    const id = window.setTimeout(() => setToast(null), 2600);
    return () => window.clearTimeout(id);
  }, [toast]);

  const activeBinding = useMemo(() => {
    if (activeMailboxId > 0) {
      const found = bindings.find((b) => b.mailbox_id === activeMailboxId);
      if (found) return found;
    }
    return bindings.find((b) => b.is_default) ?? bindings[0] ?? null;
  }, [bindings, activeMailboxId]);

  const loadMailboxPreferences = useCallback((mailboxIds: number[]) => {
    for (const mbId of mailboxIds) {
      if (
        !mbId ||
        mbId <= 0 ||
        !hasScope(
          bindingsRef.current.find((b) => b.mailbox_id === mbId),
          "mail:read",
        )
      )
        continue;
      void getTgMailboxPreferences(mbId)
        .then((prefs) => {
          setMailboxPrefsById((prev) => ({ ...prev, [mbId]: prefs }));
        })
        .catch(() => {});
    }
  }, []);

  const loadInbox = useCallback(
    async (
      mbId: number,
      targetFolder: string,
      unread: boolean,
      starred: boolean,
      q: string,
      opts: { append?: boolean; offset?: number } = {},
    ) => {
      if (!mbId) return;
      const reqId = ++inboxReqRef.current;
      if (opts.append) setLoadingMore(true);
      else {
        setAppliedQuery(q);
        unifiedCursor.current = "";
        setMessages([]);
        setTotal(0);
        setHasMore(false);
        setListLoading(true);
        setLoadingMore(false);
      }
      setListError(null);
      try {
        if (mbId === UNIFIED_MAILBOX_ID) {
          const res = await listTgUnifiedMessages({
            unread_only: unread,
            starred_only: starred,
            q,
            limit: PAGE_SIZE,
            cursor: opts.append ? unifiedCursor.current : undefined,
          });
          if (reqId !== inboxReqRef.current) return;
          unifiedCursor.current = res.next_cursor ?? "";
          setMessages((prev) =>
            opts.append
              ? [...prev, ...(res.messages ?? [])]
              : (res.messages ?? []),
          );
          setTotal(res.total ?? 0);
          setHasMore(Boolean(res.has_more && res.next_cursor));
          if (res.failed_mailboxes?.length)
            setListError(
              tRef.current("tg_app.unified_partial", {
                defaultValue: "部分邮箱暂时无法读取，列表不完整，请刷新重试。",
              }),
            );
          return;
        }
        const res = await listTgMessages(mbId, {
          folder: targetFolder,
          unread_only: unread,
          starred_only: starred,
          q,
          limit: PAGE_SIZE,
          offset: opts.offset ?? 0,
        });
        if (reqId !== inboxReqRef.current) return;
        const nextItems = (res.messages ?? []).map((m) => ({
          ...m,
          folder: m.folder ?? targetFolder,
          mailbox_id: m.mailbox_id ?? mbId,
        }));
        if (
          nextItems.some(
            (m) =>
              m.mailbox_id !== mbId ||
              m.folder !== targetFolder ||
              (opts.append &&
                messagesRef.current.length > 0 &&
                m.uid_validity !== messagesRef.current[0].uid_validity),
          )
        ) {
          setMessages([]);
          setHasMore(false);
          setListError(tRef.current("tg_app.mini_stale"));
          return;
        }
        setTotal(res.total ?? nextItems.length);
        setHasMore(Boolean(res.has_more));
        if (opts.append) {
          setMessages((prev) => {
            const seen = new Set(
              prev.map((m) => `${m.mailbox_id ?? mbId}:${m.uid}`),
            );
            const merged = [...prev];
            for (const item of nextItems) {
              const key = `${item.mailbox_id ?? mbId}:${item.uid}`;
              if (!seen.has(key)) merged.push(item);
            }
            return merged;
          });
        } else {
          setMessages(nextItems);
        }
      } catch (err: unknown) {
        if (reqId !== inboxReqRef.current) return;
        if (mbId === UNIFIED_MAILBOX_ID) {
          setHasMore(false);
          setListError(
            tRef.current("tg_app.unified_refresh", {
              defaultValue: "邮箱内容已变化或暂不可用，请刷新重试。",
            }),
          );
          return;
        }
        setListError(errorMessageRef.current(err));
      } finally {
        if (reqId === inboxReqRef.current) {
          setListLoading(false);
          setLoadingMore(false);
        }
      }
    },
    [],
  );

  const openMessage = useCallback(
    async (
      mbId: number,
      targetFolder: string,
      uid: number,
      validity: number,
      forceLoadImages = false,
    ) => {
      const reqId = ++detailReqRef.current;
      const binding = bindingsRef.current.find((b) => b.mailbox_id === mbId);
      if (!binding || !validGeneration(validity)) {
        setListError(tRef.current("tg_app.mini_stale"));
        return;
      }
      setSelectedRef({ mailboxId: mbId, folder: targetFolder, uid, validity });
      if (!forceLoadImages) {
        setDetail(null);
        setSummaryText(null);
        setImagesLoaded(false);
      }
      if (
        !hasScope(binding, "mail:read") ||
        !tgPolicyAllows(
          tgEffectiveBindingPolicy(binding.content_policy, policyRef.current),
          "read",
        )
      ) {
        setDetailLoading(false);
        return;
      }
      setDetailLoading(true);
      try {
        const wa = getTelegramWebApp();
        const isDark = wa?.colorScheme === "dark";
        const theme: "light" | "dark" =
          isDark && !appPrefsRef.current.lightEmailPaperInDark
            ? "dark"
            : "light";
        let res = await readTgMessage(mbId, uid, targetFolder, validity, {
          loadImages: forceLoadImages ? true : undefined,

          theme,
        });
        if (reqId !== detailReqRef.current) return;
        if (
          res.uid !== uid ||
          res.mailbox_id !== mbId ||
          res.folder !== targetFolder ||
          res.uid_validity !== validity
        ) {
          setSelectedRef(null);
          setDetail(null);
          setListError(tRef.current("tg_app.mini_stale"));
          return;
        }
        if (
          !forceLoadImages &&
          res.unread &&
          appPrefsRef.current.autoMarkRead &&
          hasScope(binding, "mail:write")
        ) {
          try {
            await performTgMailAction(
              mbId,
              uid,
              targetFolder,
              "read",
              validity,
            );
            res = { ...res, unread: false };
          } catch (err) {
            if (reqId === detailReqRef.current)
              setToast(errorMessageRef.current(err));
          }
          if (reqId !== detailReqRef.current) return;
        }
        setDetail(res);
        setImagesLoaded(Boolean(res.remote_images_loaded || forceLoadImages));

        if (res.unread !== true) {
          const wasUnread = messagesRef.current.some(
            (m) =>
              m.uid === uid &&
              m.uid_validity === validity &&
              m.mailbox_id === mbId &&
              m.folder === targetFolder &&
              m.unread,
          );
          setMessages((prev) => {
            if (unreadOnlyRef.current) {
              return prev.filter(
                (m) =>
                  !(
                    m.uid === uid &&
                    m.mailbox_id === mbId &&
                    m.folder === targetFolder &&
                    m.uid_validity === validity
                  ),
              );
            }
            return prev.map((m) =>
              m.uid === uid &&
              m.mailbox_id === mbId &&
              m.folder === targetFolder &&
              m.uid_validity === validity
                ? { ...m, unread: false }
                : m,
            );
          });
          if (wasUnread) {
            adjustFolderUnread(targetFolder, -1);
            if (unreadOnlyRef.current) {
              setTotal((n) => Math.max(0, n - 1));
            }
          }
        }
      } catch (err: unknown) {
        if (reqId !== detailReqRef.current) return;
        if (!forceLoadImages) {
          setSelectedRef(null);
          setDetail(null);
          setSummaryText(null);
        }
        setListError(errorMessageRef.current(err));
      } finally {
        if (reqId === detailReqRef.current) {
          setDetailLoading(false);
        }
      }
    },
    [adjustFolderUnread],
  );

  // Boot Telegram SDK & authenticate
  useEffect(() => {
    let cancelled = false;
    let unsubscribe = () => {};

    async function boot() {
      const wa = await loadTelegramSDK();
      if (cancelled) return;
      if (wa) {
        setDark(wa.colorScheme === "dark");
        unsubscribe = subscribeTelegramEvents(wa, (scheme) =>
          setDark(scheme === "dark"),
        );
      }
      const initData = wa?.initData?.trim() ?? "";
      if (!initData) {
        setBootState("no_sdk");
        return;
      }
      try {
        const auth = await authenticateMiniApp(initData);
        if (cancelled) return;
        setTgToken(auth.token);
        setTgUsername(auth.telegram_user?.username ?? "");
        const isOps = Boolean(auth.ops_authorized);
        setOpsAuthorized(isOps);
        setOpsRevoked(false);
        const list = auth.bindings ?? [];
        const resolvedPolicy =
          auth.content_policy ?? list[0]?.content_policy ?? undefined;
        setContentPolicy(resolvedPolicy);
        policyRef.current = resolvedPolicy;
        setBindings(list);
        bindingsRef.current = list;

        const def = list.find((b) => b.is_default) ?? list[0];
        const sp = new URLSearchParams(window.location.search);
        const bindTok = sp.get("bind_token")?.trim();
        if (bindTok) {
          setInitialBindToken(bindTok);
          setShowBindForm(true);
        }

        const tabParam = sp.get("tab");
        if (
          tabParam === "compose" &&
          list.length > 0 &&
          list.some(
            (b) =>
              hasScope(b, "mail:send") &&
              tgPolicyAllows(
                tgEffectiveBindingPolicy(b.content_policy, resolvedPolicy),
                "send",
              ),
          )
        ) {
          const requested = Number(sp.get("mb"));
          const senders = list.filter(
            (b) =>
              hasScope(b, "mail:send") &&
              tgPolicyAllows(
                tgEffectiveBindingPolicy(b.content_policy, resolvedPolicy),
                "send",
              ),
          );
          addEditor({
            mailboxId: (
              senders.find((b) => b.mailbox_id === requested) ??
              senders.find((b) => b.is_default) ??
              senders[0]
            ).mailbox_id,
          });
        } else if (tabParam === "ops" && isOps) {
          setActiveTab("ops");
        } else if (list.length === 0 && isOps) {
          setActiveTab("ops");
        }

        const mbParam = Number(sp.get("mb") ?? "0");
        const folderParam = sp.get("folder") ?? "INBOX";
        const uidParam = Number(sp.get("uid") ?? "0");
        const validity = Number(sp.get("uid_validity"));
        let initialPrefs = DEFAULT_TG_APP_PREFS;
        if (list.length) {
          try {
            initialPrefs = parseAppPrefs(await appPreferences());
          } catch {
            initialPrefs = { ...DEFAULT_TG_APP_PREFS, autoMarkRead: false };
            if (!cancelled) setToast(tRef.current("tg_app.mini_prefs_failed"));
          }
          if (cancelled) return;
          appPrefsRef.current = initialPrefs;
          setAppPrefs(initialPrefs);
        }
        const useUnifiedStart =
          mbParam <= 0 &&
          uidParam <= 0 &&
          list.length > 1 &&
          initialPrefs.defaultStartupView === "unified";
        const targetMb = useUnifiedStart
          ? UNIFIED_MAILBOX_ID
          : mbParam > 0 && list.some((b) => b.mailbox_id === mbParam)
            ? mbParam
            : (def?.mailbox_id ?? 0);
        if (targetMb !== 0) setActiveMailboxId(targetMb);
        if (folderParam) setFolder(folderParam);

        setBootState("ready");

        if (list.length > 0) {
          loadMailboxPreferences(list.map((b) => b.mailbox_id));
        }
        if (targetMb !== 0) {
          if (targetMb > 0) {
            loadFoldersForMailbox(targetMb);
          }
          const inbox = loadInbox(targetMb, folderParam, false, false, "");
          if (uidParam > 0 && targetMb > 0 && tabParam !== "compose") {
            if (!validGeneration(validity) || mbParam !== targetMb)
              setListError(tRef.current("tg_app.mini_stale"));
            else {
              const initial = inboxReqRef.current;
              const selection = detailReqRef.current;
              await inbox;
              if (
                !cancelled &&
                initial === inboxReqRef.current &&
                selection === detailReqRef.current
              )
                void openMessage(targetMb, folderParam, uidParam, validity);
            }
          }
        }
      } catch (err: unknown) {
        if (!cancelled) {
          setBootError(errorMessageRef.current(err));
          setBootState("error");
        }
      }
    }

    void boot();
    return () => {
      cancelled = true;
      unsubscribe();
    };
  }, [
    addEditor,
    bootAttempt,
    loadFoldersForMailbox,
    loadInbox,
    loadMailboxPreferences,
    openMessage,
  ]);

  // Sync native Telegram BackButton for detail view or add-mailbox bind form
  useEffect(() => {
    const wa = getTelegramWebApp();
    if (!wa?.BackButton) return;
    const canGoBack =
      selectedRef !== null ||
      (showBindForm && (bindings.length > 0 || opsAuthorized));
    if (!canGoBack) {
      wa.BackButton.hide();
      return;
    }
    const onBack = () => {
      if (selectedRef !== null) {
        detailReqRef.current += 1;
        setSelectedRef(null);
        setDetail(null);
        setSummaryText(null);
      } else if (showBindForm) {
        setShowBindForm(false);
        setInitialBindToken(undefined);
      }
    };
    wa.BackButton.show();
    wa.BackButton.onClick(onBack);
    return () => {
      wa.BackButton?.offClick(onBack);
      wa.BackButton?.hide();
    };
  }, [selectedRef, showBindForm, bindings.length, opsAuthorized]);

  const handleBound = (binding?: TgMailboxBinding) => {
    setShowBindForm(false);
    setInitialBindToken(undefined);
    if (binding) {
      bindingsRef.current = [
        binding,
        ...bindingsRef.current.filter(
          (b) => b.mailbox_id !== binding.mailbox_id,
        ),
      ];
      setBindings((prev) => {
        const filtered = prev.filter(
          (b) => b.mailbox_id !== binding.mailbox_id,
        );
        return [binding, ...filtered];
      });
      setActiveMailboxId(binding.mailbox_id);
      setFolder("INBOX");
      setActiveTab("inbox");
      setUnreadOnly(false);
      setStarredOnly(false);
      setSearchQuery("");
      loadFoldersForMailbox(binding.mailbox_id);
      loadMailboxPreferences([binding.mailbox_id]);
      void loadInbox(binding.mailbox_id, "INBOX", false, false, "");
    }
    showToast(t("tg_app.bind_success_toast", { defaultValue: "账号绑定成功" }));
  };

  const handleSelectMailbox = (nextMbId: number) => {
    detailReqRef.current += 1;
    setActiveMailboxId(nextMbId);
    setSearchQuery(appliedQuery);
    setFolder("INBOX");
    setSelectedRef(null);
    setDetail(null);
    loadFoldersForMailbox(nextMbId);
    void loadInbox(nextMbId, "INBOX", unreadOnly, starredOnly, appliedQuery);
  };

  const canModify = (id: number, action: TgMailAction) => {
    const binding = bindings.find((b) => b.mailbox_id === id);
    return (
      hasScope(binding, "mail:write") &&
      (action !== "delete" || hasScope(binding, "mail:delete"))
    );
  };
  const handleQuickAction = async (
    item: TgMessageItem,
    action: TgMailAction,
  ) => {
    const generation = inboxReqRef.current;
    const mbId = item.mailbox_id ?? activeMailboxId;
    if (
      !validGeneration(item.uid_validity) ||
      !messagesRef.current.includes(item) ||
      !canModify(mbId, action)
    )
      return;
    const fld = item.folder ?? folder;
    if (!mbId || mbId === UNIFIED_MAILBOX_ID) return;
    try {
      await performTgMailAction(mbId, item.uid, fld, action, item.uid_validity);
      if (generation !== inboxReqRef.current) return;
      hapticSuccess();
      if (action === "archive" || action === "spam" || action === "delete") {
        setMessages((prev) =>
          prev.filter(
            (m) =>
              !(
                m.uid === item.uid &&
                (m.mailbox_id === undefined || m.mailbox_id === mbId)
              ),
          ),
        );
        setTotal((n) => Math.max(0, n - 1));
        if (item.unread && activeMailboxId === mbId) {
          adjustFolderUnread(fld, -1);
        }
      } else if (action === "read" || action === "unread") {
        const nextUnread = action === "unread";
        const delta = nextUnread ? (item.unread ? 0 : 1) : item.unread ? -1 : 0;
        if (delta !== 0 && activeMailboxId === mbId) {
          adjustFolderUnread(fld, delta);
        }
        setMessages((prev) => {
          if (unreadOnly && !nextUnread) {
            return prev.filter(
              (m) =>
                !(
                  m.uid === item.uid &&
                  (m.mailbox_id === undefined || m.mailbox_id === mbId)
                ),
            );
          }
          return prev.map((m) =>
            m.uid === item.uid &&
            (m.mailbox_id === undefined || m.mailbox_id === mbId)
              ? { ...m, unread: nextUnread }
              : m,
          );
        });
        if (unreadOnly && !nextUnread && item.unread) {
          setTotal((n) => Math.max(0, n - 1));
        }
      }
      showToast(
        action === "archive"
          ? t("tg_app.toast_archived", { defaultValue: "已归档" })
          : action === "read"
            ? t("tg_app.toast_marked_read", { defaultValue: "已标为已读" })
            : action === "unread"
              ? t("tg_app.toast_marked_unread", { defaultValue: "已标为未读" })
              : t("tg_app.toast_done", { defaultValue: "操作完成" }),
      );
    } catch (err: unknown) {
      hapticError();
      setListError(errorMessage(err));
    }
  };

  const handleBatchAction = async (
    items: TgMessageItem[],
    action: TgMailAction,
  ) => {
    const generation = inboxReqRef.current;
    const groups = new Map<
      string,
      { mailboxId: number; folder: string; uids: number[]; validity: number }
    >();
    for (const item of items) {
      const mbId = item.mailbox_id ?? activeMailboxId;
      const fld = item.folder ?? folder;
      if (!mbId || mbId === UNIFIED_MAILBOX_ID) continue;
      if (
        !validGeneration(item.uid_validity) ||
        !messagesRef.current.includes(item) ||
        !canModify(mbId, action)
      ) {
        setListError(t("tg_app.mini_stale"));
        return;
      }
      const k = JSON.stringify([mbId, fld, item.uid_validity]);
      const existing = groups.get(k);
      if (existing) existing.uids.push(item.uid);
      else
        groups.set(k, {
          mailboxId: mbId,
          folder: fld,
          uids: [item.uid],
          validity: item.uid_validity,
        });
    }
    try {
      for (const g of groups.values()) {
        await batchTgMailAction(
          g.mailboxId,
          g.folder,
          g.uids,
          action,
          g.validity,
        );
        if (generation !== inboxReqRef.current) return;
      }
      hapticSuccess();
      const affected = new Set(
        items.map((i) => `${i.mailbox_id ?? activeMailboxId}:${i.uid}`),
      );
      if (action === "archive" || action === "spam" || action === "delete") {
        setMessages((prev) =>
          prev.filter(
            (m) => !affected.has(`${m.mailbox_id ?? activeMailboxId}:${m.uid}`),
          ),
        );
        setTotal((n) => Math.max(0, n - items.length));
        if (activeMailboxId > 0) {
          const unreadDelta = items.filter(
            (i) =>
              i.unread && (i.mailbox_id ?? activeMailboxId) === activeMailboxId,
          ).length;
          if (unreadDelta > 0) adjustFolderUnread(folder, -unreadDelta);
        }
      } else if (action === "read" || action === "unread") {
        const nextUnread = action === "unread";
        if (activeMailboxId > 0) {
          const delta = items.reduce((acc, i) => {
            if ((i.mailbox_id ?? activeMailboxId) !== activeMailboxId)
              return acc;
            if (nextUnread) return acc + (i.unread ? 0 : 1);
            return acc + (i.unread ? -1 : 0);
          }, 0);
          if (delta !== 0) adjustFolderUnread(folder, delta);
        }
        setMessages((prev) => {
          if (unreadOnly && !nextUnread) {
            return prev.filter(
              (m) =>
                !affected.has(`${m.mailbox_id ?? activeMailboxId}:${m.uid}`),
            );
          }
          return prev.map((m) =>
            affected.has(`${m.mailbox_id ?? activeMailboxId}:${m.uid}`)
              ? { ...m, unread: nextUnread }
              : m,
          );
        });
        if (unreadOnly && !nextUnread) {
          const removedCount = items.filter((i) => i.unread).length;
          if (removedCount > 0) setTotal((n) => Math.max(0, n - removedCount));
        }
      }
      showToast(
        t("tg_app.toast_batch_done", {
          count: items.length,
          defaultValue: `已处理 ${items.length} 封邮件`,
        }),
      );
    } catch (err: unknown) {
      hapticError();
      setListError(errorMessage(err));
    }
  };

  const handleDetailAction = async (action: TgMailAction) => {
    if (!detail || !canModify(detail.mailbox_id, action)) return;
    const selection = detailReqRef.current;
    setActionBusy(true);
    try {
      await performTgMailAction(
        detail.mailbox_id,
        detail.uid,
        detail.folder,
        action,
        detail.uid_validity,
      );
      if (selection !== detailReqRef.current) return;
      hapticSuccess();
      if (action === "archive" || action === "spam" || action === "delete") {
        setMessages((prev) =>
          prev.filter(
            (m) =>
              !(
                m.uid === detail.uid &&
                (m.mailbox_id === undefined ||
                  m.mailbox_id === detail.mailbox_id)
              ),
          ),
        );
        setTotal((n) => Math.max(0, n - 1));
        if (detail.unread && activeMailboxId === detail.mailbox_id) {
          adjustFolderUnread(detail.folder, -1);
        }
        detailReqRef.current += 1;
        setSelectedRef(null);
        setDetail(null);
        setSummaryText(null);
        showToast(
          action === "delete"
            ? t("tg_app.toast_deleted", { defaultValue: "已删除" })
            : action === "archive"
              ? t("tg_app.toast_archived", { defaultValue: "已归档" })
              : t("tg_app.toast_spam", { defaultValue: "已移至垃圾邮件" }),
        );
      } else if (action === "unread" || action === "read") {
        const nextUnread = action === "unread";
        const wasUnread = Boolean(detail.unread);
        const delta = nextUnread ? (wasUnread ? 0 : 1) : wasUnread ? -1 : 0;
        if (delta !== 0 && activeMailboxId === detail.mailbox_id) {
          adjustFolderUnread(detail.folder, delta);
        }
        setDetail((prev) => (prev ? { ...prev, unread: nextUnread } : prev));
        setMessages((prev) => {
          if (unreadOnlyRef.current && !nextUnread) {
            return prev.filter(
              (m) =>
                !(
                  m.uid === detail.uid &&
                  (m.mailbox_id === undefined ||
                    m.mailbox_id === detail.mailbox_id)
                ),
            );
          }
          return prev.map((m) =>
            m.uid === detail.uid &&
            (m.mailbox_id === undefined || m.mailbox_id === detail.mailbox_id)
              ? { ...m, unread: nextUnread }
              : m,
          );
        });
        if (unreadOnlyRef.current && !nextUnread && wasUnread) {
          setTotal((n) => Math.max(0, n - 1));
        }
      } else if (action === "star" || action === "unstar") {
        const nextFlagged = action === "star";
        setDetail((prev) => (prev ? { ...prev, flagged: nextFlagged } : prev));
        setMessages((prev) =>
          prev.map((m) =>
            m.uid === detail.uid &&
            (m.mailbox_id === undefined || m.mailbox_id === detail.mailbox_id)
              ? { ...m, flagged: nextFlagged }
              : m,
          ),
        );
      }
    } catch (err: unknown) {
      hapticError();
      showToast(errorMessage(err));
    } finally {
      setActionBusy(false);
    }
  };

  // F-2d3d760efb: gate by the policy of the mailbox actually being viewed or
  // sent from — the binding matching detail/selectedRef (falling back to the
  // tenant policy) — not the active/default binding.
  const policyForMailbox = useCallback(
    (mailboxId?: number): TgContentPolicy | string | undefined => {
      const b =
        mailboxId && mailboxId > 0
          ? bindings.find((x) => x.mailbox_id === mailboxId)
          : undefined;
      return tgEffectiveBindingPolicy(b?.content_policy, contentPolicy);
    },
    [bindings, contentPolicy],
  );
  const viewedPolicy = policyForMailbox(
    detail?.mailbox_id ?? selectedRef?.mailboxId,
  );
  const viewedBinding = bindings.find(
    (b) => b.mailbox_id === (detail?.mailbox_id ?? selectedRef?.mailboxId),
  );
  const canWrite = hasScope(viewedBinding, "mail:write");
  const canReply =
    hasScope(viewedBinding, "mail:send") &&
    tgPolicyAllows(viewedPolicy, "send");
  const canReadBody =
    hasScope(viewedBinding, "mail:read") &&
    tgPolicyAllows(viewedPolicy, "read");
  const canSummarize =
    hasScope(viewedBinding, "mail:read") &&
    tgPolicyAllows(viewedPolicy, "summarize");
  // Compose stays reachable when any bound mailbox allows sending;
  // TgComposeView enforces the policy of the mailbox selected in the composer.
  const canSendMail = bindings.some(
    (b) =>
      hasScope(b, "mail:send") &&
      tgPolicyAllows(
        tgEffectiveBindingPolicy(b.content_policy, contentPolicy),
        "send",
      ),
  );

  const runSummarize = async (
    mailboxId: number,
    uid: number,
    folder: string,
    validity: number,
  ) => {
    const reqId = ++summaryReqRef.current;
    setSummaryText(null);
    setSummaryLoading(true);
    try {
      const maxAttempts = 25;
      const pollDelayMs = 2000;
      // Poll the same language without starting a second billable generation.
      const language = i18n?.language?.startsWith("en") ? "en" : "zh-CN";
      for (let attempt = 0; attempt < maxAttempts; attempt++) {
        const res = await summarizeTgMessage(
          mailboxId,
          uid,
          folder,
          validity,
          language,
          attempt > 0,
        );
        if (summaryReqRef.current !== reqId) return;
        const text =
          (res.summary_text || "").trim() ||
          (typeof res.summary === "string" ? res.summary.trim() : "");
        if (
          (res.status === "reserved" ||
            res.status === "pending" ||
            res.status === "processing") &&
          !text
        ) {
          if (attempt + 1 < maxAttempts) {
            await new Promise((resolve) =>
              window.setTimeout(resolve, pollDelayMs),
            );
            if (summaryReqRef.current !== reqId) return;
            continue;
          }
          hapticError();
          setSummaryText(
            t("error.AI_UNAVAILABLE", {
              defaultValue: "摘要生成耗时较长，请稍后重试",
            }),
          );
          return;
        }
        if (!text || res.status === "uncertain") {
          setSummaryText(t("tg_app.mini_summary_unknown"));
          return;
        }
        setSummaryText(text);
        hapticSuccess();
        return;
      }
    } catch (err: unknown) {
      if (summaryReqRef.current !== reqId) return;
      hapticError();
      setSummaryText(errorMessage(err));
    } finally {
      if (summaryReqRef.current === reqId) {
        setSummaryLoading(false);
      }
    }
  };

  const handleSummarize = async () => {
    if (!detail || !canSummarize) return;
    await runSummarize(
      detail.mailbox_id,
      detail.uid,
      detail.folder,
      detail.uid_validity,
    );
  };

  const handleReplyFromDetail = (mode: "reply" | "reply_all" | "forward") => {
    if (!detail) return;
    const selfEmail = (
      bindings.find((b) => b.mailbox_id === detail.mailbox_id)
        ?.mailbox_address ?? ""
    ).toLowerCase();
    const senderEmail = detail.from?.[0]?.email ?? "";
    const ownMessage =
      senderEmail.toLowerCase() === selfEmail && !detail.reply_to?.[0]?.email;
    const recipients = (detail.to ?? [])
      .map((a) => a.email)
      .filter((address) => address && address.toLowerCase() !== selfEmail);
    const replyTarget =
      detail.reply_to?.[0]?.email ||
      (ownMessage && recipients[0]) ||
      senderEmail;
    const origDate = formatMailDetailDate(detail.date);
    const origText = (detail.text || "").slice(0, 4000);
    const quoteHeader = `--- ${senderEmail}${origDate ? ` (${origDate})` : ""} ---`;
    const quotedText = origText ? `${quoteHeader}\n${origText}` : "";

    let to = replyTarget;
    let cc = "";
    let subject = detail.subject || "";

    if (mode === "forward") {
      to = "";
      if (!/^fwd:/i.test(subject)) subject = `Fwd: ${subject}`;
    } else {
      if (!/^re:/i.test(subject)) subject = `Re: ${subject}`;
      if (mode === "reply_all") {
        const excluded = new Set([
          selfEmail,
          senderEmail.toLowerCase(),
          replyTarget.toLowerCase(),
        ]);
        const others = [
          ...(detail.to ?? []).map((a) => a.email),
          ...(detail.cc ?? []).map((a) => a.email),
        ].filter((addr) => {
          const low = addr.toLowerCase();
          return low && !excluded.has(low);
        });
        cc = Array.from(new Set(others)).join(", ");
      }
    }

    addEditor({
      mailboxId: detail.mailbox_id,
      to,
      cc,
      subject,
      body: "",
      quotedText,
      inReplyTo: mode === "forward" ? "" : detail.message_id || "",
      references: mode === "forward" ? "" : detail.message_id || "",
    });
  };

  const [savingBindingId, setSavingBindingId] = useState<number | null>(null);
  const summaryRead = useRef(0);
  // The mailbox preference may have changed in the workspace while this
  // Mini App was open. Never let a late read overwrite a confirmed PATCH.
  const refreshSummaryModes = async () => {
    if (savingBindingId !== null) return;
    const request = ++summaryRead.current;
    const result = await getTgBindings().catch(() => null);
    if (request !== summaryRead.current) return;
    setBindings((current) => {
      let changed = false;
      const next = current.map((b) => {
        const match = result?.bindings?.find(
          (row) => row.id === b.id && row.mailbox_id === b.mailbox_id,
        );
        const local = result ? match?.summary_mode : b.summary_mode;
        const workspace = match?.workspace_summary_mode ?? "unknown";
        if (local === b.summary_mode && workspace === b.workspace_summary_mode)
          return b;
        changed = true;
        return { ...b, summary_mode: local, workspace_summary_mode: workspace };
      });
      return changed ? next : current;
    });
  };
  const handleUpdateBinding = async (
    mailboxId: number,
    patch: TgBindingPatch,
  ) => {
    // Each PATCH returns the full binding, so avoid overlapping writes.
    if (savingBindingId !== null) return;
    summaryRead.current++;
    setSavingBindingId(mailboxId);
    try {
      const link = bindings.find((b) => b.mailbox_id === mailboxId);
      if (!link?.id) throw new Error("BINDING_NOT_FOUND");
      const res = await updateTgBinding(mailboxId, link.id, patch);
      if (!bindingsRef.current.some((b) => b.id === link.id)) return;
      if (res.binding?.id !== link.id || res.binding.mailbox_id !== mailboxId)
        throw new Error("BINDING_NOT_FOUND");
      if (
        patch.summary_mode &&
        res.binding.summary_mode !== patch.summary_mode
      ) {
        hapticError();
        showToast(t("tg_app.auto_summary_unavailable"));
        return;
      }
      setBindings((prev) =>
        prev.map((b) => {
          if (b.mailbox_id === mailboxId) return res.binding;
          if (patch.is_default) return { ...b, is_default: false };
          return b;
        }),
      );
      hapticSuccess();
      showToast(t("tg_app.toast_saved", { defaultValue: "设置已保存" }));
    } catch (err: unknown) {
      hapticError();
      showToast(errorMessage(err));
    } finally {
      setSavingBindingId(null);
    }
  };

  const handleUnbind = async (mailboxId: number) => {
    try {
      const link = bindings.find((b) => b.mailbox_id === mailboxId);
      if (!link?.id) throw new Error("BINDING_NOT_FOUND");
      await deleteTgBinding(mailboxId, link.id);
      if (!bindingsRef.current.some((b) => b.id === link.id)) return;
      const remaining = bindingsRef.current.filter(
        (b) => b.mailbox_id !== mailboxId,
      );
      setBindings(remaining);
      setEditors((prev) => prev.filter((e) => e.mailboxId !== mailboxId));
      setSubmissions((prev) => prev.filter((e) => e.mailboxId !== mailboxId));
      setReviewQueue((prev) => {
        const next = { ...prev };
        delete next[mailboxId];
        return next;
      });
      hapticSuccess();
      showToast(t("tg_app.toast_unbound", { defaultValue: "已解除绑定" }));
      if (remaining.length === 0) {
        setActiveMailboxId(0);
        setMessages([]);
        if (opsAuthorized) setActiveTab("ops");
      } else if (
        activeMailboxId === mailboxId ||
        activeMailboxId === UNIFIED_MAILBOX_ID
      ) {
        const nextMb = remaining[0].mailbox_id;
        handleSelectMailbox(nextMb);
      }
    } catch (err: unknown) {
      hapticError();
      showToast(errorMessage(err));
    }
  };

  const handleUpdateMailboxPrefs = async (
    mailboxId: number,
    patch: {
      allow_all_remote_images?: boolean;
      add_trusted_sender?: string;
      remove_trusted_sender?: string;
    },
  ) => {
    try {
      const updated = await updateTgMailboxPreferences(mailboxId, patch);
      setMailboxPrefsById((prev) => ({ ...prev, [mailboxId]: updated }));
      hapticSuccess();
      showToast(t("tg_app.toast_saved", { defaultValue: "设置已保存" }));
    } catch (err: unknown) {
      hapticError();
      showToast(errorMessage(err));
    }
  };

  const handleTrustSender = async (email: string) => {
    const selection = detailReqRef.current;
    if (!detail || !email) return;
    try {
      const updated = await updateTgMailboxPreferences(detail.mailbox_id, {
        add_trusted_sender: email,
      });
      setMailboxPrefsById((prev) => ({
        ...prev,
        [detail.mailbox_id]: updated,
      }));
      hapticSuccess();
      showToast(
        t("tg_app.toast_sender_trusted", { defaultValue: "已信任此发件人" }),
      );
      if (selection === detailReqRef.current)
        await openMessage(
          detail.mailbox_id,
          detail.folder,
          detail.uid,
          detail.uid_validity,
          true,
        );
    } catch (err: unknown) {
      hapticError();
      showToast(errorMessage(err));
    }
  };

  const handleMoveMessage = async (targetFolder: string) => {
    if (!detail || !canWrite) return;
    const selection = detailReqRef.current;
    setActionBusy(true);
    try {
      await moveTgMessage(
        detail.mailbox_id,
        detail.uid,
        detail.folder,
        targetFolder,
        detail.uid_validity,
      );
      if (selection !== detailReqRef.current) return;
      hapticSuccess();
      setMessages((prev) =>
        prev.filter(
          (m) =>
            !(
              m.uid === detail.uid &&
              (m.mailbox_id === undefined || m.mailbox_id === detail.mailbox_id)
            ),
        ),
      );
      setTotal((n) => Math.max(0, n - 1));
      if (detail.unread && activeMailboxId === detail.mailbox_id) {
        adjustFolderUnread(detail.folder, -1);
        adjustFolderUnread(targetFolder, 1);
      }
      detailReqRef.current += 1;
      setSelectedRef(null);
      setDetail(null);
      setSummaryText(null);
      showToast(t("tg_app.toast_moved", { defaultValue: "已移动邮件" }));
    } catch (err: unknown) {
      hapticError();
      showToast(errorMessage(err));
    } finally {
      setActionBusy(false);
    }
  };

  const senders = bindings.filter(
    (b) =>
      hasScope(b, "mail:send") &&
      tgPolicyAllows(policyForMailbox(b.mailbox_id), "send"),
  );
  const defaultSender = (
    senders.find((b) => b.mailbox_id === activeBinding?.mailbox_id) ??
    senders[0]
  )?.mailbox_id;
  const openDraft = async () => {
    if (
      !detail ||
      !viewedBinding ||
      !canReply ||
      !hasScope(viewedBinding, "mail:read")
    )
      return;
    const request = detailReqRef.current;
    setActionBusy(true);
    try {
      const current = await getTgDraft(
        detail.mailbox_id,
        detail,
        false,
        viewedBinding.id,
      );
      if (detailReqRef.current !== request) return;
      addEditor(draftSeed(detail.mailbox_id, current));
    } catch {
      if (detailReqRef.current === request) showToast(t("tg_app.mini_use_web"));
    } finally {
      setActionBusy(false);
    }
  };

  // Reveal Undo after leaving a scrolled composer. Late responses must not
  // move another open editor or interrupt a reader who changed tabs.
  useEffect(() => {
    if (!revealReceipt.current) return;
    revealReceipt.current = false;
    if (
      activeTab !== "inbox" ||
      selectedRef ||
      showBindForm ||
      !receiptList.current
    )
      return;
    receiptList.current.scrollTop = 0;
    receiptList.current.scrollIntoView?.({ block: "start" });
  }, [activeTab, selectedRef, showBindForm, submissions]);

  const handleQueueSend = (
    nonce: number,
    pending: PendingTgSend,
    row: QueuedMail,
    recovered: boolean,
  ) => {
    setNow(Date.now());
    setSubmissions((prev) => [
      submission(
        row,
        pending.mailboxId,
        recovered ? undefined : pending.restoreSeed,
      ),
      ...prev.filter((x) => x.row.id !== row.id),
    ]);
    if (!recovered) {
      const view = currentView.current;
      if (
        view.activeTab === "compose" &&
        view.editor === nonce &&
        !view.showBindForm
      )
        revealReceipt.current = true;
      closeEditor(nonce);
      setReviewQueue((prev) => ({ ...prev, [pending.mailboxId]: false }));
    }
  };

  const cancelling = useRef(new Set<number>());
  const handleUndoSend = async (item: MailSubmission) => {
    if (cancelling.current.has(item.row.id)) return;
    cancelling.current.add(item.row.id);
    const initialView = currentView.current;
    try {
      const linkId = bindingsRef.current.find(
        (b) => b.mailbox_id === item.mailboxId,
      )?.id;
      const row = await cancelQueuedMail(item.mailboxId, item.row.key, linkId);
      if (
        row.key !== item.row.key ||
        !row.cancelled ||
        row.status !== "cancelled"
      ) {
        showToast(
          t("tg_app.queue_too_late", {
            defaultValue: "未能撤销，请核对发件状态。",
          }),
        );
        return;
      }
      setSubmissions((prev) => prev.filter((x) => x.row.id !== item.row.id));
      hiddenReceipts.current.set(row.id, "cancelled");
      let restored: Omit<ComposeSeed, "nonce"> | undefined;
      const validity = row.draft_uid_validity ?? row.draft_uidvalidity;
      if (validGeneration(row.draft_uid) && validGeneration(validity)) {
        try {
          restored = draftSeed(
            item.mailboxId,
            await getTgDraft(
              item.mailboxId,
              { uid: row.draft_uid, uid_validity: validity },
              false,
              linkId,
            ),
          );
        } catch {
          showToast(t("tg_app.mini_undo_web"));
          return;
        }
      } else restored = item.restoreSeed;
      const view = currentView.current;
      if (
        restored &&
        bindingsRef.current.some((b) => b.mailbox_id === item.mailboxId)
      ) {
        const focus =
          view.activeTab === "inbox" &&
          !view.selectedRef &&
          !view.showBindForm &&
          initialView.activeTab === view.activeTab &&
          view.editor === initialView.editor;
        addEditor(restored, focus);
        if (!focus) showToast(t("tg_app.queue_cancelled"));
      } else showToast(t("tg_app.queue_cancelled"));
      hapticSelection();
    } catch {
      showToast(
        t("tg_app.queue_too_late", {
          defaultValue: "未能撤销，请核对发件状态。",
        }),
      );
    } finally {
      cancelling.current.delete(item.row.id);
    }
  };

  const failedDelivery = (code?: string) => {
    switch (code) {
      case "MAIL_SENDING_SUSPENDED":
      case "COMPOSE_HOOK_REJECTED":
        return t("tg_app.queue_policy", {
          defaultValue: "发送被策略拒绝，请检查网页版草稿箱",
        });
      case "DRAFT_CHANGED":
        return t("tg_app.queue_draft_changed", {
          defaultValue: "草稿已变更，未发送。请在网页版核对。",
        });
      case "MAILBOX_AUTHORIZATION_DENIED":
      case "MAILBOX_FROM_NOT_AUTHORIZED":
      case "SCHEDULE_CREDENTIAL_UNAVAILABLE":
        return t("tg_app.queue_auth", {
          defaultValue: "授权失效，未发送。请检查邮箱授权。",
        });
      default:
        return t("tg_app.queue_failed", {
          defaultValue: "发送失败，请检查网页版草稿箱",
        });
    }
  };

  // Only an existing warning can be cleared by an editor recheck. A local
  // acknowledged send sets false and must not warn on the next new message.
  const reviewMailbox = editor?.mailboxId ?? defaultSender;
  const reviewLink =
    activeTab === "compose" &&
    !showBindForm &&
    reviewQueue[reviewMailbox] === true
      ? senders.find((b) => b.mailbox_id === reviewMailbox)?.id
      : undefined;
  const queueReads = useRef(new Map<number, number>());
  const readSerial = useRef(0);
  useEffect(() => {
    if (!reviewLink) return;
    let active = true;
    const serial = queueReads.current.get(reviewMailbox);
    void listQueuedMail(reviewMailbox, reviewLink)
      .then(({ items }) => {
        if (
          !active ||
          serial !== queueReads.current.get(reviewMailbox) ||
          !Array.isArray(items) ||
          requiresQueueReview(items)
        )
          return;
        setReviewQueue((prev) =>
          prev[reviewMailbox] === true
            ? { ...prev, [reviewMailbox]: false }
            : prev,
        );
      })
      .catch(() => {
        /* Keep the warning if the queue cannot be verified. */
      });
    return () => {
      active = false;
    };
  }, [editor?.nonce, reviewLink, reviewMailbox]);

  // Only an observed transition can invalidate a visible mailbox page.
  // Keep the current rows and filter inputs until both reads are confirmed.
  const previousQueue = useRef<MailSubmission[]>([]);
  const sentRefresh = useRef(0);
  const followUp = useRef<number | undefined>(undefined);
  useEffect(
    () => () => {
      sentRefresh.current++;
      window.clearTimeout(followUp.current);
    },
    [
      activeTab,
      activeMailboxId,
      folder,
      selectedRef,
      showBindForm,
      appliedQuery,
      unreadOnly,
      starredOnly,
    ],
  );
  useEffect(() => {
    const previous = previousQueue.current;
    previousQueue.current = submissions;
    if (
      previous === submissions ||
      activeTab !== "inbox" ||
      showBindForm ||
      selectedRef ||
      activeMailboxId <= 0 ||
      listLoading ||
      loadingMore ||
      !isSentOrDraftsFolder(folder, folders)
    )
      return;
    const sent = submissions.filter(
      ({ row, mailboxId }) =>
        mailboxId === activeMailboxId &&
        row.status === "sent" &&
        previous.some(
          (old) =>
            old.mailboxId === mailboxId &&
            old.row.id === row.id &&
            old.row.key === row.key &&
            inFlight(old.row),
        ),
    );
    if (!sent.length) return;
    const serial = ++sentRefresh.current;
    const pageRequest = inboxReqRef.current;
    const folderRequest = foldersReqRef.current;
    const detailRequest = detailReqRef.current;
    const refresh = async (snapshot: TgMessageItem[], retry: boolean) => {
      const current = () =>
        serial === sentRefresh.current &&
        pageRequest === inboxReqRef.current &&
        folderRequest === foldersReqRef.current &&
        detailRequest === detailReqRef.current &&
        messagesRef.current === snapshot;
      if (!current()) return;
      // The single-folder API caps a page at 100. Never truncate deeper pages.
      const page =
        snapshot.length > 100
          ? null
          : listTgMessages(activeMailboxId, {
              folder,
              q: appliedQuery,
              unread_only: unreadOnly,
              starred_only: starredOnly,
              limit: Math.max(PAGE_SIZE, snapshot.length),
            });
      try {
        const [meta, res] = await Promise.all([
          listTgFolders(activeMailboxId),
          page,
        ]);
        if (!current()) return;
        if (Array.isArray(meta.folders)) setFolders(meta.folders);
        if (
          !res ||
          !Array.isArray(res.messages) ||
          (res.mailbox_id !== undefined &&
            res.mailbox_id !== activeMailboxId) ||
          (res.folder !== undefined && res.folder !== folder)
        )
          return;
        const next = res.messages.map((m) => ({
          ...m,
          folder: m.folder ?? folder,
          mailbox_id: m.mailbox_id ?? activeMailboxId,
        }));
        if (
          next.some(
            (m) => m.mailbox_id !== activeMailboxId || m.folder !== folder,
          )
        )
          return;
        setMessages(next);
        setTotal(res.total ?? next.length);
        setHasMore(Boolean(res.has_more));
        // SMTP acceptance can precede the Sent APPEND and removal of the
        // submitted draft. Read once more without ever deleting local rows.
        if (
          retry &&
          sent.some(
            ({ row }) =>
              row.sent_copy_state === "pending" ||
              row.sent_copy_state === "unknown" ||
              (row.draft_folder === folder &&
                next.some(
                  (m) =>
                    m.uid === row.draft_uid &&
                    m.uid_validity ===
                      (row.draft_uid_validity ?? row.draft_uidvalidity),
                )),
          )
        ) {
          window.clearTimeout(followUp.current);
          followUp.current = window.setTimeout(
            () => void refresh(next, false),
            2500,
          );
        }
      } catch {
        /* Keep the current list on a failed background read. */
      }
    };
    void refresh(messagesRef.current, true);
  }, [
    submissions,
    activeTab,
    activeMailboxId,
    folder,
    folders,
    selectedRef,
    showBindForm,
    listLoading,
    loadingMore,
    appliedQuery,
    unreadOnly,
    starredOnly,
  ]);

  // Time drives presentation only. Reopening the app reads the durable queue.
  const polling = submissions.some((x) => inFlight(x.row));
  useEffect(() => {
    if (bootState !== "ready") return;
    let active = true;
    const sync = async () => {
      for (const b of bindings) {
        if (
          !hasScope(b, "mail:send") ||
          !tgPolicyAllows(
            tgEffectiveBindingPolicy(b.content_policy, contentPolicy),
            "send",
          )
        )
          continue;
        try {
          const serial = ++readSerial.current;
          const response = await listQueuedMail(b.mailbox_id, b.id);
          if (!active) return;
          if (
            serial < (queueReads.current.get(b.mailbox_id) ?? 0) ||
            !Array.isArray(response.items)
          )
            continue;
          queueReads.current.set(b.mailbox_id, serial);
          const rows = response.items;
          setReviewQueue((prev) =>
            prev[b.mailbox_id] !== undefined
              ? prev
              : {
                  ...prev,
                  [b.mailbox_id]: requiresQueueReview(rows),
                },
          );
          setSubmissions((prev) => {
            const next = prev.filter(
              (x) =>
                x.mailboxId !== b.mailbox_id ||
                !rows.some((r) => r.id === x.row.id),
            );
            for (const row of rows) {
              const previous = prev.find((x) => x.row.id === row.id);
              if (
                hiddenReceipts.current.get(row.id) === "cancelled" ||
                row.status === "cancelled" ||
                hiddenReceipts.current.get(row.id) === row.status ||
                (!previous &&
                  !recentSend(row) &&
                  !(
                    row.status === "sent" && row.sent_copy_state === "failed"
                  ) &&
                  ![
                    "pending",
                    "preparing",
                    "submitting",
                    "uncertain",
                    "held",
                    "failed",
                  ].includes(row.status))
              )
                continue;
              next.push(submission(row, b.mailbox_id, previous?.restoreSeed));
            }
            return next;
          });
        } catch {
          /* Keep the last confirmed status during outages. */
        }
      }
    };
    void sync();
    const tick = polling
      ? window.setInterval(() => setNow(Date.now()), 250)
      : undefined;
    const refresh = polling
      ? window.setInterval(() => void sync(), 2500)
      : undefined;
    window.addEventListener("focus", sync);
    return () => {
      active = false;
      window.clearInterval(tick);
      window.clearInterval(refresh);
      window.removeEventListener("focus", sync);
    };
  }, [bindings, bootState, contentPolicy, polling]);

  // Loading state
  if (bootState === "loading") {
    return (
      <div
        className="flex min-h-screen items-center justify-center bg-[var(--tg-theme-bg-color,hsl(var(--background)))] p-6 text-sm text-[var(--tg-theme-hint-color,hsl(var(--muted-foreground)))]"
        style={{ paddingTop: TG_SAFE_TOP }}
      >
        <div className="flex flex-col items-center gap-3">
          <div
            className="flex h-11 w-11 items-center justify-center rounded-2xl text-white shadow-sm"
            style={{
              background: "var(--tg-theme-button-color, hsl(var(--primary)))",
            }}
          >
            <Mail className="h-5 w-5 animate-pulse" />
          </div>
          <span>
            {t("tg_app.loading", {
              defaultValue: "正在初始化 Telegram Mini App...",
            })}
          </span>
        </div>
      </div>
    );
  }

  // Opened outside Telegram
  if (bootState === "no_sdk") {
    return (
      <div
        className="mx-auto flex min-h-screen max-w-md items-center justify-center p-4"
        style={{ paddingTop: TG_SAFE_TOP }}
      >
        <Card className="w-full rounded-2xl">
          <CardHeader>
            <CardTitle className="flex items-center gap-2 text-base">
              <ShieldAlert className="h-5 w-5 text-amber-500" />
              {t("tg_app.open_in_telegram_title", {
                defaultValue: "请在 Telegram 中打开",
              })}
            </CardTitle>
            <CardDescription>
              {t("tg_app.open_in_telegram_desc", {
                defaultValue:
                  "此页面为 urMail Telegram Mini App，需要从 Telegram Bot 的菜单按钮或邮件卡片内打开以完成安全签名校验。",
              })}
            </CardDescription>
          </CardHeader>
        </Card>
      </div>
    );
  }

  // Boot error
  if (bootState === "error") {
    return (
      <div
        className="mx-auto flex min-h-screen max-w-md items-center justify-center p-4"
        style={{ paddingTop: TG_SAFE_TOP }}
      >
        <Card className="w-full rounded-2xl">
          <CardHeader>
            <CardTitle className="text-base text-destructive">
              {t("tg_app.auth_failed", { defaultValue: "身份验证失败" })}
            </CardTitle>
            <CardDescription>{bootError}</CardDescription>
          </CardHeader>
          <CardContent className="text-xs text-muted-foreground">
            <button
              className="mb-3 block min-h-10 w-full rounded-lg bg-primary text-primary-foreground"
              type="button"
              onClick={() => {
                setBootState("loading");
                setBootError(null);
                setBootAttempt((x) => x + 1);
              }}
            >
              {t("tg_app.mini_retry")}
            </button>
            {t("tg_app.reopen_hint", {
              defaultValue: "请关闭后从 Telegram 聊天窗口重新打开 Mini App。",
            })}
          </CardContent>
        </Card>
      </div>
    );
  }

  // Unbound non-ops user OR explicit "Add Mailbox" flow
  const mustBind = bindings.length === 0 && !opsAuthorized;
  const bindingView =
    mustBind || showBindForm ? (
      <div
        className="min-h-screen bg-[var(--tg-theme-bg-color,hsl(var(--background)))] text-[var(--tg-theme-text-color,hsl(var(--foreground)))]"
        style={{ paddingTop: TG_SAFE_TOP }}
      >
        {opsRevoked && (
          <p
            tabIndex={-1}
            role="alert"
            data-ops-fallback
            className="p-3 text-sm"
          >
            {t("tg_app.ops_access_lost")}
          </p>
        )}
        <TgBindView
          tgUsername={tgUsername}
          hasExistingBindings={bindings.length > 0 || opsAuthorized}
          initialBindToken={initialBindToken}
          onCancel={
            !mustBind
              ? () => {
                  setShowBindForm(false);
                  setInitialBindToken(undefined);
                }
              : undefined
          }
          onBound={handleBound}
        />
      </div>
    ) : null;

  const hasMailboxes = bindings.length > 0;
  const inDetailView =
    activeTab === "inbox" && hasMailboxes && selectedRef !== null;
  const hasNativeBackButton = Boolean(getTelegramWebApp()?.BackButton);
  const navCols =
    hasMailboxes && opsAuthorized
      ? "grid-cols-4"
      : hasMailboxes
        ? "grid-cols-3"
        : "grid-cols-1";

  return (
    <>
      {bindingView}
      <div
        hidden={!!bindingView}
        className="mx-auto flex min-h-screen max-w-xl flex-col bg-[var(--tg-theme-bg-color,hsl(var(--background)))] text-[var(--tg-theme-text-color,hsl(var(--foreground)))]"
        style={{
          paddingTop: TG_SAFE_TOP,
          paddingBottom: inDetailView
            ? undefined
            : `calc(3.75rem + ${TG_SAFE_BOTTOM})`,
        }}
      >
        {/* Top safe-area backdrop in Telegram fullscreen mode */}
        <div
          aria-hidden="true"
          className="pointer-events-none fixed left-0 right-0 top-0 z-40 mx-auto max-w-xl bg-[var(--tg-theme-header-bg-color,hsl(var(--background)))]"
          style={{ height: TG_SAFE_TOP }}
        />

        {submissions.length > 0 && (
          <div
            ref={receiptList}
            style={{ scrollMarginTop: TG_SAFE_TOP }}
            className={`mx-auto flex max-h-[30vh] w-full max-w-xl shrink-0 flex-col gap-1 overflow-y-auto px-3 py-2 ${activeTab === "compose" ? "order-last" : ""}`}
          >
            {submissions.map((item) => {
              const remaining = Math.max(
                0,
                Math.ceil((item.deadline - now) / 1000),
              );
              const status = item.row.status;
              const undo = status === "pending" && remaining > 0;
              const label = undo
                ? t("tg_app.queue_seconds", {
                    seconds: remaining,
                    defaultValue: "将在 {{seconds}} 秒后发送",
                  })
                : status === "sent"
                  ? item.row.sent_copy_state === "failed"
                    ? t("tg_app.queue_copy", {
                        defaultValue: "已发送，副本待修复",
                      })
                    : t("tg_app.sent_success", { defaultValue: "邮件已发送" })
                  : status === "failed"
                    ? failedDelivery(item.row.last_error)
                    : status === "uncertain" || status === "held"
                      ? t("tg_app.queue_uncertain", {
                          defaultValue: "结果待核对，请勿重复发送",
                        })
                      : t("tg_app.queue_processing", {
                          defaultValue: "已入队，等待发送结果",
                        });
              return (
                <div
                  key={item.row.id}
                  className="flex shrink-0 items-center justify-between gap-2 rounded-xl bg-foreground/95 px-3 py-1 text-xs text-background"
                >
                  <span className="truncate">
                    {item.restoreSeed?.subject ||
                      (bindings.find((b) => b.mailbox_id === item.mailboxId)
                        ?.mailbox_address ?? "") +
                        " #" +
                        item.row.id}
                  </span>
                  <span className="max-w-[62%] shrink-0">{label}</span>
                  {undo ? (
                    <button
                      type="button"
                      className="shrink-0 rounded-full bg-primary px-3 py-2 text-primary-foreground"
                      onClick={() => void handleUndoSend(item)}
                    >
                      {t("tg_app.undo_send_btn", { defaultValue: "撤销" })}
                    </button>
                  ) : (
                    <button
                      type="button"
                      aria-label={t("tg_app.queue_hide", {
                        defaultValue: "隐藏状态",
                      })}
                      className="shrink-0 p-2"
                      onClick={() => {
                        hiddenReceipts.current.set(
                          item.row.id,
                          item.row.status,
                        );
                        setSubmissions((prev) =>
                          prev.filter((x) => x.row.id !== item.row.id),
                        );
                      }}
                    >
                      ×
                    </button>
                  )}
                </div>
              );
            })}
          </div>
        )}

        {/* Floating toast */}
        {toast && (
          <div
            style={{
              top: `calc(${submissions.length ? "32vh" : "0.75rem"} + ${TG_SAFE_TOP})`,
            }}
            className="pointer-events-none fixed left-1/2 z-50 -translate-x-1/2 rounded-full bg-foreground/90 px-4 py-1.5 text-xs font-medium text-background shadow-md"
          >
            {toast}
          </div>
        )}

        {/* Main Content */}
        {activeTab === "inbox" &&
          hasMailboxes &&
          (selectedRef !== null ? (
            !canReadBody ? (
              <div
                className="mx-auto max-w-xl p-4 space-y-4"
                data-testid="tg-policy-restricted"
              >
                <button
                  type="button"
                  className="text-sm text-primary underline"
                  onClick={() => {
                    detailReqRef.current += 1;
                    setSelectedRef(null);
                    setDetail(null);
                    setSummaryText(null);
                  }}
                >
                  {t("tg_app.back", { defaultValue: "返回" })}
                </button>
                <Card>
                  <CardHeader>
                    <CardTitle className="text-base">
                      {detail?.subject ||
                        t("tg_app.policy_restricted_title", {
                          defaultValue: "受策略限制的邮件视图",
                        })}
                    </CardTitle>
                    <CardDescription>
                      {t("tg_app.policy_restricted_desc", {
                        defaultValue:
                          "当前管理员内容策略不允许在 Telegram Mini App 中查看邮件全文。",
                      })}
                    </CardDescription>
                  </CardHeader>
                  <CardContent className="space-y-3">
                    {canSummarize && (
                      <div className="space-y-2">
                        <button
                          type="button"
                          disabled={summaryLoading}
                          onClick={() => {
                            void runSummarize(
                              selectedRef.mailboxId,
                              selectedRef.uid,
                              selectedRef.folder,
                              selectedRef.validity,
                            );
                          }}
                          className="rounded-md bg-primary px-3 py-1.5 text-xs font-medium text-primary-foreground"
                        >
                          {summaryLoading
                            ? t("tg_app.summarizing", {
                                defaultValue: "生成摘要中...",
                              })
                            : t("tg_app.ai_summary", {
                                defaultValue: "生成 AI 摘要",
                              })}
                        </button>
                        {summaryText && (
                          <p className="rounded-md border border-border bg-muted/40 p-3 text-sm">
                            {summaryText}
                          </p>
                        )}
                      </div>
                    )}
                  </CardContent>
                </Card>
              </div>
            ) : (
              <TgMessageDetailView
                detail={detail}
                loading={detailLoading}
                dark={dark}
                lightPaperInDark={appPrefs.lightEmailPaperInDark}
                imagesLoaded={imagesLoaded}
                hideBackButton={hasNativeBackButton}
                canArchive={
                  !isArchiveFolder(
                    detail?.folder ?? selectedRef.folder,
                    folders,
                  )
                }
                canSpam={
                  !isSpamFolder(detail?.folder ?? selectedRef.folder, folders)
                }
                isDraft={isDraftsFolder(
                  detail?.folder ?? selectedRef.folder,
                  folders,
                )}
                folders={folders}
                onLoadRemoteImages={() => {
                  if (selectedRef) {
                    void openMessage(
                      selectedRef.mailboxId,
                      selectedRef.folder,
                      selectedRef.uid,
                      selectedRef.validity,
                      true,
                    );
                  }
                }}
                onEditDraft={
                  canReply &&
                  !actionBusy &&
                  !submissions.some(
                    (x) =>
                      x.mailboxId === detail?.mailbox_id &&
                      x.row.draft_uid === detail.uid &&
                      [
                        "pending",
                        "submitting",
                        "preparing",
                        "uncertain",
                        "held",
                      ].includes(x.row.status),
                  )
                    ? () => void openDraft()
                    : undefined
                }
                onRequestWrite={() => {
                  showToast(t("tg_app.mini_authorize_hint"));
                  detailReqRef.current++;
                  setSelectedRef(null);
                  setDetail(null);
                  setShowBindForm(true);
                }}
                canWrite={canWrite}
                canDelete={canWrite && hasScope(viewedBinding, "mail:delete")}
                canReply={canReply}
                canSummarize={canSummarize}
                onTrustSender={canWrite ? handleTrustSender : undefined}
                onMoveToFolder={canWrite ? handleMoveMessage : undefined}
                summaryText={summaryText}
                summaryLoading={summaryLoading}
                actionBusy={actionBusy}
                onBack={() => {
                  detailReqRef.current += 1;
                  setSelectedRef(null);
                  setDetail(null);
                  setSummaryText(null);
                }}
                onSummarize={() => void handleSummarize()}
                onAction={handleDetailAction}
                onReply={handleReplyFromDetail}
                onError={(err) => showToast(errorMessage(err))}
              />
            )
          ) : (
            <TgInboxView
              bindings={bindings}
              activeMailboxId={activeMailboxId}
              onSelectMailbox={handleSelectMailbox}
              folders={folders}
              folder={folder}
              onSelectFolder={(nextFolder) => {
                setFolder(nextFolder);
                setSearchQuery(appliedQuery);
                void loadInbox(
                  activeMailboxId,
                  nextFolder,
                  unreadOnly,
                  starredOnly,
                  appliedQuery,
                );
              }}
              unreadOnly={unreadOnly}
              onToggleUnreadOnly={() => {
                const next = !unreadOnly;
                setUnreadOnly(next);
                void loadInbox(
                  activeMailboxId,
                  folder,
                  next,
                  starredOnly,
                  appliedQuery,
                );
              }}
              starredOnly={starredOnly}
              onToggleStarredOnly={() => {
                const next = !starredOnly;
                setStarredOnly(next);
                void loadInbox(
                  activeMailboxId,
                  folder,
                  unreadOnly,
                  next,
                  appliedQuery,
                );
              }}
              leftSwipeAction={appPrefs.leftSwipeAction}
              searchQuery={searchQuery}
              onSearchQueryChange={setSearchQuery}
              onSearchSubmit={(overrideQuery) =>
                void loadInbox(
                  activeMailboxId,
                  folder,
                  unreadOnly,
                  starredOnly,
                  overrideQuery ?? searchQuery,
                )
              }
              messages={messages}
              total={total}
              hasMore={hasMore}
              loading={listLoading}
              loadingMore={loadingMore}
              error={listError}
              onRefresh={() => {
                if (activeMailboxId > 0) {
                  loadFoldersForMailbox(activeMailboxId);
                }
                void loadInbox(
                  activeMailboxId,
                  folder,
                  unreadOnly,
                  starredOnly,
                  appliedQuery,
                );
              }}
              onLoadMore={() =>
                void loadInbox(
                  activeMailboxId,
                  folder,
                  unreadOnly,
                  starredOnly,
                  appliedQuery,
                  {
                    append: true,
                    offset: messages.length,
                  },
                )
              }
              onOpenMessage={(item) => {
                const mbId = item.mailbox_id ?? activeMailboxId;
                const fld = item.folder ?? folder;
                if (mbId > 0) {
                  void openMessage(
                    mbId,
                    fld,
                    item.uid,
                    item.uid_validity ?? 0,
                    false,
                  );
                }
              }}
              onQuickAction={handleQuickAction}
              onBatchAction={handleBatchAction}
            />
          ))}

        {activeTab === "compose" && editors.length > 1 && (
          <div className="flex gap-2 overflow-auto px-3 pt-2">
            {editors.map((slot, index) => (
              <button
                key={slot.nonce}
                type="button"
                className="max-w-40 shrink-0 truncate rounded-lg border px-2 py-2 text-xs aria-pressed:bg-primary aria-pressed:text-primary-foreground"
                aria-pressed={slot === editor}
                onClick={() => setEditorId(slot.nonce)}
              >
                {slot.subject || t("tg_app.mini_editor", { number: index + 1 })}
              </button>
            ))}
          </div>
        )}
        {editors.map((slot) => {
          const active =
            !bindingView && activeTab === "compose" && editor === slot;
          const id = slot.mailboxId ?? defaultSender;
          return (
            <div key={slot.nonce} hidden={!active}>
              <TgComposeView
                active={active}
                recent={reviewQueue[id] !== false}
                bindings={senders}
                defaultMailboxId={id}
                tenantPolicy={contentPolicy}
                signatureByMailbox={Object.fromEntries(
                  Object.entries(mailboxPrefsById).map(([key, p]) => [
                    key,
                    p.signature_text || "",
                  ]),
                )}
                seed={slot}
                onSwitch={(mailboxId) => {
                  const target = editors.find(
                    (e) =>
                      e.mailboxId === mailboxId &&
                      !sendingEditors.current.has(e.nonce),
                  );
                  if (target) setEditorId(target.nonce);
                  else addEditor({ mailboxId });
                }}
                onClose={() => closeEditor(slot.nonce)}
                onReload={(seed) => {
                  closeEditor(slot.nonce);
                  addEditor(
                    seed,
                    currentView.current.editor === slot.nonce &&
                      currentView.current.activeTab === "compose",
                  );
                }}
                onBusy={(busy) => {
                  if (busy) sendingEditors.current.add(slot.nonce);
                  else sendingEditors.current.delete(slot.nonce);
                }}
                onQueueSend={(pending, row, recovered) =>
                  handleQueueSend(slot.nonce, pending, row, recovered)
                }
              />
            </div>
          );
        })}

        {activeTab === "ops" && opsAuthorized && (
          <TgOpsView
            onAccessLost={revokeOps}
            hasMailboxes={hasMailboxes}
            onBindMailbox={() => setShowBindForm(true)}
          />
        )}

        {activeTab === "settings" && hasMailboxes && (
          <TgSettingsView
            bindings={bindings}
            activeBinding={activeBinding}
            mailboxPrefsById={mailboxPrefsById}
            appPrefs={appPrefs}
            onUpdateAppPrefs={updateAppPrefs}
            onUpdateMailboxPrefs={handleUpdateMailboxPrefs}
            savingBindingId={savingBindingId}
            onUpdateBinding={handleUpdateBinding}
            onUnbind={handleUnbind}
            onAddMailbox={() => setShowBindForm(true)}
          />
        )}

        {/* Bottom Tab Bar (hidden if panel-only ops admin has only 1 tab, or in detail view) */}
        {(hasMailboxes || opsAuthorized) && !inDetailView && (
          <nav
            aria-label="Mini App Navigation"
            style={{
              paddingBottom: TG_SAFE_BOTTOM,
            }}
            className={`fixed bottom-0 left-0 right-0 z-30 mx-auto grid max-w-xl border-t border-border/60 bg-[var(--tg-theme-header-bg-color,hsl(var(--background)))] ${navCols}`}
          >
            {hasMailboxes && (
              <button
                data-ops-fallback
                type="button"
                onClick={() => {
                  hapticSelection();
                  setActiveTab("inbox");
                  setSelectedRef(null);
                  setDetail(null);
                }}
                className={`flex h-14 flex-col items-center justify-center gap-0.5 text-[11px] font-medium transition-colors ${
                  activeTab === "inbox"
                    ? "text-[var(--tg-theme-link-color,hsl(var(--primary)))]"
                    : "text-[var(--tg-theme-hint-color,hsl(var(--muted-foreground)))]"
                }`}
              >
                <Inbox className="h-4.5 w-4.5" />
                <span>{t("tg_app.tab_inbox", { defaultValue: "收件箱" })}</span>
              </button>
            )}
            {hasMailboxes && canSendMail && (
              <button
                type="button"
                onClick={() => {
                  hapticSelection();
                  if (!editor || sendingEditors.current.has(editor.nonce))
                    addEditor({ mailboxId: defaultSender });
                  else setActiveTab("compose");
                }}
                className={`flex h-14 flex-col items-center justify-center gap-0.5 text-[11px] font-medium transition-colors ${
                  activeTab === "compose"
                    ? "text-[var(--tg-theme-link-color,hsl(var(--primary)))]"
                    : "text-[var(--tg-theme-hint-color,hsl(var(--muted-foreground)))]"
                }`}
              >
                <PenSquare className="h-4.5 w-4.5" />
                <span>
                  {t("tg_app.tab_compose", { defaultValue: "写邮件" })}
                </span>
              </button>
            )}
            {opsAuthorized && (
              <button
                type="button"
                onClick={() => {
                  hapticSelection();
                  setActiveTab("ops");
                }}
                className={`flex h-14 flex-col items-center justify-center gap-0.5 text-[11px] font-medium transition-colors ${
                  activeTab === "ops"
                    ? "text-[var(--tg-theme-link-color,hsl(var(--primary)))]"
                    : "text-[var(--tg-theme-hint-color,hsl(var(--muted-foreground)))]"
                }`}
              >
                <Activity className="h-4.5 w-4.5" />
                <span>{t("tg_app.tab_ops", { defaultValue: "运维" })}</span>
              </button>
            )}
            {hasMailboxes && (
              <button
                type="button"
                onClick={() => {
                  hapticSelection();
                  setActiveTab("settings");
                  void refreshSummaryModes();
                }}
                className={`flex h-14 flex-col items-center justify-center gap-0.5 text-[11px] font-medium transition-colors ${
                  activeTab === "settings"
                    ? "text-[var(--tg-theme-link-color,hsl(var(--primary)))]"
                    : "text-[var(--tg-theme-hint-color,hsl(var(--muted-foreground)))]"
                }`}
              >
                <Settings className="h-4.5 w-4.5" />
                <span>
                  {t("tg_app.tab_settings", { defaultValue: "设置" })}
                </span>
              </button>
            )}
          </nav>
        )}
      </div>
    </>
  );
}
