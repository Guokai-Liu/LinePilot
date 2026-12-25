# V5 · 展示、统计证据与分母

> 文中 `proof/` 是开发阶段的本地记录，未随仓库分发。复现实例请看[操作指南](first-run.md)。

所有数字来自本机合成数据与固定种子，**不是真实经营结果**；没有接入 ERP/MES/电商。计划值、SimPy 仿真值、实际值必须区分；`actual` 为空并在 `v5_metrics.json` 中明确理由。

## 1. 运行与证据文件

- `proof/checks/v5_acceptance.py` → **37 项有效校验**（V2–V5 新库 e2e；`state_version_before` 是元数据，不再计入第38条）。
- `proof/checks/v5_1_regressions.py` → 67 项定向补修校验（`v5_1_regressions.json`）；`v5_1_ui_checks.js` → 8 张新 Chrome 截图与 5 组状态/导出断言。
- `proof/checks/v4_agent_eval.py` → 14/14，输出 `v4_agent_eval.json`。
- `proof/checks/v5_metrics.json` → 风险基线/B 分支、Wilson 95% CI、计划 vs SimPy vs actual 分栏。
- `proof/checks/v5_responsive_check.json` → 1440/1280/1024 无横向溢出、console 空。
- `proof/screenshots/` → 原 13 张 + `v51/` 新 8 张 Chrome 实拍。

## 2. 销售补货（R2 验收数字）

历史 14 天：8,12,10,11,7,13,9,12,11,12,10,12,8,10；其中 3/5 售罄=1。
7 日均 = 75/7 = 10.7142857；3 天预测未舍入=32.1429 → 向上取整 33。
期初 30、预留 6 → 可用 24、安全 4、采购提前 2 天、复审 1 天、整箱 10、进价 5。

| 版本 | 在途 | 需求 | 可用 | 安全 | 按期 | 晚到 | 净需求 | 整箱后建议 | 采购额 | 预算 |
|---|---:|---:|---:|---:|---:|---:|---:|---:|---:|---|
| base | 3/16 | 33 | 24 | 4 | 10 | 0 | 3 | 10 | 50 | — |
| A（PO 延到 3/19） | 3/19 | 33 | 24 | 4 | 0 | 10 | 13 | 20 | 100 | — |
| B（A+需求30%+预算100） | 3/19 | 42 | 24 | 4 | 0 | 10 | 22 | 30 | 150 | 可买 20，未满足 2（limited） |

SimPy B budget_order：初始 24，第二日到 20；需求 42，满足 38，流失 4。事件序列：day start arrival → demand → day close（每日一次需求）。

## 3. 风险（100 配对样本，seed=42，SimPy 4.1.2）

| 策略 | 缺货 | 缺货率 | Wilson 95% CI | expected lost | p90 lost | expected cost |
|---|---:|---:|---|---:|---:|---:|
| planned 计划到货（base） | 50/100 | 50% | [0.4038, 0.5962] | 2.50 | 8 | 50.0 |
| no_action 无干预（base） | 99/100 | 99% | 见 metrics | 9.57 | 15 | 191.4 |
| expedite 提前到货（base） | 40/100 | 40% | 见 metrics | 1.41 | 5 | 78.2 |

- 同一外生需求/延期 draw 配对；CI 是缺货概率的 Wilson 95%，p90/p95 是模拟分布分位，**不是**参数置信区间。
- B 分支（预算受限）100 样本三策略都 100/100 缺货、expected lost 18.68；如实记录，不用来声称收益。
- `demand_cv=0.2`、`delay_prob=0.25`、`max_delay_days=2` 是合成假设。

**取舍（同一外生扰动样本）：** 相对 planned，expedite 的期望总成本 50.0→78.2（+28.2），期望缺货 2.5→1.41，缺货率 50%→40%。这是“成本换保障”的合成取舍，不是实际收益；供复核。

## 4. 制造（R3 验收数字）

- 只 items/BOM/open_po/订单 → `manufacturing.ready=false`，缺 routes/shifts/machines；补 capacity 3 CSV 后 true。
- MRP：CTRL-A 10、CTRL-B 8、MOD gross 26 / on-hand4 / net22；IC gross44 / onhand20 / safety4 / ontime12 / net16；PCB 22→0、SHELL-A 10→0、SHELL-B 8→0。
- `IC晚到2天`（PO-301-1 3/1 09:00→3/3 09:00）后：IC ontime0、late12、net28（与 28 建议吻合）。
- 图：IC upstream→MOD→CTRL-A/CTRL-B→EAST-1/WEST-1；仅候选，不是实际逾期。**V5.1 另有** `compare_manufacturing` 的 CP-SAT+SimPy 结果；`fixtures/v5/mfg-small/README.md` 给出可手算小例（基准1970/延迟4820/延期2810/催料1970+80/加班无效）与全量 fixture 对照。
- 需求 +30%（只读 preview ops）：CTRL-A gross13、CTRL-B11、MOD35→净31、IC62→净46；仅计划 MRP，未承诺采购/未排程。

## 5. 展示与分母声明

- 37 项有效验收（`count=37`，另有 `state_version_before` 单列）；14/14 题；V5.1 新增 67 条回归（含并发/审批/预算/风险/制造小例）；100 样本风险；每策略 `valid_samples=100`；原截图 13 + V5.1 截图 8；MCP 工具 8。
- 销售额/成本以“合成单位”/元（虚构）；不使用真实客户、订单、价格。
- 没有实际列（actual = null）：不能拿计划或仿真数字冒充实绩，更不能据此宣称经营收益。
- V5.1 已完成“制造有限产能仿真/对比”；仍未实现增强 PG/Redis、自动草案执行、真实 LLM、MCP 单工具超时注入，见 `docs/limitations.md` 与 `docs/v5.1-repair-notes.md`。
