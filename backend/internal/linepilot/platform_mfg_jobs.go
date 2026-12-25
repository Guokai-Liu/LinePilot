package linepilot

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

func (p *Platform) mfgEnginePath() string {
	if v := os.Getenv("LINE_PILOT_MFG_ENGINE"); v != "" {
		return v
	}
	return filepath.Join(filepath.Dir(p.EnginePath), "manufacturing_engine.py")
}

type mfgEnvelope struct {
	OK     bool                            `json:"ok"`
	Action string                          `json:"action"`
	Result json.RawMessage                 `json:"result"`
	Error  *struct{ Code, Message string } `json:"error"`
}

func (p *Platform) runMfgEngine(ctx context.Context, action string, req any) (json.RawMessage, error) {
	raw, err := json.Marshal(req)
	if err != nil {
		return nil, err
	}
	ec, cancel := context.WithTimeout(ctx, 90*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ec, p.Solver.Python, p.mfgEnginePath(), action)
	cmd.Stdin = bytes.NewReader(raw)
	var out, errb bytes.Buffer
	cmd.Stdout = &out
	cmd.Stderr = &errb
	if err := cmd.Run(); err != nil {
		return nil, fmt.Errorf("manufacturing engine failed (%s): %v %s", action, err, truncateString(errb.String(), 500))
	}
	var env mfgEnvelope
	if err := json.Unmarshal(out.Bytes(), &env); err != nil {
		return nil, fmt.Errorf("manufacturing engine invalid JSON: %v", err)
	}
	if !env.OK {
		if env.Error != nil {
			return nil, fmt.Errorf("%s: %s", env.Error.Code, env.Error.Message)
		}
		return nil, fmt.Errorf("manufacturing engine error")
	}
	return env.Result, nil
}

func (p *Platform) computeManufacturingJob(ctx context.Context, j *PlatformJob, params map[string]any, compare bool) (any, *JobError) {
	d, je := p.loadJobData(ctx, j, params)
	if je != nil {
		return nil, je
	}
	spec, err := buildManufacturingSpec(d)
	if err != nil {
		return nil, jobErr("manufacturing_not_ready", err.Error(), false)
	}
	req := map[string]any{"spec": spec}
	if compare {
		req["delay_line_id"] = asString(params["delay_line_id"])
		dd := 2
		if v, ok := asInt(params["delay_days"]); ok {
			dd = v
		}
		req["delay_days"] = dd
		ot := 120
		if v, ok := asInt(params["overtime_minutes"]); ok {
			ot = v
		}
		req["overtime_minutes"] = ot
		ss := 5
		if v, ok := asInt(params["solve_seconds"]); ok && v > 0 && v <= 30 {
			ss = v
		}
		req["timeout_sec"] = ss
	} else {
		req["delay_line_id"] = asString(params["delay_line_id"])
		dd := 0
		if v, ok := asInt(params["delay_days"]); ok {
			dd = v
		}
		req["delay_days"] = dd
		ot := 0
		if v, ok := asInt(params["overtime_minutes"]); ok {
			ot = v
		}
		req["overtime_minutes"] = ot
		ss := 5
		if v, ok := asInt(params["solve_seconds"]); ok && v > 0 && v <= 30 {
			ss = v
		}
		req["timeout_sec"] = ss
	}
	action := "simulate"
	if compare {
		action = "compare"
	}
	raw, err := p.runMfgEngine(ctx, action, req)
	if err != nil {
		return nil, jobErr("manufacturing_engine_failed", err.Error(), false)
	}
	var res map[string]any
	if err := json.Unmarshal(raw, &res); err != nil {
		return nil, jobErr("manufacturing_engine_response", err.Error(), false)
	}
	// Graph reachability is a separate candidate view, never a substitute for
	// finite-capacity completion. Attach it under its own key for the UI/report.
	mat := asString(params["material_id"])
	if mat != "" || compare {
		root := mat
		if root == "" && compare {
			line := asString(res["selected_delay_line_id"])
			for _, po := range d.OpenPOs {
				if po.LineID == line {
					root = po.ItemID
					break
				}
			}
		}
		if root == "" {
			// choose item id of first outstanding PO as the delayed material anchor
			for _, po := range d.OpenPOs {
				if po.Qty-po.ReceivedQty > 0 {
					root = po.ItemID
					break
				}
			}
		}
		if root != "" {
			if g, e := ImpactGraphFor(d, root, "upstream", 8); e == nil {
				res["graph_candidates"] = map[string]any{"root": root, "order_ids": g.OrderIDs, "nodes": g.Nodes, "edges": g.Edges, "note": g.Note, "source": "BOM/order graph traversal only; not the schedule result"}
			}
		}
	}
	return res, nil
}

var _ = strings.TrimSpace
