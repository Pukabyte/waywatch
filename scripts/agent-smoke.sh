#!/usr/bin/env bash
# End-to-end check of the monitoring agent's container image on Linux:
# starts the Waywatch image, completes first-run setup through the API,
# creates an enrollment token and a TCP probe check, runs the agent image with
# the flags and mounts documented in docs/agent.md (Docker section), and waits
# until host metrics and a successful probe result reach the server. Then it
# restarts the agent to check that the credential saved in the /config volume
# is reused, and reports the size of both images.
#
# Usage: scripts/agent-smoke.sh [server-image] [agent-image]
# Requires: docker, go. Uses host port $WAYWATCH_SMOKE_PORT (default 18181).
# The CI job agent-smoke runs it; it works the same on any Linux host with
# Docker. Everything it creates is removed on exit.
set -euo pipefail
cd "$(dirname "$0")/.."

server_image=${1:-waywatch:smoke}
agent_image=${2:-waywatch-agent:smoke}
port=${WAYWATCH_SMOKE_PORT:-18181}
server=waywatch-smoke-server
agent=waywatch-smoke-agent
work=$(mktemp -d)

cleanup() {
  status=$?
  if [ "$status" != 0 ]; then
    echo "::group::server log"; docker logs "$server" 2>&1 | tail -n 200 || true; echo "::endgroup::"
    echo "::group::agent log"; docker logs "$agent" 2>&1 | tail -n 200 || true; echo "::endgroup::"
  fi
  docker rm -f "$agent" "$server" >/dev/null 2>&1 || true
  docker volume rm waywatch-smoke-data waywatch-smoke-agent >/dev/null 2>&1 || true
  rm -rf "$work"
  exit "$status"
}
trap cleanup EXIT

go build -o "$work/agentsmoke" ./scripts/agentsmoke

# The server as in compose.yml: read-only root, no capabilities, one volume.
docker run -d --name "$server" \
  -p "127.0.0.1:$port:8181" \
  -v waywatch-smoke-data:/data \
  --read-only --cap-drop ALL --security-opt no-new-privileges:true \
  "$server_image" >/dev/null
url="http://127.0.0.1:$port"

# The probe checks the server's container address: a private address, which
# the agent's default destination policy allows (loopback would not be).
target="$(docker inspect -f '{{range .NetworkSettings.Networks}}{{.IPAddress}}{{end}}' "$server"):8181"
"$work/agentsmoke" prepare -server "$url" -state "$work/state.json" -token-env "$work/token.env" -probe-target "$target"

# docs/agent.md, Docker section. Differences: the token comes from a file
# instead of -e, and http:// needs WAYWATCH_AGENT_ALLOW_HTTP because this test
# server has no TLS.
docker run -d --name "$agent" \
  --pid host --network host \
  -v /:/host:ro,rslave \
  -v waywatch-smoke-agent:/config \
  -e WAYWATCH_AGENT_SERVER="$url" \
  --env-file "$work/token.env" \
  -e WAYWATCH_AGENT_ALLOW_HTTP=true \
  "$agent_image" \
  run --proc-path /host/proc --sys-path /host/sys --rootfs /host >/dev/null

verify() {
  "$work/agentsmoke" verify -server "$url" -state "$work/state.json" -timeout 3m \
    -os linux -hostname "$(hostname)" \
    -require mem.total_bytes,host.uptime_seconds,cpu.percent,disk.percent,net.rx_bytes_per_sec \
    -require-caps cpu,memory,disk_usage,network,uptime,transcodes,containers
}
verify

# A restart must reuse the saved credential, not the (used) enrollment token.
docker restart "$agent" >/dev/null
verify
if docker logs "$agent" 2>&1 | grep -q 'enrollment failed'; then
  echo "agent tried to enroll again after a restart" >&2
  exit 1
fi

size() { docker image inspect -f '{{.Size}}' "$1"; }
{
  echo "| Image | Platform | Uncompressed size |"
  echo "|---|---|---:|"
  for img in "$server_image" "$agent_image"; do
    s=$(size "$img")
    printf '| %s | %s | %s MiB (%s bytes) |\n' "$img" "$(docker image inspect -f '{{.Os}}/{{.Architecture}}' "$img")" \
      "$(awk -v b="$s" 'BEGIN { printf "%.1f", b / 1048576 }')" "$s"
  done
} | tee "$work/sizes.md"
if [ -n "${GITHUB_STEP_SUMMARY:-}" ]; then
  { echo "### Agent container smoke test passed"; echo; cat "$work/sizes.md"; } >> "$GITHUB_STEP_SUMMARY"
fi
