#!/bin/bash
# Installs exo from source and runs it as a login service.
#
#   curl -fsSL https://raw.githubusercontent.com/pwspen/exocortex/main/install.sh | bash
#
# Clones into $EXO_DIR (default ~/projects/exocortex), or updates an existing
# clone, builds the UI and binary, and runs setup-service.sh so exo starts at
# login and comes back after a crash. Needs git, Go and Node on PATH; agents
# (Claude Code, pi or Codex) are installed separately.
set -euo pipefail

repo="https://github.com/pwspen/exocortex.git"
dir="${EXO_DIR:-$HOME/projects/exocortex}"

missing=()
for tool in git go node npm; do
  command -v "$tool" >/dev/null || missing+=("$tool")
done
if ((${#missing[@]})); then
  echo "Install these first and rerun: ${missing[*]}" >&2
  exit 1
fi

if [[ -d $dir/.git ]]; then
  echo "Updating $dir"
  git -C "$dir" pull --ff-only
else
  echo "Cloning into $dir"
  mkdir -p "$(dirname "$dir")"
  git clone "$repo" "$dir"
fi

cd "$dir"
make
./setup-service.sh

echo
echo "exo is running at http://127.0.0.1:7777"
echo "Add a repo:    $dir/exo add ~/projects/my-repo"
echo "Open it:       $dir/exo open"
