#!/usr/bin/env bash
# Warm/verify the local OR-Tools + SimPy solver runtime before first DB seed.
# This does NOT change LINE_PILOT_SOLVER_TIME_LIMIT (default remains 3s). If a
# fresh first seed still hits "seed could not produce a feasible schedule
# candidate", delete only the new empty DB + agent checkpoint and retry once.
set -euo pipefail
ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
LP_ENV="${LP_ENV:-$ROOT/.linepilot/env}"
PY="$LP_ENV/venv/bin/python"
[ -x "$PY" ] || { echo "preflight: missing $PY (run make setup)" >&2; exit 1; }
"$PY" - <<'PY'
import sys, time
t = time.time()
try:
    import simpy
    from ortools.sat.python import cp_model
except Exception as e:
    print("preflight: solver import failed: %r" % (e,), file=sys.stderr); sys.exit(2)
m = cp_model.CpModel(); x = m.NewIntVar(0, 10, "x"); m.Maximize(x)
s = cp_model.CpSolver(); s.parameters.max_time_in_seconds = 1; s.parameters.num_search_workers = 1
st = s.Solve(m)
print("[preflight] ortools=%s simpy=%s tiny_cp_sat=%s elapsed=%.2fs" % (__import__('ortools').__version__, simpy.__version__, s.StatusName(st), time.time()-t))
PY
