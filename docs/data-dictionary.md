# 数据字典与指标口径

> 所有实体均为合成对象：`星海装备（虚构）`、`北辰自动化（虚构）`、`华芯电子（虚构）`、`远岚材料（虚构）` 等。日期使用 UTC 存 ISO8601，界面按场景时区 `Asia/Shanghai` 显示。

## 1. 关系总览（核心表）

```mermaid
erDiagram
  ORDERS ||--o{ ORDER_LINES : 包含
  ORDERS ||--o{ WORK_ORDERS : 派生
  ITEMS ||--o{ BOMS : 父件
  BOMS ||--o{ BOM_LINES : 子件
  ROUTINGS ||--o{ ROUTE_OPERATIONS : 工艺
  WORK_ORDERS ||--o{ WORK_ORDER_MATERIALS : 料表
  WORK_ORDERS ||--o{ WORK_ORDER_OPERATIONS : 工序
  WORK_ORDERS ||--o{ WORK_ORDER_INPUTS : 实际投料
  WORK_ORDERS ||--o{ INSPECTIONS : 完工送检
  WORK_ORDERS ||--o{ REWORK_RECORDS : 返工
  PURCHASE_ORDERS ||--o{ PURCHASE_ORDER_LINES : 采购行
  PURCHASE_ORDER_LINES ||--o{ RECEIPTS : 收货
  RECEIPTS ||--o{ LOTS : 产生批次
  LOTS ||--o{ STOCK_LEDGER : 台账
  LOTS ||--o{ RESERVATIONS : 预留
  LOTS ||--o{ SHIPMENT_ALLOCATIONS : 发货分配
  ORDERS ||--o{ SHIPMENTS : 发货
  SHIPMENTS ||--o{ SHIPMENT_LINES : 数量
  SHIPMENTS ||--o{ SHIPMENT_ALLOCATIONS : 批次
  MRP_RUNS ||--o{ MRP_ROWS : 净算行
  MRP_RUNS ||--o{ MRP_SUGGESTIONS : 建议
  PLAN_VERSIONS ||--o{ PLAN_ASSIGNMENTS : 冻结分配
  SOLVE_JOBS ||--o| SCHEDULE_CANDIDATES : 结果候选
  PLANNING_CASES ||--o{ SOLVE_JOBS : 假设试算
```

## 2. 关键表（逐表）

### 场景、身份与主数据

| 表 | 关键字段（含约束） | 说明 |
|---|---|---|
| `scenario_state` | `id=1` 单行；`name, timezone, anchor_at, clock_at, horizon_min, state_version, created_at` | 场景元数据；`state_version` 每次业务写 bump |
| `items` | `id, name, kind ∈ {make,buy}, uom, safety_stock≥0, lead_time_days≥0, min_order_qty≥1, pack_multiple≥1, supplier_id, active` | 物料计划参数；MOQ / 包装倍数只影响 MRP 建议 |
| `boms` / `bom_lines` | `(parent_item, revision, status ∈ {draft,active,obsolete})`；唯一 active 父件；`qty_per>0` | 新版本激活时旧版 obsolete；保留历史；环/无效子件/负数量拒绝 |
| `routings` / `route_operations` | `(item_id, revision, status)`；`seq, code, work_center_id, setup_min≥0, run_min_per_unit>0` | 工序标准工时基础；每物料一个 active 路线 |
| `work_centers` / `machines` | `machines.work_center_id, speed_pct>0, active` | `speed_pct=125` 表示节拍加速（时长按 100/speed 计算并向上取整） |
| `shifts` | `start_min,end_min,weekdays`（1..127 位图） | 班次窗口：种子为 08–12 / 13–17，工作日 1–5 |
| `downtime_windows` | `machine_id, start_at, end_at, reason` | 由假设/计划案例写入的停机窗口；不可与在制固定区间重叠 |
| `suppliers` | `id,name,lead_time_days` | 供应商虚构；提前期仅工作日常用算法 |
| `orders` / `order_lines` | `status ∈ {draft,confirmed,closed,cancelled}`；`due_at, priority_weight>0, revision`；行 `qty>0` | 订单确认后生成工单；重量用于目标；改单/取消限制见状态机 |
| `purchase_orders` / `purchase_order_lines` | `status ∈ {draft,confirmed,partially_received,received,cancelled}`；`qty_ordered,qty_received,qty_open`（派生）, `promised_at` | `qty_open` 只用于 API 返回视图，不是数据库列。超收拒绝 |
| `audit_logs` | `actor_id, at, action, entity_type, entity_id, detail_json` | 关键写操作留痕（不保存敏感信息） |

### 工单、执行与质量

| 表 | 关键字段 | 说明 |
|---|---|---|
| `work_orders` | `id, order_id, order_line_id, item_id, qty, due_at, priority_weight, queue_position, status, bom_id, routing_id, qualified_qty, received_qty, closed_at` | 状态见 [state-machines.md](state-machines.md)。释放时固定引用 BOM/路线版本；`qualified_qty` 仅完工检验复位后累加，不能超过 `qty`；`received_qty≤qualified_qty` |
| `work_order_materials` | `qty_required, qty_issued` | 组件需求；`qty_issued≤qty_required`；备料预留不改 issued |
| `work_order_operations` | `seq, name, work_center_id, planned_machine_id, planned_start/end/min, plan_version_id, locked, status ∈ {pending,in_progress,paused,done,cancelled}, actual_machine_id, actual_start/end, completed_good, scrap_qty` | 工序按 seq 顺序；同一时刻只能一个 in_progress；锁定只允许 pending；已开工不可锁定 |
| `lots` | `id, item_id, lot_code UNIQUE, source_type ∈ {opening,purchase,production,adjustment}, source_id, work_order_id, supplier_id, frozen, frozen_reason, frozen_by`, | 批次结存由台账算出：`available/quarantine/hold/rejected` 为 bucket |
| `stock_ledger` | `lot_id,item_id,bucket,qty_delta≠0,reason,ref_type,ref_id,actor_id,occurred_at,event_key` | append-only 台账；可用、待检、冻结 hold、报废 rejected；库存=SUM(delta) |
| `reservations` | `work_order_id,item_id,lot_id,qty>0,status ∈ {active,consumed,released}` | 预留只从 available 有效（未冻结）批次取；领料时 consume 并写 inputs；释放回 available |
| `work_order_inputs` | `work_order_id,lot_id,item_id,qty>0,issued_at` | 实际投料批次，用于正反追溯；领料/补料幂等 |
| `operation_reports` | `operation_id,work_order_id,qty_good,qty_scrap,reported_at,idempotency_key UNIQUE` | 报工累计：`completed_good ≤ qty`；超报拒绝；报满最后一道工序自动建 final 检验 |
| `inspections` | `kind ∈ {incoming,final,recheck}; status ∈ {pending,completed}; qty_inspected; qty_pass/qty_rework/qty_reject; rework_record_id` | 三者数量之和=送检数；final 首检；recheck 不进 FPY 分母 |
| `rework_records` | `work_order_id, inspection_id, qty, status ∈ {open,completed}` | 返工完成后生成 recheck 待检；复检通过只补足剩余合格数 |
| `receipts` | `po_line_id,qty>0,lot_id,received_at,received_by,inspection_id,idempotency_key UNIQUE` | 收货先入 quarantine 并建 incoming 待检；质检通过后才转 available |

### 排程、计划与 MRP

| 表 | 关键字段 | 说明 |
|---|---|---|
| `mrp_runs` / `mrp_rows` | `run_no, business_at, input_hash, policy_json`；行：`bucket_at,gross_req,safety_stock,on_hand,reserved,quarantine,inbound_qty,released_supply,shortage,net_req,planned_receipt,planned_release_at,projected_balance,expedite,sources_json,supplies_json` | MRP 快照不可被后续重算覆盖；每个时间桶一行；解释字段只读 |
| `mrp_suggestions` | `item_id,kind∈{make,buy},qty,qty_converted,need_at,release_at,status∈{open,partial,converted,dismissed},converted_doc_type/id` | 人工确认转采购/工单；支持部分数量；超量/跨单据重放受限 |
| `solve_jobs` | `batch_id,method∈{fcfs,edd,spt,cpsat},case_id,state_version,snapshot_json,status∈{queued,running,succeeded,failed,cancelled,interrupted},progress,error,candidate_id` | 同批四种方法从同一快照；取消后写 cancelled；超时记 failed/timeout（不称 infeasible） |
| `schedule_candidates` | `method,state_version,snapshot_json,result_json,status,feasible,optimal,weighted_tardiness,makespan,solve_ms,case_id` | 候选只读；`stale` 不是列，由 `state_version` vs 当前比较 + 是否仍可发布计算；所有候选保留 |
| `plan_versions` | 唯一 `is_current=1`；`version_no, name, method, snapshot_json,assignments_json,metrics_json,state_version,source_candidate_id,published_at,published_by` | 发布后固化计划；不覆盖旧版；当状态变化时仍可查看但 marked stale |
| `plan_assignments` | `plan_version_id,task_id,operation_id,work_order_id,order_id,item_id,machine_id,start_min,end_min,start_at,end_at,locked` | 发布后回写工单工序计划起止/机器；计划快照与明细重算用于导出/看板 |
| `planning_cases` | `kind ∈ {downtime,material_delay,urgent_order}; base_snapshot_json; snapshot_json; changes_json; state_version; status∈{open,closed,discarded}` | 假设不改现场数据；基线 snapshot 和后改动 snapshot 都留档 |
| `supplier_delay_cases` | `po_line_id,old/new_promised_at,preview_json,affected_order_ids,status∈{open,executed,dismissed},executed_option∈{expedite,split,reschedule}` | 预览为排序性估算；三种执行动作各自写真实单据/改期，全部留痕 |

### 发货、导入、幂等

| 表 | 说明 |
|---|---|
| `shipments` / `shipment_lines` / `shipment_allocations` | 按订单行分批发货；只拿 available 未冻结成品批次（FIFO by lot id）；`shipments.idempotency_key` 唯一；发货只写台账，不改库存表快照 |
| `shipment_allocations` | 发货明细按批次；追溯和“发货只计合格”的依据 |
| `import_batches` | `kind,filename,content_hash,idempotency_key,status∈{invalid,previewed,committed,stale},rows_json,errors_json,state_version,receipt_json` | 预览有行/字段错误则不提交；同键重放返回原收据；提交时版本是旧版本则 stale 拒绝 |
| `idempotency_receipts` | `key,action,response_json,created_at` | 全局幂等回执：同键同载荷返回原响应，不同载荷拒绝（409） |
| `sessions` | session token, user_id, expiry; Cookie `HttpOnly` | 仅本地演示，不接真实 SSO/密码 |

## 3. 枚举与状态

- **订单**：`draft`（可改/确认/取消）→ `confirmed`（生成 WOs）→ `closed`（全部发货完成）；`cancelled`（需尚未发运/未执行完毕）。
- **工单**：`planned → released → in_progress ↔ paused → awaiting_qc → rework → awaiting_receipt → closed`；`cancelled` 只在未执行、未完工的允许边界。
- **工序**：`pending → in_progress ↔ paused → done`；`cancelled`。同一工单前序必须 done 才可启动后序；报工累计不得超过工单数量。
- **检验**：`pending → completed`。`final` 的首检做出 pass/rework/reject；有 rework 时 WO→`rework`；`recheck` 不增加首检分母。`incoming` 只有 pass/reject 两类（rework 字段必须为 0）。
- **库存 bucket**：`available`（可领/可发）、`quarantine`（待检）、`hold`（冻结）、`rejected`（报废）。待检不能领/发；冻结影响继续领料和发货，但不抹掉历史流水。
- **候选（reported status）**：`OPTIMAL` / `FEASIBLE` / `INFEASIBLE` / `TIMEOUT_NO_SOLUTION` / `HEURISTIC_FAILED` / `ERROR`；`feasible` 是独立布尔位，`optimal` 只有 CP-SAT 在预算内证明才 true。超时且无解不写成 INFEASIBLE。
- **planning case**：`open`（可讨论/试算）→ `closed`（发布）/`discarded`；`supplier_delay_case`：`open → executed/dismissed`。

## 4. 指标口径（看板 `analyticsDefinitions`）

| 指标 | 定义（原文要点） | 分母 / 窗口 |
|---|---|---|
| 订单按期足量交付率 | 实际：截止业务时钟已到期订单，累计合格发货≥订单数量 → 按期；计划：所选计划版本订单完工时间≤交期。**尚未到期订单单独列示、不进分母**。 | 已到期订单 `due_at ≤ clock`；按交期日期筛选；发货只统计 shipped_at≤交期 |
| 工单齐套率 | 未关闭/未取消工单中，全部组件“已领料 + 非冻结有效预留”覆盖需求的数量占比。 | 未关闭/未取消工单；按工单交期日期/工作中心 |
| 工单/工序进度 | 未取消工单按状态分布；工序完成率 = done 工序 ÷ 范围内工序。 | 过滤范围内未取消工单与工序 |
| 设备计划负荷率（非 OEE） | 所选计划版本占用分钟 ÷ 工作日历可用分钟（已扣停机）；无实际开动/节拍/质量。 | 计划时域，可裁剪日期/产线 |
| 完工首次检验合格率 | `sum(qty_pass of completed final)` ÷ `sum(qty_inspected of completed final)`；recheck 不进分母。来料另存明细。 | 首检完成时间；可订单/工作中心联动 |
| 库存异常快照 | 业务时钟时点的批次快照：冻结批次数、待检批次、可用量低于安全库存物料数。 | 时点快照，不受日期筛选 |

补充：加权总拖期 = `Σ订单.priority_weight × max(0, 完工时间 − 交期)`；makespan = 全部已排任务最晚结束；准时订单 = 完工≤交期。它们都以分钟为整数，目标按字典序 `(加权总拖期, makespan)` 最小化。

## 5. 追溯边（API 层）

`GET /api/trace/lot/{id}` 返回节点（lot/work_order/inspection/shipment/order）和边。关系方向：`consumed_by`（批次→工单投料）、`produced`（工单→产出批次）、`inspected`、`shipped`。追溯是批次关系图的连通子图；共享同一原料批次时，正向/反向会影响其他订单，这是有意的“影响范围”，不是分配错误。前端链图中的投入批次取“从该批次出发的 consumed_by”，产出批次取“指向该批次的 produced”。

## 6. 常用派生量 / 约束

- `qty_open = qty_ordered − qty_received`；`qty_remaining = qty − qualified_qty`（完工口径）；`received_qty ≤ qualified_qty ≤ qty`；`qty_issued ≤ qty_required`。
- 库存余额不持久化汇总；一律按 `stock_ledger.qty_delta` 按 lot/bucket 求和；可用批次按 FIFO（lot id 升序）消耗。
- 计划快照中的 `state_version` 表示候选生成时的状态。一旦当前 `state_version` 不同，该候选 `stale=true`，不能发布；发布会把 plan snapshot 的 state 记为发布后的新版本。
- 每场景 `horizon_min=20160`，锚点日期仅用于演示；`due_at` 是 ISO8601 UTC。`anchor_at` 与 `clock_at` 是 UTC 存储，本地展示用时区转换。
