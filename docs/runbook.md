# 安装、启动、测试与复跑手册

> 文中 `proof/` 是开发阶段的本地记录，未随仓库分发。复现实例请看[操作指南](first-run.md)。

本手册只适用于**本地验收**。默认监听 `127.0.0.1:8787`，所有数据为合成数据。

## 1. 前置条件

| 组件 | 在本批实测 | 说明 |
|---|---|---|
| Go | 1.27.5 | `backend/go.mod` 要求 `go 1.27.5`；`go` 须在 PATH。不修改你的全局 Go 配置 |
| Python | 3.9.6 | 求解器与工作流分别使用 `venv` 与 `agent-venv`；OR-Tools 9.15.6755 在 `solver/requirements.lock` 锁定 |
| Node / npm | Node 22.20.0 / npm 10.x | `frontend/package-lock.json` 锁定 |
| 系统 | macOS 15.6 arm64（本批） | 代码没有 macOS 专属依赖；Linux 上的 CI 仅准备好未验证 |
| Chrome | 本机安装 | 可选，只用于浏览器的 1440/1280/1024 检查与原样截图；不是运行必需 |

不需要 Docker、数据库服务、云账号、外部模型 Key。首次安装需要联网下载 Python/npm/Go 依赖；之后可离线运行。所有依赖缓存写入 `LP_ENV`，不改全局 npm/pip。

## 2. 目录约定

无特殊参数时（`Makefile`/脚本的默认值）：

```
<source-root>/                 # 解压后的项目（含 Makefile、README）
  .linepilot/env/              # Python venv、Go 缓存、npm 缓存、二进制（可删除重建）
  .linepilot/runtime/          # SQLite、server.log、pid
```

也可用环境变量显式指定（可选）：

```bash
export LP_ENV="/path/to/batch/env"
export LP_RUNTIME="/path/to/batch/runtime"
```

`LP_ENV` 与 `LP_RUNTIME` 之外，npm 也会在项目子目录写入 node_modules，前端构建会生成 dist。 `runtime/` 含真实运行 DB 和 log，不要作为公开源文件打包。

## 3. 最快启动

```bash
cd LinePilot
make setup      # 首次：创建 venv、pip 安装、npm ci、go mod download
make demo       # 构建前端 + Go 二进制；后台启动并等待健康检查
# 浏览器打开 http://127.0.0.1:8787
make stop       # 停止默认 demo（保留数据库和证据）
```

`make demo` 会：
1. 运行 `scripts/build.sh`（`npm run build` + `go build`）；
2. `scripts/run_demo.sh` 启动二进制，环境变量指向 `$LP_RUNTIME/linepilot.db`、`solver/` 与 benchmark 结果；
3. 若 DB 不存在，服务自动 seed 场景并生成 `PV-0001`；等待 `GET /api/health` 返回；
4. 写 pid 到 `$LP_RUNTIME/linepilot.pid`，日志到 `$LP_RUNTIME/server.log`。

**如果端口被占用**：脚本会启动失败并显示 log tail；不会杀掉不是它启动的进程。可换端口：`LINE_PILOT_ADDR=127.0.0.1:8788 make demo`（然后打开对应 URL）。停止只根据 pid 文件并检查进程命令行含 `linepilot`，不会随便杀进程。

前台运行（便于看日志，Ctrl-C 停止）：

```bash
make demo-foreground
```

读取环境后直接运行二进制（等价方式）：

```bash
export LINE_PILOT_DB="$LP_RUNTIME/linepilot.db"
export LINE_PILOT_SOLVER_PYTHON="$LP_ENV/venv/bin/python"
export LINE_PILOT_SOLVER_SCRIPT="$PWD/solver/solver.py"
export LINE_PILOT_BENCHMARK_FILE="$PWD/fixtures/benchmark/results.json"
"$LP_ENV/bin/linepilot" --addr 127.0.0.1:8787 --db "$LINE_PILOT_DB" \
  --web "$PWD/frontend/dist" --solver-python "$LINE_PILOT_SOLVER_PYTHON" \
  --solver-script "$LINE_PILOT_SOLVER_SCRIPT" --solve-seconds 3
```

服务 flags：`--addr --db --web --solver-python --solver-script --solve-seconds --solve-workers --solve-seed`。等价环境变量：`LINE_PILOT_ADDR, LINE_PILOT_DB, LINE_PILOT_WEB, LINE_PILOT_SOLVER_PYTHON, LINE_PILOT_SOLVER_SCRIPT, LINE_PILOT_SOLVER_TIME_LIMIT, LINE_PILOT_SOLVER_WORKERS, LINE_PILOT_SOLVER_SEED, LINE_PILOT_BENCHMARK_FILE`。

## 4. 复跑测试与基准

```bash
make test         # go test ./... + go vet ./... + Python unittest + npm run build (tsc)
make benchmark    # 读取 12 snapshot，重跑 48 次求解，覆写 fixtures/benchmark/results.*
```

测试覆盖（代表）：
- `mrp_engine_test.go`：手工验收数值、提前期、在途/延期、BOM 环等；
- `validation_test.go`：遗漏任务、设备冲突、前序、提前开工、越窗口、伪造指标、启发式假充最优、锁定实际时长；
- `inventory_concurrency_test.go`：并发抢最后一件库存、BOM 写入失败事务回滚；
- `solver/tests/test_solver.py`：单机算例、CP-SAT vs 手算、不可行/迟到、锁定后继回归；
- 浏览器与真实 API 端到端证据不纳入 `make test`，见 `proof/`（proof 是交付附件而非 repo 源码）。

单独跑：

```bash
cd backend && go test ./... && go vet ./...
cd solver && "$LP_ENV/venv/bin/python" -m unittest discover -s tests -v
cd frontend && npm run typecheck && npm run build
```

## 5. 重置 / 新场景 / 演示后清理

- **新场景**：顶栏场景选择旁 `+`，起名创建。每个场景一份独立 SQLite；旧场景保留可切回。新场景自动 seed + 初始 MRP + 4 方法 + 发布 V01，可能需 1–5 秒。
- **完全重置默认 DB**（仅当路径在本批次内！）：先 `make stop`，确认 `$LP_RUNTIME/linepilot.db` 是你要清的文件，再删除 `linepilot.db`/`-wal`/`-shm`；下一次 `make demo` 会重新 seed。**不要**在不知道路径时用通配符。
- **只清日志**：`$LP_RUNTIME/server.log` 可保留供排障；如需清理，先确认路径。
- **停止全部本批服务**：本批 `proof/env.sh` 导出 `LP_ENV/LP_RUNTIME` 后，`make stop` 只停默认 demo 的 pid；本次验收另有多个隔离测试服务（见 proof/checks 服务日志），应在结束前按启动记录逐个停止，不要杀掉其他端口/进程。

## 6. 故障排查

| 症状 | 可能原因 / 处理 |
|---|---|
| `make setup` 报 Go not found | 将已有的 Go 1.27.5 SDK 加到**当前 shell** PATH，重试；不要修改系统配置 |
| `make demo` 报构建缺失 | 先 `make setup`；若只删了 `frontend/dist` 或二进制，再 `make build` |
| 端口已占用 | 由其他进程占用时不要杀；`LINE_PILOT_ADDR=127.0.0.1:8788 make demo` |
| 页面显示“实验数据尚未生成” | `fixtures/benchmark/results.json` 缺失；用 `make benchmark` 重建后刷新；环境变量 `LINE_PILOT_BENCHMARK_FILE` 要指向文件 |
| 候选显示旧版本/无法发布 | 当前业务 state_version 已变（例如收货/领料）。重新试算四种方法，不要绕过 stale 检查 |
| 发布/开工等 403 | 顶栏切错的演示身份；服务端按角色拒绝，切换后重试 |
| CP-SAT 耗时/超时 | 时间预算是 `--solve-seconds`（默认 3，可设 1–30 后重启）；超时且无解是 `TIMEOUT_NO_SOLUTION`，不是不可行 |
| 数据库 locked | SQLite 单文件单进程；本原型用 immediate 事务最多等 5 秒；不要用多个实例同时写同一 DB |
| 浏览器 console 警告 | 本批验证 Chrome 1440/1280/1024：console 0 error、0 warning（React Router future flags 已设置） |

## 7. 备份与复现

- 一个场景的全部状态 = 该 SQLite 文件（WAL 文件需同时停服后拷贝）。备份时先 `make stop`，再复制 `$LP_RUNTIME/linepilot.db*` 和日志。
- 数据库是 synthetic seed 的确定状态 + 演示操作结果；要回到最初状态，新建场景即可，不要编辑数据库。
- 迁移/存储检查：`sqlite3 file pragma integrity_check` 应为 `ok`；WAL 已开启。初始化 schema 使用 `CREATE TABLE IF NOT EXISTS`（可重入），没有破坏性迁移。
- 浏览器截图与证据脚本在 `proof/`，不计入公开 source 包；本手册的 `make test/benchmark` 不依赖 proof。

## 8. 安全边界

只在回环监听；没有 TLS、登录密码、CSRF/速率限制、租户隔离。不要把端口暴露公网，不要放入真实订单、真实客户、真实人员资料。公开前必须替换所有合成数据引用并作出授权决定（本批未带 LICENSE）。
