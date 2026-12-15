# Changelog

All notable changes are documented here. The project follows
[Semantic Versioning](https://semver.org/).

## [Unreleased]

### Added
- Backend foundation: configuration, SQLite with WAL and versioned migrations, AES-GCM credential encryption, Argon2id passwords.
- Local accounts with roles (admin, operator, viewer), server scoping, scoped API tokens, CSRF protection, login rate limiting, lockout and audit log.
- Provider contract with dynamic capability detection and automatic platform detection.
- Playback state machine with pause, seek, restart, outage and stale-session handling.
- REST API with generated OpenAPI document, Server-Sent Events, history search and CSV/JSON export, statistics, users, libraries and devices endpoints.
- Media server adapters for Jellyfin (10.11+), Emby (4.8.0.80+) and Silo (native `/api/v2`), with realtime WebSocket events where the server supports them. Capabilities that Waywatch does not use yet are shown as unavailable.
- Position accounting uses only fresh position reports; positions are never extrapolated.
- Two-factor sign-in with TOTP and one-time recovery codes.
- Backups: daily automatic and manual online backups with an integrity check, retention of 7 automatic backups, and offline `waywatch restore`.
- Web interface embedded in the binary: setup wizard, overview, live activity, history with export, analytics, users, libraries, devices, servers and settings, with dark and light themes. Installable as a PWA; API responses are never cached offline.
- Notifications page (rules, channels with test sends, template preview, delivery log, inbox) and a live notification bell in the header.
- Release workflow: tagged versions publish binaries with checksums to GitHub Releases and a multi-arch image to `ghcr.io/taakoofficial/waywatch`.
- Docker image (distroless, non-root), Compose file, Makefile and CI workflow for GitHub and Forgejo Actions.
- Notifications:
  - Triggers: playback started, stopped and completed; server offline (with one-time escalation) and restored; excessive transcoding; estimated bandwidth threshold; new user; new device; TLS certificate expiration of https server URLs.
  - Channels: Discord (embeds and/or text), Slack, Microsoft Teams Workflows (Adaptive Cards), Telegram, email over SMTP (STARTTLS or implicit TLS), Gotify, ntfy, generic signed webhooks, and in-app notifications pushed over SSE.
  - Rules: per-server routing, conditional filters, cooldowns, deduplication and per-channel quiet hours in an IANA time zone.
  - Templates: sandboxed Go templates with preview against sample data, plus test messages.
  - Delivery: bounded queue and worker pool, retries with capped exponential backoff that honour Retry-After, and a pruned delivery log.
  - Channel secrets are encrypted at rest and never returned.
- `user.new`, `device.new`, `server.tls` and `notification` event topics. New users and devices are only announced after a server's first inventory sync.
