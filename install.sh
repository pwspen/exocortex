#!/bin/bash
# Installs exo from source and runs it as a login service.
#
#   curl -fsSL https://raw.githubusercontent.com/pwspen/exocortex/main/install.sh | bash
#
# Clones into $EXO_DIR (default ~/projects/exocortex), or updates an existing
# clone, then runs setup-service.sh, which installs the pinned Go and Node
# through mise, builds the UI and binary and makes exo start at login, come
# back after a crash and reach the tailnet. Rerun it any time to update and
# reconfigure. Needs only git, curl and tar on PATH; agents (Claude Code, pi
# or Codex) are installed separately.
set -euo pipefail

repo="https://github.com/pwspen/exocortex.git"
dir="${EXO_DIR:-$HOME/projects/exocortex}"
exo_home="${EXO_HOME:-$HOME/.exo}"

# The mise release exo itself installs, from internal/app/commands.go; a Go
# test keeps the three copies (there, the sandbox image and here) the same.
mise_version="2026.12.3"
mise_sha256() {
  case $1 in
    linux-arm64) echo a6233fc2a0bec749f10c578c565c1c5a6418b34e905724b671288f69ab3dd21d ;;
    linux-x64) echo 6bf81f3b5697e84af967aa94ebce9cc848ef5f1975216f19c1f211c6f476a172 ;;
    macos-arm64) echo 133fb88f530eb3a3e2a7637f5a568c7ea5b683c7a49f391be39fcb8f4b3e98c7 ;;
    macos-x64) echo cc9e11554fc3ea92e6613087759d96eb34220868df14121784d8ae2018e000c4 ;;
  esac
}

echo "Checking dependencies"
missing=()
for tool in git curl tar; do
  if path=$(command -v "$tool" 2>/dev/null); then
    echo "  ok       $tool ($path)"
  else
    echo "  missing  $tool"
    missing+=("$tool")
  fi
done
if ((${#missing[@]})); then
  echo >&2
  echo "Missing: ${missing[*]}. Install them with your system's package manager (xcode-select --install on macOS), then rerun the same install command." >&2
  exit 1
fi

# mise installs the Go and Node the repo pins and runs its build task. exo
# looks for it at this path first, so the service reuses the same binary.
mise="$exo_home/tools/mise/$mise_version/mise"
if [[ -x $mise ]]; then
  echo "  ok       mise $mise_version ($mise)"
else
  case "$(uname -s)-$(uname -m)" in
    Linux-aarch64 | Linux-arm64) target=linux-arm64 ;;
    Linux-x86_64) target=linux-x64 ;;
    Darwin-arm64) target=macos-arm64 ;;
    Darwin-x86_64) target=macos-x64 ;;
    *)
      echo "No mise release for $(uname -s) $(uname -m); install mise yourself (https://mise.jdx.dev), put it on PATH and rerun." >&2
      exit 1
      ;;
  esac
  echo "  fetching mise $mise_version for $target"
  mkdir -p "$(dirname "$mise")"
  tgz="$mise.tar.gz"
  curl -fsSL -o "$tgz" "https://github.com/jdx/mise/releases/download/v$mise_version/mise-v$mise_version-$target.tar.gz"
  if command -v sha256sum >/dev/null; then
    sum=$(sha256sum "$tgz" | cut -d' ' -f1)
  else
    sum=$(shasum -a 256 "$tgz" | cut -d' ' -f1)
  fi
  if [[ $sum != "$(mise_sha256 "$target")" ]]; then
    rm -f "$tgz"
    echo "The mise download's checksum doesn't match the pinned release." >&2
    exit 1
  fi
  tar -xzf "$tgz" -O mise/bin/mise >"$mise.tmp"
  rm -f "$tgz"
  chmod 755 "$mise.tmp"
  mv "$mise.tmp" "$mise"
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
EXO_MISE="$mise" ./setup-service.sh

echo
echo "Add a repo:    $dir/exo add ~/projects/my-repo"
echo "Open it:       $dir/exo open"
