# Waywatch build tasks. Requires Go 1.27+, Node 24+ and pnpm.
VERSION ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo dev)
LDFLAGS := -s -w -X main.version=$(VERSION)
# Native agent builds published with each release. The server and the Linux
# agent are distributed only as container images; Windows and macOS hosts need
# a native agent because a container there runs in a VM and cannot see the host.
AGENT_PLATFORMS := windows/amd64 darwin/amd64 darwin/arm64

.PHONY: all frontend build build-agent test test-race e2e bench loadtest lint vet fmt run dev release notices clean docker docker-agent

all: frontend build

frontend:
	cd frontend && pnpm install --frozen-lockfile && pnpm build

build: build-agent
	CGO_ENABLED=0 go build -trimpath -ldflags "$(LDFLAGS)" -o bin/waywatch ./cmd/waywatch

# The monitoring agent: a separate small binary with no web interface.
build-agent:
	CGO_ENABLED=0 go build -trimpath -ldflags "$(LDFLAGS)" -o bin/waywatch-agent ./cmd/waywatch-agent

test:
	go test ./...
	cd frontend && pnpm test --run

# The race detector needs cgo (a C compiler); CI runs it on Linux.
test-race:
	CGO_ENABLED=1 go test -race ./...

# Browser tests against the production build (Chromium via Playwright). Builds
# the UI first; global setup builds the binary and the fake media server.
e2e: frontend
	cd e2e && pnpm install --frozen-lockfile && pnpm exec playwright install chromium && pnpm check && pnpm test

# Benchmarks against a synthetic dataset (internal/benchdata), generated once
# and cached under $$WAYWATCH_BENCH_CACHE (default: the temp directory). One
# package at a time, five runs each. See docs/performance.md.
BENCH_PLAYS ?= 100000
BENCH ?= .
bench:
	mkdir -p bench-results
	WAYWATCH_BENCH_PLAYS=$(BENCH_PLAYS) go test -p 1 -run '^$$' -bench '$(BENCH)' -benchmem -count 5 -timeout 6h ./... | tee bench-results/bench-$(BENCH_PLAYS).txt

# Load test: a real Waywatch process with simulated sessions from the fake
# Jellyfin fixture, on a synthetic database. Pass options in LOADTEST_ARGS,
# e.g. LOADTEST_ARGS="-servers 50 -sessions 10 -duration 3m".
LOADTEST_PLAYS ?= 1000000
LOADTEST_ARGS ?=
loadtest:
	mkdir -p bench-results
	test -f bench-results/synthetic-$(LOADTEST_PLAYS).db || go run ./scripts/benchgen -out bench-results/synthetic-$(LOADTEST_PLAYS).db -plays $(LOADTEST_PLAYS)
	go run ./scripts/loadtest -db bench-results/synthetic-$(LOADTEST_PLAYS).db -out bench-results/loadtest-$(LOADTEST_PLAYS).json $(LOADTEST_ARGS)

vet:
	go vet ./...

fmt:
	gofmt -w cmd internal migrations e2e/fakejellyfin scripts

lint: vet
	test -z "$$(gofmt -l cmd internal migrations e2e/fakejellyfin scripts)"
	cd frontend && pnpm check

run: build
	./bin/waywatch --data-dir ./data

# Backend on :8181 proxying the UI to the Vite dev server on :5173.
dev:
	WAYWATCH_DEV_FRONTEND_URL=http://localhost:5173 go run ./cmd/waywatch --data-dir ./data --log-level debug

release: frontend notices
	@mkdir -p dist
	@for p in $(AGENT_PLATFORMS); do \
		os=$${p%/*}; arch=$${p#*/}; ext=; [ $$os = windows ] && ext=.exe; \
		echo "building agent $$os/$$arch"; \
		CGO_ENABLED=0 GOOS=$$os GOARCH=$$arch go build -trimpath -ldflags "$(LDFLAGS)" -o dist/waywatch-agent-$(VERSION)-$$os-$$arch$$ext ./cmd/waywatch-agent || exit 1; \
	done
	cp LICENSE.md THIRD_PARTY_NOTICES.md dist/
	cd dist && sha256sum waywatch-agent-* LICENSE.md THIRD_PARTY_NOTICES.md > SHA256SUMS

notices:
	bash scripts/third-party-notices.sh

docker:
	docker build --build-arg VERSION=$(VERSION) -t waywatch:$(VERSION) .

docker-agent:
	docker build --build-arg VERSION=$(VERSION) -f Dockerfile.agent -t waywatch-agent:$(VERSION) .

clean:
	rm -rf bin dist bench-results frontend/.svelte-kit e2e/test-results e2e/playwright-report
