#!/usr/bin/env bash
set -euo pipefail
ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
LP_ENV="${LP_ENV:-$ROOT/.linepilot/env}"
LP_RUNTIME="${LP_RUNTIME:-$ROOT/.linepilot/runtime}"
export PATH="$LP_ENV/venv/bin:$PATH"
export GOPATH="$LP_ENV/go" GOMODCACHE="$LP_ENV/go-mod" GOCACHE="$LP_ENV/go-build" GOTMPDIR="$LP_ENV/go-tmp"
export GOENV=off GOWORK=off GOTOOLCHAIN=local
export NPM_CONFIG_CACHE="$LP_ENV/npmcache" NPM_CONFIG_UPDATE_NOTIFIER=false NO_UPDATE_NOTIFIER=1
[ -d "$ROOT/frontend/node_modules" ] && [ -x "$LP_ENV/venv/bin/python" ] && [ -x "$LP_ENV/agent-venv/bin/python" ] && [ -d "$ROOT/agents/node_modules" ] || { echo "Dependencies missing. Run: make setup"; exit 1; }
echo "== Go tests =="; (cd "$ROOT/backend" && go test ./...)
echo "== Go vet =="; (cd "$ROOT/backend" && go vet ./...)
echo "== Python solver tests =="; (cd "$ROOT/solver" && "$LP_ENV/venv/bin/python" -m unittest discover -s tests -v)
echo "== Manufacturing engine syntax =="; "$LP_ENV/venv/bin/python" -m py_compile "$ROOT/solver/manufacturing_engine.py"
echo "== Agent workflow syntax =="; "$LP_ENV/agent-venv/bin/python" -m py_compile "$ROOT/agents/workflow.py"
echo "== MCP server/client syntax =="; node --check "$ROOT/agents/mcp_server.mjs" && node --check "$ROOT/agents/mcp_bridge.mjs"
echo "== Frontend typecheck + production build =="; (cd "$ROOT/frontend" && npm run build)
echo "All local checks passed."
