#!/usr/bin/env bash
# End-to-end check of the native macOS agent running as a launchd daemon, as
# documented in docs/agent.md (macOS, "Running it as a launchd daemon"):
#
#   1. builds the Waywatch server and the agent from source and starts the
#      server on this host (no TLS; the API only, the UI is not needed);
#   2. completes first-run setup, creates an enrollment token and a TCP probe
#      check through the API (scripts/agentsmoke prepare);
#   3. installs the agent to /usr/local/bin, enrolls it with the documented
#      command, installs the property list taken verbatim from docs/agent.md
#      into /Library/LaunchDaemons and bootstraps it into the system domain;
#   4. waits until host metrics and a successful probe result from the agent
#      reach the server;
#   5. kills the agent with SIGKILL and checks that launchd starts it again
#      and that the new process reports with the saved credential;
#   6. boots the job out and checks that the agent stops and stays stopped;
#   7. removes everything with the documented uninstall commands.
#
# Usage: scripts/macos-launchd-smoke.sh
# Requires: macOS, go, sudo without a password prompt (as on GitHub-hosted
# runners). It installs a system LaunchDaemon, so it only runs when CI is set
# or WAYWATCH_LAUNCHD_SMOKE=1, and refuses to touch an existing installation.
# Port: $WAYWATCH_LAUNCHD_SMOKE_PORT (default 19300).
set -euo pipefail
cd "$(dirname "$0")/.."

die() { echo "macos-launchd-smoke: $*" >&2; exit 1; }
log() { echo "==> $*"; }

[ "$(uname -s)" = Darwin ] || die "this test needs macOS"
[ -n "${CI:-}" ] || [ "${WAYWATCH_LAUNCHD_SMOKE:-}" = 1 ] ||
  die "installs a system LaunchDaemon; set WAYWATCH_LAUNCHD_SMOKE=1 to run it outside CI"
sudo -n true 2>/dev/null || die "needs sudo without a password prompt"

# The paths from docs/agent.md.
label=io.github.taakoofficial.waywatch-agent
plist=/Library/LaunchDaemons/$label.plist
bin=/usr/local/bin/waywatch-agent
cfgdir=/usr/local/etc/waywatch-agent
cfg=$cfgdir/agent.json
agentlog=/Library/Logs/waywatch-agent.log
port=${WAYWATCH_LAUNCHD_SMOKE_PORT:-19300}
url="http://127.0.0.1:$port"

for p in "$plist" "$bin" "$cfgdir" "$agentlog"; do
  if sudo test -e "$p"; then die "$p already exists; not touching an existing installation"; fi
done
if sudo launchctl print "system/$label" >/dev/null 2>&1; then
  die "a job named $label is already loaded"
fi

work=$(mktemp -d)
server_pid=
installed=

cleanup() {
  status=$?
  set +e
  if [ "$status" != 0 ]; then
    echo "::group::launchctl print"; sudo launchctl print "system/$label" 2>&1 | head -n 80; echo "::endgroup::"
    echo "::group::agent log"; sudo tail -n 200 "$agentlog" 2>&1; echo "::endgroup::"
    echo "::group::server log"; tail -n 200 "$work/server.log" 2>&1; echo "::endgroup::"
  fi
  if [ -n "$installed" ]; then
    sudo launchctl bootout "system/$label" >/dev/null 2>&1
    sudo rm -rf "$plist" "$bin" "$cfgdir" "$agentlog"
  fi
  if [ -n "$server_pid" ]; then
    kill "$server_pid" 2>/dev/null
    wait "$server_pid" 2>/dev/null
  fi
  rm -rf "$work"
  exit "$status"
}
trap cleanup EXIT

# agent_pid prints the PID launchd reports for the job, or nothing.
agent_pid() {
  sudo launchctl print "system/$label" 2>/dev/null | awk '$1 == "pid" && $2 == "=" && !found { print $3; found = 1 }' || true
}

# wait_for SECONDS DESCRIPTION COMMAND...: retries COMMAND once a second.
wait_for() {
  local secs=$1 what=$2
  shift 2
  local i
  for ((i = 0; i < secs; i++)); do
    if "$@"; then return 0; fi
    sleep 1
  done
  die "timed out after ${secs}s waiting for: $what"
}

# running_pid_other_than PID: succeeds when launchd reports a running agent
# process whose PID differs from PID (0 accepts any).
running_pid_other_than() {
  local p
  p=$(agent_pid)
  [ -n "$p" ] && [ "$p" != "$1" ] && ps -p "$p" >/dev/null 2>&1
}

not_running() { ! ps -p "$1" >/dev/null 2>&1; }
no_agent_process() { ! pgrep -f "^$bin run" >/dev/null 2>&1; }
log_count() {
  local n
  n=$(sudo grep -c -- "$1" "$agentlog" 2>/dev/null) || true
  echo "${n:-0}"
}

log "building the server and the agent ($(go version))"
go build -trimpath -o "$work/waywatch" ./cmd/waywatch
CGO_ENABLED=0 go build -trimpath -ldflags "-X main.version=launchd-smoke" -o "$work/waywatch-agent" ./cmd/waywatch-agent
go build -o "$work/agentsmoke" ./scripts/agentsmoke

# The server listens on every interface so that the probe check can target
# this host's own network address rather than loopback: the agent refuses
# loopback probe targets by default, and the documented property list keeps
# that default.
ip=
iface=$(route -n get default 2>/dev/null | awk '$1 == "interface:" { print $2 }' || true)
[ -n "$iface" ] && ip=$(ipconfig getifaddr "$iface" 2>/dev/null || true)
if [ -z "$ip" ]; then
  for i in en0 en1 en2 en3 en4 en5; do
    ip=$(ipconfig getifaddr "$i" 2>/dev/null || true)
    [ -n "$ip" ] && break
  done
fi
[ -n "$ip" ] || die "no IPv4 address found for the probe target"
log "probe target $ip:$port"

mkdir -p "$work/data"
WAYWATCH_LISTEN="0.0.0.0:$port" WAYWATCH_DATA_DIR="$work/data" "$work/waywatch" >"$work/server.log" 2>&1 &
server_pid=$!

"$work/agentsmoke" prepare -server "$url" -state "$work/state.json" -token-env "$work/token.env" -probe-target "$ip:$port"

# The plist block that follows the marker comment in docs/agent.md.
awk '
  { sub(/\r$/, "") }
  /<!-- launchd-plist:/ { marked = 1; next }
  marked && !inside && /^```xml$/ { inside = 1; next }
  inside && /^```$/ { exit }
  inside { print }
' docs/agent.md >"$work/$label.plist"
[ -s "$work/$label.plist" ] || die "no property list found in docs/agent.md"
plutil -lint "$work/$label.plist"
grep -q "<string>$label</string>" "$work/$label.plist" || die "the documented property list does not use label $label"

log "installing the agent as documented"
installed=1
# docs/agent.md, macOS. Difference: --allow-http, because this test server has
# no TLS (enroll saves it in agent.json, so the daemon needs no extra flag).
sudo mkdir -p /usr/local/bin
sudo install -m 0755 -o root -g wheel "$work/waywatch-agent" "$bin"
sudo mkdir -p -m 0700 "$cfgdir"
sed -n 's/^WAYWATCH_AGENT_TOKEN=//p' "$work/token.env" | tr -d '\n' |
  sudo "$bin" enroll --server "$url" --allow-http --config "$cfg" --token-file /dev/stdin
rm -f "$work/token.env"

mode=$(sudo stat -f '%Lp %Su' "$cfg")
[ "$mode" = "600 root" ] || die "agent.json has mode/owner '$mode', want '600 root'"
mode=$(sudo stat -f '%Lp %Su' "$cfgdir")
[ "$mode" = "700 root" ] || die "$cfgdir has mode/owner '$mode', want '700 root'"
if sudo grep -q 'wwe_' "$cfg"; then die "agent.json contains the enrollment token"; fi

sudo install -m 0644 -o root -g wheel "$work/$label.plist" "$plist"
plutil -lint "$plist"
sudo launchctl bootstrap system "$plist"

wait_for 30 "launchd to start the agent" running_pid_other_than 0
pid1=$(agent_pid)
user=$(ps -o user= -p "$pid1" | tr -d ' ')
log "agent running under launchd: pid $pid1, user $user"
[ "$user" = root ] || die "agent runs as '$user', want root"
sudo launchctl print "system/$label" | grep -E '^[[:space:]]*(state|pid|last exit code|runs) ' || true

verify() {
  "$work/agentsmoke" verify -server "$url" -state "$work/state.json" -timeout 3m \
    -os darwin -hostname "$(hostname)" \
    -require mem.total_bytes,host.uptime_seconds,load.1,disk.percent,proc.transcodes \
    -require-caps load,disk_usage,uptime,transcodes
}
log "waiting for metrics and a probe result"
verify
started=$(log_count 'msg="agent started"')
[ "$started" -ge 1 ] || die "the agent log has no start message"

log "killing the agent (SIGKILL); launchd must start it again"
sudo kill -9 "$pid1"
wait_for 60 "launchd to restart the agent" running_pid_other_than "$pid1"
pid2=$(agent_pid)
log "restarted: pid $pid2"
verify
[ "$(log_count 'msg="agent started"')" -gt "$started" ] || die "no new start message after the restart"
if sudo grep -q 'enrollment failed' "$agentlog"; then die "the agent tried to enroll again"; fi

log "booting the job out; the agent must stop and stay stopped"
sudo launchctl bootout "system/$label"
wait_for 30 "agent pid $pid2 to exit" not_running "$pid2"
if sudo launchctl print "system/$label" >/dev/null 2>&1; then die "job still loaded after bootout"; fi
# Longer than launchd's 10-second spawn throttle: nothing may start it again.
sleep 15
no_agent_process || die "an agent process is running after bootout"
grep -q 'msg=stopped' <<<"$(sudo tail -n 5 "$agentlog")" || die "the agent did not log a clean stop after bootout"

log "removing as documented"
sudo rm "$plist" "$bin" "$agentlog"
sudo rm -r "$cfgdir"
for p in "$plist" "$bin" "$cfgdir" "$agentlog"; do
  if sudo test -e "$p"; then die "$p still exists after removal"; fi
done
installed=

log "passed"
if [ -n "${GITHUB_STEP_SUMMARY:-}" ]; then
  {
    echo "### macOS agent under launchd passed"
    echo
    echo "macOS $(sw_vers -productVersion) ($(uname -m)): enrolled, reported metrics and a probe result, restarted by launchd after SIGKILL (pid $pid1 -> $pid2), stopped by bootout."
  } >>"$GITHUB_STEP_SUMMARY"
fi
