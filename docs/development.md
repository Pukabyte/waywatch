# Development

## Layout and ownership

See [architecture.md](architecture.md). Adapters live in
`internal/providers/<name>/` and must only depend on `internal/providers` and
`internal/providers/httpx`.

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
cd frontend && pnpm test --run && pnpm check
```

Adapter tests run against fixtures in `internal/providers/*/testdata/`. Those
fixtures are **synthesized from published API schemas**, not captured from live
servers — they are labelled as such. Never describe an adapter as verified
against a live server unless it has been.

## Migrations

Add `migrations/NNNN_description.sql`. Each file runs once, in order, inside a
transaction. Never edit a released migration.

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
3. builds the linux/amd64 and linux/arm64 image and pushes it to
   `ghcr.io/taakoofficial/waywatch` with the tags `X.Y.Z`, `X.Y` and `latest`.

Tags with a pre-release suffix (`v0.2.0-beta.1`) are published as GitHub
pre-releases and only get the `X.Y.Z-suffix` image tag; `latest` is not moved.

After the first release, check the package's visibility under the GitHub
profile → Packages → `waywatch` → Package settings, and make it public if it
is not, so `docker pull` works without signing in.

Locally, `make release VERSION=v0.1.0` produces the same archives in `dist/`,
and `make docker` builds a single-platform image. `make notices` regenerates
`THIRD_PARTY_NOTICES.md` after dependency changes.
