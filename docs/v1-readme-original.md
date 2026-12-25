> 早期运营仿真模块的设计档案。版本、目录与验证记录仅适用于当时的开发快照，请以[当前首页](../README.md)为准。

# LinePilot · 智造排程与物料协同

**把缺料讲清，把顺序排稳。** 本地可复跑的 **APS 有限产能排程 + MRP 净算 + 工单执行 + 质量/批次追溯** 合成演示。

*A local-first planning and material-coordination workbench: turn a material shortage into a capacity-feasible plan, execute it on the shop floor, and trace every qualified unit back to its lots.*

![LinePilot 排程与候选对照，真实运行截图](screenshots/03-schedule-compare-viewport.png)

> **合成演示 · 每个企业/客户/供应商/人员均为虚构。** 没有真实模型调用、云服务或生产系统接入；本 README 中所有指标都来自本机固定场景的运行/对照实验，不是企业收益。

**入口：** [快速启动](#快速启动) · [3 分钟演示](demo-walkthrough.md) · [对照实验](#对照实验)

## 它解决什么问题

把“订单交期—BOM 层级的缺料—采购/到货—质检放行—设备/班次/停机—工序前序—锁定任务—发布—现场执行—返修/入库—分批发货—批次追溯”串成一个闭环。每个数字都能打开来源；每个状态转换都由 Go 服务端检查；旧计划不会静默覆盖新现场。

| 层 | 已完成的关键闭环 |
|---|---|
| **计划 / MRP** | 订单确认→工单；只读快照上的净需求、时间桶、安全库存、MOQ/包装倍数、工作日提前期、在途/延期/待检；建议人工转采购/工单（支持部分）；CSV 预览—原子提交 |
| **排程** | Go 生成唯一共享快照；Python **OR-Tools CP-SAT** + FCFS / EDD / SPT 四种方法；异步 jobs、超时/取消、候选对比、stale 拒绝、版本化发布；停机/来料延期/急单假设；锁定已开工任务 |
| **执行与质量** | 备料预留/领料 FIFO、开工/暂停/续工/多次报工、不可超报；首检 9 合格 + 1 返工 → 复检 1 → 最终合格入库 10（不累加成 11）；冻结阻止领料/发货；批次正反查影响范围；分批发货与幂等 |
| **管理** | 交付/齐套/工单/设备负荷（**非 OEE**）/首次完工合格率/库存异常；每张卡可下钻到行与口径；CSV 与复盘 Markdown 导出；三种视图 1440/1280/1024；固定种子实验页 |

## 快速启动

要求：Go **1.27.5**、Python 3.9+、Node 22+ 在 PATH。首次安装需联网；之后可离线。默认只监听 `127.0.0.1:8787`，不写全局包缓存。

```bash
cd LinePilot-source          # 解压后的源码根（含 Makefile）
make setup                   # venv + 锁定 OR-Tools + npm ci + go mod download
make demo                    # 构建前端/Go；后台启动；等待 /api/health
# 打开 http://127.0.0.1:8787
make stop                    # 停止（保留 DB 和证据）
```

依赖默认在项目根 `.linepilot/env`，运行数据在项目根 `.linepilot/runtime`（均被 `.gitignore` 忽略）。也可以用 `LP_ENV` / `LP_RUNTIME` 指到别处（本批交付的 `proof/env.sh` 就是这么设置的）。不要暴露端口到公网。

```bash
make test          # Go test/vet + Python unittest + TypeScript 类型检查/构建
make benchmark     # 重跑 12 快照 × 4 方法 = 48 次求解，重写结果与图表
make benchmark-regenerate   # 可选：重新生成 12 个 snapshots + manifest
```

详细前置条件、环境变量、端口冲突、重置数据库、迁移/备份见 [docs/runbook.md](runbook.md)；3 分钟可点路线见 [docs/demo-walkthrough.md](demo-walkthrough.md)。

## 业务流程图

```mermaid
flowchart LR
  A["合成订单<br/>确认 / 交期 / 权重"] --> B["MRP 净算<br/>时间桶 · BOM 展开 · 在途/安全库存"]
  B --> C["人工确认建议<br/>转采购 / 转工单（支持部分）"]
  C --> D["Go 只读快照<br/>设备候选 · 班次 · 停机 · 前序 · 材料就绪 · 固定任务"]
  D --> E["Python · OR-Tools<br/>CP-SAT / FCFS / EDD / SPT"]
  E --> F["Go 独立校验<br/>覆盖 · 窗口 · 冲突 · 前序 · 目标重算"]
  F --> G{"候选对比 · 人工发布"}
  G --> H["现场执行<br/>预留 → 领料 → 开工/暂停/续工 → 报工"]
  H --> I["质量判定<br/>首检 / 返工 / 复检 → 合格数"]
  I --> J["完工入库 → 分批发货"]
  J --> K["批次正反追溯 · 冻结影响范围"]
  G -. "旧版本 stale" .-> D
```

## 实现架构

```mermaid
flowchart LR
  subgraph Browser["React 18 + TypeScript + Vite（本地 SPA）"]
    UI["七个页面<br/>总览 / 物料 / 排程 / 现场 / 质量 / 实验 / 主数据"]
  end
  subgraph Go["Go 1.27.5 · 127.0.0.1"]
    API["net/http · Cookie session · RBAC · SSE"]
    SVC["Service：事务 · 状态机 · MRP · 快照 · 发布"]
    VAL["ValidateSchedule<br/>独立重算与拒绝"]
    DB[("SQLite per scenario · WAL")]
    JOBS["异步 solve_jobs"]
  end
  subgraph Py["Python 3.9 · OR-Tools 9.15.6755"]
    SOL["solver.py<br/>只用 stdin/stdout JSON，不读 DB/网络"]
  end
  UI -->|"JSON API + SSE /api/events"| API --> SVC --> DB
  SVC --> JOBS -->|"只读快照"| SOL -->|"分配候选"| VAL --> SVC
  API --> DB
```

完整边界、事务与不变量见 [docs/architecture.md](architecture.md)；API 见 [docs/api.md](api.md)；数据表/口径见 [docs/data-dictionary.md](data-dictionary.md)；状态机见 [docs/state-machines.md](state-machines.md)；权限矩阵见 [docs/permissions.md](permissions.md)；算法详见 [docs/algorithm.md](algorithm.md)。

## 对照实验

- **设计**：4 个场景（normal / urgent / downtime / material_delay）× 3 个固定种子 = 12 快照，每个快照 × 4 方法 = **48 行**；共享同一快照、同一班次/停机/材料就绪/前序/固定任务；CP-SAT 3 秒预算、1 worker、seed 42；全部行通过独立可行性/指标重算。
- **诚实结果**：CP-SAT **12/12** 在预算内证明最优；但最佳简单规则与 CP-SAT 的加权总拖期 **10/12 持平、CP-SAT 2/12 严格更好、简单规则 0/12 严格胜出**。SPT 9/12 更差。**不能说 CP-SAT 普遍击败简单规则。**
- **边界案例**：工作量超出窗口 → CP-SAT 证明 `INFEASIBLE`（启发式 `HEURISTIC_FAILED` 不等于证明）；可排但交期早于最早完工 → `OPTIMAL` 且 WTD=30，不是不可行。
- 生成与复核：`make benchmark`；原始行 [results.csv](../fixtures/benchmark/results.csv) / [results.json](../fixtures/benchmark/results.json)；方法、表与限制 [docs/benchmark.md](benchmark.md)；目录说明 [fixtures/benchmark/README.md](../fixtures/benchmark/README.md)。

![按场景的平均加权总拖期，本地 SVG 图表](../fixtures/benchmark/chart-tardiness.svg)

## 验收样例与关键数字

| 验算 | 实际结果（本批真实运行） |
|---|---|
| MRP 手算：CTRL-A 10 + CTRL-B 8 | MOD 毛需求 26，期初 4 → 新制 22；IC 毛需求 44，现货 20 + 在途 12 → 含安全库存 4 建议采购 **16**；PCB 缺口 0 |
| 单机 TEST-01 手算 | FCFS **360** / EDD **60** / SPT **30** / CP-SAT **30**；移除停机时最优 0；与手算对照一致 |
| 质量与发货完整流 | CTRL-A 完工首检 10：9 合格 + 1 返工（该批 **90%**）→ 返工完成 → 复检 1 → 最终合格 **10** / 入库 10 → 先发 6 余 4 → 重复不增 → 再发 4；超发/冻结被拒绝 |
| 批次追溯 | 从 IC 批次 `IC-270225-A` 正向到 4 张工单、2 张订单、3 张发货单、5 条检验；从成品批次反查同一边集（共享原料会包含受影响兄弟订单） |
| 业务时钟推进后 | 到期订单 2、按期足量 2、逾期 0；总览首次完工检验 39/40=**97.5%**（含子装配；90% 是 CTRL-A 那一张首检，不是整体） |

完整 API 流程与浏览器流程的逐步证据在交付的 `proof/checks/`：`e2e_flow.json`（99 次 HTTP 调用）、`ui-flow-log.json`（69 个 UI 步骤）、`ui-schedule-log.json`、`ui-materials-log.json`、`ui-urgent-log.json`、`api_edge_checks.json`、`responsive-check.json`。**这些是交付记录，不属于公开源包。**

## 已验证 / 未验证边界

已验证（本批真实执行）：Go 单测/vet；Python 求解器 8 项 unittest；TypeScript 类型检查+生产构建；真实 Chrome 全 UI 生产流程（收货→质检→备料/领料→开工/报工→首检/返工/复检→完工入库→分批发货→时钟推进）；四方法批次/对比/发布/停机假设/锁定；供应商延误预览、CSV 导入；1440×900、1280×800、1024×768 共 21 个页面/视口检查（页面级横向溢出 0、console 0 error/warning）；并发抢最后一件库存与 BOM 失败事务回滚。

未验证 / 不应声称：真实工厂接入或收益、真实模型/LLM、真实登录安全、多节点/高可用、长期大数据性能、Safari/Firefox、GitHub CI 实际运行、Git 提交/推送或公开托管。**本批没有 LICENSE、没有实际 GitHub 发布；公开前由权利人决定。** 完整清单见 [docs/limitations.md](limitations.md)。

## 截图与封面

| 截图 | 真实来源 |
|---|---|
| [总览](screenshots/01-overview.png) | 全新 seed 场景，1440×900 整页 |
| [物料与 MRP](screenshots/02-materials-mrp.png) | BOM 展开、10 时间桶、建议与采购/收货 |
| [四种方法对照](screenshots/03-schedule-compare-focus.png) | 共享快照；候选甘特、指标与对比（另有[首屏](screenshots/03-schedule-compare-viewport.png)） |
| [现场执行](screenshots/04-shopfloor-execution.png) | 工位队列、物料准备、工序路线 |
| [质量与批次追溯](screenshots/05-quality-trace.png) | 完成后的真实 E2E 数据；首检 9+返工1、复检1 |
| [对照实验](screenshots/06-benchmark.png) | 全量 48 行、边界案例、口径 |
| [主数据](screenshots/07-master-data.png) | 订单、物料、BOM 版本、路线/设备/班次 |

[社交预览 1280×640 封面](screenshots/cover-1280x640.png)（[原 SVG](screenshots/cover.svg)）由本地 SVG 排版 + 真实截图片段制作，图内明确标“封面 / 宣传素材 · 非运行界面”。截图来自本机 Chrome 真实运行；没有外部图片、字体或 CDN。

## 谁该读什么

| 读者 | 推荐顺序 |
|---|---|
| 复核者 / Codex | [架构](architecture.md) → [数据字典](data-dictionary.md) → [状态机](state-machines.md) → [算法](algorithm.md) → [对照实验](benchmark.md) → `proof/` 的 `HANDOFF.md` 与原始 JSON |
| 运行/验收者 | [runbook](runbook.md) → [3 分钟演示](demo-walkthrough.md) → `make test` → `make benchmark` |
| 代码阅读者 | `backend/internal/linepilot/`、`solver/solver.py`、`frontend/src/pages/`、`scripts/run_benchmark.py`、`backend/cmd/benchgen/` |
| 项目浏览者 | 本 README → [架构](architecture.md) → 截图 → [局限](limitations.md) |

## 目录

```
backend/          Go 主后端（cmd/linepilot、cmd/benchgen、internal/linepilot）
solver/           Python 求解器 + tests + requirements.lock
frontend/         React + TS + Vite（src/pages 七个页面；无外部 CDN）
fixtures/         acceptance 六份 CSV 副本；benchmark 12 快照/manifest/results/图表
scripts/          setup/build/demo/stop/test/benchmark + run_benchmark.py
docs/             architecture、api、数据字典、状态机、权限、算法、benchmark、runbook、限制、演示
.github/          仅准备的 CI（未在 GitHub 实际运行）
Makefile          一条命令启动/测试/复算
```

**复核与限制提醒**：这是合成演示，不是生产系统；本批交付完成后由用户交给 Codex 独立复核，研发方不自行签收。公开前请阅读 [docs/limitations.md](limitations.md) 并自行决定 LICENSE/发布方式。
