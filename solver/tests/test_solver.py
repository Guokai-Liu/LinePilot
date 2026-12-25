"""Acceptance checks for the scheduler, using only locally supplied fixtures."""
from __future__ import annotations

import csv
import json
import pathlib
import sys
import unittest

HERE = pathlib.Path(__file__).resolve().parent
SOLVER_DIR = HERE.parent
FIXTURES = SOLVER_DIR.parent / "fixtures" / "acceptance"
sys.path.insert(0, str(SOLVER_DIR))

import solver  # noqa: E402


def read_csv(name):
    with (FIXTURES / name).open(encoding="utf-8-sig", newline="") as fh:
        return list(csv.DictReader(fh))


def single_machine_snapshot(with_downtime=True):
    jobs = read_csv("jobs.csv")
    tasks, orders, busy_windows = [], [], [[0, 120], [150, 480]] if with_downtime else [[0, 480]]
    for row in jobs:
        jid = row["job_id"]
        duration = int(row["duration_min"])
        tasks.append({
            "task_id": jid, "order_id": jid, "work_order_id": "WO-" + jid, "item_id": jid,
            "seq": 10, "code": "10", "name": jid, "qty": 1,
            "candidates": ["TEST-01"], "durations": {"TEST-01": duration},
            "predecessors": [], "min_start": int(row["ready_min"]),
            "material_ready_min": int(row["ready_min"]), "material_blocked": False,
            "due_min": int(row["due_min"]), "weight": int(row["weight"]),
            "queue_position": int(row["queue_position"]), "locked": False,
        })
        orders.append({"order_id": jid, "due_min": int(row["due_min"]), "weight": int(row["weight"])})
    return {
        "protocol_version": 1, "instance_id": "acceptance-jobs", "horizon_min": 480,
        "orders": orders, "tasks": tasks,
        "resources": [{"id": "TEST-01", "name": "TEST-01", "windows": busy_windows}],
    }


class AcceptanceJobs(unittest.TestCase):
    @classmethod
    def setUpClass(cls):
        cls.snapshot = single_machine_snapshot(True)
        cls.expected = json.loads((FIXTURES / "manual_expected.json").read_text(encoding="utf-8"))["single_machine_all_orders"]

    def test_heuristics_match_manual(self):
        for method, expected in [("fcfs", 360), ("edd", 60), ("spt", 30)]:
            res = solver.solve_snapshot(self.snapshot, method)
            self.assertTrue(res["feasible"], method)
            self.assertFalse(res["optimal"], method)
            self.assertEqual(res["metrics"]["weighted_tardiness"], expected, method)

    def test_cpsat_optimal_uses_downtime(self):
        res = solver.solve_snapshot(self.snapshot, "cpsat", time_limit_sec=5, workers=1, seed=42)
        self.assertEqual(res["status"], "OPTIMAL")
        self.assertTrue(res["optimal"])
        self.assertEqual(res["metrics"]["weighted_tardiness"], 30)
        # Every interval is fully inside [0,120] or [150,480], and J2/J3/J1 or J3/J2/J1 is optimal.
        for a in res["assignments"]:
            self.assertTrue((a["start_min"] >= 0 and a["end_min"] <= 120) or
                            (a["start_min"] >= 150 and a["end_min"] <= 480), a)

    def test_without_downtime_is_zero(self):
        snap = single_machine_snapshot(False)
        res = solver.solve_snapshot(snap, "cpsat", time_limit_sec=5, workers=1, seed=42)
        self.assertEqual(res["status"], "OPTIMAL")
        self.assertEqual(res["metrics"]["weighted_tardiness"], 0)
        self.assertEqual(solver.solve_snapshot(snap, "edd")["metrics"]["weighted_tardiness"], 0)

    def test_no_requirement_to_fake_improvement(self):
        spt = solver.solve_snapshot(self.snapshot, "spt")["metrics"]["weighted_tardiness"]
        cp = solver.solve_snapshot(self.snapshot, "cpsat")["metrics"]["weighted_tardiness"]
        self.assertLessEqual(cp, spt)
        self.assertEqual(cp, spt)


class EdgeCases(unittest.TestCase):
    def test_window_too_small_is_infeasible_not_timeout(self):
        snap = {
            "protocol_version": 1, "horizon_min": 100,
            "orders": [{"order_id": "O1", "due_min": 100, "weight": 1}],
            "resources": [{"id": "M1", "windows": [[0, 30]]}],
            "tasks": [{"task_id": "T1", "order_id": "O1", "candidates": ["M1"],
                       "durations": {"M1": 40}, "predecessors": [], "min_start": 0,
                       "material_ready_min": 0, "material_blocked": False,
                       "due_min": 100, "weight": 1, "queue_position": 1, "locked": False}],
        }
        cp = solver.solve_snapshot(snap, "cpsat")
        self.assertEqual(cp["status"], "INFEASIBLE")
        self.assertFalse(cp["feasible"])
        self.assertIn("no_window", cp["reason_codes"])
        heur = solver.solve_snapshot(snap, "spt")
        self.assertEqual(heur["status"], "HEURISTIC_FAILED")
        self.assertFalse(heur["feasible"])

    def test_material_blocked_is_named(self):
        snap = {
            "protocol_version": 1, "horizon_min": 100,
            "orders": [{"order_id": "O1", "due_min": 100, "weight": 1}],
            "resources": [{"id": "M1", "windows": [[0, 100]]}],
            "tasks": [{"task_id": "T1", "order_id": "O1", "candidates": ["M1"],
                       "durations": {"M1": 10}, "predecessors": [], "min_start": 0,
                       "material_ready_min": 0, "material_blocked": True,
                       "due_min": 100, "weight": 1, "queue_position": 1, "locked": False}],
        }
        res = solver.solve_snapshot(snap, "cpsat")
        self.assertEqual(res["status"], "INFEASIBLE")
        self.assertIn("material_blocked", res["reason_codes"])

    def test_precedence_material_and_machine_choice(self):
        snap = {
            "protocol_version": 1, "horizon_min": 200,
            "orders": [{"order_id": "O1", "due_min": 80, "weight": 2}],
            "resources": [
                {"id": "A", "windows": [[0, 200]]},
                {"id": "B", "windows": [[0, 40], [80, 200]]},
            ],
            "tasks": [
                {"task_id": "T1", "order_id": "O1", "candidates": ["A", "B"],
                 "durations": {"A": 30, "B": 20}, "predecessors": [], "min_start": 0,
                 "material_ready_min": 25, "material_blocked": False,
                 "due_min": 80, "weight": 2, "queue_position": 1, "locked": False},
                {"task_id": "T2", "order_id": "O1", "candidates": ["A", "B"],
                 "durations": {"A": 40, "B": 30}, "predecessors": ["T1"], "min_start": 0,
                 "material_ready_min": 0, "material_blocked": False,
                 "due_min": 80, "weight": 2, "queue_position": 1, "locked": False},
            ],
        }
        res = solver.solve_snapshot(snap, "cpsat", time_limit_sec=5, workers=1, seed=7)
        self.assertTrue(res["feasible"])
        by = {a["task_id"]: a for a in res["assignments"]}
        self.assertGreaterEqual(by["T1"]["start_min"], 25)
        self.assertLessEqual(by["T1"]["end_min"], by["T2"]["start_min"])
        # B's first window cannot fit T1 (20m) after its material is ready at 10.
        if by["T1"]["machine_id"] == "B":
            self.assertGreaterEqual(by["T1"]["start_min"], 80)


if __name__ == "__main__":
    unittest.main()


class LockedSuccessorRegression(unittest.TestCase):
    def test_heuristic_never_returns_invalid_precedence_against_locked_successor(self):
        # FCFS dispatches Q first, then P cannot finish before the locked L
        # start. The heuristic must report failure rather than a schedule whose
        # precedence is violated (the exact bug caught by Go validation).
        snapshot = {
            "protocol_version": 1, "horizon_min": 100,
            "orders": [
                {"order_id": "O1", "due_min": 100, "weight": 1, "terminal_task_ids": ["L"]},
                {"order_id": "O2", "due_min": 100, "weight": 1, "terminal_task_ids": ["Q"]},
            ],
            "resources": [{"id": "M1", "windows": [[0, 100]]}],
            "tasks": [
                {"task_id": "Q", "order_id": "O2", "candidates": ["M1"], "durations": {"M1": 30},
                 "predecessors": [], "min_start": 0, "material_ready_min": 0, "material_blocked": False,
                 "due_min": 100, "weight": 1, "queue_position": 1, "locked": False},
                {"task_id": "P", "order_id": "O1", "candidates": ["M1"], "durations": {"M1": 40},
                 "predecessors": [], "min_start": 0, "material_ready_min": 0, "material_blocked": False,
                 "due_min": 100, "weight": 1, "queue_position": 2, "locked": False},
                {"task_id": "L", "order_id": "O1", "candidates": ["M1"], "durations": {"M1": 10},
                 "predecessors": ["P"], "min_start": 0, "material_ready_min": 0, "material_blocked": False,
                 "due_min": 100, "weight": 1, "queue_position": 3, "locked": True,
                 "fixed_start": 60, "fixed_end": 70, "fixed_machine_id": "M1"},
            ],
        }
        res = solver.solve_snapshot(snapshot, "fcfs")
        if res["feasible"]:
            by = {a["task_id"]: a for a in res["assignments"]}
            self.assertLessEqual(by["P"]["end_min"], by["L"]["start_min"])
        else:
            self.assertEqual(res["status"], "HEURISTIC_FAILED")
        # CP-SAT can choose P first and still finds a feasible optimum.
        cp = solver.solve_snapshot(snapshot, "cpsat", time_limit_sec=3, workers=1, seed=42)
        self.assertTrue(cp["feasible"])
        by = {a["task_id"]: a for a in cp["assignments"]}
        self.assertLessEqual(by["P"]["end_min"], by["L"]["start_min"])
