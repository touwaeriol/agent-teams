# 子代理（阶段 1）契约

讨论串 #119 · 方案见交付物 dl_01m92cdnjxmw72by1gxk8zbb4p v4（§4 工具、§5 数据模型、§7 可靠性、§11 阶段 1）。本文是 4 个并行开发块照着写代码的契约：接口签名、表结构、文件归属。和方案不一致的地方以本文为准（§10 列出修订）。

已提交（分支 thread/119/dev-5）：

| 内容 | 文件 |
|---|---|
| 迁移 | `server/migrations/00800_agent_runs.sql`（测试 `TestAgentRunsMigration`，`TestLatest` = 800） |
| 存储和状态机 | `server/internal/core/agent_runs.go`（测试 `agent_runs_test.go`） |
| run 的会话主体 | `core.AgentRun.Subject()`、`core.Employee.Run` / `IsRun()`、`LiveSession` / `LatestSession` / `SessionContextOf` 认得 run |
| 工具 schema | `protocol/schemas/tools/{agents,spawn_agent,get_agent,message_agent,cancel_agent,wait_agents,merge_branch,report_result}.json` + 生成的 Go/TS 类型 |
| 接口桩 | `server/internal/agentrun/agentrun.go`、`server/internal/orchestrator/runs.go` |
| 小工具 | `orchestrator.RunBranch`、`PathsOf` 的 run 分支、`core.EventAgent`、`SystemEventRef.Agent`、`core.EvAgentRun`、`store.Project.Subagents/AgentRunsPerThread` |

## 1. 核心概念

- **定义**：员工（`dev-3`）或岗位（`dev`），即 spawn_agent 的 `agent` 参数。只读取，不占用，不建员工行。
- **run**：`at_agent_runs` 一行。每次 spawn_agent 新建一个，同一定义可以并发多个。会话、投递、凭证、worktree、分支都按 run 绑定。
- **Subject（主体）**：`run.Subject()` 返回一个**只在内存里**的 `core.Employee`：`ID` = run id（`ar_…`），`Name` = handle（`a3`），`Tier` = `member`，`ThreadID` = run 的讨论串（所以 `WorkThreadID()` 就是它的讨论串，`ProjectMember()` 为假），`Spec` = spawn 时的岗位快照（`ReadOnly` = run.read_only），`Runtime / AgentID / Model / NodeID` 取自快照，`Run` 指回这条 run。
  - 员工 id 是 `em_…`，run id 是 `ar_…`，两者不会撞，所以所有"按员工 id 查会话"的地方传 Subject 的 ID 也能查到（`LiveSession`、`LatestSession` 已改成 `employee_id = ? OR run_id = ?`）。
  - **规则**：会读写 `at_employees` / `at_employee_status` / `at_session_holds` / `at_session_moves` / `at_rate_limit_waits` 这类以员工 id 为主键、有外键的表时，先判 `e.IsRun()`，走 run 自己的分支或者直接跳过。其余只用 `e.Spec / e.Runtime / e.Name / e.ProjectID / e.WorkThreadID()` 的代码不用改。
- 会话行：`at_agent_sessions.employee_id` 改成可空，新增 `run_id`，CHECK 保证两者恰好一个非空；`run_id` 上有"未关闭唯一"的部分索引（一个 run 同时只有一个活会话）。`core.NewSession.RunID` 已加，`InsertSession` 对空 `EmployeeID` 写 NULL。`AgentSession.EmployeeID` 保持 `string`（run 的会话读出来是 `""`），新增 `RunID *string`。**直接用 `store.QueryRow(...).Scan(&string)` 读 `employee_id` 的地方要改成 COALESCE**（见 §3 清单）。

## 2. 数据模型（00800）

`at_agent_runs`（`core.AgentRun`）：

| 列 | 说明 |
|---|---|
| id | `ar_<ulid>` |
| thread_id / project_id / user_id | 每个读函数都带 user_id |
| handle | 讨论串内 `a<n>`，`(thread_id, handle)` 唯一；由 `nextLocalIDIn` 分配（`nextLocalID` 的通用版，同样用 advisory lock） |
| parent_kind / parent_id | `lead` / 组长员工 id（嵌套阶段 2 以后再说） |
| def_kind / def_name | `employee` 或 `role` / 名字（只是引用） |
| spec | `core.RunSpec`：`{role: store.Role, runtime, agent_id, model, node_id}`，spawn 时冻结 |
| node_id / session_id | 当前所在节点和会话（续接、迁移后更新） |
| title / instruction / inputs / attachments | 原始指令（handoff 重开时用） |
| repos | `[]core.RunRepo{repo, base, base_sha}` |
| read_only | 只读：不建分支 |
| branch | `thread/<no>/agent/a<n>`（`orchestrator.RunBranch`），只读时为空 |
| status | 8 个状态，见下 |
| queue_reason | queued 的原因（"项目并发已满 6/6"、"额度"、"没有支持子代理的节点"…） |
| result | `protocol.AgentResult`；运行中被 report_result 写入的是"待交付结果"，回合结束时定稿 |
| delivered_at | 结果消息写进组长会话的时间；终态且为空 = 还要投递 |
| output_schema / group_tag / timeout_min / timeout_at / warned_at | 见工具 |
| attempts / error_kind / progress / usage | 平台重试次数、失败原因、最近 report_progress、用量汇总 |
| created_at / started_at / finished_at / updated_at | |

索引：`at_agent_runs_active (project_id, thread_id, created_at) WHERE status 活跃`（并发计数和排队顺序），`at_agent_runs_undelivered (thread_id) WHERE delivered_at IS NULL AND 终态`（补投）。

项目开关（`at_projects`，和 pinned、merge_policy 一样是普通列）：`subagents BOOLEAN DEFAULT FALSE`，`agent_runs_per_thread INT DEFAULT 8`。`store.Project` 已读出这两列。**项目上限 = 项目编制合计**（`at_roles` 里各成员岗位 count 之和），不存列，由 agentrun 计算。

状态机（`core.runMoves`，`SetAgentRunStatus` 校验，非法迁移或状态已变返回 `core.ErrConflict`）：

```
queued      → starting | failed | cancelled
starting    → running | interrupted | queued(开会话时没节点，退回排队) | failed | cancelled | timed_out
running     → interrupted | completed | failed | cancelled | timed_out
interrupted → running | starting(换节点重开) | failed | cancelled | timed_out
completed   → running | starting(会话已关，message_agent 重开)
终态：completed failed cancelled timed_out（completed 可以被 message_agent 拉回）
```

`SetAgentRunStatus` 顺带：进入 starting/running 时 `started_at = COALESCE(started_at, now())`；进入终态写 `finished_at`；从终态回到活跃时清空 `finished_at`、`delivered_at`。可选写入 `RunChange{NodeID, SessionID, QueueReason, Result, ErrorKind, Progress, TimeoutAt, Attempt}`。

core 读写函数（都已实现并有测试）：

```go
func InsertAgentRun(ctx, tx *Tx, n NewAgentRun) (AgentRun, error)            // 分配 a<n>，状态 queued
func AgentRunByID(ctx, q DB, userID, id string) (AgentRun, error)
func AgentRunByHandle(ctx, q DB, userID, threadID, handle string) (AgentRun, error)
func LockAgentRun(ctx, tx *Tx, userID, id string) (AgentRun, error)          // FOR UPDATE
func ListAgentRuns(ctx, q DB, userID, threadID string, f RunFilter) ([]AgentRun, error)
func ActiveRunCounts(ctx, q DB, userID, projectID, threadID string) (project, thread int, err error)
func SetAgentRunStatus(ctx, tx *Tx, r AgentRun, to string, ch RunChange) (AgentRun, error)
func MarkAgentRunDelivered(ctx, tx *Tx, r AgentRun) error
func RunFinal(status string) bool; func RunCanMove(from, to string) bool
func (r AgentRun) Subject() Employee
```

需要别的查询（例如"按 project 列出排队中的 run"、"未投递的结果"）由用到的块自己加在 `core/agent_runs.go` 末尾，块 2 优先。

## 3. 会话层按 run 解耦清单（块 1）

做法：**run 走 Subject，尽量复用员工路径**。下表每处写"改法"；"无需改"表示 Subject 已经能用。行号按 develop 65f0dfcf。

### 3.1 必须先清掉的阻塞点

| 位置 | 现状 | 改法 |
|---|---|---|
| `nodegw/owner.go:107-122` checkSessionRow | `JOIN at_employees e … JOIN at_projects p ON p.id = e.project_id`，run 的会话会被当成 unknown_session，所有节点消息被拒 | 改 `LEFT JOIN at_employees e`、`LEFT JOIN at_agent_runs r ON r.id = a.run_id`、`JOIN at_projects p ON p.id = COALESCE(e.project_id, r.project_id)`，`name = COALESCE(e.name, r.handle)` |
| `node/src/git/jobs.ts:450-452` doPush | `employee` 含 `/` 就拒绝，`thread/<no>/agent/a<n>` 推不上去 | 允许 `employee` 匹配 `^agent/a[0-9]+$`（其余仍禁止 `/` 和 `..`）；同步改 `protocol/schemas/node/git.push.json` 的描述；hello `features` 加 `agent_runs`（`orchestrator.FeatureAgentRuns`） |
| 选节点 | 老守护进程推不了 run 分支 | 写分支的 run 只选 hello 带 `agent_runs` 的节点；只读 run 不限 |
| `core/sessions.go` liveSessionsJoined（:274）、`core/context.go:51-57` SessionPlaceOf、`orchestrator/inbound.go:218-222` closeEnded、`orchestrator/threads.go:561`、`store/remote_servers.go:654` sshSessionSelect、`store/nodes.go:114` NodeSessions、`orchapi/library.go:261`、`orchapi/threads.go:595`、`orchestrator/controls.go:856` | 内连接 `at_employees`，run 的会话被漏掉 | 改 LEFT JOIN + `COALESCE(e.project_id, r.project_id)`、名字用 `COALESCE(e.name, r.handle)`。sshSessionSelect：run 读 `r.spec->'role'->'read_only'` 和 run.read_only；会话可用服务器按 run 的定义岗位算 |
| `core/events.go:95` EmitStatus / `at_status_events.employee_id NOT NULL` | 状态事件按员工 | run 不写员工状态（见 3.4），不进这里 |

### 3.2 core

| 位置 | 改法 |
|---|---|
| `core/sessions.go` LiveSession / LatestSession | **已改**：`employee_id = ? OR run_id = ?` |
| `core/sessions.go` SessionContextOf | **已改**：会话有 run_id 时 `Employee = run.Subject()`、`OwnerID = run.UserID` |
| `core/sessions.go` NewSession / InsertSession | **已改**：`RunID`；`EmployeeID` 空写 NULL |
| `core/sessions.go:195` SessionTask、`:209/:221/:232` blocked 系列 | run 没有任务：`sc.Employee.IsRun()` 时返回 `ErrNotFound` / false（tier 是 member，必须显式判） |
| `core/sessions.go:254` SessionThread | 无需改（ThreadID 已设） |
| `core/sessions.go:316` LastContextWindow、`:334` LatestSessionDigest | 传 run id 即可（查询改成 `employee_id = ? OR run_id = ?` 同样写法） |
| `core/holds.go` HoldOf / HoldSession / DropHold（`at_session_holds` 主键 employee_id，有外键） | run 不用 hold：没有节点时 OpenRunSession 返回 `*NoNodeError`，run 留在 queued（排队由块 2 负责） |
| `core/employees.go:195/212/217` SetSpecNodes / SetEmployeeNode / SetCurrentThread | run 跳过；节点写在 `at_agent_runs.node_id`（SetAgentRunStatus 的 RunChange.NodeID） |
| `core/queue.go:31` CurrentTaskOf、`:72` WorkThreadOf | run：ErrNotFound / run.ThreadID |
| `core/model.go:22` Model(e, p) | 无需改（Subject.Model 是快照） |
| `core/staff.go:237` NodeCandidates | 无需改（Spec 快照里有节点约束） |

### 3.3 orchestrator

入口（桩已在 `orchestrator/runs.go`，块 1 实现）：

```go
const FeatureAgentRuns = "agent_runs"
type NoNodeError struct{ Reason string }                      // 没节点：调用方留在 queued
func (o *Orchestrator) OpenRunSession(ctx, tx *core.Tx, run core.AgentRun, first Delivery) (core.AgentSession, error)
func (o *Orchestrator) DeliverToRun(ctx, tx *core.Tx, run core.AgentRun, d Delivery) (core.Message, error)
func (o *Orchestrator) CloseRunSession(ctx, tx *core.Tx, run core.AgentRun, reason string) error
```

- `OpenRunSession`：`e := run.Subject()`；`loadRunEnv`（项目、讨论串、run.Repos 对应的仓库）→ `pickNode(e, project, …)`（Subject 直接能用；Bound = `{Agent: run.Spec.AgentID, Model: run.Spec.Model}`）→ 过滤 `agent_runs` 特性 → `openOn`（`PathsOf(e, thread)` 已支持 run：cwd `projects/<pid>/threads/<no>/agent/a<n>`，branch = run.Branch）→ `InsertSession{RunID: &run.ID, ThreadID: &thread.ID}` → `queuePrepare`：每个仓库 `git.prepare{cwd, branch: run.Branch, base: 该仓库的 base}`；只读 run 的 branch 为空，按 base 检出（复用审查员只读 worktree 的做法）。prepare 的 meta 写 `run_id`（`delivery.go:259` prepared 失败时按 run_id 通知组长，而不是 `EmployeeByID`）。
- `DeliverToRun`：建议实现为 `Deliver(ctx, tx, run.Subject(), d)`，并在 `Deliver` 开头加分支 `if e.IsRun() { return o.deliverRun(...) }`：跳过 `deliveryTarget`（MoveToThread、elsewhere 头）、`appendHeld`、`continuation` 里的交接摘要，直接 `recordDelivery`（conv = 讨论串，`meta.to = handle`，`meta.run_id`）→ `LiveSession(run.ID)` → 空闲送达 / 崩溃 reopen / 已关闭 OpenRunSession(resume = 上一个会话的 sdk_session_id)。这样 `restart.go` 的 `resumeCutTurn` 调 `Deliver(sc.Employee, …)` 时无需改（阶段 0 在改那个文件，块 1 不要动它的逻辑）。
- `CloseRunSession`：`Interrupt(run.Subject())` + `closeSession`。

逐处：

| 位置 | 改法 |
|---|---|
| `sessions.go:54` Deliver | 开头 `IsRun` 分支（上面） |
| `sessions.go:110/133/149/164/186/202/320/333/341/365` deliveryTarget、MoveToThread、atWork 等成员搬家逻辑 | run 不进入（由 Deliver 的分支保证） |
| `sessions.go:263` wake → status.Observe | run：跳过（见 3.4） |
| `sessions.go:281` continuation | run：有上一个会话就 resume，否则重开；不拼交接摘要 |
| `sessions.go:501` openSession | 员工路径不改；run 走 OpenRunSession |
| `sessions.go:538` openOn / `:655` placeEmployee | run：只写 `at_thread_nodes` 路径（cleanup 要用），不 SetEmployeeNode；节点写到 run 行 |
| `sessions.go:556/565` pinLocal / pinThread、`:954` workedHere、`:999` switchAgent、`:1014` moveResume | run 跳过（spec 固定，不切 agent） |
| `sessions.go:574` sessionEnv | 加 `run *core.AgentRun` 字段可选；`emp` 放 Subject |
| `sessions.go:671` queueOpen | Subject 可直接用；`systemAppend` 对 run 走块 3 的 `runGuide`（§7）；`grantMemoryFiles` 按 read_only；`o.touch(run.ID)` 跳过 |
| `sessions.go:1032` reopen / `:1070` handoff | Subject 可用；handoff 的摘要换成"原指令 + 先检查分支和工作区"；`SetEmployeeNode` 跳过 |
| `sessions.go:1156` resumedNote | run：不发 |
| `sessions.go:1169` closeSession → status.Forget | run 跳过 |
| `sessions.go:1190` Interrupt | 无需改（LiveSession 认 run id） |
| `nodepick.go:55` pickNode 等 | 无需改；`logPick` 用 e.Name = handle |
| `spec.go:49` PathsOf | **已改**（run 分支） |
| `spec.go:84` RunBranch | **已加** |
| `spec.go:108` platformTools | run：`flags = ["agent_run"]`，再按 `runTools` 白名单过滤（report_result、report_progress、push_branch、ask_lead、ask_user、publish_file、publish_deliverable、read_deliverable、list_deliverables、read_attachment、memory_list、memory_read、schedule_create/list/update/cancel、server_git_access），去掉 complete_task / get_task / request_review / assign_subtask / wait_task / end_meeting / send_message / read_messages / list_team。lead 的 `subagents` 标志由块 3 在项目开关打开时加（同一函数，块 1 写 run 分支，块 3 写 lead 分支，函数归块 1，块 3 发需求） |
| `spec.go:207` employeeRef | run：`Name = handle`、`Tier = member`、scope thread |
| `agentspec.go:66` profileOf | 无需改（Spec.ReadOnly 已按 run.read_only） |
| `anchor.go` heldTask / sendAnchor / openAnchor | run：无锚点（nil） |
| `inbound.go:17` HandleOpened、`:133` crashed、`:231` reconcileOne、`redeliver.go:57` ReopenInFlight | 把 `core.EmployeeByID(s.EmployeeID)` 换成一个 `subjectOf(ctx, q, s)`（run 会话返回 run.Subject()）。**inbound.go 的 reconcileOne 阶段 0 在改**：只替换这一行取主体的调用，别动周围逻辑，合并时以阶段 0 为准 |
| `inbound.go:106` HandleState → touch | run 跳过 status |
| `move.go:51` MoveOnLimit | run：返回 false（不迁移），由块 2 把 run 置 interrupted(error_kind quota) 并按 §7 处理 |
| `cards.go` RecordTodos / RecordPlan、`messages.go:294` RecordReply | run：不记卡片；最后一段回复交给块 2（见 §4 TurnEnded） |
| `restart.go` | **阶段 0 在改，不动**；靠 Deliver 的 IsRun 分支即可 |

### 3.4 其他包

| 位置 | 改法 | 归属 |
|---|---|---|
| `status/engine.go:80` Observe / `:167` write（EmployeeByID） | `Observe` 里 id 以 `ar_` 开头（或调用方先判 IsRun）就忽略；run 的状态就是 `at_agent_runs.status`，界面读 run 行 | 块 1 |
| `engine/router.go`（同一文件两块分函数改：块 1 只改 sessionEvent / applyEvent，块 2 改其余 run 分支）| — | — |
| `engine/router.go:156` sessionState（crash → Sched.SessionLost） | run：调 `Runs.SessionLost(run, "crashed")` | 块 2 |
| `engine/router.go:248` sessionEvent → Status.Observe | run 跳过 | 块 1 |
| `engine/router.go:270` applyEvent（ResumeBlocked、RecordTodos、RecordPlan） | run 跳过 | 块 1 |
| `engine/router.go:333` toolStarted（EmitActivity 用 sc.Employee.Name） | 无需改（actor = handle，界面按 actor 过滤 run 的活动） | — |
| `engine/router.go:356` turnEnded | run：`SetInTurn`、`recordUsage` 照旧，然后 `Runs.TurnEnded(ctx, tx, sc, verdict)`，**不进** `Sched.*`、`Approvals.ExpireDetached` 照旧、`timers.Waiting(run.ID)` 由 TurnEnded 自己判 | 块 2 |
| `engine/router.go:472` rateLimited → MoveOnLimit / timers.RecordLimit | run：`Runs.SessionLost(run, "quota")` | 块 2 |
| `engine/router.go:487` recordUsage | 无需改（project/thread 来自 Subject） | — |
| `engine/router.go:514` text | run：最后一段回复照 member 的 `keepTurnText` 存 KV（TurnEnded 取它做 summary） | 块 2 |
| `scheduler/*` 所有 `SessionContext` 钩子（TaskDelivered、TurnEnded、ResumeBlocked、SessionLost、Compacted、ContextReported、TurnFailed） | router 已分流，scheduler 不会收到 run；ContextReported 若仍被调用，`IsRun` 时直接 return | 块 1 |
| `approvals/approvals.go:98` insertCard | Subject 可用（Asker = handle）；`review.go:62` reviewerOf：run 一律路由给组长（`core.Lead(thread)`） | 块 1 |
| `approvals/restart.go` | Subject 可用，无需改 | — |
| `delivery/cred.go:231` sessionScope | 无需改（SessionContextOf 已认 run，ProjectID 来自 Subject，ScopeEmployee）；**不按 read_only 收窄令牌**（#55 F9 的既有约定） | — |
| `delivery/delivery.go:136` Push / pushRepo | Subject 可用（PathsOf、CheckoutCwd 已支持）；`GitPush.Employee = "agent/"+handle`（node 侧放行 §3.1），节点用 run.NodeID | 块 1 |
| `delivery/delivery.go:259` prepared 失败 | meta 有 `run_id` 时调 `Runs.SessionLost(run, "prepare_failed")` | 块 1（调用块 2 的函数） |
| `delivery/cleanup.go:186` | 讨论串结束删 `thread/<no>/agent/*` 分支和 `threads/<no>/agent/*` 目录 | 块 2 |
| `toolsvc/service.go:274` prepare / `:306` callThread | 无需改（Subject 不是 ProjectMember，WorkThreadID = run 的讨论串） | — |
| `toolsvc/service.go:317` unavailable | 加 `requires` 判断：`subagents`（项目开关）、`agent_run`（`c.emp().IsRun()`）；run 不在 `runTools` 白名单的工具拒绝 | 块 3 |
| `toolsvc/member.go:367/545` pushBranchDone（MemberBranch(t.No, Name)） | run 用 `run.Branch`；push 完成后把 head sha 记进 run（`Runs` 结果的 commits） | 块 3 |
| `sshgw/notify.go:16` SessionServers | 依赖 3.1 的 sshSessionSelect 修复 | 块 1 |
| `orchapi/office.go` 办公室 | 阶段 1 不显示 run（阶段 2 再做工位标签） | — |

### 3.5 node

- session.open 已带服务端算好的 `cwd`；分支和 worktree 由 `git.prepare{cwd, branch, base}` 下发，节点不按员工名算路径，**不需要改**。
- `employee.name` = handle 只用于 skills 目录（`<project>/<thread_no>/a<n>`）和 git 身份，可以直接用。
- 只需改 `git/jobs.ts` doPush 的分支校验（§3.1）和 hello 的 `agent_runs` 特性，各带 vitest。

## 4. agentrun 引擎（块 2）

包 `server/internal/agentrun`，桩在 `agentrun.go`，签名不改，块 2 填实现。接线：`engine/engine.go` 里 `e.Runs = agentrun.New(cs, e.Orch, log)`（块 2 加，可以按需要扩参数），并赋给 `e.Tools.Runs`（块 3 在 toolsvc.Service 上加 `Runs *agentrun.Engine` 字段）和 orchapi（块 4 用 `a.e.Runs`）。

```go
type Actor struct{ Kind, Name string }   // lead | user
var ErrDisabled, ErrUnknownAgent, ErrNoAgent, ErrFinal error

func (e *Engine) Spawn(ctx, tx, t core.Thread, lead core.Employee, in protocol.SpawnAgentInput) (protocol.SpawnAgentResult, error)
func (e *Engine) Get(ctx, q core.DB, t core.Thread, in protocol.GetAgentInput) (protocol.GetAgentResult, error)
func (e *Engine) Message(ctx, tx, t core.Thread, handle string, by Actor, text string, atts []core.AttachmentRef) (core.AgentRun, error)
func (e *Engine) Cancel(ctx, tx, t core.Thread, handle string, by Actor, reason string) (core.AgentRun, error)
func (e *Engine) Wait(ctx, tx, t core.Thread, in protocol.WaitAgentsInput) (protocol.WaitAgentsResult, error)
func (e *Engine) Report(ctx, tx, run core.AgentRun, in protocol.ReportResultInput) (protocol.ReportResultResult, error)
func (e *Engine) Progress(ctx, tx, run core.AgentRun, text string) error
func (e *Engine) TurnEnded(ctx, tx, sc core.SessionContext, verdict string) error   // TurnDone | TurnFailed | TurnCut
func (e *Engine) SessionLost(ctx, tx, run core.AgentRun, kind string) error         // crashed | node_lost | quota | prepare_failed
func (e *Engine) ThreadEnded(ctx, tx, t core.Thread) error
func (e *Engine) Blocker(ctx, q core.DB, t core.Thread) (string, error)
func (e *Engine) Kick(ctx context.Context, projectID string)
```

要点：

1. **Spawn**：项目 `Subagents` 为假 → `ErrDisabled`。`agent` 先按项目员工名找，再按岗位名找，都没有 → `ErrUnknownAgent`；`runtime_agent` 不在岗位 agents 里 → `ErrNoAgent`。快照 `RunSpec`；`repos` 默认讨论串全部仓库、base = 讨论串分支；base 写成 handle（`a17`）时换成那个 run 的分支。插入后：项目活跃数 < 编制合计 且 讨论串活跃数 < `AgentRunsPerThread` → `starting` + `orch.OpenRunSession`；`*NoNodeError` → 退回 `queued` 带原因（不报错）；否则 `queued` + 原因。同步返回 `SpawnAgentResult`。设置 `timeout_at = now + timeout_min` 并插入一个 River 定时任务（`InsertTx` + `ScheduledAt`，到点触发一次，不轮询）。
2. **首条消息**（brief）：`instruction` + `inputs`（files、deliverables、from_agents 的结果摘要和分支）+ 平台说明（你的分支、完成后 report_result、跑本地检查）。附件走 `Delivery.Attachments`。
3. **TurnEnded**：`TurnCut` 什么也不做；`TurnFailed` → `interrupted`，按 §7 重试一次（`attempts`），仍失败 → `failed(agent_failed)`；`TurnDone` 时如果 `timers.Waiting(run.ID)`、有阻塞卡片（ask_lead/ask_user 未答）或 resumable 工具调用 → 算等待中，不交付；否则定稿结果：summary 取 report_result，没调就取 KV 里的最后一段回复（截 4k）；`branch`；`commits` 取平台看到的推送 sha（回合结束先调 `delivery.Push`，推送完成回调里补 commits 再交付；没有改动 = unchanged）→ `completed` 或 report_result 的 `failed`。
4. **结果投递**（生命线，§5）：同一事务里 `SetAgentRunStatus(终态, Result)` + 插入给组长的消息 + `MarkAgentRunDelivered`；2 秒合批用 KV 记"待合批的 run id"，2 秒后的 River 任务（或 AfterCommit 延时）把同讨论串所有 `delivered_at IS NULL` 的终态 run 合成一条，经 `orch.Deliver(lead, …)` 送达；`Kick(projectID)` 放出排队的 run。
5. **Cancel / 超时 / 讨论串结束**：`orch.CloseRunSession` + 终态（cancelled / timed_out / cancelled+thread_ended），也走结果投递（讨论串结束时不投）。超时：到 `timeout_at` 先给组长发"a17 已运行 120 分钟"（写 `warned_at`），再排一个 `timeout_min/4` 后的任务，到点 `timed_out`。
6. **Blocker**：讨论串有活跃 run → `"sub-agents are still running: a1, a3"`；块 2 在 `delivery/finish.go` endBlocker 的"tasks are not finished"后面加一行调用（只加这一处）。finish 强制关闭（用户关闭讨论串）时调 `ThreadEnded`：块 2 在 `orchestrator/threads.go` 讨论串结束的那一处加调用（只加调用）。
7. **Kick**：控制面启动时、run 进入终态后、节点上线时（`engine/router.go:97` NodeOnline 里和现有的调度踢一下并列，块 2 加这一行）各调一次，不周期轮询。
8. River：超时和合批任务的 worker 通过 `jobs.Registry.Workers()` 注册；`engine/jobs.go` 只在需要列进 /admin/jobs 时加一行（块 2 独占这一行）。

## 5. 结果事件格式

- 文本（送给组长 runtime 的 `Delivery.Text`），每个 run 一段，合批时多段用空行分隔：

```
[Agent a17 · completed] 后端接口已完成：…（summary，最多 4k）
分支 thread/119/agent/a17 · touwaeriol/agent-teams abc1234 · 检查 2/2 通过 · 用 get_agent("a17") 看详情
```

  失败类：`[Agent a17 · failed] agent_failed：…`、`[Agent a17 · timed_out] 运行超过 120 分钟，已取消`、`[Agent a17 · cancelled] 用户取消：<原因>`。
- 存库（`Delivery.Record`）：`core.EventRecord(threadConv, text, core.SystemEvent{Type: core.EventAgent, Title: "[Agent a17 · completed] 标题", Status: "completed", Ref: &core.SystemEventRef{Agent: "a17"}}, meta)`，`meta.run_id` = run id（合批时 `meta.run_ids` = 数组，`meta.run_id` 取第一个），`meta.to` = 组长名。
- 先落库再投递：结果和消息行在同一事务；投递失败重试，消息行不会丢。组长掉线时消息留在 at_messages，重连由现有 inFlight 送达；补投扫描 `at_agent_runs_undelivered`。去重按 `meta.run_id`。
- SSE：每次 run 状态变化 `tx.Emit(ctx, projectID, &threadID, core.EvAgentRun, "", {"thread_id", "handle", "status", "run_id"})`，事件名 `agent_run`；结果消息本身走现有 `message` 事件。

## 6. 组长工具（块 3）

schema 已提交（`protocol/schemas/tools/*.json`，生成类型 `protocol.SpawnAgentInput / SpawnAgentResult / GetAgentInput / GetAgentResult / AgentListItem / AgentResult / MessageAgentInput / CancelAgentInput / WaitAgentsInput / MergeBranchInput / MergeBranchResult / ReportResultInput / ReportResultResult`）。

- 暴露：lead 工具的 `x-tool.requires = "subagents"`，`platformTools` 只在项目 `Subagents` 为真时给 lead 加 `subagents` 标志；`report_result` 是 member 工具、`requires = "agent_run"`，只给 run 的会话。开关打开时旧的任务工具照常保留（两套并存，阶段 2 才隐藏）。
- toolsvc 新文件 `toolsvc/agents.go`：每个工具一个 handler，调 `s.Runs.*`；`agentrun` 的错误映射成 `failText`（isError）。`report_result` / run 的 `report_progress` 调 `Runs.Report` / `Runs.Progress`。
- `merge_branch`：`Result.Later` 里执行（网络 IO 不进事务）。把 `delivery/mergeq.go:354` `directMerge(ctx, t, repo, entry core.MergeEntry)` 和它用到的 checkEntry、fastForward 拆出不依赖 `core.MergeEntry` 的版本 `delivery.MergeBranch(ctx, t core.Thread, src MergeSource) (protocol.MergeBranchResult, error)`，`MergeSource{Branch string; Repos []string; Into string}`；原队列路径改为调用拆出的函数，行为不变。多仓库：先全部试合并，任何一个冲突整体不动。合并后删除 run 分支（远端），记一条 `at_merge_queue`（状态 merged/conflict）作审计。CI 关卡模式（`ci_running`）阶段 2 再做，阶段 1 在 CI 关卡项目上返回 `failed` + 提示"项目开了 CI 关卡，阶段 1 暂不支持"。
- 提示词：`orchestrator/prompt.go` 的组长指南加"子代理"段（只在开关打开时）：同一回合起所有互不依赖的工作、指令自包含、结果以 `[Agent aN · status]` 到达不要轮询、看 checks 再 merge_branch、返工用 message_agent、复杂合并起合并子代理、有 run 在跑时不能 finish。run 的系统提示词 `runGuide`（约 1k 字）：你是一次性子代理、只做指令里的事、分支已建好、完成前跑相关本地检查、用 report_result 交付（含 checks）、需要等待时用 schedule_create 而不是空等。`systemAppend` 对 `e.IsRun()` 走 runGuide。

## 7. REST 和界面（块 4）

路由都在 `orchapi`（`huma.Register`），每条加 `policy.csv`（`p, user, …`），改完重新生成 `web/src/api/openapi.json` 和 `schema.d.ts`。

| 方法 路径 | 说明 | 请求 | 响应 |
|---|---|---|---|
| GET `/api/threads/{tid}/agents` | 讨论串的 run 列表（handle 顺序） | query `status`（可多值）、`group` | `{items: AgentRunView[]}` |
| GET `/api/threads/{tid}/agents/{handle}` | run 详情 | — | `AgentRunDetail` |
| POST `/api/threads/{tid}/agents/{handle}/message` | 用户给 run 发消息，作者是用户，同时抄送组长（"[用户 → a17] …"） | `{content: string(1..50000), attachments?: string[]}` | 202 `MessageView` |
| POST `/api/threads/{tid}/agents/{handle}/cancel` | 取消（ConfirmAction），通知组长 | `{reason?: string}` | 200 `AgentRunView` |
| PATCH `/api/projects/{pid}` | 项目开关：在现有 `ProjectUpdate` 上加 `subagents *bool`、`agent_runs_per_thread *int(1..50)`；`ProjectView` 加同名字段 | 现有 | 现有 |

```ts
AgentRunView {
  id, handle, title, def_kind: "employee"|"role", def_name, runtime, model, node_id, node_name,
  status: AgentRunStatus, queue_reason, group, branch, read_only, progress,
  session_id,               // 会话流用：GET /api/sessions/{sid}/stream（现有，SessionContextOf 已认 run）
  timeout_min, timeout_at, attempts, error_kind,
  created_at, started_at, finished_at
}
AgentRunDetail = AgentRunView & { instruction, repos: {repo, base, base_sha}[], inputs, result: AgentResult | null, output_tail: string }
```

- 会话流：复用现有 `GET /api/sessions/{sid}/stream`（实时增量）+ `GET /api/threads/{tid}/activity`（加可选 query `actor`，run 的活动 actor = handle）+ 详情里的 `output_tail`。不新建会话视图接口。
- 实时更新：项目 SSE 的 `agent_run` 事件（payload `{thread_id, handle, status, run_id}`）→ 失效列表和详情查询；结果消息走现有 `message`。
- 错误：`agentrun.ErrDisabled` 409、`ErrFinal` 409、`core.ErrNotFound` 404。handler 只解析、授权、映射错误，规则在 agentrun。
- 网页：新目录 `web/src/components/app/agents/`（`AgentsView.vue` 面板、`AgentCard.vue`、`agents.ts` 纯逻辑 + vitest：状态分组、时长、排序、徽标计数）。项目 `subagents` 为真时在讨论串详情里用子代理面板**替代**任务列表的位置（沿用 #116 的折叠位置），为假时一切照旧。卡片：状态点、handle、标题、定义 · runtime · 模型、节点、时长、进度、操作（查看输出 → 侧滑会话流；发消息 → 侧滑底部输入框；取消 → ConfirmAction）。移动端：底部抽屉，长按菜单放操作。系统事件 `type: "agent"` 在 `SystemEvent.vue` 里显示成可折叠的一行（点 handle 打开对应卡片）。
- 设置：项目设置页加"子代理（试用）"开关和"单讨论串上限"数字框。
- 文案都走 i18n（中英文）。

## 8. 分支和工作区

- 写分支的 run：`thread/<no>/agent/a<n>`，从 `repos[].base`（默认讨论串分支）建出；worktree `projects/<pid>/threads/<no>/agent/a<n>/<owner__name>`。
- 只读 run：不建分支，按 base 检出（detached），只读规格（Spec.ReadOnly = true → profile read_only）。
- 回合结束交付时平台推送 run 分支（`delivery.Push(run.Subject(), thread)`）；merge_branch 合并后删远端分支；讨论串结束 cleanup 删 `thread/<no>/agent/*` 和 `threads/<no>/agent/`。
- 节点：见 §3.5，只改 doPush 校验和 hello 特性。

## 9. 文件归属

一个文件只由一个块改；表里没列的文件谁要改先在讨论串里说。

| 块 | 独占文件 |
|---|---|
| 块 1 会话层按 run 解耦 | `orchestrator/runs.go`、`orchestrator/sessions.go`、`orchestrator/spec.go`（含 platformTools，块 3 的 lead 标志需求由块 1 写进去）、`orchestrator/nodepick.go`、`orchestrator/inbound.go`（只换取主体那一行）、`orchestrator/redeliver.go`、`orchestrator/move.go`、`orchestrator/anchor.go`、`orchestrator/cards.go`、`core/sessions.go`（3.2 剩余部分）、`core/context.go`、`core/holds.go`、`core/queue.go`、`status/*`、`approvals/*`、`nodegw/owner.go`、`store/remote_servers.go`、`store/nodes.go`、`orchapi/library.go` 的用量 SQL（只改 JOIN）、`delivery/delivery.go`（Push、prepared）、`engine/router.go` 的 sessionEvent / applyEvent 分支、`node/src/git/jobs.ts`、node hello 特性、`protocol/schemas/node/git.push.json` |
| 块 2 run 生命周期引擎 | `agentrun/*`（新包，全部）、`core/agent_runs.go`（追加查询）、`engine/engine.go`（接线 `e.Runs`）、`engine/jobs.go`（唯一归属）、`engine/router.go` 的 turnEnded / sessionState / rateLimited / text / NodeOnline 的 run 分支、`delivery/finish.go`（endBlocker 一行）、`delivery/cleanup.go`、`orchestrator/threads.go`（讨论串结束调 ThreadEnded 一行） |
| 块 3 组长工具和提示词 | `toolsvc/agents.go`（新）、`toolsvc/service.go`（Runs 字段、requires 判断）、`toolsvc/member.go`（run 的 push_branch）、`delivery/mergeq.go`（拆 directMerge）、`delivery/merge_branch.go`（新）、`orchestrator/prompt.go`（唯一归属：组长子代理段、runGuide）、`protocol/schemas/tools/*`（如需改 schema 描述，改完 `make gen-protocol`） |
| 块 4 界面 | `orchapi/agents.go`（新）、`orchapi/threads.go`（路由注册、activity 的 actor 参数、:595 讨论串用量 SQL 的 LEFT JOIN）、`httpapi/projects.go`（开关字段）、`httpapi/authz/policy.csv`（唯一归属）、`web/src/api/openapi.json` + `schema.d.ts`（唯一归属，最后统一生成）、`web/**`、`mobile/**`、i18n 文案（唯一归属） |

共享热点的唯一归属：`engine/engine.go`、`engine/jobs.go` → 块 2；`policy.csv`、`openapi.json`、i18n → 块 4；`orchestrator/prompt.go` → 块 3；`orchestrator/spec.go` → 块 1。项目里没有 `cmd/atctl/wire.go` 的改动需要（接线都在 `engine/engine.go`）。

和其他讨论串的边界：
- **删除 #93 会议的块**同时在删 `toolsvc/meeting*.go`、`scheduler/group|panel`、`core/meetings.go|panels.go`、web 会议界面、workflows 的 Meeting 步骤，并会改 `protocol/schemas/tools/common.json`、`test/schemas.test.mjs`、`examples/tools.json`。本契约不依赖会议代码；子代理的共享定义放在单独的 `agents.json`，测试列表里新工具单独占行，冲突只会是相邻行。
- **阶段 0（#118）**在改 `node` dispatcher/manager 的投递 drain、`orchestrator/inbound.go` reconcileOne、`orchestrator/restart.go`、`nodegw/upgrade.go`。本契约不动它们的逻辑：restart.go 一行不改（靠 Deliver 的 IsRun 分支），inbound.go 只换取主体那一行；迁移号 00770～00790 留给它。

## 10. 和方案 v4 的修订

1. get_agent 列表项的 `role` 改成 `def_kind` + `def_name`（run 的定义可以是员工也可以是岗位）。
2. 方案 §4.1 说"超出单讨论串上限（拒绝时）"报错；按用户 Q3 决定统一**排队**，不拒绝。
3. 方案 §5.1 的列补齐：`queue_reason`、`progress`、`timeout_min`、`updated_at`；`error_kind` 增加 `cancelled_by_user`（界面取消）。
4. 一次性分支保留 `thread/<no>/agent/a<n>`，需要节点放行（§3.1）并用 `agent_runs` 特性挑节点；方案没写这一点。
5. 状态机补了 `starting → queued`（开会话时没节点退回排队）和 `completed → starting`（会话已关时 message_agent 重开）。
6. 方案 §4.5 的 `ci_running`（CI 关卡异步合并）留到阶段 2，阶段 1 只做后台 CI 模式的同步合并。
