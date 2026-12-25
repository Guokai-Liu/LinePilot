#!/usr/bin/env bash
set -euo pipefail
ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
LP_ENV="${LP_ENV:-$ROOT/.linepilot/env}"
LP_RUNTIME="${LP_RUNTIME:-$ROOT/.linepilot/runtime}"
mkdir -p "$LP_RUNTIME"
export LINE_PILOT_DB="${LINE_PILOT_DB:-$LP_RUNTIME/linepilot.db}"
export LINE_PILOT_SOLVER_PYTHON="$LP_ENV/venv/bin/python"
export LINE_PILOT_SOLVER_SCRIPT="$ROOT/solver/solver.py"
export LINE_PILOT_BENCHMARK_FILE="$ROOT/fixtures/benchmark/results.json"
export LINE_PILOT_ADDR="${LINE_PILOT_ADDR:-127.0.0.1:8787}"
export LINE_PILOT_AGENT_PYTHON="${LINE_PILOT_AGENT_PYTHON:-$LP_ENV/agent-venv/bin/python}"
export LINE_PILOT_AGENT_CHECKPOINT="${LINE_PILOT_AGENT_CHECKPOINT:-$LP_RUNTIME/agent_checkpoints.sqlite}"
export LINE_PILOT_MCP_SERVER="${LINE_PILOT_MCP_SERVER:-$ROOT/agents/mcp_server.mjs}"
if [ "${LINE_PILOT_PREFLIGHT:-1}" != "0" ]; then bash "$ROOT/scripts/preflight_solver.sh"; fi
exec "$LP_ENV/bin/linepilot" --addr "${LINE_PILOT_ADDR:-127.0.0.1:8787}" --db "$LINE_PILOT_DB" --web "$ROOT/frontend/dist" --solver-python "$LINE_PILOT_SOLVER_PYTHON" --solver-script "$LINE_PILOT_SOLVER_SCRIPT" --solve-seconds "${LINE_PILOT_SOLVER_TIME_LIMIT:-3}"
