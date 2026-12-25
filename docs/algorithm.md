# 排程算法与验收对照

> 本文描述实现，不是效果承诺。合成数据基准的结论与限制见 [benchmark.md](benchmark.md)；复核原始结果在 `fixtures/benchmark/results.json` 与 `results.csv`。

## 1. 从业务到快照

`snapshot.go` 只读当前场景，生成共享的只读快照（JSON）。求解器不能读数据库，因此同一个快照供四种方法使用：

- **时间**：`horizon_min` 从场景 anchor 起算（种子为 20160 分钟 = 14 天）；任务时间为相对分钟的整数。
- **任务**：每个未关闭未取消工单的每道未完成工序 → 一个任务。字段包含 `task_id, order_id, work_order_id, seq, candidates, durations, predecessors, min_start, material_ready_min, due_min, weight, queue_position, locked, fixed_*`。
- **候选设备**：工艺路线的 `work_center_id` 下所有 active 机器；每个候选的加工时长按 `setup_min + ceil(qty * run_min_per_unit * 100 / speed_pct)` 计算（speed_pct 为机器倍率；原文标准工时来自路由）。
- **窗口**：每个工作中心的班次（周一至周五 08–12 / 13–17）按 anchor 展开；减去 `downtime_windows`，得到每台机器可用的连续区间。
- **材料就绪**：对每个工单物料的全部需求，按可用/预留/确认在途/已转工单等检查“到达需求时间前能否齐套”。不足时给出 `material_ready_min` = 预计齐套时刻；无法满足时 `material_blocked=true`。**确认在途不是可用库存**；已到但待检不是可用；未转换的 MRP 建议不算供给。
- **已有进度**：`in_progress/paused` 工序按实际开工时间固定（若已开工超过计划，保留 actual_start；fixed_end 用标准时长推算），`done` 工序固定实际起止与机器；`locked=1` 的 pending 工序固定或以其计划起止为准。重排不会移动固定任务。
- **前序**：同一工单按 `seq` 的工序依赖；跨工单供给前序（子装配已完工才能装主件）来自实际工单/订单关系；这些 predecessors 不能由重排改变。
- **订单完成**：该订单所有 terminal tasks 的最晚结束时间（terminal = snapshot orders.terminal_task_ids，优先取最大 seq 工序）；目标：`weighted_tardiness = Σ weight_i × max(0, completion_i − due_i)`，`makespan = max(task end)`。
- **未排/缺料**：`material_blocked` 的工单不将被标为可排；前端"缺料原因"列出来源/到料/已确认在途等。调度快照不纳入没有对应工单的已确认订单：`BuildSnapshot` 报错，而不是静默漏单。

### 不变量（由 Go `ValidateSchedule` 复核）

- 每个 snapshot task 恰好分配一次，machine 必须属于 task candidates，未锁定任务时长 = duration；
- 非锁定任务不早于 `min_start`、`material_ready_min`、不跨越班次/停机/时域窗口；
- 同一机器区间不重叠；predecessor 的 end ≤ successor 的 start；锁定任务 machine/start/end 必须与 fixed 一致；
- 重算的 WTD/makespan/on_time_orders 必须等于 solver 报告；`optimal=true` 只允许 method=`cpsat` 且状态为 `OPTIMAL`；
- 通过后候选才写入并可在前端对比。

## 2. CP-SAT 模型（OR-Tools 9.15.6755）

对每个任务 t、候选机器 m：`present[t,m] ∈ {0,1}`，`start[t]` 整型，`end[t]`；`AddExactlyOne(present[t,*])` 选一个候选机器；`duration = Σ_m duration[t,m] * present[t,m]`；`end = start + duration`。设备用可选的 `NoOverlap`（有停机窗口则建立可选区间/多窗口 allowed intervals），对锁定任务直接固定 interval。前序用 `end[pred] ≤ start[succ]`。材料就绪/最早开工取 `start ≥ max(min_start, material_ready_min)`。可选：窗口班次用 allowed intervals；无跨窗加工（不拆分停机）。

订单完成时间 `completion_o = max(end[t]) for terminal t`，`tard_o ≥ completion_o − due_o`, `tard_o ≥ 0`；目标按字典序等价为单一线性式：

```
minimize  (Σ_o weight_o * tard_o) * (H + 1) + makespan
```

`H` 是 horizon；一个加权拖期分钟支配任意 makespan 差值，因此等价于先最小化加权总拖期再最小化 makespan。状态：`OPTIMAL`（预算内证明）、`FEASIBLE`（预算内找到可行未证明）、`INFEASIBLE`（模型不可行证明）、`TIMEOUT_NO_SOLUTION`（UNKNOWN，不能写成不可行）、`ERROR`。time_limit/workers/seed 来自 API/保存于 `solve_jobs`。默认 3s、workers=1、seed=42；可在启动环境设置 `LINE_PILOT_SOLVER_TIME_LIMIT`。

## 3. 三种列表启发式（确定性）

四种方法读取**同一个**快照、同样的窗口/停机/前序/材料就绪/锁定任务。三种启发式是单次列表调度，不回填空格：

1. 把所有未锁定任务放入 remaining；锁定任务是已排固定项。
2. 每轮在**前序已全排**的任务里按优先级取一个：
   - FCFS：`queue_position, seq, task_id`
   - EDD：`due_min, -weight, queue_position, seq, task_id`（把最早交期排前面；同分用权重等稳定决策）
   - SPT：`min(candidate duration), due, -weight, ...`
3. 对选中任务选其候选机器上的最早可行开始时间（≥ max(min_start, material_ready, predecessors ends)、机器 floor、班次/停机窗口、前序上界）；不在已排任务之前回填。
4. 若有已排的**固定后继**，前驱任务必须在 `{fixed_successor.start}` 之前结束；如果无处可放，则启发式 `HEURISTIC_FAILED`，而不是返回违反前序的无效分配。

启发式返回 `FEASIBLE`（非最优）；`HEURISTIC_FAILED` 不是不可行证明。三种启发式均为确定性列表调度，运行时间可忽略但可能较差。

## 4. 验收算例（与产品演示数据独立）

### 4.1 MRP 手算（六份 CSV）

快照时刻 `2027-03-01 08:00 +08:00`，一个计划桶、需求时点 `2027-03-02 08:00`。无损耗、无其他需求、无 MOQ（输入默认 1）；安全库存=4；期初 IC=20，确认在途 IC=12。

- 10 台 CTRL-A + 8 台 CTRL-B → MOD 毛需求 `10*1 + 8*2 = 26`，已有 4 → 新制 22。
- 22 MOD → IC `22*2=44`，PCB 22；PCB 可用 22 → 无缺口。
- IC 期初 20 + 在途 12 = 32，需求 44 → 不考虑安全库存缺 12；含安全库存 4 → 净采购 16。`44 - 20 - 12 + 4 = 16`。
- 动态：在途由 3/1 09:00 延至 3/3 09:00（需求前不可用）时缺口 24 → 含安全库存 28；原在途保留，显示未来可能结余。
- 在途行收 8、检验放行、余 4 仍按期 → 在库 28、在途 4，新增仍是 16；待检区不能当 available；已收数量不能重复算作在途。
- 已收的 4 若延至需求后，则按期可供 28，新增采购 20；若已有新确认 16 按期在途，剩余新增 `max(0,20-16)=4`。
- B 改为 9 台 → MOD 毛需求 28 → 净制 24 → IC 毛需求 48 → 含安全库存新增 20；PCB 缺 2，SHELL-B 缺 1。

这些数值由 `mrp_engine_test.go` 的纯函数测试覆盖；对照（`fixtures/acceptance/manual_expected.json`、`README.md`）与生成器仅为验收参考，产品不读取标准答案。

### 4.2 单机排程手算（TEST-01）

只有一台 TEST-01，所有任务 0 时就绪，[120,150) 停机，不可抢占，不跨班，时间上界 480 分钟。目标为加权总拖期。

| 方法 | 顺序 | 目标值 |
|---|---|---:|
| FCFS | J1,J2,J3 | 360 |
| EDD | J2,J1,J3 | 60 |
| SPT | J2,J3,J1 | 30 |
| 最优（CP-SAT） | J2,J3,J1 或 J3,J2,J1 | 30 |

SPT 打平最优——不能宣传“CP-SAT 一定胜过简单规则”。移除停机后最优目标为 0。实现的结果与验收一致（`solver/tests/test_solver.py`，无停机时目标 0，带停机时 30）。

## 5. 求解器输入/输出协议

stdin 一个 JSON 对象（`protocol_version`, `snapshot`, `method`, `options`）；stdout 只输出一个 JSON 对象。stderr 可记诊断但不应作为结果。退出码 0 才作为 solver 正常完成；非零/超时由 Go 标记失败，且不写入 candidate。Go 另传独立 `ValidateSchedule` 校验，不读取 Python 的“已确认最优”字段作为唯一依据。协议代码在 `solver.go` 与 `solver/solver.py` 顶部 docstring。

## 6. 已知边界（不要过度外推）

- 默认 3 秒、单线程、单种子只对小型快照（种子 10–15 任务）验证；大工单集可能超时、只能返回可行或超时无解，不能保证最优。
- 没有换型、人员技能、批量重叠、设备维护概率、物料损耗、运输路径、多工厂、财务成本；时间精度为分钟。
- 启发式不回填空闲，不是最优算法；CP-SAT 模型对“锁定已完工实际实际时长”按 fixed 区间处理，不重算标准工时。
- 原型允许业务分钟冻结、同分钟开工/报工；投产前应以业务时钟和现场核验为准。
- 合成基准故意是小型双订单案例，结果仅说明实现行为与比较方法，不代表真实工厂降本/增效。
