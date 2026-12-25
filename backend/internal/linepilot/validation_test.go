package linepilot

import (
	"path/filepath"
	"strings"
	"testing"
)

func validScheduleFixture() (ScheduleSnapshot, ScheduleResult) {
	snap := ScheduleSnapshot{
		ProtocolVersion: 1, HorizonMin: 100,
		Orders:    []SnapshotOrder{{OrderID: "O1", Customer: "C", DueMin: 20, Weight: 2, TerminalTaskIDs: []string{"T1"}}},
		Resources: []SnapshotResource{{ID: "M1", Name: "M1", Windows: [][2]int{{0, 100}}}},
		Tasks: []SnapshotTask{{TaskID: "T1", WorkOrderID: "W1", OrderID: "O1", ItemID: "X", Seq: 10, Name: "op",
			Candidates: []string{"M1"}, Durations: map[string]int{"M1": 10}, Predecessors: []string{},
			MinStart: 5, MaterialReadyMin: 5, DueMin: 20, Weight: 2, QueuePosition: 1}},
		WorkOrders: []SnapshotWorkOrder{{WorkOrderID: "W1", OrderID: "O1", ItemID: "X", Qty: 1, TaskIDs: []string{"T1"}}},
	}
	res := ScheduleResult{ProtocolVersion: 1, Method: "cpsat", Status: "OPTIMAL", Feasible: true, Optimal: true,
		Assignments: []Assignment{{TaskID: "T1", MachineID: "M1", StartMin: 5, EndMin: 15}},
		Metrics:     ScheduleMetrics{WeightedTardiness: 0, Makespan: 15, OnTimeOrders: 1, TotalOrders: 1, TardinessOrders: 0, TotalTasks: 1, ScheduledTasks: 1},
		Orders:      []OrderMetric{{OrderID: "O1", CompletionMin: 15, DueMin: 20, Weight: 2, TardinessMin: 0}}}
	return snap, res
}

func TestValidateScheduleAcceptsValidResult(t *testing.T) {
	snap, res := validScheduleFixture()
	if err := ValidateSchedule(snap, &res); err != nil {
		t.Fatalf("valid schedule rejected: %v", err)
	}
	if !res.Verified {
		// ValidateSchedule itself doesn't set Verified; runSolver does. This is only a sanity check.
	}
}

func TestValidateScheduleRejectsCounterexamples(t *testing.T) {
	cases := []struct {
		name   string
		mutate func(*ScheduleSnapshot, *ScheduleResult)
		want   string
	}{
		{"missing task", func(_ *ScheduleSnapshot, r *ScheduleResult) { r.Assignments = nil }, "must assign every task"},
		{"machine conflict", func(s *ScheduleSnapshot, r *ScheduleResult) {
			s.Tasks = append(s.Tasks, SnapshotTask{TaskID: "T2", WorkOrderID: "W2", OrderID: "O2", Candidates: []string{"M1"}, Durations: map[string]int{"M1": 10}, DueMin: 20, Weight: 1})
			s.Orders = append(s.Orders, SnapshotOrder{OrderID: "O2", DueMin: 20, Weight: 1, TerminalTaskIDs: []string{"T2"}})
			r.Assignments = append(r.Assignments, Assignment{TaskID: "T2", MachineID: "M1", StartMin: 10, EndMin: 20})
			r.Metrics.TotalTasks, r.Metrics.ScheduledTasks, r.Metrics.TotalOrders, r.Metrics.OnTimeOrders = 2, 2, 2, 2
			r.Metrics.Makespan = 20
			r.Orders = append(r.Orders, OrderMetric{OrderID: "O2", CompletionMin: 20, DueMin: 20, Weight: 1, TardinessMin: 0})
		}, "conflict"},
		{"material used early", func(_ *ScheduleSnapshot, r *ScheduleResult) {
			r.Assignments[0].StartMin, r.Assignments[0].EndMin = 0, 10
		}, "release/material-ready"},
		{"precedence violates", func(s *ScheduleSnapshot, r *ScheduleResult) {
			s.Tasks[0].Predecessors = []string{"T0"}
			s.Resources = append(s.Resources, SnapshotResource{ID: "M2", Name: "M2", Windows: [][2]int{{0, 100}}})
			s.Tasks = append(s.Tasks, SnapshotTask{TaskID: "T0", WorkOrderID: "W0", OrderID: "O1", Candidates: []string{"M2"}, Durations: map[string]int{"M2": 10}, MinStart: 5, MaterialReadyMin: 5, DueMin: 20, Weight: 2})
			r.Assignments = append(r.Assignments, Assignment{TaskID: "T0", MachineID: "M2", StartMin: 5, EndMin: 15})
			r.Metrics.TotalTasks, r.Metrics.ScheduledTasks = 2, 2
		}, "precedence violated"},
		{"forged objective", func(_ *ScheduleSnapshot, r *ScheduleResult) { r.Metrics.WeightedTardiness = 1 }, "reported metrics do not match"},
		{"optimal claimed by heuristic", func(_ *ScheduleSnapshot, r *ScheduleResult) { r.Method = "edd" }, "heuristic cannot claim optimality"},
		{"window crossing", func(s *ScheduleSnapshot, r *ScheduleResult) {
			s.Resources[0].Windows = [][2]int{{0, 8}, {10, 100}}
			r.Assignments[0].StartMin, r.Assignments[0].EndMin = 5, 15
			r.Metrics.Makespan = 15
		}, "crosses a shift, downtime or horizon boundary"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			snap, res := validScheduleFixture()
			tc.mutate(&snap, &res)
			err := ValidateSchedule(snap, &res)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("want error containing %q, got %v", tc.want, err)
			}
		})
	}
}

func TestValidateScheduleAllowsActualLockedDuration(t *testing.T) {
	// An executed task may have real elapsed time longer than its routing
	// duration (for example, because it was paused). Locked history must stay
	// fixed and validators must not rewrite it to planned duration.
	snap, res := validScheduleFixture()
	st, en := 5, 30
	snap.Tasks[0].Locked = true
	snap.Tasks[0].FixedStart, snap.Tasks[0].FixedEnd, snap.Tasks[0].FixedMachineID = &st, &en, "M1"
	// The routing duration is 10 but the actual fixed interval is 25 min.
	res.Assignments[0].EndMin = 30
	res.Metrics.Makespan = 30
	res.Orders[0].CompletionMin = 30
	snap.Orders[0].DueMin = 40
	res.Orders[0].DueMin = 40
	res.Orders[0].TardinessMin = 0
	if err := ValidateSchedule(snap, &res); err != nil {
		t.Fatalf("locked actual interval rejected: %v", err)
	}
}

func TestFindCycle(t *testing.T) {
	if cyc := findCycle(map[string][]string{"A": {"B"}, "B": {"A"}}); len(cyc) < 3 {
		t.Fatalf("2-node cycle not returned: %v", cyc)
	}
	if cyc := findCycle(map[string][]string{"A": {"B"}, "B": {"C"}, "C": {}}); len(cyc) != 0 {
		t.Fatalf("acyclic graph reported cycle: %v", cyc)
	}
	if _, err := mrpTopoOrder(map[string]MRPItem{"A": {ID: "A"}, "B": {ID: "B"}}, map[string][]MRPBOMLine{"A": {{ChildItem: "B", QtyPer: 1}}, "B": {{ChildItem: "A", QtyPer: 1}}}); err == nil {
		t.Fatal("MRP accepted a BOM cycle")
	}
}

func TestOperationDurationRounding(t *testing.T) {
	if got := operationDuration(15, 2, 10, 100); got != 35 {
		t.Fatalf("base duration: %d", got)
	}
	// 20 + ceil(4*10/1.25) = 20 + 32
	if got := operationDuration(20, 4, 10, 125); got != 52 {
		t.Fatalf("speed factor duration: %d", got)
	}
	if got := operationDuration(5, 3, 1, 200); got != 7 { // 5 + ceil(1.5)
		t.Fatalf("ceil duration: %d", got)
	}
}

func TestOpenDBIntegrityAndWAL(t *testing.T) {
	path := filepath.Join(t.TempDir(), "relative-test.db")
	db, err := OpenDB(path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var integrity string
	if err := db.QueryRow(`PRAGMA integrity_check`).Scan(&integrity); err != nil || integrity != "ok" {
		t.Fatalf("integrity check: %q / %v", integrity, err)
	}
	var mode string
	if err := db.QueryRow(`PRAGMA journal_mode`).Scan(&mode); err != nil || !strings.EqualFold(mode, "wal") {
		t.Fatalf("journal_mode = %q, %v", mode, err)
	}
	var fk int
	if err := db.QueryRow(`PRAGMA foreign_keys`).Scan(&fk); err != nil || fk != 1 {
		t.Fatalf("foreign_keys = %d, %v", fk, err)
	}
}
