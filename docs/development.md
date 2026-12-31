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

CI (`.github/workflows/ci.yml`) runs on Linux: gofmt, vet, the tests with the
race detector, a benchmark smoke run, the agent built for every release
platform, govulncheck, the frontend checks, the browser tests, a secret scan,
the multi-arch images and the agent container smoke test (below). The
`cross` job runs `go vet ./...` and `go test -count=1 ./...` on Windows and
macOS runners (no race detector: it needs cgo), builds the agent there and
runs `waywatch-agent check` on the runner. The Forgejo copy of the workflow
is identical apart from the `cross` job, which it leaves out because Forgejo
runners usually offer only Linux. A separate workflow,
`.github/workflows/macos-launchd.yml`, runs the macOS agent as a launchd
daemon (below); it has no Forgejo copy.

Tests must pass on all three systems: build paths with `filepath`, do not
assume LF line endings in checked-out files (Windows runners convert text
files to CRLF; `testdata/` is excluded from that conversion by
`.gitattributes`), check Unix permission bits only where they exist, and do
not depend on the machine's time zone.

The OpenAPI document's parameter types and schemas are generated from the
handlers: after changing a route or a handler's request or response type, run
`go generate ./internal/api` (a test fails while `internal/api/openapi_gen.json`
is out of date).

### Agent container smoke test

`scripts/agent-smoke.sh` (CI job `agent-smoke`) builds nothing itself; give
it a server and an agent image (default `waywatch:smoke`,
`waywatch-agent:smoke`). It starts Waywatch as in `compose.yml`, completes
first-run setup through the API, creates an enrollment token and a TCP probe
check against the server container, and starts the agent image with the
Docker command from [agent.md](agent.md#docker). It passes when the agent is
online with the host's name, CPU, memory, disk, network and uptime values and
supported container metrics, and the probe check has a successful result from
it; then it restarts the agent and checks again, which proves the credential
in the `/config` volume is reused. It finally prints both images'
uncompressed sizes (linux/amd64) into the log and the job summary.

On any Linux host with Docker and Go:

```sh
make docker VERSION=smoke && make docker-agent VERSION=smoke
bash scripts/agent-smoke.sh waywatch:smoke waywatch-agent:smoke
```

The API-driving part is `scripts/agentsmoke` (`prepare` and `verify`); it
works against any instance, for example a local binary and a natively
running agent:

```sh
go run ./scripts/agentsmoke prepare -server http://127.0.0.1:8181 -probe-target 192.168.1.10:8181
WAYWATCH_AGENT_SERVER=http://127.0.0.1:8181 WAYWATCH_AGENT_ALLOW_HTTP=true \
  WAYWATCH_AGENT_TOKEN=$(cut -d= -f2 agentsmoke-token.env) waywatch-agent run --config ./agent.json
go run ./scripts/agentsmoke verify -server http://127.0.0.1:8181
```

`prepare` needs an instance where first-run setup has not happened yet.

Adapter tests run against fixtures in `internal/providers/*/testdata/`. Most
are **synthesized from published API schemas** and labelled as such. Files
named `live_*.json` were captured from the test servers listed in
[research/live-verification.md](research/live-verification.md), with host
names, server IDs and addresses replaced. Never describe an adapter as verified
against a version or setup it has not been run against.

### macOS launchd test

`scripts/macos-launchd-smoke.sh` (workflow `macos-launchd`, GitHub-hosted
`macos-latest` runner) checks the agent setup from
[agent.md](agent.md#running-it-as-a-launchd-daemon) on a real macOS host. It
builds the server (without the UI, which it does not need) and the agent from
source, starts the server on port 19300 (`WAYWATCH_LAUNCHD_SMOKE_PORT`), runs
`agentsmoke prepare` with a TCP probe check against the host's own private
address, then installs and enrolls the agent with the documented commands and
paths and bootstraps the property list, which it takes verbatim from the
block in agent.md marked `launchd-plist`: changing that block changes what the
test installs. It passes when:

- launchd starts the agent as root and `agentsmoke verify` sees it online
  with the host's name, `darwin`, memory total, uptime, load, disk usage and
  the transcode count, and a successful probe result from it;
- `agent.json` and its directory are root-only (0600 and 0700) and hold no
  enrollment token;
- after `kill -9`, launchd starts a new process, which reports again with the
  saved credential (no second enrollment);
- after `launchctl bootout` the process exits, logs a clean stop, the job is
  gone and no agent process appears for 15 seconds (longer than launchd's
  10-second spawn throttle);
- the documented removal commands leave none of the files behind.

The only difference from the documented setup is `--allow-http` at
enrollment, because the test server has no TLS. The script installs a system
daemon and needs passwordless `sudo`, so it runs only when `CI` is set or with
`WAYWATCH_LAUNCHD_SMOKE=1`, and refuses to run when any of the documented
paths or the job already exist. On a spare Mac:

```sh
WAYWATCH_LAUNCHD_SMOKE=1 bash scripts/macos-launchd-smoke.sh
```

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
go run ./scripts/livecheck manage -provider jellyfin -url http://127.0.0.1:8096 -key-file key.txt
```

- **`check`** is read-only. It tries identity, capabilities, users, devices,
  libraries, library items (two per page, so paging is used), recently added,
  artwork, scheduled tasks, sessions, the event stream and the history
  import. It also tries a wrong key and an unreachable port.
- **`setup`** prepares a fresh server through its API: wizard, an
  administrator, an ordinary user, an API key, a movie and a music library
  (and a TV library when `-media` has a `shows/` folder), and a scan.
- **`scenario`** signs in as the ordinary user and plays clips as an API
  client. It covers direct play, a forced low-bitrate HLS transcode, pause,
  a message and a stop. It checks what the adapter reports. Add `-hold 35s`
  to keep each play running long enough for a Waywatch instance pointed at
  the same server to record it in history.

- **`manage`** disables and re-enables the ordinary user through the
  adapter. It checks that the user cannot sign in while disabled, that every
  other policy field is unchanged afterwards, and that an administrator is
  refused. It first sets a few non-default policy values on the user.

`setup`, `scenario` and `manage` create accounts, libraries and playback or
change an account. Run them only against a disposable server with its own
data directory, never against one people use. The API key comes from
`-key-file` or the `WAYWATCH_LIVECHECK_KEY` environment variable, and
passwords come from environment variables. Secrets
are never taken as arguments or printed.

`-media` needs `movies/` and `music/` folders. `movies/` must hold an H.264
video and an HEVC video. The HEVC video should be 4K, 10-bit and HDR10, with
a second, 5.1 audio track. `music/` must hold an MP3 in artist and album
folders. An optional `shows/` folder holds episodes as
`shows/<Series>/Season 01/<Series> S01E01.mkv`. Generate the clips with ffmpeg (for example `testsrc2` and `sine`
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

1. Move the "Unreleased" items in `CHANGELOG.md` under a new `## [X.Y.Z] - date`
   heading. That section becomes the release notes
   (`scripts/release-notes.sh X.Y.Z` prints it; the release fails if it is
   missing or empty).
2. Set the image version pinned in `compose.yml`, `docs/installation.md`,
   `docs/agent.md` and `docs/reverse-proxy.md`, and `frontend/package.json`.
   For final releases the examples may point at `latest` again.
3. Run the release dry run (below) on the commit to be tagged, then:

```sh
git tag -a v0.1.0 -m "Waywatch v0.1.0"
git push origin v0.1.0
```

The workflow:

1. runs the Go and frontend tests;
2. builds the native agent binaries for windows/amd64, darwin/amd64 and
   darwin/arm64 with `make release`, plus `LICENSE.md`,
   `THIRD_PARTY_NOTICES.md` and `SHA256SUMS`, and attaches them to a GitHub
   release with that version's CHANGELOG section as notes, together with an
   SBOM (`waywatch-agent-vX.Y.Z.spdx.json`). Waywatch itself and the Linux
   agent are published only as images;
3. builds the linux/amd64 and linux/arm64 images and pushes them to
   `ghcr.io/taakoofficial/waywatch` and `ghcr.io/taakoofficial/waywatch-agent`
   with the tags `X.Y.Z`, `X.Y` and `latest`, each with an SBOM;
4. signs the release files and both images with a GitHub artifact attestation
   (no key to manage; see [Check that a download is genuine](verify-downloads.md)).

Tags with a pre-release suffix (`v0.2.0-beta.1`) are published as GitHub
pre-releases and only get the `X.Y.Z-suffix` image tag; `latest` is not moved.

After the first release, check the visibility of both packages under the
GitHub profile → Packages → `waywatch` / `waywatch-agent` → Package settings,
and make them public if they are not, so `docker pull` works without signing
in.

### Release dry run

`.github/workflows/release-dry-run.yml` builds everything the release builds
without publishing anything: run it from the Actions tab (Run workflow) before
tagging; it also runs on pull requests that change the Makefile, the
Dockerfiles, `go.mod` or the release workflows. It runs the tests, `make
release` (native agent binaries, `SHA256SUMS`, license and notices) with the version
`v0.0.0-dryrun.<run number>`, verifies the checksums and that every archive
exists and the SBOM lists the agent's modules, builds both multi-arch images as OCI archives, and writes the file
sizes, the image sizes per platform (`scripts/imagesize`) and whether
`THIRD_PARTY_NOTICES.md` is current into the job summary. The archives are
kept as a workflow artifact for 3 days. Its token is read-only: it cannot
push images, create tags, sign anything or create releases.

Locally, `make release VERSION=v0.1.0` produces the same archives in `dist/`,
and `make docker` / `make docker-agent` build single-platform images. `make notices` regenerates
`THIRD_PARTY_NOTICES.md` after dependency changes.

## Demo build

`cd frontend && pnpm build:demo` builds a static copy of the web interface
that needs no backend, into `frontend/build-demo` (it never touches
`internal/web/dist`). With `VITE_DEMO=1` the API client answers every request
in the browser from synthetic data (`frontend/src/lib/demo/`): live sessions
(some transcoding, playheads that advance) over a simulated event stream, 560
plays of history and the analytics derived from them, users, people, labels,
libraries, servers, uptime and notifications. You are signed in as an
administrator with no login screen, a banner says the data is sample data,
and every write shows a "This is a demo" message and changes nothing.
Endpoints without sample data answer "no such endpoint", which the pages show
as an unavailable section, never a crash. The normal build does not contain
any of this code (the flag is resolved at build time).

### Demo artwork credits

Seven demo movies are the Blender open movies, and their posters (resized,
in `frontend/src/lib/demo/posters/`) are used under Creative Commons
Attribution licences. The posters are bundled in the demo build only, never in
the normal one. Source files are on Wikimedia Commons.

| Movie | Posters by | Licence | Commons file |
|---|---|---|---|
| Big Buck Bunny (2008) | Blender Foundation | CC BY 3.0 | `Big buck bunny poster big.jpg` |
| Sintel (2010) | Blender Foundation | CC BY 3.0 | `Sintel poster.jpg` |
| Tears of Steel (2012) | Blender Foundation | CC BY 3.0 | `Tos-poster.png` |
| Elephants Dream (2006) | Blender Foundation | CC BY 4.0 | `ElephantsDreamPoster.jpg` |
| Cosmos Laundromat (2015) | Blender Institute | CC BY 4.0 | `CosmosLaundromatPoster.jpg` |
| Spring (2019) | Blender Studio | CC BY 4.0 | `Spring2019AlphaPosterBlender.jpg` |
| Charge (2022) | Blender Studio | CC BY 4.0 | `Charge-movie poster.jpg` |

Licences are as listed on each Commons file page when the files were chosen;
check them again before adding more. The other demo titles are invented and
use generated artwork.

The demo is served under a base path, `/waywatch` by default; set `DEMO_BASE`
for another one. To try it locally:

```sh
cd frontend && pnpm build:demo
VITE_DEMO=1 pnpm exec vite preview --outDir build-demo   # http://localhost:4173/waywatch/
```

`.github/workflows/pages.yml` builds and publishes it to GitHub Pages on
pushes to `main` that touch `frontend/` and on manual dispatch. The repository
owner must enable Pages once: Settings > Pages > Source: GitHub Actions. To
cover a new endpoint, add a handler to `frontend/src/lib/demo/router.ts` and a
case to `router.test.ts`.
