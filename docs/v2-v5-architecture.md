# V2–V5 · 平台架构、边界与数据模型

## 1. 一句话

在**不动 V1 执行账**的前提下，把 V1 的确定性排程/物料内核扩展为：可导入、可版本化、可分支回放、可做销售/补货/SimPy 风险与制造净需求、可用 LangGraph + MCP 做带引用报告的**本地离线决策平台**。

```mermaid
flowchart TB
    UI["React 工作台 · 运营仿真 / 决策试算"] -->|HTTP| G["Go API · 权限 / 版本 / 任务 / 审批"]
    G --> DB[("SQLite · 业务执行账与工作区分库")]
    G --> PY["Python · CP-SAT 排程 / SimPy 回放"]
    G --> AG["LangGraph · 任务分派与澄清"]
    AG --> CP[("独立 SQLite 检查点")]
    AG -->|stdio| MCP["MCP · 8 个本地工具"]
    MCP -->|分析员身份| G
    classDef app fill:#103743,color:#ffffff,stroke:#1b6170
    classDef calc fill:#e4faf4,color:#064e48,stroke:#28a18e
    classDef data fill:#fef1d9,color:#66370c,stroke:#df9b46
    class UI,G app
    class PY,AG,MCP calc
    class DB,CP data
```

## 2. 为什么平台 DB 与 V1 分离

- V1 `*.db`：执行账（订单、库存、预留、采购、工单、质量、批次、发布版本）；本批次只在启动时通过 V1 HTTP/只读模式访问，`state_version` 在整套 V2–V4 操作前后 `7→7`。
- `platform-v2.db`：`workspaces`、`workspace_versions`（不可变 `data_json` + `content_hash` + `parent_id` + `changes_json`）、`platform_jobs`、`job_attempts`、`platform_events`、`platform_imports`、`platform_approvals`、`platform_result_cache`、`platform_artifacts`、`mapping_templates`。
- `runtime/agent_checkpoints.sqlite`：只存 LangGraph 状态；不是业务事实库。Go job 仍持有授权、任务、最终状态与结果引用。
- 因此：分支、仿真、Agent 的假设/报告不会写采购单、不会占库存、不会改排程发布。

## 3. 版本化与变更

- 版本不可变；修改只看作一个新的 `workspace_versions` 行，`parent_id` 构成树/分支；`head_version_id` 当前指针可 rollback（discard）但旧版本不删除；有子分支时不可丢弃。
- 支持 `applyVersionOps`：在途延期/改期、需求 uplift、预算、到期时刻、共享备料时点、lost-sales、库存、物料、订单权重、文档生效范围、替换 SKU 等。
- 每个版本都有 `content_hash`、`changes_json`、assumption；`DiffVersions` 输出 changes/counts/summary；重放、重命名、归档、克隆、clone workspace 也有 API。
- 数据分析/风险都基于版本快照；**模拟预览 ops** 可只读叠加到内存副本（`params.ops`）再跑 forecast/replenish/simulate/risk/mrp，不落成版本；Agent 使用同一机制来表达“澄清后的延迟/增幅/预算”的只读预览（`preview_ops`）。

## 4. 导入（CSV / XLSX / DOCX / Markdown）

- `platform_import.go` + `platform_import_spec.go` + `platform_office.go`。
- 表：`sales_history`, `inventory`, `inbound`, `items`, `bom`, `orders`, `open_pos`, `routes`, `shifts`, `machines`；制度 `.md/.txt/.docx` → `documents`（P id、版本、生效/失效、章节、原文行号）。
- 预览：识别表类型、原始表头、映射展示、逐行验证错误/警告、缺失假设；预览记录保存到 `platform_imports`，不写版本。
- 提交：`confirm=true`、可选 `expected_version_id`（并发保护）、再次验证、原子写入新版本；错误批次 422；幂等状态 committed。
- PDF 明确未启用（“尚未启用”）。
- XLSX 按 `data_only` 读，不执行公式；保留前导零格式；DOCX 读 word/document.xml，Heading2→`##` 级分节。全部只读 zip/XML，无宏。

## 5. 能力门与“不编造”

- `WorkspaceData` 销售：需要有历史销量 + 库存；出补货建议还需要采购提前期。制造：基础物料/订单可做净需求；**routes + shifts + machines 齐备才 `ready=true` 允许有限产能**。
- 缺资料时 API 返回 state 与 `missing`；页面显示“缺资料/降级/可精算”及原因，不显示假结果。
- 销售 `LostSales` / 售罄警示：售罄日实销可能被截断，绝不当作未满足需求真值；不输出毛利/价格弹性（无价格资料时）。
- 制造 MRP：Kahn 层序展开（先把同层所有父件 gross 聚齐，再展开下层），避免按父件重复扣库存；共享备料时点由假设/快照/日期确定。
- 图：`platform_graph.go` BFS `upstream`（IC→MOD→CTRL-A/B→订单）或 `downstream`；返回 node/edge/order_ids/max_depth。note 明确只是候选影响，不是实际逾期。

## 6. 任务、事件与并发

- `platform_jobs` 持久状态机：`queued → running → succeeded | failed | cancelled`；4 个 worker（为 Agent 等待子工具任务预留）。
- 幂等：`(workspace_id, idempotency_key)` 唯一；同 key 同 payload 返回旧 job；同 key 不同 payload 409；`reuse=true` 可复用历史成功结果。`request_hash` 与 `params_hash` 绑定审批的精确参数。
- lease 有 generation/expiry；心跳更新；跨超时 context 取消；失败重试最多 3 次；启动 `recoverJobs` 把 running 重排；旧 lease 的 finish 不覆盖新 generation。
- 列出/详情（attempts/events/approvals）、取消、events、workspace events、SSE 游标、Prometheus 文本 metrics。
- 审批：only `decision:approve`（approver）；必须 job succeeded；params_hash 校验；同结论重放同一记录，不同结论 409。审批只记录在 platform_approvals，**不下发**执行单。

## 7. 角色权限矩阵（本地演示）

| 身份 | 权限 | 可能动作 |
|---|---|---|
| planner 林晓岚 | workspace:write, import:write, analysis:run, …V1 | 导入、分支、跑分析、Agent 发起 |
| analyst 沈知微 | analysis:run, read | 读、跑分析/Agent；不能导入/建分支/审批 |
| approver 韩策 | decision:approve, read | 看报告、记录审批；不跑写分析 |
| 原 V1 warehouse/operator/qc/manager | V1 权限 | 执行端页面仍可用；manager 只读分析 |

- Session 是服务端 cookie；所有 v2 路由都经 `s.auth(perm)` 校验；analyst 尝试写/审批实测 403（`v5_acceptance.json`）。
- 这是本地演示，不是组织级 SSO/多租户 IAM。

## 8. 增强存储 / 限制

- 本批硬约束是 SQLite 轻量本地可跑；`/api/v2/meta` 的 `enhanced_mode: not_ready_see_docs`、`storage: sqlite-local` 是诚实的。
- 本机没有 postgres/redis/docker；没有编写可执行的 PostgreSQL/Redis 适配器，也没有声称已实机。建议下一轮有实机后实现 repository 接口与迁移，并在 README/验收中改状态。

## 9. 关键文件

- 入口：`backend/internal/linepilot/platform_http.go`（路由）；`platform.go`（DB/workspace/版本）；`platform_jobs.go`；`platform_import*.go`；`platform_forecast.go`；`platform_mrp.go`；`platform_decision.go`；`platform_graph.go`；`platform_agent.go`。
- 前端：`frontend/src/pages/LabHomePage.tsx`（`/`）、`LabImportPage.tsx`、`LabWorkspacePage.tsx`、`LabAgentPage.tsx`（`/agent`）；`App.tsx` 负责路由/实验室顶栏/V1 原页面 `/overview` 等。
- 新 fixtures：`fixtures/v3/capacity/{routes,shifts,machines}.csv`；`fixtures/v4/{eval_questions.json,prompt_injection.md}`。
