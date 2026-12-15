# Contributing

Thank you for helping improve Waywatch. Bug reports, feature ideas, fixes and
new features are all welcome.

## Reporting bugs and requesting features

- Search the existing issues first.
- For bugs, include your Waywatch version (Settings → About), the media server
  and its version, what you expected and what happened, and relevant log lines
  with API keys, IP addresses and user names removed.
- For features, describe the problem you want solved, not only the solution.
- Security issues: do not open a public issue; see [SECURITY.md](SECURITY.md).

## Licensing of contributions

Waywatch is licensed under the [PolyForm Noncommercial License 1.0.0](LICENSE.md).
By submitting a contribution you agree that it is licensed under the same terms,
and you confirm that you have the right to submit it.

## Code contributions


1. Read [docs/architecture.md](docs/architecture.md) and [docs/development.md](docs/development.md).
2. Keep changes inside clear module boundaries. Adapters must not import core packages beyond `internal/providers`.
3. Add tests with every change. `go test ./...`, `go vet ./...`, `gofmt` and `pnpm check` must pass.
4. Do not invent provider API endpoints or fields: cite the provider's documentation or source in code comments or `docs/research/`.
5. Never present mocked or fixture-tested integrations as verified against live servers.
6. Do not copy code from projects with incompatible licenses (several related projects are AGPL).
7. Never commit secrets, real API keys or real user data. Fixtures must be sanitized.
