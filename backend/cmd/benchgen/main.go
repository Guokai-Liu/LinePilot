package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"flag"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"sort"
	"time"

	"linepilot/internal/linepilot"
)

type manifestEntry struct {
	InstanceID       string         `json:"instance_id"`
	Scenario         string         `json:"scenario"`
	ScenarioLabel    string         `json:"scenario_label"`
	Seed             int            `json:"seed"`
	File             string         `json:"file"`
	SHA256           string         `json:"sha256"`
	Orders           int            `json:"orders"`
	Tasks            int            `json:"tasks"`
	LockedTasks      int            `json:"locked_tasks"`
	LockedSignature  string         `json:"locked_signature"`
	LockedConsistent bool           `json:"locked_consistent"`
	Perturbation     map[string]any `json:"perturbation"`
	StateVersion     int            `json:"state_version"`
}

type manifest struct {
	ProtocolVersion int             `json:"protocol_version"`
	GeneratedAt     string          `json:"generated_at"`
	Description     string          `json:"description"`
	Scenarios       []string        `json:"scenarios"`
	SnapshotCount   int             `json:"snapshot_count"`
	Snapshots       []manifestEntry `json:"snapshots"`
}

func mustLocal(s string) string {
	t, err := time.Parse(time.RFC3339, s)
	if err != nil {
		panic(err)
	}
	return t.UTC().Format(time.RFC3339)
}

func lockedSignature(snap *linepilot.ScheduleSnapshot) (int, string) {
	locked := []map[string]any{}
	for _, t := range snap.Tasks {
		if t.Locked {
			locked = append(locked, map[string]any{"task_id": t.TaskID, "machine": t.FixedMachineID, "start": t.FixedStart, "end": t.FixedEnd})
		}
	}
	sort.Slice(locked, func(i, j int) bool { return fmt.Sprint(locked[i]["task_id"]) < fmt.Sprint(locked[j]["task_id"]) })
	raw, _ := json.Marshal(locked)
	sum := sha256.Sum256(raw)
	return len(locked), hex.EncodeToString(sum[:])
}

func writerJSON(path string, v any) error {
	raw, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(path, append(raw, '\n'), 0o644)
}

func main() {
	outDir := flag.String("out", "fixtures/benchmark/snapshots", "snapshot output directory")
	manifestPath := flag.String("manifest", "fixtures/benchmark/manifest.json", "manifest output")
	workDir := flag.String("work", "../env/benchbuild", "temporary DB work directory")
	python := flag.String("solver-python", os.Getenv("LINE_PILOT_SOLVER_PYTHON"), "solver Python")
	script := flag.String("solver-script", os.Getenv("LINE_PILOT_SOLVER_SCRIPT"), "solver.py path")
	timeLimit := flag.Int("seed-solve-seconds", 2, "solver limit while seeding")
	flag.Parse()
	if *python == "" || *script == "" {
		log.Fatal("--solver-python and --solver-script are required (the seeding path runs real solver jobs)")
	}
	if err := os.MkdirAll(*outDir, 0o755); err != nil {
		log.Fatal(err)
	}
	if err := os.MkdirAll(*workDir, 0o755); err != nil {
		log.Fatal(err)
	}
	cfg := linepilot.SolverConfig{Python: *python, Script: *script, TimeLimitSec: *timeLimit, Workers: 1, Seed: 42}
	ctx := context.Background()
	entries := []manifestEntry{}
	scenarios := []struct{ id, label string }{{"normal", "正常"}, {"urgent", "急单"}, {"downtime", "停机"}, {"material_delay", "来料延期"}}

	for _, sc := range scenarios {
		for seed := 1; seed <= 3; seed++ {
			instance := fmt.Sprintf("bench-%s-seed%d", sc.id, seed)
			dbDir, err := os.MkdirTemp(*workDir, "benchgen-")
			if err != nil {
				log.Fatal(err)
			}
			dbPath := filepath.Join(dbDir, "scenario.db")
			mgr, err := linepilot.NewManager(dbPath, cfg)
			if err != nil {
				log.Fatalf("%s: create seeded scenario: %v", instance, err)
			}
			svc := mgr.Current()
			func() {
				// Lock the earliest planned operation in every seed. All subsequent
				// perturbations must keep this fixed historical task unchanged.
				var woID string
				var seq int
				err := svc.DB.QueryRow(`SELECT o.work_order_id,o.seq FROM work_order_operations o JOIN work_orders w ON w.id=o.work_order_id
					WHERE o.status='pending' AND COALESCE(o.planned_start,'')<>'' ORDER BY o.planned_start,o.work_order_id,o.seq LIMIT 1`).Scan(&woID, &seq)
				if err != nil {
					log.Fatalf("%s: find lockable op: %v", instance, err)
				}
				if err := svc.SetWorkOrderLock(ctx, "benchgen", woID, linepilot.LockWorkOrderInput{Seq: &seq, Locked: true}); err != nil {
					log.Fatalf("%s: lock op: %v", instance, err)
				}
				baseline, err := svc.BuildSnapshot(ctx, instance)
				if err != nil {
					log.Fatalf("%s: baseline snapshot: %v", instance, err)
				}
				lockCount, lockSig := lockedSignature(baseline)
				var snap *linepilot.ScheduleSnapshot
				perturbation := map[string]any{}
				// Tuned benchmark demand dates (minutes relative to the fixed
				// 2027-03-01 08:00 +08:00 anchor). These extra pressures make the
				// paired objective discriminate; exact values are in each snapshot.
				duePairs := map[int][2]int{1: [2]int{3360, 4080}, 2: [2]int{3000, 3600}, 3: [2]int{3600, 4320}}
				tuneDue := func() error {
					anchor := time.Date(2027, 3, 1, 0, 0, 0, 0, time.UTC) // 08:00 +08:00
					vals := []struct {
						id, due string
						w       int
					}{
						{"SO-2401", anchor.Add(time.Duration(duePairs[seed][0]) * time.Minute).Format(time.RFC3339), 2},
						{"SO-2402", anchor.Add(time.Duration(duePairs[seed][1]) * time.Minute).Format(time.RFC3339), 3},
					}
					for _, v := range vals {
						w := v.w
						due := v.due
						if _, err := svc.UpdateOrder(ctx, "benchgen", v.id, linepilot.UpdateOrderInput{PriorityWeight: &w, DueAt: &due}); err != nil {
							return err
						}
					}
					return nil
				}
				switch sc.id {
				case "normal":
					if err := tuneDue(); err != nil {
						log.Fatalf("%s: tune base due dates: %v", instance, err)
					}
					perturbation = map[string]any{"kind": "normal", "tuned_due_min": map[string]int{"SO-2401": duePairs[seed][0], "SO-2402": duePairs[seed][1]}, "weights": map[string]int{"SO-2401": 2, "SO-2402": 3}}
					snap, err = svc.BuildSnapshot(ctx, instance)
				case "urgent":
					qty := 1 + seed
					dueBySeed := []string{"2027-03-05T12:00:00+08:00", "2027-03-04T15:00:00+08:00", "2027-03-04T12:00:00+08:00"}
					due := mustLocal(dueBySeed[seed-1])
					weight := 4 + seed
					_, err = svc.CreateUrgentOrder(ctx, "benchgen", linepilot.UrgentOrderInput{ID: fmt.Sprintf("SO-BENCH-URG-%d", seed), Customer: "Bench Urgent (fictional)", ItemID: "CTRL-A", Qty: qty, DueAt: due, PriorityWeight: weight})
					if err != nil {
						log.Fatalf("%s: urgent insert: %v", instance, err)
					}
					if err := tuneDue(); err != nil {
						log.Fatalf("%s: tune base due dates: %v", instance, err)
					}
					perturbation = map[string]any{"kind": "urgent_order", "order_id": fmt.Sprintf("SO-BENCH-URG-%d", seed), "item_id": "CTRL-A", "qty": qty, "due_at": due, "priority_weight": weight}
					snap, err = svc.BuildSnapshot(ctx, instance)
				case "downtime":
					if err := tuneDue(); err != nil {
						log.Fatalf("%s: tune base due dates: %v", instance, err)
					}
					starts := []string{"2027-03-03T10:00:00+08:00", "2027-03-03T13:00:00+08:00", "2027-03-04T08:00:00+08:00"}
					ends := []string{"2027-03-03T12:00:00+08:00", "2027-03-03T15:00:00+08:00", "2027-03-04T10:00:00+08:00"}
					cs, err := svc.CreatePlanCase(ctx, "benchgen", linepilot.CreatePlanCaseInput{Name: instance, Kind: "downtime", MachineID: "TEST-01", StartAt: mustLocal(starts[seed-1]), EndAt: mustLocal(ends[seed-1]), Reason: "benchmark planned maintenance"})
					if err != nil {
						log.Fatalf("%s: create downtime case: %v", instance, err)
					}
					raw := ""
					if err := svc.DB.QueryRow(`SELECT snapshot_json FROM planning_cases WHERE id=?`, cs.ID).Scan(&raw); err != nil {
						log.Fatalf("%s: read downtime snapshot: %v", instance, err)
					}
					snap = &linepilot.ScheduleSnapshot{}
					if err := json.Unmarshal([]byte(raw), snap); err != nil {
						log.Fatalf("%s: decode downtime snapshot: %v", instance, err)
					}
					perturbation = map[string]any{"kind": "downtime", "machine_id": "TEST-01", "start_at": mustLocal(starts[seed-1]), "end_at": mustLocal(ends[seed-1])}
				case "material_delay":
					if err := tuneDue(); err != nil {
						log.Fatalf("%s: tune base due dates: %v", instance, err)
					}
					var lineID int64
					var oldPromised string
					err := svc.DB.QueryRow(`SELECT pol.id,pol.promised_at FROM purchase_order_lines pol JOIN purchase_orders po ON po.id=pol.po_id
						WHERE po.status IN ('confirmed','partially_received') AND pol.qty_ordered>pol.qty_received AND pol.item_id='IC'
						ORDER BY pol.promised_at DESC,pol.id DESC LIMIT 1`).Scan(&lineID, &oldPromised)
					if err != nil {
						log.Fatalf("%s: find open IC PO line: %v", instance, err)
					}
					oldT, _ := time.Parse(time.RFC3339, oldPromised)
					newT := oldT.Add(time.Duration(24*seed) * time.Hour).Format(time.RFC3339)
					cs, err := svc.CreatePlanCase(ctx, "benchgen", linepilot.CreatePlanCaseInput{Name: instance, Kind: "material_delay", POLineID: lineID, NewPromisedAt: newT, Reason: "benchmark supplier delay"})
					if err != nil {
						log.Fatalf("%s: create material delay case: %v", instance, err)
					}
					raw := ""
					if err := svc.DB.QueryRow(`SELECT snapshot_json FROM planning_cases WHERE id=?`, cs.ID).Scan(&raw); err != nil {
						log.Fatalf("%s: read delay snapshot: %v", instance, err)
					}
					snap = &linepilot.ScheduleSnapshot{}
					if err := json.Unmarshal([]byte(raw), snap); err != nil {
						log.Fatalf("%s: decode delay snapshot: %v", instance, err)
					}
					perturbation = map[string]any{"kind": "material_delay", "po_line_id": lineID, "old_promised_at": oldPromised, "new_promised_at": newT}
				}
				if err != nil || snap == nil {
					log.Fatalf("%s: build final snapshot: %v", instance, err)
				}
				afterCount, afterSig := lockedSignature(snap)
				if afterCount != lockCount || afterSig != lockSig {
					log.Fatalf("%s: locked task changed after perturbation: before %d/%s after %d/%s", instance, lockCount, lockSig, afterCount, afterSig)
				}
				snap.InstanceID = instance
				snap.Name = "benchmark " + sc.id + " seed " + fmt.Sprint(seed)
				if snap.Meta == nil {
					snap.Meta = map[string]any{}
				}
				snap.Meta["benchmark"] = map[string]any{"scenario": sc.id, "seed": seed, "perturbation": perturbation}
				raw, err := json.MarshalIndent(snap, "", "  ")
				if err != nil {
					log.Fatal(err)
				}
				relFile := filepath.Join(filepath.Base(*outDir), fmt.Sprintf("%s-seed%d.json", sc.id, seed))
				outFile := filepath.Join(*outDir, fmt.Sprintf("%s-seed%d.json", sc.id, seed))
				if err := os.WriteFile(outFile, append(raw, '\n'), 0o644); err != nil {
					log.Fatal(err)
				}
				written, readErr := os.ReadFile(outFile)
				if readErr != nil {
					log.Fatal(readErr)
				}
				sum := sha256.Sum256(written)
				entries = append(entries, manifestEntry{InstanceID: instance, Scenario: sc.id, ScenarioLabel: sc.label, Seed: seed,
					File: relFile, SHA256: hex.EncodeToString(sum[:]), Orders: len(snap.Orders), Tasks: len(snap.Tasks),
					LockedTasks: afterCount, LockedSignature: afterSig, LockedConsistent: true, Perturbation: perturbation, StateVersion: snap.StateVersion})
				fmt.Printf("%s: %d orders, %d tasks, locked %d, snapshot %s\n", instance, len(snap.Orders), len(snap.Tasks), afterCount, relFile)
			}()
			mgr.Close()
		}
	}
	m := manifest{ProtocolVersion: 1, GeneratedAt: time.Now().UTC().Format(time.RFC3339), Description: "12 synthetic fixed-seed snapshots for paired scheduling benchmark; every scenario seed locks one shared task and verifies the lock is unchanged across the perturbation.",
		Scenarios: []string{"normal", "urgent", "downtime", "material_delay"}, SnapshotCount: len(entries), Snapshots: entries}
	if err := writerJSON(*manifestPath, m); err != nil {
		log.Fatal(err)
	}
	fmt.Printf("wrote %d snapshots and manifest %s\n", len(entries), *manifestPath)
}
