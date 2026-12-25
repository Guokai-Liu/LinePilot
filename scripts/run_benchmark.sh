#!/usr/bin/env bash
set -euo pipefail
ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
LP_ENV="${LP_ENV:-$ROOT/.linepilot/env}"
export PATH="$LP_ENV/venv/bin:$PATH"
[ -x "$LP_ENV/venv/bin/python" ] || { echo "Dependencies missing. Run: make setup"; exit 1; }
cd "$ROOT"
"$LP_ENV/venv/bin/python" scripts/run_benchmark.py --time-limit "${LP_BENCHMARK_TIME_LIMIT:-3}" --workers 1 --seed 42
