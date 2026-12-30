# v2 数据模型（PostgreSQL 17）

迁移工具：goose（`/server/migrations`，SQL 迁移 + 少量 Go 迁移），版本表 `goose_db_version`；表结构只由迁移定义。查询用 GORM（`internal/store` 的模型对应这些表，不用 AutoMigrate），少数 UNION / CTE / `RETURNING` 语句手写 SQL。

## 0. 约定

- **v1 已退役（2026-11-15），表结构只为 v2 服务**：可以改列、删列。v1 遗留的清理已经做完：`00110_casbin_rule`（`at_users.role` → `casbin_rule`，§2.1）和 `00120_drop_v1`（§3.1）。下文 §2 里标“v1:”的注释只说明列的来历，其中 v1 独有的列已删除。迁移期（v1、v2 共用这个库）的“只加不改”规则和 v1 防护补丁见 `architecture.md` §14（历史）。
- 表名前缀保持 `at_`。
- 新表主键：`TEXT`，值为带类型前缀的 ULID（`th_…`、`em_…`、`s_…`），便于日志里一眼认出、按时间有序。v1 的表保持原来的 id 规则（`uuid4().hex`、对话取前 12 位、`t<n>`、`q<n>`）。
- 时间一律 `TIMESTAMPTZ NOT NULL DEFAULT now()`。
- 事件类大表按月分区（§2.9）。
- 所有引用用户数据的表都有 `user_id`（或能通过 `project_id` 追到），删除用户时级联删除。

## 1. 总览

```
at_users ─┬─ at_sessions
          ├─ at_nodes ─────────── at_node_commands, at_node_logs
          ├─ at_git_connections
          ├─ at_remote_servers（远程服务器，用户设置里配置，§2.14）
          ├─ at_ssh_audit（SSH 网关审计，§2.14）
          ├─ at_roles（岗位模板；替代 at_teams）
          └─ at_projects ─┬─ at_conversations（kind: coordinator | thread）   ─┬─ at_messages
                          │                                                        ├─ at_tasks（小任务，只读历史）
                          │                                                        ├─ at_questions（提问 + 审批）
                          │                                                        └─ at_mail
                          ├─ at_threads ─┬─ at_main_tasks
                          │              ├─ at_agent_runs（子代理 run，§2.16） ── at_agent_sessions.run_id
                          │              ├─ at_merge_queue ── at_ci_runs（merge_branch 审计；旧条目只读历史）
                          │              ├─ at_meetings / at_panels（#93 会议，只读历史）
                          │              └─ at_thread_nodes（用过哪些节点，清理用）
                          ├─ at_employees ── at_agent_sessions ── at_tool_calls, at_usage
                          ├─ at_employee_status / at_status_events（办公室）
                          ├─ at_events（项目事件流）
                          ├─ at_deliverables
                          ├─ at_memory_files（MEMORY.md + 主题记忆文件）
                          ├─ at_permission_rules
                          └─ at_office_layouts（项目覆盖布局，可选）
                          ├─ at_project_servers ── at_project_server_grants（项目选用的服务器、按岗位授权，§2.14）
                          ├─ at_ssh_certs（会话证书，§2.14）
                          ├─ at_rate_limit_waits（碰到使用限额的员工，§2.10）
                          └─ at_schedules（定时任务，§2.10）
at_settings（全局键值）  at_audit_log  casbin_rule（用户 → 角色）  goose_db_version
```

## 2. 表结构

### 2.1 账号与设置（v1 表，原地扩展）

```sql
-- v1: id, email, password_hash, role, active, max_nodes, created_at（role 已由 00110 删掉，见下方 casbin_rule）
ALTER TABLE at_users
  ADD COLUMN IF NOT EXISTS platform_version SMALLINT NOT NULL DEFAULT 1,   -- 迁移期 v1/v2 分流；00120 已删除
  ADD COLUMN IF NOT EXISTS max_running_threads INT,                         -- NULL = 用 at_settings.platform.max_running_threads
  ADD COLUMN IF NOT EXISTS event_seq BIGINT NOT NULL DEFAULT 0,             -- 用户事件流序号（/api/events 的 Last-Event-ID）
  ADD COLUMN IF NOT EXISTS display_name TEXT NOT NULL DEFAULT '',
  ADD COLUMN IF NOT EXISTS password_changed_at TIMESTAMPTZ,
  ADD COLUMN IF NOT EXISTS last_login_at TIMESTAMPTZ;
-- 00430：调度阈值（shared-members.md §4.3）。节点 5 小时窗口 / 任一周窗口用量达到它就不再主动派新会话
-- （还有别的节点没到时）；NULL = 默认 85 / 95
ALTER TABLE at_users
  ADD COLUMN IF NOT EXISTS quota_five_hour_pct SMALLINT CHECK (quota_five_hour_pct BETWEEN 1 AND 100),
  ADD COLUMN IF NOT EXISTS quota_weekly_pct SMALLINT CHECK (quota_weekly_pct BETWEEN 1 AND 100);
-- 00640：内置工作流程模板补建进流程库的时间（workflows.md 内置模板）；NULL = 还没补建
ALTER TABLE at_users ADD COLUMN IF NOT EXISTS workflows_seeded_at TIMESTAMPTZ;
-- 00980（#157）：岗位自动压缩阈值的用户默认（token，100000–10000000）；岗位自己的 compact_at_tokens 为 NULL 时用它，NULL = 运行时默认
ALTER TABLE at_users ADD COLUMN IF NOT EXISTS compact_at_tokens INT;

-- v1: token_hash PK, user_id, expires_at
ALTER TABLE at_sessions
  ADD COLUMN IF NOT EXISTS created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
  ADD COLUMN IF NOT EXISTS last_seen_at TIMESTAMPTZ,
  ADD COLUMN IF NOT EXISTS user_agent TEXT NOT NULL DEFAULT '',
  ADD COLUMN IF NOT EXISTS csrf_secret TEXT NOT NULL DEFAULT '';         -- 空 = 首次请求时生成
CREATE INDEX IF NOT EXISTS at_sessions_expires ON at_sessions (expires_at);   -- 每日清理用

-- 00110：用户的角色（admin | user）只存在 Casbin 自己的表里，每个用户一行 g 规则：
-- (ptype 'g', v0 = 用户 id, v1 = 'admin' | 'user')。迁移时把 at_users.role 一次性搬进来
-- （不是 admin 的一律 user）后删掉该列；没有触发器、没有第二份数据、没有同步代码。
-- 只经 Casbin enforcer 读写（server/README.md “Roles live in casbin_rule”）：注册、管理员改角色、
-- 删用户（先删规则再删账号）、atctl admin set-role。路由策略（p 行）和角色继承仍嵌在
-- authz/policy.csv 里，不进库。没有外键：规则由删除用户的接口一并清掉。
CREATE TABLE casbin_rule (
  id    BIGSERIAL PRIMARY KEY,
  ptype VARCHAR(100) NOT NULL DEFAULT '',
  v0    VARCHAR(100) NOT NULL DEFAULT '', v1 VARCHAR(100) NOT NULL DEFAULT '', v2 VARCHAR(100) NOT NULL DEFAULT '',
  v3    VARCHAR(100) NOT NULL DEFAULT '', v4 VARCHAR(100) NOT NULL DEFAULT '', v5 VARCHAR(100) NOT NULL DEFAULT ''
);
CREATE UNIQUE INDEX idx_casbin_rule ON casbin_rule (ptype, v0, v1, v2, v3, v4, v5);

-- v1: key PK, value JSONB。键：platform、github_app。platform 增加字段 max_running_threads（默认 0 = 不限）；以前的 max_role_count 随编制删除（#127），旧值留在 JSON 里不再读写。v2 新增键：
--   office_default   {"layout": "default"}           默认布局文件名
--   delivery_default {"gates": {...}, "ci": {...}}  新项目的交付流程默认值
--   node_release     {"version": "2.0.3", "sha256": "…", "signature": "…"}   -- 签名用发布私钥离线生成，控制台不持有私钥

CREATE TABLE at_audit_log (
  id          BIGSERIAL PRIMARY KEY,
  user_id     TEXT REFERENCES at_users(id) ON DELETE SET NULL,
  actor       TEXT NOT NULL,                  -- user:<id> | system | node:<id> | employee:<id>
  action      TEXT NOT NULL,                  -- login, role_change, node_token_rotate, approval_answer, thread_accept, skip_permissions_on, …
  target_type TEXT NOT NULL DEFAULT '',
  target_id   TEXT NOT NULL DEFAULT '',
  detail      JSONB NOT NULL DEFAULT '{}',
  ip          INET,
  created_at  TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX at_audit_log_user ON at_audit_log (user_id, created_at DESC);
```

### 2.2 节点

```sql
-- v1: id, user_id, name, token_hash UNIQUE, created_at, UNIQUE(user_id, name)
ALTER TABLE at_nodes
  ADD COLUMN IF NOT EXISTS max_active_sessions INT,              -- NULL = 用守护进程上报值（不报 = 不限）
  ADD COLUMN IF NOT EXISTS park_after_s INT,
  ADD COLUMN IF NOT EXISTS isolated BOOLEAN NOT NULL DEFAULT FALSE,           -- 用户声明：整台机器只给员工用
  ADD COLUMN IF NOT EXISTS isolation TEXT NOT NULL DEFAULT 'none',          -- 守护进程探测：agent_user | sandbox | none（architecture.md §10.3）
  ADD COLUMN IF NOT EXISTS labels JSONB NOT NULL DEFAULT '[]',
  ADD COLUMN IF NOT EXISTS last_hello JSONB NOT NULL DEFAULT '{}', -- 最近一次 hello（版本、能力、runtimes）
  ADD COLUMN IF NOT EXISTS last_seen_at TIMESTAMPTZ,
  ADD COLUMN IF NOT EXISTS epoch TEXT NOT NULL DEFAULT '',         -- 守护进程发件箱纪元
  ADD COLUMN IF NOT EXISTS ack_seq BIGINT NOT NULL DEFAULT 0,      -- 已持久处理的守护进程消息 seq
  ADD COLUMN IF NOT EXISTS cmd_seq BIGINT NOT NULL DEFAULT 0,      -- 已分配的控制台命令 seq
  ADD COLUMN IF NOT EXISTS public_key TEXT;                        -- P7：Ed25519 认证

CREATE TABLE at_node_commands (
  node_id     TEXT NOT NULL REFERENCES at_nodes(id) ON DELETE CASCADE,
  seq         BIGINT NOT NULL,
  type        TEXT NOT NULL,                  -- session.open, git.prepare, approval.resolve, …
  idem_key    TEXT NOT NULL,                  -- 业务幂等键
  body        JSONB NOT NULL,
  status      TEXT NOT NULL DEFAULT 'pending',-- pending | sent | acked | done | failed | expired | superseded
  result      JSONB,
  session_id  TEXT,                           -- 会话类命令：用于 open_gen 前进 / 会话关闭时批量标 superseded
  open_gen    INT,
  expires_at  TIMESTAMPTZ NOT NULL,           -- 过期不重发（protocol.md §2.1）
  created_at  TIMESTAMPTZ NOT NULL DEFAULT now(),
  acked_at    TIMESTAMPTZ,
  PRIMARY KEY (node_id, seq),
  UNIQUE (node_id, idem_key)
);
CREATE INDEX at_node_commands_pending ON at_node_commands (node_id, seq) WHERE status IN ('pending', 'sent');

CREATE TABLE at_node_logs (
  id BIGSERIAL PRIMARY KEY,
  node_id TEXT NOT NULL REFERENCES at_nodes(id) ON DELETE CASCADE,
  level TEXT NOT NULL, msg TEXT NOT NULL, fields JSONB NOT NULL DEFAULT '{}',
  created_at TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX at_node_logs_node ON at_node_logs (node_id, created_at DESC);   -- 保留 7 天

-- 00360：各节点每种运行时 CLI 的最新安装 / 登录状态（protocol.md §9.2 node.runtimes），不含凭证
CREATE TABLE at_node_runtimes (
  node_id         TEXT NOT NULL REFERENCES at_nodes(id) ON DELETE CASCADE,
  runtime         TEXT NOT NULL,                  -- 运行时 id：claude、codex、以后新增的
  installed       BOOLEAN NOT NULL DEFAULT false,
  version         TEXT NOT NULL DEFAULT '',
  path            TEXT NOT NULL DEFAULT '',       -- 守护进程找到的可执行文件
  auth            TEXT NOT NULL DEFAULT 'unknown',-- subscription | chatgpt | api_key | none | unknown
  auth_expires_at TIMESTAMPTZ,                    -- 守护进程能判断时才有
  expired         BOOLEAN NOT NULL DEFAULT false,
  error           TEXT NOT NULL DEFAULT '',
  checked_at      TIMESTAMPTZ NOT NULL,           -- 守护进程检测时间
  updated_at      TIMESTAMPTZ NOT NULL DEFAULT now(), -- 内容最近一次变化（只更新 checked_at 不算）
  PRIMARY KEY (node_id, runtime)
);
```

收到 `node.runtimes` 就整体替换该节点的行（报告里没有的运行时删掉）；不带 `runtime_status` 的守护进程发来的 `node.runtimes` 直接忽略。调度对**在线且 hello.features 含 `runtime_status`** 的节点只看这张表：运行时 `installed`、`auth` 不是 `none`/`unknown`、没有 `expired`、`auth_expires_at` 未过，才算可用（`store.NodeRuntime.Ready`）；本次连接的首次上报还没到时也算不可用（不管这张表里有没有上次连接留下的行，`nodegw.Gateway.RuntimesReported`），原因是“正在检测节点上 X 的安装和登录状态”，首次上报（`reason: hello`）一到就重新放行。其他节点照旧（`node.usage` 的 auth，没有上报就当可用）。暂存的会话见 §2.7 `at_session_holds`。

### 2.3 GitHub

```sql
-- v1 at_git_connections: id, user_id, name, provider, login, token_secret (Fernet), created_at, kind token|app, installation_id
ALTER TABLE at_git_connections
  ADD COLUMN IF NOT EXISTS permissions JSONB NOT NULL DEFAULT '{}',   -- 安装上实际授予的权限（检测 checks:read 是否已批准）
  ADD COLUMN IF NOT EXISTS checked_at TIMESTAMPTZ;
-- at_settings['github_app'] 增加字段：webhook_secret（sealed）、permissions（manifest 中申请的）
```

### 2.4 岗位模板（替代 `at_teams` YAML）

```sql
CREATE TABLE at_roles (
  id               TEXT PRIMARY KEY,                    -- ro_…
  user_id          TEXT NOT NULL REFERENCES at_users(id) ON DELETE CASCADE,
  project_id       TEXT REFERENCES at_projects(id) ON DELETE CASCADE,  -- NULL = 用户级模板；非 NULL = 项目覆盖（后续）
  tier             TEXT NOT NULL,                       -- coordinator | lead | member
  role             TEXT NOT NULL,                       -- 岗位键：coordinator、lead、dev、qa、review、decision…
  title            TEXT NOT NULL DEFAULT '',            -- 显示名：开发、测试…
  agents           JSONB NOT NULL DEFAULT '[]',         -- 00610：agent 方案列表 [{id, runtime, model, node_ids, enabled}]（#70），见下
  runtime          TEXT NOT NULL DEFAULT 'claude',      -- claude | codex | antigravity（coordinator 只能 claude；lead 可以是 claude 或 antigravity）；00610 起由 agents 派生
  count            INT  NOT NULL DEFAULT 1,             -- #127 起不再读写（编制已删除，列保留）
  node_ids         TEXT[] NOT NULL DEFAULT '{}',        -- 候选节点（存 id，不存名字，节点改名不失效）
  description      TEXT NOT NULL DEFAULT '',
  instructions     TEXT NOT NULL DEFAULT '',
  model            TEXT NOT NULL DEFAULT '',            -- 手填的模型 ID（所有岗位，含统筹和组长），空 = 跟随项目指定，再落到内置默认 claude-opus-5-6，见 §2.12
  effort           TEXT NOT NULL DEFAULT '',
  permission_mode  TEXT NOT NULL DEFAULT 'bypass',      -- bypass | ask（00096 取代 skip_permissions；00097 去掉 auto，auto → bypass，
                                                        -- at_employees.spec 的副本同样改写）；任何层级都按配置（#125）
  can_delegate     BOOLEAN NOT NULL DEFAULT FALSE,
  read_only        BOOLEAN NOT NULL DEFAULT FALSE,      -- 只读会话（disallowed Edit/Write/NotebookEdit + 沙箱无可写路径 + init 核对，#153 起无 Bash 白名单；
                                                        -- Codex = sandbox read-only）。只读只看这一列（00850 把 gate review/decision 的岗位改成 true；
                                                        -- 00870 把组长改成 true，原来组长隐含只读）
  platform_only    BOOLEAN NOT NULL DEFAULT FALSE,      -- 00870（#125）：只用平台工具（没有内置文件和命令工具，不拿仓库凭证）；原来统筹隐含这样，
                                                        -- 00870 把统筹改成 true。两列任何层级都可以改
  allowed_tools    TEXT[] NOT NULL DEFAULT '{}',
  disallowed_tools TEXT[] NOT NULL DEFAULT '{}',
  builtin_tools JSONB NOT NULL DEFAULT '{"mode":"all","tools":[]}',  -- 00700（#96）：写代码会话的内置工具 all/allow/deny
  sandbox          TEXT NOT NULL DEFAULT '',            -- codex: read-only | workspace-write | danger-full-access
  max_turns        INT,
  gate             TEXT NOT NULL DEFAULT '',            -- 历史：审查关已在 #119 删除，代码不再读写（列保留）
  task_kinds       TEXT[] NOT NULL DEFAULT '{}',        -- 偏好领取的任务类别（dev、test、fix…），空 = 按岗位名匹配
  look             JSONB NOT NULL DEFAULT '{}',         -- {"color":"#4C7BD0","outfit":"tee","accessory":"none","hair":null}；outfit/accessory 为字符串
  skills           TEXT[] NOT NULL DEFAULT '{}',        -- 技能名（内置 design/docs 或 at_skills.name），统筹必须为空（00060）
  plugins          TEXT[] NOT NULL DEFAULT '{}',        -- 插件：name（最新版本）或 name@N（钉住版本），最多 8 个，统筹必须为空（00080）
  -- 00280（shared-members.md §5.1）：会话管理。#157 起 context_limit / compact_between_pct / compact_in_task_pct /
  -- clear_after_tasks 不再读写（列保留，删列需另行同意），由 00980 的 compact_at_tokens 取代
  context_limit        INT,                             -- 退役
  compact_between_pct  INT,                             -- 退役
  compact_in_task_pct  INT,                             -- 退役
  clear_after_tasks    INT,                             -- 退役
  compact_focus        TEXT NOT NULL DEFAULT '',        -- 压缩时要保留什么，拼进压缩指令（新建的写代码成员默认给一段重点）
  compact_at_tokens    INT,                             -- 00980（#157）：自动压缩阈值（token，保存时校验 100000–10000000）；
                                                        -- NULL = at_users.compact_at_tokens，再 NULL = 运行时默认。统筹、组长的员工
                                                        -- spec 快照在保存岗位时同步它和 compact_focus
  sort             INT NOT NULL DEFAULT 0,
  created_at       TIMESTAMPTZ NOT NULL DEFAULT now(),
  updated_at       TIMESTAMPTZ NOT NULL DEFAULT now(),
  CHECK (tier IN ('coordinator','lead','member')),
  CHECK (runtime IN ('claude','codex','antigravity')),   -- 00370 加 antigravity（约束名 at_roles_runtime_check）
  -- 00890 删掉了 CHECK (NOT (tier = 'coordinator' AND runtime <> 'claude'))：统筹也可用任意 runtime
  CHECK (permission_mode IN ('bypass','ask'))
);
CREATE UNIQUE INDEX at_roles_key ON at_roles (user_id, COALESCE(project_id, ''), role);
CREATE UNIQUE INDEX at_roles_one_coord ON at_roles (user_id, COALESCE(project_id, '')) WHERE tier = 'coordinator';
CREATE UNIQUE INDEX at_roles_one_lead  ON at_roles (user_id, COALESCE(project_id, '')) WHERE tier = 'lead';
```

`look` 的取值与办公室布局的 `looks` 对应（`office-layout.md` §4.7）：`outfit` 和 `accessory` 是**字符串**，合法值 = 当前全局布局 `looks.outfits` / `looks.accessories` 的键，由 Go 在保存时校验（库里不加 CHECK，OpenAPI 里也是 `string`，这样布局 JSON 新增一种服装，Team 页和接口不用改代码就能用）。Schema 要求布局至少包含内置的 `tee|hoodie|suit|coat` 和 `none|glasses|headset|cap`。`hair` 为空时按实例编号从布局的发色表里取。

### 2.5 项目、对话、讨论串

```sql
-- v1 at_projects: id, user_id, name, description, context（= 项目指令，§6.7）, repo, branch, git_connection_id, created_at, updated_at, pinned, archived
-- 00070 起 repo / branch / git_connection_id 不再读写（留作回滚）：仓库在 at_project_repos，基准分支写在 context 里
ALTER TABLE at_projects
  ADD COLUMN IF NOT EXISTS work_mode TEXT NOT NULL DEFAULT 'worktree',      -- worktree | clone
  ADD COLUMN IF NOT EXISTS auto_approve BOOLEAN NOT NULL DEFAULT FALSE,     -- 新讨论串默认“全部放行”
  ADD COLUMN IF NOT EXISTS require_acceptance BOOLEAN NOT NULL DEFAULT TRUE,  -- 00250 起删除
  ADD COLUMN IF NOT EXISTS thread_seq INT NOT NULL DEFAULT 0,
  ADD COLUMN IF NOT EXISTS event_seq BIGINT NOT NULL DEFAULT 0,             -- 项目事件序号：at_events 与 at_status_events 共用（architecture.md §11.1）
  ADD COLUMN IF NOT EXISTS delivery JSONB NOT NULL DEFAULT '{}',
    -- {"gates":{"review":true,"decision":false,"merge_queue":true},
    --  "ci":{"mode":"checks","required":[],"appear_timeout_s":300,"timeout_s":3600,"on_missing":"pass"},
    --     -- gates、ci 01040 起都不读，改别的设置时原样保留，留给 2.2.4 回滚用；对 CI 的要求在流程图里设（at_workflows.ci），由组长自己做
    --  "merge_method":"squash","approval_timeout_s":null,
    --  "notify_on_ask":true,            -- “成员提问时通知我”：false 时提问 / 审批只记为 suppressed，不推送
    --  "lead_review_timeout_s":120}     -- 组长判断时限
    -- merge_policy（00250，项目默认的交付方式）：01030 起不读不写，列留着给 2.2.3 回滚用；交付方式在流程图里设（at_workflows.delivery）
  ADD COLUMN IF NOT EXISTS office_layout TEXT NOT NULL DEFAULT '';          -- '' = 全局默认；否则布局 id

ALTER TABLE at_projects                                                     -- 00090
  ADD COLUMN IF NOT EXISTS icon TEXT NOT NULL DEFAULT '',                   -- '' = 首字母配稳定底色；表情；或 color:#RRGGBB
  ADD COLUMN IF NOT EXISTS coordinator_model TEXT NOT NULL DEFAULT '',      -- 00940 起不再读写（迁到 coordinator_pick），列保留待批准后删
  ADD COLUMN IF NOT EXISTS thread_model TEXT NOT NULL DEFAULT '',           -- 同上（迁到 lead_pick）
  ADD COLUMN IF NOT EXISTS thread_codex_model TEXT NOT NULL DEFAULT '',     -- 00230；同上（迁到 lead_pick）
  ADD COLUMN IF NOT EXISTS thread_effort TEXT NOT NULL DEFAULT '',          -- 同上（迁到 lead_pick.effort）
  ADD COLUMN IF NOT EXISTS auto_resume BOOLEAN NOT NULL DEFAULT FALSE;      -- 使用限额重置后自动继续讨论串（§2.10）

ALTER TABLE at_projects                                                     -- 00940（#151）
  ADD COLUMN coordinator_pick JSONB NOT NULL DEFAULT '{}',                  -- {agent, model, effort}：统筹用的岗位方案（统筹员工的 pin_agent 跟它一致）
  ADD COLUMN lead_pick JSONB NOT NULL DEFAULT '{}';                         -- {agent ('' = 自动), model, effort}：新讨论串组长起步的方案

ALTER TABLE at_projects                                                     -- 00620（取代 00560 的 workflows）
  ADD COLUMN IF NOT EXISTS workflows_enabled TEXT[] NOT NULL DEFAULT '{}',  -- 默认禁用、本项目手动启用的流程 id
  ADD COLUMN IF NOT EXISTS workflows_disabled TEXT[] NOT NULL DEFAULT '{}'; -- 默认启用、本项目手动关掉的流程 id（workflows.md）

ALTER TABLE at_projects                                                     -- 00670（#88）
  ADD COLUMN IF NOT EXISTS sort_order BIGINT NOT NULL DEFAULT 0;            -- 用户手动排的顺序，升序；新建 = 该用户最小值 - 1；只有 PUT /api/projects/order 改

CREATE TABLE at_project_repos (     -- 项目绑定的仓库（00070），position 即界面上的顺序
  project_id        TEXT NOT NULL REFERENCES at_projects(id) ON DELETE CASCADE,
  repo              TEXT NOT NULL,                 -- owner/name（GitHub 返回的 full_name）
  git_connection_id TEXT REFERENCES at_git_connections(id) ON DELETE SET NULL,  -- 连接被删的仓库不再使用
  position          INT  NOT NULL DEFAULT 0,
  base_branch       TEXT NOT NULL DEFAULT '',      -- 00480：起点分支，讨论串从这里开始、PR 合回这里
  created_at        TIMESTAMPTZ NOT NULL DEFAULT now(),
  PRIMARY KEY (project_id, repo)
);
-- 迁移：每个项目原来的 repo/git_connection_id 成为第一行；branch 不是 main/master 时在 context 末尾追加
-- “仓库 <repo> 的基准分支：<branch>”，信息不丢。
-- base_branch（00480）：添加仓库时取上游默认分支（或用户选的分支）并检查存在，空仓库/分支不存在直接报错；
-- 项目设置里可改。00480 从独立仓库的 default_branch 和 context 里的“基准分支”行回填，其余 GitHub 仓库
-- 由控制面启动时（WarmAll）向 GitHub 取默认分支写入。不再有“取不到就用 main”的兜底。

-- v1 at_conversations: id, user_id, title, created_at, history JSONB, plan JSONB, project_id
ALTER TABLE at_conversations   -- kind 在 00002（P1）加，v1 防护补丁按它过滤；其余在 00010
  ADD COLUMN IF NOT EXISTS kind TEXT NOT NULL DEFAULT 'chat',               -- coordinator | thread（00120 删了 chat 行和默认值，加了 CHECK）
  ADD COLUMN IF NOT EXISTS updated_at TIMESTAMPTZ NOT NULL DEFAULT now();
CREATE UNIQUE INDEX IF NOT EXISTS at_conversations_one_coord
  ON at_conversations (project_id) WHERE kind = 'coordinator';

CREATE TABLE at_threads (
  id             TEXT PRIMARY KEY REFERENCES at_conversations(id) ON DELETE CASCADE,  -- = 它的对话 id（12 hex，沿用 v1 规则）
  project_id     TEXT NOT NULL REFERENCES at_projects(id) ON DELETE CASCADE,
  user_id        TEXT NOT NULL REFERENCES at_users(id) ON DELETE CASCADE,
  no             INT  NOT NULL,
  title          TEXT NOT NULL,
  brief          TEXT NOT NULL DEFAULT '',
  status         TEXT NOT NULL DEFAULT 'queued',  -- queued | running | waiting | review | done | failed | paused | archived
  pause_reason   TEXT NOT NULL DEFAULT '',        -- '' | user | rolled_back_to_v1 | …
  branch         TEXT NOT NULL DEFAULT '',        -- thread/<no>-<slug>
  base_branch    TEXT NOT NULL DEFAULT '',        -- 00070 起不再写：基准分支按仓库记在 at_thread_repos
  pr_number      INT,
  pr_url         TEXT,
  pr_state       TEXT NOT NULL DEFAULT '',        -- '' | open | accepting | merged | closed：全部 PR 的汇总状态；pr_number/pr_url = 第一个 PR
  merge_error    TEXT,                            -- 00200：验收后没能合并的原因（展示给用户）；accept / reject / 合并成功时清空
  summary        TEXT NOT NULL DEFAULT '',
  auto_approve   BOOLEAN NOT NULL DEFAULT FALSE,
  opened_by      TEXT NOT NULL DEFAULT 'coordinator', -- coordinator | user
  source_message_id BIGINT REFERENCES at_messages(id) ON DELETE SET NULL, -- 00220：统筹 open_thread 时对应的用户原话（open_thread 的 message_id，必须是用户本人在该项目对话里的消息；不写则取统筹上一条回复之后送达的用户本人消息里最新的一条，定时任务等平台写入的消息不算（#105 起是系统事件 role=system/kind=event；00730 回填前的旧行是带 meta.system_post / schedule_id 的 role=user）；取不到为 NULL）；手动开、转发开的为 NULL
  forwarded_brief BOOLEAN NOT NULL DEFAULT FALSE, -- 00220：brief 是转发的用户原话（forward 新开的讨论串，按 brief 前缀回填历史数据）；这类讨论串 dispatch 为 null
  roles_snapshot JSONB NOT NULL DEFAULT '[]',     -- 开串时的岗位模板快照（之后模板改动不影响进行中的串）
  waiting_count  INT NOT NULL DEFAULT 0,          -- 冗余：等你处理数（触发器/应用维护），列表排序用
  created_at     TIMESTAMPTZ NOT NULL DEFAULT now(),
  updated_at     TIMESTAMPTZ NOT NULL DEFAULT now(),
  started_at     TIMESTAMPTZ,
  finished_at    TIMESTAMPTZ,
  archived_from  TEXT NOT NULL DEFAULT '',        -- 00095：归档前的状态（取消归档时 done/failed 回原状态，其余回 paused）
  stalled_note_at TIMESTAMPTZ,                    -- 00130：上次给组长发停滞检查的时间（守护进程重启后“无人工作”，以及 #114 组长回合结束时“没有任何东西在推进 / 收尾提醒”共用）；同一次停滞只发一次（之后有用户消息/回答、任务/计划/合并/CI/PR 变化或恢复运行才再发；重启那条另有 10 分钟内不重发）
  parallel_note_key TEXT,                         -- 00750（#114 P1）：上次“并行度提醒”针对的状态（在动的任务 id + 没完成的主任务 id）；状态没变不重发，组长回合结束或任务 done 时检查，讨论串停滞时不发
  only_roles     JSONB,                           -- 00270：open_thread(roles) 限定的成员岗位（组长只能往这些岗位派活；平台建的审查 / 修复任务不受限）；NULL = 全部
  done_pending_at TIMESTAMPTZ,                    -- 00311（#103 改义）：本回合的显式结束请求（组长 finish 或用户 accept 的合并在组长回合中完成）；组长 turn_ended 时条件仍满足就 done，不论结果都清掉，不跨回合
  finish_nudged_at TIMESTAMPTZ,                   -- 00311（#103 改义）：结束条件满足、已给组长发“（平台）[Thread #n · 可以收尾]”提醒的时间；条件不再满足时清掉，下次满足再提醒；视图字段 finish_ready_at
  finish_escalated_at TIMESTAMPTZ,                -- 00710：提醒后组长空闲超过 delivery.FinishEscalate（30 分钟）仍没收尾，已通知统筹的时间；和 finish_nudged_at 一起清
  stall_nudged_at TIMESTAMPTZ,                    -- 00960：组长停住（计划没完成、没有会叫醒它的东西）超过 delivery.StallGrace，已提醒组长继续的时间
  stalled_at TIMESTAMPTZ,                         -- 00960：提醒后又过一个宽限期仍停住，已通知统筹的时间（页面 等你处理）；和 stall_nudged_at 一起清
  UNIQUE (project_id, no)
);
CREATE INDEX at_threads_project ON at_threads (project_id, status, updated_at DESC);

CREATE TABLE at_thread_repos (       -- 讨论串在每个仓库的状态（00070）；行在设基准分支、建讨论串分支时出现
  thread_id      TEXT NOT NULL REFERENCES at_threads(id) ON DELETE CASCADE,
  repo           TEXT NOT NULL,
  base_branch    TEXT NOT NULL DEFAULT '',        -- 组长/统筹给的基准分支，或建讨论串分支时用的默认分支；分支建好后固定
  branch_created BOOLEAN NOT NULL DEFAULT FALSE,  -- 讨论串分支已在该仓库创建（第一次有条目合并进来时懒创建）
  pr_number      INT,
  pr_url         TEXT,
  pr_state       TEXT NOT NULL DEFAULT '',        -- '' | open | accepting | merged | closed
  pr_opened_at   TIMESTAMPTZ,                     -- 00190：开 PR 的时间
  pr_head_sha    TEXT,                            -- 01030：平台最近看到的 PR head 提交；#188 起停用，留给 2.2.4 回滚
  pr_head_seen_at TIMESTAMPTZ,                    -- 01030：第一次看到这个 head 的时间；同上，停用
  created_at     TIMESTAMPTZ NOT NULL DEFAULT now(),
  updated_at     TIMESTAMPTZ NOT NULL DEFAULT now(),
  PRIMARY KEY (thread_id, repo)
);
CREATE INDEX at_thread_repos_pr ON at_thread_repos (pr_url) WHERE pr_url IS NOT NULL;  -- webhook 找 PR

CREATE TABLE at_thread_nodes (       -- 讨论串在哪些节点上有工作目录（清理用）
  thread_id TEXT NOT NULL REFERENCES at_threads(id) ON DELETE CASCADE,
  node_id   TEXT NOT NULL REFERENCES at_nodes(id) ON DELETE CASCADE,
  paths     TEXT[] NOT NULL DEFAULT '{}',          -- 每个仓库的 worktree（threads/<no>/<name>/<owner>__<repo>），按共享克隆分组清理
  cleaned_at TIMESTAMPTZ,
  PRIMARY KEY (thread_id, node_id)
);
```

### 2.6 消息、任务、提问、留言（v1 表扩展）

```sql
-- v1 at_messages: id BIGSERIAL, conversation_id, role user|leader|error, content, created_at
ALTER TABLE at_messages
  ADD COLUMN IF NOT EXISTS author TEXT NOT NULL DEFAULT '',          -- 员工名（lead-12、coordinator）或 user
  ADD COLUMN IF NOT EXISTS kind TEXT NOT NULL DEFAULT 'chat',         -- chat | note | interrupt | event（#105 系统事件：平台写进对话的消息，role=system，见下）| 卡片（todos/plan/relay/meeting…）
  ADD COLUMN IF NOT EXISTS delivered_at TIMESTAMPTZ,                  -- 已投递到会话（session.delivered）
  ADD COLUMN IF NOT EXISTS meta JSONB NOT NULL DEFAULT '{}';          -- {thread_no, task_id, msg_id(m_…)}
-- v2 的 role 取值扩展为 user | leader | employee | system | error（leader 保留指统筹/组长回复，兼容 v1 前端）
-- 系统事件（#105，core.EventRecord 是唯一构造入口）：定时任务/唤醒、讨论串状态、任务结果、会议、平台检查、卡片回答、
--   提问/权限请求、简报、交付物批注等平台写进对话的消息存成 role=system, author=platform（批注保留 user）, kind=event，
--   meta.event = {type: schedule|wake|thread_status|answer|task|meeting|check|comment|brief|question|permission|notice,
--   title（生成处给的一行标题）, status?, quote?（用户原话：批注、卡片回答）, ref?: {thread_no, schedule_id, task_id,
--   meeting_id, question_id, deliverable_id}}；content 存完整原文，发给 runtime 的文本（Delivery.Text）不变。
--   00730 按 meta.system_post/schedule_id 和固定前缀回填旧行（原 role/kind/author 存 meta.event.legacy_*，Down 还原）。
CREATE INDEX at_messages_msg_id ON at_messages ((meta->>'msg_id')) WHERE meta->>'msg_id' IS NOT NULL;  -- 按 session.send 的 msg_id 找消息（MessageByMsgID、MarkDelivered、节点网关查归属、补发未送达）。00040 建的是 WHERE meta ? 'msg_id'，查询条件 meta->>'msg_id' = … 推不出它，从没被用上；00630 重建成 IS NOT NULL

-- 只读历史（#119 起）：任务机制已删除，at_tasks 不再写入（00830 把未完成的置 cancelled），只给历史讨论串的只读任务列表用。
-- v1 at_tasks: PK(conversation_id, id 't<n>'), assignee, instruction, depends_on JSONB, status, output, updated_at, parent
ALTER TABLE at_tasks
  ADD COLUMN IF NOT EXISTS thread_id TEXT REFERENCES at_threads(id) ON DELETE CASCADE,
  ADD COLUMN IF NOT EXISTS main_task_id TEXT,                         -- at_main_tasks.id
  ADD COLUMN IF NOT EXISTS role TEXT NOT NULL DEFAULT '',             -- 进池时的岗位
  ADD COLUMN IF NOT EXISTS claimed_by TEXT NOT NULL DEFAULT '',       -- 员工名
  ADD COLUMN IF NOT EXISTS kind TEXT NOT NULL DEFAULT 'work',         -- work | fix | review | decision | test
  ADD COLUMN IF NOT EXISTS priority INT NOT NULL DEFAULT 100,
  ADD COLUMN IF NOT EXISTS attempt INT NOT NULL DEFAULT 0,
  ADD COLUMN IF NOT EXISTS summary TEXT NOT NULL DEFAULT '',          -- complete_task 的总结（output 保留给 v1 语义）
  ADD COLUMN IF NOT EXISTS branch TEXT NOT NULL DEFAULT '',
  ADD COLUMN IF NOT EXISTS head_sha TEXT NOT NULL DEFAULT '',          -- 第一个推送的仓库的 head
  ADD COLUMN IF NOT EXISTS pushed JSONB NOT NULL DEFAULT '{}',          -- 00070：{"owner/repo": sha}，complete_task 推送了哪些仓库（合并队列按它入队）
  ADD COLUMN IF NOT EXISTS created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
  ADD COLUMN IF NOT EXISTS claimed_at TIMESTAMPTZ,
  ADD COLUMN IF NOT EXISTS finished_at TIMESTAMPTZ;
-- 00270（shared-members.md §4）：任务进项目级队列，由项目成员领取
ALTER TABLE at_tasks
  ADD COLUMN reserved_for TEXT NOT NULL DEFAULT '',  -- 返工预留给的原成员（审查打回、CI / 冲突修复）
  ADD COLUMN reserved_until TIMESTAMPTZ,             -- 预留到期（5 分钟），过期后同岗位其他成员可领
  ADD COLUMN ready_at TIMESTAMPTZ;                   -- 依赖都满足（按 dep_wait，00740）、可领取的时刻（饿死保护按它算 5 分钟）；00300 起领取查询只看它（pending 且非空 = 可领取），不再逐个查依赖
CREATE INDEX at_tasks_queue ON at_tasks (thread_id, status, role);
-- 00290（shared-members.md §5）：领取时的压缩、任务锚点里的进度、长任务指标
ALTER TABLE at_tasks
  ADD COLUMN compact_id TEXT NOT NULL DEFAULT '',  -- 领取后先压缩：等这个 compact_id 的 session.compacted（10 分钟超时）再同步、发简报
  ADD COLUMN wait_since TIMESTAMPTZ,               -- 当前这段等待（压缩、开工前同步）从什么时候开始，超时按它算
  ADD COLUMN progress TEXT NOT NULL DEFAULT '',    -- 最近一次 report_progress（任务锚点带上）
  ADD COLUMN compactions INT NOT NULL DEFAULT 0,   -- 任务进行中运行时压缩了几次（≥ 2 时给组长发一次“考虑拆小”，split_hinted 记已发）
  ADD COLUMN ctx_start INT, ADD COLUMN ctx_end INT, -- 任务开始（简报送达）和最近一个回合结束时的上下文 token 数
  ADD COLUMN split_hinted BOOLEAN NOT NULL DEFAULT false;
CREATE INDEX at_tasks_compact ON at_tasks (compact_id) WHERE compact_id <> '';
-- 00300（shared-members.md §4.1，阶段 4 调度优化）：关键路径计数，可领取 / 待补 ready_at 的部分索引
ALTER TABLE at_tasks
  ADD COLUMN downstream INT NOT NULL DEFAULT 0;    -- 直接或间接依赖它、还没结束（不是 done / failed / cancelled）的任务数，每个只算一次；
                                                   -- 新建、重排、进出结束状态的事务提交后整讨论串重算（core.RecountDownstream，跳过别人锁着的行），扫描每 10 秒兜底
CREATE INDEX at_tasks_ready ON at_tasks (thread_id, role) WHERE status = 'pending' AND ready_at IS NOT NULL;
CREATE INDEX at_tasks_unready ON at_tasks (updated_at) WHERE status = 'pending' AND ready_at IS NULL;  -- 调度兜底补写 ready_at 用
-- 00680（#93 多人独立执行 + 会审合并）：任务绑定 agent 和模型、独立执行组、参会任务、汇总分支、组内评审结论
ALTER TABLE at_tasks
  ADD COLUMN agent TEXT NOT NULL DEFAULT '',          -- assign_task(agent)：岗位方案 id 或 runtime；'' = 不限。只有岗位里有匹配启用方案的成员能领，会话只开在这些方案上
  ADD COLUMN model TEXT NOT NULL DEFAULT '',          -- assign_task(model)：只在这个任务期间覆盖成员的模型（core.Model 最高一层），不写 at_employees.model
  ADD COLUMN task_group TEXT NOT NULL DEFAULT '',     -- assign_task(group)：独立执行组
  ADD COLUMN meeting_id TEXT NOT NULL DEFAULT '',     -- 参会任务所属的会议（at_meetings.id）；#119 起本条 00680 的列都不再读写
  ADD COLUMN target_branch TEXT NOT NULL DEFAULT '',  -- assign_task(target_branch)：在汇总分支 panel/<n>/<会议号或组名> 上工作
  ADD COLUMN verdict TEXT NOT NULL DEFAULT '';        -- 组内 kind=review 的结论：pass | reject | failed | unmarked
CREATE INDEX at_tasks_group ON at_tasks (conversation_id, task_group) WHERE task_group <> '';
-- 00740（#113 P9 软依赖，shared-members.md §4.1“依赖满足”）：depends_on 什么时候算满足
ALTER TABLE at_tasks
  ADD COLUMN dep_wait TEXT NOT NULL DEFAULT 'done'
    CHECK (dep_wait IN ('submitted','done'));  -- submitted = 软依赖：上游进入 review / decision / merging / done 就解锁（assign_task 不填 dep_wait 时）；
                                               -- done = 硬依赖：上游合并后才解锁（平台建的任务、旧任务）；ready_at 按它维护（core.DepOpen）
-- claimed_by 仍是员工名：名字解析先找讨论串自己的员工（组长、旧成员），再找项目成员
-- v2 status 取值：pending | claimed | running | blocked | review | decision | merging | done | failed | cancelled
-- 注意：pending/running 与 v1 重叠，v1 只靠防护补丁（kind='chat' 且 platform_version=1）避开 v2 行；补丁同时把 v1 TaskView.status 改为 str
CREATE INDEX IF NOT EXISTS at_tasks_pool ON at_tasks (thread_id, role, priority, created_at) WHERE status = 'pending';
CREATE INDEX IF NOT EXISTS at_tasks_claimed ON at_tasks (thread_id, claimed_by) WHERE status IN ('claimed','running');

CREATE TABLE at_main_tasks (
  id          TEXT PRIMARY KEY,                -- mt_…
  thread_id   TEXT NOT NULL REFERENCES at_threads(id) ON DELETE CASCADE,
  pos         INT NOT NULL,
  title       TEXT NOT NULL,
  status      TEXT NOT NULL DEFAULT 'todo',    -- todo | doing | done
  auto_done   BOOLEAN NOT NULL DEFAULT FALSE,  -- 由“全部小任务完成”自动打勾
  created_at  TIMESTAMPTZ NOT NULL DEFAULT now(),
  updated_at  TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX at_main_tasks_thread ON at_main_tasks (thread_id, pos);

-- v1 at_questions: PK(conversation_id, id 'q<n>'), asker, task_id, audience, kind, text, options, detail, answer, status, created_at, answered_at
ALTER TABLE at_questions
  ADD COLUMN IF NOT EXISTS thread_id TEXT REFERENCES at_threads(id) ON DELETE CASCADE,
  ADD COLUMN IF NOT EXISTS project_id TEXT REFERENCES at_projects(id) ON DELETE CASCADE,  -- 跨讨论串“等你处理”查询
  ADD COLUMN IF NOT EXISTS session_id TEXT,
  ADD COLUMN IF NOT EXISTS approval_id TEXT,                          -- ap_…（幂等键）
  ADD COLUMN IF NOT EXISTS call_id TEXT,                              -- 阻塞型提问对应的 tool.call
  ADD COLUMN IF NOT EXISTS blocking BOOLEAN NOT NULL DEFAULT FALSE,
  ADD COLUMN IF NOT EXISTS decided_by TEXT NOT NULL DEFAULT '';       -- user:<id> | policy:…
-- audience 取值不变：lead | user（组长、统筹的 ask_user 都直接到用户）
CREATE UNIQUE INDEX IF NOT EXISTS at_questions_approval ON at_questions (approval_id) WHERE approval_id IS NOT NULL;
CREATE INDEX IF NOT EXISTS at_questions_open ON at_questions (project_id, created_at) WHERE status = 'open';
CREATE INDEX IF NOT EXISTS at_questions_thread_open ON at_questions (thread_id) WHERE status = 'open';  -- 00630：讨论串的待处理卡片计数（ThreadCountsOf 等）

-- v1 at_mail: PK(conversation_id, id), sender, recipient, body, created_at, read_by JSONB —— v2 不改结构，
-- 讨论串内员工留言 conversation_id = 讨论串对话 id；recipient '*' = 本讨论串全体。
```

### 2.7 员工、会话、工具调用

```sql
CREATE TABLE at_employees (
  id          TEXT PRIMARY KEY,                    -- em_…
  project_id  TEXT NOT NULL REFERENCES at_projects(id) ON DELETE CASCADE,
  thread_id   TEXT REFERENCES at_threads(id) ON DELETE CASCADE,   -- NULL = 项目统筹和项目成员（所有讨论串共用，00270 起；00880 起项目成员全部停用，只读保留历史，成员改由 spawn_agent 的 run 承担）；非空 = 组长和迁移前随讨论串建的旧成员
  current_thread_id TEXT REFERENCES at_threads(id) ON DELETE SET NULL, -- #119 起不再读写（列保留）；00270：项目成员当前在哪个讨论串干活（领任务时写，会话所在讨论串；讨论串结束时清空）。粘性和办公室显示用，不用于权限
  name        TEXT NOT NULL,                       -- coordinator | lead-12 | dev-1（项目成员 <岗位>-<n>，项目内唯一）
  tier        TEXT NOT NULL,
  role        TEXT NOT NULL,
  role_id     TEXT REFERENCES at_roles(id) ON DELETE SET NULL,
  runtime     TEXT NOT NULL,
  node_id     TEXT REFERENCES at_nodes(id) ON DELETE SET NULL,
  instance_no INT NOT NULL DEFAULT 1,
  look        JSONB NOT NULL DEFAULT '{}',         -- 解析后的形象（岗位 look + 实例发色）
  spec        JSONB NOT NULL DEFAULT '{}',         -- 开会话用的完整配置快照（model、tools、权限…）
  session_mode   TEXT NOT NULL DEFAULT '',         -- 00440：普通会话里用户选的权限模式（set_mode 值；'' = 初始模式），重开会话沿用，不改岗位
  session_effort TEXT NOT NULL DEFAULT '',         -- 00440：普通会话里用户选的思考强度（'' = 项目 lead_pick / 岗位设置）；选的模型写在 model 列
  pin_agent   JSONB,                               -- 00930（#143）：统筹 / 组长用的岗位方案，NULL = 没选定（组长：岗位启用方案纯负载分摊）。快照 {id, runtime, model, node_ids, effort}
                                                   -- #151 起一直保留到下次切换：统筹的 = 项目 coordinator_pick；组长的 = 讨论串里的切换，或开讨论串时给的 lead_pick。
                                                   -- + 状态：since；session = 已接手它的逻辑会话（'' = 下次开的会话接手；跨 runtime 切换在此之前算等待中）；
                                                   -- from / how = 生效时插 model_switched 卡片用；transcript = {id, node_id, session_id, at} 正在向旧节点要会话记录。
                                                   -- 切换选的模型写在 model 列（'' = 方案的模型）
  active      BOOLEAN NOT NULL DEFAULT TRUE,
  created_at  TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE UNIQUE INDEX at_employees_name ON at_employees (project_id, COALESCE(thread_id, ''), name);
CREATE INDEX at_employees_thread ON at_employees (thread_id) WHERE thread_id IS NOT NULL;  -- 00300：领取查询按讨论串查旧成员

CREATE TABLE at_agent_sessions (
  id              TEXT PRIMARY KEY,                -- s_…
  employee_id     TEXT REFERENCES at_employees(id) ON DELETE CASCADE,   -- 00800 起可空：子代理 run 的会话写 run_id
  run_id          TEXT REFERENCES at_agent_runs(id) ON DELETE CASCADE,  -- 00800；CHECK (employee_id IS NULL) <> (run_id IS NULL)，一个 run 同时只有一个未关闭会话
  node_id         TEXT REFERENCES at_nodes(id) ON DELETE SET NULL,
  runtime         TEXT NOT NULL,
  sdk_session_id  TEXT,                            -- Claude
  codex_thread_id TEXT,                            -- Codex
  cwd             TEXT NOT NULL,
  branch          TEXT NOT NULL DEFAULT '',
  state           TEXT NOT NULL DEFAULT 'opening', -- opening | active | turn_running | parked | queued | crashed | closed
  open_gen        INT NOT NULL DEFAULT 0,
  permission_mode TEXT NOT NULL DEFAULT 'default', -- 会话打开时的 Claude 模式（bypassPermissions / default / dontAsk；00097 之前的会话可能是 auto），set_mode 后更新
  init            JSONB NOT NULL DEFAULT '{}',     -- 最近一次 session.opened.init（工具核对）
  last_event_no   BIGINT NOT NULL DEFAULT 0,
  opened_at       TIMESTAMPTZ NOT NULL DEFAULT now(),
  last_active_at  TIMESTAMPTZ,
  closed_at       TIMESTAMPTZ,
  close_reason    TEXT NOT NULL DEFAULT '',        -- … | thread_done | switch_thread（项目成员换到别的讨论串）| context_clear（做满任务数或上下文太满，下一个任务开新会话）
  thread_id       TEXT REFERENCES at_threads(id) ON DELETE SET NULL, -- 00270：会话开在哪个讨论串的 worktree（讨论串结束按它关会话）
  in_turn         BOOLEAN NOT NULL DEFAULT false,  -- 00270：正在跑回合（turn_started 置位，turn_ended / 离开 active 清掉）；项目成员回合中不领别的讨论串的任务
  background_tasks INT NOT NULL DEFAULT 0,        -- 00970：进程里还在跑的后台任务数（session.state background_tasks，离开 active/turn_running 清零）；组长有后台任务时讨论串阶段为 bg_tasks，平台不提醒
  context_used    INT,                             -- 00290：最近一个回合结束时的上下文 token 数（turn_ended.context / session.compacted）
  context_max     INT,                             -- 00290：运行时衡量用的窗口（岗位没设上限时按它算比例）
  context_detail  JSONB,                           -- 00450：最近一次 session.context 的上下文细分（ContextDetail；只有 Claude；NULL = 没报过）
  context_detail_at TIMESTAMPTZ,                   -- 00450：细分到达的时间
  tasks_done      INT NOT NULL DEFAULT 0,          -- 00290：送进这个会话的任务简报数（clear_after_tasks）
  controls        JSONB NOT NULL DEFAULT '{}'      -- 00440：普通会话的运行状态 {model, effort, pending: {request_id, permission_mode, model, effort, at}, error}（sessions.md）
);
CREATE UNIQUE INDEX at_agent_sessions_live ON at_agent_sessions (employee_id) WHERE state <> 'closed';  -- 一个员工最多一个活会话
CREATE INDEX at_agent_sessions_node ON at_agent_sessions (node_id) WHERE state <> 'closed';
CREATE INDEX at_agent_sessions_thread ON at_agent_sessions (thread_id, employee_id) WHERE thread_id IS NOT NULL;  -- 00630：讨论串参与者（ThreadParticipants 的 EXISTS）、重启巡检

CREATE TABLE at_tool_calls (
  session_id  TEXT NOT NULL REFERENCES at_agent_sessions(id) ON DELETE CASCADE,
  call_id     TEXT NOT NULL,                       -- 守护进程生成的 tc_<ULID>（会话内唯一即可）
  tool_use_id TEXT,                                -- 可选：Claude tool_use_id（经 PreToolUse 关联）或 Codex item id，仅排查用
  tool        TEXT NOT NULL,
  args        JSONB NOT NULL,
  status      TEXT NOT NULL DEFAULT 'running',     -- running | waiting | done | failed | cancelled
  result      JSONB,
  created_at  TIMESTAMPTZ NOT NULL DEFAULT now(),
  finished_at TIMESTAMPTZ,
  PRIMARY KEY (session_id, call_id)
);
CREATE INDEX at_tool_calls_waiting ON at_tool_calls (session_id) WHERE status IN ('running','waiting');

CREATE TABLE at_usage (
  id          BIGSERIAL PRIMARY KEY,
  session_id  TEXT NOT NULL REFERENCES at_agent_sessions(id) ON DELETE CASCADE,
  project_id  TEXT NOT NULL,
  thread_id   TEXT,
  turn_id     TEXT NOT NULL,
  model       TEXT NOT NULL DEFAULT '',
  cost_usd    NUMERIC(12,6),                       -- 订阅账号下为估算
  input_tokens BIGINT, output_tokens BIGINT, cache_read_tokens BIGINT, cache_write_tokens BIGINT,
  duration_ms INT,
  created_at  TIMESTAMPTZ NOT NULL DEFAULT now(),
  UNIQUE (session_id, turn_id)
);
CREATE INDEX at_usage_project ON at_usage (project_id, created_at);
CREATE INDEX at_usage_thread ON at_usage (thread_id) WHERE thread_id IS NOT NULL;  -- 00630：讨论串花费合计、/threads/{tid}/usage

CREATE TABLE at_permission_rules (                 -- “总是允许”记住的规则（v1 只在内存）
  id          TEXT PRIMARY KEY,                    -- pr_…
  project_id  TEXT NOT NULL REFERENCES at_projects(id) ON DELETE CASCADE,
  thread_id   TEXT REFERENCES at_threads(id) ON DELETE CASCADE,   -- NULL = 全项目
  employee    TEXT NOT NULL DEFAULT '',            -- '' = 本串所有员工
  tool_name   TEXT NOT NULL,
  rule        TEXT NOT NULL DEFAULT '',            -- SDK 规则内容，如 "Bash(pnpm add:*)"；只用于展示和展开成 allowed_tools，控制台不拿它做匹配
  sdk_update  JSONB,                               -- 原样保存的 SDK PermissionUpdate（destination 已改为 session）；开会话时展开为 claude.allowed_tools
  input_hash  TEXT NOT NULL DEFAULT '',            -- 控制台侧唯一允许的自动放行：同工具 + 规范化输入的 sha256 完全相同（'' = 不做控制台侧匹配）
  created_by  TEXT NOT NULL,
  created_at  TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX at_permission_rules_lookup ON at_permission_rules (project_id, thread_id, tool_name);

-- 00360：没有节点能跑的会话先暂存在这里（每个员工最多一行），不开会话、不发 session.open
CREATE TABLE at_session_holds (
  employee_id TEXT PRIMARY KEY REFERENCES at_employees(id) ON DELETE CASCADE,
  project_id  TEXT NOT NULL REFERENCES at_projects(id) ON DELETE CASCADE,
  thread_id   TEXT REFERENCES at_threads(id) ON DELETE CASCADE,  -- 暂存时员工所在的讨论串（统筹为 NULL）
  reason      TEXT NOT NULL DEFAULT '',     -- 给用户看的原因，如“没有已登录 Codex 的在线节点”
  first       JSONB NOT NULL,               -- 会话开出来时的 first_message；之后的消息追加进来（图片最多 8 张）
  resume      JSONB,                        -- 要续接的会话（ResumeRef），没有为 NULL
  more        JSONB NOT NULL DEFAULT '[]',  -- 合并进 first 的后续消息 msg_id（开会话时一起标为已送达）
  created_at  TIMESTAMPTZ NOT NULL DEFAULT now(),
  updated_at  TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX at_session_holds_project ON at_session_holds (project_id);
CREATE INDEX at_session_holds_thread ON at_session_holds (thread_id);
```

`orchestrator.pickNode` 选出的节点在线、报告了 CLI 状态（`runtime_status`），但该运行时在所有候选节点上都没装或没登录时，会话不开，消息写进 `at_session_holds`；员工状态是 `queued`、子状态 `no_runtime`，气泡是 `reason`（`bubble_kind = ask`，不会被 set_status 覆盖）。节点上线、或 `node.runtimes` 报告有变化时（`ReleaseHolds`），对用户所有暂存的会话重新选节点：能开就开（暂存的消息作为第一条消息），还不行就只更新 `reason`。暂存属于 `thread_id` 那个讨论串：项目成员换到别的讨论串（`MoveToThread`）、或者发给它的消息所在讨论串和暂存的不一样时，旧暂存丢掉（旧消息留在原讨论串的对话里），讨论串结束（done/failed/archived）时它的暂存一起丢掉。所选节点离线时照旧把会话开在它上面等它上线，这种情况不暂存、也没有 `no_runtime` 原因（员工状态是 `offline`），之后别的节点登录也不会把它接走；不带 `runtime_status` 的旧守护进程照旧可调度。

### 2.8 交付

```sql
-- #119 起合并队列循环已删除：新行只由 merge_branch 写（handle = mg<n>，00820），作审计；ci_running、ci_failed 只有 2.2.4 及以前会写（#188），没有 handle 的旧条目只读历史。
CREATE TABLE at_merge_queue (
  id          TEXT PRIMARY KEY,                    -- mq_…
  thread_id   TEXT NOT NULL REFERENCES at_threads(id) ON DELETE CASCADE,
  task_id     TEXT,                                -- 关联小任务（同 conversation 下的 t<n>）
  employee    TEXT NOT NULL,
  repo        TEXT NOT NULL DEFAULT '',            -- 00070：条目属于哪个仓库（任务改了几个仓库就几个条目；'' = 无仓库项目）
  head_branch TEXT NOT NULL,                       -- thread/12/dev-1
  head_sha    TEXT NOT NULL DEFAULT '',
  trial_branch TEXT NOT NULL DEFAULT '',           -- mq/12/<id>
  trial_sha   TEXT NOT NULL DEFAULT '',
  status      TEXT NOT NULL DEFAULT 'queued',      -- queued | merging | ci_running | conflict | ci_failed | merged | cancelled
  attempts    INT NOT NULL DEFAULT 0,
  error       TEXT NOT NULL DEFAULT '',
  position    BIGSERIAL,                            -- 入队顺序
  created_at  TIMESTAMPTZ NOT NULL DEFAULT now(),
  updated_at  TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX at_merge_queue_active ON at_merge_queue (thread_id, position) WHERE status IN ('queued','merging','ci_running');

-- #188 起停用（不读不写，留给 2.2.4 回滚）
CREATE TABLE at_ci_runs (
  id          BIGSERIAL PRIMARY KEY,
  project_id  TEXT NOT NULL REFERENCES at_projects(id) ON DELETE CASCADE,
  thread_id   TEXT REFERENCES at_threads(id) ON DELETE CASCADE,
  queue_id    TEXT REFERENCES at_merge_queue(id) ON DELETE CASCADE,
  sha         TEXT NOT NULL,
  check_name  TEXT NOT NULL,
  check_run_id BIGINT,
  status      TEXT NOT NULL,                       -- queued | in_progress | completed
  conclusion  TEXT NOT NULL DEFAULT '',            -- success | failure | cancelled | timed_out | neutral | skipped
  url         TEXT NOT NULL DEFAULT '',
  summary     TEXT NOT NULL DEFAULT '',
  updated_at  TIMESTAMPTZ NOT NULL DEFAULT now(),
  UNIQUE (sha, check_name, queue_id)
);

-- #188 起停用（不读不写，留给 2.2.4 回滚）。以前是项目的 CI 为 background 时后台跟踪的提交（00720，#104）
-- （进行中通知组长；讨论串结束后或 kind=merged 通知统筹）。sha '' = 已合并 PR 的合并提交还没查到（pr_number）。
CREATE TABLE at_ci_watch (
  id          BIGSERIAL PRIMARY KEY,
  project_id  TEXT NOT NULL REFERENCES at_projects(id) ON DELETE CASCADE,
  thread_id   TEXT NOT NULL REFERENCES at_threads(id) ON DELETE CASCADE,
  repo        TEXT NOT NULL,
  sha         TEXT NOT NULL DEFAULT '',
  pr_number   INT,
  kind        TEXT NOT NULL CHECK (kind IN ('branch','merged')),  -- 讨论串分支头 | PR 的合并提交
  created_at  TIMESTAMPTZ NOT NULL DEFAULT now(),
  settled_at  TIMESTAMPTZ,                         -- 出结论（或超时、被更新的分支头取代）后不再看
  UNIQUE (thread_id, repo, sha)
);

CREATE TABLE at_deliverables (
  id          TEXT PRIMARY KEY,                    -- dl_…
  project_id  TEXT NOT NULL REFERENCES at_projects(id) ON DELETE CASCADE,
  thread_id   TEXT REFERENCES at_threads(id) ON DELETE SET NULL,
  kind        TEXT NOT NULL,                       -- 已知：doc | design | slides | dashboard | board | data；其他字符串按链接显示；pr 拒绝（00190 起 PR 只记在 at_thread_repos）
  title       TEXT NOT NULL,
  url         TEXT NOT NULL DEFAULT '',
  detail      JSONB NOT NULL DEFAULT '{}',         -- pr: {number, state, additions, deletions}; 其他：{by, summary}
  published_by TEXT NOT NULL DEFAULT '',           -- 员工名或 platform
  created_at  TIMESTAMPTZ NOT NULL DEFAULT now(),
  updated_at  TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX at_deliverables_project ON at_deliverables (project_id, kind, created_at DESC);
CREATE INDEX at_deliverables_title_trgm ON at_deliverables USING gin (title gin_trgm_ops);   -- 交付物搜索 ?q=
CREATE INDEX at_deliverables_thread ON at_deliverables (thread_id, id DESC) WHERE thread_id IS NOT NULL;  -- 00630：讨论串的交付物计数和最新一个
-- 托管交付物（publish_file）：url = ''，detail = {by, author, hosted: true, version, entry, content_type, render, files, size}

CREATE TABLE at_skills (                           -- 上传的技能（00060）；随控制台发布的 design/docs 不在表里
  id          TEXT PRIMARY KEY,                    -- sk_…
  user_id     TEXT REFERENCES at_users(id) ON DELETE CASCADE, -- 本人的技能；NULL = 管理员发布的内置技能（00080）
  name        TEXT NOT NULL,                       -- SKILL.md 的 name，不能与随平台发布的技能重名
  description TEXT NOT NULL DEFAULT '',
  files       JSONB NOT NULL,                      -- [{"path":"SKILL.md","content":"…"}]，只收文本
  size        INT  NOT NULL,
  created_at  TIMESTAMPTZ NOT NULL DEFAULT now(),
  UNIQUE (user_id, name)
);
CREATE UNIQUE INDEX at_skills_builtin_name ON at_skills (name) WHERE user_id IS NULL;

-- at_plugins / at_plugin_versions（00080）已在 00580 删除：插件下线，MCP 服务器见 at_mcp_servers（docs/v2/mcp-servers.md）。

CREATE TABLE at_deliverable_files (                -- publish_file 发布的文件，按版本保存（00060）
  deliverable_id TEXT NOT NULL REFERENCES at_deliverables(id) ON DELETE CASCADE,
  version        INT  NOT NULL,                    -- 1, 2, …；at_deliverables.detail.version 是最新一版
  path           TEXT NOT NULL,                    -- index.html、spec.md、assets/logo.svg …
  content_type   TEXT NOT NULL,                    -- 由扩展名决定
  size           INT  NOT NULL,
  sha256         TEXT NOT NULL,
  data           BYTEA,                           -- in_volume 时为空（CHECK (in_volume OR data IS NOT NULL)，00490）
  in_volume      BOOLEAN NOT NULL DEFAULT false,  -- 00490：字节在所有者共享文件夹的 projects/<pid>/.deliverables/<id>/v<N>/<path>，行只留元数据
  published_by   TEXT NOT NULL DEFAULT '',        -- 这一版的发布者名字（员工名或 user）
  publisher_id   TEXT NOT NULL DEFAULT '',        -- 这一版的发布员工 id（00180；'' = 用户或更早的版本）；批注投递按它找人
  created_at     TIMESTAMPTZ NOT NULL DEFAULT now(),
  PRIMARY KEY (deliverable_id, version, path)
);

-- in_volume（00490，artifacts/volume.go）：共享文件夹默认开通，新版本的文件只写进所有者的卷、行不带 data；
-- 卷还没开通好时发布被拒（ErrFolderNotReady），不再写库；只有没配置 AGENT_TEAMS_FS_* 的控制面板（本地开发）写库。
-- 库里的旧版本由后台每分钟一次的 runSharedFolders 用 MoveToVolumes 搬进卷。读取时按 size 和 sha256 校验卷里的文件，
-- 被删或被改过就当作取不到（签名 URL 404，@ 引用只附一句说明）。同一交付物的并发发布由 NextVersion
-- 锁 at_deliverables 行（SELECT … FOR UPDATE）排队，已经有行的版本不会被覆盖，卷里只有失败尝试留下的
-- 同号目录会被替换。删交付物先删行，提交后再尽力删卷里的目录；删项目提交后尽力删卷里的 projects/<pid>/。
-- 共享文件夹只随账号删除而销毁（卷里的交付物一起删）。
CREATE TABLE at_upload_chunks (                    -- file.chunk 暂存，tool.call 认领后删除；一天没认领的清掉
  upload_id  TEXT NOT NULL,
  idx        INT  NOT NULL,
  session_id TEXT NOT NULL REFERENCES at_agent_sessions(id) ON DELETE CASCADE,
  data       BYTEA NOT NULL,
  created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
  PRIMARY KEY (upload_id, idx)
);

CREATE TABLE at_deliverable_comments (             -- 交付物批注，投递给被批注那一版的发布者，不在了给他讨论串的组长
  id             TEXT PRIMARY KEY,                 -- dc_…
  deliverable_id TEXT NOT NULL REFERENCES at_deliverables(id) ON DELETE CASCADE,
  version        INT,
  author         TEXT NOT NULL,                    -- 用户 id
  text           TEXT NOT NULL,
  sent_to        TEXT NOT NULL DEFAULT '',         -- 收到它的员工；空 = 没有可投递的人
  created_at     TIMESTAMPTZ NOT NULL DEFAULT now()
);

-- 00140 起项目记忆是文件（architecture.md §6.7），替代 00020 的 at_project_memory（一行一条笔记）。
-- 项目指令（用户写的，类似 CLAUDE.md）就是 at_projects.context，不在这张表里。
CREATE TABLE at_memory_files (
  project_id  TEXT NOT NULL REFERENCES at_projects(id) ON DELETE CASCADE,
  name        TEXT NOT NULL,                       -- MEMORY.md（索引）| testing.md | thread-summaries.md …
  description TEXT NOT NULL DEFAULT '',            -- 一句话，MEMORY.md 的索引行用它；MEMORY.md 自己为空
  content     TEXT NOT NULL DEFAULT '',            -- Markdown，最多 32,000 字（应用层检查）
  updated_by  TEXT NOT NULL DEFAULT '',            -- user | platform | coordinator | lead-1 · #3 | 节点上直接修改
  type        TEXT NOT NULL DEFAULT '',            -- 00500：frontmatter 的 type（project | feedback | reference | user）
  pending     BOOLEAN NOT NULL DEFAULT false,      -- 00500：平台写了、还没写进共享文件夹
  file_mtime  TIMESTAMPTZ,                         -- 00500：上次看到的文件（mtime、大小），用来发现节点上的修改
  file_size   BIGINT NOT NULL DEFAULT 0,
  created_at  TIMESTAMPTZ NOT NULL DEFAULT now(),
  updated_at  TIMESTAMPTZ NOT NULL DEFAULT now(),
  PRIMARY KEY (project_id, name)
);

-- 00500：开了共享文件夹时文件（projects/<pid>/.memory/）是正本，这两张表是缓存（memfiles）。
-- 用户记忆：所有项目共用，文件在 shared/.memory/，列同上。
CREATE TABLE at_user_memory_files (user_id TEXT REFERENCES at_users(id) ON DELETE CASCADE, name TEXT, …同上…, PRIMARY KEY (user_id, name));
-- 员工的工具调用点到 .memory/ 下的文件时记一笔（10 分钟内有效）：同步把下一次修改记在它名下。
CREATE TABLE at_memory_touches (scope TEXT CHECK (scope IN ('project','user')), scope_id TEXT, name TEXT, by TEXT, at TIMESTAMPTZ,
  PRIMARY KEY (scope, scope_id, name));
```

### 2.9 事件与办公室

```sql
CREATE TABLE at_events (
  id          BIGINT GENERATED ALWAYS AS IDENTITY,
  project_id  TEXT NOT NULL,
  seq         BIGINT NOT NULL,     -- 同事务内 UPDATE at_projects SET event_seq = event_seq + 1 RETURNING 分配；SSE id = seq
  thread_id   TEXT,
  type        TEXT NOT NULL,       -- message | thread | task | main_task | question | mail | activity | deliverable | merge | ci | memory | session
  actor       TEXT NOT NULL DEFAULT '',
  payload     JSONB NOT NULL,      -- 与 SSE data 相同的 View
  created_at  TIMESTAMPTZ NOT NULL DEFAULT now(),
  PRIMARY KEY (id, created_at)
) PARTITION BY RANGE (created_at);
CREATE INDEX at_events_project ON at_events (project_id, seq);   -- 分区表上不能建跨分区唯一约束，(project_id, seq) 的唯一性由分配方式保证
CREATE INDEX at_events_thread  ON at_events (thread_id, id) WHERE thread_id IS NOT NULL;
-- 分区：at_events_2026_11 … 由 atctl 每日维护；保留 180 天

CREATE TABLE at_status_events (
  id          BIGINT GENERATED ALWAYS AS IDENTITY,
  project_id  TEXT NOT NULL,
  seq         BIGINT NOT NULL,     -- 与 at_events 共用的项目序号
  thread_id   TEXT,
  employee_id TEXT NOT NULL,
  tier        TEXT NOT NULL,       -- coordinator | lead | member（回放时匹配布局规则用）
  role        TEXT NOT NULL,
  state       TEXT NOT NULL,       -- typing | reading | running | thinking | walking_to_board | claiming | returning |
                                   -- raising_hand | idle | waiting | offline | broken | queued
  substate    TEXT NOT NULL DEFAULT '',   -- running: test | git_commit | git_push | ci | install
  bubble      TEXT NOT NULL DEFAULT '',
  bubble_kind TEXT NOT NULL DEFAULT 'plain',  -- plain | ask | error | done
  task_id     TEXT NOT NULL DEFAULT '',
  task_kind   TEXT NOT NULL DEFAULT '',   -- 领取时从 at_tasks.kind 复制，回放不必回查任务
  cause       TEXT NOT NULL DEFAULT '',   -- tool_started:Bash | task.claimed:t8 | approval.open:ap_… | set_status
  created_at  TIMESTAMPTZ NOT NULL DEFAULT now(),
  PRIMARY KEY (id, created_at)
) PARTITION BY RANGE (created_at);
CREATE INDEX at_status_events_project ON at_status_events (project_id, created_at);
CREATE INDEX at_status_events_seq ON at_status_events (project_id, seq);
CREATE INDEX at_status_events_employee ON at_status_events (employee_id, created_at DESC);
-- 保留 30 天

CREATE TABLE at_employee_status (                   -- 每个员工最新状态（办公室首屏）
  employee_id TEXT PRIMARY KEY REFERENCES at_employees(id) ON DELETE CASCADE,
  project_id  TEXT NOT NULL,
  thread_id   TEXT,
  state       TEXT NOT NULL,
  substate    TEXT NOT NULL DEFAULT '',
  bubble      TEXT NOT NULL DEFAULT '',
  bubble_kind TEXT NOT NULL DEFAULT 'plain',
  bubble_until TIMESTAMPTZ,
  task_id     TEXT NOT NULL DEFAULT '',
  task_kind   TEXT NOT NULL DEFAULT '',
  since       TIMESTAMPTZ NOT NULL DEFAULT now(),
  seq         BIGINT NOT NULL              -- 对应 at_status_events.seq
);
CREATE INDEX at_employee_status_project ON at_employee_status (project_id);

CREATE TABLE at_office_layouts (                    -- 可选：数据库里的布局（覆盖或新增），文件布局不入库
  id          TEXT PRIMARY KEY,                     -- 布局 id，如 "default"、"compact"、"proj-7a1c"
  owner_id    TEXT REFERENCES at_users(id) ON DELETE CASCADE,  -- NULL = 管理员发布的全局布局
  version     INT NOT NULL DEFAULT 1,
  doc         JSONB NOT NULL,                       -- 通过 office-layout.schema.json 校验后的布局
  updated_by  TEXT NOT NULL,
  updated_at  TIMESTAMPTZ NOT NULL DEFAULT now()
);
```

### 2.10 定时任务与使用限额（00090）

```sql
CREATE TABLE at_rate_limit_waits (   -- 员工碰到 Claude 使用限额，等到 reset_at
  employee_id TEXT PRIMARY KEY REFERENCES at_employees(id) ON DELETE CASCADE,
  project_id  TEXT NOT NULL REFERENCES at_projects(id) ON DELETE CASCADE,
  thread_id   TEXT REFERENCES at_threads(id) ON DELETE CASCADE,   -- NULL = 统筹
  reset_at    TIMESTAMPTZ NOT NULL,                               -- rate_limited.retry_at；再次碰到取较晚的
  detail      TEXT NOT NULL DEFAULT '',                           -- five_hour / seven_day …
  created_at  TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX at_rate_limit_waits_reset ON at_rate_limit_waits (reset_at);
-- 写入：session.event rate_limited 且 retry_at 至少在 2 分钟后（更短的是 SDK 自己的 API 重试）；
--   同一事务里讨论串 running/waiting/queued → paused（pause_reason = 'rate_limit'，打断各成员回合）。
-- 有行期间该员工 turn_ended 不催办（§7.3 的提醒）。
-- 到期：timers 循环（advisory lock agent-teams:timers，FOR UPDATE SKIP LOCKED）删行；项目 auto_resume
--   时恢复 pause_reason = 'rate_limit' 的讨论串，并给员工发系统消息“使用限额已重置，请继续”。

CREATE TABLE at_schedules (          -- 定时发给项目统筹的消息
  id          TEXT PRIMARY KEY,                    -- sc_…
  project_id  TEXT NOT NULL REFERENCES at_projects(id) ON DELETE CASCADE,
  name        TEXT NOT NULL,
  cron        TEXT NOT NULL,                       -- 五段：分 时 日 月 周
  timezone    TEXT NOT NULL DEFAULT 'UTC',         -- IANA 时区（二进制内嵌 tzdata）
  message     TEXT NOT NULL,
  enabled     BOOLEAN NOT NULL DEFAULT TRUE,
  next_run_at TIMESTAMPTZ,                         -- 停用时 NULL
  last_run_at TIMESTAMPTZ,
  last_error  TEXT NOT NULL DEFAULT '',            -- 最近一次投递失败的原因
  created_at  TIMESTAMPTZ NOT NULL DEFAULT now(),
  updated_at  TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX at_schedules_project ON at_schedules (project_id, created_at);
CREATE INDEX at_schedules_due ON at_schedules (next_run_at) WHERE enabled;
-- 00390 加列（agent 设置的定时唤醒、唤醒讨论串组长或员工）：
--   kind       cron | once（run_at；cron 为 ''）
--   target     coordinator | lead（thread_id）| member（employee_id + 任务 thread_id/task_id，只能是 once）
--   created_by user | coordinator | lead | member（agent 只能改自己设置的）
--   ends_at / max_runs / run_count（周期任务的结束条件）
--   status     active | done | cancelled | missed，ended_at（结束的行留 7 天）
-- 触发：River 作业 schedule_fire{schedule_id, run_at}（00380 的 river_* 表），见 api.md 定时任务一节。
CREATE TABLE at_schedule_runs (     -- 00390：每次触发一行，每个定时任务留最近 100 条
  id BIGSERIAL PRIMARY KEY, schedule_id TEXT NOT NULL REFERENCES at_schedules(id) ON DELETE CASCADE,
  planned_at TIMESTAMPTZ,           -- 原定时间；“立即运行”为 NULL（manual = true）
  fired_at TIMESTAMPTZ NOT NULL DEFAULT now(), manual BOOLEAN NOT NULL DEFAULT false,
  outcome TEXT NOT NULL,            -- delivered | skipped | failed | missed
  message_id BIGINT,                -- 发出的 at_messages 行（合并判断用它的 delivered_at）
  error TEXT NOT NULL DEFAULT ''
);
```

### 2.11 讨论串生命周期与消息图片（00095）

```sql
ALTER TABLE at_threads ADD COLUMN archived_from TEXT NOT NULL DEFAULT '';
CREATE TABLE at_attachments (   -- 用户附在消息上的图片，以及员工 publish_file 发的截图
  id           TEXT PRIMARY KEY,                -- img_…
  project_id   TEXT NOT NULL REFERENCES at_projects(id) ON DELETE CASCADE,
  user_id      TEXT NOT NULL REFERENCES at_users(id) ON DELETE CASCADE,
  name         TEXT NOT NULL,
  content_type TEXT NOT NULL,                   -- 按文件头判断：image/png | image/jpeg | image/gif | image/webp
  size         INT  NOT NULL,                   -- ≤ 5 MB
  sha256       TEXT NOT NULL,
  data         BYTEA NOT NULL,
  created_at   TIMESTAMPTZ NOT NULL DEFAULT now()
);
```

#58（00460、00470，§2.15）之后这张表只放元数据：字节在对象存储（`storage_key`），`data` 只有 #58 之前、还没 `atctl storage purge-data` 的行才有；`content_type` 任意（按文件头 / 扩展名判断），`size` ≤ 200 MB，`sha256` 后台补算前为空；`state`、`expires_at` 管上传状态和保留期；`project_id` 可空（新建普通会话前上传、还没归到项目的附件）。

员工用 `publish_file` 发布的单张位图（截图）也存成这里的一行（`user_id` = 项目所有者），不进 `at_deliverables`，并在员工所在对话里写一条 `kind = image` 的消息卡。消息只在 `at_messages.meta.attachments` 里记 `{id, name, content_type, size}`；图片跟着项目删除。删除讨论串 = 删它的 `at_conversations` 行，`at_threads`、员工、会话、任务、提问、消息、合并队列等级联删除；`at_deliverables.thread_id` 置空（交付物留在资料库）；`at_events` / `at_status_events` 没有外键，历史事件保留。

资料库“添加”的文件（`POST /api/projects/{pid}/library`）就是一条 `at_deliverables`（`published_by = 'user'`）加一条 `at_deliverable_files` 第 1 版，只收 html、md、pdf、txt、json、csv（截图、图片和 SVG 不是交付物，拒绝），5 MB 限制、同样的签名 URL 沙箱访问。项目用量（`GET /api/projects/{pid}/usage`）直接汇总 `at_usage`，不另建表。

### 2.12 模型与自定义命令（00170、00210、00320）

```sql
ALTER TABLE at_roles ADD COLUMN hidden_commands TEXT[] NOT NULL DEFAULT '{}';  -- 聊天框不显示的平台命令
ALTER TABLE at_roles ADD COLUMN commands JSONB NOT NULL DEFAULT '[]';          -- [{name, description, mode: prompt|passthrough, prompt}]
ALTER TABLE at_employees ADD COLUMN model TEXT NOT NULL DEFAULT '';            -- /model 给这位成员选的模型（统筹和组长恒为 ''）
```

没有模型列表：`at_models`（00170 建、00210 改成每个用户自己的列表）在 00320 删除。模型 ID 都是手填的——每个岗位（含统筹和组长）的 `at_roles.model`、项目的 `coordinator_pick.model` / `lead_pick.model`、/model——只校验格式（`composer.ValidModel`：`^[A-Za-z0-9][A-Za-z0-9._:/@\[\]-]{0,99}$`），空串 = 不指定。

会话的模型（集中在 `orchestrator.Model`），取第一个非空的：

- 成员和子代理 run（tier `member`）：任务绑定的模型 → `at_employees.model`（/model）→ 岗位方案的 `model` → 内置兜底。不受项目设置影响（#151）。
- 选定了方案的统筹和组长（`pin_agent`）：选的模型（`at_employees.model`）→ 方案的 `model` → 内置兜底。统筹的选择就是项目 `coordinator_pick`。
- 没选定的组长（自动）：岗位方案的 `model` → 内置兜底（岗位启用方案纯负载分摊）。
- 思考强度：统筹 `coordinator_pick.effort` → 岗位；组长 选定的 → 项目 `lead_pick.effort` → 岗位；成员和 run 只看岗位。

员工开会话用的是自己的岗位快照（`at_employees.spec`）。成员不再有员工行（run 在 spawn 时快照岗位模板）；统筹和组长的快照创建后不再刷新，只有 `model` 一项会跟着模板走：保存岗位（`PUT /api/roles`、`/api/roles/yaml`）时，`orchestrator.RolesSaved` 把统筹模板和组长模板的 `model` 写进该用户所有统筹、以及未结束讨论串（状态不是 done/failed/archived）的组长的 `spec.model`，再把算出来的模型发给它们的活会话（`session.set_mode`）。

内置兜底：Claude 为 `claude-opus-5-6`（Opus 5.6，2.1.21 起；之前为 `claude-opus-5-5`）；Codex 为空字符串，节点不传 `model`，由 Codex CLI 用自己的默认（Codex 员工不会落到 Claude 模型名）。平台内置命令存在 `at_settings.composer_commands = {commands: [...]}`。`at_usage.model` 记每一轮实际回答的模型（`session.event turn_ended.model`）。

### 2.13 共享文件（00312，只用于导入）

> 项目文件现在是用户共享文件夹里的 `projects/<pid>/`（api.md §3.5.1、`shared-folder.md`）。`at_shared_files` 和 `at_shared_uploads` 不再有读写入口，只在开通共享文件夹时由 `userfs` 的导入把旧文件搬进卷；以后的迁移会删掉这两张表。下面是它们原来的结构和规则，留作导入参考。

```sql
CREATE TABLE at_shared_files (          -- 项目共享文件：项目里所有会话和用户都能存取，不进 git（讨论串 #33）
  project_id         TEXT NOT NULL REFERENCES at_projects(id) ON DELETE CASCADE,
  path               TEXT NOT NULL,     -- 共享区路径（相对、/ 分隔、≤ 8 层、≤ 255 字节，规则见 sharedfiles.CleanPath）
  content_type       TEXT NOT NULL,     -- 按扩展名推断，未知为 application/octet-stream
  size               BIGINT NOT NULL,   -- ≤ 20 MB
  sha256             TEXT NOT NULL,
  data               BYTEA NOT NULL,
  uploaded_by        TEXT NOT NULL,     -- 最后上传者：员工名（dev-1）或 user
  uploader_id        TEXT REFERENCES at_employees(id) ON DELETE SET NULL,  -- 员工上传时的员工，用户上传为空
  uploader_thread_id TEXT REFERENCES at_threads(id) ON DELETE SET NULL,    -- 员工会话所在讨论串（列表显示成“dev-1 #31”），统筹和用户为空
  created_at         TIMESTAMPTZ NOT NULL DEFAULT now(),
  updated_at         TIMESTAMPTZ NOT NULL DEFAULT now(),
  PRIMARY KEY (project_id, path)
);
```

同一路径直接覆盖（`INSERT … ON CONFLICT DO UPDATE`，更新内容、上传者和 `updated_at`，`created_at` 保留），不做版本。#58 起字节在对象存储（`storage_key` = `projects/<pid>/shared/<object_id>`，覆盖时换新的 `object_id`，旧对象进删除队列；`data` 只有 #58 之前、还没 purge 的行才有），`sha256` 后台补算前为空，`declared_sha256` 是上传者声明的值，`state = failed` 表示补算出的哈希和声明不符（行保留、拒绝读取），见 §2.15。上限在 `server/internal/sharedfiles`：单文件 200 MB（`MaxFileBytes`，#58；表单上传和老守护进程的分块仍限 20 MB，`MaxInlineFileBytes`）、项目合计 5 GB（`MaxProjectBytes`，只算共享文件）、项目文件数 1000（`MaxProjectFiles`）；覆盖时总量按差值算。写入前锁 `at_projects` 行（`SELECT … FOR UPDATE`），同项目的并发上传互相看得到总量。项目删除时级联删除。

### 2.14 远程服务器（00330，讨论串 #38，remote-servers.md）

服务器在**用户设置**里全局配置，属于用户（不属于某个项目）；项目从中选用，并按岗位授权。员工会话拿不到任何凭证：会话的 ssh 经主节点 SSH 网关登录，网关每次查库判断能不能连。

```sql
CREATE TABLE at_remote_servers (            -- 用户的服务器
  id                    TEXT PRIMARY KEY,   -- srv_…
  user_id               TEXT NOT NULL REFERENCES at_users(id) ON DELETE CASCADE,
  name                  TEXT NOT NULL CHECK (name ~ '^[a-z0-9][a-z0-9-]{0,62}$'),  -- 会话 ssh_config 里的 Host 别名，用户内唯一
  host                  TEXT NOT NULL,      -- 进凭证 AAD
  port                  INT  NOT NULL DEFAULT 22 CHECK (port BETWEEN 1 AND 65535),  -- 进凭证 AAD
  username              TEXT NOT NULL,      -- 进凭证 AAD
  auth_kind             TEXT NOT NULL CHECK (auth_kind IN ('password','private_key')),  -- 进凭证 AAD
  cred_ciphertext       BYTEA,              -- AES-256-GCM(DEK, JSON {password} | {private_key, passphrase?})；00990 起只有密码和还没迁移的旧私钥服务器有
  cred_nonce            BYTEA,
  wrapped_dek           BYTEA,              -- AES-256-GCM(KEK, DEK)，AAD 同上再加 kek_id
  dek_nonce             BYTEA,
  kek_id                TEXT,               -- 哪把 KEK 包的（派生 KEK 的 sha256 前 8 字节，hex）
  ssh_key_id            TEXT REFERENCES at_ssh_keys(id) ON DELETE SET NULL,  -- 00990（#163）：private_key 用的密钥；删了密钥就是 NULL（key_missing，连不上）
  via_server_id         TEXT REFERENCES at_remote_servers(id) CHECK (via_server_id <> id),  -- 01020（#180）：跳板，NULL = 直接连接；NO ACTION：正被使用的跳板删不掉
  has_passphrase        BOOLEAN NOT NULL DEFAULT FALSE,
  key_fingerprint       TEXT NOT NULL DEFAULT '',   -- 私钥对应公钥的 SHA256:…（显示用）
  host_key              TEXT NOT NULL DEFAULT '',   -- 用户确认过的目标 host key（authorized_keys 一行），'' = 未确认
  host_key_fp           TEXT NOT NULL DEFAULT '',
  host_key_mac          BYTEA,              -- HMAC(KEK 派生的 MAC 密钥, id|host|port|host_key)；网关只信 MAC 正确的 host key
  host_key_confirmed_at TIMESTAMPTZ,
  created_at, updated_at, cred_updated_at TIMESTAMPTZ NOT NULL DEFAULT now(),
  UNIQUE (user_id, name), UNIQUE (id, user_id),
  CHECK (auth_kind = 'private_key' OR (cred_ciphertext IS NOT NULL AND ssh_key_id IS NULL))   -- 00990
);
CREATE UNIQUE INDEX at_projects_id_user ON at_projects (id, user_id);   -- 供下面的同属主外键

CREATE TABLE at_project_servers (           -- 项目选用的服务器；项目和服务器必须同一用户（两条复合外键保证）
  project_id, server_id, user_id TEXT NOT NULL, created_at,
  PRIMARY KEY (project_id, server_id),
  FOREIGN KEY (project_id, user_id) REFERENCES at_projects (id, user_id) ON DELETE CASCADE,
  FOREIGN KEY (server_id, user_id) REFERENCES at_remote_servers (id, user_id) ON DELETE CASCADE
);

CREATE TABLE at_ssh_keys (                  -- 00990（#163）：用户的 SSH 私钥，服务器按 ssh_key_id 选用
  id TEXT PRIMARY KEY,                      -- sk_…
  user_id TEXT NOT NULL REFERENCES at_users(id) ON DELETE CASCADE,
  name TEXT NOT NULL,                       -- 1–80 字，用户内唯一
  kind TEXT NOT NULL CHECK (kind IN ('ed25519','rsa','ecdsa')), bits INT NOT NULL DEFAULT 0,
  fingerprint TEXT NOT NULL,                -- SHA256:…，用户内唯一（同一把私钥只存一份）
  public_key TEXT NOT NULL,                 -- authorized_keys 一行
  cred_ciphertext, cred_nonce, wrapped_dek, dek_nonce BYTEA NOT NULL, kek_id TEXT NOT NULL,
                                            -- JSON {private_key}：无口令 OpenSSH PEM，AAD = credvault.SSHKeyAAD(user_id, id)，不绑主机
  has_passphrase BOOLEAN NOT NULL DEFAULT FALSE,   -- 上传的文件原来有口令（口令不保存）
  generated BOOLEAN NOT NULL DEFAULT FALSE,        -- 平台生成（私钥只在生成那次返回）
  created_at, updated_at
);

CREATE TABLE at_project_server_grants (     -- 能用这台服务器的岗位；没有行 = 谁都不能用
  project_id, server_id, role TEXT NOT NULL, created_at,
  PRIMARY KEY (project_id, server_id, role),
  FOREIGN KEY (project_id, server_id) REFERENCES at_project_servers ON DELETE CASCADE
);

CREATE TABLE at_ssh_certs (                 -- 签发过的会话证书（吊销与追溯）
  serial BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,   -- 证书序列号
  session_id TEXT NOT NULL, open_gen INT NOT NULL, node_id TEXT NOT NULL,   -- 不设外键，会话删了也能追溯
  project_id TEXT NOT NULL REFERENCES at_projects(id) ON DELETE CASCADE,
  thread_id TEXT, employee_id TEXT NOT NULL DEFAULT '', role TEXT NOT NULL,
  pubkey_fp TEXT NOT NULL,                  -- 会话临时公钥的 SHA256:…
  principals TEXT[] NOT NULL,               -- 证书里的服务器名
  ca_id TEXT NOT NULL DEFAULT '',           -- 哪把会话 CA 签的（CA 轮换用）
  valid_after, valid_before TIMESTAMPTZ NOT NULL,
  revoked_at TIMESTAMPTZ, revoke_reason TEXT NOT NULL DEFAULT '',   -- session_closed | gen_advanced | server_removed | server_renamed | grant_removed …
  created_at
);  -- 索引：(session_id)、(project_id) WHERE revoked_at IS NULL；(valid_before)

CREATE TABLE at_ssh_audit (                 -- 网关审计，一行一个事件，保留 365 天
  id BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY, created_at,
  user_id TEXT NOT NULL REFERENCES at_users(id) ON DELETE CASCADE,
  project_id, thread_id, session_id, employee_id, employee（名字快照）, role, node_id,
  server_id, server_name（名字快照）TEXT NOT NULL DEFAULT '',   -- 不设外键：项目、服务器、会话删了审计还在
  cert_serial BIGINT, conn_id TEXT NOT NULL DEFAULT '',          -- 同一连接的多行共用 conn_id
  kind TEXT NOT NULL CHECK (kind IN ('connect','disconnect','exec','shell','subsystem','forward','denied','auth_fail','host_key_mismatch','test')),
  command TEXT NOT NULL DEFAULT '', command_truncated BOOLEAN NOT NULL DEFAULT FALSE,   -- 脱敏后，最多 8 KB
  exit_code INT, duration_ms BIGINT, bytes_in BIGINT NOT NULL DEFAULT 0, bytes_out BIGINT NOT NULL DEFAULT 0,
  reason TEXT NOT NULL DEFAULT '', detail JSONB NOT NULL DEFAULT '{}'
);  -- 索引：(project_id, created_at DESC)、(server_id, created_at DESC)、(user_id, created_at DESC)、(created_at)
```

- **凭证**（`server/internal/credvault`，remote-servers.md §11.1 方案 B）：每条凭证一把随机 32 字节 DEK，AES-256-GCM 加密明文；DEK 再用 KEK 以 AES-256-GCM 包裹。KEK = `HKDF-SHA256(AGENT_TEAMS_SECRET_KEYS 的每一把, info="agent-teams/remote-cred-kek/v1")`，第一把加密、全部可解。AAD = `credvault.ServerAAD(user_id, id, auth_kind, host, port, username)`（各字段带长度前缀），所以密文挪到别的行、或这几项被改过（哪怕直接改库）就解不开；改这几项必须同时重新录入凭证（`store.UpdateRemoteServer` 不带新凭证时返回 `ErrCredentialRequired`），改 host、port 或跳板（`via_server_id`）还会清掉已确认的 host key；跳板不进 AAD，但改它同样要求重填行内凭证。跳板只有一跳、必须是同一用户的服务器，规则在 `store.checkJump`（remote-servers.md §5.9）。没有接口能读回明文，只能替换。`atctl admin reseal` 只重新包裹 DEK（`credvault.Vault.Rewrap`，密文不动），并用新 KEK 重算 host key MAC。
- **网关自己的密钥**：`at_settings.ssh_session_ca`（会话 CA，给会话签用户证书）和 `at_settings.ssh_gateway_host_key`（网关 host key），值是 `credvault.SealedKey = {id, public_key, fingerprint, sealed, created_at}`，私钥（OpenSSH PEM）按同一方案密封，AAD = `credvault.SettingAAD(键名)`。第一次用到时 `credvault.EnsureKey` 自动生成（Ed25519，`INSERT … ON CONFLICT DO NOTHING`，多副本并发也只留一把），reseal 一并重新包裹。
- **授权**：任何岗位都能被授权（#125 起；之前统筹、组长、只读岗位不能）——`store.GrantableRoles` 只拒绝项目里（岗位副本，没有就用模板）不存在的岗位；查授权时（`store.SessionServers`、`store.SessionServerGrant`）只看会话是否结束和岗位的授权，关闭或崩溃的会话一律没有。只读会话的 Bash 白名单里没有 `ssh`，只用平台工具的会话没有 Bash。授权按岗位名，换了名字的岗位要重新授权。
- **吊销**：服务器删除或改名、从项目移除、岗位授权取消时，store 在同一事务里把相关证书标 `revoked_at` 并返回序列号（网关据此断开连接）；会话关闭、`open_gen` 前进由会话生命周期调 `RevokeSessionCerts` / `RevokeOldGenCerts`。
- **清理**：每日清理（`atctl serve` 的 `maintain` → `store.PruneSSH`）删 365 天前的审计行和过期超过 30 天的证书。审计不分区（量小）；删除用户时级联删除。

### 2.15 对象存储（00460、00470，#58）

附件和共享文件的字节放在 S3 兼容的对象存储（生产是 RustFS，`AGENT_TEAMS_S3_*`），库里只留元数据。对象 key：
附件 `projects/<pid>/attachments/<id>`（没有项目时 `users/<uid>/attachments/<id>`，归到项目后 key 不变），
共享文件 `projects/<pid>/shared/<object_id>`；文件名不进 key。

```sql
-- 00460
ALTER TABLE at_attachments
    ALTER COLUMN data DROP NOT NULL, ALTER COLUMN sha256 DROP NOT NULL,
    ADD COLUMN storage_key TEXT,                 -- NULL = 字节还在 data（#58 之前的行）
    ADD COLUMN state TEXT NOT NULL DEFAULT 'ready' CHECK (state IN ('uploading','ready','failed','expired')),
    ADD COLUMN upload_id TEXT,                   -- 分片上传进行中的 S3 upload id
    ADD COLUMN expires_at TIMESTAMPTZ NOT NULL DEFAULT now() + interval '24 hours';  -- 保留期，每次使用顺延
ALTER TABLE at_shared_files
    ALTER COLUMN data DROP NOT NULL, ALTER COLUMN sha256 DROP NOT NULL,
    ADD COLUMN storage_key TEXT, ADD COLUMN object_id TEXT, ADD COLUMN declared_sha256 TEXT,
    ADD COLUMN state TEXT NOT NULL DEFAULT 'ready' CHECK (state IN ('ready','failed'));
CREATE TABLE at_shared_uploads (            -- 进行中的共享文件上传（浏览器分片，或节点的单个预签名 PUT）：完成前读者看到的还是旧文件
    id TEXT PRIMARY KEY,                    -- up_…
    project_id TEXT NOT NULL REFERENCES at_projects(id) ON DELETE CASCADE,
    path TEXT NOT NULL, object_id TEXT NOT NULL, storage_key TEXT NOT NULL,
    s3_upload_id TEXT,                      -- NULL = 节点的单个 PUT
    size BIGINT NOT NULL, content_type TEXT NOT NULL, declared_sha256 TEXT,
    overwrite BOOLEAN NOT NULL DEFAULT false, uploaded_by TEXT NOT NULL,
    uploader_id TEXT REFERENCES at_employees(id) ON DELETE SET NULL,
    uploader_thread_id TEXT REFERENCES at_threads(id) ON DELETE SET NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now());
ALTER TABLE at_tasks ADD COLUMN attachments JSONB NOT NULL DEFAULT '[]';   -- assign_task 带的附件（只读历史，#119 起 run 的附件在 at_agent_runs.attachments）
CREATE TABLE at_blob_deletions (            -- 待删对象：删行的事务提交后由 blobgc 删，失败退避重试
    key TEXT PRIMARY KEY, prefix BOOLEAN NOT NULL DEFAULT false,            -- prefix = 删整个前缀（删项目）
    attempts INT NOT NULL DEFAULT 0, last_error TEXT,
    next_at TIMESTAMPTZ NOT NULL DEFAULT now(), created_at TIMESTAMPTZ NOT NULL DEFAULT now());
-- 00470
ALTER TABLE at_attachments ALTER COLUMN project_id DROP NOT NULL;          -- 新建普通会话前上传的附件
ALTER TABLE at_threads ADD COLUMN brief_attachments JSONB NOT NULL DEFAULT '[]';           -- 会话第一条消息带的附件
ALTER TABLE at_deliverable_comments ADD COLUMN attachments JSONB NOT NULL DEFAULT '[]';    -- 批注带的附件
```

- **blobgc**（`server/internal/blobgc`，`scheduler.RunAsLeader` 每分钟一轮，多副本只有一个在跑）：处理删除队列（还被某行引用的 key 不删）；
  流式补算 sha256（附件；共享文件和 `declared_sha256` 不符时标 `failed`）；abort 超过 24 小时没完成的分片上传和库里没有记录的孤儿分片；
  把过了 `expires_at` 的附件标成 `expired`、清掉 `data` 和 `storage_key`、对象进删除队列（行保留，消息显示“已过期”）；
  把过了 `transcript_expires_at` 的 run 对话归档两列置空、对象进删除队列（`at_agent_runs.transcript_key` 也算引用）。
- **预留**：写对象之前先在独立连接里插一行 `next_at = now() + 1h` 的删除记录（`blobgc.Reserve`），写对象的事务回滚时对象也会被清掉；提交了就因为有引用而保留。
  节点单个 PUT 的上传被拒或取消时对象立即删除，并用 `blobgc.RedeleteLater` 在 1 小时后（PUT 地址 30 分钟有效）再删一次，防止重放 PUT 留下孤儿对象。
- **删讨论串**：它的 run 随讨论串级联删除，删之前把这些 run 的 `transcript_key` 放进删除队列。
- **删项目**：同一事务里 `EnqueuePrefix('projects/<pid>/')`（必须在删行之前），没有项目的附件按 `users/` key 单独清理。
- **存量迁移**：`atctl storage migrate | verify | purge-data | restore`（`server/internal/blobmigrate`），见 `attachments-rollout.md` §6。
  存量附件在迁移时 `expires_at` = 部署时刻 + 24h（用户确认一视同仁），没被再次使用的会过期删除。
- **Down**：00470 删掉还没归属项目的附件；00460 先删 `expired` 的附件行和没传完的上传，还有 `data` 为空的行就报错（先 `atctl storage restore`）。

### 2.16 子代理 run（00800、00810，#119）

组长每次 `spawn_agent` 建一行，契约和字段含义见 [subagents.md](subagents.md) §2。

```sql
CREATE TABLE at_agent_runs (
  id            TEXT PRIMARY KEY,                -- ar_…
  thread_id / project_id / user_id,              -- 每个读函数都带 user_id
  handle        TEXT NOT NULL,                   -- 讨论串内 a<n>，UNIQUE (thread_id, handle)
  parent_kind   TEXT NOT NULL DEFAULT 'lead',  parent_id TEXT,   -- 组长员工 id
  def_kind      TEXT NOT NULL,                   -- employee | role
  def_name      TEXT NOT NULL,                   -- 定义名（只引用，不占用）
  spec          JSONB NOT NULL,                  -- RunSpec：岗位快照 + runtime / agent_id / model / node_id，spawn 时冻结
  node_id, session_id,                           -- 当前所在节点和会话（续接、迁移后更新）
  title, instruction, inputs JSONB, attachments JSONB, repos JSONB,   -- 原始指令（handoff 重开用）
  read_only     BOOLEAN NOT NULL DEFAULT FALSE,
  branch        TEXT NOT NULL DEFAULT '',        -- thread/<no>/agent/a<n>；只读 run 为空
  status        TEXT NOT NULL DEFAULT 'queued',  -- queued | starting | running | interrupted | completed | failed | cancelled | timed_out
  queue_reason, progress, error_kind,            -- 排队原因、report_progress、失败原因
  result        JSONB,                           -- AgentResult：summary、status、commits、checks…
  delivered_at  TIMESTAMPTZ,                     -- 结果已作为消息落库给组长
  output_schema JSONB, group_tag TEXT, wait_id TEXT,
  timeout_min   INT NOT NULL DEFAULT 120, timeout_at, warned_at, attempts INT,
  usage JSONB, created_at, started_at, finished_at, updated_at,
  transcript_key        TEXT,                    -- 01000（#165）：对话归档 projects/<pid>/runs/<id>/entries.jsonl.gz（节点上传，protocol.md §4.13）
  transcript_expires_at TIMESTAMPTZ              -- 归档保留到（上传时 + 30 天）；过期 blobgc 删对象并把两列置空
);
-- at_agent_runs_active：未结束的 run（名额计数、排队顺序、finish 检查）
-- at_agent_runs_undelivered：已终态但结果还没投递的 run（补投）
-- at_agent_runs_transcript_expiry：有归档的 run 按过期时间（blobgc）
```

run 的对话（发给它的消息、思考、工具调用）不进 PostgreSQL（#165）：运行中由节点实时流给网页，run 进入终态时控制台发 `session.archive`（排在关会话的 `session.close` 之前），节点把条目写成 gzip JSONL 上传（`PUT /nodes/runs/{run_id}/transcript`），保留 30 天。详情的 `entries` 读归档，没有归档就从指令、消息、活动和结果拼。00910 的 `at_agent_run_entries` 已由 01000 删除。

## 3. 从 v1 表的映射（历史）

切换时 v1 的表原地扩展成 v2 的表；下表是当时的处理。`00120_drop_v1` 之后，v1 独有的表和列、v1 的旧对话都已删除。

| v1 表 | v2 处理 | 时机 | 说明 |
| --- | --- | --- | --- |
| `at_users` | 原表 + 新列；`role` 搬到 `casbin_rule` 后删除（00110），`platform_version` 删除（00120） | P1 / P6 后 | Go 用 `golang.org/x/crypto/scrypt` 校验 `scrypt$N$r$p$salt$digest`（urlsafe base64 无填充），新密码同格式写入，v1 也能校验 |
| `at_sessions` | 原表 + 新列 | P1 | cookie 名 `agent_teams_session` 不变，`sha256(token)` 查找不变 → 切换无需重新登录 |
| `at_settings` | 原表 | P1 | `platform`、`github_app` 键格式不变；`github_app.client_secret`/`pem` 用 Go 的 Fernet 解封（key = `urlsafe_b64(sha256(AGENT_TEAMS_SECRET_KEY))`） |
| `at_nodes` | 原表 + 新列 | P1/P2 | `token_hash` 不变 → 旧令牌继续有效；`max_runs`（hello 里）→ `max_active_sessions` 初值 |
| `at_git_connections` | 原表 + 新列 | P1 | PAT 密文 Fernet 不变；App 连接只用 `installation_id` |
| `at_projects` | 原表 + 新列 | P3 | 默认值即旧行为（worktree、需验收）；`repo`/`branch`/`git_connection_id` 由 00070 搬进 `at_project_repos`，00120 删除 |
| `at_teams` | 已删除（00120） | — | 岗位模板只在 `at_roles`；第一次读模板时建默认团队，不再从 v1 YAML 转换 |
| `at_conversations` | 原表 + `kind`（P1）+ `updated_at`（P3） | P1/P3 | v1 的对话（`kind='chat'`）连同消息、任务、提问、留言在 00120 删除；`history`、`plan` 列也删掉；`kind` 只能是 `coordinator`/`thread`，没有默认值 |
| `at_messages` | 原表 + 新列 | P3 | 旧数据 `author=''`：role leader → 显示为“负责人” |
| `at_tasks` | 原表 + 新列 | P3 | `output`（v1 结果文本）在 00120 并入空的 `summary` 后删除 |
| `at_questions` | 原表 + 新列 | P3 | 旧 approval 的 `detail{tool_name,input}` 与 v2 相同；切换时该用户 open 的阻塞型提问标 `cancelled` |
| `at_mail` | 原表不变 | — | |
| （无） | `at_threads`、`at_main_tasks`、`at_employees`、`at_agent_sessions`、`at_tool_calls`、`at_usage`、`at_permission_rules`、`at_merge_queue`、`at_ci_runs`、`at_deliverables`、`at_project_memory`、`at_events`、`at_status_events`、`at_employee_status`、`at_office_layouts`、`at_node_commands`、`at_node_logs`、`at_audit_log`、`at_thread_nodes` | P3–P5 | 新增 |

### 3.1 goose 迁移顺序

1. `00001_v1_baseline.sql`：v1 全部 DDL 的幂等版本（`CREATE TABLE IF NOT EXISTS`、`ADD COLUMN IF NOT EXISTS`），对生产是空操作；新环境靠它建出 v1 结构。
2. `00002_accounts_ext.sql`（P1）：`at_users`/`at_sessions`/`at_nodes`/`at_git_connections` 新列（含 `at_users.platform_version`）、`at_conversations.kind`、`at_audit_log`。**部署前提**：v1 防护补丁已在生产运行。
3. `00003_nodes_protocol.sql`（P2）：`at_node_commands`、`at_node_logs`。
4. `00010_threads.sql`（P3，**v1 防护补丁上线之前禁止执行**：`atctl migrate` 检查 `at_settings.platform.legacy_guard >= 1`，由补丁后的 Python 启动时写入，不满足则拒绝）：项目/对话/消息/任务/提问的新列，`at_roles`、`at_threads`、`at_main_tasks`、`at_employees`、`at_agent_sessions`、`at_tool_calls`、`at_usage`、`at_permission_rules`、`at_events`（含首批分区）、`at_status_events`、`at_employee_status`。
5. `00020_delivery.sql`（P4）：`at_merge_queue`、`at_ci_runs`、`at_deliverables`、`at_project_memory`、`at_thread_nodes`。
6. `00030_office.sql`（P5）：`at_office_layouts`、`at_projects.office_layout`。
   `00050_node_job_index.sql`：`at_node_commands` 的作业索引。`00060_design_skills.sql`：`at_roles.skills`、`at_skills`、`at_deliverable_files`、`at_upload_chunks`、`at_deliverable_comments`（architecture.md §6.5）。`00180_deliverable_publisher.sql`：`at_deliverable_files.publisher_id`（谁发布了每一版，任何员工都可以发布下一版）。`00190_pr_not_deliverable.sql`：PR 不再是交付物——加 `at_thread_repos.pr_opened_at`，用同讨论串、同链接的 `kind = 'pr'` 交付物的 `created_at` 回填，再删掉所有 `pr` 交付物（文件、批注随外键级联删除）；Down 只删列，删掉的交付物回不来。`00210_user_models.sql`：去掉平台模型列表——把平台列表（`user_id IS NULL` 的行）复制给每个用户（同类型同 ID 已有的跳过，接在用户自己的行后面，保留顺序和显示名），再补上该用户的项目（`coordinator_model` / `thread_model`）、岗位、员工（`model`、`spec.model`）用到但列表里没有的模型 ID（只补符合模型 ID 格式的，不合法的跳过）；每人每种类型没有默认的，设成平台默认；校验每个用户都拿到了全部平台行和默认（不满足就 `RAISE EXCEPTION`，整个迁移回滚），然后删除平台行，`user_id` 改为 NOT NULL，默认改为每人每种类型唯一。不删用户数据；Down 恢复平台预置行（Opus 5.5）和旧索引，用户行保留但默认标记清掉。`00230_thread_codex_model.sql`：加 `at_projects.thread_codex_model`（Codex 组长和成员的项目指定，`''` = 跟随岗位）；组长只能用 Claude，把 `at_roles` 里 `tier = 'lead' AND runtime = 'codex'` 的行改成 `runtime = 'claude'`、`model = ''`（原值是 Codex 模型）；Down 只删列，改过的组长不还原（原值没有记录，Claude 组长在旧结构下也合法）。`00310_fixed_lead_models.sql`：统筹和组长固定用默认模型，清掉旧设置留下的数据——`at_roles` 里 `tier IN ('coordinator','lead')` 的 `model`（模板和项目副本）、`at_projects.coordinator_model`（列保留，API 仍返回 `''`）、`at_employees` 里统筹和组长的 `model`（/model 覆盖）和 `spec.model`（岗位快照）；成员不动。Down 什么也不做（清掉的值没有记录，`''` 在旧结构下也合法）。（00320 起这条规则作废：统筹和组长的岗位 `model`、项目 `coordinator_model` 重新可写可用，但 00310 清掉的值不会回来。）`00320_drop_user_models.sql`：删掉用户模型列表。删表前先回填“跟随我的默认”：把每个用户在 `at_models` 里各类型的默认（`is_default`），写进该用户 `model = ''` 的岗位（模板和项目副本，所有 tier，类型对得上）和 `spec.model` 为空或缺失的员工快照（按项目所有者，类型对得上）；Claude 默认就是内置的 `claude-opus-5-5` 时不写（空串本来就落到它，岗位继续跟随内置默认），Codex 默认总是写（Codex 内置为空）。然后 `DROP TABLE at_models`。Down 按 00210 之后的结构重建空表，回填不撤销。
7. `00120_drop_v1.sql`（v1 退役后）：删 v1 的旧对话（`kind` 不是 `coordinator`/`thread` 的 `at_conversations` 行，消息、任务、提问、留言随外键级联删除）；`at_conversations` 删 `history`、`plan`，`kind` 去掉默认值 `'chat'` 并加 `CHECK (kind IN ('coordinator','thread'))`；删 `at_teams`；`at_tasks.output` 并入空的 `summary` 后删除；删 `at_users.platform_version`；删 `at_projects.repo`/`branch`/`git_connection_id`。Down 是空操作（数据回不来，要用备份）。

`00110_casbin_rule.sql`（P6 后）：建 `casbin_rule`，每个用户按 `at_users.role` 写一行 `g, <id>, admin|user`，再删 `at_users.role`；Down 加回该列并按规则回填（§2.1）。

`00095_thread_lifecycle_images.sql`：`at_threads.archived_from`、`at_attachments`（§2.11）。

`00312_shared_files.sql`：`at_shared_files`（§2.13，项目共享文件）；Down 删表。

`00500_memory_in_folder.sql`：记忆进共享文件夹——`at_memory_files` 加 type / pending / file_mtime / file_size，存量行全标 pending（第一次同步写进文件夹）；新建 `at_user_memory_files`（用户记忆，随用户删除）和 `at_memory_touches`。Down 删掉它们。
`00510_fs_removals.sql`：新建 `at_fs_removals`（user_id, path 主键，attempts / error）——删项目时没删掉的卷内目录记在这里，共享文件夹巡检每分钟重试，删掉就去掉这行；随用户删除。Down 删表。
`00520_jobs.sql`：后台任务（都在 River 上运行，作业类型 job_run）——新建 `at_jobs`（每个任务一行：kind 为 builtin 内置（代码登记，不可删）或 added 系统添加（可删，目前没有）、paused、every_seconds 覆盖间隔或 cron + timezone 定时表达式、run_requested_at、上次运行的时间/结果/错误/副本、累计次数）和 `at_job_runs`（做了事、失败或手动的运行，每日维护清理 30 天前的）。Down 删两张表。
`00530_user_fs_object_store.sql`：共享文件夹改为对象存储直连（geesefs 挂载，不再用 JuiceFS）——清空 `at_user_fs`（旧的 JuiceFS 卷不再使用，巡检会重新开通），去掉 volume / meta_role 和 s3_access_key 的唯一约束，加 bucket、prefix（RustFS 每用户自己的 bucket 时为空，B2 为 `users/<id>/`，两者合起来唯一）和 read_only（B2 超出容量时密钥不能写）。Down 清空并恢复旧列。

`00460_blob_storage.sql`、`00470_attachments_unowned.sql`（#58）：附件和共享文件改存对象存储、附件保留期、进行中的共享文件上传、删除队列、任务 / 会话首条消息 / 批注带附件（§2.15）。两个一起上线，上线前 pg_dump（存量附件 24 小时未用即删除，见 `attachments-rollout.md`）。

`00360_node_runtimes.sql`：`at_node_runtimes`（§2.2，节点 CLI 状态）和 `at_session_holds`（§2.7，暂存的会话）；Down 删两张表。

`00990_ssh_keys.sql`（#163）：`at_ssh_keys`；`at_remote_servers` 加 `ssh_key_id`（`ON DELETE SET NULL`）、行内凭证列改为可空、加 CHECK（密码服务器必须有行内凭证且没有密钥）。旧服务器的私钥由后台任务 `ssh-key-migration` 迁进 `at_ssh_keys`（Go 代码，要主密钥）。Down 在还有只靠密钥的服务器时会失败（NOT NULL），只能在迁移任务跑之前用，之后要靠部署前的备份恢复：迁移任务跑过之后不能只回滚镜像（旧二进制对已迁移服务器报 `credential_unreadable`）。

`01020_server_via.sql`（#180）：`at_remote_servers` 加 `via_server_id`（跳板，remote-servers.md §5.9）和索引；`at_ssh_audit.kind` 加 `forward`。只加不改，旧镜像能在这个结构上运行，但会忽略跳板、直接连目标地址。Down 清掉有跳板的服务器的 host key 再删列；已有的 `forward` 行保留（约束 `NOT VALID`）。

`01000_agent_run_transcripts.sql`（#165）：删除 `at_agent_run_entries`（#141 起存的子代理对话条目，用户决定直接删，不迁移）；`at_agent_runs` 加 `transcript_key`、`transcript_expires_at`（对话归档的对象和保留期，§2.16）和部分索引 `at_agent_runs_transcript_expiry`。存量 run 两列为空，详情从指令、消息、活动和结果拼对话。Down 删两列和索引、按 00910 的结构重建空的 `at_agent_run_entries`（数据回不来）。

`00330_remote_servers.sql`：`at_remote_servers`、`at_project_servers`、`at_project_server_grants`、`at_ssh_certs`、`at_ssh_audit` 和唯一索引 `at_projects_id_user`（§2.14，远程服务器）；Down 删表、删索引，并删掉 `at_settings` 的 `ssh_session_ca`、`ssh_gateway_host_key`。

`00370_antigravity_runtime.sql`：第三种 agent 运行时 `antigravity`（Google Antigravity CLI，经 ACP 驱动，讨论串 #41）。只有 `at_roles` 还用 CHECK 限制 `runtime`（00010；`at_models` 的同类约束随 00320 删表消失），把 `at_roles_runtime_check` 放宽为 `claude`、`codex`、`antigravity`；`at_employees`、`at_agent_sessions`、`at_roles.runtimes` 本来不限。Down：岗位的 `runtimes` / `models` 去掉 antigravity，首个运行时是 antigravity 的岗位改用剩下的下一个（带上它在 `models` 里的模型，没有剩下的就是 Claude、`model = ''`），再还原旧约束；员工的 `runtime` 不动（旧代码把未知运行时当默认的 Claude）。

`00080_plugins.sql`：`at_roles.plugins`、`at_plugins`、`at_plugin_versions`（这三样在 00580 删除），`at_skills.user_id` 可为空（管理员内置技能）及其唯一索引（architecture.md §6.5）。

`00090_project_chrome.sql`：`at_projects.icon / coordinator_model / thread_model / thread_effort / auto_resume`、`at_rate_limit_waits`、`at_schedules`（§2.10）。

`00380_river_queue.sql`：River（riverqueue/river v0.51.2）自己的迁移 1–8 原样拷进来（每个版本单独执行，不在一个事务里），并写入 `river_migration`；升级 River 带来新迁移时要加新的 goose 迁移（`TestRiverMigrationsCurrent`）。`00390_schedule_targets.sql`：`at_schedules` 的 kind / run_at / target / thread_id / employee_id / task_id / created_by / ends_at / max_runs / run_count / status / ended_at，以及 `at_schedule_runs`（§2.10）。

`00070_project_repos.sql`：`at_project_repos`、`at_thread_repos`、`at_merge_queue.repo`、`at_tasks.pushed`；把每个项目的 repo/branch/git_connection_id 迁进去（基准分支写进 context），给已有讨论串和队列条目补上仓库（architecture.md §8.1）。

`00140_memory_files.sql`：`at_memory_files`；`at_project_memory` 的用户 / 统筹笔记合成 MEMORY.md（置顶在前），讨论串总结（来源 `#<no>`、`thread:<no>`）合成 `thread-summaries.md` 并在 MEMORY.md 里链接；删除 `at_project_memory`。Down 重建旧表，每个文件还原成一条笔记（MEMORY.md 置顶）。

`00610_role_agents.sql`：岗位的 agent 方案列表（#70）。`at_roles.agents` JSONB：每项 `{id, runtime, model, node_ids, enabled}`，同一种 runtime 可以出现多次（例如 A 节点的 Claude 用 opus、B 节点的 Claude 用 sonnet）；回填规则：每个 runtime（`runtimes`，空则 `[runtime]`）一项，`id` = runtime id，第一项的模型是 `model`，后面的取 `models->>runtime`，节点都是岗位的 `node_ids`，全部启用。`at_employees.agent_id TEXT NOT NULL DEFAULT ''`：员工最近一次会话用的方案，回填为员工的 `runtime`（和派生方案的 id 一致）；`''` 或岗位里已经没有的 id 按员工 runtime 取第一个启用的同 runtime 方案（`store.Role.Agent`）。00610 之前的员工快照（`spec` 里没有 `agents`）由 `store.Role.AgentList` 按同样的规则派生，不改写。旧字段 `runtime` / `runtimes` / `models` / `model` / `node_ids` 保留，保存时由启用的方案派生（`roles.Normalize`：runtime/model = 第一个启用方案，runtimes 每种一次，models = 后面每种 runtime 的第一个方案的模型，node_ids = 各方案节点的并集，有方案是“任意节点”时为空）；请求里没有 `agents` 时反过来用旧字段生成方案。调度见 §2.7 上方 `orchestrator.pickNode`：所有启用方案的 (方案, 节点) 组合按负载分统一比较。Down 删两列。

`00600_server_git_tokens.sql`：`at_server_git_tokens`，成员用 `server_git_access` 装到服务器上的临时 GitHub App 令牌（密封的令牌、服务器上的文件路径、到期时间、`cleaned_at`）；没有外键，令牌撤销前行一直在（`remote-servers.md` §10.5）。Down 删表。

`00620_workflow_defaults.sql`：流程的默认启用开关（`workflows.md`）。`at_workflows.is_default` 改名 `enabled_by_default`，已有行全部设 TRUE，列默认 TRUE，删掉“每人最多一个默认”的唯一索引 `at_workflows_default`；`at_projects` 加 `workflows_enabled` / `workflows_disabled`，旧的 `workflows` 转换后删掉：`{}` → 两列都空；含 `none` → `workflows_disabled` = 所有者的全部流程；选了 id → `workflows_disabled` = 所有者没选中的流程（已不存在的 id 丢弃）。Down 反向：全部生效 → `{}`，都不生效 → `{none}`，否则 → 生效的 id（按名称）；`enabled_by_default` 清成 FALSE、改回 `is_default` 并恢复唯一索引。

`00630_perf_indexes.sql`（#75）：讨论串视图逐个讨论串查询用的索引 `at_usage_thread`、`at_deliverables_thread`、`at_questions_thread_open`、`at_agent_sessions_thread`，并把 00040 的 `at_messages_msg_id` 重建成查询用得上的部分条件 `meta->>'msg_id' IS NOT NULL`（见各表）。Down 删新索引，`at_messages_msg_id` 恢复成 00040 的样子。

`00640_workflows_seeded.sql`（#76）：`at_users.workflows_seeded_at TIMESTAMPTZ`，内置的 4 套工作流程模板补建进用户流程库的时间。已有用户都是 NULL，第一次读流程库时补建（`workflows.Seed`）；只补一次，用户删掉的模板不会再冒出来。Down 删列。

`00650_project_title.sql`（#83）：`at_projects.title_source TEXT NOT NULL DEFAULT 'manual'`（manual / generated / truncated / fallback）和 `title_state TEXT NOT NULL DEFAULT 'idle'`（idle / pending / failed），都带 CHECK。会话标题的来源和标题模型的生成状态（`internal/titles`）；已有行都是 manual，不会被自动改名。Down 删两列。

`00660_drop_title_state.sql`（#83）：会话标题改为取员工回复里的第一个 # 标题，不再调标题模型：删 `at_projects.title_state` 和 `at_settings` 里的 `title_model` 配置（`title_source` 保留）。Down 把列加回来（全是 idle），删掉的标题模型配置不恢复。

`00670_project_sort_order.sql`（#88）：项目列表改成固定顺序，只有用户拖动才变：加 `at_projects.sort_order BIGINT NOT NULL DEFAULT 0`，回填为每个用户内按 `created_at DESC, id` 依次 0、1、2…（最新创建的在最前）。列表排序 `pinned DESC, sort_order, created_at DESC, id`，不再用 `updated_at`。Down 删列。

`01010_redesign.sql`（#175）：项目目标和里程碑、任务的目标 / 流程 / 交付方式、`at_feed`、观察员的检查和发现、通知的摘要和补发。每张表和列的含义、保留期见 [redesign.md](redesign.md) §1。

`01030_flow_delivery.sql`（#183）：交付方式只在流程图里设。`at_workflows.delivery = 'follow'` 改成该用户未归档项目里最严的 `merge_policy`（没有项目为 `pr`），列默认改为 `pr`；`at_threads.flows` 快照里的 `follow` 改成所属项目的 `merge_policy`。`at_projects.merge_policy` 停用但保留，CHECK 里也保留 `follow`，都是为了能只换镜像回滚到 2.2.3。`at_thread_repos` 加 `pr_head_sha`、`pr_head_seen_at`（可空，旧镜像不碰）。Down 退列默认、删这两列，不还原 `follow`。升级和回滚的检查见 [redesign.md](redesign.md) §5。

`01040_flow_ci.sql`（#188）：对 GitHub CI 的要求也只在流程图里设，由组长自己做，平台不执行。`at_workflows.ci`（checks / background / off，默认 checks）取该用户未归档项目里最严的；`at_workflows.no_delivery`（默认 false）= 流程没有交付步骤；`at_threads.flows` 快照补上 `ci` = 所属项目当时的值，已有的不覆盖。`at_projects.delivery` 里的 `ci`、`gates` 停用但保留，为了能只换镜像回滚到 2.2.4。Down 删掉这两列和快照里的 `ci`、`no_delivery`。

`01050_browsers.sql`（#191）：员工浏览器的 `at_browsers`、`at_browser_tabs`、`at_browser_sites`、`at_browser_left_profiles`，`at_projects` 的 `browser_default`、`browser_external_sealed`、`browser_external_at`，并给 member 岗位的 `skills` 加 `browser`（满 16 个的跳过）。含义和回滚见 [browser.md](browser.md) §3、§10。Down 删表删列，并从所有岗位去掉 `browser` 技能。

#119 删除了实时会议和独立执行组/汇总分支：`at_meetings`、`at_panels` 表，`at_tasks` 的 `meeting_id`、`task_group`、`target_branch`、`verdict` 列和 `kind=meeting` 的历史任务行都保留，代码不再读写；删表删列等用户另外点头。

`00680_task_agents_meetings.sql`（#93）：`at_tasks` 加 `agent`、`model`、`task_group`、`meeting_id`、`target_branch`、`verdict`（见上）；新表 `at_meetings`（会议：议题、主任务、`refs`/`dropped`/`wait_for`、参会者/执笔人/主持人/落地人、`state` waiting→gathering→open→closing→done/cancelled/timeout、时长/发言次数/开会前等待上限、`opened_at`/`deadline`/`last_said_at`、`result`、会审记录交付物 `record_id`，主键 `(conversation_id, id m<n>)`）和 `at_panels`（汇总分支：`branch`、`meeting_id`、吸收的 `groups`、`state` open/merged/dropped、远端分支建好的 `ready`、空吸收进度 `absorb` ''/pending/queued、`remote_err`、`attempts`，主键 `(conversation_id, branch)`）。设计见交付物 dl_01m8se9k7c6wp4q45kyr10yyjd（§2.1、§4.5、§5.2）。Down 删两张表和六列。

`at_meetings` / `at_panels` #119 起只读历史（会议机制已删除）。`at_meetings` 的取值约定（S3）：`participants` 一律存成 `[{spec, name, task_id, state, said}]`，`spec` 是发起时的写法（成员名或 `{"task":"tX"}`），就绪前 `name`、`task_id` 为空；`writer`/`host` 就绪前是原写法，就绪后是成员名（主持人也可以是 `"lead"`）。`deadline` 在 `gathering` 时是开会前等人的截止，开会后是会议截止。`result` 是 `MeetingResult`（结论、候选、底稿、采纳、合成方式、分歧，取消或超时的 `reason`，以及自动派出的 `landing_task`、`panel_branch`）。会议的提醒只发一次，靠 `at_messages.meta.meeting_note`（`<会议号>:gather|warn|closing|idle:<秒>`）去重。

`00700_role_builtin_tools.sql`（#96）：`at_roles.builtin_tools JSONB NOT NULL DEFAULT '{"mode":"all","tools":[]}'`，岗位写代码会话能用哪些 runtime 内置工具：`all` 全部（默认，真正全开）、`allow` 只开 `tools`、`deny` 除 `tools` 外全开；统筹和只读会话仍用固定工具集。随 `session.open.agent`（AgentSpec）下发给节点，节点按 runtime 翻译。已有行都是 all。Down 删列。

`00800_agent_runs.sql`（#119）：子代理 run 表 `at_agent_runs`（§2.16）；`at_agent_sessions.employee_id` 改可空、加 `run_id`，CHECK 保证两者恰好一个非空，`run_id` 上有未关闭唯一索引；`at_projects.agent_runs_per_thread INT DEFAULT 8`。

`00810_agent_run_waits.sql`（#119）：`at_agent_runs.wait_id`（所属的 wait_agents 集合）；`at_schedules.run_id`（run 自己设的定时唤醒，生效中时回合结束算等待、不交付）。

`00820_merge_branch.sql`（#119）：`at_merge_queue.handle`（讨论串内 `mg<n>`，merge_branch 一次合并的各仓库行共用）和 `target_branch`（'' = 讨论串分支）。

`00830`（#119，删除旧任务机制）：部署时把未完成的旧任务一律置 `cancelled`，给每个受影响讨论串的组长写一条平台消息（任务机制已下线、请改用 spawn_agent）和待投标记，控制面启动后的一次性任务叫醒组长（[subagents.md](subagents.md) §10 块 6）。

`00870_role_platform_only.sql`（#125，去掉岗位的层级限制）：加 `at_roles.platform_only`；把原来隐含的行为落成显式配置——统筹岗位（模板和项目副本）`platform_only = true`、组长 `read_only = true`；员工的岗位副本（`at_employees.spec`）同样：统筹写 `platform_only: true`，组长写 `read_only: true`，但会话的员工（`spec.solo = true`，会写代码）不动；讨论串 `roles_snapshot` 里非 solo 的组长写 `read_only: true`。其它配置不动。Down 删列并去掉员工副本里的 `platform_only`，`read_only` 保留（组长原本就是只读）。

`00880_retire_project_staff.sql`（#127，删除项目编制）：项目级成员行（`tier = member AND thread_id IS NULL`，不含会话员工 `spec.solo = true`）`active = false`，行保留只读；它们没关的会话置 `closed`（`close_reason = employee_removed`，节点上报会话时 Reconcile 把节点上的进程关掉），这些会话 running/waiting 的工具调用置 `cancelled`。Down 不可逆（不知道迁移前哪些是 active），什么都不做。

`00910_agent_run_entries.sql`（#141）：子代理 run 的对话流表 `at_agent_run_entries`（§2.16）：派发指令、发给 run 的消息、思考、工具调用（含平台工具）、回复（最终回复与上一条相同时不重复记）和错误；GET 详情的 `entries` 读它，迁移前的 run 从指令、消息、活动和结果拼出来。01000（#165）已删除这张表。

`00940_project_agent_picks.sql`（#151）：`at_projects.coordinator_pick` / `lead_pick`（JSONB `{agent, model, effort}`，`store.AgentPick`），取代项目的模型覆盖（旧四列保留不读写，删数据等批准）。旧值：`coordinator_pick` = 统筹已有的 #143 切换（`pin_agent` 的方案 + `model` 列），否则用户统筹岗位（没有就是内置的：方案 `claude`）第一个启用方案 + `coordinator_model`（该方案 runtime 跑不了就换成第一个能跑的启用方案，都不行模型留空），effort 空；`lead_pick` = `thread_model` 非空时组长岗位第一个启用的 Claude 方案 + 它，否则 `thread_codex_model` 非空时第一个启用的 Codex 方案 + 它，找不到对应方案或都为空 = 自动（agent、model 空），effort = `thread_effort`。Codex 方案的 `lead_pick` 不带 effort（Codex 不接受岗位强度）。还没有切换过（没有 `pin_agent`）的统筹钉到它的 `coordinator_pick`（岗位模板里该方案的快照 + 模型），之后统筹总是按 pick 跑；读取统筹时（`EnsureCoordinator`）遇到没钉住的也会在项目锁下补钉，pick 已经不在岗位副本里就钉岗位第一个启用方案并把它写回 `coordinator_pick`（发 project 事件）。新讨论串的 `lead_pick` 失效（方案被删、模型跑不了）时组长走自动。不改岗位（`at_roles`）。Down 删两列（补的 pin 保留）。

`00950_reviewer_writable.sql`（#153）：审查员可写——`at_roles` 里 `role = 'reviewer'` 且 `read_only` 的行改为 `false`；描述和说明还是旧预设原文（"只读审查…"）的换成新预设的。不可逆（没记录原来哪些是只读）。

每个迁移的测试（`server/migrations/migrations_test.go`）：空库全量 up；在生产 v1 结构快照（`testdata/v1_schema.sql`）上 up，基线不改结构、账号/项目/节点/Git 连接保留、只有有意删除的 v1 元素消失；有数据搬迁的迁移各有一个先 `UpTo` 前一版、种数据、再 up（必要时 down）的测试。
