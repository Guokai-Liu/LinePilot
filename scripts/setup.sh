#!/usr/bin/env bash
set -euo pipefail
ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
LP_ENV="${LP_ENV:-$ROOT/.linepilot/env}"
LP_RUNTIME="${LP_RUNTIME:-$ROOT/.linepilot/runtime}"
export LP_ENV LP_RUNTIME
export PIP_CACHE_DIR="$LP_ENV/pipcache"
export NPM_CONFIG_CACHE="$LP_ENV/npmcache"
export NPM_CONFIG_UPDATE_NOTIFIER=false
export NO_UPDATE_NOTIFIER=1
export GOPATH="$LP_ENV/go"
export GOMODCACHE="$LP_ENV/go-mod"
export GOCACHE="$LP_ENV/go-build"
export GOTMPDIR="$LP_ENV/go-tmp"
export GOENV=off GOWORK=off GOTOOLCHAIN=local
export GOPROXY="${GOPROXY:-https://proxy.golang.org}"
export GOSUMDB="${GOSUMDB:-sum.golang.org}"
mkdir -p "$LP_ENV"/{bin,go,go-mod,go-build,go-tmp,pipcache,npmcache} "$LP_RUNTIME"

command -v go >/dev/null || { echo "Go not found on PATH. Add an existing Go SDK to PATH for this shell and rerun make setup."; exit 1; }
command -v node >/dev/null || { echo "Node.js not found on PATH."; exit 1; }
command -v python3 >/dev/null || { echo "Python 3 not found on PATH."; exit 1; }

if [ ! -x "$LP_ENV/venv/bin/python" ]; then
  python3 -m venv "$LP_ENV/venv"
fi
"$LP_ENV/venv/bin/python" -m pip install --disable-pip-version-check -r "$ROOT/solver/requirements.lock"
if [ ! -x "$LP_ENV/agent-venv/bin/python" ]; then
  python3 -m venv "$LP_ENV/agent-venv"
fi
"$LP_ENV/agent-venv/bin/python" -m pip install --disable-pip-version-check -r "$ROOT/agents/requirements.lock"
(cd "$ROOT/frontend" && npm ci --no-audit --no-fund)
(cd "$ROOT/agents" && npm ci --no-audit --no-fund)
(cd "$ROOT/backend" && go mod download)
echo "LinePilot dependencies installed under $LP_ENV"
