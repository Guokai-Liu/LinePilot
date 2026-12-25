package linepilot

import (
	"context"
	"database/sql"
	"encoding/json"
	"net/http"
	"strings"
)

// idempotencyLookup returns a prior receipt for the same action/key. Keys are
// namespaced per scenario database. Reusing a key for another action is a 409.
func idempotencyLookup(ctx context.Context, q Querier, key, action string) (json.RawMessage, bool, error) {
	key = strings.TrimSpace(key)
	if key == "" {
		return nil, false, nil
	}
	if len(key) > 180 {
		return nil, false, E(http.StatusBadRequest, "invalid_idempotency_key", "幂等键过长（最多 180 字符）")
	}
	var storedAction, raw string
	err := q.QueryRowContext(ctx, `SELECT action,response_json FROM idempotency_receipts WHERE key=?`, key).Scan(&storedAction, &raw)
	if err == sql.ErrNoRows {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	if storedAction != action {
		return nil, false, E(http.StatusConflict, "idempotency_reused", "同一幂等键已用于另一动作，请为本次操作使用新键")
	}
	return json.RawMessage(raw), true, nil
}

func idempotencyStore(ctx context.Context, q Querier, key, action string, response any) error {
	key = strings.TrimSpace(key)
	if key == "" {
		return nil
	}
	raw, err := json.Marshal(response)
	if err != nil {
		return err
	}
	_, err = q.ExecContext(ctx, `INSERT INTO idempotency_receipts(key,action,response_json,created_at) VALUES(?,?,?,?)`, key, action, string(raw), nowUTC())
	return err
}

func addLedger(ctx context.Context, q Querier, itemID string, lotID int64, bucket string, delta int, reason, refType, refID, actorID, at, eventKey string) error {
	if delta == 0 {
		return nil
	}
	_, err := q.ExecContext(ctx, `INSERT INTO stock_ledger(item_id,lot_id,bucket,qty_delta,reason,ref_type,ref_id,actor_id,occurred_at,event_key) VALUES(?,?,?,?,?,?,?,?,?,?)`,
		itemID, lotID, bucket, delta, reason, refType, refID, actorID, at, eventKey)
	return err
}

func lotBucketQty(ctx context.Context, q Querier, lotID int64, bucket string) (int, error) {
	var qty int
	err := q.QueryRowContext(ctx, `SELECT COALESCE(SUM(qty_delta),0) FROM stock_ledger WHERE lot_id=? AND bucket=?`, lotID, bucket).Scan(&qty)
	return qty, err
}
