# Security policy

Waywatch handles media server credentials and viewing activity, so it is
treated as sensitive infrastructure software.

## Reporting a vulnerability

Please report vulnerabilities privately to the maintainers rather than in a
public issue. Include steps to reproduce and the affected version. You will get
an acknowledgement, and a fix will be coordinated before public disclosure.

## Design summary

- Passwords: Argon2id (64 MiB, 2 passes), login rate limiting and account lockout.
- Sessions: random 256-bit tokens stored hashed; HttpOnly, SameSite=Lax cookies; Secure when served over HTTPS.
- CSRF: per-session token header plus cross-origin request rejection.
- API tokens: prefixed `wwt_`, stored hashed, scoped to a subset of the owner's permissions.
- Media server API keys: AES-256-GCM at rest; never returned, logged or sent to the browser.
- Outbound requests: destination checked at dial time; link-local and metadata addresses refused; same-host redirects only; TLS verification on by default.
- Content Security Policy without inline-script allowance; no third-party scripts, fonts or telemetry.
- Audit log for administrative and destructive actions.

See [docs/architecture.md](docs/architecture.md#security-boundaries).
