# urMail Telegram Bot Plugin

Official Telegram Bot plugin (`telegram-bot`) for [urMail](https://github.com/urApps-app/urmail), packaged as a signed `.urplug` WASM + Mini App bundle.

## Features

- Real-time new email notifications and on-demand AI summaries
- Quick actions, reply/compose, and Telegram Mini App (`/tg-app`)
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
make test       # Run Go unit and WASM build/manifest/i18n tests
make build-web  # Build the Telegram Mini App frontend (web/dist)
make build      # Build web frontend and plugin.wasm (GOOS=wasip1 GOARCH=wasm)
make pack       # Stage assets and pack signed dist/telegram-bot.urplug
make clean      # Remove build artifacts
```

## License

AGPL-3.0 — see [LICENSE](LICENSE).
