#!/usr/bin/env bash
set -euo pipefail
ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
LP_ENV="${LP_ENV:-$ROOT/.linepilot/env}"
export PATH="$LP_ENV/venv/bin:$PATH"
export GOPATH="$LP_ENV/go" GOMODCACHE="$LP_ENV/go-mod" GOCACHE="$LP_ENV/go-build" GOTMPDIR="$LP_ENV/go-tmp"
export GOENV=off GOWORK=off GOTOOLCHAIN=local
[ -x "$LP_ENV/venv/bin/python" ] || { echo "Dependencies missing. Run: make setup"; exit 1; }
(cd "$ROOT/backend" && go run ./cmd/benchgen --out ../fixtures/benchmark/snapshots --manifest ../fixtures/benchmark/manifest.json --work "$LP_ENV/benchbuild" --solver-python "$LP_ENV/venv/bin/python" --solver-script "$ROOT/solver/solver.py" --seed-solve-seconds 2)
(cd "$ROOT" && "$LP_ENV/venv/bin/python" scripts/run_benchmark.py --time-limit "${LP_BENCHMARK_TIME_LIMIT:-3}" --workers 1 --seed 42)
