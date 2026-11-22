#!/usr/bin/env bash
# Verification entry point for af (agent-flow) tasks and acceptance.
#
#   scripts/af-verify.sh go  [go-test-packages...]   # default packages: ./...
#   scripts/af-verify.sh web
#   scripts/af-verify.sh full                         # go + web
#
# Notes for this host (hv4):
# - `go test` must run through the isolated runner at /usr/local/libexec/eenv/go-verify,
#   which executes it in a loopback-only network namespace (the agent sandbox blocks
#   loopback ports used by httptest). Other go subcommands use the real toolchain.
# - The runner sets GOPROXY=off: new module dependencies must already be in the module cache.
# - gofmt and eslint are applied only to files changed against the base branch, because
#   upstream already carries unformatted files and lint errors.
set -euo pipefail

mode="${1:-full}"
shift || true

repo_root="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cd "$repo_root"

go_verify_dir="/usr/local/libexec/eenv/go-verify"
if [[ -x "$go_verify_dir/go" ]]; then
  export PATH="$go_verify_dir:$PATH"
fi
export GOFLAGS="${GOFLAGS:--p=2}"

base_branch="${AF_VERIFY_BASE:-master}"

changed_files() {
  local base
  base="$(git merge-base HEAD "$base_branch" 2>/dev/null || true)"
  {
    if [[ -n "$base" ]]; then
      git diff --name-only --diff-filter=ACMR "$base"
    fi
    git diff --name-only --diff-filter=ACMR
    git ls-files --others --exclude-standard
  } | sort -u
}

ensure_webui_deps() {
  if [[ ! -d webui/node_modules || webui/package-lock.json -nt webui/node_modules/.package-lock.json ]] ||
    { [[ ! -d webui/node_modules/vitest ]] && node -e '
        const { dependencies, devDependencies } = require("./webui/package.json");
        const hasVitest = Object.hasOwn(dependencies ?? {}, "vitest") ||
          Object.hasOwn(devDependencies ?? {}, "vitest");
        process.exit(hasVitest ? 0 : 1);
      '; }; then
    (cd webui && npm ci --no-audit --no-fund)
  fi
}

ensure_webui_dist() {
  # webui/embed.go embeds webui/dist; Go cannot compile without it.
  if [[ ! -f webui/dist/index.html ]]; then
    ensure_webui_deps
    (cd webui && npm run build)
  fi
}

run_go() {
  ensure_webui_dist

  local go_changed
  go_changed="$(changed_files | grep -E '\.go$' || true)"
  if [[ -n "$go_changed" ]]; then
    local unformatted
    # shellcheck disable=SC2086
    unformatted="$(gofmt -l $go_changed || true)"
    if [[ -n "$unformatted" ]]; then
      echo "gofmt: these changed files are not formatted:" >&2
      echo "$unformatted" >&2
      exit 1
    fi
  fi

  go vet ./...
  if [[ $# -gt 0 ]]; then
    go test -count=1 "$@"
  else
    go test -count=1 ./...
  fi
}

run_web() {
  ensure_webui_deps
  local web_changed
  web_changed="$(changed_files | grep -E '^webui/src/.*\.(ts|tsx)$' | sed 's#^webui/##' || true)"
  if [[ -n "$web_changed" ]]; then
    # shellcheck disable=SC2086
    (cd webui && npx eslint $web_changed)
  fi
  if node -e 'process.exit(typeof require("./webui/package.json").scripts?.test === "string" ? 0 : 1)'; then
    (cd webui && npm test)
  fi
  (cd webui && npm run build)
}

case "$mode" in
  go) run_go "$@" ;;
  web) run_web ;;
  full) run_web; run_go ;;
  *) echo "usage: $0 {go [packages...]|web|full}" >&2; exit 2 ;;
esac
