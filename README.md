![LinePilot · 制造排程与供应链决策仿真](docs/showcase/linepilot.png)

# LinePilot · 制造排程与供应链决策仿真

订单快到交期，原料却要晚两天到厂。该催料、安排加班，还是接受延期？LinePilot 让计划员用同一份订单、库存和生产日历试算不同方案，逐单查看完工时间、缺料原因和成本假设。

[制造案例](#制造案例) · [快速启动](#快速启动) · [界面全景](#界面全景) · [技术栈](#技术栈) · [系统架构](#系统架构) · [排程实验](#排程实验) · [开发文档](#开发文档)

## 制造案例

![原料晚到两天时，延长班次仍延期 2810 分钟，恢复供货后按期交付](docs/showcase/case.png)

**为什么加班没用？** 订单 O1 只需要 20 分钟装配。即使每天增加两小时产能，生产线也得等到 3 月 4 日早上 8 点才有料可用。催料方案假设供应商能恢复原承诺，原料 3 月 2 日到厂，设备停机到 8 点半，复机后仍能提前 40 分钟交货。

[查看 8 份输入表](fixtures/v5/mfg-small) · [按步骤复现](docs/first-run.md) · [四种方案的运行结果](docs/showcase/result.png) · [求解与回放代码](solver/manufacturing_engine.py)

> 本地演示使用合成数据。图中数字是给定假设下的仿真值。程序不连接企业 ERP、MES 或设备，无需模型密钥。工作流使用确定性规则和本地工具。

## 快速启动

在 macOS 或 Linux 的 Bash 环境准备 Go 1.27.5、Python 3.9、Node.js 22、npm 与 Make。首次安装依赖需要联网，运行时可离线使用。

```bash
git clone https://github.com/Guokai-Liu/LinePilot.git
cd LinePilot
make setup
make demo
```

打开 [本机工作台](http://127.0.0.1:8787)，选择 **体验示例工厂** 或 **体验销售补货**。要复现上面的订单 O1，请从「导入我的数据」新建空白工作区，按[制造案例操作指南](docs/first-run.md)导入 CSV。

```bash
make stop        # 停止服务，保留本地数据
make test        # Go 测试与 vet、求解器测试、工作流语法检查、前端构建
make benchmark   # 在本地重新生成四种排程方法的对照结果
```

默认只监听回环地址。演示身份可切换，请勿向公网开放。[环境说明与排障](docs/runbook.md)

## 界面全景

### 01　导入订单，确认数据口径

工作区可以从示例开始，也可以导入 CSV、XLSX。提交前检查字段映射、时间、单位和缺失值，确认后生成不可变版本。制度文件支持 Markdown、TXT 和 DOCX。

| 决策工作台 | 导入 8 份装配数据 |
| --- | --- |
| ![选择制造、销售或导入](docs/showcase/home.png) | ![检查物料、工艺、班次与订单映射](docs/showcase/import.png) |

### 02　从物料需求到有限产能排程

沿 BOM 展开需求，扣减库存和可用在途量，再把工序顺序、班次、设备停机和锁定任务交给求解器。甘特图展示各工序分配到了哪台设备、何时开工。

![生产排程工作台中的候选甘特图和方案指标](docs/screenshots/03-schedule-compare-focus.png)

工作区把**可能受影响的订单**与**排程确认的延期**分开显示。原料不足的订单会列出受阻原因，避免把未排产误读为零延期。

| 对比基准、延迟、催料与加班 | 缺料时显示受阻订单 |
| --- | --- |
| ![装配线四种方案结果](docs/showcase/result.png) | ![缺料受阻与成本不可比](docs/showcase/shortage.png) |

### 03　模拟销售与预算约束

从基线新建分支，改变需求增幅、到货时间和预算。在[销售样例](docs/v5-benchmark.md)中，净需求 22 件，每箱 10 件，整箱建议 30 件。单价 5、预算 100 时，只能采购 20 件，仍差 2 件。逐日仿真另行计算模拟缺货量。

| 基线补货 | 调整在途、需求与预算后的分支 |
| --- | --- |
| ![销售历史、在途与补货建议](docs/screenshots/v5-replenish.png) | ![分支重算与预算分配](docs/showcase/sales.png) |

### 04　Agent 决策与证据复核

当用户只说“这批货可能晚到”，工作流会暂停并请求补充信息。恢复后可查看工具轨迹和报告。查询替代料时，系统检查物料编码、适用范围和生效版本。证据不足会转人工复核。

| 澄清缺失参数 | 确认后恢复工作流 |
| --- | --- |
| ![工作流等待人工澄清](docs/screenshots/v5-agent-clarify.png) | ![恢复后生成报告](docs/screenshots/v5-agent-resumed.png) |

[查看带原文引用的报告](docs/screenshots/v5-agent-policy.png) · [查看证据不足示例](docs/showcase/manual.png) · [查看版本号误匹配的处理](docs/first-run.md#政策复核)

### 05　现场执行与质量追溯

在独立的运营仿真区，切换计划、仓管、操作和质检角色，沿领料、报工、质检、返工、复检到发货的路径追踪批次。工作区试算不会写入这套执行账。

| 现场工单与报工 | 成品批次追溯 |
| --- | --- |
| ![工位队列与物料准备](docs/screenshots/04-shopfloor-execution.png) | ![质量追溯链路与批次](docs/screenshots/05-quality-trace.png) |

[运营仿真操作指南](docs/demo-walkthrough.md) · [计划总览](docs/screenshots/01-overview.png) · [物料与采购](docs/screenshots/02-materials-mrp.png) · [主数据](docs/screenshots/07-master-data.png)

## 技术栈

![Go 服务端、Python 约束求解、SimPy 离散事件仿真、LangGraph 和 MCP、React 与 TypeScript、SQLite 存储](docs/showcase/stack.png)

| 模块 | 关键设计 | 代码入口 |
| --- | --- | --- |
| Go 后端 | HTTP API、角色授权、任务队列、取消传播、幂等与审批 | [任务执行](backend/internal/linepilot/platform_jobs.go) · [审批](backend/internal/linepilot/platform_approvals.go) |
| MRP 与供应链 | BOM 分层展开、物料净需求、订单影响路径与补货 | [MRP](backend/internal/linepilot/platform_mrp.go) · [图遍历](backend/internal/linepilot/platform_graph.go) |
| Python 计算 | OR-Tools CP-SAT、SimPy、配对随机样本风险比较 | [排程](solver/solver.py) · [销售](solver/decision_engine.py) |
| Agent 工作流 | LangGraph StateGraph、SQLite 检查点、MCP stdio 八个工具 | [编排](agents/workflow.py) · [工具服务](agents/mcp_server.mjs) |
| React 18 工作台 | TypeScript、Vite、版本切换、任务跟踪与报告导出 | [场景工作台](frontend/src/pages/LabWorkspacePage.tsx) · [Agent](frontend/src/pages/LabAgentPage.tsx) |
| SQLite | 业务执行账、工作区版本、工作流检查点分开保存 | [平台表结构](backend/internal/linepilot/platform_schema.sql) · [版本管理](backend/internal/linepilot/platform_version.go) |

## 系统架构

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

- **试算与执行隔离。** 同一版本可派生多个分支。试算只生成候选方案，审批绑定版本和结果摘要，审批记录不会自动下发采购单或生产任务。
- **计算与解释分开。** Go 管理任务与权限。Python 负责求解和仿真。LangGraph 按问题选择节点，经 MCP 用独立分析身份访问本地 API，报告引用工具结果及制度原文。
- **信息不足时限制操作。** 缺少工艺、设备或班次时只做可支持的物料分析。规则不能确认许可时，交由人工判断。

[平台架构与数据模型](docs/v2-v5-architecture.md) · [Agent 节点与工具](docs/v4-agent.md) · [运营仿真架构](docs/architecture.md)

## 排程实验

同一份订单快照，用先到先服务（FCFS）、交期优先（EDD）、短工时优先（SPT）与 CP-SAT 分别求解。4 类场景各 3 个固定种子，共 **12 个实例、48 条结果**。

以加权总延期为指标，CP-SAT 在 10 个实例上与最佳简单规则持平，在 2 个急单插入实例上更低。下表保留其中一个持平实例，便于比较。

| 合成实例 | FCFS | EDD | SPT | CP-SAT |
| --- | ---: | ---: | ---: | ---: |
| 正常生产 · 1 | 934 | 934 | 4,230 | 934 |
| 急单插入 · 2 | 6,908 | 6,908 | 7,480 | 6,780 |
| 急单插入 · 3 | 1,413 | 1,413 | 3,588 | 642 |

数值为优先级权重乘延期分钟后求和，越低越好。样本规模有限，结果不能外推为真实工厂的交期改善率。

[实验方法](docs/benchmark.md) · [原始 CSV](fixtures/benchmark/results.csv) · [固定输入快照](fixtures/benchmark/snapshots) · [实验页面](docs/screenshots/06-benchmark.png)

## 开发文档

[快速复现](docs/first-run.md) · [排程算法](docs/algorithm.md) · [数据字典](docs/data-dictionary.md) · [API](docs/api.md) · [状态机](docs/state-machines.md) · [角色权限](docs/permissions.md) · [功能边界](docs/limitations.md)

当前版本 **V5.1e**。部分界面保留 V5 系列标识。封面与案例卡为示意图，界面截图来自本地合成数据演示。项目未接入真实大模型、生产数据库或工厂设备。
