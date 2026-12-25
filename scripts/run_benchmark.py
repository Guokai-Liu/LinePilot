#!/usr/bin/env python3
"""Paired synthetic benchmark runner for LinePilot.

Reads fixtures/benchmark/manifest.json, verifies every snapshot SHA-256,
runs FCFS / EDD / SPT / CP-SAT on the same snapshot with fixed settings,
independently checks every returned schedule, computes raw metrics and writes
results.json + results.csv + two local SVG comparison figures.

Usage (from src/):
  python3 scripts/run_benchmark.py --time-limit 3
"""
from __future__ import annotations

import argparse
import csv
import hashlib
import html
import json
import os
import pathlib
import platform
import shutil
import subprocess
import sys
import time
from collections import defaultdict
from datetime import datetime, timezone

HERE = pathlib.Path(__file__).resolve().parent
SRC = HERE.parent
sys.path.insert(0, str(SRC / "solver"))
import solver  # noqa: E402

METHODS = ["fcfs", "edd", "spt", "cpsat"]
METHOD_LABEL = {"fcfs": "FCFS", "edd": "EDD", "spt": "SPT", "cpsat": "CP-SAT"}
SCENARIO_LABEL = {"normal": "正常", "urgent": "急单", "downtime": "停机", "material_delay": "来料延期"}
COLORS = {"fcfs": "#64748b", "edd": "#4a7fbd", "spt": "#2e8b83", "cpsat": "#c08b2f"}


def parse_args():
    ap = argparse.ArgumentParser(description="LinePilot paired benchmark")
    ap.add_argument("--manifest", default=str(SRC / "fixtures" / "benchmark" / "manifest.json"))
    ap.add_argument("--out-json", default=str(SRC / "fixtures" / "benchmark" / "results.json"))
    ap.add_argument("--out-csv", default=str(SRC / "fixtures" / "benchmark" / "results.csv"))
    ap.add_argument("--time-limit", type=int, default=3)
    ap.add_argument("--workers", type=int, default=1)
    ap.add_argument("--seed", type=int, default=42)
    return ap.parse_args()


def sha256_file(path):
    return hashlib.sha256(path.read_bytes()).hexdigest()


def verify_result(snapshot, result):
    """Independent read-only check of a returned assignment against the snapshot.

    This mirrors the key safety checks but is deliberately implemented here
    separately from the solver's internal metric helper.
    """
    tasks = snapshot.get("tasks", [])
    if not result.get("feasible"):
        return (len(result.get("assignments", [])) == 0 or result.get("status") == "HEURISTIC_FAILED", "non-feasible result")
    assignments = result.get("assignments", [])
    by_task = {t["task_id"]: t for t in tasks}
    if len(assignments) != len(tasks):
        return False, "feasible but not all tasks assigned"
    seen = set()
    by_machine = defaultdict(list)
    by_id = {}
    for a in assignments:
        tid = a["task_id"]
        if tid in seen or tid not in by_task:
            return False, "duplicate or unknown task"
        seen.add(tid)
        t = by_task[tid]
        d = t["durations"].get(a["machine_id"])
        if d is None:
            return False, "non-candidate machine"
        if a["end_min"] - a["start_min"] != d:
            return False, "duration mismatch"
        if t.get("locked"):
            if a["machine_id"] != t.get("fixed_machine_id") or a["start_min"] != t.get("fixed_start") or a["end_min"] != t.get("fixed_end"):
                return False, "locked task moved"
        else:
            if a["start_min"] < t.get("min_start", 0) or a["start_min"] < t.get("material_ready_min", 0):
                return False, "starts before release"
            if not any(w[0] <= a["start_min"] and a["end_min"] <= w[1] for w in next(r["windows"] for r in snapshot["resources"] if r["id"] == a["machine_id"])):
                return False, "outside working window"
        by_machine[a["machine_id"]].append((a["start_min"], a["end_min"]))
        by_id[tid] = a
    for m, spans in by_machine.items():
        spans.sort()
        for i in range(1, len(spans)):
            if spans[i][0] < spans[i - 1][1]:
                return False, f"machine overlap on {m}"
    for t in tasks:
        for p in t.get("predecessors", []):
            if by_id[p]["end_min"] > by_id[t["task_id"]]["start_min"]:
                return False, "precedence violation"
    # Recompute objective.
    tasks_by_order = defaultdict(list)
    succ = defaultdict(list)
    for t in tasks:
        tasks_by_order[t["order_id"]].append(t["task_id"])
        for p in t.get("predecessors", []):
            succ[p].append(t["task_id"])
    wtd = 0
    makespan = 0
    on_time = 0
    for o in snapshot.get("orders", []):
        tids = tasks_by_order.get(o["order_id"], [])
        provided = [x for x in o.get("terminal_task_ids", []) if x in by_id]
        terminal = provided or [x for x in tids if not succ.get(x)]
        completion = max((by_id[x]["end_min"] for x in terminal), default=0)
        tard = max(0, completion - o["due_min"])
        wtd += o["weight"] * tard
        if tard == 0:
            on_time += 1
    for a in assignments:
        makespan = max(makespan, a["end_min"])
    m = result.get("metrics", {})
    if m.get("weighted_tardiness") != wtd or m.get("makespan") != makespan or m.get("on_time_orders") != on_time:
        return False, "reported objective does not match independent recomputation"
    return True, ""


def edge_snapshots():
    """Two intentionally tiny cases that separate infeasible from merely late."""
    infeasible = {
        "protocol_version": 1, "instance_id": "edge-infeasible-window", "name": "edge: no feasible window", "horizon_min": 120,
        "orders": [{"order_id": "O1", "due_min": 120, "weight": 1, "terminal_task_ids": ["T1"]}],
        "resources": [{"id": "M1", "name": "M1", "windows": [[0, 60]]}],
        "tasks": [{"task_id": "T1", "order_id": "O1", "work_order_id": "W1", "item_id": "X", "seq": 10, "name": "too long",
                   "candidates": ["M1"], "durations": {"M1": 120}, "predecessors": [], "min_start": 0,
                   "material_ready_min": 0, "material_blocked": False, "due_min": 120, "weight": 1,
                   "queue_position": 1, "locked": False}],
    }
    late = {
        "protocol_version": 1, "instance_id": "edge-late-possible", "name": "edge: feasible but impossible on time", "horizon_min": 480,
        "orders": [{"order_id": "O1", "due_min": 30, "weight": 1, "terminal_task_ids": ["T1"]}],
        "resources": [{"id": "M1", "name": "M1", "windows": [[0, 480]]}],
        "tasks": [{"task_id": "T1", "order_id": "O1", "work_order_id": "W1", "item_id": "X", "seq": 10, "name": "short job",
                   "candidates": ["M1"], "durations": {"M1": 60}, "predecessors": [], "min_start": 0,
                   "material_ready_min": 0, "material_blocked": False, "due_min": 30, "weight": 1,
                   "queue_position": 1, "locked": False}],
    }
    return infeasible, late


def run_edge_cases():
    infeasible, late = edge_snapshots()
    cp_inf = solver.solve_snapshot(infeasible, "cpsat", time_limit_sec=3, workers=1, seed=42)
    heur_inf = solver.solve_snapshot(infeasible, "spt")
    cp_late = solver.solve_snapshot(late, "cpsat", time_limit_sec=3, workers=1, seed=42)
    return [
        {"id": "edge-infeasible-window", "kind": "infeasible", "label": "工作量超出所有可用窗口", "status": cp_inf["status"],
         "feasible": cp_inf["feasible"], "optimal": cp_inf["optimal"], "weighted_tardiness": None, "makespan": None,
         "solve_ms": cp_inf["solve_ms"], "task_count": 1,
         "note": "唯一任务 120 分钟，唯一设备窗口只有 60 分钟。CP-SAT 证明不可行（no_window）；启发式也失败，但失败不等于证明不可行。"},
        {"id": "edge-late-possible", "kind": "possible_but_late", "label": "可排但不可能准时", "status": cp_late["status"],
         "feasible": cp_late["feasible"], "optimal": cp_late["optimal"], "weighted_tardiness": cp_late["metrics"]["weighted_tardiness"],
         "makespan": cp_late["metrics"]["makespan"], "solve_ms": cp_late["solve_ms"], "task_count": 1,
         "note": "任务 60 分钟在 t=0 开工、最早 t=60 完工，但订单交期 t=30，因此可行解存在且最优，加权总拖期恒为 30；这不是不可行。"},
        {"id": "edge-infeasible-heuristic", "kind": "heuristic_failure_note", "label": "启发式失败（与不可行区分）", "status": heur_inf["status"],
         "feasible": heur_inf["feasible"], "optimal": False, "weighted_tardiness": None, "makespan": None,
         "solve_ms": heur_inf["solve_ms"], "task_count": 1,
         "note": "同一不可行输入上，SPT 列表启发式返回 HEURISTIC_FAILED；只有 CP-SAT 的 INFEASIBLE 才是可证明的不可行。"},
    ]


def make_chart(summary, path):
    """Small self-contained grouped bar chart; no fonts or network dependencies."""
    scenarios = [s for s in ["normal", "urgent", "downtime", "material_delay"]]
    data = {(x["scenario"], x["method"]): x for x in summary}
    values = [x.get("avg_weighted_tardiness") or 0 for x in summary]
    maxv = max(1.0, max(values or [0]))
    width, height = 980, 500
    left, top, plot_w, plot_h = 50, 62, 900, 320
    groups = len(scenarios)
    gw = plot_w / groups
    bw = 34
    parts = [f'<svg xmlns="http://www.w3.org/2000/svg" width="{width}" height="{height}" viewBox="0 0 {width} {height}" role="img" aria-label="LinePilot benchmark average weighted tardiness">',
             '<rect width="100%" height="100%" fill="#ffffff"/>',
             '<text x="50" y="28" font-family="Arial, PingFang SC, sans-serif" font-size="18" font-weight="700" fill="#1f2d34">LinePilot 合成对照实验｜平均加权总拖期（越低越好）</text>',
             '<text x="50" y="48" font-family="Arial, PingFang SC, sans-serif" font-size="11" fill="#6f7f86">单位：加权分钟 · 每场景 3 个固定种子 · 仅完整可行结果 · 时间窗：2027-03-01 08:00 (+08:00) 起 14 天</text>']
    # axes/grid
    for i in range(5):
        y = top + plot_h - plot_h * i / 4
        parts.append(f'<line x1="{left}" y1="{y:.1f}" x2="{left + plot_w}" y2="{y:.1f}" stroke="#e6eeec"/>')
        parts.append(f'<text x="{left-8}" y="{y+4:.1f}" text-anchor="end" font-family="Arial" font-size="10" fill="#7f9195">{maxv*i/4:.0f}</text>')
    for gi, sc in enumerate(scenarios):
        gx = left + gi * gw
        parts.append(f'<text x="{gx + gw/2:.1f}" y="{top + plot_h + 24}" text-anchor="middle" font-family="Arial, PingFang SC, sans-serif" font-size="12" fill="#1f2d34">{html.escape(SCENARIO_LABEL[sc])}</text>')
        # bars grouped around centre
        bx0 = gx + gw / 2 - (len(METHODS) * bw + 3 * 8) / 2
        for mi, m in enumerate(METHODS):
            item = data[(sc, m)]
            v = item.get("avg_weighted_tardiness") or 0
            h = plot_h * v / maxv
            bx = bx0 + mi * (bw + 8)
            by = top + plot_h - h
            parts.append(f'<rect x="{bx:.1f}" y="{by:.1f}" width="{bw}" height="{max(h, 2):.1f}" rx="3" fill="{COLORS[m]}"/>')
            if item.get("avg_weighted_tardiness") is not None:
                parts.append(f'<text x="{bx + bw/2:.1f}" y="{by-4:.1f}" text-anchor="middle" font-family="Arial" font-size="10" fill="#1f2d34">{item.get("avg_weighted_tardiness", 0):.1f}</text>')
            parts.append(f'<text x="{bx + bw/2:.1f}" y="{top + plot_h + 40}" text-anchor="middle" font-family="Arial" font-size="9" fill="#6f7f86">n={item.get("n", 0)}</text>')
    # legend
    lx = 300
    for i, m in enumerate(METHODS):
        x = lx + i * 155
        parts.append(f'<rect x="{x}" y="472" width="12" height="12" rx="2" fill="{COLORS[m]}"/>')
        parts.append(f'<text x="{x+18}" y="483" font-family="Arial, PingFang SC, sans-serif" font-size="12" fill="#1f2d34">{METHOD_LABEL[m]}</text>')
    parts.append('</svg>')
    path.write_text("\n".join(parts), encoding="utf-8")


def make_speed_chart(summary, path):
    width, height = 980, 430
    left, top, plot_w, plot_h = 50, 58, 900, 270
    scenarios = ["normal", "urgent", "downtime", "material_delay"]
    data = {(x["scenario"], x["method"]): x for x in summary}
    vals = [x.get("avg_solve_ms") or 0 for x in summary]
    maxv = max(1.0, max(vals or [0]))
    parts = [f'<svg xmlns="http://www.w3.org/2000/svg" width="{width}" height="{height}" viewBox="0 0 {width} {height}" role="img" aria-label="LinePilot benchmark average solve latency">',
             '<rect width="100%" height="100%" fill="#ffffff"/>',
             '<text x="50" y="28" font-family="Arial, PingFang SC, sans-serif" font-size="18" font-weight="700" fill="#1f2d34">平均求解耗时｜规则方法近似 0 ms，CP-SAT 有预算与证明成本（越低越快）</text>',
             '<text x="50" y="48" font-family="Arial, PingFang SC, sans-serif" font-size="11" fill="#6f7f86">单位：毫秒 · workers=1 · time_limit 固定 · 每场景 3 个固定种子</text>']
    for i in range(5):
        y = top + plot_h - plot_h * i / 4
        parts.append(f'<line x1="{left}" y1="{y:.1f}" x2="{left+plot_w}" y2="{y:.1f}" stroke="#e6eeec"/>')
        parts.append(f'<text x="{left-8}" y="{y+4:.1f}" text-anchor="end" font-family="Arial" font-size="10" fill="#7f9195">{maxv*i/4:.0f}</text>')
    gw = plot_w / len(scenarios); bw = 34
    for gi, sc in enumerate(scenarios):
        gx = left + gi * gw
        parts.append(f'<text x="{gx+gw/2:.1f}" y="{top+plot_h+24}" text-anchor="middle" font-family="Arial, PingFang SC, sans-serif" font-size="12" fill="#1f2d34">{SCENARIO_LABEL[sc]}</text>')
        bx0 = gx + gw/2 - (len(METHODS)*bw + 3*8)/2
        for mi, m in enumerate(METHODS):
            item = data[(sc, m)]
            v = item.get("avg_solve_ms") or 0
            h = plot_h * v / maxv
            bx = bx0 + mi*(bw+8); by = top + plot_h - max(h,1)
            parts.append(f'<rect x="{bx:.1f}" y="{by:.1f}" width="{bw}" height="{max(h,1):.1f}" rx="3" fill="{COLORS[m]}"/>')
            parts.append(f'<text x="{bx+bw/2:.1f}" y="{by-4:.1f}" text-anchor="middle" font-family="Arial" font-size="9" fill="#1f2d34">{v:.0f}</text>')
    lx=300
    for i,m in enumerate(METHODS):
        x=lx+i*155
        parts.append(f'<rect x="{x}" y="402" width="12" height="12" rx="2" fill="{COLORS[m]}"/>')
        parts.append(f'<text x="{x+18}" y="413" font-family="Arial, PingFang SC, sans-serif" font-size="12" fill="#1f2d34">{METHOD_LABEL[m]}</text>')
    parts.append('</svg>')
    path.write_text("\n".join(parts), encoding="utf-8")


def main():
    args = parse_args()
    manifest_path = pathlib.Path(args.manifest).resolve()
    bench_dir = manifest_path.parent
    manifest = json.loads(manifest_path.read_text(encoding="utf-8"))
    rows = []
    snapshot_meta = []
    started = datetime.now(timezone.utc).isoformat()

    for entry in manifest["snapshots"]:
        snap_path = bench_dir / entry["file"]
        raw = snap_path.read_bytes()
        if hashlib.sha256(raw).hexdigest() != entry["sha256"]:
            raise SystemExit(f"SHA256 mismatch for {snap_path}")
        snapshot = json.loads(raw)
        instance_results = []
        for method in METHODS:
            t0 = time.perf_counter()
            result = solver.solve_snapshot(snapshot, method, time_limit_sec=args.time_limit, workers=args.workers, seed=args.seed)
            elapsed_ms = int(round((time.perf_counter() - t0) * 1000))
            ok, why = verify_result(snapshot, result)
            instance_results.append((method, result, elapsed_ms, ok, why))
        # changed tasks relative to FCFS; only where both sides give complete feasible assignments.
        fcfs_result = next(r for m, r, _, _, _ in instance_results if m == "fcfs")
        fcfs_by = {a["task_id"]: a for a in fcfs_result.get("assignments", [])} if fcfs_result.get("feasible") else {}
        feasible_rows = []
        for method, result, elapsed_ms, ok, why in instance_results:
            if result.get("feasible"):
                feasible_rows.append((method, result))
        best_wtd = min((r["metrics"]["weighted_tardiness"] for _, r in feasible_rows), default=None)
        for method, result, elapsed_ms, ok, why in instance_results:
            changed = None
            if result.get("feasible") and fcfs_result.get("feasible") and len(fcfs_by) == len(result["assignments"]):
                cur = {a["task_id"]: a for a in result["assignments"]}
                changed = sum(1 for tid, a in cur.items() if tid not in fcfs_by or (a["machine_id"], a["start_min"], a["end_min"]) != (fcfs_by[tid]["machine_id"], fcfs_by[tid]["start_min"], fcfs_by[tid]["end_min"]))
            if method == "fcfs" and result.get("feasible"):
                changed = 0
            gap = None
            if result.get("feasible") and best_wtd is not None and best_wtd > 0:
                gap = round((result["metrics"]["weighted_tardiness"] - best_wtd) * 100.0 / best_wtd, 3)
            feasible = bool(result.get("feasible"))
            orders = len(snapshot.get("orders", []))
            tasks = len(snapshot.get("tasks", []))
            rows.append({
                "instance_id": entry["instance_id"], "scenario": entry["scenario"], "seed": entry["seed"], "method": method,
                "orders": orders, "tasks": tasks, "total_tasks": tasks, "scheduled_tasks": result.get("metrics", {}).get("scheduled_tasks", 0),
                "complete": feasible and result.get("metrics", {}).get("scheduled_tasks") == tasks,
                "feasible": feasible, "optimal": bool(result.get("optimal")), "status": result.get("status"),
                "solve_ms": elapsed_ms, "weighted_tardiness": result.get("metrics", {}).get("weighted_tardiness") if feasible else None,
                "makespan": result.get("metrics", {}).get("makespan") if feasible else None,
                "on_time_orders": result.get("metrics", {}).get("on_time_orders") if feasible else None,
                "total_orders": len(snapshot.get("orders", [])),
                "tardiness_orders": result.get("metrics", {}).get("tardiness_orders") if feasible else None,
                "changed_tasks": changed, "gap_pct": gap,
                "time_limit_sec": args.time_limit, "workers": args.workers, "random_seed": args.seed,
                "verified": bool(ok), "verify_note": why if not ok else "",
            })
            if not ok:
                print(f"VALIDATION FAILED {entry['instance_id']} {method}: {why}", file=sys.stderr)
        snapshot_meta.append({"instance_id": entry["instance_id"], "scenario": entry["scenario"], "seed": entry["seed"],
                              "orders": len(snapshot.get("orders", [])), "tasks": len(snapshot.get("tasks", [])),
                              "locked_tasks": entry.get("locked_tasks", 0), "locked_signature": entry.get("locked_signature", ""),
                              "file": entry["file"], "sha256": entry["sha256"], "horizon_min": snapshot.get("horizon_min"),
                              "time_origin": snapshot.get("time_origin"), "perturbation": entry.get("perturbation", {})})
        print(f"{entry['instance_id']}: " + " | ".join(f"{m} {r.get('status')} wtd={r.get('metrics', {}).get('weighted_tardiness') if r.get('feasible') else '-'}" for m, r, _, _, _ in instance_results))

    summary = []
    for sc in ["normal", "urgent", "downtime", "material_delay"]:
        for m in METHODS:
            sub = [r for r in rows if r["scenario"] == sc and r["method"] == m]
            feas = [r for r in sub if r["feasible"]]
            summary.append({
                "scenario": sc, "scenario_label": SCENARIO_LABEL[sc], "method": m, "n": len(sub), "feasible_n": len(feas),
                "complete_n": sum(1 for r in sub if r["complete"]), "optimal_n": sum(1 for r in sub if r["optimal"]),
                "avg_weighted_tardiness": (sum(r["weighted_tardiness"] for r in feas) / len(feas)) if feas else None,
                "avg_makespan": (sum(r["makespan"] for r in feas) / len(feas)) if feas else None,
                "avg_solve_ms": (sum(r["solve_ms"] for r in sub) / len(sub)) if sub else None,
                "avg_on_time_orders": (sum(r["on_time_orders"] for r in feas) / len(feas)) if feas else None,
            })

    # Paired comparisons vs CP-SAT (on instances where both produce complete feasible solutions).
    comparisons = []
    for sc in ["normal", "urgent", "downtime", "material_delay"]:
        for m in ["fcfs", "edd", "spt"]:
            pairs = []
            for inst in sorted(set(r["instance_id"] for r in rows)):
                a = next((r for r in rows if r["instance_id"] == inst and r["method"] == m), None)
                b = next((r for r in rows if r["instance_id"] == inst and r["method"] == "cpsat"), None)
                if a and b and a["feasible"] and b["feasible"] and a["weighted_tardiness"] is not None and b["weighted_tardiness"] is not None and a["scenario"] == sc:
                    pairs.append((a["weighted_tardiness"], b["weighted_tardiness"]))
            if pairs:
                comparisons.append({"scenario": sc, "method": m, "vs": "cpsat", "n": len(pairs),
                                    "wins": sum(1 for a, b in pairs if a < b), "ties": sum(1 for a, b in pairs if a == b),
                                    "losses": sum(1 for a, b in pairs if a > b),
                                    "avg_delta_weighted_tardiness": round(sum(a - b for a, b in pairs) / len(pairs), 3)})

    # Edge cases: infeasible and feasible-but-cannot-be-on-time.
    edge_cases = run_edge_cases()
    go_version = "unrecorded"
    try:
        p = subprocess.run(["go", "version"], capture_output=True, text=True, timeout=5)
        if p.returncode == 0:
            go_version = p.stdout.strip()
    except Exception:
        pass
    meta = {
        "generated_at": datetime.now(timezone.utc).isoformat(),
        "started_at": started,
        "hardware": f"{platform.system()} {platform.release()} {platform.machine()}",
        "os": platform.platform(),
        "python_version": platform.python_version(),
        "ortools_version": solver.ORTOOLS_VERSION,
        "go_version": go_version,
        "solver_budget_sec": args.time_limit, "workers": args.workers, "random_seed": args.seed,
        "total_instances": len(manifest["snapshots"]), "total_rows": len(rows), "methods": METHODS,
        "time_unit": "minute", "time_window": "snapshot horizon; 2027-03-01 08:00 +08:00 origin (fictional fixed business date)",
        "note": "Synthetic paired benchmark. All results included; not a factory claim. CP-SAT optimality is only relative to the snapshot model, budget, workers and seed.",
        "manifest": "fixtures/benchmark/manifest.json", "snapshot_sha256_verified": True,
        "protocol_version": solver.PROTOCOL_VERSION,
    }
    data = {"meta": meta, "rows": rows, "summary": summary, "comparisons": comparisons,
            "edge_cases": edge_cases, "snapshots": snapshot_meta}

    out_json = pathlib.Path(args.out_json).resolve()
    out_csv = pathlib.Path(args.out_csv).resolve()
    out_json.write_text(json.dumps(data, ensure_ascii=False, indent=2) + "\n", encoding="utf-8")
    csv_fields = ["instance_id", "scenario", "seed", "method", "orders", "tasks", "complete", "feasible", "optimal", "status",
                  "solve_ms", "weighted_tardiness", "makespan", "on_time_orders", "total_orders", "tardiness_orders",
                  "scheduled_tasks", "changed_tasks", "gap_pct", "time_limit_sec", "workers", "random_seed", "verified", "verify_note"]
    with out_csv.open("w", encoding="utf-8-sig", newline="") as fh:
        w = csv.DictWriter(fh, fieldnames=csv_fields)
        w.writeheader()
        for r in rows:
            w.writerow({k: ("" if r.get(k) is None else r.get(k)) for k in csv_fields})
    make_chart(summary, bench_dir / "chart-tardiness.svg")
    make_speed_chart(summary, bench_dir / "chart-solve-time.svg")
    print(f"wrote {len(rows)} rows, {len(summary)} summaries, {len(edge_cases)} edge records")
    print("comparisons:", json.dumps(comparisons, ensure_ascii=False))
    print("edge cases:", [(e["id"], e["status"], e["feasible"]) for e in edge_cases])
    print("json:", out_json)
    print("csv:", out_csv)


if __name__ == "__main__":
    main()
