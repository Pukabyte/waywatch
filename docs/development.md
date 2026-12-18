# Development

## Layout and ownership

See [architecture.md](architecture.md). Adapters live in
`internal/providers/<name>/` and must only depend on `internal/providers` and
`internal/providers/httpx`. The agent (`cmd/waywatch-agent`,
`internal/agent`) currently uses only `internal/agentproto` and
`internal/security` from this repository (plus `golang.org/x/sys` on
Windows); keep it that way so the agent binary stays small
(`go list -deps ./cmd/waywatch-agent` shows the list).

Modules that store data with a limited lifetime register a retention policy
instead of pruning by age themselves ([privacy.md](privacy.md#for-developers-retention-policies)).
New API routes go in the module's route table in `internal/api`; the OpenAPI
document is generated from it.

## Running locally

```sh
cd frontend && pnpm install && pnpm dev     # Vite on :5173
make dev                                    # Go on :8181, proxies the UI to Vite
```

Open http://localhost:8181 (not :5173) so API calls and cookies are same-origin.

## Tests

```sh
go test ./...            # unit + API integration tests (fake provider)
make test-race           # race detector; needs cgo / a C compiler (CI runs it)
make lint                # go vet, gofmt check, svelte-check
cd frontend && pnpm test --run && pnpm check && pnpm build
```

CI also vets the agent for Windows and macOS
(`GOOS=windows go vet ./cmd/waywatch-agent ./internal/agent/...`).

Adapter tests run against fixtures in `internal/providers/*/testdata/`. Most
are **synthesized from published API schemas** and labelled as such. Files
named `live_*.json` were captured from the test servers listed in
[research/live-verification.md](research/live-verification.md), with host
names, server IDs and addresses replaced. Never describe an adapter as verified
against a version or setup it has not been run against.

## Checking against a real server

`scripts/livecheck` runs an adapter against a real Jellyfin or Emby server and
prints PASS, FAIL, INFO or SKIP for each check. The last results are in
[research/live-verification.md](research/live-verification.md).

```sh
export WAYWATCH_LIVECHECK_ADMIN_PASSWORD=... WAYWATCH_LIVECHECK_PASSWORD=...
go run ./scripts/livecheck setup -provider jellyfin -url http://127.0.0.1:8096 \
    -media /path/to/clips -key-out key.txt -install-playback-reporting
go run ./scripts/livecheck check -provider jellyfin -url http://127.0.0.1:8096 -key-file key.txt
go run ./scripts/livecheck scenario -provider jellyfin -url http://127.0.0.1:8096 -key-file key.txt
```

- **`check`** is read-only. It tries identity, capabilities, users, devices,
  libraries, recently added, artwork, scheduled tasks, sessions, the event
  stream and the history import. It also tries a wrong key and an unreachable
  port.
- **`setup`** prepares a fresh server through its API: wizard, an
  administrator, an ordinary user, an API key, a movie and a music library,
  and a scan.
- **`scenario`** signs in as the ordinary user and plays clips as an API
  client. It covers direct play, a forced low-bitrate HLS transcode, pause,
  a message and a stop. It checks what the adapter reports. Add `-hold 35s`
  to keep each play running long enough for a Waywatch instance pointed at
  the same server to record it in history.

`setup` and `scenario` create accounts, libraries and playback. Run them only
against a disposable server with its own data directory, never against one
people use. The API key comes from `-key-file` or the `WAYWATCH_LIVECHECK_KEY`
environment variable, and passwords come from environment variables. Secrets
are never taken as arguments or printed.

`-media` needs `movies/` and `music/` folders. `movies/` must hold an H.264
video and an HEVC video. The HEVC video should be 4K, 10-bit and HDR10, with
a second, 5.1 audio track. `music/` must hold an MP3 in artist and album
folders. Generate the clips with ffmpeg (for example `testsrc2` and `sine`
sources, 40 seconds each); never use real media.

## End-to-end tests

`e2e/` holds browser tests (Playwright, Chromium) that drive the production
build: the Go binary with the UI embedded, started on a random free port with a
fresh temporary data directory and stopped afterwards.

```sh
make e2e                                 # builds the UI, installs Chromium, runs everything
cd e2e && pnpm test                      # rerun after the UI is built (internal/web/dist)
cd e2e && pnpm test tests/history.spec.ts --headed
cd e2e && pnpm report                    # open the last HTML report
```

Media sessions come from `e2e/fakejellyfin`, a small fake Jellyfin server that
answers the subset of the API the Jellyfin adapter calls. It is a **test fixture
only**: it is never wired into Waywatch, and a passing suite says nothing about
compatibility with a real Jellyfin server. It reports version 10.10.7 so
Waywatch polls it rather than opening a WebSocket.

Global setup builds both binaries (set `WAYWATCH_E2E_BINARY` to test an
existing one). Server logs are copied to `e2e/test-results/server-logs/`;
set `WAYWATCH_E2E_KEEP=1` to keep the temporary data directory. Tests run
serially against one server, so specs create their own uniquely named servers,
accounts and plays instead of relying on order. Avoid fixed sleeps: wait with
Playwright's auto-waiting assertions or `expect.poll`.

## Migrations

Add `migrations/NNNN_description.sql` (four digits, lowercase name). Each file
runs once, in order, inside a transaction. Never edit a released migration.
Migrations are forward-only: there are no down migrations, and a binary
refuses a database whose schema is newer than its own
([upgrading.md](upgrading.md)). Write migrations that are safe on large
databases (add indexes for new age columns that retention prunes by).

## Release

Releases are built by `.github/workflows/release.yml` when a version tag is
pushed:

```sh
# update CHANGELOG.md (move "Unreleased" items under the new version), commit, then:
git tag -a v0.1.0 -m "Waywatch v0.1.0"
git push origin v0.1.0
```

The workflow:

1. runs the Go and frontend tests;
2. builds static binaries for linux/amd64, linux/arm64, windows/amd64,
   darwin/amd64 and darwin/arm64 with `make release`, plus `LICENSE.md`,
   `THIRD_PARTY_NOTICES.md` and `SHA256SUMS`, and attaches them to a GitHub
   release with generated notes;
3. builds the linux/amd64 and linux/arm64 images and pushes them to
   `ghcr.io/taakoofficial/waywatch` and `ghcr.io/taakoofficial/waywatch-agent`
   with the tags `X.Y.Z`, `X.Y` and `latest`.

Tags with a pre-release suffix (`v0.2.0-beta.1`) are published as GitHub
pre-releases and only get the `X.Y.Z-suffix` image tag; `latest` is not moved.

After the first release, check the visibility of both packages under the
GitHub profile → Packages → `waywatch` / `waywatch-agent` → Package settings,
and make them public if they are not, so `docker pull` works without signing
in.

Locally, `make release VERSION=v0.1.0` produces the same archives in `dist/`,
and `make docker` / `make docker-agent` build single-platform images. `make notices` regenerates
`THIRD_PARTY_NOTICES.md` after dependency changes.
