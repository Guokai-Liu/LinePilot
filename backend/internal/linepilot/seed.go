package linepilot

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"time"
)

func mustSeedTime(loc *time.Location, y int, mo time.Month, d, h, mi int) string {
	return time.Date(y, mo, d, h, mi, 0, 0, loc).UTC().Format(time.RFC3339)
}

// SeedDemo creates the synthetic baseline used by the local demo. It exercises
// the same services (MRP -> confirmed suggestions -> snapshots -> solver ->
// publish) as a planner would, instead of inserting precomputed schedule rows.
func SeedDemo(ctx context.Context, s *Service) error {
	var count int
	if err := s.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM scenario_state`).Scan(&count); err != nil {
		return err
	}
	if count > 0 {
		return nil
	}
	loc, err := loadLocation("Asia/Shanghai")
	if err != nil {
		return err
	}
	anchor := mustSeedTime(loc, 2027, time.March, 1, 8, 0)
	dueA := mustSeedTime(loc, 2027, time.March, 4, 16, 0)
	dueB := mustSeedTime(loc, 2027, time.March, 5, 16, 0)
	created := mustSeedTime(loc, 2027, time.February, 25, 9, 0)
	po1 := mustSeedTime(loc, 2027, time.March, 1, 9, 0)
	po0 := mustSeedTime(loc, 2027, time.February, 28, 10, 0)
	err = s.withTx(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, `INSERT INTO scenario_state(id,name,timezone,anchor_at,clock_at,horizon_min,state_version,created_at)
			VALUES(1,'2027 Q1 交付冲刺','Asia/Shanghai',?,?,?,0,?)`, anchor, anchor, 14*24*60, anchor); err != nil {
			return err
		}
		for _, sup := range []struct {
			id, name string
			lead     int
		}{{"SUP-ELEC", "华芯电子（虚构）", 1}, {"SUP-MECH", "澄明结构（虚构）", 2}} {
			if _, err := tx.ExecContext(ctx, `INSERT INTO suppliers(id,name,lead_time_days) VALUES(?,?,?)`, sup.id, sup.name, sup.lead); err != nil {
				return err
			}
		}
		type itemSeed struct {
			id, name, kind, uom     string
			safety, lead, moq, pack int
			supplier                sql.NullString
		}
		items := []itemSeed{
			{"CTRL-A", "标准控制器", "make", "件", 0, 1, 1, 1, sql.NullString{}},
			{"CTRL-B", "双通道控制器", "make", "件", 0, 1, 1, 1, sql.NullString{}},
			{"MOD", "控制模组", "make", "件", 0, 1, 1, 1, sql.NullString{}},
			{"IC", "主控芯片", "buy", "件", 4, 1, 10, 1, sql.NullString{String: "SUP-ELEC", Valid: true}},
			{"PCB", "电路板", "buy", "件", 0, 1, 10, 1, sql.NullString{String: "SUP-ELEC", Valid: true}},
			{"SHELL-A", "标准外壳", "buy", "件", 0, 2, 1, 1, sql.NullString{String: "SUP-MECH", Valid: true}},
			{"SHELL-B", "双通道外壳", "buy", "件", 0, 2, 1, 1, sql.NullString{String: "SUP-MECH", Valid: true}},
		}
		for _, it := range items {
			if _, err := tx.ExecContext(ctx, `INSERT INTO items(id,name,kind,uom,safety_stock,lead_time_days,min_order_qty,pack_multiple,supplier_id,active) VALUES(?,?,?,?,?,?,?,?,?,1)`,
				it.id, it.name, it.kind, it.uom, it.safety, it.lead, it.moq, it.pack, nullIfEmpty(it.supplier.String)); err != nil {
				return err
			}
		}
		// BOM active revisions.
		type bomSeed struct {
			parent, name string
			lines        []struct {
				child string
				qty   int
			}
		}
		boms := []bomSeed{
			{"CTRL-A", "标准控制器 R1", []struct {
				child string
				qty   int
			}{{"MOD", 1}, {"SHELL-A", 1}}},
			{"CTRL-B", "双通道控制器 R1", []struct {
				child string
				qty   int
			}{{"MOD", 2}, {"SHELL-B", 1}}},
			{"MOD", "控制模组 R1", []struct {
				child string
				qty   int
			}{{"IC", 2}, {"PCB", 1}}},
		}
		for _, b := range boms {
			r, err := tx.ExecContext(ctx, `INSERT INTO boms(parent_item,revision,name,status,created_at,created_by) VALUES(?,'R1',?,'active',?, 'seed')`, b.parent, b.name, created)
			if err != nil {
				return err
			}
			bid, _ := r.LastInsertId()
			for _, l := range b.lines {
				if _, err := tx.ExecContext(ctx, `INSERT INTO bom_lines(bom_id,child_item,qty_per) VALUES(?,?,?)`, bid, l.child, l.qty); err != nil {
					return err
				}
			}
		}
		// Work centers and machines. ASSY-02 has a 125% speed factor; TEST-01 is the bottleneck.
		for _, wc := range []struct{ id, name string }{
			{"WC-MODULE", "模组装配"}, {"WC-ASSY", "整机装配"}, {"WC-TEST", "系统测试"}, {"WC-PACK", "成品包装"},
		} {
			if _, err := tx.ExecContext(ctx, `INSERT INTO work_centers(id,name,kind) VALUES(?,?,'work_center')`, wc.id, wc.name); err != nil {
				return err
			}
		}
		for _, m := range []struct {
			id, name, wc string
			speed        int
		}{
			{"MOD-01", "模组装配台 A", "WC-MODULE", 100},
			{"ASSY-01", "整机装配线 A", "WC-ASSY", 100},
			{"ASSY-02", "整机装配线 B（快线）", "WC-ASSY", 125},
			{"TEST-01", "系统测试台 A（瓶颈）", "WC-TEST", 100},
			{"PACK-01", "包装工位 A", "WC-PACK", 100},
		} {
			if _, err := tx.ExecContext(ctx, `INSERT INTO machines(id,work_center_id,name,speed_pct,active) VALUES(?,?,?,?,1)`, m.id, m.wc, m.name, m.speed); err != nil {
				return err
			}
		}
		// Shifts: Mon-Fri, 08:00-12:00 and 13:00-17:00 (local).
		if _, err := tx.ExecContext(ctx, `INSERT INTO shifts(id,name,start_min,end_min,weekdays) VALUES('S1','早班 08:00–12:00',480,720,31)`); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO shifts(id,name,start_min,end_min,weekdays) VALUES('S2','午班 13:00–17:00',780,1020,31)`); err != nil {
			return err
		}
		type routeSeed struct {
			item, name string
			ops        []struct {
				seq, setup, run int
				code, name, wc  string
			}
		}
		routes := []routeSeed{
			{"MOD", "控制模组工艺 R1", []struct {
				seq, setup, run int
				code, name, wc  string
			}{{10, 15, 2, "10", "模组装配", "WC-MODULE"}, {20, 10, 3, "20", "模组测试", "WC-TEST"}}},
			{"CTRL-A", "标准控制器工艺 R1", []struct {
				seq, setup, run int
				code, name, wc  string
			}{{10, 20, 4, "10", "整机装配", "WC-ASSY"}, {20, 15, 5, "20", "系统测试", "WC-TEST"}, {30, 5, 1, "30", "包装", "WC-PACK"}}},
			{"CTRL-B", "双通道控制器工艺 R1", []struct {
				seq, setup, run int
				code, name, wc  string
			}{{10, 25, 6, "10", "整机装配", "WC-ASSY"}, {20, 20, 8, "20", "系统测试", "WC-TEST"}, {30, 5, 2, "30", "包装", "WC-PACK"}}},
		}
		for _, rt := range routes {
			r, err := tx.ExecContext(ctx, `INSERT INTO routings(item_id,revision,name,status) VALUES(?,'R1',?,'active')`, rt.item, rt.name)
			if err != nil {
				return err
			}
			rid, _ := r.LastInsertId()
			for _, op := range rt.ops {
				if _, err := tx.ExecContext(ctx, `INSERT INTO route_operations(routing_id,seq,code,name,work_center_id,setup_min,run_min_per_unit) VALUES(?,?,?,?,?,?,?)`,
					rid, op.seq, op.code, op.name, op.wc, op.setup, op.run); err != nil {
					return err
				}
			}
		}
		// Purchase orders.
		if _, err := tx.ExecContext(ctx, `INSERT INTO purchase_orders(id,supplier_id,status,source,created_at,created_by,notes) VALUES('PO-270220-01','SUP-ELEC','received','seed',?, 'planner','期初已收货待检批次')`, mustSeedTime(loc, 2027, time.February, 20, 10, 0)); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO purchase_order_lines(po_id,line_no,item_id,qty_ordered,qty_received,promised_at,created_at) VALUES('PO-270220-01',1,'IC',6,6,?,?)`, po0, mustSeedTime(loc, 2027, time.February, 20, 10, 0)); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO purchase_orders(id,supplier_id,status,source,created_at,created_by,notes) VALUES('PO-270228-01','SUP-ELEC','confirmed','seed',?, 'planner','期初确认在途')`, mustSeedTime(loc, 2027, time.February, 28, 16, 0)); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO purchase_order_lines(po_id,line_no,item_id,qty_ordered,qty_received,promised_at,created_at) VALUES('PO-270228-01',1,'IC',12,0,?,?)`, po1, mustSeedTime(loc, 2027, time.February, 28, 16, 0)); err != nil {
			return err
		}
		// Opening lots: multiple batches for MOD, a clean IC batch, enough PCB/shells.
		type lotSeed struct {
			item, code string
			bucket     string
			qty        int
		}
		openLots := []lotSeed{
			{"IC", "IC-270225-A", "available", 20},
			{"PCB", "PCB-270226-A", "available", 22},
			{"MOD", "MOD-270226-A", "available", 2},
			{"MOD", "MOD-270226-B", "available", 2},
			{"SHELL-A", "SHELL-A-270225-A", "available", 10},
			{"SHELL-B", "SHELL-B-270225-A", "available", 8},
		}
		for _, l := range openLots {
			r, err := tx.ExecContext(ctx, `INSERT INTO lots(item_id,lot_code,source_type,source_id,created_at,note) VALUES(?,?,'opening','seed-opening',?,'虚构期初可用批次')`, l.item, l.code, created)
			if err != nil {
				return err
			}
			lid, _ := r.LastInsertId()
			if _, err := tx.ExecContext(ctx, `INSERT INTO stock_ledger(item_id,lot_id,bucket,qty_delta,reason,ref_type,ref_id,actor_id,occurred_at,event_key) VALUES(?,?,?,?,'opening','seed','seed-opening','seed',?,?)`,
				l.item, lid, l.bucket, l.qty, created, "seed-opening:"+l.code); err != nil {
				return err
			}
		}
		// Already-received 6 IC in quarantine, with a pending incoming inspection.
		lr, err := tx.ExecContext(ctx, `INSERT INTO lots(item_id,lot_code,source_type,source_id,supplier_id,created_at,note) VALUES('IC','IC-270227-Q','purchase','RCV-270228-01','SUP-ELEC',?,'已收货待检的期初批次')`, po0)
		if err != nil {
			return err
		}
		pendingLot, _ := lr.LastInsertId()
		if _, err := tx.ExecContext(ctx, `INSERT INTO stock_ledger(item_id,lot_id,bucket,qty_delta,reason,ref_type,ref_id,actor_id,occurred_at,event_key) VALUES('IC',?,'quarantine',6,'purchase_receipt','receipt','RCV-270228-01','warehouse',?,'receipt:RCV-270228-01')`, pendingLot, po0); err != nil {
			return err
		}
		rr, err := tx.ExecContext(ctx, `INSERT INTO receipts(id,po_line_id,qty,lot_id,received_at,received_by,note) VALUES('RCV-270228-01',(SELECT id FROM purchase_order_lines WHERE po_id='PO-270220-01' AND line_no=1),6,?,?,'warehouse','期初收货待检')`, pendingLot, po0)
		if err != nil {
			return err
		}
		_ = rr
		ir, err := tx.ExecContext(ctx, `INSERT INTO inspections(kind,status,qty_inspected,created_at,created_by,notes) VALUES('incoming','pending',6,?,'warehouse','期初来料待检')`, po0)
		if err != nil {
			return err
		}
		inspID, _ := ir.LastInsertId()
		if _, err := tx.ExecContext(ctx, `UPDATE receipts SET inspection_id=? WHERE id='RCV-270228-01'`, inspID); err != nil {
			return err
		}
		// Confirmed orders. They intentionally share the same constrained test cell.
		type orderSeed struct {
			id, customer, item string
			qty, weight        int
			due                string
		}
		orders := []orderSeed{
			{"SO-2401", "星海装备（虚构）", "CTRL-A", 10, 3, dueA},
			{"SO-2402", "北辰自动化（虚构）", "CTRL-B", 8, 2, dueB},
		}
		for _, o := range orders {
			if _, err := tx.ExecContext(ctx, `INSERT INTO orders(id,customer,status,due_at,priority_weight,revision,created_at,created_by,confirmed_at,notes) VALUES(?,?,'confirmed',?,?,1,?,'planner',?,'虚构合成订单')`,
				o.id, o.customer, o.due, o.weight, anchor, anchor); err != nil {
				return err
			}
			if _, err := tx.ExecContext(ctx, `INSERT INTO order_lines(order_id,line_no,item_id,qty) VALUES(?,1,?,?)`, o.id, o.item, o.qty); err != nil {
				return err
			}
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO audit_logs(actor_id,at,action,entity_type,entity_id,detail_json) VALUES('seed',?,'seed.demo','scenario','SC-DEMO',?)`, anchor, `{"description":"合成演示数据；所有企业与姓名均为虚构"}`); err != nil {
			return err
		}
		return nil
	})
	if err != nil {
		return err
	}
	// Run MRP once, then the planner seed confirms every suggestion through the
	// normal service. This leaves a converted MRP history rather than prewritten
	// plan suggestions.
	run, err := s.RunMRP(ctx, "planner", "初始基线 MRP（自动准备演示）")
	if err != nil {
		return fmt.Errorf("seed MRP: %w", err)
	}
	for _, sg := range run.Suggestions {
		if sg.QtyOpen <= 0 {
			continue
		}
		if _, err := s.ConvertSuggestion(ctx, "planner", sg.ID, nil); err != nil {
			return fmt.Errorf("seed convert suggestion %s: %w", sg.ID, err)
		}
	}
	// Run all four methods from one shared snapshot (same constraints, orders,
	// clocks, material release). Wait asynchronously with a bounded deadline.
	jobs, err := s.CreateScheduleBatch(ctx, "planner", "", nil)
	if err != nil {
		return fmt.Errorf("seed schedule batch: %w", err)
	}
	deadline := time.Now().Add(90 * time.Second)
	for {
		allDone := true
		for _, j := range jobs {
			cur, err := s.getSolveJob(ctx, j.ID)
			if err != nil {
				return err
			}
			if cur.Status == "queued" || cur.Status == "running" {
				allDone = false
				break
			}
		}
		if allDone {
			break
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("seed solver jobs did not finish within 90s")
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(80 * time.Millisecond):
		}
	}
	var best *CandidateDetail
	for _, j := range jobs {
		cur, err := s.getSolveJob(ctx, j.ID)
		if err != nil {
			return err
		}
		if cur.Status != "succeeded" || cur.CandidateID == "" {
			continue
		}
		cd, err := s.GetCandidate(ctx, cur.CandidateID)
		if err != nil {
			return err
		}
		if !cd.Summary.Feasible {
			continue
		}
		if best == nil || betterCandidate(cd, best) {
			best = cd
		}
	}
	if best == nil {
		return fmt.Errorf("seed could not produce a feasible schedule candidate; check solver configuration %+v", s.Solver)
	}
	if _, err := s.PublishCandidate(ctx, "planner", best.Summary.ID); err != nil {
		return fmt.Errorf("seed publish baseline: %w", err)
	}
	_ = json.Marshal
	return nil
}

func betterCandidate(a, b *CandidateDetail) bool {
	av, bv := *a.Summary.WeightedTardiness, *b.Summary.WeightedTardiness
	if av != bv {
		return av < bv
	}
	am, bm := *a.Summary.Makespan, *b.Summary.Makespan
	if am != bm {
		return am < bm
	}
	// Prefer the exact method when objectives tie; otherwise stable on ID.
	if a.Summary.Method == "cpsat" && b.Summary.Method != "cpsat" {
		return true
	}
	if b.Summary.Method == "cpsat" && a.Summary.Method != "cpsat" {
		return false
	}
	return a.Summary.ID < b.Summary.ID
}
