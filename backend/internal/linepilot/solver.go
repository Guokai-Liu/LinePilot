package linepilot

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os/exec"
	"sort"
	"strings"
	"time"
)

const solverProtocolVersion = 1

type SolverConfig struct {
	Python       string
	Script       string
	TimeLimitSec int
	Workers      int
	Seed         int
}

func (c SolverConfig) withDefaults() SolverConfig {
	if c.TimeLimitSec <= 0 {
		c.TimeLimitSec = 5
	}
	if c.Workers <= 0 {
		c.Workers = 1
	}
	if c.Seed == 0 {
		c.Seed = 42
	}
	return c
}

type solverRequest struct {
	ProtocolVersion int              `json:"protocol_version"`
	Method          string           `json:"method"`
	Snapshot        ScheduleSnapshot `json:"snapshot"`
	Options         solverOptions    `json:"options"`
}

type solverOptions struct {
	TimeLimitSec int `json:"time_limit_sec"`
	Workers      int `json:"workers"`
	Seed         int `json:"seed"`
}

// runSolver executes the independent Python process with a JSON document on
// stdin. No shell is involved and no snapshot/user value becomes argv.
func runSolver(ctx context.Context, cfg SolverConfig, snapshot ScheduleSnapshot, method string) (ScheduleResult, string, error) {
	cfg = cfg.withDefaults()
	if strings.TrimSpace(cfg.Python) == "" || strings.TrimSpace(cfg.Script) == "" {
		return ScheduleResult{}, "", errors.New("solver is not configured (set LINE_PILOT_SOLVER_PYTHON and LINE_PILOT_SOLVER_SCRIPT)")
	}
	payload, err := json.Marshal(solverRequest{
		ProtocolVersion: solverProtocolVersion,
		Method:          method,
		Snapshot:        snapshot,
		Options:         solverOptions{TimeLimitSec: cfg.TimeLimitSec, Workers: cfg.Workers, Seed: cfg.Seed},
	})
	if err != nil {
		return ScheduleResult{}, "", err
	}
	cmd := exec.CommandContext(ctx, cfg.Python, cfg.Script)
	cmd.Stdin = bytes.NewReader(payload)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	cmd.WaitDelay = 2 * time.Second
	if err := cmd.Run(); err != nil {
		var ee *exec.ExitError
		if errors.As(err, &ee) {
			// A structured ERROR result may still be on stdout. Return it if valid.
			var res ScheduleResult
			if jerr := json.Unmarshal(stdout.Bytes(), &res); jerr == nil && res.ProtocolVersion == solverProtocolVersion && res.Status == "ERROR" {
				return res, stderr.String(), fmt.Errorf("solver reported error: %s", res.Diagnostics)
			}
		}
		return ScheduleResult{}, stderr.String(), fmt.Errorf("solver process failed: %w; stderr: %s", err, trimForLog(stderr.String()))
	}
	var res ScheduleResult
	if err := json.Unmarshal(stdout.Bytes(), &res); err != nil {
		return ScheduleResult{}, stderr.String(), fmt.Errorf("solver stdout is not valid JSON: %w (stderr: %s)", err, trimForLog(stderr.String()))
	}
	if res.ProtocolVersion != solverProtocolVersion {
		return res, stderr.String(), fmt.Errorf("solver protocol version mismatch: got %d", res.ProtocolVersion)
	}
	if res.Method != method {
		return res, stderr.String(), fmt.Errorf("solver method mismatch: asked %s got %s", method, res.Method)
	}
	if err := ValidateSchedule(snapshot, &res); err != nil {
		return res, stderr.String(), fmt.Errorf("independent schedule validation failed: %w", err)
	}
	res.Verified = true
	return res, stderr.String(), nil
}

func trimForLog(s string) string {
	s = strings.TrimSpace(s)
	if len(s) > 800 {
		return s[:800] + "…"
	}
	return s
}

// ValidateSchedule is the Go-side gate. It never trusts solver-reported metrics:
// every interval, precedence, machine window, material release and objective
// value is recomputed from the immutable snapshot before a candidate is stored.
func ValidateSchedule(snapshot ScheduleSnapshot, res *ScheduleResult) error {
	if res.ProtocolVersion != solverProtocolVersion {
		return fmt.Errorf("protocol_version must be %d", solverProtocolVersion)
	}
	switch res.Method {
	case "fcfs", "edd", "spt", "cpsat":
	default:
		return fmt.Errorf("unknown method %q", res.Method)
	}
	if res.Optimal && res.Method != "cpsat" {
		return fmt.Errorf("a heuristic cannot claim optimality")
	}
	switch res.Status {
	case "OPTIMAL", "FEASIBLE", "INFEASIBLE", "TIMEOUT_NO_SOLUTION", "HEURISTIC_FAILED", "ERROR", "CANCELLED":
	default:
		return fmt.Errorf("unknown solver status %q", res.Status)
	}
	if res.Status == "ERROR" {
		return nil
	}
	if !res.Feasible {
		if res.Optimal {
			return fmt.Errorf("infeasible result marked optimal")
		}
		return nil
	}
	if res.Status == "INFEASIBLE" || res.Status == "TIMEOUT_NO_SOLUTION" || res.Status == "HEURISTIC_FAILED" || res.Status == "CANCELLED" {
		return fmt.Errorf("status %s conflicts with feasible=true", res.Status)
	}
	if res.Status == "OPTIMAL" && (!res.Optimal || res.Method != "cpsat") {
		return fmt.Errorf("OPTIMAL status requires CP-SAT optimal=true")
	}
	if res.Method == "cpsat" && res.Status == "FEASIBLE" && res.Optimal {
		return fmt.Errorf("FEASIBLE status cannot be marked optimal")
	}

	taskByID := make(map[string]*SnapshotTask, len(snapshot.Tasks))
	for i := range snapshot.Tasks {
		t := &snapshot.Tasks[i]
		if _, exists := taskByID[t.TaskID]; exists {
			return fmt.Errorf("duplicate task_id in snapshot: %s", t.TaskID)
		}
		taskByID[t.TaskID] = t
	}
	resourceByID := make(map[string]*SnapshotResource, len(snapshot.Resources))
	for i := range snapshot.Resources {
		r := &snapshot.Resources[i]
		resourceByID[r.ID] = r
	}
	assign := make(map[string]Assignment, len(res.Assignments))
	for _, a := range res.Assignments {
		if _, exists := assign[a.TaskID]; exists {
			return fmt.Errorf("duplicate assignment for %s", a.TaskID)
		}
		t, ok := taskByID[a.TaskID]
		if !ok {
			return fmt.Errorf("assignment references unknown task %s", a.TaskID)
		}
		assign[a.TaskID] = a
		_ = t
	}
	if len(assign) != len(snapshot.Tasks) {
		return fmt.Errorf("complete candidate must assign every task: got %d of %d", len(assign), len(snapshot.Tasks))
	}
	// Resource conflicts.
	busy := make(map[string][]Assignment)
	for _, a := range res.Assignments {
		t := taskByID[a.TaskID]
		if a.EndMin <= a.StartMin {
			return fmt.Errorf("task %s has non-positive duration", a.TaskID)
		}
		expected, ok := t.Durations[a.MachineID]
		if !ok {
			return fmt.Errorf("task %s assigned to non-candidate machine %s", a.TaskID, a.MachineID)
		}
		// A task that was executed or explicitly locked is a historical fixed
		// interval. Its actual elapsed time may include pause/wait and therefore
		// need not equal the routing's planned duration; the fixed pair is the
		// authority for those tasks. Unlocked planned tasks must use the exact
		// routing duration for the chosen machine.
		if !t.Locked && a.EndMin-a.StartMin != expected {
			return fmt.Errorf("task %s duration %d does not match duration %d on %s", a.TaskID, a.EndMin-a.StartMin, expected, a.MachineID)
		}
		if _, ok := resourceByID[a.MachineID]; !ok {
			return fmt.Errorf("task %s assigned to unknown resource %s", a.TaskID, a.MachineID)
		}
		if a.StartMin < 0 {
			return fmt.Errorf("task %s starts before time origin", a.TaskID)
		}
		if t.Locked {
			if t.FixedStart == nil || t.FixedEnd == nil || t.FixedMachineID == "" {
				return fmt.Errorf("locked task %s lacks fixed interval", t.TaskID)
			}
			if a.MachineID != t.FixedMachineID || a.StartMin != *t.FixedStart || a.EndMin != *t.FixedEnd {
				return fmt.Errorf("locked task %s was moved", t.TaskID)
			}
		} else {
			if a.StartMin < t.MinStart || a.StartMin < t.MaterialReadyMin {
				return fmt.Errorf("task %s starts before release/material-ready time", t.TaskID)
			}
			windows := resourceByID[a.MachineID].Windows
			inside := false
			for _, w := range windows {
				if a.StartMin >= w[0] && a.EndMin <= w[1] {
					inside = true
					break
				}
			}
			if !inside {
				return fmt.Errorf("task %s crosses a shift, downtime or horizon boundary on %s", a.TaskID, a.MachineID)
			}
		}
		busy[a.MachineID] = append(busy[a.MachineID], a)
	}
	for machine, list := range busy {
		sort.Slice(list, func(i, j int) bool {
			if list[i].StartMin == list[j].StartMin {
				return list[i].TaskID < list[j].TaskID
			}
			return list[i].StartMin < list[j].StartMin
		})
		for i := 1; i < len(list); i++ {
			if list[i].StartMin < list[i-1].EndMin {
				return fmt.Errorf("machine %s conflict between %s and %s", machine, list[i-1].TaskID, list[i].TaskID)
			}
		}
	}
	for i := range snapshot.Tasks {
		t := &snapshot.Tasks[i]
		a := assign[t.TaskID]
		for _, pred := range t.Predecessors {
			pa, ok := assign[pred]
			if !ok {
				return fmt.Errorf("predecessor %s of %s missing", pred, t.TaskID)
			}
			if pa.EndMin > a.StartMin {
				return fmt.Errorf("precedence violated: %s ends at %d after %s starts at %d", pred, pa.EndMin, t.TaskID, a.StartMin)
			}
		}
	}
	if snapshot.HorizonMin > 0 {
		for _, a := range res.Assignments {
			if a.EndMin > snapshot.HorizonMin {
				return fmt.Errorf("task %s ends after horizon", a.TaskID)
			}
		}
	}
	// Independently recompute order outcomes and objective.
	taskIDsByOrder := make(map[string][]string)
	successors := make(map[string][]string)
	for i := range snapshot.Tasks {
		t := &snapshot.Tasks[i]
		taskIDsByOrder[t.OrderID] = append(taskIDsByOrder[t.OrderID], t.TaskID)
		for _, pred := range t.Predecessors {
			successors[pred] = append(successors[pred], t.TaskID)
		}
	}
	orderMetrics := make([]OrderMetric, 0, len(snapshot.Orders))
	weighted, onTime, lateCount, totalOrders := 0, 0, 0, 0
	onTimeSet := map[string]bool{}
	lateSet := map[string]bool{}
	for _, o := range snapshot.Orders {
		tids := taskIDsByOrder[o.OrderID]
		if len(tids) == 0 {
			return fmt.Errorf("order %s has no tasks; cannot omit an order from objective", o.OrderID)
		}
		terminal := o.TerminalTaskIDs
		if len(terminal) == 0 {
			for _, tid := range tids {
				isTerminal := true
				for _, s := range successors[tid] {
					if _, inOrder := taskByID[s]; inOrder && taskByID[s].OrderID == o.OrderID {
						isTerminal = false
						break
					}
				}
				if isTerminal {
					terminal = append(terminal, tid)
				}
			}
		}
		if len(terminal) == 0 {
			return fmt.Errorf("order %s has no terminal task", o.OrderID)
		}
		completion := 0
		for _, tid := range terminal {
			if _, ok := taskByID[tid]; !ok {
				return fmt.Errorf("order %s terminal task %s missing", o.OrderID, tid)
			}
			if assign[tid].EndMin > completion {
				completion = assign[tid].EndMin
			}
		}
		tard := completion - o.DueMin
		if tard < 0 {
			tard = 0
		}
		weighted += o.Weight * tard
		totalOrders++
		if tard == 0 {
			onTime++
			onTimeSet[o.OrderID] = true
		} else {
			lateCount++
			lateSet[o.OrderID] = true
		}
		orderMetrics = append(orderMetrics, OrderMetric{OrderID: o.OrderID, CompletionMin: completion, DueMin: o.DueMin, Weight: o.Weight, TardinessMin: tard})
	}
	makespan := 0
	for _, a := range res.Assignments {
		if a.EndMin > makespan {
			makespan = a.EndMin
		}
	}
	computed := ScheduleMetrics{
		WeightedTardiness: weighted,
		Makespan:          makespan,
		OnTimeOrders:      onTime,
		TotalOrders:       totalOrders,
		TardinessOrders:   lateCount,
		TotalTasks:        len(snapshot.Tasks),
		ScheduledTasks:    len(res.Assignments),
	}
	if res.Metrics.WeightedTardiness != computed.WeightedTardiness ||
		res.Metrics.Makespan != computed.Makespan ||
		res.Metrics.OnTimeOrders != computed.OnTimeOrders ||
		res.Metrics.TotalOrders != computed.TotalOrders ||
		res.Metrics.TardinessOrders != computed.TardinessOrders ||
		res.Metrics.TotalTasks != computed.TotalTasks ||
		res.Metrics.ScheduledTasks != computed.ScheduledTasks {
		return fmt.Errorf("reported metrics do not match independently recomputed objective")
	}
	// Report rows from the solver are advisory; make sure the key fields agree.
	reportedByID := make(map[string]OrderMetric)
	for _, om := range res.Orders {
		reportedByID[om.OrderID] = om
	}
	for _, om := range orderMetrics {
		r, ok := reportedByID[om.OrderID]
		if !ok || r.CompletionMin != om.CompletionMin || r.TardinessMin != om.TardinessMin || r.Weight != om.Weight || r.DueMin != om.DueMin {
			return fmt.Errorf("reported order metric for %s does not match computed value", om.OrderID)
		}
	}
	if len(reportedByID) != len(orderMetrics) {
		return fmt.Errorf("reported order count does not match snapshot orders")
	}
	res.Metrics = computed
	res.Orders = orderMetrics
	return nil
}
