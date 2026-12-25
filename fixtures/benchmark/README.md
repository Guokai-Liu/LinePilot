# 合成排程基准（LinePilot）

本目录是**合成对照实验**的输入、原始输出与图表，固定种子、固定预算、四方法读同一快照。不是实厂数据，不能作为收益承诺。方法学与结论见 `../../docs/benchmark.md`。

## 文件

| 文件 | 内容 |
|---|---|
| `manifest.json` | 12 个 snapshot 的 `instance_id/scenario/seed/file/sha256/locked_signature/perturbation`；每个 sha 都是实际字节 hash |
| `snapshots/*.json` | 4 场景 × 3 seed 的快照。快照由 Go 读取真实 seeded DB 后用 `BuildSnapshot` 生成（只读），遵循 Go↔Python `protocol_version` |
| `results.json` | `meta`（环境、预算、线程、seed）、`rows`（48 行原始指标 + verified）、`summary`（场景方法均值）、`comparisons`（配对）、`edge_cases`（不可行 vs 迟到）、`snapshots`（输入元数据） |
| `results.csv` | 同样的 48 行扁平表（UTF-8 BOM，pandas 可读）；空值留空 |
| `chart-tardiness.svg` | 每场景平均加权总拖期（低好）；本地纯 SVG |
| `chart-solve-time.svg` | 每场景平均求解耗时（ms）；本地纯 SVG |

## 关键列

- 标识：`instance_id, scenario, seed, method`（`fcfs|edd|spt|cpsat`）
- 规模：`orders, tasks, total_tasks`；完成：`feasible, complete, status, optimal`；`scheduled_tasks`
- 目标：`weighted_tardiness`（weight×逾期分钟）、`makespan`、`on_time_orders, total_orders, tardiness_orders`
- 变化：`changed_tasks`（与同实例 FCFS 的机器/起止不同的任务数；FCFS 为 0，不可比为空）、`gap_pct`（相对同实例最佳 WTD，%）
- 运行条件：`solve_ms, time_limit_sec, workers, random_seed, verified, verify_note`

`summary` 的 `avg_weighted_tardiness` 只平均可行行；`n` 是该场景方法的实例总数（3）。`comparisons` 是相对 CP-SAT 的配对 wins/ties/losses。`edge_cases` 的三个记录是独立小例子，不在 48 行中。

## 复核命令

```bash
cd <...>/src
make benchmark                     # 重新跑 48 次（最快）
# 可选：先由 Go 重新生成 12 个快照（ID 和 SHA 会变，非 bit-for-bit）
make benchmark-regenerate
```

单独执行：`$LP_ENV/venv/bin/python scripts/run_benchmark.py --time-limit 3 --workers 1 --seed 42`。它会先校验 manifest 中每个 snapshot 的 SHA-256，不一致即失败；每次结果独立校验（`verified` 写入行）。没有网络请求或数据库连接。

## 已知限制

- 每场景 3 个 seed；小型快照 10–15 任务；只做一次本机运行；没有统计显著性或工厂外推。
- 基准的 due/权重/紧急量/停机/延期时长是**按 seed 设定的压力扰动**，不是随机抽样。
- `benchgen` 重跑随机 WO/PO/lot ID；同种子规则不会保证 ID 相同，只看结构与算法行为。
- `meta.hardware` 与时间由运行环境自动填写；不要把它移植为别的机器性能结论。
