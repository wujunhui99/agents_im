# 分层测试架构（Phase 1）

状态：Implemented（Phase 1，L0–L3 可运行，L4–L6 预留接口）
关联：[`scripts/test/`](../../scripts/test/)、[`.drone.yml`](../../.drone.yml)、[`scripts/verify-static.sh`](../../scripts/verify-static.sh)、[`tests/e2e/README.md`](../../tests/e2e/README.md)

## 1. 背景与目标

仓库里的测试此前散落在 `go test`、`web` vitest、`scripts/verify/*.sh`、`tests/e2e/*.mjs` 和各处一次性脚本中：没有统一入口，没有统一的跳过/失败语义，也没有可留存的报告。结果是"本地跑过"和"CI 跑过"之间靠人记命令，回归时容易漏层。

Phase 1 的目标：

- 一个入口 `scripts/test/run.sh` 跑任意层，本地与 CI 使用同一条命令；
- 每层是独立脚本，失败可继续跑完并汇总；
- 每次运行产出 `reports/<timestamp>/summary.md` 和 `summary.json`（含每层日志）；
- SKIP 必须带原因，且绝不计为 PASS；
- L1 契约（MCP tools/list golden、错误码枚举、迁移 schema）在没有数据库/服务时也能跑；
- L3 协议测试支持 `BASE_URL` / `MCP_TOKEN` / `WEB_TOKEN`，缺凭据时明确 SKIP。

非目标（Phase 1 不做）：

- 不引入 Playwright / k6 / 新语言依赖；不把 `/tmp` 下的一次性脚本搬进仓库；
- 不改业务代码（只新增 `_test.go`、脚本、CI/文档）；
- 不自动创建/销毁数据库，不连接生产环境；
- 不做 L4 WebMCP、L4.5 浏览器、L5 agent、L6 性能/安全/混沌的完整实现（只留接口和跳过点）。

## 2. 分层模型

| ID | 层 | 范围 | 工具 | 依赖 | 频率 | 门禁 |
| --- | --- | --- | --- | --- | --- | --- |
| L0 | unit | Go 单测、web 组件/单测 | `go test ./...`、`vitest run` | 无（模块缓存即可） | 每次 PR / push | required |
| L1 | contract | MCP tools/list schema、错误码枚举、迁移 schema、API/proto/schema markers | Go test + golden diff + `verify-contract-markers.sh` | 无服务 | 每次 PR / push | required |
| L2 | integration | PostgreSQL、迁移、REST/MCP 后端集成路径 | `go test -tags=integration` | `DATABASE_URL`（可选 Redis/Kafka） | PR（CI service）/ nightly | 有 DB 时 required；无 DSN 时 SKIP |
| L3 | protocol | REST、MCP、OAuth discovery、WebSocket | Python stdlib + Node 内置 WebSocket | 运行中的服务 + 凭据 | nightly / 手工 / 发布前 | 有环境时 required；无环境时 SKIP |
| L4 | webmcp | WebMCP 工具面（Phase 2） | 待定 | 浏览器 + web 服务 | 待定 | 预留 |
| L4.5 | browser | Playwright / web-quality-audit | Playwright（外部安装） | web 服务 | 待定 | 预留 |
| L5 | agent | agent-browser 端到端 | agent-browser | 全栈 + LLM | 待定 | 预留 |
| L6 | nonfunc | 性能 / 安全 / 混沌 | wsbench、k6 等 | 专项环境 | 手工 | 预留 |

`l0`–`l3` 是默认层；`make test-all` 会跑这四层（失败不中断，最后汇总）。预留层只有显式 `--layer l4`（或 `l4.5`/`l5`/`l6`）时才执行，执行结果是带原因的 SKIP。

## 3. 目录与命令

```text
scripts/test/
├── run.sh                       # 统一入口（层调度 + 报告）
├── lib.sh                       # CHECK/SKIP/exit 77 约定
├── layers/
│   ├── l0_unit.sh
│   ├── l1_contract.sh
│   ├── l2_integration.sh
│   ├── l3_protocol.sh
│   ├── l4_webmcp.sh             # 预留
│   ├── l45_browser.sh           # 预留
│   ├── l5_agent.sh              # 预留
│   └── l6_nonfunc.sh            # 预留
├── contract/
│   ├── error_codes.sh
│   └── fixtures/
│       ├── error-codes.golden.txt
│       └── mcp-tools-list.golden.json
└── protocol/
    ├── common.py                # stdlib HTTP/JSON + CHECK 输出
    ├── rest_smoke.py
    ├── mcp_smoke.py
    ├── oauth_smoke.py
    └── ws_smoke.mjs             # Node 22+ 全局 WebSocket
```

常用命令：

```bash
bash scripts/test/run.sh --layer l0
bash scripts/test/run.sh --layer l1
bash scripts/test/run.sh --layer l0,l1 --ci
bash scripts/test/run.sh --layer l3 --out reports/manual-l3
bash scripts/test/run.sh --list

make test-unit          # = run.sh --layer l0
make test-contract      # = run.sh --layer l1
make test-integration   # = run.sh --layer l2
make test-protocol      # = run.sh --layer l3
make test-all           # = run.sh --layer l0,l1,l2,l3 --ci
```

`run.sh` 参数：

| 参数 | 含义 |
| --- | --- |
| `--layer, --layers LIST` | 逗号分隔的层；支持 `unit`/`contract`/`integration`/`protocol`/`browser`/`agent`/`nonfunc`/`all` 别名 |
| `--ci` | CI 模式：不因单层失败中断，继续跑完并汇总 |
| `--json` | 把 `summary.json` 打到 stdout（进度转 stderr） |
| `--out DIR` | 报告目录（默认 `reports/<UTC timestamp>`） |
| `--list` | 列出层与脚本 |

退出码：`0` 全部 PASS 或 SKIP；`1` 任一被执行的层 FAIL；`2` 参数/层名错误。SKIP 不算失败，但会在报告里逐条列出原因。

本地模式默认"第一个失败层后停止"；CI 模式（`--ci`）继续执行剩余层。这样本地反馈快，CI 报告完整。

## 4. 运行语义与报告

层脚本约定（`scripts/test/lib.sh`）：

- 每个检查打印 `CHECK PASS|FAIL|SKIP <name>`；
- SKIP 额外打印 `SKIP: <reason>`；
- 退出码：`0` 至少一个 PASS 且无 FAIL；`1` 任一 FAIL；`77` 全部 SKIP。

报告结构：

```text
reports/20261205T014635Z/
├── summary.md                  # 人读汇总（层、检查数、耗时、失败、跳过原因）
├── summary.json                # 机器读（schema_version=1）
└── logs/
    ├── l0.log                  # 每层完整 stdout/stderr
    ├── l1.log
    └── ...
```

`summary.json` 关键字段：

```json
{
  "schema_version": 1,
  "run_id": "20261205T014635Z",
  "mode": "ci",
  "git": {"commit": "d0e2ffa3", "branch": "...", "dirty": false},
  "layers": [
    {
      "id": "l1", "name": "L1 contract", "status": "passed",
      "exit_code": 0, "duration_seconds": 7, "required": true,
      "checks": {"pass": 5, "fail": 0, "skip": 0},
      "failures": [], "skips": [], "log": "logs/l1.log"
    }
  ],
  "totals": {"passed": 1, "failed": 0, "skipped": 0},
  "ok": true
}
```

`reports/` 已加入 `.gitignore`，报告不提交；CI 用缓存卷或 artifact 插件留存。

## 5. 各层实现

### L0 unit

- `go test ./... -count=1`：包含全部 Go 单测和 L1 的 golden 测试（golden 测试本身是 Go test，所以 L0 也会跑到）；
- `npm --prefix web run test:run`：vitest；
- `web/node_modules` 缺失时直接 FAIL 并提示 `npm --prefix web ci`，不静默跳过。

### L1 contract

不启动服务、不连数据库：

| 检查 | 内容 |
| --- | --- |
| `mcp-tools-list-golden` | `service/mcp-gateway/internal/gateway/tools_list_golden_test.go` 对 `tools/list` 做整包快照：工具名、description、input/output schema、required、enum、annotations、`_meta` scope、`ttlMs=300000`、`cacheScope=public` |
| `error-code-enum` | `scripts/test/contract/error_codes.sh` 从 `pkg/apperror/error.go` 提取 `Code` 常量，与 `fixtures/error-codes.golden.txt` 做 diff |
| `migration-schema-contract` | `go test ./db`：`db/schema_contract_test.go` 等迁移 schema 断言 |
| `migration-immutability` | `scripts/ci/verify-migration-immutability.sh`：已发布迁移不可改写 |
| `api-proto-schema-markers` | `scripts/verify/verify-contract-markers.sh`：REST 路由、proto 生成物、DB 列、代码符号契约 |

`migration-immutability` 需要一个可用的 base ref（`origin/main` / `origin/develop` / `HEAD~1`）；CI 浅克隆时需保证至少有父提交历史。

更新 golden（必须在同一个 PR 里 review diff）：

```bash
UPDATE_GOLDEN=1 go test ./service/mcp-gateway/internal/gateway -run '^TestToolsListGolden$'
UPDATE_GOLDEN=1 bash scripts/test/contract/error_codes.sh
```

golden 内容均为确定性输出：工具按名称排序、`encoding/json` 稳定键序，不含时间戳/随机 ID。

### L2 integration

需要真实 PostgreSQL；没有 DSN 时 SKIP：

```bash
DATABASE_URL='postgres://agents_im:agents_im_dev_password@localhost:5432/agents_im?sslmode=disable' \
  bash scripts/test/run.sh --layer l2

# 先用迁移脚本建表（需要 psql）
TEST_DB_MIGRATE=1 DATABASE_URL=... bash scripts/test/run.sh --layer l2
```

- 默认包：`./db/... ./tests/... ./service/mcp-gateway/internal/store`；
- `REDIS_ADDR` 存在时追加 `./service/messages/...`；
- `REDIS_ADDR` + `KAFKA_BROKERS` 都存在时追加 `./service/msgtransfer/...`；
- 与 Drone `postgres-integration` 基本对齐，并额外包含 MCP gateway 的 audit/revocation 集成测试；CI 的 postgres service 是临时库。

### L3 protocol

| 环境变量 | 用途 | 缺失时 |
| --- | --- | --- |
| `BASE_URL` | api-gateway origin，如 `http://127.0.0.1:8080` | REST 检查 SKIP |
| `WEB_TOKEN` | QA 用户 JWT（REST 鉴权 + WebSocket） | 鉴权检查和 WS SKIP |
| `MCP_BASE_URL` | mcp-gateway origin，如 `http://127.0.0.1:8090` | MCP/OAuth 检查 SKIP |
| `MCP_TOKEN` | agent OAuth access token | MCP 鉴权检查 SKIP |
| `WS_URL` | `ws://127.0.0.1:8084/ws` | WS 检查 SKIP |
| `ISSUER_URL` | OAuth issuer origin | AS metadata 检查 SKIP |
| `TEST_INSECURE_TLS=1` | 跳过 TLS 校验（仅本地自签） | 默认校验 |
| `WS_TIMEOUT_MS` | WS 等待 ACK 超时（默认 10000） | 默认值 |

检查内容：

- REST：`/healthz`、`/readyz`、`/me` 无 token 401 `UNAUTHENTICATED`、伪造 token 401、`/me`、`/friends`、`/groups` 的 `{code,message,data}` 包封；
- MCP：无 token `tools/list` 必须 401 且 `WWW-Authenticate` 带 `resource_metadata=`；有 token 时校验 `ttlMs`/`cacheScope`、关键工具 schema、`server/discover`，并调用只读工具 `list_conversations`；
- OAuth：`/.well-known/oauth-protected-resource`（RFC 9728）与 `/.well-known/oauth-authorization-server`（RFC 8414）字段；
- WS：query-token 握手 + `heartbeat` 命令，要求 ACK `status=ok`、`type=heartbeat`、`data.user_id` 非空。

跳过/失败边界：

- 缺环境变量 → SKIP，原因写进 `SKIP:` 行；
- 提供了 token 但被拒绝 → FAIL（凭据/部署问题，不能伪装成跳过）；
- MCP token 有效但缺 `mcp:message.read` scope → 只 SKIP `tools-call-list-conversations`，并写明 scope 原因；`tools/list` 等仍按契约校验；
- 所有 L3 检查都 SKIP 时整层 SKIP，不会出现"空跑 PASS"。

凭据获取（只放环境变量，不写仓库）：

- `WEB_TOKEN`：走正常登录流程，取 `POST /auth/login/with-email-code`（先 `POST /auth/login/email-code` 收信）的 `data.token`；临时 QA 账号用可收信的一次性邮箱；
- `MCP_TOKEN`：走 OAuth（agent client_credentials 或授权码），参考 [`oauth-dcr-cimd.md`](./oauth-dcr-cimd.md)；
- WS 使用 `?token=` 查询参数，需要服务端 `GATEWAY_WS_ALLOW_QUERY_TOKEN=1`（仓库 dev/prod 配置已开启）。

### L4 / L4.5 / L5 / L6（预留）

| 层 | 计划内容 | 预留接口 |
| --- | --- | --- |
| L4 webmcp | web 端 WebMCP 工具发现/调用与 MCP 契约对齐 | `WEBMCP_BASE_URL`、`WEB_TOKEN` |
| L4.5 browser | Playwright 冒烟 + `web-quality-audit` skill 的加载/渲染回归 | `BROWSER_BASE_URL`；现有 `tests/e2e/*.mjs` 仍可手工跑 |
| L5 agent | agent-browser 驱动 agent 端到端（MCP 收发 + web/WS 观察） | `AGENT_BROWSER_SCENARIO` |
| L6 nonfunc | wsbench/k6 性能、鉴权负路径、中间件故障混沌 | `PERF_TARGET`、`PERF_PROFILE` |

这些层当前执行只输出 `SKIP: ...；见 test-architecture.md`，不会伪造 PASS。L6 明确禁止默认指向生产。

## 6. 测试数据与隔离

### 账号

- L3 使用一次性 QA 账号：邮箱建议 `qa+<run_id>@example.com`（`<run_id>` 用时间戳/随机串），避免唯一约束冲突；
- 账号创建后**不删除**（当前没有删除账号 API）；靠"每次新账号 + 临时库"隔离，共享环境按 retention 约定定期人工清理；
- 不在日志/报告里打印密码、token、完整邮箱；协议脚本只打印 `scheme://host`。

### 数据库

- L2 只允许指向**一次性测试库**：本地 `docker compose` 的 postgres、CI 的 `postgres:16-alpine` service，或 `agents_im_test_<run_id>`；
- CI 的 service 容器随构建销毁；本地建议独立 DB 名（`POSTGRES_DB=agents_im_test`），跑完 `dropdb`；
- `TEST_DB_MIGRATE=1` 才会执行迁移；默认假设库已迁移，迁移失败是 FAIL；
- 不要把 `DATABASE_URL` 指向 staging/prod；脚本无法识别生产，靠使用约定与 CI secrets 管控。

### Redis / Kafka

- L2 默认不写 Redis；`REDIS_ADDR` 时才跑 messages 集成测试，使用独立 DB index（`REDIS_DB`）或 CI 临时 Redis；
- 禁止对共享 Redis 执行 `FLUSHALL`；测试 harness 不主动清理全局键；
- `KAFKA_BROKERS` 时才跑 msgtransfer；CI 使用 redpanda dev-container，本地用 compose 的 redpanda，不连生产 topic。

### 清理

- 临时库：CI 自动销毁；本地手工 `dropdb`/删除 volume；
- 测试账号：无删除 API，接受保留；需要清理时走管理员在测试库上的明确 SQL（不在本 harness 中自动化，避免误删）；
- 报告/日志：`reports/` 不提交；CI 缓存卷按保留策略轮转。

## 7. Fixture 与 golden 策略

- golden 只存确定性内容：排序后的工具列表、常量枚举；禁止时间戳、随机 ID、环境相关 URL；
- 更新 golden 必须显式 `UPDATE_GOLDEN=1`，CI 永远只读；更新命令与 diff 一起 review；
- fixture 放在 `scripts/test/contract/fixtures/`，命名 `<contract>.golden.<ext>`；
- 迁移 schema 的权威来源仍是 `db/migrations/`；golden/单测只钉住关键列、约束和迁移不可变性；
- 不把真实 secret、token、DSN 写入 fixture；示例 DSN 只用本地开发默认值。

## 8. Flake 策略

- Phase 1 **不做自动重试**：重试会掩盖真实回归；失败必须复盘；
- 每个网络检查都有超时（HTTP 15s、WS 10s，可调），不允许无限等待；
- SKIP 必须带原因且进入 `summary.md` 的 "Skipped checks"；长期 SKIP 视为覆盖缺口，需建 issue；
- 确认 flaky 的检查先降级为显式 SKIP（附 issue 链接）或从默认门禁移除，再修根因；不允许"失败三次当通过"；
- golden 更新、时间相关断言、共享账号冲突是常见 flake 来源，优先用确定性 fixture 和一次性数据；
- 报告保留完整层日志，复现时直接跑 `bash scripts/test/run.sh --layer <id> --out <dir>`。

## 9. CI 矩阵

仓库当前使用 **Drone**（`.drone.yml`），没有 `.github/workflows/`；因此本阶段不新增 GitHub Actions workflow，而是给出与本地一致的命令矩阵。若迁移到 GitHub Actions，把同样的命令放进 `.github/workflows/test.yml` 的 matrix job 即可（见下方备注）。

| Job | 层 | 命令 | 触发 | 依赖/缓存 | Artifact |
| --- | --- | --- | --- | --- | --- |
| backend-verification（现有） | L0 Go | `go test ./...` | PR | `/ci-cache/go/{mod,build}` | 无 |
| frontend-verification（现有） | L0 web | `npm --prefix web run test:run` | PR | `/ci-cache/npm` | 无 |
| contract-layer（已接入 `.drone.yml`） | L1 | `bash scripts/test/run.sh --layer l1 --ci --out /ci-cache/test-reports/l1` | PR | Go cache + apt `ripgrep` | `summary.md/json` + `logs/` |
| postgres-integration（现有） | L2 | 现有 `bash scripts/ci/drone-postgres-integration.sh`；等价 runner：`DATABASE_URL=... bash scripts/test/run.sh --layer l2 --ci` | PR | postgres service | 报告可选 |
| protocol-nightly（建议新增） | L3 | `BASE_URL=... MCP_BASE_URL=... WEB_TOKEN=... MCP_TOKEN=... WS_URL=... bash scripts/test/run.sh --layer l3 --ci` | nightly / 手工 | 部署后的测试环境 + Drone secrets | 报告 + 日志 |

已接入 `.drone.yml` 的 L1 步骤（`depends_on: detect changes`，沿用 host 缓存卷）：

```yaml
  - name: contract-layer
    image: golang:1.25-bookworm
    depends_on:
      - detect changes
    environment:
      GOMODCACHE: /ci-cache/go/mod
      GOCACHE: /ci-cache/go/build
    commands:
      - apt-get update && DEBIAN_FRONTEND=noninteractive apt-get install -y ripgrep
      - bash scripts/ci/drone-run-if-required.sh backend_required "contract layer" bash scripts/test/run.sh --layer l1 --ci --out /ci-cache/test-reports/l1
    volumes:
      - name: ci_cache
        path: /ci-cache
```

Artifact 说明：Drone 没有内建 artifact；报告写到 host 缓存卷（`/opt/agents-im/ci-cache/test-reports/`）即可在构建后取用，或接 `plugins/s3` 上传 `summary.md/json` 与 `logs/`。**报告里不含 token**；CI secrets 只通过环境变量注入。

GitHub Actions 备注（未来迁移时）：用 `strategy.matrix.layer: [l0, l1, l2]`，`actions/cache` 缓存 `~/go/pkg/mod`、`~/.cache/go-build`、`~/.npm`，`actions/upload-artifact` 上传 `reports/**`；L3 用 `schedule` + repository secrets，禁止在 `pull_request` 上暴露 token。

## 10. 当前覆盖与缺口

已覆盖：

- L0：全部 Go 单测 + 全部 web vitest 测试文件，一条命令；
- L1：全量 MCP 工具的 tools/list 完整 golden、11 个错误码、迁移 schema 单测、迁移不可变性、API/proto/schema markers；
- L2：脚手架完成（DB + 迁移 + 可选 Redis/Kafka 包），与 Drone postgres-integration 对齐；
- L3：REST 探针/鉴权包封、MCP 未鉴权 401/tools/list 契约/只读 tools/call、OAuth 两个 discovery 文档、WS heartbeat；
- 报告、SKIP 语义、Makefile、文档、静态门禁接入。

缺口（后续阶段）：

- L1 还没有 REST/OpenAPI 响应体 golden；proto 定义在 `agents_im_protocol` 仓库，当前只靠 contract markers 钉住生成物；
- L2 不自动创建/迁移/销毁数据库（需要人工或 CI service），没有 schema 与真实库的 drift diff；
- L3 没有 WS 二进制/protobuf 帧、MCP OAuth 完整换 token 流程、SSE 流式响应、限流负路径；
- L3 的写入类协议（发消息/建群）未纳入默认 smoke：需要幂等键和清理策略，留给 L4/L5；
- L4 webmcp、L4.5 浏览器（Playwright 仍不是仓库依赖）、L5 agent-browser、L6 性能/安全/混沌均为预留；
- 没有覆盖率阈值；`tests/e2e/*.mjs` 仍是手工 harness，未接入 runner；
- `verify-static.sh` 只做 shell 语法检查，不替代 L0/L1 的语义检查。

## 11. 验收命令

```bash
bash scripts/test/run.sh --layer l0
bash scripts/test/run.sh --layer l1
go test ./... -count=1
npm --prefix web run test:run
bash scripts/verify-static.sh
kubectl kustomize deploy/k8s >/dev/null
```

L2/L3 在无 DSN/无服务时按设计 SKIP，并在 `summary.md` 写明原因；接入环境后同一命令即为真实门禁。
