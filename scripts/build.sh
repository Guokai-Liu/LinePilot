#!/usr/bin/env bash
set -euo pipefail
ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
LP_ENV="${LP_ENV:-$ROOT/.linepilot/env}"
LP_RUNTIME="${LP_RUNTIME:-$ROOT/.linepilot/runtime}"
export LP_ENV LP_RUNTIME
export PATH="$LP_ENV/venv/bin:$PATH"
export NPM_CONFIG_CACHE="$LP_ENV/npmcache"
export NPM_CONFIG_UPDATE_NOTIFIER=false NO_UPDATE_NOTIFIER=1
export GOPATH="$LP_ENV/go" GOMODCACHE="$LP_ENV/go-mod" GOCACHE="$LP_ENV/go-build" GOTMPDIR="$LP_ENV/go-tmp"
export GOENV=off GOWORK=off GOTOOLCHAIN=local
[ -d "$ROOT/frontend/node_modules" ] && [ -x "$LP_ENV/venv/bin/python" ] || { echo "Dependencies missing. Run: make setup (with LP_ENV/LP_RUNTIME as needed)."; exit 1; }
(cd "$ROOT/frontend" && npm run build)
(cd "$ROOT/backend" && go build -o "$LP_ENV/bin/linepilot" ./cmd/linepilot)
echo "Built $LP_ENV/bin/linepilot and $ROOT/frontend/dist"
