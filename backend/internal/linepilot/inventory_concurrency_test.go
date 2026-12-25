package linepilot

import (
	"context"
	"database/sql"
	"fmt"
	"path/filepath"
	"sync"
	"testing"
)

func minimalServiceWithStock(t *testing.T) (*Service, *sql.DB) {
	t.Helper()
	db, err := OpenDB(filepath.Join(t.TempDir(), "minimal.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	now := "2027-03-01T00:00:00Z"
	mustExec := func(q string, args ...any) {
		t.Helper()
		if _, err := db.Exec(q, args...); err != nil {
			t.Fatalf("setup sql: %v\n%s", err, q)
		}
	}
	mustExec(`INSERT INTO scenario_state(id,name,timezone,anchor_at,clock_at,horizon_min,state_version,created_at) VALUES(1,'test','Asia/Shanghai',?,?,1000,0,?)`, now, now, now)
	mustExec(`INSERT INTO items(id,name,kind,uom,active) VALUES('P','Product','make','件',1),('X','Material','buy','件',1)`)
	mustExec(`INSERT INTO boms(parent_item,revision,name,status,created_at) VALUES('P','R1','', 'active',?)`, now)
	var bomID int64
	if err := db.QueryRow(`SELECT id FROM boms WHERE parent_item='P'`).Scan(&bomID); err != nil {
		t.Fatal(err)
	}
	mustExec(`INSERT INTO bom_lines(bom_id,child_item,qty_per) VALUES(?, 'X', 1)`, bomID)
	mustExec(`INSERT INTO routings(item_id,revision,name,status) VALUES('P','R1','','active')`)
	var routingID int64
	if err := db.QueryRow(`SELECT id FROM routings WHERE item_id='P'`).Scan(&routingID); err != nil {
		t.Fatal(err)
	}
	for _, oid := range []string{"O1", "O2"} {
		mustExec(`INSERT INTO orders(id,customer,status,due_at,priority_weight,created_at) VALUES(?,'C','confirmed',?,1,?)`, oid, now, now)
	}
	for i, oid := range []string{"O1", "O2"} {
		wid := "W" + string(rune('1'+i))
		mustExec(`INSERT INTO work_orders(id,order_id,item_id,qty,due_at,priority_weight,queue_position,status,bom_id,routing_id,created_at) VALUES(?,?,'P',1,?,1,?, 'released',?,?,?)`, wid, oid, now, i+1, bomID, routingID, now)
		mustExec(`INSERT INTO work_order_materials(work_order_id,item_id,qty_required,qty_issued) VALUES(?, 'X', 1, 0)`, wid)
	}
	res, err := db.Exec(`INSERT INTO lots(item_id,lot_code,source_type,created_at) VALUES('X','LOT-X-1','opening',?)`, now)
	if err != nil {
		t.Fatal(err)
	}
	lotID, _ := res.LastInsertId()
	mustExec(`INSERT INTO stock_ledger(item_id,lot_id,bucket,qty_delta,reason,occurred_at) VALUES('X',?,'available',1,'opening',?)`, lotID, now)
	return &Service{DB: db}, db
}

func TestConcurrentReserveLastStock(t *testing.T) {
	svc, db := minimalServiceWithStock(t)
	ctx := context.Background()
	type out struct {
		res *ReserveResult
		err error
	}
	outs := make([]out, 2)
	var wg sync.WaitGroup
	for i, wid := range []string{"W1", "W2"} {
		wg.Add(1)
		go func(i int, wid string) {
			defer wg.Done()
			r, err := svc.ReserveWorkOrderMaterials(ctx, "warehouse", wid)
			outs[i] = out{r, err}
		}(i, wid)
	}
	wg.Wait()
	created := 0
	winner := ""
	short := 0
	for i, o := range outs {
		if o.err != nil {
			t.Fatalf("reserve %d failed: %v", i, o.err)
		}
		created += o.res.CreatedQty
		short += len(o.res.Shortage)
		if o.res.CreatedQty > 0 {
			winner = []string{"W1", "W2"}[i]
		}
	}
	if created != 1 || short == 0 || winner == "" {
		t.Fatalf("last stock contention: created=%d shortage=%d winner=%q outs=%+v", created, short, winner, outs)
	}
	var active int
	if err := db.QueryRow(`SELECT COALESCE(SUM(qty),0) FROM reservations WHERE status='active'`).Scan(&active); err != nil {
		t.Fatal(err)
	}
	if active != 1 {
		t.Fatalf("active reserved quantity = %d, want exactly 1", active)
	}
	ir, err := svc.IssueWorkOrderMaterials(ctx, "warehouse", winner)
	if err != nil || ir.IssuedQty != 1 {
		t.Fatalf("winner issue failed: %+v / %v", ir, err)
	}
	loser := "W1"
	if winner == "W1" {
		loser = "W2"
	}
	if _, err := svc.IssueWorkOrderMaterials(ctx, "warehouse", loser); err == nil {
		t.Fatal("loser must not be able to issue the same stock")
	}
	var available int
	if err := db.QueryRow(`SELECT COALESCE(SUM(qty_delta),0) FROM stock_ledger WHERE item_id='X' AND bucket='available'`).Scan(&available); err != nil {
		t.Fatal(err)
	}
	if available != 0 {
		t.Fatalf("available stock after issue = %d, want 0", available)
	}
}

func TestCreateBOMRevisionRollsBackAfterFailure(t *testing.T) {
	svc, db := minimalServiceWithStock(t)
	now := "2027-03-01T00:00:00Z"
	// Remove existing BOM and route so the revision is new; trigger an error
	// after the bom header insert but during child-line insertion.
	if _, err := db.Exec(`PRAGMA foreign_keys=OFF`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`DELETE FROM bom_lines`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`DELETE FROM boms`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`PRAGMA foreign_keys=ON`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO items(id,name,kind,uom,active) VALUES('C','Child','buy','件',1)`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO boms(parent_item,revision,name,status,created_at) VALUES('P','R0','', 'active',?)`, now); err != nil {
		t.Fatal(err)
	}
	var bid int64
	_ = db.QueryRow(`SELECT id FROM boms WHERE parent_item='P' AND revision='R0'`).Scan(&bid)
	if _, err := db.Exec(`INSERT INTO bom_lines(bom_id,child_item,qty_per) VALUES(?, 'C', 1)`, bid); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(fmt.Sprintf(`CREATE TRIGGER forced_fail BEFORE INSERT ON bom_lines WHEN NEW.child_item='C' AND NEW.bom_id<>%d BEGIN SELECT RAISE(ABORT,'forced failure'); END;`, bid)); err != nil {
		t.Fatal(err)
	}
	// R2 includes C so the new line insert fires the trigger after the header insert.
	if _, err := svc.CreateBOMRevision(context.Background(), "planner", "P", "R2", "R2", []BomLineInput{{ChildItemID: "C", QtyPer: 1}}, true); err == nil {
		t.Fatal("expected forced failure")
	}
	var rows int
	if err := db.QueryRow(`SELECT COUNT(*) FROM boms WHERE revision='R2'`).Scan(&rows); err != nil {
		t.Fatal(err)
	}
	if rows != 0 {
		t.Fatalf("failed transaction left %d R2 boms behind", rows)
	}
	var active string
	if err := db.QueryRow(`SELECT revision FROM boms WHERE parent_item='P' AND status='active'`).Scan(&active); err != nil {
		t.Fatal(err)
	}
	if active != "R0" {
		t.Fatalf("failed transaction changed active revision: %s", active)
	}
}
