#!/usr/bin/env bash
set -euo pipefail
ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
LP_ENV="${LP_ENV:-$ROOT/.linepilot/env}"
LP_RUNTIME="${LP_RUNTIME:-$ROOT/.linepilot/runtime}"
ADDR="${LINE_PILOT_ADDR:-127.0.0.1:8787}"
PIDFILE="$LP_RUNTIME/linepilot.pid"
LOG="$LP_RUNTIME/server.log"
mkdir -p "$LP_RUNTIME"
if [ -f "$PIDFILE" ]; then
  old="$(cat "$PIDFILE" 2>/dev/null || true)"
  if [ -n "$old" ] && kill -0 "$old" 2>/dev/null; then
    echo "LinePilot already running (pid $old) at http://$ADDR  — use 'make stop' first to restart."
    exit 0
  fi
fi
[ -x "$LP_ENV/bin/linepilot" ] || { echo "Build missing. Run: make build"; exit 1; }
[ -f "$ROOT/frontend/dist/index.html" ] || { echo "Frontend build missing. Run: make build"; exit 1; }
export LINE_PILOT_DB="${LINE_PILOT_DB:-$LP_RUNTIME/linepilot.db}"
export LINE_PILOT_SOLVER_PYTHON="$LP_ENV/venv/bin/python"
export LINE_PILOT_SOLVER_SCRIPT="$ROOT/solver/solver.py"
export LINE_PILOT_BENCHMARK_FILE="$ROOT/fixtures/benchmark/results.json"
export LINE_PILOT_SOLVER_TIME_LIMIT="${LINE_PILOT_SOLVER_TIME_LIMIT:-3}"
export LINE_PILOT_ADDR="$ADDR"
export LINE_PILOT_AGENT_PYTHON="${LINE_PILOT_AGENT_PYTHON:-$LP_ENV/agent-venv/bin/python}"
export LINE_PILOT_AGENT_CHECKPOINT="${LINE_PILOT_AGENT_CHECKPOINT:-$LP_RUNTIME/agent_checkpoints.sqlite}"
export LINE_PILOT_MCP_SERVER="${LINE_PILOT_MCP_SERVER:-$ROOT/agents/mcp_server.mjs}"
if [ "${LINE_PILOT_PREFLIGHT:-1}" != "0" ]; then bash "$ROOT/scripts/preflight_solver.sh"; fi
nohup "$LP_ENV/bin/linepilot" --addr "$ADDR" --db "$LINE_PILOT_DB" --web "$ROOT/frontend/dist" --solver-python "$LINE_PILOT_SOLVER_PYTHON" --solver-script "$LINE_PILOT_SOLVER_SCRIPT" --solve-seconds "$LINE_PILOT_SOLVER_TIME_LIMIT" > "$LOG" 2>&1 &
pid=$!
echo "$pid" > "$PIDFILE"
for i in $(seq 1 120); do
  if curl -fsS --max-time 1 "http://$ADDR/api/health" >/dev/null 2>&1; then
    echo "LinePilot ready: http://$ADDR"
    echo "Business date comes from the seeded scenario, not system time. Stop with: make stop"
    exit 0
  fi
  if ! kill -0 "$pid" 2>/dev/null; then
    echo "LinePilot exited during startup; log tail:"; tail -n 40 "$LOG"; exit 1
  fi
  sleep 0.5
done
echo "LinePilot did not become healthy within 60s; log tail:"; tail -n 60 "$LOG"; exit 1
