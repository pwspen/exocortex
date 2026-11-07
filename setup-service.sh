#!/bin/bash
# Installs exo as a macOS login service, or updates it after a rebuild. It starts
# at login and restarts after a crash. Run it from a normal terminal, because it
# records where your agent tools are from the current PATH.
#
#   ./setup-service.sh              install or update
#   ./setup-service.sh --uninstall  stop and remove the service
set -euo pipefail

cd "$(dirname "$0")"

label="${EXO_SERVICE_LABEL:-dev.exo.serve}"
bin_dir="$HOME/.local/bin"
exo_home="${EXO_HOME:-$HOME/.exo}"
plist="$HOME/Library/LaunchAgents/$label.plist"
domain="gui/$(id -u)"

if [[ "$(uname)" != "Darwin" ]]; then
  echo "This script is for macOS, which uses launchd." >&2
  exit 1
fi

stop_service() {
  launchctl bootout "$domain/$label" 2>/dev/null || true
  # bootout returns before the service has fully gone.
  for _ in $(seq 1 50); do
    launchctl print "$domain/$label" >/dev/null 2>&1 || return 0
    sleep 0.1
  done
  echo "The service didn't stop in time." >&2
  exit 1
}

if [[ "${1:-}" == "--uninstall" ]]; then
  stop_service
  rm -f "$plist"
  echo "Removed the service. $bin_dir/exo and $exo_home are still there."
  exit 0
elif [[ $# -gt 0 ]]; then
  echo "usage: $0 [--uninstall]" >&2
  exit 2
fi

path=""
add_path() {
  case ":$path:" in
    *":$1:"*) ;;
    *) path="${path:+$path:}$1" ;;
  esac
}
add_path "$bin_dir"
for tool in claude opencode uv node go; do
  if found="$(command -v "$tool")"; then
    add_path "$(dirname "$found")"
  else
    echo "Note: $tool isn't on your PATH, so the service won't find it." >&2
  fi
done
for dir in /opt/homebrew/bin /usr/local/bin /usr/bin /bin /usr/sbin /sbin; do
  add_path "$dir"
done

make

xml() {
  sed -e 's/&/\&amp;/g' -e 's/</\&lt;/g' -e 's/>/\&gt;/g' <<<"$1"
}

mkdir -p "$bin_dir" "$exo_home" "$(dirname "$plist")"
stop_service

# Replaced by rename. Overwriting a binary in place can get it killed by macOS
# code signing checks.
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
launchctl bootstrap "$domain" "$plist"

listen="127.0.0.1:7777"
if [[ -f "$exo_home/config.json" ]]; then
  listen="$(plutil -extract listen raw -o - "$exo_home/config.json" 2>/dev/null || echo "$listen")"
fi
is_up() {
  for _ in $(seq 1 50); do
    curl -fs -o /dev/null "http://$listen/" && return 0
    sleep 0.2
  done
  return 1
}

if is_up; then
  echo "exo is running at http://$listen"
  echo "Run $bin_dir/exo open to sign your browser in, once per browser."
  echo "Logs are in $exo_home/exo.log. Run this script again after rebuilding or changing Node versions."
  exit 0
fi
echo "exo didn't respond at http://$listen. Recent log:" >&2
tail -n 20 "$exo_home/exo.log" >&2 || true
if [[ -f "$bin_dir/exo.prev" ]]; then
  stop_service
  mv "$bin_dir/exo.prev" "$bin_dir/exo"
  launchctl bootstrap "$domain" "$plist"
  if is_up; then
    echo "Rolled back: the previous build is running again." >&2
  else
    echo "Rollback failed too. See $exo_home/exo.log." >&2
  fi
fi
exit 1
