#!/bin/bash
# Installs exo as a login service, or updates it after a rebuild. It starts at
# login and restarts after a crash: launchd on macOS, a systemd user unit on
# Linux. Run it from a normal terminal, because it records where your agent
# tools are from the current PATH.
#
#   ./setup-service.sh              install or update
#   ./setup-service.sh --uninstall  stop and remove the service
set -euo pipefail

cd "$(dirname "$0")"

label="${EXO_SERVICE_LABEL:-dev.exo.serve}"
bin_dir="$HOME/.local/bin"
exo_home="${EXO_HOME:-$HOME/.exo}"

case "$(uname)" in
  Darwin)
    init=launchd
    plist="$HOME/Library/LaunchAgents/$label.plist"
    domain="gui/$(id -u)"
    ;;
  Linux)
    init=systemd
    unit="${XDG_CONFIG_HOME:-$HOME/.config}/systemd/user/$label.service"
    if ! command -v systemctl >/dev/null; then
      echo "This script needs systemd's user services (systemctl --user)." >&2
      exit 1
    fi
    ;;
  *)
    echo "This script knows launchd on macOS and systemd on Linux." >&2
    exit 1
    ;;
esac

stop_service() {
  if [[ $init == launchd ]]; then
    launchctl bootout "$domain/$label" 2>/dev/null || true
    # bootout returns before the service has fully gone.
    for _ in $(seq 1 50); do
      launchctl print "$domain/$label" >/dev/null 2>&1 || return 0
      sleep 0.1
    done
    echo "The service didn't stop in time." >&2
    exit 1
  else
    systemctl --user stop "$label.service" 2>/dev/null || true
  fi
}

start_service() {
  if [[ $init == launchd ]]; then
    launchctl bootstrap "$domain" "$plist"
  else
    systemctl --user daemon-reload
    systemctl --user enable --now "$label.service"
  fi
}

if [[ "${1:-}" == "--uninstall" ]]; then
  stop_service
  if [[ $init == launchd ]]; then
    rm -f "$plist"
  else
    systemctl --user disable "$label.service" 2>/dev/null || true
    rm -f "$unit"
    systemctl --user daemon-reload
  fi
  echo "Removed the service. $bin_dir/exo and $exo_home are still there."
  exit 0
elif [[ $# -gt 0 ]]; then
  echo "usage: $0 [--uninstall]" >&2
  exit 2
fi

# mise installs the Go and Node mise.toml pins and runs the build task. exo
# uses the copy install.sh fetched under its tools folder, else one on PATH.
mise="${EXO_MISE:-}"
if [[ -z $mise ]]; then
  for candidate in "$exo_home"/tools/mise/*/mise; do
    [[ -x $candidate ]] && mise="$candidate"
  done
fi
if [[ -z $mise ]] && ! mise="$(command -v mise)"; then
  echo "mise isn't installed. Run install.sh, which fetches exo's pinned release:" >&2
  echo "  curl -fsSL https://raw.githubusercontent.com/pwspen/exocortex/main/install.sh | bash" >&2
  exit 1
fi
export MISE_YES=1
"$mise" trust --quiet
"$mise" install

path=""
add_path() {
  case ":$path:" in
    *":$1:"*) ;;
    *) path="${path:+$path:}$1" ;;
  esac
}
add_path "$bin_dir"
# The pinned toolchains come first, so exo's own go and npm calls use them.
while IFS= read -r tooldir; do
  [[ -n $tooldir ]] && add_path "$tooldir"
done < <("$mise" bin-paths)
add_path "$(dirname "$mise")"
for tool in claude codex pi; do
  if found="$(command -v "$tool")"; then
    add_path "$(dirname "$found")"
  else
    echo "Note: $tool isn't on your PATH, so the service won't find it." >&2
  fi
done
for dir in /opt/homebrew/bin /usr/local/bin /usr/bin /bin /usr/sbin /sbin; do
  add_path "$dir"
done

"$mise" run build

xml() {
  sed -e 's/&/\&amp;/g' -e 's/</\&lt;/g' -e 's/>/\&gt;/g' <<<"$1"
}

mkdir -p "$bin_dir" "$exo_home"
stop_service

# Replaced by rename. Overwriting a binary in place can get it killed by macOS
# code signing checks, and on Linux a running exo keeps its old file.
if [[ -f "$bin_dir/exo" ]]; then
  cp "$bin_dir/exo" "$bin_dir/exo.prev"
fi
cp exo "$bin_dir/exo.new"
mv "$bin_dir/exo.new" "$bin_dir/exo"
# The Linux build sits beside exo, which looks for it there. See sandbox.go.
for linux in exo-linux-*; do
  cp "$linux" "$bin_dir/$linux.new"
  mv "$bin_dir/$linux.new" "$bin_dir/$linux"
done

if [[ $init == launchd ]]; then
  mkdir -p "$(dirname "$plist")"
  cat >"$plist.new" <<PLIST
<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
  <key>Label</key><string>$(xml "$label")</string>
  <key>ProgramArguments</key>
  <array>
    <string>$(xml "$bin_dir/exo")</string>
    <string>serve</string>
  </array>
  <key>EnvironmentVariables</key>
  <dict>
    <key>PATH</key><string>$(xml "$path")</string>
    <key>EXO_HOME</key><string>$(xml "$exo_home")</string>
    <key>HOME</key><string>$(xml "$HOME")</string>
  </dict>
  <key>WorkingDirectory</key><string>$(xml "$HOME")</string>
  <key>RunAtLoad</key><true/>
  <key>KeepAlive</key><true/>
  <key>ThrottleInterval</key><integer>10</integer>
  <key>StandardOutPath</key><string>$(xml "$exo_home/exo.log")</string>
  <key>StandardErrorPath</key><string>$(xml "$exo_home/exo.log")</string>
</dict>
</plist>
PLIST
  plutil -lint -s "$plist.new"
  mv "$plist.new" "$plist"
else
  mkdir -p "$(dirname "$unit")"
  # EXO_SERVICE_LABEL tells exo it runs as this unit, so its project page
  # offers Restart backend. exo starts that restart in a scope of its own, so
  # stopping the unit doesn't take the script with it. See restart.go.
  cat >"$unit.new" <<UNIT
[Unit]
Description=exo, a local website for running coding agents
After=network-online.target

[Service]
ExecStart=$bin_dir/exo serve
WorkingDirectory=$HOME
Environment=PATH=$path
Environment=EXO_HOME=$exo_home
Environment=EXO_SERVICE_LABEL=$label
Restart=always
RestartSec=10
StandardOutput=append:$exo_home/exo.log
StandardError=append:$exo_home/exo.log

[Install]
WantedBy=default.target
UNIT
  mv "$unit.new" "$unit"
  # Without lingering, user services stop at logout and start at login only.
  if ! loginctl show-user "$USER" -p Linger --value 2>/dev/null | grep -qx yes; then
    loginctl enable-linger "$USER" || echo "Note: couldn't enable lingering, so exo stops when you log out. Run: loginctl enable-linger $USER" >&2
  fi
fi
start_service

listen="127.0.0.1:7777"
if [[ -f "$exo_home/config.json" ]]; then
  listen="$(sed -n 's/.*"listen"[[:space:]]*:[[:space:]]*"\([^"]*\)".*/\1/p' "$exo_home/config.json" | head -n 1)"
  listen="${listen:-127.0.0.1:7777}"
fi
is_up() {
  for _ in $(seq 1 50); do
    curl -fs -o /dev/null "http://$listen/" && return 0
    sleep 0.2
  done
  return 1
}


# Tailscale Serve gives exo its HTTPS address on the tailnet; exo sets it up at
# start and tells loopback callers why when it couldn't (see ensureServe in
# internal/app/tailnet.go). On Linux the service can't change Serve until this
# user is tailscaled's operator, a one-time grant only sudo can make, so it
# happens here, where sudo can prompt.
tailscale_bin="$(command -v tailscale || true)"
if [[ -z $tailscale_bin && -x /Applications/Tailscale.app/Contents/MacOS/Tailscale ]]; then
  tailscale_bin=/Applications/Tailscale.app/Contents/MacOS/Tailscale
fi
serve_warn() {
  curl -fs "http://$listen/api/home" | sed -n 's/.*"serve_warn"[[:space:]]*:[[:space:]]*"\([^"]*\)".*/\1/p'
}
report_tailnet() {
  [[ -n $tailscale_bin ]] || return 0
  local warn https
  warn="$(serve_warn)"
  if [[ $init == systemd && $warn == *--operator=* ]] && command -v sudo >/dev/null; then
    echo "Tailscale Serve needs $USER to be tailscaled's operator, once. Asking sudo for that."
    if sudo "$tailscale_bin" set --operator="$USER"; then
      systemctl --user restart "$label.service"
      is_up && warn="$(serve_warn)"
    fi
  fi
  if [[ -n $warn ]]; then
    echo "Not reachable on your tailnet yet: $warn" >&2
    return 0
  fi
  https="$("$tailscale_bin" serve status 2>/dev/null | grep -o 'https://[^ ]*' | head -n 1)"
  [[ -n $https ]] && echo "On your tailnet: $https"
  return 0
}

if is_up; then
  echo "exo is running at http://$listen"
  report_tailnet
  echo "Run $bin_dir/exo open to sign your browser in, once per browser."
  echo "Logs are in $exo_home/exo.log. Run this script again after rebuilding or changing Node versions."
  exit 0
fi
echo "exo didn't respond at http://$listen. Recent log:" >&2
tail -n 20 "$exo_home/exo.log" >&2 || true
if [[ -f "$bin_dir/exo.prev" ]]; then
  stop_service
  mv "$bin_dir/exo.prev" "$bin_dir/exo"
  start_service
  if is_up; then
    echo "Rolled back: the previous build is running again." >&2
  else
    echo "Rollback failed too. See $exo_home/exo.log." >&2
  fi
fi
exit 1
