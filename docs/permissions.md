# 角色与权限边界

> 这是本地演示原型的**演示身份**，不是企业认证：`GET /api/bootstrap` 在无 Cookie session 时自动创建 `planner` session，顶栏下拉可切换五个虚构身份。没有密码、MFA、SSO、租户或公网监听。任何写接口都由 Go 服务端按 session user 的 role 检查；前端 disabled 只是提示。

## 1. 虚构身份

| user_id | 姓名 | 角色 | 展示 |
|---|---|---|---|
| `planner` | 林晓岚 | 计划员 | 需求/主数据、MRP、排程/发布、假设、时钟推进 |
| `warehouse` | 周铭 | 仓管员 | 采购收货、备料预留、领料、完工入库、发货 |
| `operator` | 陈工 | 操作员 | 开工、暂停、续工、报工、返工完成 |
| `qc` | 许宁 | 质检员 | 来料/完工/复检判定、批次冻结/解冻 |
| `manager` | 顾总 | 主管 | 只读；仅有 `alerts:ack` 权限位（当前无独立确认路由） |

所有姓名/组织为合成演示数据。

## 2. 服务端权限矩阵（`rolePermissions`）

| 权限 | planner | warehouse | operator | qc | manager | 对应写操作 |
|---|:---:|:---:|:---:|:---:|:---:|---|
| `orders:write` | ✓ |  |  |  |  | 新建/改单/确认/取消/急单 |
| `imports:write` | ✓ |  |  |  |  | CSV 预览/提交 |
| `mrp:run` | ✓ |  |  |  |  | 运行 MRP |
| `mrp:convert` | ✓ |  |  |  |  | 建议转采购/工单、忽略 |
| `schedule:run` | ✓ |  |  |  |  | 四方法批次、取消/丢弃候选 |
| `schedule:publish` | ✓ |  |  |  |  | 发布候选 |
| `planning_case:write` | ✓ |  |  |  |  | 停机/延期假设、供应商延误预览/执行 |
| `plan:lock` | ✓ |  |  |  |  | 锁定/解锁工序、取消未开工工单 |
| `master:write` | ✓ |  |  |  |  | 物料参数、BOM 新版本 |
| `clock:advance` | ✓ |  |  |  |  | 推进业务时钟 |
| `scenario:write` | ✓ |  |  |  |  | 新建/切换场景 |
| `receipt:write` |  | ✓ |  |  |  | 采购收货 |
| `wo:reserve` |  | ✓ |  |  |  | 备料预留 |
| `wo:issue` |  | ✓ |  |  |  | 领料 |
| `wo:receive` |  | ✓ |  |  |  | 完工入库 |
| `shipment:write` |  | ✓ |  |  |  | 按订单行分批发货 |
| `inventory:adjust` |  | ✓ |  |  |  | 权限位保留；当前无独立盘点路由 |
| `op:start` |  |  | ✓ |  |  | 开工 |
| `op:pause` |  |  | ✓ |  |  | 暂停 |
| `op:resume` |  |  | ✓ |  |  | 续工 |
| `op:report` |  |  | ✓ |  |  | 报工 |
| `rework:complete` |  |  | ✓ |  |  | 返工完成并送复检 |
| `inspection:write` |  |  |  | ✓ |  | 检验判定 |
| `lot:freeze` |  |  |  | ✓ |  | 冻结批次 |
| `lot:unfreeze` |  |  |  | ✓ |  | 解冻批次 |
| `alerts:ack` | ✓ | ✓ | ✓ | ✓ | ✓ | 权限位；当前无独立确认路由 |

**读接口**：登录 session 的任何角色可读（`auth("", ...)`）；没有 secret 数据，但所有读也受本地 session Cookie 约束（除健康检查）。

## 3. Cookie 与 session 流程

1. `GET /api/bootstrap`：如果无 session，自动创建 planner session 并返回 `200`；若携带有效 session，返回当前用户、角色、可见用户列表、场景与时钟。
2. `POST /api/session` `{ "user_id": "qc" }`：切换演示身份，设置新的 HttpOnly session Cookie。服务端在 session 里记 user_id，后续所有请求查数据库的 user/role。
3. `POST /api/scenarios` / `POST /api/scenarios/{id}/activate` 只允许 planner（`scenario:write`）。
4. `GET /api/events` SSE 与页面共享 session；不在 URL 暴露 token。

## 4. 权限生效与失败

- 角色检查在 `Server.auth(permission, handler)` 中统一进行：session 解析 → role→permission 布尔 → 403 `forbidden`。
- 前端 `can(permission)` 仅用于 disabled / 提示，不缓存为权限依据；切换 role 后 `refresh` 重新拉 bootstrap；API 403 一律显示服务端错误。
- 典型反例已验证：
  - manager 调用 `POST /api/candidates/{id}/publish` → 403 forbidden（E2E）。
  - 普通角色跨权限操作 → 403；仓库不能在 QA 未放行前领用待检 → API 拒绝（质检门）。
  - 已开工/已完工工序由 operator 报工；计划员 cannot start/issue。
  - 质检判定后不能重复判定（状态检查，即使有权限也拒绝）。
- 权限矩阵是安全边界，但**不是**生产级安全：演示环境没有密码、HTTPS、RBAC 管理界面；仅 `127.0.0.1` 监听。对外公开前需要重新设计认证与审计。

## 5. 账务幂等与权限的交叉

- 幂等键回复只对同一 actor/相同 action 有效；任何重放也会先做权限检查再返回历史回执，避免绕过权限。
- 收货、检验、报工、完工入库、发货的幂等键失败不会污染 state_version。

## 6. 文件与本地边界

- HTTP 服务器只绑定回环地址（默认 `127.0.0.1:8787`）；`--addr 0.0.0.0:...` 不是默认，文档不建议。
- 运行期只写 `runtime/`（数据库、日志、pid）与 `LP_ENV` 依赖缓存；不会写系统配置或访问其他项目。
- 没有真实外部模型调用；实验只读本地 JSON。
