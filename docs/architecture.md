# LinePilot 架构

> 合成演示原型：所有企业、客户、供应商和人员均为虚构；应用只绑定回环地址，只读写本机 SQLite 与本地文件。没有真实模型调用、云服务、PLC、ERP、会计或真实供应商接口。

## 1. 运行时全景

```mermaid
flowchart LR
  subgraph B["浏览器（本机）"]
    UI["React 18 + TypeScript + Vite<br/>SPA：总览 / 物料 / 排程 / 现场 / 质量 / 实验 / 主数据"]
  end
  subgraph G["Go 1.27.5 主后端 · 127.0.0.1:8787"]
    H["net/http handlers<br/>Cookie session · RBAC · JSON · SSE"]
    M["Manager：场景注册表<br/>每个场景独立 SQLite 文件"]
    S["Service：订单 / MRP / 采购 / 质检 / 工单 / 发货 / 追溯 / 分析"]
    Q["异步 solve_jobs 队列<br/>同场景有界求解"]
    V["Go 独立排程校验器<br/>ValidateSchedule"]
    DB[("SQLite · WAL<br/>schema.sql")]
    A["导入 / 导出 / 实验数据只读"]
  end
  subgraph P["Python 3.9 · OR-Tools 9.15.6755 子进程"]
    SOL["solver.py<br/>FCFS · EDD · SPT · CP-SAT"]
  end
  UI <-->|"JSON REST + SSE /api/events"| H
  H --> M --> S --> DB
  H --> A --> DB
  S --> Q
  Q <-->|"stdin：版本化只读快照 JSON<br/>stdout：分配 JSON（无网络访问）"| SOL
  Q --> V
  V -->|"通过才保存 candidate"| DB
```

### 边界与职责

| 层 | 负责 | 不负责 |
|---|---|---|
| Go 后端 | 唯一业务写入方；事务、状态机、权限、状态版本、幂等、MRP 净算、采购/质检/工单/发货/追溯、快照冻结、候选发布、输出校验、导出与 SSE | 不做优化搜索 |
| Python 求解器 | 读取同一份快照，只返回分配；三种列表启发式 + CP-SAT；不写数据库、不读时钟、不联网 | 不做业务状态改变；不做最终验收 |
| React 前端 | 只读 API 呈现数据；同一套 API 执行写入；角色切换只是演示身份，服务端仍复核权限 | 不做客户端权威状态、不直接拼接库存或延迟数字 |
| SQLite | 每个场景一个数据库文件；外键、CHECK、唯一约束、WAL | 不支持多实例共享一个运行时 |

源码分层：`backend/cmd/linepilot` 入口，`backend/internal/linepilot` 业务，实际求解器在 `solver/solver.py`，前端页面在 `frontend/src/pages/`，脚本在 `scripts/`。

## 2. 一次排程的时序

```mermaid
sequenceDiagram
  participant U as 浏览器（计划员）
  participant H as Go HTTP
  participant S as Service
  participant Q as solve queue
  participant P as Python solver
  participant V as Go validator
  U->>H: POST /api/schedule-batches
  H->>S: 权限检查 + 取得只读快照（state_version）
  S->>Q: 为四种方法建 solve_jobs
  Q->>P: stdin: {snapshot, method, options}
  P-->>Q: stdout: 分配、状态、指标
  Q->>V: 独立检查任务全覆盖、设备/窗口/停机、前序、材料就绪、锁定任务、目标一致性
  alt 校验通过
    Q->>S: 写入 candidate（带 state_version）
  else 校验失败
    Q->>S: job failed（不写入 candidate）
  end
  U->>H: GET /api/scheduling（轮询 / SSE 刷新）
  U->>H: POST /api/candidates/{id}/publish
  H->>S: 重新验证 state_version 与新鲜度
  S->>S: 事务：写入 plan_version / assignments / 已发布快照
  S-->>U: 新 plan 版本；旧候选标记 stale
```

### 关键不变量

- **先快照后求解**：候选不直接读数据库；候选带 `state_version`。状态变化后的旧候选只读，发布接口返回 `409 stale_schedule`。
- **同约束对照**：四种方法从同一个只读快照出发，使用同 horizon、同班次/停机、同材料就绪时点、同锁定任务与同目标。基准里预算、workers、随机种子固定。
- **Go 独立验收**：求解器返回“可行/最优”不能自签。`ValidateSchedule` 按快照重新检查并重算指标；若 solver 声称最优但方法不是 CP-SAT、或声称指标与重算不一致都会拒绝。
- **锁定/已开工固定**：已开工和已完工任务写入 fixed_start/fixed_end；重排时不可移动。实际耗时可能与标准工时不同（暂停等），所以已固定任务不按标准工时再强制验证，但固定起止与机器必须一致。新停机或导致未开工任务被固定的案例若与在制任务重叠，服务端以 `downtime_locked_conflict` 拒绝。
- **状态版本**：任何业务写操作 bump `scenario_state.state_version`。发布成功后在事务内再次确认版本，并把计划快照的 state_version 记为发布后的版本；候选自身仍保留产生时的旧版本，从而只能查看不可再次发布。
- **只发布当前**：发布需 `schedule:publish` 权限，必须有完整可行候选；已丢弃/已取消 jobs 不产生候选。

## 3. 时间模型

- 场景 `anchor_at` 是固定业务锚点：`2027-03-01 08:00 Asia/Shanghai`；`clock_at` 是模拟业务时钟，只有 `POST /api/clock/advance` 才推进。系统日期不参与工作日判断。
- 班次 08:00–12:00、13:00–17:00，周一至周五；种子给出一周班次日历。`horizon_min` 从锚点起算 14 天。
- 所有 minutes 为整数；`due_at` 按场景时区写入。归一到分钟 bucket 的 MRP 与排程时间轴分开：排程是连续分钟，MRP 用时间桶比较。
- 业务时钟推进后，实际指标（到期、准时、迟交）随之改变；这是仿真时钟，不是服务器系统时间。
- 演示中从“开始”到“报工”允许在同一业务分钟发生，原型不强制实际开工时刻必须 ≥ 当前业务时钟；`started_at` 记录系统戳，计划/实际一致性应由操作员实际推进业务时钟后再验证。这是原型的简化边界。

## 4. 场景隔离

`Manager` 维护安装级 `registry.db`（会话与场景清单），每个场景一个独立 SQLite 文件：

```
runtime/
  registry.db
  scenarios/<scenario-id>.db
  linepilot.db               # 默认场景文件（直接 --db 指定）
```

- 新场景时复制/重新执行同一合成种子，独立求解，不修改旧场景。
- `POST /api/scenarios` 创建；`POST /api/scenarios/{id}/activate` 切换；浏览器持 Cookie session，切换场景后 SSE 只广播该场景事件。
- 独立场景失败或异常不会影响其他场景数据；旧的演示 DB 仍可回看。
- SSE `GET /api/events` 只发 `change`、`scenario` 信号，不含财务或个人信息；断线由前端重新加载兜底。

## 5. 事务与失败处理

- SQLite 连接 `foreign_keys=ON`、`journal_mode=WAL`、`busy_timeout=5000`；写事务采用 immediate 锁避免丢失更新。
- 写接口在一个事务里完成状态检查、库存台账、单据与 state_version；任何一步失败 rollback。代表性验证：强制 `bom_lines` 插入失败时 `bom_revisions` header 不残留。
- 并发最后一件可用库存由事务串行化：两个工单同时备料只能一个得到最后一件，另一个得到 shortage；不会重复扣账。
- `Idempotency-Key` 头用于收货、检验、报工、完工入库、发货等重放：相同键 + 相同载荷返回原回执，不重复记账；不同载荷同键会拒绝。
- 没有 multi-worker/跨机器分布式锁；适合本地单用户演示，不适合作为生产级并发系统。

## 6. 前端信息架构

| 路由 | 主要职责 | 真实来源 |
|---|---|---|
| `/` 总览 | 交付、齐套、瓶颈、质量、风险队列 | `/api/analytics/summary`；卡片可下钻到明细 |
| `/materials` | 订单/BOM 展开、MRP 净算、建议、采购收货、供应商延误 | `/api/mrp/*`、`/api/inventory`、`/api/disruptions/*` |
| `/schedule` | Gantt、候选四方法与对比、发布/撤销、停机/延期/急单假设、锁定 | `/api/scheduling`、`/api/candidates/*`、`/api/planning-cases` |
| `/execution` | 工位队列、备料/领料、开工/暂停/续工/报工、返工、完工入库 | `/api/work-orders/*` |
| `/quality` | 来料/完工/复检、批次账本、正反追溯、冻结、分批发货 | `/api/inspections/*`、`/api/trace/lot/*`、`/api/orders/*/ship` |
| `/experiments` | 实验对照、原始结果与边界案例 | `/api/experiments`（只读静态 JSON） |
| `/master` | 订单、物料参数、BOM 版本、路线、设备、班次 | `/api/master-data`、`/api/orders` |

前端只保存视图状态和 filters；业务数字从服务端响应而来。`useLoad` 依赖 SSE 刷新；交互按钮按角色约束 disabled，但服务端仍重新鉴权。

## 7. 可复核代码入口

| 主题 | 位置 |
|---|---|
| 数据表与约束 | `backend/internal/linepilot/schema.sql` |
| HTTP、Cookie、权限、SSE | `http.go`, `auth.go`, `manager.go`, `hub.go` |
| 快照构建 | `snapshot.go` |
| 排程任务、候选、发布 | `schedule_service.go`, `solver.go` |
| 求解器 | `solver/solver.py`（go↔python 只用 stdin/stdout JSON） |
| MRP | `mrp_engine.go`（纯函数）, `mrp_service.go` |
| 执行、质量、发货、追溯 | `workorders.go`, `quality.go`, `inventory.go`, `shipment.go`, `trace.go` |
| 变动 | `disruptions.go`, `urgent.go` |
| 分析 / 导出 / 导入 | `analytics.go`, `exports.go`, `imports.go` |
| 合成种子 | `seed.go` |
| 基准生成与运行 | `backend/cmd/benchgen`, `scripts/run_benchmark.py` |

## 8. 明确的非目标

不接真实模型或供应商；不做真实企业集成、财务成本核算、设备 OEE、权限登录（演示 Cookie 身份可切换）、真实条码硬件或生产高可用。详细边界见 [limitations.md](limitations.md)。
