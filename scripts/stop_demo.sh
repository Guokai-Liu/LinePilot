#!/usr/bin/env bash
set -euo pipefail
ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
LP_RUNTIME="${LP_RUNTIME:-$ROOT/.linepilot/runtime}"
PIDFILE="$LP_RUNTIME/linepilot.pid"
if [ ! -f "$PIDFILE" ]; then echo "No LinePilot pidfile at $PIDFILE"; exit 0; fi
pid="$(cat "$PIDFILE" 2>/dev/null || true)"
if [ -z "$pid" ] || ! kill -0 "$pid" 2>/dev/null; then echo "No running LinePilot process for pid ${pid:-?}"; rm -f "$PIDFILE"; exit 0; fi
comm="$(ps -p "$pid" -o command= 2>/dev/null || true)"
case "$comm" in *linepilot*) ;; *) echo "Refusing to signal unrelated pid $pid"; exit 1;; esac
kill "$pid"
for i in $(seq 1 40); do kill -0 "$pid" 2>/dev/null || break; sleep 0.25; done
if kill -0 "$pid" 2>/dev/null; then kill -9 "$pid" || true; fi
rm -f "$PIDFILE"
echo "LinePilot stopped (pid $pid). Data in $LP_RUNTIME remains."
