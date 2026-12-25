# HTTP API 契约

- 基地址默认 `http://127.0.0.1:8787`。所有 `/api/*` 返回 JSON（导出接口除外，返回 `text/csv` 或 `text/markdown`）；静态 `/` 回退到 React SPA。
- 认证：Cookie session（HttpOnly）。首次 `GET /api/bootstrap` 自动以 planner 建立演示 session；`POST /api/session` 切换演示身份。所有非公开接口的权限检查在 Go handler 完成。
- 请求 JSON 需要 `Content-Type: application/json`；写请求建议带 `Idempotency-Key`（收货、检验、报工、完工入库、发货等）。
- 约定响应：列表/详情字段以实际 JSON 为准；错误统一：

```json
{"error":{"code":"stale_schedule","message":"候选方案依据的状态版本已过期…","fields":{"..." : "..."}}}
```

- 错误码例：`forbidden(403)`、`invalid_request(400)`、`stale_schedule(409)`、`downtime_locked_conflict(409)`、`operation_locked_by_execution(409)`、`over_shipment(409)`、`finished_stock_insufficient(409)`、`over_receipt(409)`、`inspection_already_completed(409)`、`import_invalid(422)`、`bom_cycle(400)`。错误里不会包含伪造的成功结果。
- `state_version`：大部分读取状态/对象都返回；任何改变业务状态的成功写操作使其增加。候选/计划快照带生成时版本；旧版本的候选不可发布。

## 1. 会话、场景、时钟、健康

| 方法 | 路径 | 说明 |
|---|---|---|
| GET | `/api/health` | 无 cookie 健康检查 `{ok,service,version,time}` |
| GET | `/api/bootstrap` | 用户、roles、场景列表、`state`、业务时钟；无 session 自动建 planner |
| POST | `/api/session` | `{user_id}`，切换演示身份 |
| GET | `/api/events` | SSE `text/event-stream`：`change` / `scenario` |
| GET | `/api/scenarios` | 场景列表 |
| POST | `/api/scenarios` | `{name}`；新建独立 SQLite 场景并 seed + V01 |
| POST | `/api/scenarios/{id}/activate` | 激活场景 |
| POST | `/api/clock/advance` | `{minutes, note?}`；只允许 planner；业务时钟推进 |
| GET | `/api/experiments` | 只读实验 JSON（缺失时 404 并给出提示） |

## 2. 主数据与订单

| 方法 | 路径 | 主要输入 / 说明 |
|---|---|---|
| GET | `/api/master-data` | 物料、BOM 版本及行、路线工序、工作中心/设备、班次、供应商 |
| PATCH | `/api/items/{id}` | 供物料计划参数，例如 safety_stock/lead_time_days/min_order_qty/pack_multiple |
| POST | `/api/boms` | `{parent_item, revision, name, activate, lines:[{child_item_id,qty_per}]}`；新版本会检查环/子件/数量；旧版本保留 |
| GET | `/api/orders` | 订单及行、确认/取消/发货汇总 |
| POST | `/api/orders` | `{id?, customer, due_at, priority_weight, lines:[{item_id,qty}], notes?}` |
| PATCH | `/api/orders/{id}` | 改交期/优先级/行（未关闭前） |
| POST | `/api/orders/{id}/confirm` | 确认后将确认订单转成工单（每个订单行按 BOM 展开） |
| POST | `/api/orders/{id}/cancel` | 仅未生成工单且未发货的订单 |
| POST | `/api/urgent-orders` | 急单：建订单、重跑 MRP、转本次全部开放建议；响应含新订单/WOs |
| GET | `/api/mrp/latest` | 最近一次 MRP 运行 |
| GET | `/api/mrp/runs/{id}` | 指定 MRP 行、建议、解释 |
| POST | `/api/mrp/run` | `{notes?}`，运行纯函数 MRP 并持久化；bump state_version |
| POST | `/api/mrp/suggestions/{id}/convert` | `{qty?}` 部分/全部转采购单或工单；剩余留 open/partial |
| POST | `/api/mrp/suggestions/{id}/dismiss` | 人工忽略建议 |
| POST | `/api/imports/orders/preview` | `{filename, content, idempotency_key}`；逐行字段级校验、公式注入防护、重复检查 |
| POST | `/api/imports/orders/{id}/commit` | 提交已预览批次；状态版本过期拒绝、错误批次原子拒绝 |
| GET | `/api/imports/template/orders` | 下载订单 CSV 模板（同列） |

`orders.csv` 列：`order_id,customer,line_no,item_id,qty,due_at,priority_weight`。所有文本应视为数据，不执行公式；导出 CSV 使用 `guardCSV` 给 `= + - @` 开头的值加前导 `'`。

## 3. 采购、库存、质检、追溯

| 方法 | 路径 | 主要输入 / 说明 |
|---|---|---|
| GET | `/api/inventory` | 采购单及其行、lots 与各 bucket 余额、待检检验、返工记录 |
| POST | `/api/purchase-order-lines/{id}/receive` | `{qty, note?}`；部分/全部收货；先产生 quarantine lot + incoming 检验 |
| POST | `/api/inspections/{id}/result` | `{pass_qty, rework_qty, reject_qty, notes?}`；数量必须等于送检数 |
| POST | `/api/rework-records/{id}/complete` | 返工完成，产生 pending recheck inspection |
| POST | `/api/lots/{id}/freeze` | `{reason}`；qc 权限；冻结可领/可发，不删历史 |
| POST | `/api/lots/{id}/unfreeze` | `{reason}`；要求原因；解冻后恢复可用 |
| GET | `/api/trace/lot/{id}` | 返回 `root`, `nodes`, `edges`, `work_orders`, `orders`, `shipments`, `inspections`；批次正反向影响范围 |
| GET | `/api/shipments` | 发货记录（可按订单筛选） |

**入库数字约束**：`pass+rework+reject=qty_inspected`；`completed_good + scrap ≤ qty`；recheck 只补 qualified 的剩余数；`qualified_qty≤qty`, `received_qty≤qualified_qty`。

## 4. 工单 / 现场执行

| 方法 | 路径 | 主要输入 / 说明 |
|---|---|---|
| GET | `/api/work-orders` | 工单、材料、工序，派生 `all_issued/all_reserved` |
| POST | `/api/work-orders/{id}/reserve` | 备料预留；只取 available 且未冻结 lot（FIFO）；响应 shortage 明细 |
| POST | `/api/work-orders/{id}/issue` | 从有效预留领料，写 inputs、消耗预留，`qty_issued` 累加 |
| POST | `/api/work-orders/{id}/operations/{seq}/start` | `{}`；检查前序、齐套、工单状态；只允许 operator |
| POST | `/api/work-orders/{id}/operations/{seq}/pause` | `{}` |
| POST | `/api/work-orders/{id}/operations/{seq}/resume` | `{}` |
| POST | `/api/work-orders/{id}/operations/{seq}/report` | `{qty_good, qty_scrap, note?}`；可多次累计；超报拒绝；最后工序满额自动建 final 检验 |
| POST | `/api/work-orders/{id}/receive-finished` | `{note?}`；仅 `awaiting_receipt/rework`，入 available lot；可部分入库 |
| POST | `/api/work-orders/{id}/lock` | `{seq?, locked:boolean}`；只允许 pending 工序；写 plan lock（需要近期计划时间） |
| POST | `/api/work-orders/{id}/cancel` | `{reason?}`；仅未执行工单；释放 active 预留 |

`start/pause/resume/report` 的幂等键在报工（`operation_reports.idempotency_key`）生效；所有状态变化检查 actor 权限并 bump version。

## 5. 排程、候选、假设

| 方法 | 路径 | 主要输入 / 说明 |
|---|---|---|
| GET | `/api/scheduling` | `state`（当前版本/时钟）、`current_plan`（含 snapshot+assignments+summary）、`plan_versions`、`candidates`、`jobs`、`planning_cases`、`downtime` 等 |
| POST | `/api/schedule-batches` | `{methods?:["fcfs","edd","spt","cpsat"], case_id?: string, base_plan_id?: string}`；创建异步 jobs，共享 snapshot |
| GET | `/api/candidates/{id}` | 候选详情（含 snapshot JSON、result JSON） |
| POST | `/api/schedule-jobs/{id}/cancel` | 取消仍在 queued/running 的 job；保留审计 |
| POST | `/api/candidates/{id}/publish` | `{}`；校验 state_version 与权限；写 plan version、固化 assignments、释放工单 |
| POST | `/api/candidates/{id}/discard` | 丢弃候选（不发布） |
| GET | `/api/plan-versions/{id}` | 历史版本详情 |
| POST | `/api/planning-cases` | `{kind:"downtime", machine_id,start_at,end_at,name,reason?}` 或 `{kind:"material_delay", po_line_id,new_promised_at,name,reason?}`；基于当前现场 fresh snapshot 创建假设；不与在制固定区间重叠 |
| POST | `/api/disruptions/supplier-delay/preview` | `{po_line_id,new_promised_at}`；返回 `id`、受影响订单/缺口、3 个 options、message |
| POST | `/api/disruptions/supplier-delay/{id}/execute` | `{option:"expedite"|"split"|"reschedule", ...}`；执行真实供货动作并 bump version |

`/api/scheduling` 的 `candidates[].stale` 由当前 `state_version` 与候选生成版本比较得出；`current_plan.summary.stale` 同理。已发布计划快照的 `state_version` 在发布时设为发布后的新值；候选保留旧值。

**协议**：Go 以 stdin 向 `solver.py` 发送一个 JSON（快照、method、options），Python 只向 stdout 写结果 JSON；没有网络、无 DB 访问。求解器退出后 Go 用 `ValidateSchedule` 独立验证，不信任 solver 自报的指标和 optimal。

## 6. 分析、导出与 UI 所需数据

| 方法 | 路径 | 说明 |
|---|---|---|
| GET | `/api/analytics/summary` | 交付、齐套、工单、设备负荷、质量、库存、动态 alerts、definitions；参数：`date_from,date_to,order_id,work_center,plan_version`（以实际实现支持的为准） |
| GET | `/api/analytics/detail` | 下钻 `?metric=delivery|kitting|work_orders|equipment_load|quality|inventory|alerts`，返回 rows、filters、definitions |
| GET | `/api/exports/{kind}` | `kind ∈ orders|mrp|workorders|plan|review`；`format=csv` 或 `md`；CSV 带 BOM、公式注入防护 |
| GET | `/api/experiments` | 返回 `fixtures/benchmark/results.json`；不参与业务状态 |

指标口径详见 [data-dictionary.md](data-dictionary.md) 第 4 节；状态机详见 [state-machines.md](state-machines.md)。

## 7. 最小示例（实际 curl）

```bash
BASE=http://127.0.0.1:8787
# 自动建立 planner session，并保留 cookie
curl -sS -c /tmp/lp.cookie "$BASE/api/bootstrap" > /tmp/lp-bootstrap.json
curl -sS -b /tmp/lp.cookie "$BASE/api/scheduling" | head -c 400

# 试算四种方法（基线）
curl -sS -b /tmp/lp.cookie -H 'Content-Type: application/json' \
  -X POST "$BASE/api/schedule-batches" \
  -d '{"methods":["fcfs","edd","spt","cpsat"]}'

# 切换为仓管员，收货后切 QC 判定、切操作员报工；所有写操作均走 HTTP API
curl -sS -b /tmp/lp.cookie -H 'Content-Type: application/json' \
  -X POST "$BASE/api/session" -d '{"user_id":"warehouse"}'
```

不要用 curl 示例去推断固定 ID：WO/PO/lot/candidate 等 ID 每次 seed 生成（前缀可辨，例如 `PV-`、`CAND-`、`WO-`、`PO-`）；请从 GET 响应取真实 ID。

## 8. 限制与错误语义

- 没有 OpenAPI/Swagger 自动生成；本文件是人工契约，字段以 Go 结构体 JSON tag 为准。
- 所有时间字符串是 RFC3339 UTC；`due_at` 用本地时区编写时请带 `+08:00`。
- 不提供生产级租户隔离、CSRF 保护、速率限制或认证；仅本地演示。
- 422 用于导入校验；一般请求体错误 400；状态冲突/过期 409；未登录/过期 session 401；权限不足 403；不存在 404。
