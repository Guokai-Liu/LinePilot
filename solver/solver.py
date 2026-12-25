#!/usr/bin/env python3
"""LinePilot finite-capacity scheduler.

Reads one versioned JSON snapshot from stdin, writes one JSON result to stdout.
stderr is reserved for concise diagnostics. The process never opens the app
database, the network, or a clock-dependent business input.

Scheduling model (protocol version 1):
  * integer minutes relative to snapshot.time_origin, horizon_min inclusive
  * non-preemptive, whole-batch operations
  * each unlocked task chooses one candidate machine and one machine working
    window [start, end) and must fit fully inside it
  * machine no-overlap, task precedence, material_ready_min, min_start
  * locked/executed operations are fixed at their supplied machine and interval
  * objective: lexicographic (weighted total tardiness, makespan)
  * order completion = latest terminal operation end for that order

No external clock, random data, network or database is used.
"""
from __future__ import annotations

import argparse
import json
import sys
import time
import traceback
from collections import defaultdict

try:
    from ortools.sat.python import cp_model
    from ortools import __version__ as ORTOOLS_VERSION
except Exception as exc:  # pragma: no cover - exercised by missing dependency path
    cp_model = None
    ORTOOLS_VERSION = "unavailable"
    IMPORT_ERROR = str(exc)
else:
    IMPORT_ERROR = ""

PROTOCOL_VERSION = 1


class SolverError(Exception):
    """Invalid snapshot or internal model error. Returned as structured ERROR."""


def _int_list(value, name):
    if not isinstance(value, list) or any(isinstance(x, bool) or not isinstance(x, int) for x in value):
        raise SolverError(f"{name} must be a list of integers")
    return value


def validate_snapshot(snapshot):
    if not isinstance(snapshot, dict):
        raise SolverError("snapshot must be an object")
    if snapshot.get("protocol_version") != PROTOCOL_VERSION:
        raise SolverError("unsupported snapshot protocol_version")
    horizon = snapshot.get("horizon_min")
    if isinstance(horizon, bool) or not isinstance(horizon, int) or horizon <= 0:
        raise SolverError("horizon_min must be a positive integer")
    tasks = snapshot.get("tasks")
    resources = snapshot.get("resources")
    orders = snapshot.get("orders")
    if not isinstance(tasks, list) or not isinstance(resources, list) or not isinstance(orders, list):
        raise SolverError("tasks, resources and orders must be lists")
    task_ids = set()
    task_by_id = {}
    for t in tasks:
        if not isinstance(t, dict):
            raise SolverError("task must be an object")
        tid = t.get("task_id")
        if not isinstance(tid, str) or not tid or tid in task_ids:
            raise SolverError("task_id missing or duplicated")
        task_ids.add(tid)
        task_by_id[tid] = t
        candidates = t.get("candidates")
        durations = t.get("durations")
        if not isinstance(candidates, list) or not candidates or not all(isinstance(m, str) for m in candidates):
            raise SolverError(f"task {tid}: candidates invalid")
        if not isinstance(durations, dict):
            raise SolverError(f"task {tid}: durations invalid")
        for m in candidates:
            d = durations.get(m)
            if isinstance(d, bool) or not isinstance(d, int) or d <= 0:
                raise SolverError(f"task {tid}: invalid duration for {m}")
        if t.get("material_blocked"):
            continue
        ms = t.get("min_start", 0)
        if isinstance(ms, bool) or not isinstance(ms, int):
            raise SolverError(f"task {tid}: min_start must be int")
        ready = t.get("material_ready_min", ms)
        if isinstance(ready, bool) or not isinstance(ready, int):
            raise SolverError(f"task {tid}: material_ready_min must be int")
        fixed = bool(t.get("locked"))
        if fixed:
            fs, fe = t.get("fixed_start"), t.get("fixed_end")
            if not isinstance(fs, int) or not isinstance(fe, int) or fe <= fs:
                raise SolverError(f"task {tid}: locked task needs fixed_start/fixed_end")
            fm = t.get("fixed_machine_id")
            if not isinstance(fm, str) or fm not in candidates:
                raise SolverError(f"task {tid}: locked machine missing from candidates")
    resource_by_id = {}
    for r in resources:
        rid = r.get("id") if isinstance(r, dict) else None
        if not isinstance(rid, str) or not rid or rid in resource_by_id:
            raise SolverError("resource id missing or duplicated")
        windows = r.get("windows", [])
        parsed = []
        last_end = -1
        for pair in windows:
            if not isinstance(pair, list) or len(pair) != 2 or any(isinstance(x, bool) or not isinstance(x, int) for x in pair):
                raise SolverError(f"resource {rid}: invalid working window")
            a, b = pair
            if b <= a or a < last_end:
                raise SolverError(f"resource {rid}: windows must be sorted and non-overlapping")
            parsed.append((a, b))
            last_end = b
        resource_by_id[rid] = parsed
    for t in tasks:
        for m in t.get("candidates", []):
            if m not in resource_by_id:
                raise SolverError(f"task {t.get('task_id')}: unknown machine {m}")
        for pred in t.get("predecessors", []):
            if pred not in task_by_id:
                raise SolverError(f"task {t.get('task_id')}: unknown predecessor {pred}")
    # Cycle detection on the precedence graph.
    visiting, visited = set(), set()

    def visit(tid):
        if tid in visiting:
            raise SolverError("precedence graph contains a cycle")
        if tid in visited:
            return
        visiting.add(tid)
        for pred in task_by_id[tid].get("predecessors", []):
            visit(pred)
        visiting.remove(tid)
        visited.add(tid)

    for tid in task_by_id:
        visit(tid)
    order_ids = set()
    for o in orders:
        oid = o.get("order_id")
        if not isinstance(oid, str) or not oid or oid in order_ids:
            raise SolverError("order_id missing or duplicated")
        order_ids.add(oid)
        for key in ("due_min", "weight"):
            if isinstance(o.get(key), bool) or not isinstance(o.get(key), int):
                raise SolverError(f"order {oid}: {key} must be int")
        if o["weight"] <= 0:
            raise SolverError(f"order {oid}: weight must be positive")
    for t in tasks:
        if t.get("order_id") and t["order_id"] not in order_ids:
            raise SolverError(f"task {t.get('task_id')}: order not in snapshot")
    return task_by_id, resource_by_id, horizon


def _task_available(task):
    if task.get("material_blocked"):
        return False
    return task.get("material_ready_min", task.get("min_start", 0)) <= 10**15


def _compute_order_metrics(snapshot, assignments):
    task_by_id = {t["task_id"]: t for t in snapshot.get("tasks", [])}
    succ = defaultdict(list)
    by_order = defaultdict(list)
    for t in snapshot.get("tasks", []):
        by_order[t.get("order_id")].append(t["task_id"])
        for p in t.get("predecessors", []):
            succ[p].append(t["task_id"])
    end_by_task = {a["task_id"]: a["end_min"] for a in assignments}
    order_rows = []
    weighted_total = 0
    on_time = 0
    late_count = 0
    total_orders = 0
    for o in snapshot.get("orders", []):
        oid = o["order_id"]
        tids = by_order.get(oid, [])
        if not tids:
            # Orders without a task are not treated as completed for this snapshot.
            continue
        total_orders += 1
        provided = o.get("terminal_task_ids") or []
        terminal = [tid for tid in provided if tid in tids]
        if not terminal:
            # Fallback: tasks with no successor at all. When an order's last
            # operation feeds another order, the snapshot normally supplies
            # explicit terminal ids so each order's own final operation is used.
            terminal = [tid for tid in tids if not succ.get(tid)]
        if not terminal:
            terminal = tids
        completion = max(end_by_task.get(tid, 0) for tid in terminal)
        tard = max(0, completion - o["due_min"])
        weighted_total += o["weight"] * tard
        if tard == 0:
            on_time += 1
        else:
            late_count += 1
        order_rows.append({
            "order_id": oid,
            "completion_min": completion,
            "due_min": o["due_min"],
            "weight": o["weight"],
            "tardiness_min": tard,
        })
    makespan = max([a["end_min"] for a in assignments] or [0])
    scheduled_tasks = len(assignments)
    total_tasks = len(snapshot.get("tasks", []))
    complete = scheduled_tasks == total_tasks
    return {
        "weighted_tardiness": weighted_total if complete else None,
        "makespan": makespan if complete else None,
        "on_time_orders": on_time if complete else None,
        "total_orders": total_orders,
        "tardiness_orders": late_count if complete else None,
        "total_tasks": total_tasks,
        "scheduled_tasks": scheduled_tasks,
    }, order_rows


def _free_start(lower, duration, windows, busy, horizon):
    """Earliest start for one non-preemptive task on one machine."""
    for ws, we in windows:
        if ws >= horizon:
            break
        end_limit = min(we, horizon)
        if end_limit - ws < duration:
            continue
        s = max(lower, ws)
        if s + duration > end_limit:
            continue
        # Advance past fixed and already scheduled intervals until a gap fits.
        while True:
            conflict = None
            for bs, be in busy:
                if be <= s:
                    continue
                if bs >= s + duration:
                    break
                conflict = (bs, be)
                break
            if conflict is None:
                if s + duration <= end_limit:
                    return s
                break
            s = max(s, conflict[1])
            if s + duration > end_limit:
                break
    return None


def _heuristic(snapshot, method):
    task_by_id, resource_by_id, horizon = validate_snapshot(snapshot)
    tasks = snapshot["tasks"]
    if not tasks:
        metrics, orders = _compute_order_metrics(snapshot, [])
        return _result(snapshot, method, "FEASIBLE", True, False, [], metrics, orders, 0, 0, "heuristic", {}, [])
    blocked = [t["task_id"] for t in tasks if t.get("material_blocked")]
    if blocked:
        return _failure(snapshot, method, "HEURISTIC_FAILED", "blocked_material", "material_blocked tasks: " + ",".join(blocked))
    busy = defaultdict(list)
    machine_floor = defaultdict(int)
    assignments = []
    scheduled = set()
    successors = defaultdict(list)
    for t in tasks:
        for p in t.get("predecessors", []):
            successors[p].append(t["task_id"])
    for t in tasks:
        if t.get("locked"):
            assignments.append({
                "task_id": t["task_id"],
                "machine_id": t["fixed_machine_id"],
                "start_min": t["fixed_start"],
                "end_min": t["fixed_end"],
            })
            busy[t["fixed_machine_id"]].append((t["fixed_start"], t["fixed_end"]))
            scheduled.add(t["task_id"])
    for m in busy:
        busy[m].sort()
    assign_by_id = {a["task_id"]: a for a in assignments}

    def priority(t):
        dur = min(t["durations"][m] for m in t["candidates"])
        common = (t["due_min"], -t["weight"], t.get("queue_position", 0), t.get("seq", 0), t["task_id"])
        if method == "fcfs":
            return (t.get("queue_position", 0), t.get("seq", 0), t["task_id"])
        if method == "edd":
            return common
        if method == "spt":
            return (dur,)+common
        raise SolverError("unknown heuristic: " + str(method))

    remaining = {t["task_id"] for t in tasks if not t.get("locked")}
    while remaining:
        eligible = []
        for tid in remaining:
            t = task_by_id[tid]
            if all(p in scheduled for p in t.get("predecessors", [])):
                eligible.append(t)
        if not eligible:
            return _failure(snapshot, method, "HEURISTIC_FAILED", "precedence_deadlock", "no eligible task; precedence graph cannot be dispatched", assignments)
        t = min(eligible, key=priority)
        lower = max(0, t.get("min_start", 0), t.get("material_ready_min", t.get("min_start", 0)))
        for p in t.get("predecessors", []):
            a = next((x for x in assignments if x["task_id"] == p), None)
            if a:
                lower = max(lower, a["end_min"])
        # A locked/fixed successor may already occupy a time earlier than the
        # heuristic's natural dispatch sequence. Every predecessor must finish
        # before that fixed start as well; otherwise a valid-looking list
        # schedule would violate precedence and the Go validator would reject it.
        upper = horizon
        for succ in successors.get(t["task_id"], []):
            if succ in scheduled and succ in assign_by_id:
                upper = min(upper, assign_by_id[succ]["start_min"])
        best = None
        for m in sorted(t["candidates"]):
            dur = t["durations"][m]
            # Serial list scheduling in the chosen dispatch order: do not
            # backfill a later-priority task into an idle gap ahead of an
            # already dispatched task on the same machine. This is why the
            # single-machine EDD/SPT acceptance order is stable.
            m_lower = max(lower, machine_floor[m])
            if m_lower + dur > upper:
                continue
            s = _free_start(m_lower, dur, resource_by_id[m], busy[m], upper)
            if s is None:
                continue
            cand = (s + dur, s, m)
            if best is None or cand < best:
                best = cand
        if best is None:
            remaining_ids = sorted(remaining)
            return _failure(snapshot, method, "HEURISTIC_FAILED", "no_feasible_slot",
                            "no feasible machine/window slot within horizon; unscheduled: " + ",".join(remaining_ids), assignments)
        end, start, machine = best
        a = {"task_id": t["task_id"], "machine_id": machine, "start_min": start, "end_min": end}
        assignments.append(a)
        assign_by_id[t["task_id"]] = a
        scheduled.add(t["task_id"])
        remaining.remove(t["task_id"])
        busy[machine].append((start, end))
        busy[machine].sort()
        machine_floor[machine] = max(machine_floor[machine], end)
    metrics, orders = _compute_order_metrics(snapshot, assignments)
    solve_ms = 0
    return _result(snapshot, method, "FEASIBLE", True, False, assignments, metrics, orders,
                   solve_ms, 0, "deterministic list heuristic", {"heuristic_order": method}, [])


def _no_window_reason(snapshot, task_by_id, resource_by_id, horizon):
    for t in snapshot["tasks"]:
        if t.get("locked") or t.get("material_blocked"):
            continue
        lower = max(0, t.get("min_start", 0), t.get("material_ready_min", 0))
        feasible = False
        for m in t["candidates"]:
            d = t["durations"][m]
            for ws, we in resource_by_id[m]:
                s = max(lower, ws)
                if s + d <= min(we, horizon):
                    feasible = True
                    break
            if feasible:
                break
        if not feasible:
            return t["task_id"], "no working window can fit task inside horizon"
    return None


def _cpsat(snapshot, time_limit_sec=5, workers=1, seed=42):
    if cp_model is None:
        raise SolverError("OR-Tools import failed: " + IMPORT_ERROR)
    task_by_id, resource_by_id, horizon = validate_snapshot(snapshot)
    start_wall = time.monotonic()
    tasks = snapshot["tasks"]
    options = {"workers": int(workers), "seed": int(seed), "time_limit_sec": int(time_limit_sec)}
    if not tasks:
        metrics, orders = _compute_order_metrics(snapshot, [])
        return _result(snapshot, "cpsat", "OPTIMAL", True, True, [], metrics, orders, 0, 0,
                       "OR-Tools CP-SAT", {"version": ORTOOLS_VERSION, **options}, [])
    blocked = [t["task_id"] for t in tasks if t.get("material_blocked")]
    if blocked:
        return _failure(snapshot, "cpsat", "INFEASIBLE", "material_blocked",
                        "task material is not allocatable within the horizon: " + ",".join(blocked), [], options)
    bad = _no_window_reason(snapshot, task_by_id, resource_by_id, horizon)
    if bad:
        tid, why = bad
        return _failure(snapshot, "cpsat", "INFEASIBLE", "no_window", f"{tid}: {why}", [], options)
    model = cp_model.CpModel()
    starts, ends = {}, {}
    intervals_by_machine = defaultdict(list)
    presence_by_task = {}
    for t in tasks:
        tid = t["task_id"]
        if t.get("locked"):
            fs, fe = int(t["fixed_start"]), int(t["fixed_end"])
            starts[tid] = model.NewConstant(fs)
            ends[tid] = model.NewConstant(fe)
            m = t["fixed_machine_id"]
            iv = model.NewIntervalVar(fs, fe - fs, fe, f"fixed_{tid}")
            intervals_by_machine[m].append(iv)
            continue
        lo = max(0, int(t.get("min_start", 0)), int(t.get("material_ready_min", t.get("min_start", 0))))
        if lo > horizon:
            return _failure(snapshot, "cpsat", "INFEASIBLE", "task_after_horizon",
                            f"{tid}: minimum start {lo} exceeds horizon {horizon}", [], options)
        s = model.NewIntVar(lo, horizon, f"s_{tid}")
        e = model.NewIntVar(lo, horizon, f"e_{tid}")
        starts[tid], ends[tid] = s, e
        opts = []
        for m in sorted(t["candidates"]):
            d = int(t["durations"][m])
            for idx, (ws, we) in enumerate(resource_by_id[m]):
                if we <= lo or ws >= horizon:
                    continue
                lo_here = max(lo, ws)
                hi_here = min(we, horizon) - d
                if hi_here < lo_here:
                    continue
                p = model.NewBoolVar(f"p_{tid}_{m}_{idx}")
                iv = model.NewOptionalIntervalVar(s, d, e, p, f"op_{tid}_{m}_{idx}")
                model.Add(s >= ws).OnlyEnforceIf(p)
                model.Add(s <= hi_here).OnlyEnforceIf(p)
                # The optional interval already enforces e = s + d when present.
                intervals_by_machine[m].append(iv)
                opts.append(p)
                presence_by_task.setdefault(tid, {})[(m, idx)] = p
        if not opts:
            return _failure(snapshot, "cpsat", "INFEASIBLE", "no_option",
                            f"{tid}: no candidate machine/window option inside horizon", [], options)
        model.Add(sum(opts) == 1)
    for m, intervals in intervals_by_machine.items():
        model.AddNoOverlap(intervals)
    for t in tasks:
        for p in t.get("predecessors", []):
            model.Add(ends[p] <= starts[t["task_id"]])
    # Order completion = max terminal task end for that order.
    due_by_order = {o["order_id"]: o for o in snapshot["orders"]}
    task_ids_by_order = defaultdict(list)
    for t in tasks:
        task_ids_by_order[t.get("order_id")].append(t["task_id"])
    successors = defaultdict(list)
    for t in tasks:
        for p in t.get("predecessors", []):
            successors[p].append(t["task_id"])
    tard_terms = []
    # First solve confirms weighted tardiness optimum, then makespan within that
    # objective is optimized by the lexicographic scalarization (H+1 makespan
    # always smaller than one weighted tardiness minute).
    for o in snapshot["orders"]:
        oid = o["order_id"]
        tids = task_ids_by_order.get(oid, [])
        if not tids:
            continue
        provided = o.get("terminal_task_ids") or []
        terminal = [tid for tid in provided if tid in tids]
        if not terminal:
            terminal = [tid for tid in tids if not successors.get(tid)]
        if not terminal:
            terminal = tids
        comp = model.NewIntVar(0, horizon, f"completion_{oid}")
        model.AddMaxEquality(comp, [ends[tid] for tid in terminal])
        tard = model.NewIntVar(0, max(0, horizon - o["due_min"]) + 1, f"tard_{oid}")
        model.Add(tard >= comp - o["due_min"])
        tard_terms.append((o, tard))
    makespan = model.NewIntVar(0, horizon, "makespan")
    model.AddMaxEquality(makespan, [ends[t["task_id"]] for t in tasks])
    wtd = sum(o["weight"] * tard for o, tard in tard_terms)
    # H+1 coefficient: one tardiness minute outranks any makespan difference.
    model.Minimize(wtd * (horizon + 1) + makespan)
    solver = cp_model.CpSolver()
    solver.parameters.max_time_in_seconds = max(0.01, float(time_limit_sec))
    solver.parameters.num_search_workers = max(1, int(workers))
    solver.parameters.random_seed = int(seed)
    solver.parameters.log_search_progress = False
    status = solver.Solve(model)
    status_name = solver.StatusName(status)
    elapsed_ms = int((time.monotonic() - start_wall) * 1000)
    if status_name == "OPTIMAL":
        feasible, optimal, out_status = True, True, "OPTIMAL"
    elif status_name == "FEASIBLE":
        feasible, optimal, out_status = True, False, "FEASIBLE"
    elif status_name == "INFEASIBLE":
        return _failure(snapshot, "cpsat", "INFEASIBLE", "model_infeasible",
                        "CP-SAT proved the scheduling model infeasible", [], options, elapsed_ms)
    elif status_name in ("UNKNOWN", "MODEL_INVALID"):
        if status_name == "UNKNOWN":
            out_status = "TIMEOUT_NO_SOLUTION"
            return _failure(snapshot, "cpsat", out_status, "timeout_no_solution",
                            "CP-SAT did not find a feasible solution within the time budget", [], options, elapsed_ms)
        return _failure(snapshot, "cpsat", "ERROR", "model_invalid",
                        "CP-SAT model invalid: " + solver.ResponseProto().ToString()[:500], [], options, elapsed_ms)
    else:
        return _failure(snapshot, "cpsat", "ERROR", "unexpected_status", "CP-SAT returned " + status_name, [], options, elapsed_ms)
    assignments = []
    for t in tasks:
        tid = t["task_id"]
        if t.get("locked"):
            assignments.append({
                "task_id": tid, "machine_id": t["fixed_machine_id"],
                "start_min": int(t["fixed_start"]), "end_min": int(t["fixed_end"]),
            })
            continue
        chosen_m = None
        for (m, idx), p in presence_by_task.get(tid, {}).items():
            if solver.Value(p) == 1:
                chosen_m = m
                break
        if chosen_m is None:
            raise SolverError(f"could not recover assignment for {tid}")
        chosen_s = int(solver.Value(starts[tid]))
        if int(solver.Value(ends[tid])) != chosen_s + int(t["durations"][chosen_m]):
            raise SolverError(f"internal end/start mismatch for {tid}")
        assignments.append({"task_id": tid, "machine_id": chosen_m,
                            "start_min": chosen_s, "end_min": chosen_s + int(t["durations"][chosen_m])})
    metrics, order_rows = _compute_order_metrics(snapshot, assignments)
    objective_note = "lexicographic: (weighted_tardiness, makespan)"
    return _result(snapshot, "cpsat", out_status, feasible, optimal, assignments, metrics, order_rows,
                   elapsed_ms, int(solver.ObjectiveValue() // (horizon + 1)) if feasible else 0,
                   "OR-Tools CP-SAT", {"version": ORTOOLS_VERSION, **options, "objective": objective_note}, [])


def solve_snapshot(snapshot, method, time_limit_sec=5, workers=1, seed=42):
    """Public in-process entry point, also used by tests and benchmark scripts."""
    if isinstance(method, str):
        method = method.lower()
    if method in ("fcfs", "edd", "spt"):
        return _heuristic(snapshot, method)
    if method == "cpsat":
        return _cpsat(snapshot, time_limit_sec=time_limit_sec, workers=workers, seed=seed)
    raise SolverError("unknown method: " + str(method))


def _fresh_solver_options(options=None):
    return dict(options or {})


def _result(snapshot, method, status, feasible, optimal, assignments, metrics, orders,
            solve_ms=0, zero=0, solver_name="", solver_meta=None, reason_codes=None):
    solver_meta = dict(solver_meta or {})
    if method == "cpsat":
        solver = {"name": solver_name or "OR-Tools CP-SAT", **solver_meta}
    else:
        solver = {"name": solver_name or "deterministic list heuristic", **solver_meta}
    return {
        "protocol_version": PROTOCOL_VERSION,
        "method": method,
        "status": status,
        "feasible": feasible,
        "optimal": optimal,
        "assignments": assignments,
        "unscheduled": [] if feasible else [{"task_id": t["task_id"], "reason": status.lower()}
                                               for t in snapshot.get("tasks", [])
                                               if not any(a["task_id"] == t["task_id"] for a in assignments)],
        "metrics": {
            "weighted_tardiness": metrics.get("weighted_tardiness") or 0,
            "makespan": metrics.get("makespan") or 0,
            "on_time_orders": metrics.get("on_time_orders") or 0,
            "total_orders": metrics.get("total_orders", 0),
            "tardiness_orders": metrics.get("tardiness_orders") or 0,
            "total_tasks": metrics.get("total_tasks", len(snapshot.get("tasks", []))),
            "scheduled_tasks": metrics.get("scheduled_tasks", len(assignments)),
        },
        "orders": orders,
        "solve_ms": int(solve_ms),
        "solver": solver,
        "reason_codes": reason_codes or [],
        "diagnostics": "",
    }


def _failure(snapshot, method, status, reason, why, assignments=None, options=None, elapsed_ms=0):
    assignments = assignments or []
    metrics, orders = _compute_order_metrics(snapshot, assignments)
    res = _result(
        snapshot, method, status, False, False, assignments, metrics, orders,
        elapsed_ms, 0, "OR-Tools CP-SAT" if method == "cpsat" else "deterministic list heuristic",
        (_fresh_solver_options(options) | {"objective": "lexicographic: (weighted_tardiness, makespan)"}) if options else {},
        [reason],
    )
    res["diagnostics"] = why
    return res


def main(argv=None):
    parser = argparse.ArgumentParser(description="LinePilot CP-SAT/heuristic scheduler")
    parser.add_argument("--method", required=False, default=None, help="fcfs|edd|spt|cpsat (inside JSON if omitted)")
    args = parser.parse_args(argv)
    started = time.monotonic()
    method = args.method
    try:
        raw = sys.stdin.read()
        payload = json.loads(raw)
        if not isinstance(payload, dict):
            raise SolverError("stdin payload must be a JSON object")
        snapshot = payload.get("snapshot")
        method = method or payload.get("method")
        options = payload.get("options") or {}
        if snapshot is None:
            # Allow a bare snapshot with method in the body for direct test calls.
            snapshot = payload
        if payload.get("protocol_version") not in (None, PROTOCOL_VERSION):
            raise SolverError("unsupported request protocol_version")
        if snapshot.get("protocol_version") != PROTOCOL_VERSION:
            raise SolverError("unsupported snapshot protocol_version")
        result = solve_snapshot(snapshot, method,
                                time_limit_sec=options.get("time_limit_sec", 5),
                                workers=options.get("workers", 1),
                                seed=options.get("seed", 42))
    except Exception as exc:  # structured error keeps stdout parseable
        result = {
            "protocol_version": PROTOCOL_VERSION, "method": method or "unknown",
            "status": "ERROR", "feasible": False, "optimal": False,
            "assignments": [], "unscheduled": [], "orders": [],
            "metrics": {"weighted_tardiness": 0, "makespan": 0, "on_time_orders": 0,
                        "total_orders": 0, "tardiness_orders": 0, "total_tasks": 0, "scheduled_tasks": 0},
            "solve_ms": int((time.monotonic() - started) * 1000),
            "solver": {"name": "unknown"},
            "reason_codes": ["exception"], "diagnostics": f"{type(exc).__name__}: {exc}",
        }
        print(f"LinePilot solver error: {type(exc).__name__}: {exc}", file=sys.stderr)
    json.dump(result, sys.stdout, ensure_ascii=False, separators=(",", ":"))
    sys.stdout.write("\n")
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
