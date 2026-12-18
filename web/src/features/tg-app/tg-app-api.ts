import { ApiRequestError } from "@/lib/api/client";
import { getTelegramWebApp } from "./telegram-sdk";
import { fetchMiniApp } from "./public-app-bridge";

export type TgContentPolicy =
  "notify_only" | "summary" | "full_body" | "allow_send";

export type TgPolicyOp = "action" | "summarize" | "read" | "send";

const TG_POLICY_PERMISSIVENESS: Record<TgContentPolicy, number> = {
  notify_only: 0,
  summary: 1,
  full_body: 2,
  allow_send: 3,
};

function normalizeTgPolicy(
  policy: TgContentPolicy | string | undefined,
): TgContentPolicy | undefined {
  const trimmed = policy?.trim();
  if (!trimmed) return undefined;
  if (trimmed in TG_POLICY_PERMISSIVENESS) {
    return trimmed as TgContentPolicy;
  }
  return "notify_only";
}

/**
 * Mirror backend EffectiveBindingPolicy: resolve a per-binding policy against
 * the tenant/plugin-level policy so the stricter of the two wins
 * (`notify_only < summary < full_body < allow_send`).
 */
export function tgEffectiveBindingPolicy(
  linkPolicy: TgContentPolicy | string | undefined,
  tenantPolicy: TgContentPolicy | string | undefined,
): TgContentPolicy | undefined {
  const tp = normalizeTgPolicy(tenantPolicy);
  const bp = normalizeTgPolicy(linkPolicy);
  if (!bp) return tp;
  if (!tp) return bp;
  return TG_POLICY_PERMISSIVENESS[bp] <= TG_POLICY_PERMISSIVENESS[tp] ? bp : tp;
}

export function tgPolicyAllows(
  policy: TgContentPolicy | string | undefined,
  op: TgPolicyOp,
): boolean {
  if (!policy) return true;
  switch (op) {
    case "action":
      return (
        policy === "notify_only" ||
        policy === "summary" ||
        policy === "full_body" ||
        policy === "allow_send"
      );
    case "summarize":
      return (
        policy === "summary" ||
        policy === "full_body" ||
        policy === "allow_send"
      );
    case "read":
      return policy === "full_body" || policy === "allow_send";
    case "send":
      return policy === "allow_send";
    default:
      return false;
  }
}

export function hasScope(binding: TgMailboxBinding | undefined, scope: string) {
  return binding?.delegated_scopes?.includes(scope) === true;
}

export function validGeneration(value?: number): value is number {
  return (
    Number.isSafeInteger(value) && !!value && value > 0 && value <= 0xffffffff
  );
}

export type TgSummaryMode = "inherit" | "on" | "off";

export interface TgBindingPatch {
  notify_enabled?: boolean;
  is_default?: boolean;
  summary_mode?: TgSummaryMode;
  auto_summary_on_match?: boolean;
  filters?: { senders: string[]; folders: string[] };
}

export interface TgMailboxBinding {
  delegated_scopes?: string[];
  id: number;
  tenant_id: number;
  mailbox_id: number;
  mailbox_address: string;
  telegram_chat_id: number;
  telegram_username?: string;
  locale: string;
  is_default: boolean;
  notify_enabled: boolean;
  auto_summary_on_match?: boolean;
  summary_mode?: TgSummaryMode;
  workspace_summary_mode?: TgSummaryMode | "unknown";
  content_policy?: TgContentPolicy;
  filters?: {
    senders: string[];
    folders: string[];
  };
}

export interface TgAuthResponse {
  token: string;
  expires_at: string;
  bot_username?: string;
  ops_authorized?: boolean;
  content_policy?: TgContentPolicy;
  telegram_user: {
    id: number;
    username?: string;
    first_name?: string;
    last_name?: string;
    language_code?: string;
  };
  bindings: TgMailboxBinding[];
}

export interface TgBindPreviewResponse {
  mode: "credentials" | "token";
  kind: "mailbox" | "panel";
  confirm_token?: string;
  mailbox_id?: number;
  mailbox_address?: string;
  email?: string;
  display_name?: string;
  expires_at: string;
}

export interface TgFolder {
  name: string;
  delimiter?: string;
  flags?: string[];
  unread?: number;
  unseen?: number;
  total?: number;
  messages?: number;
}

export interface TgMessageItem {
  mailbox_id?: number;
  mailbox_address?: string;
  folder?: string;
  uid: number;
  uid_validity?: number;
  subject: string;
  from: string;
  to?: string;
  snippet?: string;
  unread: boolean;
  flagged: boolean;
  has_attachments: boolean;
  date?: string;
}

export interface TgMessageListResponse {
  mailbox_id: number;
  mailbox_address: string;
  folder: string;
  total: number;
  has_more: boolean;
  messages: TgMessageItem[];
}

export interface TgUnifiedMessageListResponse {
  next_cursor?: string;
  failed_mailboxes?: number[];
  total: number;
  has_more: boolean;
  mailboxes_count: number;
  messages: TgMessageItem[];
}

export interface TgAttachmentMeta {
  part_id?: string;
  filename: string;
  content_type?: string;
  size_bytes: number;
}

export interface TgMessageDetail {
  tenant_id: number;
  mailbox_id: number;
  folder: string;
  uid: number;
  uid_validity: number;
  subject: string;
  from: { name?: string; email: string }[];
  to?: { name?: string; email: string }[];
  cc?: { name?: string; email: string }[];
  reply_to?: { name?: string; email: string }[];
  date?: string;
  message_id?: string;
  text: string;
  html?: string;
  has_remote_images?: boolean;
  remote_images_loaded?: boolean;
  unread?: boolean;
  flagged?: boolean;
  attachments?: TgAttachmentMeta[];
}

export interface TgMailboxPreferences {
  allow_all_remote_images: boolean;
  trusted_image_senders: string[];
  signature_text: string;
  quota_used_bytes: number;
  quota_limit_bytes: number;
}

export interface TgSummarizeResponse {
  status?: string;
  operation_id?: string;
  summary_text?: string;
  summary?: unknown;
  model?: string;
}

export interface TgContactItem {
  email: string;
  display_name?: string;
  use_count: number;
}

export interface TgOpsFilesystem {
  path: string;
  total_bytes: number;
  used_bytes: number;
  available_bytes: number;
  used_percent: number;
}

export interface TgOpsHostStatus {
  available: boolean;
  compose_mode?: boolean;
  memory_total_bytes?: number;
  memory_used_bytes?: number;
  memory_used_percent?: number;
  filesystems?: TgOpsFilesystem[];
}

export interface TgOpsConfigStatus {
  available: boolean;
  desired_generation?: string;
  applied_generation?: string;
  applied_at?: string;
  ready?: boolean;
  degraded?: boolean;
  converged?: boolean;
  step?: string;
  error?: string;
}

export interface TgOpsReadiness {
  evaluated?: boolean;
  process_up?: boolean;
  mail_ready?: boolean;
  config_converged?: boolean;
  generated_at?: string;
  firing_alerts?: string[];
}

export interface TgOpsAlertItem {
  alert_key: string;
  kind: string;
  state: string;
  first_seen_at: string;
  last_seen_at: string;
  resolved_at?: string;
}

export interface TgOpsDomainItem {
  fqdn: string;
  status: string;
  mode: string;
  mailbox_count: number;
  bytes_used: number;
}

export interface TgOpsBackupRun {
  state: string;
  offsite_state?: string;
  scope?: string;
  started_at: string;
  finished_at?: string;
  bytes: number;
  duration_ms: number;
  error?: string;
}

export interface TgOpsCertItem {
  primary_domain: string;
  usage: string;
  source?: string;
  status: string;
  not_after?: string;
  last_error?: string;
}

export interface TgOpsPluginItem {
  id: string;
  version: string;
  enabled: boolean;
  approved: boolean;
}

export interface TgOpsDeliveryError {
  status: string;
  recipient_domain: string;
  dsn?: string;
  occurred_at: string;
}

export interface TgOpsStatus {
  sources?: Record<string, boolean>;
  observed_at?: string;
  queue_depth?: number;
  deferred_count?: number;
  queue?: {
    available: boolean;
    total?: number;
    active?: number;
    deferred?: number;
    hold?: number;
    truncated?: boolean;
    oldest_age_seconds?: number;
  };
  last_backup_status?: string;
  last_backup_at?: string;
  last_backup_bytes?: number;
  last_backup_duration_ms?: number;
  last_backup_error?: string;
  recent_backups?: TgOpsBackupRun[];
  service_health?: Record<string, string>;
  domains?: number;
  domain_list?: TgOpsDomainItem[];
  mailboxes?: number;
  mailboxes_total?: number;
  aliases?: number;
  admins?: number;
  own_bindings?: number;
  tg_bindings?: number;
  mailbox_storage_bytes?: number;
  mailbox_quota_bytes?: number;
  mailbox_limited_bytes?: number;
  mailbox_unlimited?: number;
  mailbox_zero_quota?: number;
  mailbox_usage_unknown?: number;
  mailbox_over_quota?: number;
  delivery_24h?: {
    unassigned?: number;
    deferred_attempts?: number;
    sent: number;
    deferred: number;
    bounced: number;
  };
  recent_delivery_errors?: TgOpsDeliveryError[];
  tls_certs?: {
    total: number;
    expiring_soon: number;
    error_count: number;
    next_expiry_at?: string;
    items?: TgOpsCertItem[];
  };
  host?: TgOpsHostStatus;
  config_status?: TgOpsConfigStatus;
  readiness?: TgOpsReadiness;
  alerts?: {
    firing_count: number;
    resolved_count?: number;
    items: TgOpsAlertItem[];
  };
  plugins?: {
    total: number;
    enabled: number;
    items: TgOpsPluginItem[];
  };
  safe_mode?: boolean;
  outbox_pending?: number;
  outbox_failed?: number;
  outbox_failed_created_24h?: number;
  checked_at?: string;
}

export interface TgSendAttachment {
  filename: string;
  content_type: string;
  content_base64: string;
}

export type TgMailAction =
  "read" | "unread" | "star" | "unstar" | "archive" | "spam" | "delete";

/**
 * Public URL prefix of the Mini App API. urMail serves every plugin route under
 * "/_plugin/<plugin_id>" + the manifest route path ("/app/api").
 */
export const TG_API_BASE = "/_plugin/telegram-bot/app/api";

/** Query parameter carrying the plugin-signed session token. */
export const TG_TOKEN_PARAM = "access_token";

let tgToken = "";
let reauthPromise: Promise<boolean> | null = null;

export function setTgToken(tok: string): void {
  tgToken = tok;
}

export function getTgToken(): string {
  return tgToken;
}

async function trySilentReauth(): Promise<boolean> {
  if (reauthPromise) return reauthPromise;
  const initData = getTelegramWebApp()?.initData?.trim() ?? "";
  if (!initData) return false;
  reauthPromise = (async () => {
    try {
      const auth = await authenticateMiniApp(initData);
      if (auth?.token) {
        tgToken = auth.token;
        window.dispatchEvent(
          new CustomEvent("tg-ops-authorization", {
            detail: auth.ops_authorized === true,
          }),
        );
        return true;
      }
      return false;
    } catch {
      return false;
    } finally {
      reauthPromise = null;
    }
  })();
  return reauthPromise;
}

async function tgFetch<T>(
  path: string,
  options: {
    method?: string;
    body?: unknown;
    auth?: boolean;
    _retried?: boolean;
  } = {},
): Promise<T> {
  const method = options.method ?? "GET";
  const headers: Record<string, string> = {
    Accept: "application/json",
  };
  if (options.body !== undefined) {
    headers["Content-Type"] = "application/json";
  }
  // urMail strips Authorization/Cookie from plugin requests, so the (short
  // lived, HMAC-signed) session token travels in the query string. No core
  // cookie, CSRF token or storage key is read or sent.
  let url = path;
  if (options.auth !== false && tgToken) {
    url += `${path.includes("?") ? "&" : "?"}${TG_TOKEN_PARAM}=${encodeURIComponent(tgToken)}`;
  }
  const res = await fetchMiniApp(url, {
    method,
    headers,
    credentials: "omit",
    body: options.body !== undefined ? JSON.stringify(options.body) : undefined,
    cache: "no-store",
  });
  if (res.status === 401 && options.auth !== false && !options._retried) {
    const refreshed = await trySilentReauth();
    if (refreshed) {
      return tgFetch<T>(path, { ...options, _retried: true });
    }
  }
  if (!res.ok) {
    let code = `HTTP_${res.status}`;
    let message = code;
    try {
      const payload = (await res.json()) as {
        error?: string | { code?: string; message?: string };
        code?: string;
        message?: string;
      };
      if (typeof payload?.error === "string" && payload.error.trim() !== "") {
        code = payload.error.trim();
        message = payload.message?.trim() || code;
      } else if (payload?.error && typeof payload.error === "object") {
        if (payload.error.code) code = payload.error.code;
        if (payload.error.message) message = payload.error.message;
      } else if (
        typeof payload?.code === "string" &&
        payload.code.trim() !== ""
      ) {
        code = payload.code.trim();
        message = payload.message?.trim() || code;
      }
    } catch {
      // ignore json parse error
    }
    throw new ApiRequestError(res.status, { error: { code, message } });
  }
  return (await res.json()) as T;
}

export function authenticateMiniApp(initData: string): Promise<TgAuthResponse> {
  return tgFetch<TgAuthResponse>(`${TG_API_BASE}/auth`, {
    method: "POST",
    body: { init_data: initData },
    auth: false,
  });
}

export function getTgOpsStatus(): Promise<TgOpsStatus> {
  return tgFetch<TgOpsStatus>(`${TG_API_BASE}/ops/status`);
}

export function previewMailboxBind(payload: {
  bind_token: string;
}): Promise<TgBindPreviewResponse> {
  return tgFetch<TgBindPreviewResponse>(`${TG_API_BASE}/bind/preview`, {
    method: "POST",
    body: payload,
  });
}

export function confirmMailboxBind(payload: {
  bind_token: string;
}): Promise<{ kind: string; binding?: TgMailboxBinding }> {
  return tgFetch(`${TG_API_BASE}/bind/confirm`, {
    method: "POST",
    body: payload,
  });
}

export function getTgBindings() {
  return tgFetch<{ bindings: TgMailboxBinding[] }>(`${TG_API_BASE}/me`);
}

export function updateTgBinding(
  mailboxId: number,
  linkId: number,
  patch: TgBindingPatch,
): Promise<{ binding: TgMailboxBinding }> {
  return tgFetch(`${TG_API_BASE}/bindings/${mailboxId}?link_id=${linkId}`, {
    method: "PATCH",
    body: patch,
  });
}

export function deleteTgBinding(
  mailboxId: number,
  linkId: number,
): Promise<{ status: string }> {
  return tgFetch(`${TG_API_BASE}/bindings/${mailboxId}?link_id=${linkId}`, {
    method: "DELETE",
  });
}

export function listTgFolders(
  mailboxId: number,
): Promise<{ folders: TgFolder[] }> {
  return tgFetch(`${TG_API_BASE}/mailboxes/${mailboxId}/folders`);
}

export function listTgMessages(
  mailboxId: number,
  params: {
    folder?: string;
    unread_only?: boolean;
    starred_only?: boolean;
    q?: string;
    limit?: number;
    offset?: number;
  } = {},
): Promise<TgMessageListResponse> {
  const sp = new URLSearchParams();
  if (params.folder) sp.set("folder", params.folder);
  if (params.unread_only) sp.set("unread_only", "true");
  if (params.starred_only) sp.set("starred_only", "true");
  if (params.q) sp.set("q", params.q);
  if (params.limit) sp.set("limit", String(params.limit));
  if (params.offset) sp.set("offset", String(params.offset));
  return tgFetch(
    `${TG_API_BASE}/mailboxes/${mailboxId}/messages?${sp.toString()}`,
  );
}

export function listTgUnifiedMessages(
  params: {
    unread_only?: boolean;
    starred_only?: boolean;
    q?: string;
    limit?: number;
    cursor?: string;
  } = {},
): Promise<TgUnifiedMessageListResponse> {
  const sp = new URLSearchParams();
  if (params.unread_only) sp.set("unread_only", "true");
  if (params.starred_only) sp.set("starred_only", "true");
  if (params.q) sp.set("q", params.q);
  if (params.cursor) sp.set("cursor", params.cursor);
  if (params.limit) sp.set("limit", String(params.limit));
  return tgFetch(`${TG_API_BASE}/messages/unified?${sp.toString()}`);
}

export function readTgMessage(
  mailboxId: number,
  uid: number,
  folder: string,
  validity: number,
  opts: {
    loadImages?: boolean;
    theme?: "light" | "dark";
  } = {},
): Promise<TgMessageDetail> {
  const sp = new URLSearchParams();
  sp.set("folder", folder);
  if (opts.loadImages === true) sp.set("load_images", "1");
  else if (opts.loadImages === false) sp.set("load_images", "0");
  sp.set("mark_seen", "0");
  sp.set("uid_validity", String(validity));
  if (opts.theme) sp.set("theme", opts.theme);
  return tgFetch(
    `${TG_API_BASE}/mailboxes/${mailboxId}/messages/${uid}?${sp.toString()}`,
  );
}

export function getTgMailboxPreferences(
  mailboxId: number,
): Promise<TgMailboxPreferences> {
  return tgFetch(`${TG_API_BASE}/mailboxes/${mailboxId}/preferences`);
}

export function updateTgMailboxPreferences(
  mailboxId: number,
  patch: {
    allow_all_remote_images?: boolean;
    add_trusted_sender?: string;
    remove_trusted_sender?: string;
  },
): Promise<TgMailboxPreferences> {
  return tgFetch(`${TG_API_BASE}/mailboxes/${mailboxId}/preferences`, {
    method: "PATCH",
    body: patch,
  });
}

export function moveTgMessage(
  mailboxId: number,
  uid: number,
  folder: string,
  targetFolder: string,
  validity: number,
): Promise<{ status: string }> {
  return tgFetch(`${TG_API_BASE}/mailboxes/${mailboxId}/messages/${uid}/move`, {
    method: "POST",
    body: { folder, target_folder: targetFolder, uid_validity: validity },
  });
}

export function summarizeTgMessage(
  mailboxId: number,
  uid: number,
  folder: string,
  validity: number,
  language: string,
  readOnly = false,
): Promise<TgSummarizeResponse> {
  return tgFetch(
    `${TG_API_BASE}/mailboxes/${mailboxId}/messages/${uid}/summarize?folder=${encodeURIComponent(folder)}&uid_validity=${validity}`,
    {
      method: "POST",
      body: {
        language,
        uid_validity: validity,
        read_only: readOnly || undefined,
      },
    },
  );
}

export function performTgMailAction(
  mailboxId: number,
  uid: number,
  folder: string,
  action: TgMailAction,
  validity: number,
): Promise<{ status: string }> {
  return tgFetch(
    `${TG_API_BASE}/mailboxes/${mailboxId}/messages/${uid}/action`,
    {
      method: "POST",
      body: { folder, action, uid_validity: validity },
    },
  );
}

export function batchTgMailAction(
  mailboxId: number,
  folder: string,
  uids: number[],
  action: TgMailAction,
  validity: number,
): Promise<{ status: string; count: number }> {
  return tgFetch(
    `${TG_API_BASE}/mailboxes/${mailboxId}/messages/batch-action`,
    {
      method: "POST",
      body: { folder, uids, action, uid_validity: validity },
    },
  );
}

export function createTgAttachmentLink(
  mailboxId: number,
  uid: number,
  folder: string,
  partId: string,
  validity: number,
): Promise<{ url: string; expires_at: string }> {
  return tgFetch(
    `${TG_API_BASE}/mailboxes/${mailboxId}/messages/${uid}/attachments/${encodeURIComponent(partId)}/link?folder=${encodeURIComponent(folder)}&uid_validity=${validity}`,
    { method: "POST", body: { uid_validity: validity } },
  );
}

export function listTgContacts(
  mailboxId: number,
  q = "",
  limit = 12,
): Promise<{ contacts: TgContactItem[] }> {
  const sp = new URLSearchParams();
  if (q.trim()) sp.set("q", q.trim());
  sp.set("limit", String(limit));
  return tgFetch(
    `${TG_API_BASE}/mailboxes/${mailboxId}/contacts?${sp.toString()}`,
  );
}

export interface QueuedMail {
  sent_at?: string;
  draft_folder?: string;
  draft_uid?: number;
  draft_uidvalidity?: number;
  draft_uid_validity?: number;
  draft_version?: string;
  key: string;
  id: number;
  status: string;
  cancelled: boolean;
  send_at: string;
  server_time: string;
  sent_copy_state?: string;
  last_error?: string;
}

function checkQueueSize(body: unknown) {
  // Leave room for the host envelope and Go's escaping of HTML characters.
  const encoded = JSON.stringify(body).replace(/[<>&\u2028\u2029]/g, "______");
  if (new TextEncoder().encode(encoded).length > (8 << 20) - 1024)
    throw new RangeError("MAILBOX_MESSAGE_TOO_LARGE");
}
function bindingQuery(id?: number) {
  return id ? "?link_id=" + id : "";
}

function queueRequest<T>(mailboxId: number, body: unknown, linkId?: number) {
  checkQueueSize(body);
  return tgFetch<T>(
    TG_API_BASE +
      "/mailboxes/" +
      mailboxId +
      "/send-queue" +
      bindingQuery(linkId),
    {
      method: "POST",
      body,
    },
  );
}

export function listQueuedMail(mailboxId: number, linkId?: number) {
  return queueRequest<{ items: QueuedMail[] }>(
    mailboxId,
    { action: "list" },
    linkId,
  );
}

export function cancelQueuedMail(
  mailboxId: number,
  key: string,
  linkId?: number,
) {
  return queueRequest<QueuedMail>(mailboxId, { action: "cancel", key }, linkId);
}

// In sandboxed frames storage can be unavailable. Keep the same key for
// retries within this editor, and recover confirmed submissions via list.
const outstanding = new Map<string, string>();
export function queueFailureKey(error: unknown) {
  if (!(error instanceof ApiRequestError)) return undefined;
  switch (error.code) {
    case "QUEUE_REJECTED":
      return "tg_app.queue_rejected";
    case "QUEUE_DEFERRED":
      return "tg_app.queue_deferred";
    case "QUEUE_CHECK_UNAVAILABLE":
      return "tg_app.queue_check_unavailable";
    default:
      return undefined;
  }
}
export class ChangedSubmissionError extends Error {
  readonly key: string;
  constructor(key: string) {
    super("IDEMPOTENCY_CONFLICT");
    this.key = key;
  }
}
const submittingMailboxes = new Set<number>();
export async function enqueueTgMail(
  mailboxId: number,
  payload: TgOutgoing,
  confirmedReplacement?: string,
  prepare?: () => Promise<DraftRef | undefined>,
  linkId?: number,
) {
  if (submittingMailboxes.has(mailboxId))
    throw new Error("SUBMISSION_IN_PROGRESS");
  submittingMailboxes.add(mailboxId);
  try {
    return await submitTgMail(
      mailboxId,
      payload,
      confirmedReplacement,
      prepare,
      linkId,
    );
  } finally {
    submittingMailboxes.delete(mailboxId);
  }
}

async function submitTgMail(
  mailboxId: number,
  payload: TgOutgoing & {
    draft_uid?: number;
    draft_uid_validity?: number;
    draft_version?: string;
  },
  confirmedReplacement?: string,
  prepare?: () => Promise<DraftRef | undefined>,
  linkId?: number,
) {
  const storageKey = "tg_queue_v1_" + mailboxId + (linkId ? "_" + linkId : "");
  let key = outstanding.get(storageKey);
  try {
    key ||= localStorage.getItem(storageKey) || undefined;
  } catch {
    /* sandbox */
  }
  const forget = () => {
    outstanding.delete(storageKey);
    try {
      if (localStorage.getItem(storageKey) === key)
        localStorage.removeItem(storageKey);
    } catch {
      /* sandbox */
    }
  };
  const validate = (row: QueuedMail) => {
    if (
      row?.key !== key ||
      !row.id ||
      !row.status ||
      !Number.isFinite(Date.parse(row.send_at)) ||
      !Number.isFinite(Date.parse(row.server_time))
    )
      throw new Error("QUEUE_UNCONFIRMED");
    forget();
    return row;
  };
  if (key) {
    try {
      const existing = validate(
        await queueRequest<QueuedMail>(
          mailboxId,
          { action: "query", key },
          linkId,
        ),
      );
      // A recovered receipt belongs to the previous submission. Never drop
      // edits made while its status was unknown.
      return { row: existing, recovered: true };
    } catch (e) {
      if (!(e instanceof ApiRequestError) || e.status !== 404) throw e;
      // Only rotate after the user explicitly chose a new message and
      // a final lookup did not find the old submission.
      if (key === confirmedReplacement) key = undefined;
    }
  }
  const draft = await prepare?.();
  const { attachments, ...mail } = payload;
  if (draft) {
    mail.draft_uid = draft.uid;
    mail.draft_uid_validity = draft.uid_validity;
    mail.draft_version = draft.draft_version;
  }

  key ||= crypto.randomUUID();
  // Reject an oversized final envelope before sending any attachment data.
  checkQueueSize({
    action: "submit",
    key,
    ...mail,
    parts: (attachments ?? []).map((a) =>
      Array<string>(Math.ceil(a.content_base64.length / chunkSize)).fill(
        "0".repeat(64),
      ),
    ),
  });
  outstanding.set(storageKey, key);
  try {
    localStorage.setItem(storageKey, key);
  } catch {
    /* sandbox */
  }
  try {
    const parts = await stageAttachments(mailboxId, key, attachments, linkId);
    return {
      row: validate(
        await queueRequest<QueuedMail>(
          mailboxId,
          {
            action: "submit",
            key,
            ...mail,
            parts,
          },
          linkId,
        ),
      ),
      recovered: false,
    };
  } catch (err) {
    if (
      err instanceof ApiRequestError &&
      err.status === 409 &&
      err.code === "IDEMPOTENCY_CONFLICT"
    ) {
      throw new ChangedSubmissionError(key);
    }
    if (
      err instanceof ApiRequestError &&
      // A preflight check runs after saving a draft. Reuse its key so an
      // explicit retry cannot append another copy of the same message.
      !queueFailureKey(err) &&
      ([400, 403, 413, 422].includes(err.status) ||
        err.code === "DRAFT_CHANGED")
    )
      forget();
    throw err;
  }
}

const chunkSize = 512 * 1024;
async function stageAttachments(
  mailboxId: number,
  key: string,
  attachments?: TgSendAttachment[],
  linkId?: number,
) {
  const parts: string[][] = [];
  for (const a of attachments ?? []) {
    const refs: string[] = [];
    // Split on a base64 quartet boundary. Keep each bridge hop small
    // enough for the plugin's 64 MiB WASM heap including JSON copies.
    const size = chunkSize;
    for (let i = 0; i < a.content_base64.length; i += size) {
      const part = {
        ...a,
        content_base64: a.content_base64.slice(i, i + size),
      };
      const result = await queueRequest<{ part_id: string }>(
        mailboxId,
        {
          action: "stage",
          key,
          part,
        },
        linkId,
      );
      if (!result.part_id) throw new Error("UPLOAD_FAILED");
      refs.push(result.part_id);
    }
    parts.push(refs);
  }

  return parts;
}

export interface TgOutgoing {
  to: string[];
  cc?: string[];
  bcc?: string[];
  subject: string;
  body: string;
  in_reply_to?: string;
  references?: string;
  attachments?: TgSendAttachment[];
}

export interface DraftRef {
  uid: number;
  uid_validity: number;
  draft_version: string;
  folder?: string;
}

function checkedDraft<T extends DraftRef>(draft: T): T {
  if (
    !validGeneration(draft?.uid) ||
    !validGeneration(draft?.uid_validity) ||
    !draft.draft_version
  )
    throw new Error("DRAFT_INCOMPLETE");
  return draft;
}

export async function getTgDraft(
  mailboxId: number,
  ref: Pick<DraftRef, "uid" | "uid_validity">,
  latest = false,
  linkId?: number,
) {
  const result = checkedDraft(
    await tgFetch<DraftRef & TgOutgoing>(
      TG_API_BASE +
        "/mailboxes/" +
        mailboxId +
        "/drafts/" +
        ref.uid +
        "?uid_validity=" +
        ref.uid_validity +
        (latest ? "&latest=1" : "") +
        (linkId ? "&link_id=" + linkId : ""),
    ),
  );
  if (
    (!latest && result.uid !== ref.uid) ||
    result.uid_validity !== ref.uid_validity ||
    typeof result.body !== "string" ||
    !Array.isArray(result.to) ||
    !Array.isArray(result.cc) ||
    !Array.isArray(result.bcc) ||
    !Array.isArray(result.attachments) ||
    result.attachments.some((a) => !a.content_base64 || !a.filename)
  )
    throw new Error("DRAFT_INCOMPLETE");
  return result;
}

export async function saveTgDraft(
  mailboxId: number,
  key: string,
  payload: TgOutgoing,
  draft?: DraftRef,
  linkId?: number,
) {
  const { attachments, ...mail } = payload;
  const body = {
    key,
    ...mail,
    uid_validity: draft?.uid_validity,
    draft_version: draft?.draft_version,
  };
  checkQueueSize(body);
  const parts = await stageAttachments(mailboxId, key, attachments, linkId);
  checkQueueSize({ ...body, parts });
  return checkedDraft(
    await tgFetch<DraftRef>(
      TG_API_BASE +
        "/mailboxes/" +
        mailboxId +
        "/drafts" +
        (draft ? "/" + draft.uid : "") +
        bindingQuery(linkId),
      { method: "POST", body: { ...body, parts } },
    ),
  );
}

export function appPreferences(
  patch?: Partial<import("./tg-app-prefs").TgAppPrefs>,
) {
  return tgFetch<Partial<import("./tg-app-prefs").TgAppPrefs>>(
    TG_API_BASE + "/preferences/app",
    patch ? { method: "PATCH", body: patch } : {},
  );
}
