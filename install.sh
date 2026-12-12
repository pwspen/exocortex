#!/bin/bash
# Installs exo from source and runs it as a login service.
#
#   curl -fsSL https://raw.githubusercontent.com/pwspen/exocortex/main/install.sh | bash
#
# Clones into $EXO_DIR (default ~/projects/exocortex), or updates an existing
# clone, then runs setup-service.sh, which builds the UI and binary and makes
# exo start at login, come back after a crash and reach the tailnet. Rerun it
# any time to update and reconfigure. Needs git, Go, Node (with npm) and make
# on PATH; agents (Claude Code, pi or Codex) are installed separately.
set -euo pipefail

repo="https://github.com/pwspen/exocortex.git"
dir="${EXO_DIR:-$HOME/projects/exocortex}"

# Official install page for each required tool. npm ships with Node.js.
install_link() {
  case $1 in
    git) echo "https://git-scm.com/downloads" ;;
    go) echo "https://go.dev/dl/" ;;
    node | npm) echo "https://nodejs.org/en/download" ;;
    make) echo "https://www.gnu.org/software/make/ (xcode-select --install on macOS, apt install build-essential on Debian/Ubuntu)" ;;
  esac
}

echo "Checking dependencies"
missing=()
for tool in git go node npm make; do
  if path=$(command -v "$tool" 2>/dev/null); then
    echo "  ok       $tool ($path)"
  else
    echo "  missing  $tool -> install from $(install_link "$tool")"
    missing+=("$tool")
  fi
done
if ((${#missing[@]})); then
  echo >&2
  echo "Missing: ${missing[*]}" >&2
  echo "Install them (links above), then rerun the same install command." >&2
  exit 1
fi
echo

if [[ -d $dir/.git ]]; then
  echo "Updating $dir"
  git -C "$dir" pull --ff-only
else
  echo "Cloning into $dir"
  mkdir -p "$(dirname "$dir")"
  git clone "$repo" "$dir"
fi

cd "$dir"
./setup-service.sh

echo
echo "exo is running at http://127.0.0.1:7777"
echo "Add a repo:    $dir/exo add ~/projects/my-repo"
echo "Open it:       $dir/exo open"
