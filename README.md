# urMail Telegram Bot Plugin

Version 4.6.3 · Clarify missing Manage Mail (mail:write) prompts and guide users directly to Workspace Settings → Connected Apps → Telegram Bot → Manage Permissions. Existing bindings are preserved. No manual upgrade steps are required.

Official Telegram Bot plugin (`telegram-bot`) for [urMail](https://github.com/urApps-app/urmail), packaged as a signed `.urplug` WASM + Mini App bundle.

Version 4.6.3 requires urMail `>=2.14.1 <3.0.0` (tested up to 2.15.0), Host ABI 3, and UI contract 2.

## Features

- Real-time new email notifications and on-demand AI summaries
- Quick actions, reply/compose, and Telegram Mini App (`/_plugin/telegram-bot/app`)
- Push 2FA login approval challenges (`approval.channel@1`)
- Platform ops status (`/ops`) and admin alerts

## Development

### Prerequisites

- Go 1.24+
- Node.js 20+ and npm
- `urmailctl` (defaults to `../../urmail/bin/urmailctl`)
- Ed25519 signing key (defaults to `~/.urmail/official-signing.key`)

### Commands

```bash
make test       # Check manifest/package.json version parity, run Go unit and WASM build/manifest/i18n tests
make check-version  # manifest.json and web/package.json must carry the same version
make build-web  # Build the Telegram Mini App frontend (web/dist)
make build      # Build web frontend and plugin.wasm (GOOS=wasip1 GOARCH=wasm)
make pack       # Stage assets and pack signed dist/telegram-bot.urplug
make clean      # Remove build artifacts
```

## Public routes (since 3.1.0)

urMail serves every plugin route under a per-plugin namespace: the external URL is
`/_plugin/<plugin_id>` plus the manifest `routes[].path`, and the plugin receives the
**relative** path (`HTTPRequest.Path`) together with `BasePath` (`/_plugin/telegram-bot`).

| Manifest route | External URL | Purpose |
| --- | --- | --- |
| `/webhook` (http) | `https://<domain>/_plugin/telegram-bot/webhook/<secret>` | Telegram webhook |
| `/app` (sandbox) | `https://<domain>/_plugin/telegram-bot/app` | Core page hosting the isolated Mini App |
| `/app/api` (http) | `https://<domain>/_plugin/telegram-bot/app/api/...` | Mini App API |

The core preserves the launch fragment when it opens the Mini App in an opaque-origin iframe.
The frame uses its own controls and an application-scoped API bridge.

### Authentication model

The host forwards only a fixed header allowlist to public routes (`Content-Type`,
`Content-Length`, `Accept`, `Accept-Language`, `User-Agent`, `X-Request-Id`,
`If-None-Match`, `If-Modified-Since`, `Range`, `Origin`, `Referer`). `Cookie`,
`Authorization`, `X-Forwarded-*` and `X-Urmail-*` never reach the plugin, so:

- **Webhook**: the secret is a path segment (`/webhook/<secret>`, derived from the bot
  token); the `X-Telegram-Bot-Api-Secret-Token` header is still honoured if present.
- **Mini App**: identity is Telegram `initData` (HMAC with the bot token, 5 minute
  freshness) exchanged at `POST /app/api/auth` for a 15-minute plugin-signed session
  token, sent as the `access_token` query parameter on later calls. No cookie, core
  token, CSRF value or `X-Urmail-*` header is trusted or read.
- **Mailbox settings panel** (`/status`, `/preferences`, `/links/...`, ...): not public
  routes. They are reached only through urMail's authenticated mailbox bridge, which
  sets `X-Urmail-Mailbox-ID` itself; without it the plugin answers 401.

## Upgrading from 3.0.x to 3.1.0

The Mini App and webhook URLs changed (route namespace migration). After the update:

1. In **@BotFather** → your bot → *Bot Settings* → *Menu Button* / *Configure Mini App*,
   set the Mini App URL to `https://<domain>/_plugin/telegram-bot/app`
   (it used to be `https://<domain>/tg-app`).
2. In urMail Console → Plugins → Telegram Bot, click **Test Connection** to re-register
   the webhook. It is registered as
   `https://<domain>/_plugin/telegram-bot/webhook/<secret>` (the old
   `.../hooks/telegram/webhook` URL stops working). Stored legacy `webhook_url` /
   `mini_app_url` values are rewritten automatically; leave `webhook_url` empty to use
   the site URL.
3. Update any reverse proxy / allow-list rules that referenced `/tg-app` or
   `/hooks/telegram/webhook`.

## Changelog

### 4.6.1

- Identify expired sessions during compose. Copy unsaved edits before reopening the Mini App. Check recent submissions and mailbox drafts before attempting another send.
- Show automatic summary preferences separately for Workspace and the Mini App. Either explicit off wins. Unset inherits the other side and two unset preferences stay off. Preserve existing saved false values as off. This does not change manual summary requests.
- Keep recipient, subject and body fields stationary while the Mini App saves drafts or requests address corrections.
- Keep queue receipts clear of the editor title and controls. Reveal Undo after sending from a scrolled editor.
- Exercise delayed draft and queue responses in the recovery test.

### 4.6.0

- Submit chat confirmations and Mini App messages through the same queue with a five-second undo window. Save drafts to the bound mailbox, check versions before replacing them, and keep local edits on conflict.
- Check delegated scopes and folder generations for message actions. Opening a message never changes its flags through a read grant. Summaries follow the interface language and share the existing consent and spending controls.
- Separate Mini App operators (`ops_user_ids`, positive personal IDs) from chat summaries (`ops_chat_ids`, negative group IDs). Legacy positive IDs only apply until an explicit user list is saved. Set an empty user list to revoke all individual access.
- Report collection failures, observation dates, delivery outcomes by recipient, limited mailbox usage and certificate expiry separately.

### 4.5.1

- Show separate messages for confirmed preflight rejection, deferral and unavailability when the core reports the request did not enter the queue. Preserve the draft and the submission key so the next explicit attempt first checks the earlier receipt. Unknown results still require verification. Free-form policy text is never forwarded to the Mini App.
- Support urMail 2.13.0 while retaining the existing server-managed undo window and delegated mailbox binding checks.

### 4.5.0

- Queue a recoverable draft in core before displaying the server's undo window. Closing the Mini App after confirmation leaves delivery scheduled. Failed or uncertain deliveries require checking the draft or queue before resending. Reopening the Mini App shows recent failed deliveries. Open the complete server draft in Webmail after checking scheduled mail. Message previews omit Bcc and thread headers. In the sandbox, copy the displayed Webmail URL into a browser. If a changed message conflicts with an earlier submission, check delivery before explicitly confirming a new message.
- Stage encrypted attachment chunks per binding and submission. The limits are 5 MiB per file, 10 MiB in total and 10 files. Unused uploads expire after 30 minutes.
- Resume the unified inbox from per-mailbox cursors, display partial failures and discard cancelled touch gestures without applying actions.

### 4.3.0

- **安全修复**：修复审计 Critical（邮件操作信任调用方 MailboxID）与多项 High/Medium：登录挑战复核响应者绑定、撤销/过期链接全面排除、绑定策略取严、ops 路由鉴权前置、附件/snippet/Compose 策略门、folder code 按邮箱哈希、Content-Type 清洗、`/auth` 体积上限等。
- **契约**：manifest 新增 `mail:write` scope（邮件操作按钮/发送），需在审批流中重新批准；早期无 scope 记录的链接需重新授权。

### 4.2.0

- **Security**: Strictly scope Push 2FA (`auth.login_challenge.v1`) and login anomaly (`auth.login_failed_anomaly.v1`) delivery to the matching mailbox/email, requiring `auth:challenge:respond` for 2FA challenges.
- **Compatibility**: Align `auth.login_challenge.v1` (`challenge_token`, `request_ip`, `origin_host`) and operational alert payloads (`alert_key`/`kind`/`state`, `run_uid`/`scope`/`error`) with urMail core v2.9.1; upgrade `sdk/plugin-go` to `v1.3.0`.
- **Workspace notifications**: Add opt-in `notify_sync_alerts` toggle (default `false`) for M5 calendar sync-scheduling alerts (metadata-only) and attach workspace deep-link buttons on forwarded workspace notifications.
- **Reliability & Mini App**: Persist long-folder `FolderCodec` mappings in Host KV, add `defer recover()` to `on_notify`, fix unified inbox `has_more` pagination and Mini App string/object error code parsing.
- **Cleanup & i18n**: Remove orphaned `ui/index.html`, `/widget`, `bot/runtime.go`, dead `generate_link_code` / duplicate `test` actions, and dead i18n keys; complete `en`/`zh-CN` i18n parity for Console schemas and Mini App.

### 4.0.0

- Migrated to Plugin Manifest v5 and the platform notification channel.
- The existing Mini App URL now opens the sandboxed page. Existing webhook and account links use the same addresses.
- New-mail notifications follow each member's channel preference. Automatic summaries use the core summary service and remain off until enabled.

### 3.1.0

- **Breaking (URLs)**: routes moved into the `/_plugin/telegram-bot` namespace
  (`/tg-app` → `/_plugin/telegram-bot/app`, `/tg-app/api` → `/_plugin/telegram-bot/app/api`,
  `/hooks/telegram/webhook` → `/_plugin/telegram-bot/webhook/<secret>`). See the upgrade steps above.
- Webhook secret moved into the URL path; Mini App session token moved to the
  `access_token` query parameter (the host strips `Authorization`/custom headers).
- Mini App no longer reads/clears core cookies, CSRF tokens or `urmail.*` storage keys.
- Manifest: `compatibility.ui_contract: 1`, `routes[].auth: public`, `allowed_script_origins`,
  empty `hooks` removed. Workspace ESM guards every entry point and uses only `--um-*` variables.

## License

AGPL-3.0 — see [LICENSE](LICENSE).
