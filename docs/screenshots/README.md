# 真实运行截图索引

> 文中 `proof/` 是开发阶段的本地记录，未随仓库分发。复现实例请看[操作指南](../first-run.md)。

这些是 **Chrome 无头真实运行** 的截图（Playwright-core + 本机 Chrome；`file` 元数据、视口、状态来源见交付 `proof/checks/docs-screenshot-info.json` 与 `proof/`）。没有图片合成/替换 UI 数据（`cover-1280x640.png` 是**封面**，用本地 SVG 与真实截图排版，图内已标记“封面 / 宣传素材 · 非运行界面”）。所有数据为合成虚构。

| 文件 | 场景 / 来源 | 视口 |
|---|---|---|
| `01-overview.png` | 全新 seed 的 demo DB（8787），state_version=7，V01 | 1440×900，整页 |
| `02-materials-mrp.png` | 全新 seed；BOM 展开、MRP 已转单建议与收货 | 1440×900，整页 |
| `03-schedule-compare-viewport.png` | 新 seed 8787 同源场景的临时 DB（8794）；真实四方法批次完成后，打开 CP-SAT 新候选对比（首屏） | 1440×900 |
| `03-schedule-compare-focus.png` | 同上，聚焦候选甘特与对比 | 1440×900 |
| `03-schedule-compare.png` | 同上，整页 | 1440×900，整页 |
| `04-shopfloor-execution.png` | 全新 seed；现场执行页面初始状态（可选工单队列） | 1440×900，整页 |
| `05-quality-trace.png` | 浏览器完整 E2E 后的状态（8790/`ui-acceptance.db`），对 CTRL-A 成品批次 `FG-CTRL-A-12250346-0f0581` 追溯；已修复 chain 的 from/to 方向 | 1440×900，聚焦滚动位置 |
| `05-quality-trace-full.png` | 同上，整页 | 1440×900，整页 |
| `06-benchmark.png` | 全新 seed；`/experiments`，读取 48 行基准结果 | 1440×900，整页 |
| `07-master-data.png` | 全新 seed；主数据页面 | 1440×900，整页 |
| `cover-1280x640.png` | 社交预览封面；本地 SVG 排版 + 真实 schedule 首屏片段，含“封面”文字 | 1280×640 |
| `cover.svg` | 封面源文件（内嵌截图 base64；可本地重放） | 1280×640 |

补充（在交付 `proof/checks/`，不复制进 docs）：`schedule-comparison-1440.png`、`schedule-downtime-compare-1440.png`、`ui-flow-quality-trace.png`、`supplier-delay-preview-1440.png`、`*-1024.png` 等多视口原始截图。
