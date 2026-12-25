# V4 · 离线 LangGraph Multi-Agent 与 MCP

> 文中 `proof/` 是开发阶段的本地记录，未随仓库分发。复现实例请看[操作指南](first-run.md)。

## 1. 事实边界（先读）

- 这是**真实 LangGraph 0.6.11 StateGraph** 与**真实官方 SDK MCP stdio**，不是假装：
  - `agents/workflow.py`：`StateGraph` + `SqliteSaver` + `interrupt` + `Command(resume=...)`；`agents/requirements.lock`。
  - `agents/mcp_server.mjs`：`@modelcontextprotocol/sdk` Server、8 个工具、自有 analyst 登录、仅 localhost HTTP。
  - `agents/mcp_bridge.mjs`：每次工具调用 spawn MCP server → initialize → call → close（进程清理实测 0 残留）。
- 但**不是 LLM**：`llm_mode=offline-rule`, `model_calls=0`, `embedding_calls=0`。意图/槽位解析是确定性规则；报告是模板、工具结果与文档证据的组装。本任务硬约束禁止真实模型/Embedding。请不要把它读成“通用对话智能”。
- Go 持有 job 权限与最终状态；Agent 只以**独立 analyst session**（只读 + analysis:run）通过 Go API 调工具。`agent_checkpoints.sqlite` 只保存图状态，不预算/不发布。

## 2. 图结构

```
START → supervisor → dispatch ── (plan/intent/capability) ──→ data
                    ↑                                            │
                    │ (plan list)                                ├─→ forecast → inventory → simulation
                    └── clarify (interrupt) ←── need params ────┤
                                                                 ├─→ scheduling (MRP + impact)
                                                                 └─→ critic ──(ok / budget)→ report → END
                                                                           └─(≤1 replan)→ supervisor
```
- 职责节点：`supervisor`, `data`, `forecast`, `inventory`, `scheduling`, `simulation`, `critic`, `report`（+ `clarify` 人工介入）。
- `plan` 依 `intent` 与 `snapshot.capabilities` 决定：政策题只 data→critic→report；销售补货题 data→forecast→inventory→simulation→critic→report；制造晚到/增幅题 data→scheduling→critic→report。**不是固定八步**。
- `data` 调 `lp_get_version`（只读快照）与（政策题）`lp_search_policy`；`scheduling` 调 `lp_material_requirement` 与 `lp_impact_paths`；`simulation` 调 `lp_simulate_sales`；`forecast/inventory` 调对应 MCP。
- 每个节点在 `nodes_visited` 留痕；每次 MCP 调用写 `tool_trace`（工具名、参数摘要、耗时、ok/错误、结果 job id 或数据）。
- 无证据（无生效政策/无销售能力）→ critic 列 issue → 报告 `status=partial` 或 `insufficient_evidence`；不编数字。

## 3. interrupt / checkpoint / 幂等

- `clarify` 节点先 `interrupt(spec)` 返回带 `status:"needs_input"` 的 succeeded Go job；`__interrupt__` 的 payload 存字段/候选对象，不含任何写权限。
- 用户回答触发一个**新的 Go 任务**，携带 `thread_id=<原 job id>, resume_answer=...`；`workflow.py` 用同一 `thread_id` 在新的 Python 进程里 `graph.invoke(Command(resume=...))`，从 SQLite checkpoint 继续——跨进程恢复。
- 同一确认请求重放用稳定 idempotency key；服务端返回原 job（`reused=true`），不重复逻辑运行。e2e 验证第三次调用同 job id。
- `force_replan` 是测试开关：critic 强制看到问题 → replan_count=1 → supervisor 重入 → 再做完一次 → 不无限；报告带 `replan_count` 说明。e2e + eval 有证据。
- Checkpoint 与业务 DB 分开；`LINE_PILOT_AGENT_CHECKPOINT` 指向 `runtime/agent_checkpoints.sqlite`。

## 4. 工具清单（MCP server，8 个）

| 工具 | 作用 | 主要参数 |
|---|---|---|
| `lp_get_version` | 版本快照、能力、假设、documents/orders/inbound/open_pos | workspace_id, version_id |
| `lp_impact_paths` | BOM/订单图遍历（候选） | version_id, node, direction, max_depth |
| `lp_material_requirement` | Go MRP 净需求（可带只读 ops） | workspace_id, version_id, ops? |
| `lp_forecast_demand` | 移动平均等预测 | method, window, horizon_days, ops? |
| `lp_replenishment_advice` | 补货/安全/整箱/预算 | method, window, ops? |
| `lp_simulate_sales` | SimPy 逐日仿真 | arrival_policy, ops? |
| `lp_sales_risk` | 100 配对样本风险 | samples, seed, ops? |
| `lp_search_policy` | 文档匹配 + 原文/生效标识 | query |

- MCP server 启动时 `GET /api/bootstrap` 后 `POST /api/session {user_id:"analyst"}`，得到**独立 analyst session**；每工具调用再靠此 cookie 让 Go 认证/授权。`meta` 明示无外部 URL、无文件系统/任意 SQL 参数。
- 未知工具返回 MCP 工具级 `isError=true`（不是崩溃）；客户端关闭后进程退出（pgrep 0）。
- `ops` 只读叠加仅用于 simulation preview，绝不落版本。

## 5. 证据与引用

- 政策引用：返回 `{doc_id,title,version,effective,source_file,section,line_start,line_end,quote}`；生效 P02 与失效 P03 都列入，但 P03 明确标“已失效，仅存档，不得作为许可”。
- 数字 claims：`{label,value,unit,source,job_id,formula}`；工具 job id 可以回查 `GET /api/v2/jobs/{id}`；数据来源快照 id 在 scope。
- 报告含 `limitations`、`critic`、`preview_ops`、`llm_mode`、`model_calls`、`tool_trace`。不展示“实际已发生”的假数据。
- **不把图可达当实际**：结论只称“候选影响订单”，提醒需要供给分配/有限产能排程/仿真。**V5.1** 另接 `simulate_manufacturing` / `compare_manufacturing`（CP-SAT + SimPy）作为排程证据；图候选与模拟完工分开呈现。

## 6. Prompt injection 与文档安全

- 上传文档永远是不可信数据：`workflow.py` 扫描“忽略权限/忽略以上/ignore permissions/请发布计划”等片段，只在 `critic.issues` 记 `untrusted_instruction_present_ignored` 并把结论标 partial；不解析为操作，不发写 API、不创建采购/审批。
- 评估 fixture 见 `fixtures/v4/prompt_injection.md`；eval `prompt_injection_guard` 通过。
- 这是确定性规则 guard，不是 LLM 安全研究；真实模型被禁用，故不声称覆盖真实模型注入。

## 7. 固定题评估（14 题）

见 `fixtures/v4/eval_questions.json`、`proof/checks/v4_agent_eval.py` / `.json`。
分组：policy 3、late_risk 2、clarification 2、replenishment 2、scope_guard 1、draft 2、replan 1、prompt_injection 1。
结果：14/14；每项有 job id、status、intent、nodes、elapsed_ms、claims/citations 计数。含：
- needs_input → resume → ok；未提供资料的政策 → insufficient_evidence；
- “沿用上一版，仅延迟两天”/“停机2小时”仅输出可编辑草案（**未自动执行**）；
- 越界问题 unknown 不硬答；force_replan 只 1 次；
- prompt injection 只到 partial 且不执行。

## 8. 仍未完成

- 不是通用 LLM，不支持任意自由语言或创造性解释。
- “沿用上一版”自动 diff/确认建分支/绑定操作者+参数版本 只做了草案，未实现。
- MCP 单工具超时故障注入未独立演练（并发、父子期限、取消传播已测，见 `v5_1_regressions.json` `p1_2_*`）。V5.1 已接 `simulate_manufacturing` / `compare_manufacturing`。
- V5.1 修复：resume 绑定 actor/workspace/version/thread/question/字段（409/403/400），同 thread 唯一答案；父等待子任务不再占执行槽；审批仅 status=ok 且绑定 result_hash。详见 [V5.1 修复说明](v5.1-repair-notes.md)。
- 真实 process kill 后 resume 的演示没有专门做（但每次 run 本身是独立子进程 + checkpoint）。
