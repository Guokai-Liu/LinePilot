#!/usr/bin/env python3
"""Finite-capacity manufacturing plan + deterministic SimPy execution replay.

Input is the normalized WorkspaceData snapshot produced by Go
(buildManufacturingSpec): integer minutes from local as_of midnight, no DB,
no network, no arbitrary code. Planning uses OR-Tools CP-SAT (optional machine
and availability-window choice, precedence, material readiness, due dates,
weights, downtime). Execution is a SimPy replay of the resulting plan. This is
a plan/execution-consequence model, not V1 scheduler publication.
"""
from __future__ import annotations
import copy, json, math, sys, time
from collections import defaultdict
from datetime import datetime, timedelta

import simpy
from ortools.sat.python import cp_model

VERSION = "linepilot-manufacturing-v1.0"
SOLVER = "ortools.cp_model"


def emit(obj):
    print(json.dumps(obj, ensure_ascii=False))


def fail(code, message):
    emit({"ok": False, "error": {"code": code, "message": str(message)}})
    sys.exit(2)


def _ceil_div(a, b):
    return (a + b - 1) // b if b > 0 else a


def operation_duration(setup, run_per_unit, qty, speed_pct):
    if speed_pct <= 0:
        speed_pct = 100
    if run_per_unit <= 0:
        return int(setup)
    return int(setup) + _ceil_div(int(run_per_unit) * int(qty) * 100, int(speed_pct))


def _apply_scenario(spec, delay_line_id, delay_days, overtime_minutes):
    sc = copy.deepcopy(spec)
    changed = None
    if delay_days and delay_days > 0:
        lines = [p for p in sc.get("open_pos", []) if int(p.get("qty", 0)) > 0]
        lines.sort(key=lambda p: (p.get("promised_min", 0), p.get("line_id", "")))
        target = None
        if delay_line_id:
            target = next((p for p in sc.get("open_pos", []) if p.get("line_id") == delay_line_id), None)
            if target is None:
                raise ValueError("delay_line_id 不存在：" + str(delay_line_id))
        elif lines:
            target = lines[0]
        if target is not None:
            old = int(target.get("promised_min", 0))
            target["promised_min"] = old + int(delay_days) * 1440
            target["scenario_delay_days"] = int(delay_days)
            changed = {"line_id": target.get("line_id"), "item_id": target.get("item_id"), "old_promised_min": old, "new_promised_min": target["promised_min"], "delay_days": int(delay_days)}
    return sc, changed


def _build_availability(spec, horizon, overtime_minutes):
    """Build per-machine clipped availability windows from shifts minus downtime.
    Weekday bit 0 = Monday (consistent with shift import). overtime extends after
    the last regular shift end of each active day by overtime_minutes.
    """
    shifts = spec.get("shifts", [])
    downtime = spec.get("downtime", [])
    machines = spec.get("machines", [])
    start_wd = int(spec.get("starting_weekday", 0))  # Go time.Weekday: Sun=0
    start_mon = (start_wd + 6) % 7  # Python Monday=0
    days = horizon // 1440 + 2
    base_by_machine = {}
    for m in machines:
        mid = m["id"]
        wins = []
        for d in range(days):
            dow = (start_mon + d) % 7
            daybase = d * 1440
            ends = []
            for s in shifts:
                if int(s.get("weekdays", 0)) & (1 << dow):
                    a = daybase + int(s.get("start_min", 0)); b = daybase + int(s.get("end_min", 0))
                    if b <= 0 or a >= horizon: continue
                    wins.append((max(0, a), min(horizon, b))); ends.append(b)
            if overtime_minutes and overtime_minutes > 0 and ends:
                a = max(ends); b = a + int(overtime_minutes)
                if a < horizon: wins.append((a, min(horizon, b)))
        # subtract downtime intervals (machine-specific or wildcard)
        holes = []
        for x in downtime:
            if x.get("machine_id") not in (mid, "*", ""): continue
            a = int(x.get("start_min", 0)); b = int(x.get("end_min", 0))
            if b > a: holes.append((max(0, a), min(horizon, b)))
        holes.sort(); wins.sort()
        # merge availability
        merged = []
        for a, b in wins:
            if b <= a: continue
            if merged and a <= merged[-1][1]: merged[-1] = (merged[-1][0], max(merged[-1][1], b))
            else: merged.append((a, b))
        avail = []
        for a, b in merged:
            segs = [(a, b)]
            for ha, hb in holes:
                nxt = []
                for x, y in segs:
                    if hb <= x or ha >= y: nxt.append((x, y)); continue
                    if ha > x: nxt.append((x, ha))
                    if hb < y: nxt.append((hb, y))
                segs = nxt
            avail.extend((max(0, x), min(horizon, y)) for x, y in segs if y > x)
        avail.sort()
        base_by_machine[mid] = avail
    return base_by_machine


def _plan_tasks(spec, horizon):
    """Explode orders top-down, allocate on-hand and open POs, build work orders
    and route task graph. Returns (tasks, orders, work_orders, shortages, graph)."""
    items = {it["item_id"]: it for it in spec.get("items", [])}
    children = defaultdict(list)
    for b in spec.get("bom", []):
        children[b["parent_item"]].append((b["child_item"], int(b.get("qty_per", 1))))
    onhand = {k: int(v.get("on_hand", 0)) for k, v in items.items()}
    pos = [dict(p) for p in spec.get("open_pos", [])]
    for p in pos: p["_left"] = int(p.get("qty", 0))
    po_by_item = defaultdict(list)
    for p in pos: po_by_item[p.get("item_id")].append(p)
    for k in po_by_item: po_by_item[k].sort(key=lambda p: (int(p.get("promised_min", 0)), str(p.get("line_id", ""))))
    routes_by_item = defaultdict(list)
    for r in spec.get("routes", []): routes_by_item[r["item_id"]].append(r)
    for k in routes_by_item: routes_by_item[k].sort(key=lambda r: (int(r.get("seq", 0)), str(r.get("name", ""))))
    machines_by_wc = defaultdict(list)
    for m in spec.get("machines", []): machines_by_wc[m.get("work_center_id")].append(m)

    orders_out = []; tasks = []; work_orders = []; graph_edges = []
    base_ready = max(0, int(spec.get("shared_material_ready_min", 0)))
    sorted_orders = sorted(spec.get("orders", []), key=lambda o: (int(o.get("due_min", 0)), str(o.get("order_id", ""))))

    for order in sorted_orders:
        oid = order.get("order_id", "")
        state = {"order_id": oid, "item_id": order.get("item_id", ""), "qty": int(order.get("qty", 0)),
                 "due_min": int(order.get("due_min", 0)), "weight": int(order.get("weight", 1) or 1),
                 "material_avail_min": 0, "material_records": [], "shortages": [], "blocked_reasons": [],
                 "make_need": defaultdict(int), "work_order_ids": []}
        stack = []

        def allocate(item, qty, path):
            if qty <= 0: return
            if item not in items:
                state["shortages"].append({"item_id": item, "qty_short": qty, "reason": "missing_item_master"})
                state["blocked_reasons"].append("missing_item_master:" + item)
                return
            if item in path:
                raise ValueError("BOM 循环：" + " → ".join(path + [item]))
            it = items[item]
            use = min(onhand.get(item, 0), qty)
            if use > 0:
                onhand[item] -= use; qty -= use
            if qty <= 0:
                return
            kind = (it.get("kind") or "buy").lower()
            if kind == "make":
                state["make_need"][item] += qty
                for child, per in children.get(item, []):
                    allocate(child, qty * per, path + [item])
            else:
                rec = {"item_id": item, "required": int(use) + qty, "from_on_hand": int(use),
                       "from_open_pos": [], "shortage": 0, "available_at_min": 0}
                left = qty
                for p in po_by_item.get(item, []):
                    if left <= 0: break
                    take = min(p["_left"], left)
                    if take <= 0: continue
                    p["_left"] -= take; left -= take
                    rec["from_open_pos"].append({"line_id": p.get("line_id"), "qty": take, "promised_min": int(p.get("promised_min", 0))})
                    rec["available_at_min"] = max(rec["available_at_min"], int(p.get("promised_min", 0)))
                rec["shortage"] = int(left)
                state["material_avail_min"] = max(state["material_avail_min"], rec["available_at_min"])
                state["material_records"].append(rec)
                if left > 0:
                    state["shortages"].append({"item_id": item, "qty_short": int(left), "reason": "insufficient_supply_after_on_hand_and_open_po"})
                    state["blocked_reasons"].append("material_shortage:" + item)

        allocate(order.get("item_id", ""), int(order.get("qty", 0)), stack)
        state["ready_min"] = max(base_ready, int(state.get("material_avail_min", 0)))
        if state["shortages"] or state["blocked_reasons"]:
            state["status"] = "blocked_material"
            orders_out.append({k: state[k] for k in ("order_id", "item_id", "qty", "due_min", "weight", "ready_min", "material_avail_min", "material_records", "shortages", "blocked_reasons")} | {"status": "blocked_material"})
            continue

        wo_map = {}
        for item, need in sorted(state["make_need"].items()):
            routes = routes_by_item.get(item, [])
            if not routes:
                state["blocked_reasons"].append("route_missing:" + item); state["status"] = "blocked_no_route"; continue
            wo_id = f"WO-{oid}-{item}"
            wo = {"work_order_id": wo_id, "order_id": oid, "item_id": item, "qty": int(need), "routes": [], "task_ids": []}
            prev = None
            for r in routes:
                tid = f"{wo_id}:{int(r.get('seq', 0))}"
                opts = []
                for m in machines_by_wc.get(r.get("work_center_id"), []):
                    dur = operation_duration(r.get("setup_min", 0), r.get("run_min_per_unit", 0), need, m.get("speed_pct", 100))
                    opts.append({"machine_id": m["id"], "duration_min": int(dur)})
                if not opts:
                    state["blocked_reasons"].append("machine_missing:" + str(r.get("work_center_id"))); state["status"] = "blocked_no_machine"; continue
                preds = [prev] if prev else []
                t = {"task_id": tid, "work_order_id": wo_id, "order_id": oid, "item_id": item, "seq": int(r.get("seq", 0)),
                     "name": r.get("name", ""), "work_center_id": r.get("work_center_id", ""), "qty": int(need),
                     "predecessors": preds, "ready_min": int(state["ready_min"]), "options": opts, "duration_rule": "setup + ceil(run_per_unit*qty*100/speed_pct)"}
                tasks.append(t); wo["task_ids"].append(tid); wo["routes"].append({"seq": t["seq"], "task_id": tid, "name": t["name"], "work_center_id": t["work_center_id"]})
                prev = tid
            wo_map[item] = wo; work_orders.append(wo); state["work_order_ids"].append(wo_id)
        if state.get("blocked_reasons"):
            state["status"] = "blocked_no_route_or_machine"
            orders_out.append({k: state[k] for k in ("order_id", "item_id", "qty", "due_min", "weight", "ready_min", "material_avail_min", "material_records", "shortages", "blocked_reasons")} | {"status": state["status"]})
            continue
        # Link component make work orders to parent first task (same order).
        for parent, wo in wo_map.items():
            for child, _ in children.get(parent, []):
                cwo = wo_map.get(child)
                if cwo and cwo["task_ids"] and wo["task_ids"]:
                    first = next(t for t in tasks if t["task_id"] == wo["task_ids"][0])
                    if cwo["task_ids"][-1] not in first["predecessors"]:
                        first["predecessors"].append(cwo["task_ids"][-1])
                        graph_edges.append({"from": cwo["task_ids"][-1], "to": first["task_id"], "kind": "child_work_order_to_parent"})
        top_wo = wo_map.get(order.get("item_id", ""))
        state["terminal_task_ids"] = [top_wo["task_ids"][-1]] if top_wo and top_wo["task_ids"] else []
        state["status"] = "scheduled" if state["terminal_task_ids"] else "fulfilled_from_stock"
        state["top_work_order_id"] = top_wo["work_order_id"] if top_wo else ""
        orders_out.append({k: state[k] for k in ("order_id", "item_id", "qty", "due_min", "weight", "ready_min", "material_avail_min", "material_records", "shortages", "blocked_reasons", "terminal_task_ids", "top_work_order_id")} | {"status": state["status"]})
    return tasks, orders_out, work_orders, graph_edges


def _solve_cp(spec, tasks, orders, horizon, overtime_minutes, timeout_sec):
    avail = _build_availability(spec, horizon, overtime_minutes)
    model = cp_model.CpModel()
    starts = {}; choices = {}; machine_intervals = defaultdict(list); task_by_id = {t["task_id"]: t for t in tasks}
    for t in tasks:
        tid = t["task_id"]
        st = model.NewIntVar(max(0, int(t["ready_min"])), horizon, "s_" + tid)
        starts[tid] = st; opts = []
        for oi, o in enumerate(t["options"]):
            m = o["machine_id"]; dur = int(o["duration_min"])
            if dur <= 0: dur = 1
            b = model.NewBoolVar(f"b_{tid}_{oi}_{m}")
            iv = model.NewOptionalIntervalVar(st, dur, st + dur, b, f"iv_{tid}_{m}")
            machine_intervals[m].append(iv); opts.append((b, m, dur))
        model.AddExactlyOne([x[0] for x in opts])
        choices[tid] = opts
    # Blocked intervals (complement of availability) are fixed non-overlap items.
    for m in spec.get("machines", []):
        mid = m["id"]; prev_end = 0
        for a, b in avail.get(mid, []):
            if a > prev_end:
                machine_intervals[mid].append(model.NewFixedSizeIntervalVar(prev_end, a - prev_end, f"block_{mid}_{prev_end}"))
            if b > prev_end: prev_end = b
        if prev_end < horizon:
            machine_intervals[mid].append(model.NewFixedSizeIntervalVar(prev_end, horizon - prev_end, f"block_{mid}_{prev_end}"))
    for mid, ivs in machine_intervals.items():
        if ivs: model.AddNoOverlap(ivs)
    # Precedence (start_succ >= start_pred + chosen duration).
    pred_by = defaultdict(list)
    for t in tasks:
        for p in t["predecessors"]: pred_by[t["task_id"]].append(p)
    for tid, plist in pred_by.items():
        for pid in plist:
            for b, m, dur in choices.get(pid, []):
                model.Add(starts[tid] >= starts[pid] + dur).OnlyEnforceIf(b)
    # Order completion = max terminal task end. Use independent completion vars.
    comps = {}
    for o in orders:
        if o.get("status") != "scheduled" or not o.get("terminal_task_ids"):
            # stock fulfilled or blocked: no CP-SAT completion constraint
            continue
        c = model.NewIntVar(0, horizon + 5000, "comp_" + o["order_id"]); comps[o["order_id"]] = c
        for tid in o["terminal_task_ids"]:
            for b, m, dur in choices[tid]:
                model.Add(c >= starts[tid] + dur).OnlyEnforceIf(b)
        # c can be larger than actual; minimisation will tighten it when weighted.
    if comps:
        makespan = model.NewIntVar(0, horizon + 5000, "makespan")
        model.AddMaxEquality(makespan, list(comps.values()))
    else:
        makespan = model.NewConstant(0)
    lates = []
    for o in orders:
        if o["order_id"] not in comps: continue
        late = model.NewIntVar(0, horizon + 5000, "late_" + o["order_id"])
        model.Add(late >= comps[o["order_id"]] - int(o["due_min"]))
        lates.append((late, int(o["weight"]), o["order_id"]))
    model.Minimize(sum(w * l * 100 for l, w, _ in lates) + makespan)
    solver = cp_model.CpSolver()
    solver.parameters.max_time_in_seconds = float(timeout_sec or 5)
    solver.parameters.num_search_workers = 1
    solver.parameters.random_seed = 1
    status = solver.Solve(model)
    status_name = solver.StatusName(status)
    feasible = status in (cp_model.OPTIMAL, cp_model.FEASIBLE)
    if not feasible:
        return {"feasible": False, "status": status_name.lower(), "orders": [], "tasks": [], "horizon_min": horizon}
    out_tasks = []
    for t in tasks:
        tid = t["task_id"]; chosen = None
        for b, m, dur in choices[tid]:
            if solver.Value(b):
                chosen = (m, dur); break
        if chosen is None: continue
        st = int(solver.Value(starts[tid])); en = st + int(chosen[1])
        out_tasks.append({"task_id": tid, "work_order_id": t.get("work_order_id"), "order_id": t.get("order_id"), "item_id": t.get("item_id"), "seq": t.get("seq"), "name": t.get("name"), "work_center_id": t.get("work_center_id"), "qty": t.get("qty"), "machine_id": chosen[0], "start_min": st, "end_min": en, "duration_min": int(chosen[1]), "ready_min": int(t.get("ready_min", 0)), "predecessors": t.get("predecessors", [])})
    by_task = {x["task_id"]: x for x in out_tasks}
    out_orders = []
    for o in orders:
        d = {k: o.get(k) for k in ("order_id", "item_id", "qty", "due_min", "weight", "status", "material_avail_min", "shortages", "blocked_reasons", "material_records", "terminal_task_ids", "top_work_order_id")}
        if o.get("terminal_task_ids") and any(x in by_task for x in o["terminal_task_ids"]):
            comp = max(by_task[x]["end_min"] for x in o["terminal_task_ids"] if x in by_task)
            late = max(0, comp - int(o["due_min"]))
            d.update({"completion_min": comp, "tardiness_min": late, "completion_at": _iso_from(spec, comp), "due_at_local": _iso_from(spec, int(o["due_min"]))})
            d["status"] = "scheduled"
        elif o.get("status") == "fulfilled_from_stock":
            d.update({"completion_min": int(o.get("ready_min", 0)), "tardiness_min": max(0, int(o.get("ready_min", 0)) - int(o["due_min"])), "completion_at": _iso_from(spec, int(o.get("ready_min", 0))), "due_at_local": _iso_from(spec, int(o["due_min"]))})
            d["status"] = "fulfilled_from_stock"
        else:
            d.update({"completion_min": None, "tardiness_min": None, "completion_at": None, "due_at_local": _iso_from(spec, int(o["due_min"]))})
        out_orders.append(d)
    return {"feasible": True, "status": status_name.lower(), "solver_status": status_name, "orders": out_orders, "tasks": out_tasks, "horizon_min": horizon,
            "objective_value": int(round(solver.ObjectiveValue())), "best_bound": int(round(solver.BestObjectiveBound())), "solve_wall_time_sec": round(float(solver.WallTime()), 3),
            "choices_count": len(tasks)}


def _iso_from(spec, minute):
    try:
        origin = datetime.fromisoformat(spec.get("time_origin", "").replace("Z", "+00:00"))
        return (origin + timedelta(minutes=int(minute))).isoformat()
    except Exception:
        return None


def _replay_simpy(spec, tasks, orders, horizon, overtime_minutes):
    """Deterministic SimPy execution replay of the CP-SAT plan (same starts).
    This is a distinct execution-consequence pass: it emits start/finish events
    and computes order completion from actual event order, while constraining
    itself to the planned non-overlap/machine choices. No randomness."""
    env = simpy.Environment()
    by_task = {t["task_id"]: t for t in tasks}
    events = []; finished = {}
    order_terms = {o["order_id"]: o.get("terminal_task_ids", []) for o in orders}
    def run(t):
        st = int(t["start_min"]); dur = int(t["duration_min"])
        if st > env.now: yield env.timeout(st - env.now)
        events.append({"at": st, "kind": "start", "task_id": t["task_id"], "order_id": t["order_id"], "machine_id": t["machine_id"]})
        yield env.timeout(dur)
        finished[t["task_id"]] = env.now
        events.append({"at": env.now, "kind": "finish", "task_id": t["task_id"], "order_id": t["order_id"], "machine_id": t["machine_id"]})
    for t in tasks: env.process(run(t))
    env.run(until=max([int(t["end_min"]) for t in tasks] + [0]) + 1)
    completion = {}
    for o in orders:
        ids = order_terms.get(o["order_id"], [])
        if ids and all(x in finished for x in ids): completion[o["order_id"]] = int(max(finished[x] for x in ids))
    return {"engine": "simpy", "simpy_version": simpy.__version__, "mode": "deterministic_replay_of_cp_sat_plan",
            "events": sorted(events, key=lambda e: (e["at"], 0 if e["kind"] == "finish" else 1, e["task_id"])),
            "order_completion_min": completion,
            "note": "SimPy replay of the constrained plan (no random perturbation; no machine re-optimisation)."}


def _merge_intervals(items):
    out = []
    for a, b in sorted((int(x), int(y)) for x, y in items if int(y) > int(x)):
        if out and a <= out[-1][1]: out[-1] = (out[-1][0], max(out[-1][1], b))
        else: out.append((a, b))
    return out


def _subtract_intervals(whole, holes):
    segs = list(whole)
    for a, b in holes:
        nxt = []
        for x, y in segs:
            if b <= x or a >= y: nxt.append((x, y)); continue
            if a > x: nxt.append((x, a))
            if b < y: nxt.append((b, y))
        segs = nxt
    return segs


def _new_overtime_windows(spec, horizon, overtime_minutes):
    """Minutes that exist only because the overtime window was added.
    Compare availability with overtime against regular availability (both after
    downtime), so downtime-overlapped overtime is not billable and regular
    shift minutes are never counted as overtime."""
    if not overtime_minutes or overtime_minutes <= 0: return {}
    with_ot = _build_availability(spec, horizon, overtime_minutes)
    regular = _build_availability(spec, horizon, 0)
    out = {}
    for m, wins in with_ot.items():
        extra = _subtract_intervals(wins, regular.get(m, []))
        if extra: out[m] = extra
    return out


def _costs(spec, tasks, orders, overtime_minutes, horizon=None):
    if horizon is None:
        horizon = max([int(t.get("end_min", 0)) for t in tasks] + [0]) + 1440
    tard_pen = 0; total_late = 0; late_orders = []
    for o in orders:
        tard = o.get("tardiness_min")
        if tard is None: continue
        total_late += tard; tard_pen += tard * int(o.get("weight", 1) or 1)
        if tard > 0: late_orders.append(o["order_id"])
    ot_windows = _new_overtime_windows(spec, horizon, overtime_minutes)
    ot_minutes = 0; breakdown = []
    for t in tasks:
        tid = t.get("task_id"); mid = t.get("machine_id"); a0 = int(t.get("start_min", 0)); b0 = int(t.get("end_min", 0))
        for a, b in ot_windows.get(mid, []):
            ov = max(0, min(b0, b) - max(a0, a))
            if ov > 0:
                ot_minutes += ov
                breakdown.append({"task_id": tid, "machine_id": mid, "start_min": a0, "end_min": b0, "overtime_window": [a, b], "minutes": ov})
    overtime_cost = ot_minutes * 1.0
    tard_cost = tard_pen * 2.0
    return {"assumptions": {"currency": "CNY", "tardiness_cost_per_weight_min": 2.0, "overtime_cost_per_min": 1.0, "note": "合成成本假设，仅用于同场景方案比较，不是财务承诺或真实成本"},
            "tardiness_weighted_min": tard_pen, "total_tardiness_min": total_late, "late_orders": late_orders,
            "overtime_used_min": ot_minutes, "overtime_cost_rule": "sum of overlap minutes with newly added overtime windows after regular shifts (regular time excluded; downtime excluded)",
            "overtime_breakdown": breakdown,
            "overtime_windows": [{"machine_id": m, "intervals": [[a, b] for a, b in v]} for m, v in sorted(ot_windows.items())],
            "tardiness_cost": tard_cost, "overtime_cost": overtime_cost,
            "estimated_cost": round(tard_cost + overtime_cost, 2)}


def _execution_fields(orders, solver_feasible):
    """Split CP-SAT feasibility from order executability. Late is allowed;
    blocked is not. An empty task set is not 'orders executable'."""
    orders = orders or []
    blocked = [o for o in orders if str(o.get("status", "")).startswith("blocked")]
    scheduled = []
    if solver_feasible:
        scheduled = [o for o in orders if o.get("status") in ("scheduled", "fulfilled_from_stock") and o.get("completion_min") is not None]
    if solver_feasible and orders and not blocked and len(scheduled) == len(orders):
        ex = "all"
    elif solver_feasible and scheduled and blocked:
        ex = "partial"
    else:
        ex = "none"
    late = [o["order_id"] for o in scheduled if (o.get("tardiness_min") or 0) > 0]
    blocked_payload = [{"order_id": o.get("order_id"), "status": o.get("status"), "shortages": o.get("shortages", []), "blocked_reasons": o.get("blocked_reasons", [])} for o in blocked]
    reason_bits = []
    for o in blocked:
        rs = list(o.get("blocked_reasons") or [])
        for sh in o.get("shortages") or []:
            r = "material_shortage:" + str(sh.get("item_id", "?"))
            if r not in rs: rs.append(r)
        if not rs: rs = ["blocked"]
        reason_bits.append(str(o.get("order_id")) + ":" + ",".join(rs))
    return {"solver_feasible": bool(solver_feasible), "order_executability": ex,
            "all_orders_executable": bool(ex == "all"), "scheduled_orders": len(scheduled),
            "blocked_orders_count": len(blocked), "late_orders": late,
            "blocked_orders": blocked_payload, "blocked_reason_summary": "；".join(reason_bits)}


def solve_scenario(base_spec, delay_line_id=None, delay_days=0, overtime_minutes=0, timeout_sec=5):
    sc, changed = _apply_scenario(base_spec, delay_line_id, delay_days, overtime_minutes)
    # First pass graph with a generous provisional horizon; then rebuild with
    # horizon at least due + week and at least sum durations + ready.
    tasks, orders, wos, edges = _plan_tasks(sc, 20160)
    worst_ready = max([int(t.get("ready_min", 0)) for t in tasks] + [0])
    worst_due = max([int(o.get("due_min", 0)) for o in orders] + [0])
    dur_sum = sum(max(int(o.get("duration_min", 0)) for o in t.get("options", [{}])) for t in tasks)
    horizon = max(20160, worst_due + 7 * 1440, worst_ready + dur_sum + 7 * 1440)
    solved = _solve_cp(sc, tasks, orders, horizon, overtime_minutes, timeout_sec)
    if not solved.get("feasible"):
        ef = _execution_fields(orders, False)
        cost = {"assumptions": {"currency": "CNY", "tardiness_cost_per_weight_min": 2.0, "overtime_cost_per_min": 1.0, "note": "合成成本假设，仅用于同场景方案比较，不是财务承诺或真实成本"}, "comparable": False, "comparability": "not_comparable_solver_infeasible_or_timeout", "estimated_cost": None, "tardiness_cost": None, "overtime_cost": None, "tardiness_weighted_min": None, "total_tardiness_min": None, "overtime_used_min": None, "late_orders": []}
        return {"label": "", "feasible": False, "status": "infeasible_or_timeout", "solver_feasible": False, "solver_status": solved.get("status"), "order_executability": "none", "all_orders_executable": False, "scheduled_orders": 0, "blocked_orders_count": len(ef.get("blocked_orders", [])), "late_orders": [], "blocked_orders": ef.get("blocked_orders", []), "blocked_reason_summary": ef.get("blocked_reason_summary", "solver_infeasible_or_timeout"), "orders": orders, "tasks": [], "work_orders": wos, "graph_edges": edges, "horizon_min": horizon, "cost_model": cost, "scenario": changed, "overtime_minutes": overtime_minutes, "note": "CP-SAT 未在时限内得到可行解；不表示订单可排或不可排。"}
    replay = _replay_simpy(sc, solved["tasks"], solved["orders"], horizon, overtime_minutes)
    for o in solved["orders"]:
        comp = replay["order_completion_min"].get(o["order_id"])
        if comp is not None:
            o["simulated_completion_min"] = comp; o["simulated_tardiness_min"] = max(0, comp - int(o["due_min"]))
        else:
            o["simulated_completion_min"] = None; o["simulated_tardiness_min"] = None
    ef = _execution_fields(solved["orders"], True)
    cost = _costs(sc, solved["tasks"], solved["orders"], overtime_minutes, horizon)
    all_exec = bool(ef["all_orders_executable"])
    cost["comparable"] = all_exec
    cost["comparability"] = "comparable" if all_exec else "not_comparable_due_to_blocked_orders"
    cost["partial_metrics"] = True
    if not all_exec:
        cost["estimated_cost_if_all_orders_executable"] = cost.get("estimated_cost")
        # A cost over only the scheduled subset is not a scenario cost. Mark
        # every monetary total unavailable rather than showing a misleading 0/80.
        for k in ("estimated_cost", "tardiness_cost", "overtime_cost"):
            cost[k] = None
    blocked = ef.get("blocked_orders", [])
    return {"label": "", "feasible": bool(ef["solver_feasible"] and all_exec), "solver_feasible": bool(ef["solver_feasible"]),
            "status": solved.get("status", "unknown"), "solver_status": solved.get("solver_status"),
            "order_executability": ef["order_executability"], "all_orders_executable": all_exec,
            "scheduled_orders": ef["scheduled_orders"], "blocked_orders_count": ef["blocked_orders_count"], "late_orders": ef["late_orders"],
            "blocked_orders": blocked, "blocked_reason_summary": ef["blocked_reason_summary"],
            "orders": solved["orders"], "tasks": solved["tasks"], "work_orders": wos, "graph_edges": edges, "horizon_min": horizon,
            "materials": [{"order_id": o.get("order_id"), "records": o.get("material_records", [])} for o in orders],
            "execution_simulation": replay,
            "cost_model": cost, "scenario": changed, "overtime_minutes": int(overtime_minutes or 0),
            "solver_wall_time_sec": solved.get("solve_wall_time_sec"), "objective": solved.get("objective_value"),
            "note": "CP-SAT finite-capacity plan + deterministic SimPy execution replay。solver_feasible 只表示求解器找到计划；order_executability 另看每单是 scheduled 还是 blocked。缺料阻断的订单不排任务；晚交但已排的订单仍算可执行。成本只在全部订单可执行时可比。图可达仅候选。"}


def _order_summary(scenarios):
    per = {}
    all_solver = True; all_exec = True; total_sched = 0; total_blocked = 0; late = []
    for k, sc in scenarios.items():
        cm = sc.get("cost_model") or {}
        entry = {"label": sc.get("label", k), "solver_feasible": bool(sc.get("solver_feasible")), "order_executability": sc.get("order_executability", "none"),
                 "scheduled_orders": int(sc.get("scheduled_orders", 0)), "blocked_orders_count": int(sc.get("blocked_orders_count", 0)),
                 "late_orders": list(sc.get("late_orders") or []), "blocked_reason_summary": sc.get("blocked_reason_summary", ""), "cost_comparable": bool(cm.get("comparable"))}
        per[k] = entry
        all_solver = all_solver and entry["solver_feasible"]; all_exec = all_exec and entry["order_executability"] == "all"
        total_sched += entry["scheduled_orders"]; total_blocked += entry["blocked_orders_count"]
        for oid in entry["late_orders"]:
            if oid not in late: late.append(oid)
    exec_overall = "all" if all_exec else ("none" if total_sched == 0 else "partial")
    cost_comp = all(v["cost_comparable"] for v in per.values())
    label = {"all": "全部订单可执行", "partial": "部分订单可执行", "none": "均不可执行"}[exec_overall]
    text = f"求解：{sum(1 for v in per.values() if v['solver_feasible'])}/{len(per)} 情景 CP-SAT 可行。订单可执行：{label}（{total_sched}/{total_sched + total_blocked} 订单-情景可执行，{total_blocked} 个受阻）。"
    if total_blocked:
        bits = [f"{v['label']}: {v['blocked_reason_summary']}" for v in per.values() if v.get("blocked_reason_summary")]
        if bits: text += " 受阻原因：" + "；".join(bits) + "。"
    else:
        text += " 无缺料阻断。"
    if late: text += " 晚交但仍可排：" + "、".join(late) + "（不按不可排处理）。"
    text += " 成本：" + ("可比。" if cost_comp else "不可比较（存在受阻订单）。")
    return {"solver_feasible": all_solver, "order_executability": exec_overall, "all_scenarios_orders_executable": all_exec, "cost_comparable": cost_comp,
            "text": text, "scenarios": per}


def compare_spec(spec, delay_line_id=None, delay_days=2, overtime_minutes=120, timeout_sec=5):
    base = solve_scenario(spec, None, 0, 0, timeout_sec); base["label"] = "基准（无扰动）"
    delayed = solve_scenario(spec, delay_line_id, delay_days, 0, timeout_sec); delayed["label"] = f"来料延迟 {delay_days} 天（无额外措施）"
    # Real improvement 1: expedite the delayed material back to its original promise.
    expedite = solve_scenario(spec, None, 0, 0, timeout_sec); expedite["label"] = "加急催料（恢复原承诺）"
    exp_cost = 80.0
    if expedite.get("cost_model") is not None:
        cm = expedite["cost_model"]; cm["expedite_fee_assumption"] = exp_cost
        if cm.get("comparable"):
            cm["expedite_cost"] = exp_cost
            cm["estimated_cost"] = round((cm.get("estimated_cost") or 0) + exp_cost, 2)
        else:
            cm["expedite_cost"] = None
    expedite["improvement_type"] = "expedite_delayed_PO"
    # Real improvement 2: add overtime windows after shifts (may be a no-op if due dates have no pressure).
    improved = solve_scenario(spec, delay_line_id, delay_days, overtime_minutes, timeout_sec)
    improved["label"] = f"来料延迟 {delay_days} 天 + 加班 {overtime_minutes} 分钟/工作日"
    improved["improvement_type"] = "overtime"
    scenarios = {"baseline": base, "delayed_material": delayed, "improved_expedite": expedite, "improved_overtime": improved}
    summary = _order_summary(scenarios)
    def orows(sc): return {o["order_id"]: o for o in sc.get("orders", [])}
    b, d, e, i = orows(base), orows(delayed), orows(expedite), orows(improved)
    def v(dd, oid, key):
        x = dd.get(oid); return None if not x else x.get(key)
    rows = []
    for oid in sorted(set(b) | set(d) | set(e) | set(i)):
        rows.append({"order_id": oid,
                     "baseline_completion_min": v(b, oid, "completion_min"), "delayed_completion_min": v(d, oid, "completion_min"),
                     "expedite_completion_min": v(e, oid, "completion_min"), "overtime_completion_min": v(i, oid, "completion_min"),
                     "baseline_tardiness_min": v(b, oid, "tardiness_min"), "delayed_tardiness_min": v(d, oid, "tardiness_min"),
                     "expedite_tardiness_min": v(e, oid, "tardiness_min"), "overtime_tardiness_min": v(i, oid, "tardiness_min"),
                     "baseline_simulated_tardiness_min": v(b, oid, "simulated_tardiness_min"), "delayed_simulated_tardiness_min": v(d, oid, "simulated_tardiness_min"),
                     "expedite_simulated_tardiness_min": v(e, oid, "simulated_tardiness_min"), "overtime_simulated_tardiness_min": v(i, oid, "simulated_tardiness_min"),
                     "completion_delay_min": (None if v(d, oid, "completion_min") is None or v(b, oid, "completion_min") is None else v(d, oid, "completion_min") - v(b, oid, "completion_min")),
                     "improvement_vs_delayed_min": (None if v(e, oid, "completion_min") is None or v(d, oid, "completion_min") is None else v(d, oid, "completion_min") - v(e, oid, "completion_min")),
                     "overtime_improvement_vs_delayed_min": (None if v(i, oid, "completion_min") is None or v(d, oid, "completion_min") is None else v(d, oid, "completion_min") - v(i, oid, "completion_min"))})
    def cs(sc):
        c = sc.get("cost_model") or {}
        return {"comparable": bool(c.get("comparable")), "comparability": c.get("comparability"), "blocked_orders_count": sc.get("blocked_orders_count", 0), "total_tardiness_min": c.get("total_tardiness_min"), "tardiness_weighted_min": c.get("tardiness_weighted_min"), "tardiness_cost": c.get("tardiness_cost"), "overtime_used_min": c.get("overtime_used_min"), "overtime_cost": c.get("overtime_cost"), "expedite_cost": c.get("expedite_cost"), "estimated_cost": c.get("estimated_cost")}
    diff = {"orders": rows, "cost_comparison_valid": summary["cost_comparable"],
            "costs": {"baseline": cs(base), "delayed": cs(delayed), "expedite": cs(expedite), "overtime": cs(improved)},
            "improved_minus_delayed_estimated_cost": (None if (not summary["cost_comparable"]) or (delayed.get("cost_model") or {}).get("estimated_cost") is None or (expedite.get("cost_model") or {}).get("estimated_cost") is None else round(expedite["cost_model"]["estimated_cost"] - delayed["cost_model"]["estimated_cost"], 2))}
    return {"engine": "ortools.cp_model+simpy", "engine_version": VERSION,
            "solver_feasible": summary["solver_feasible"], "feasible": bool(summary["all_scenarios_orders_executable"] and summary["solver_feasible"]),
            "order_executability": summary["order_executability"], "all_scenarios_orders_executable": summary["all_scenarios_orders_executable"],
            "cost_comparable": summary["cost_comparable"], "order_summary": summary,
            "cost_assumptions": dict((base.get("cost_model") or {}).get("assumptions") or {}, expedite_fixed_cost=exp_cost),
            "scenarios": scenarios, "comparison": diff,
            "selected_delay_line_id": (delayed.get("scenario") or {}).get("line_id"),
            "overtime_minutes_per_working_day": int(overtime_minutes),
            "note": "四组使用同一订单/BOM/设备/班次/停机与成本假设；来料延迟只改一条采购承诺时刻；加急催料恢复原承诺并计固定加急费；加班只在延迟基础上增加工作日班后窗口。solver_feasible 是 CP-SAT 求解状态，order_executability 是逐单是否已排；晚交不是不可排；受阻订单无任务，成本不可比较。图候选与排程模拟是两套证据，不得混称。"}

def main():
    if len(sys.argv) < 2:
        fail("usage", "usage: manufacturing_engine.py compare|simulate")
    action = sys.argv[1]
    try:
        req = json.load(sys.stdin)
        spec = req.get("spec", {})
        if action == "compare":
            res = compare_spec(spec, req.get("delay_line_id") or None, int(req.get("delay_days", 2) or 0), int(req.get("overtime_minutes", 120) or 0), float(req.get("timeout_sec", 5) or 5))
        elif action == "simulate":
            res = solve_scenario(spec, req.get("delay_line_id") or None, int(req.get("delay_days", 0) or 0), int(req.get("overtime_minutes", 0) or 0), float(req.get("timeout_sec", 5) or 5))
            res["label"] = "有限产能仿真"
        else:
            raise ValueError("unknown action " + action)
        emit({"ok": True, "action": action, "result": res})
    except Exception as e:
        emit({"ok": False, "error": {"code": "manufacturing_engine_error", "message": type(e).__name__ + ": " + str(e)}})
        sys.exit(2)


if __name__ == "__main__":
    main()
