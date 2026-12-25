# 四种排程方法对照实验（合成数据）

> 结论先行：在这 12 个小型合成快照上，**CP-SAT 12/12 在 3 秒预算内证明了它的模型最优**；但与简单规则相比，**10/12 个实例 FCFS/EDD 的最好加权总拖期与 CP-SAT 持平，CP-SAT 只在 2/12 严格更好，三个简单规则没有任何一个严格更好**。SPT 在 9/12 更差。这是关于“本实现行为”的诚实结果，不是普适的算法优越性，更不是企业收益。

## 1. 数据与方法

- **来源**：`fixtures/benchmark/snapshots/*.json`；由 Go `backend/cmd/benchgen` 从全新 seed 场景生成，是 LinePilot 自身的合成订单/物料/日历快照。企业与人为虚构。
- **设计**：4 个场景 × 3 个固定种子 = 12 个实例；每个实例 4 种方法 = **48 行**。所有方法读取同一份 snapshot，共享同样的设备、班次、停机、材料就绪、工序前序、1 个已锁定工序与目标。
- **场景与扰动**（每次从同一个 seed 基础场景重跑，不累积）：
  - `normal`：调紧两张订单的交期并按 seed 变为（分钟）：(3360,4080)/(3000,3600)/(3600,4320)，权重固定 SO-2401=2、SO-2402=3；不需要额外扰动。
  - `urgent`：在原有订单/工单之上插入一张 CTRL-A 急单，数量 2/3/4，优先级权重 5/6/7，due 分别不同；调用真实的 `CreateUrgentOrder` 流程（MRP → 转单）。
  - `downtime`：在 TEST-01 上插入 3 段不同的真实停机窗口（2027-03-03/04，UTC+8 上午到中午）。
  - `material_delay`：把同一张 IC 采购行（PO line #3）的承诺到货时间按 seed 分别推迟 24/48/72 小时；调用真实的假设快照路径。
- **锁定**：每个 seed 锁定当前计划里最早的一项未开工工序并验证它在扰动前后仍是同一个固定任务（`manifest.snapshots[].locked_signature`）。锁定任务仍按同一固定区间进入四种方法。
- **求解设置（完全配对）**：CP-SAT `time_limit_sec=3, workers=1, random_seed=42`；三种列表启发式是确定性单次列表调度，0 网络/0 DB，不计人工调参。选项、版本、耗时写入 `results.json.meta`。
- **机器/软件**：macOS 15.6 arm64 (`Darwin 24.6.0 arm64`)，Python 3.9.6，OR-Tools 9.15.6755，Go 1.27.5。一次单机运行；单机结果不可外推到他机或生产。
- **验收**：每行都用 runner 内独立于 solver 的检查重算（候选设备/工时/班次/停机/前序/固定任务/目标）；solver 的验证与 Go `ValidateSchedule` 是另一层。48/48 行 `verified=true`、`feasible=true`、`complete=true`；CP-SAT 12/12 optimal；启发式不声称 optimal。
- **计分**：加权总拖期（priority_weight × 逾期分钟，升序）+ 次要 makespan。`gap_pct` 相对同实例四种方法的最好加权总拖期；本批每个实例最优值 >0，故无除零空值。`changed_tasks` 是相对同实例 FCFS 的机器/开工/结束不同的任务数（FCFS=0）；只是结构变化量，不是收益。

## 2. 结果（汇总平均，n=3/场景）

| 场景 | 方法 | 平均加权总拖期 | 平均求解毫秒 | 最优证明数 |
|---|---|---:|---:|---:|
| normal | FCFS | 2722.67 | 0.0 | 0/3 |
| normal | EDD | 2722.67 | 0.0 | 0/3 |
| normal | SPT | 4680.00 | 0.0 | 0/3 |
| normal | CP-SAT | 2722.67 | 88.3 | 3/3 |
| urgent | FCFS | 3085.00 | 1.0 | 0/3 |
| urgent | EDD | 3085.00 | 0.7 | 0/3 |
| urgent | SPT | 6357.33 | 0.0 | 0/3 |
| urgent | CP-SAT | **2785.33** | 151.7 | 3/3 |
| downtime | FCFS | 4152.67 | 0.0 | 0/3 |
| downtime | EDD | 4152.67 | 0.0 | 0/3 |
| downtime | SPT | 5253.33 | 0.0 | 0/3 |
| downtime | CP-SAT | 4152.67 | 83.7 | 3/3 |
| material_delay | FCFS | 9852.67 | 0.0 | 0/3 |
| material_delay | EDD | 9852.67 | 0.0 | 0/3 |
| material_delay | SPT | 26275.00 | 0.0 | 0/3 |
| material_delay | CP-SAT | 9852.67 | 106.7 | 3/3 |

逐实例原始行（48 行）、`gap_pct`、`changed_tasks`、每条候选的任务分配数见 `fixtures/benchmark/results.csv`；JSON 还含每行 `verified`、`status`、`optimal`、预算和 seed。图表：`chart-tardiness.svg`、`chart-solve-time.svg`；实验页面「对照实验」也读取同一 JSON 并保留所有行（不挑种子、不隐藏失败）。

### 配对比较（同一实例）

| 对照（vs CP-SAT WTD） | 严格更好 | 持平 | 更差 |
|---|---:|---:|---:|
| FCFS | 0 | 10 | 2 |
| EDD | 0 | 10 | 2 |
| SPT | 0 | 3 | 9 |
| 三个规则中取最好 | 0 | 10 | 2 |

CP-SAT 严格更好的两例出现在 `urgent-seed2`（6780 vs 6908）与 `urgent-seed3`（642 vs 1413）。CP-SAT 平均耗时 84–152 ms/场景，单次最大 162 ms，远低于 3 秒预算（一次本机运行；耗时随负载变化，精确值以 `results.json` 为准）。**在本数据上，FCFS/EDD 已经经常最优；不能把 CP-SAT 说成普遍胜过简单规则。** 这也验证了“至少一个简单规则打平”的要求。若只展示有差异的种子会误导，本报告不这样做。

## 3. 两个“不是一回事”的边界案例

来自 `results.json.edge_cases`（独立于 48 行）：

| 案例 | 输入 | CP-SAT 状态 | 可行 | 说明 |
|---|---|---|---:|---|
| 工作量超出所有窗口 | 1 任务 120 分钟，唯一设备窗口只有 60 分钟 | `INFEASIBLE` | 否 | 唯一能证明不可行的路径；对应启发式 `HEURISTIC_FAILED` 不是证明 |
| 可行但无法准时 | 60 分钟任务，t=0 最早开工，交期 t=30 | `OPTIMAL` | 是 | 最早完成 t=60 → 加权总拖期 30；不能把“迟到”写成不可行 |

另有一条 `edge-infeasible-heuristic` 记录同一不可行输入上 SPT 返回 `HEURISTIC_FAILED`。它的意义是区分“没找到解”与“证明无解”。种子验收单机算例的 4 个数值（360/60/30/30）由 `solver/tests/test_solver.py` 覆盖；那是另一组独立数据，不与本基准合并。

## 4. 如何复核

```bash
cd <解压根>/src
make setup            # 若还没装环境
make benchmark        # 重新跑 48 次求解，覆盖 results.json/results.csv 与两张 SVG
make benchmark-regenerate  # 可选：先由 Go 重新生成 12 个 snapshot + manifest，再跑
```

`run_benchmark.py` 会：
1. 校验 `manifest.json` 里每个 snapshot 的 SHA-256；
2. 对 12 快照 × 4 方法调用 `solver.solve_snapshot`，测量并记录耗时；
3. 独立重算可行性/目标/覆盖率；任何违反会标 `verified=false` 并写 stderr；
4. 计算 `changed_tasks`（相对 FCFS）、`gap_pct`（相对同实例最佳可行 WTD）、场景汇总与配对比较；
5. 生成边界案例和 `results.json.meta`（硬件、OS、Python/OR-Tools/Go 版本、预算、线程、seed、固定业务日期）。

**再生成注意**：`benchgen` 用随机生成的工单/批次 ID，重跑会得到同分布但 ID 不同的新快照和 manifest SHA；这是正常的“同一设计、同种子规则”而非宣称 bit-level 重现。`results.json.meta.generated_at` 为 UTC 系统时间，不是业务时钟。

## 5. 解释边界

- 只有 3 个 seed/场景，属于小型实现级对照，不构成统计显著性结论；没有置信区间/功效分析。
- 快照是小规模 10–15 任务，不能外推到工厂上千任务；CP-SAT 的最优性只对该模型、该 horizon 与该预算成立。
- 没有换型、人员、运输、批量重叠、真实到料波动；due/权重的基准调参不是随机抽样，是压力探针。
- 结果未换算金钱、加班、库存或交付损失。**任何“提升 x%”的说法都不能从此表推出，更不能写成真实企业收益。**
- 图表是本地纯文本 SVG（无外部字体/网络/CDN），可在 GitHub 直接查看。
