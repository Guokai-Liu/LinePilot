# 状态机与转换守卫

所有状态均由 Go 服务端持久化，前端只按服务端状态显示可用动作。下列“禁止”是服务端校验，不是仅 UI disabled。

## 1. 订单

```mermaid
stateDiagram-v2
  [*] --> draft: 新建/导入预览确认（草稿）
  draft --> confirmed: 确认订单 → 生成工单
  draft --> cancelled: 未生成工单且未发货
  confirmed --> closed: 所有订单行足量发货
  confirmed --> cancelled: 仅当未生成工单且未发货
  closed --> [*]
  cancelled --> [*]
```

- `confirmed` 时才生成工作单；确认后改交期/重量会 bump state_version，旧候选 stale。
- 已生成工单或已有发货记录的订单不能直接取消（`409 order_has_documents`）；已关闭订单不能取消。
- 订单改单在 `draft/confirmed`（未关闭前）允许的范围修改交期和优先级；不允许改已发数量。
- 发货行累计不得超过订单数量（`over_shipment`）；`closed` 后再次发货拒绝。

## 2. 工单（work_orders）

```mermaid
stateDiagram-v2
  [*] --> planned: MRP 转单/人工建单
  planned --> released: 发布计划（排程）后释放
  released --> in_progress: 首道工序开工
  in_progress --> paused: 暂停
  paused --> in_progress: 续工
  in_progress --> awaiting_qc: 最后一道工序报满
  awaiting_qc --> rework: 首检 rework>0
  rework --> awaiting_receipt: 返工完成 + 复检 pass 全部
  awaiting_qc --> awaiting_receipt: 首检 pass（无需返工）
  awaiting_receipt --> closed: 登记完工入库，received_qty=qualified_qty
  planned --> cancelled: 计划取消
  released --> cancelled: 未开工前
  [*] --> closed: （仅状态定义；不允许绕过质检）
```

要点（代码检查）：

- 开工只能：工单 `released/in_progress`，本工序 `pending`，前序工序全部 `done`，组件全部领料覆盖（`all_issued`），未冻结、非取消。前序未完成 → `previous_operation_open`。材料不足 → `material_not_ready`。
- 暂停只能 `in_progress`；续工只能 `paused`。暂停/续工会改变工单状态并留时间戳。
- 报工只能 `in_progress`；`qty_good + qty_scrap` 不得超过未报数量；实际报工累计可多次（4+6 等），累计超量拒绝；重复请求通过幂等键或累计保护不增数。
- 最后一道工序完成（累计 good+scrap = 工单数量）自动创建 `final` 检验；有已报量等中间态不会自动完工。
- 有返工时工单只能等返工完成 + recheck 通过（`rework → awaiting_receipt`）。首检 pass 数 + 复检 pass 数不得超过工单数量（通常 qualified=10，从不累加成 11）。
- 完工入库只允许 `rework` 或 `awaiting_receipt` 且 qualified>received；`received_qty ≤ qty`。入库后释放工单。
- 取消只在不执行时允许；已开工、已完工或已有结算的工单拒绝；取消释放 active 预留。
- 已开工/已完工的工序在后续快照中作为 fixed 任务（`locked=true`、fixed_start/end/machine），不得移动；尝试对非 pending 工序使用 `/lock` 返回 `operation_locked_by_execution`。

## 3. 工序（work_order_operations）

```
pending ──start──> in_progress ──pause──> paused ──resume──> in_progress
                         │                                   │
                         └────────report (未满足)────────────┘
                         └────────report (最终累计满)────────> done
pending / released 状态下可被计划“锁定”，但不改变 seq 业务状态
```

- `completed_good ≥ 0`，`scrap_qty ≥ 0`；同一工序累计 good+scrap 不超过工单数量。
- `start` 写入 actual_start；`report` 达到工单数量且是最后 seq → 工序 done，工单 `awaiting_qc`。多道工序时只有最后一道完成才送检。
- 已 `done` 的工序不能再 start/report；`pause/resume` 的非法转换会 409。

## 4. 检验与返工

```mermaid
stateDiagram-v2
  [*] --> pending: 收货 / 最后一道报工 / 返工完成
  pending --> completed: 判定（pass+rework+reject=送检数）
  pending --> pending: 非预期重复请求幂等返回
```

- **incoming（来料）**：合格 `pass` 增 available，`reject` 增 rejected（quality.go 决定 ledger）；不允许 rework>0；全部待检批次仍 quarantine。
- **final（首次完工检验）**：送检数 = 工单数量；可 pass / rework / reject。`rework>0` 会创建 `rework_records open` 且工单 `rework`。**首次合格率分母只含 final**。
- **recheck（返工复检）**：在 `rework_records.complete` 后创建，送检数 = 返工数量；判定 pass 后只补剩余合格数，**不进入 FPY 分母**，避免 9+1 被算成 10/10 或重复产量。
- 任一检验判定后 不可重新判定；`completed` 的记录不会二次写入。状态用 `qty_pass + qty_rework + qty_reject = qty_inspected` 校验。
- 返工完成只允许 `open` 返工；完成后生成一个 pending recheck，重复完成返回错误（或幂等结果）。
- 工单 `qualified_qty` 只在通过检验（含 recheck）时增加；`received_qty` 只在实际完工入库时增加。

冻结/解冻批次是 lot 的横切状态：`frozen=1` 阻止新预留/发货；解冻要求原因，保留 frozen event 历史，不修改历史台账。

## 5. 采购与收货

| 实体 | 允许路径 | 拒绝示例 |
|---|---|---|
| `purchase_orders` | `confirmed → partially_received → received`；`confirmed → cancelled`（无收货时） | 已收完再收、超收 `over_receipt` |
| `purchase_order_lines` | `qty_received` 每次 ≤ `qty_open`；可以分多次收（5+7）；行 open=0 后关闭 PO | 无待检？收货必须先 quarantine + incoming pending |
| `receipts` | 每次生成一个 lot 和一张 incoming 检验；带幂等 key | 相同 key 同载荷重放返回原 receipt；不同 key 不能把同一数量再收一遍（qty 校验） |
| `lots` | 收货入 `quarantine`；incoming pass 后转 `available`；reject 转 `rejected`；`freeze → hold`（只影响后续可用） | `available` 中冻结批次不能领料/发；解冻要原因 |
| `inspections` | pending → completed，类型 incoming/final/recheck 对应规则见上 | 重复判定 `inspection_already_completed`；超数量 `inspection_quantity_mismatch` |

供应商延误（supplier delay）三种**真实**动作（不是只做预览）：

- `expedite`：把该采购行的承诺到货日改早（或恢复），留 execution note/审计。
- `split`：拆成按期部分 + 新采购行（新的到期日、数量），原行未收量减少；总量守恒。
- `reschedule`：把受影响订单与在制工单的需求交期顺延，但采购新承诺日生效。
每个动作只允许从 `open` case 执行一次，执行后 `executed`；预览 case 未真正影响业务单据。

## 6. 排程任务 / 候选 / 计划版本

```mermaid
stateDiagram-v2
  [*] --> queued: 创建 batch（4 个 solve_jobs）
  queued --> running: 求解器开始
  running --> succeeded: 合法结果入库
  running --> failed: 超时/校验失败/错误
  queued --> cancelled: 用户取消
  running --> cancelled: 取消
  succeeded --> [*]: 生成 candidate（未发布）
  candidate --> published: 发布成功（状态版本匹配）
  candidate --> discarded: 用户丢弃
  candidate --> stale: 现场状态改变
```

- **候选**保存生成时的 snapshot 和 result；状态字段 `feasible/optimal/status` 与指标来自 solver + Go 重算验证。`stale` 是视图字段，由 `state_version` 对比得出。
- **发布**前置：候选存在；`state_version == 当前`；不是已丢弃/已取消；有完整可行 assignment；当前用户拥有 `schedule:publish`。成功写新 plan_version、assignments、更新工单计划字段并释放 `released` 工单；旧当前计划 `is_current=0` 保留。
- 任何后续业务写操作 bump 版本后，候选和当前计划标记 stale（只能回看，不能覆盖）。再次发布旧候选返回 `409 stale_schedule`。
- **计划/假设案例（planning case）**：open 时快照冻结；创建时 `base_snapshot_json` 与 `snapshot_json` 保存差异；发布后 case 可 closed；不修改现场数据。urgent_order 同时创建新订单并触发 MRP→转单，随后清空所有开放建议并重算，最终产生新 WOs。
- **异步任务取消**：queued/running → cancelled；取消后无 candidate；如果已经成功则不能伪 cancel。
- **超时**：`TIMEOUT_NO_SOLUTION` 是预算内没找到解，不等同于 `INFEASIBLE`（只有 CP-SAT 返回 INFEASIBLE 才是不可行证明）；启发式 `HEURISTIC_FAILED` 也不等于证明不可行。

## 7. 场景与会话

- `scenarios` 生命周期：`active` 场景切换时，生成新场景独立 DB（每次重新 seed + 初始 MRP + 四方法 + 发布 V01）。旧场景文件保留；不删除其他场景。
- session 角色切换是演示身份切换（Cookie session），权限由服务端 `rolePermissions` 复核；不是生产认证。

## 8. 失败/幂等约定

- 业务写失败统一在事务回滚：不留半张单据；例如 BOM 插入子件失败不会留下 BOM 头，非法导入整批不写订单。
- 幂等请求头 `Idempotency-Key`：同一键同一载荷返回第一次的回执；同一键不同载荷拒绝；不复记库存/产量/发货。
- 相关错误码在 [api.md](api.md) 有例子；所有写请求都要带 `Content-Type: application/json`。
