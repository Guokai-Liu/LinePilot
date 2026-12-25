#!/usr/bin/env python3
"""LinePilot V3+ deterministic decision engine.

Invoked by Go with one JSON object on stdin and argv[1] = action.
This process has no database or network access. SimPy is used for real
discrete-event simulations (inventory events, arrivals, queues, machines).
No LLM, no external model and no user code is executed.
"""
from __future__ import annotations
import json, math, hashlib, random, statistics, sys
from collections import defaultdict
from datetime import date, timedelta

import simpy

VERSION = "linepilot-decision-v3.0"
SIMPY_VERSION = simpy.__version__


def out(obj):
    print(json.dumps(obj, ensure_ascii=False))


def bad(msg, code="bad_input"):
    print(json.dumps({"error": {"code": code, "message": str(msg)}}, ensure_ascii=False))
    sys.exit(2)


def _simulate_sales_one(spec, env=None):
    """A real SimPy process run. Day start arrivals precede demand.

    lost_sales=True: unmet demand is lost; ending inventory/backlog/conservation
    are tracked. lost_sales=False: unmet demand becomes backlog and later stock
    first serves current demand, then oldest backlog; fulfilled_total includes
    the backfilled units. Demand = fulfilled + lost + ending backlog.
    """
    env = simpy.Environment() if env is None else env
    days = int(spec.get("days") or len(spec.get("demand_daily", [])))
    demand = [int(x) for x in spec.get("demand_daily", [])]
    if len(demand) != days:
        raise ValueError("demand_daily 长度必须等于 days")
    initial = int(spec.get("initial_available", 0))
    lost_sales = bool(spec.get("lost_sales", True))
    arrivals = []
    for a in spec.get("arrivals", []):
        arrivals.append({"day_index": int(a.get("day_index", 0)), "qty": int(a.get("qty", 0)),
                         "id": str(a.get("id", "arrival")), "label": str(a.get("label", a.get("id", "arrival")))})
    byday = defaultdict(list)
    for a in sorted(arrivals, key=lambda x: (x["day_index"], x["id"])):
        byday[a["day_index"]].append(a)
    result = {"store_id": spec.get("store_id", ""), "sku": spec.get("sku", ""),
              "initial_available": initial, "days": days, "demand_daily": demand,
              "lost_sales_policy": lost_sales,
              "new_order_units": int(spec.get("new_order_units", 0) or 0),
              "daily": [], "events": [], "total_demand": sum(demand)}
    stock = initial
    backlog = 0
    lost_total = 0
    fulfilled_total = 0
    backlog_served_total = 0
    shortage_units_total = 0
    arrivals_total = 0
    def process():
        nonlocal stock, backlog, lost_total, fulfilled_total, backlog_served_total, shortage_units_total, arrivals_total
        for d in range(days):
            arrival_qty = 0
            for a in byday.get(d, []):
                if a["qty"] > 0:
                    stock += a["qty"]; arrival_qty += a["qty"]; arrivals_total += a["qty"]
                    result["events"].append({"t_min": env.now, "kind": "arrival", "id": a["id"], "qty": a["qty"]})
            yield env.timeout(0.5)  # morning: arrivals are put away before store opening
            dem = demand[d]
            served = min(stock, dem); stock -= served
            unmet = dem - served
            shortage_units_total += unmet
            backlog_served = 0
            if lost_sales:
                lost = unmet; fulfilled = served; lost_total += lost
            else:
                backlog += unmet
                backlog_served = min(stock, backlog); stock -= backlog_served; backlog -= backlog_served
                fulfilled = served; lost = 0; backlog_served_total += backlog_served
            fulfilled_total += served + backlog_served
            result["daily"].append({"day_index": d, "date": spec.get("start_date", "") and (date.fromisoformat(spec["start_date"]) + timedelta(days=d)).isoformat(),
                                    "opening": None, "arrival": arrival_qty, "demand": dem,
                                    "fulfilled": fulfilled, "backlog_served": backlog_served, "lost_sales": lost,
                                    "shortage_units": unmet, "ending_inventory": stock, "backlog": backlog,
                                    "inventory_position": stock - backlog})
            if result["daily"][-1]["opening"] is None:
                prev = result["daily"][-2]["ending_inventory"] if d > 0 else initial
                result["daily"][-1]["opening"] = prev
            result["events"].append({"t_min": env.now, "kind": "demand_settled", "fulfilled": fulfilled + backlog_served, "lost_sales": lost, "ending_inventory": stock, "backlog": backlog})
            yield env.timeout(0.5)  # close of day
    env.process(process())
    env.run()
    supply_total = initial + arrivals_total
    result["fulfilled_total"] = fulfilled_total
    result["lost_sales_total"] = lost_total
    result["shortage_units_total"] = shortage_units_total
    result["backlog_served_total"] = backlog_served_total
    result["ending_inventory"] = stock
    result["backlog"] = backlog
    result["demand_total"] = sum(demand)
    result["supply_total"] = supply_total
    result["unmet_total"] = lost_total + backlog
    result["conservation"] = {"demand_balance": result["demand_total"] == fulfilled_total + lost_total + backlog,
                               "supply_balance": supply_total == fulfilled_total + stock,
                               "formula": "demand=fulfilled+lost+ending_backlog; supply=initial+arrivals=fulfilled+ending_inventory"}
    return result


def simulate_sales(spec):
    series = spec.get("series") or []
    if not series:
        raise ValueError("simulate_sales 需要 series")
    out_series = []
    for s in series:
        r = _simulate_sales_one(dict(s, start_date=spec.get("start_date", "")))
        out_series.append(r)
    def total(key):
        return sum(x.get(key, 0) or 0 for x in out_series)
    totals = {"demand": total("demand_total"), "fulfilled": total("fulfilled_total"),
              "lost_sales": total("lost_sales_total"), "ending_inventory": total("ending_inventory"),
              "backlog": total("backlog"), "backlog_served": total("backlog_served_total"),
              "shortage_units": total("shortage_units_total"), "supply": total("supply_total")}
    return {"engine": "simpy", "simpy_version": SIMPY_VERSION, "decision_engine_version": VERSION,
            "start_date": spec.get("start_date", ""), "days": max((len(x.get("demand_daily") or []) for x in out_series), default=0),
            "series": out_series, "totals": totals, "time_unit": "day",
            "new_order_units": sum(int(x.get("new_order_units", 0) or 0) for x in out_series),
            "arrival_policy": spec.get("arrival_policy", "version"), "lost_sales_policy": bool(spec.get("lost_sales", True)),
            "budget_scope": spec.get("budget_scope", ""), "budget_allocation_order": spec.get("budget_allocation_order", ""),
            "conservation": {"demand_balance": totals["demand"] == totals["fulfilled"] + totals["lost_sales"] + totals["backlog"],
                              "supply_balance": totals["supply"] == totals["fulfilled"] + totals["ending_inventory"]},
            "event_order": "day start arrivals → demand (morning) → day close; one sim process per series"}


def _rng_for(seed, sample, event_id):
    h = hashlib.sha256(("{}|{}|{}".format(seed, sample, event_id)).encode()).hexdigest()
    return random.Random(int(h[:16], 16))


def _draw_demand(base, cv, seed, sample, sidx=0):
    """Independent normal draw per series/day and sample (paired across strategies)."""
    vals = []
    for i, m in enumerate(base):
        ev = ("demand:" + str(i)) if sidx == 0 else ("demand:" + str(sidx) + ":" + str(i))
        r = _rng_for(seed, sample, ev)
        if cv <= 0:
            v = m
        else:
            v = max(0, int(round(r.gauss(m, abs(m) * cv))))
        vals.append(v)
    return vals


def risk_sales(spec):
    """Paired Monte-Carlo over ALL series, aggregated by sample.

    Every sample draws demand and arrival-delay exogenously per series event
    object from a seed keyed by (seed, sample, event identity). Strategy only
    chooses arrivals; it never changes the random stream. A zero-perturbation
    planned strategy therefore equals deterministic simulate_sales by design.
    """
    series = spec.get("series") or []
    if not series:
        raise ValueError("risk_sales 需要 series")
    samples = int(spec.get("samples", 100)); samples = max(1, min(1000, samples))
    seed = spec.get("seed", 42); cv = float(spec.get("demand_cv", 0.2))
    delay_prob = float(spec.get("delay_prob", 0.25)); max_delay = int(spec.get("max_delay_days", 2))
    lost_penalty = float(spec.get("stockout_penalty", 0)); extra_cost = float(spec.get("purchase_cost", 0))
    lost_policy = bool(series[0].get("lost_sales", True))
    def plan_arrivals(s): return [dict(a) for a in s.get("arrivals", [])]
    strategies = spec.get("strategies") or [
        {"id": "planned", "label": "计划到货", "arrivals": "base", "fixed_cost": 0},
        {"id": "no_action", "label": "无干预", "arrivals": "none", "fixed_cost": 0},
        {"id": "expedite", "label": "提前到货", "arrivals": "early", "fixed_cost": extra_cost},
    ]
    result = {"engine": "simpy", "simpy_version": SIMPY_VERSION, "samples": samples, "seed": seed,
              "demand_cv": cv, "delay_prob": delay_prob, "max_delay_days": max_delay,
              "arrival_policy": spec.get("arrival_policy", "version"), "lost_sales_policy": lost_policy,
              "new_order_units": sum(int(x.get("new_order_units", 0) or 0) for x in series),
              "series_count": len(series), "aggregation": "sum across all series per sample (same exogenous draws; paired across strategies)",
              "demand_distribution": "独立正态（均值=base_demand_daily, 标准差=均值×demand_cv，截断≥0）— 合成假设，不是统计置信区间",
              "paired": True, "strategies": [], "note": "相同外生需求/延期样本配对；全部商品按样本求和。分位数为模拟分布，不是参数置信区间。样本量=请求值，有效样本=可完成模拟的样本数。"}
    per_strategy = []
    for st in strategies:
        costs = []; losts = []; shortages = []; backlogs = []; fulfilleds = []; endings = []; ok_count = 0
        for i in range(samples):
            total_lost = 0; total_short = 0; total_backlog = 0; total_fulfilled = 0; total_ending = 0
            try:
                for si, sr in enumerate(series):
                    dem = _draw_demand([int(x) for x in sr.get("demand_daily", [])], cv, seed, i, si)
                    ra = st.get("arrivals", [])
                    if ra == "none": base_arr = []
                    elif ra == "early": base_arr = [{**a, "day_index": max(0, int(a.get("day_index", 0)) - 1)} for a in plan_arrivals(sr)]
                    elif ra == "base": base_arr = plan_arrivals(sr)
                    elif isinstance(ra, list): base_arr = ra
                    else: base_arr = []
                    arrs = []
                    for ai, a in enumerate(base_arr):
                        yy = dict(a)
                        delayed = False
                        if delay_prob > 0:
                            ev = ("delay:" + str(a.get("id", ai))) if si == 0 else ("delay:" + str(si) + ":" + str(a.get("id", ai)))
                            rr = _rng_for(seed, i, ev)
                            delayed = rr.random() < delay_prob
                            dly = rr.randint(1, max(1, max_delay)) if delayed else 0
                        else:
                            dly = 0
                        yy["day_index"] = int(a.get("day_index", 0)) + dly
                        if yy["day_index"] < len(dem): arrs.append(yy)
                    sp = {"initial_available": sr.get("initial_available", 0), "demand_daily": dem,
                          "arrivals": arrs, "lost_sales": lost_policy,
                          "start_date": spec.get("start_date", "") or sr.get("start_date", ""),
                          "store_id": sr.get("store_id", ""), "sku": sr.get("sku", "")}
                    r = _simulate_sales_one(sp)
                    total_lost += r["lost_sales_total"]; total_short += r["shortage_units_total"]; total_backlog += r["backlog"]
                    total_fulfilled += r["fulfilled_total"]; total_ending += r["ending_inventory"]
                ok_count += 1
                losts.append(total_lost); shortages.append(total_short); backlogs.append(total_backlog)
                fulfilleds.append(total_fulfilled); endings.append(total_ending)
                costs.append(total_lost * lost_penalty + float(st.get("fixed_cost", 0)) + float(st.get("variable_cost", 0)))
            except Exception:
                continue
        def quant(vals, q):
            if not vals: return None
            a = sorted(vals); idx = min(len(a)-1, max(0, int(math.ceil(q*len(a)))-1)); return a[idx]
        pstock = sum(1 for x in shortages if x > 0) / ok_count if ok_count else None
        per_strategy.append({"id": st.get("id", ""), "label": st.get("label", st.get("id", "")),
                             "valid_samples": ok_count,
                             "prob_stockout": pstock,
                             "expected_lost_sales": (sum(losts)/len(losts)) if losts else None,
                             "p50_lost_sales": quant(losts, .5), "p90_lost_sales": quant(losts, .9),
                             "p95_lost_sales": quant(losts, .95),
                             "expected_stockout_units": (sum(shortages)/len(shortages)) if shortages else None,
                             "expected_backlog": (sum(backlogs)/len(backlogs)) if backlogs else None,
                             "expected_total_cost": (sum(costs)/len(costs)) if costs else None,
                             "p50_total_cost": quant(costs, .5), "p90_total_cost": quant(costs, .9),
                             "sample_lost_sales": losts,
                             "sample_shortage_units": shortages})
    result["strategies"] = per_strategy
    return result


def simulate_manufacturing(spec):
    """Lightweight Job-shop DES with SimPy queues.

    A task is eligible when all predecessors completed and ready_min≤now. A
    machine queue is a SimPy Store; machine processes pull jobs, wait duration
    and complete. Shutdown windows are represented by a blackout process that
    can force a machine to wait (new starts after blackout). No CP-SAT is used
    here: this is the execution-consequence model, not the planner.
    """
    tasks = spec.get("tasks", []); machines = list(spec.get("machines", []))
    horizon = int(spec.get("horizon_min", 1440))
    if not tasks or not machines:
        raise ValueError("simulate_manufacturing 需要 tasks 和 machines")
    byid = {t["task_id"]: t for t in tasks}
    succ = defaultdict(list)
    for t in tasks:
        for p in t.get("predecessors", []):
            succ[p].append(t["task_id"])
    env = simpy.Environment()
    queues = {m: simpy.Store(env) for m in machines}
    busy_until = {m: 0 for m in machines}
    machine_processes = {}
    started = {}; finished = {}; events = []
    avail_windows = spec.get("available_windows", {})
    downtime = spec.get("downtime", [])
    def next_available(m, earliest, dur):
        # find first gap in machine availability; absent windows = contiguous
        windows = avail_windows.get(m)
        if not windows:
            windows = [[0, horizon]]
        # convert downtime to bound holes by subtracting overlapping intervals from each window
        holes = [(d["start_min"], d["end_min"]) for d in downtime if d.get("machine_id") == m]
        t = earliest
        while True:
            placed = False
            for w0, w1 in windows:
                lim = [ (max(w0, h0), min(w1, h1)) for h0,h1 in holes ]
                # scan interval [w0,w1] skipping blackout holes
                pos = max(t, w0); changed = False
                for h0,h1 in sorted(lim):
                    if pos + dur <= h0: return pos
                    if pos < h1 and pos + dur > h0: pos = max(pos, h1); changed = True
                if pos + dur <= w1: return pos
            if t > horizon: return None
            t += 1
            if t - earliest > horizon * 2: return None
    def try_release(tid):
        t = byid[tid]
        if tid in started or tid in finished: return
        if any(p not in finished for p in t.get("predecessors", [])): return
        if t.get("ready_min", 0) > env.now: 
            env.process(later_release(tid, t.get("ready_min", 0))); return
        opts = t.get("options") or [{"machine_id": m, "duration": next(iter(t.get("durations", {}).values()), 0)} for m in machines]
        # Greedy choose machine whose queue is shortest (stable by machine order).
        cand = sorted(opts, key=lambda o: (o.get("duration", 0), o.get("machine_id", "")))[0]
        m = cand.get("machine_id"); d = int(cand.get("duration", 0))
        env.process(run_on(m, tid, d))
    def later_release(tid, at):
        yield env.timeout(max(0, at - env.now)); try_release(tid)
    def run_on(m, tid, dur):
        yield queues[m].put((tid, dur, env.now))
    def machine_loop(m):
        while True:
            tid, dur, queued_at = yield queues[m].get()
            start = next_available(m, max(busy_until[m], queued_at, byid[tid].get("ready_min", 0)), dur)
            if start is None:
                events.append({"kind":"unplaced","task_id":tid,"machine":m}); continue
            if start > env.now: yield env.timeout(start - env.now)
            started[tid] = start; events.append({"kind":"start","task_id":tid,"machine":m,"at":start,"queue_wait":start-queued_at})
            yield env.timeout(dur)
            end = env.now; finished[tid] = end; busy_until[m] = end
            events.append({"kind":"finish","task_id":tid,"machine":m,"at":end})
            for s in succ.get(tid, []): try_release(s)
            if all(x in finished for x in byid):
                # allow all pending processes to settle at this timestamp
                pass
    for m in machines: machine_processes[m] = env.process(machine_loop(m))
    env.process((lambda: (yield env.timeout(0), [try_release(t["task_id"]) for t in tasks if not t.get("predecessors")], None))())
    # Stop when all completed or horizon; run in chunks using env.run(until=...) would require timeouts. Simulate day by day.
    while len(finished) < len(tasks) and env.now <= horizon:
        env.run(until=env.now + 30)
        # release any task whose predecessors complete (safe idempotent)
        before = len(finished)
        for t in tasks:
            if t["task_id"] not in started and t["task_id"] not in finished and all(p in finished for p in t.get("predecessors", [])) and t.get("ready_min", 0) <= env.now:
                try_release(t["task_id"])
        if len(finished) == before and env.now >= horizon: break
    # completion by order
    orders = spec.get("orders", [])
    by_order = defaultdict(list)
    for t in tasks: by_order[t.get("order_id", "")].append(t["task_id"])
    order_rows=[]; wtd=0
    for o in orders:
        ids=by_order.get(o.get("order_id",""),[]); end=max(finished.get(x, None) for x in ids) if ids and all(x in finished for x in ids) else None
        tard=max(0, end-o.get("due_min",0)) if end is not None else None
        if tard is not None: wtd += tard*o.get("weight",1)
        order_rows.append({"order_id":o.get("order_id"),"completion_min":end,"due_min":o.get("due_min"),"tardiness_min":tard,"weight":o.get("weight",1)})
    makespan=max(finished.values()) if finished else None
    return {"engine":"simpy","simpy_version":SIMPY_VERSION,"task_count":len(tasks),"completed":len(finished),"makespan":makespan,
            "weighted_tardiness":wtd if len(finished)==len(tasks) else None,"orders":order_rows,
            "task_rows":[{"task_id":t["task_id"],"order_id":t.get("order_id"),"start_min":started.get(t["task_id"]),"end_min":finished.get(t["task_id"])} for t in tasks],
            "events":sorted(events,key=lambda e:(e.get("at", 10**9), e.get("kind","")))[:2000],
            "note":"SimPy execution-consequence simulation (not the CP-SAT plan). Machine choice is first eligible by duration; not an optimiser."}


def main():
    if len(sys.argv) < 2: bad("usage: decision_engine.py <action>")
    action = sys.argv[1]
    try:
        data = json.load(sys.stdin)
        if action == "simulate_sales": r = simulate_sales(data)
        elif action == "risk_sales": r = risk_sales(data)
        elif action == "simulate_manufacturing": r = simulate_manufacturing(data)
        else: raise ValueError("unknown action " + action)
        out({"ok": True, "action": action, "result": r})
    except SystemExit: raise
    except Exception as e:
        out({"ok": False, "error": {"code":"engine_error","message":type(e).__name__ + ": " + str(e)}})
        sys.exit(2)

if __name__ == "__main__":
    main()
