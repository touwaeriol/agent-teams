# 子代理（阶段 1）契约

**现状（2026-12-05）**：阶段 1 已**直接迁移**，没有项目开关，也不和任务机制并存：所有项目的组长只用子代理（`spawn_agent` 起 run，结果落库后以事件叫醒组长，`merge_branch` 合进讨论串分支），平台不审查。任务池、领取、依赖锁、审查关 / 决策关、合并队列循环、blocked、#93 会议、group/panel、#114 停滞提醒、共享成员切讨论串都已删除，`at_tasks` / `at_meetings` / `at_panels` / `at_merge_queue` 的旧数据只读保留。部署时迁移 00830 取消未完成的旧任务并通知组长。总体架构见 [architecture.md](architecture.md) §7、§8，表结构见 [data-model.md](data-model.md) §2.16，REST 见 [api.md](api.md) §3.3a。

讨论串 #119 · 方案见交付物 dl_01m92cdnjxmw72by1gxk8zbb4p（本文按 v4 写成，v5 起已同步；章节号按 v4：§4 工具、§5 数据模型、§7 可靠性、§11 阶段 1）。本文是并行开发块照着写代码的契约：接口签名、表结构、文件归属。和方案不一致的地方以本文为准（§11 列出修订）。

**范围（用户 2026-12-05 决定：不试用，直接迁移架构）**：没有项目开关，所有项目的组长直接用子代理；旧任务机制这次一起删（§10 块 5、块 6）。`at_tasks` / `at_meetings` / `at_panels` / `at_merge_queue` 表保留只读，供历史讨论串查看。成员不再有常驻会话：员工和岗位只是定义。**没有项目编制**（#127）：岗位没有人数，spawn 按成员岗位模板解析；项目级成员行（`thread_id IS NULL AND tier = member`）由迁移 00880 停用，只读保留历史（任务、会话、消息仍指向它们）。

已提交（分支 thread/119/dev-5）：

| 内容 | 文件 |
|---|---|
| 迁移 | `server/migrations/00800_agent_runs.sql`（测试 `TestAgentRunsMigration`，`TestLatest` = 800） |
| 存储和状态机 | `server/internal/core/agent_runs.go`（测试 `agent_runs_test.go`） |
| run 的会话主体 | `core.AgentRun.Subject()`、`core.Employee.Run` / `IsRun()`、`LiveSession` / `LatestSession` / `SessionContextOf` 认得 run |
| 工具 schema | `protocol/schemas/tools/{agents,spawn_agent,get_agent,message_agent,cancel_agent,wait_agents,merge_branch,report_result}.json` + 生成的 Go/TS 类型 |
| 接口桩 | `server/internal/agentrun/agentrun.go`、`server/internal/orchestrator/runs.go` |
| 小工具 | `orchestrator.RunBranch`、`PathsOf` 的 run 分支、`core.EventAgent`、`SystemEventRef.Agent`、`core.EvAgentRun`、`store.Project.AgentRunsPerThread` |

## 1. 核心概念

- **定义**：员工（`dev-3`）或岗位（`dev`），即 spawn_agent 的 `agent` 参数。只读取，不占用，不建员工行。
- **run**：`at_agent_runs` 一行。每次 spawn_agent 新建一个，同一定义可以并发多个。会话、投递、凭证、worktree、分支都按 run 绑定。
- **Subject（主体）**：`run.Subject()` 返回一个**只在内存里**的 `core.Employee`：`ID` = run id（`ar_…`），`Name` = handle（`a3`），`Tier` = `member`，`ThreadID` = run 的讨论串（所以 `WorkThreadID()` 就是它的讨论串，`ProjectMember()` 为假），`Spec` = spawn 时的岗位快照（原样，`ReadOnly` 是岗位自己的；#153 起 run.read_only 不再改它），`Runtime / AgentID / Model / NodeID` 取自快照，`Run` 指回这条 run。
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
| read_only | 没有自己的分支：worktree 检出同名本地分支，从不推送（`push_branch` 拒绝），不能被 merge_branch；会话能力仍按岗位（#153） |
| branch | `thread/<no>/agent/a<n>`（`orchestrator.RunBranch`），要合并的分支；只读时为空（本地检出的分支同名，但从不推送） |
| status | 8 个状态，见下 |
| queue_reason | queued 的原因（"项目并发已满 6/6"、"额度"、"没有支持子代理的节点"…） |
| result | `protocol.AgentResult`；运行中被 report_result 写入的是"待交付结果"，回合结束时定稿（没有待交付结果的回合结束不交付）；message_agent 续做时清空 |
| delivered_at | 结果消息写进组长会话的时间；终态且为空 = 还要投递 |
| output_schema / group_tag / timeout_min / timeout_at / warned_at | 见工具 |
| attempts / error_kind / progress / usage | 平台重试次数、失败原因、最近 report_progress、用量汇总 |
| created_at / started_at / finished_at / updated_at | |

两组状态（别混用）：

- **占名额** `core.RunBusy` = starting / running：`ActiveRunCounts` 和 Kick 判断并发只数它们，queued 不占名额。interrupted 只在讨论串暂停期间留着（回合被打断的续接在同一事务里回到 running / queued），也不占名额。
- **未结束** `core.RunOpen` = 占名额 + queued + interrupted：Blocker、ThreadEnded、`RunFinal` 用它。

**讨论串暂停**（`agentrun/pause.go`，`orchestrator.PauseRuns / ResumeRuns`）：`core.RunsHalted`（讨论串 paused，或恢复时没名额排成 queued）期间，Pause 打断 starting / running 的 run（session.interrupt `thread_paused`，会话保留）并置 interrupted：不占名额，回合结束不交付，SessionLost、超时、推送回调都跳过；排队的 run 不启动（`QueuedRuns` 跳过停住的讨论串）；发给 run 的消息（组长、用户、定时唤醒）照 in_turn 的规则扣住（`runHolds`）。讨论串回到 running 时，每个 interrupted 的 run 补发续接提示（`resumeNote`，会话没了就 resume 重开，没节点就排队），超时从这时重新计时，再 Kick 排队的；扣住的消息在续接回合结束时由 FlushRun 发出。恢复的 run 不再检查名额（暂停前已占过）。

索引：`at_agent_runs_active (project_id, thread_id, created_at) WHERE status 未结束`（计数和排队顺序），`at_agent_runs_undelivered (thread_id) WHERE delivered_at IS NULL AND 终态`（补投）。

项目设置（`at_projects`，和 pinned 一样是普通列）：`agent_runs_per_thread INT DEFAULT 8`（单讨论串同时占名额的 run 上限，超出的排队），`store.Project.AgentRunsPerThread` 已读出。没有子代理开关。没有项目级上限（#127 起删除编制）：并发只看讨论串上限和节点——每个 run 要有放得下的节点（节点 `max_active_sessions` 槽位、订阅额度），放不下就排队，节点槽位或额度恢复、节点设置修改、保存岗位时 Kick 排队的 run。

状态机（`core.runMoves`，`SetAgentRunStatus` 校验，非法迁移或状态已变返回 `core.ErrConflict`）：

```
queued      → starting | failed | cancelled
starting    → running | interrupted | queued(开会话时没节点，退回排队) | failed | cancelled | timed_out
running     → interrupted | completed | failed | cancelled | timed_out
interrupted → running | starting(换节点重开) | failed | cancelled | timed_out
completed   → running | starting(会话已关，message_agent 重开)
终态：completed failed cancelled timed_out（completed 可以被 message_agent 拉回）
```

`SetAgentRunStatus` 顺带：进入 starting/running 时 `started_at = COALESCE(started_at, now())`；进入终态写 `finished_at`；回到 queued 时清空 `timeout_at`（超时从进入 starting 起算，排队时间不算，所以 queued 不会超时、状态机里也没有 queued → timed_out）；从终态回到活跃时清空 `finished_at`、`delivered_at`。可选写入 `RunChange{NodeID, SessionID, QueueReason, Result, ErrorKind, Progress, TimeoutAt, Attempt}`。

core 读写函数（都已实现并有测试）：

```go
func InsertAgentRun(ctx, tx *Tx, n NewAgentRun) (AgentRun, error)            // 分配 a<n>，状态 queued
func AgentRunByID(ctx, q DB, userID, id string) (AgentRun, error)
func AgentRunByHandle(ctx, q DB, userID, threadID, handle string) (AgentRun, error)
func LockAgentRun(ctx, tx *Tx, userID, id string) (AgentRun, error)          // FOR UPDATE
func ListAgentRuns(ctx, q DB, userID, threadID string, f RunFilter) ([]AgentRun, error)   // 按 handle 数字序 a1, a2, … a10
func ActiveRunCounts(ctx, q DB, userID, projectID, threadID string) (project, thread int, err error)   // 只数 RunBusy（不含 queued）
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

- `OpenRunSession`：`e := run.Subject()`；`loadRunEnv`（项目、讨论串、run.Repos 对应的仓库）→ `pickNode(e, project, …)`（Subject 直接能用；Bound = `{Agent: run.Spec.AgentID, Model: run.Spec.Model}`）→ 过滤 `agent_runs` 特性 → `openOn`（`PathsOf(e, thread)` 已支持 run：cwd `projects/<pid>/threads/<no>/agent/a<n>`，branch = `RunBranch(no, handle)`，只读 run 也一样）→ `InsertSession{RunID: &run.ID, ThreadID: &thread.ID}` → `queuePrepare`：每个仓库 `git.prepare{cwd, branch: RunBranch(no, handle), base: 该仓库的 base}`；只读 run 同样从 base 检出这个本地分支，但从不推送（run.branch 为空，toolsvc 的 `push_branch` 对只读 run 返回 isError）。prepare 的 meta 写 `run_id`（`delivery.go:259` prepared 失败时按 run_id 通知组长，而不是 `EmployeeByID`）。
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
| `spec.go:108` platformTools | run：`flags = ["agent_run"]`，再按 `runTools` 白名单过滤（report_result、report_progress、push_branch、ask_lead、ask_user、publish_file、publish_deliverable、read_deliverable、list_deliverables、read_attachment、memory_list、memory_read、schedule_create/list/update/cancel、server_git_access），去掉 complete_task / get_task / request_review / assign_subtask / wait_task / end_meeting / send_message / read_messages / list_team |
| `spec.go:207` employeeRef | run：`Name = handle`、`Tier = member`、scope thread |
| `agentspec.go:66` profileOf | 无需改（按岗位的 Spec.ReadOnly；run.read_only 不影响，#153） |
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
| `delivery/delivery.go:259` prepared 失败 | meta 有 `run_id` 时经 `RunPrepareFailed` 调 `Runs.PrepareFailed` | 块 1（调用块 2 的函数） |
| `delivery/cleanup.go:186` | 讨论串结束删 `thread/<no>/agent/*` 分支和 `threads/<no>/agent/*` 目录 | 块 2 |
| `toolsvc/service.go:274` prepare / `:306` callThread | 无需改（Subject 不是 ProjectMember，WorkThreadID = run 的讨论串） | — |
| `toolsvc/service.go:317` unavailable | 加 `requires` 判断：`agent_run`（`c.emp().IsRun()`）；run 不在 `runTools` 白名单的工具拒绝 | 块 3 |
| `toolsvc/member.go:367/545` pushBranchDone（MemberBranch(t.No, Name)） | run 用 `run.Branch`；push 完成后把 head sha 记进 run（`Runs` 结果的 commits） | 块 3 |
| `sshgw/notify.go:16` SessionServers | 依赖 3.1 的 sshSessionSelect 修复 | 块 1 |
| `orchapi/office.go` 办公室 | 本次不显示 run（工位上的 run 标签以后再做） | — |

### 3.5 node

- session.open 已带服务端算好的 `cwd`；分支和 worktree 由 `git.prepare{cwd, branch, base}` 下发，节点不按员工名算路径，**不需要改**。
- `employee.name` = handle 只用于 skills 目录（`<project>/<thread_no>/a<n>`）和 git 身份，可以直接用。
- 只需改 `git/jobs.ts` doPush 的分支校验（§3.1）和 hello 的 `agent_runs` 特性，各带 vitest。

### 3.6 块 1 已实现的接口（块 2/3 直接用）

- `Orchestrator.OpenRunSession(ctx, tx, run, first Delivery)`：把 brief 记进讨论串（`meta.to` = handle、`meta.run_id`），选节点并开会话，再写 `at_agent_runs.node_id/session_id`（`core.SetAgentRunPlace`）。没有可用节点时返回 `*NoNodeError`。可用节点指：在线、runtime 已登录、有空位、额度没到 95%；写分支的 run 还要求节点带 `agent_runs` 特性。run 不像员工那样等离线节点。状态迁移（starting/queued）由块 2 写。
- `DeliverToRun` = `Deliver(run.Subject(), d)`：串行投递。run 的会话 `in_turn` 时只落库，消息带 `meta.run_held`，不发；会话没了就 resume 上一个会话重开；会话 crashed 就原地 reopen。`in_turn` 是**乐观置位**的：带首条消息开会话（queueOpen）、DeliverToRun / FlushRun 发出一条时同一事务里就置真，不等节点报 turn_started；turn_ended、崩溃、park、关闭时清掉（`core.SetSessionState` 在会话仍在 opening/queued 时保留它，turn_running 也保留）。
- `FlushRun(ctx, tx, run) (sent bool, err)`：发出最早一条被扣住的消息。块 2 的 TurnEnded 要先调它：`sent = true` 表示 run 又开始干活，这次**不交付**。
- `CloseRunSession(ctx, tx, run, reason)`：先 interrupt，再 session.close。reason 传 run 的 error kind，按表映射成协议原因：`cancelled_by_lead/user` → interrupt `user_stop` + close `employee_removed`；`thread_ended` → `superseded` + `thread_done`；其他（`timeout` 等）→ `superseded` + `employee_removed`。
- `Orchestrator.RunOpened func(ctx, tx, run)`：run 的会话 session.opened（非 resume 失败）后调用，块 2 接到 `Runs.Opened`（starting → running）。
- `Orchestrator.RunLost func(ctx, tx, run, kind)`：由块 2 在 engine.go 里接到 `Runs.SessionLost`。kind 是 `node_lost`（重开或交接时没有可用节点）。
- `Orchestrator.RunUnprepared func(ctx, tx, run, nodeID, why)`：worktree 准备失败，接到 `Runs.PrepareFailed`：在讨论串里报一次错，关闭会话，run 立即 `failed(agent_failed)`，原因写进 `result.summary`，不重试；会话在该节点从没打开过就没有工作区，不做保底推送。之后节点再报这个会话的错误或崩溃一律忽略。
- 节点重连对账（`reconcileOne`）不重开已结束 run 的 crashed 会话；已完成的 run 收到 message_agent 时再由 `deliverRun` 重开。
- 交接（resume_failed，或重开时找不到原节点）：首条消息是 `runRecap`（原指令 + "上次做到一半：先检查分支和工作区"），后面接在途消息。重开时选到的节点或 runtime 和上一个会话不同，直接不带 resume，首条消息换成 `runRecap` + 新消息（`moveResume`，和员工同一条路），不等 resume_failed。
- `MoveOnLimit` 对 run 返回 false：额度问题交给块 2 的 SessionLost(quota)。
- `orchestrator.RunTools` 是 run 的工具白名单；`PushOwner(e)` 给 run 返回 `agent/a<n>`；推送/准备的 job meta 里用 `run_id`（`SubjectKey`）。
- `core.SubjectOf(ctx, q, session)`、`core.IsEmployeeID`（status 引擎跳过 run）；`CurrentTaskOf` 对 run 一律返回 ErrNotFound。
- `run.Subject().NodeID` = run 当前所在节点（`at_agent_runs.node_id`），pickNode 用它判断就地续接；`RunSpec` 没有节点字段，员工定义不再"优先回到该员工的节点"，节点约束只看 `Spec.NodeIDs`（组长已确认）。`Subject().Bound` = spawn 指定的 agent 和模型。
- 只读 run 也会在 worktree 里检出本地分支 `thread/<no>/agent/a<n>`（git.prepare 要求有分支名），但从不推送：run.branch 为空，toolsvc 的 `push_branch` 对只读 run 返回 isError。`repos[].base` 是远端分支名（讨论串分支或另一个 run 的分支）或已推送的提交 sha（7～40 位十六进制，同名分支优先）。

## 4. agentrun 引擎（块 2）

包 `server/internal/agentrun`，桩在 `agentrun.go`，签名不改，块 2 填实现。接线：`engine/engine.go` 里 `e.Runs = agentrun.New(cs, e.Orch, log)`（块 2 加，可以按需要扩参数），并赋给 `e.Tools.Runs`（块 3 在 toolsvc.Service 上加 `Runs *agentrun.Engine` 字段）和 orchapi（块 4 用 `a.e.Runs`）。

```go
type Actor struct{ Kind, Name string }   // lead | user
var ErrUnknownAgent, ErrNoAgent, ErrFinal error

func (e *Engine) Spawn(ctx, tx, t core.Thread, lead core.Employee, in protocol.SpawnAgentInput) (protocol.SpawnAgentResult, error)
func (e *Engine) Get(ctx, q core.DB, t core.Thread, in protocol.GetAgentInput) (protocol.GetAgentResult, error)
func (e *Engine) Message(ctx, tx, t core.Thread, handle string, by Actor, text string, atts []core.AttachmentRef) (core.AgentRun, error)
func (e *Engine) Cancel(ctx, tx, t core.Thread, handle string, by Actor, reason string) (core.AgentRun, error)
func (e *Engine) Wait(ctx, tx, t core.Thread, in protocol.WaitAgentsInput) (protocol.WaitAgentsResult, error)
func (e *Engine) Report(ctx, tx, run core.AgentRun, in protocol.ReportResultInput) (protocol.ReportResultResult, error)
func (e *Engine) Progress(ctx, tx, run core.AgentRun, text string) error
func (e *Engine) TurnEnded(ctx, tx, sc core.SessionContext, verdict string) error   // TurnDone | TurnFailed | TurnCut
func (e *Engine) SessionLost(ctx, tx, run core.AgentRun, kind string) error         // crashed | node_lost | quota（见第 10 点映射）
func (e *Engine) ThreadEnded(ctx, tx, t core.Thread) error
func (e *Engine) Blocker(ctx, q core.DB, t core.Thread) (string, error)
func (e *Engine) Kick(ctx context.Context, projectID string)
```

要点：

1. **Spawn**：`agent` 是项目所有者的成员岗位名（受讨论串 `only_roles` 限制）；旧员工名（已有成员行的名字或 `<岗位>-<n>`）映射到它的岗位；都没有 → `ErrUnknownAgent`；`runtime_agent` 不在岗位 agents 里 → `ErrNoAgent`。快照 `RunSpec`；`repos` 默认讨论串全部仓库、base = 讨论串分支；base 写成 handle（`a17`）时换成那个 run 的分支。插入（queued，不占名额）后：`ActiveRunCounts` 得到的讨论串占名额数 < `AgentRunsPerThread` → `starting` + `orch.OpenRunSession`；`*NoNodeError` → 退回 `queued` 带原因（不报错）；否则留在 `queued` + 原因。同步返回 `SpawnAgentResult`。**进入 starting 时**（Spawn 直接起或 Kick 放出）才在同一个 `SetAgentRunStatus` 里写 `RunChange.TimeoutAt = now + timeout_min`，并插入一个 River 定时任务（`InsertTx` + `ScheduledAt`，到点触发一次，不轮询）；退回 queued 时 timeout_at 被清空，到点的任务看到 run 不在占名额状态或 timeout_at 已变就直接返回。
2. **首条消息**（brief）：`instruction` + `inputs`（files、deliverables、from_agents 的结果摘要和分支）+ 平台说明（你的分支、完成后 report_result、跑本地检查）。附件走 `Delivery.Attachments`。
3. **TurnEnded**：`TurnCut` 什么也不做；`TurnFailed` → `interrupted`，按 §7 重试一次（`attempts`），仍失败 → `failed(agent_failed)`；`TurnDone` 时如果 `timers.Waiting(run.ID)`、有阻塞卡片（ask_lead/ask_user 未答）或 resumable 工具调用 → 算等待中，不交付；否则只有调过 report_result（`run.Result` 里有待交付结果）才定稿交付（只读 run 也一样）；没调的不交付、保持 running，平台发系统提醒（`reminderNote`），连续 2 次后不再提醒、通知组长一次，之后由超时兜底；提醒计数存在 KV（`runremind:<run>`，提交后写），report_result 和 message_agent 清零，message_agent 同时清掉待交付结果（续做和新 run 一样要重新 report_result）。run 只会因 report_result、cancel、出错（TurnFailed / SessionLost 重试用尽）、超时结束。定稿：summary 取 report_result；`branch`；`commits` 取平台看到的推送 sha（回合结束先调 `delivery.Push`，推送完成回调里补 commits 再交付；没有改动 = unchanged）→ `completed` 或 report_result 的 `failed`。
4. **结果投递**（生命线，§5）：同一事务里 `SetAgentRunStatus(终态, Result)` + 插入给组长的消息 + `MarkAgentRunDelivered`；2 秒合批用 KV 记"待合批的 run id"，2 秒后的 River 任务（或 AfterCommit 延时）把同讨论串所有 `delivered_at IS NULL` 的终态 run 合成一条，经 `orch.Deliver(lead, …)` 送达；`Kick(projectID)` 放出排队的 run。
5. **Cancel / 超时 / 讨论串结束**（queued 的 run 只会被取消或讨论串结束，不会超时）：`orch.CloseRunSession` + 终态（cancelled / timed_out / cancelled+thread_ended），也走结果投递（讨论串结束时不投）。超时：到 `timeout_at` 先给组长发"a17 已运行 120 分钟"（写 `warned_at`），再排一个 `timeout_min/4` 后的任务，到点 `timed_out`。
6. **Blocker**：讨论串有未结束（`RunOpen`，含 queued）的 run → `"sub-agents are still running: a1, a3"`。`delivery/finish.go` 的 endBlocker 归块 2：把"tasks are not finished"和"merge queue"两条换成 `Runs.Blocker`（没做完的 merge_branch 也算未完成，由 Blocker 一并检查）；`unfinishedTasks` 等变成没人用的函数和 `endheld.go` 由块 6 删。finish 强制关闭（用户关闭讨论串）时调 `ThreadEnded`：块 2 在 `orchestrator/threads.go` 讨论串结束的那一处加调用（只加调用）。
7. **Kick**：按 created_at 依次取 queued 的 run，只要项目和讨论串的占名额数（`RunBusy`）都没满就放到 starting。控制面启动时、run 进入终态后、节点上线时（`engine/router.go:97` NodeOnline 里和现有的调度踢一下并列，块 2 加这一行）各调一次，不周期轮询。
8. River：超时和合批任务的 worker 通过 `jobs.Registry.Workers()` 注册；`engine/jobs.go` 只在需要列进 /admin/jobs 时在**末尾**加行（块 5 同时删 meetings 那一行，不冲突）。
9. 需要新表或新列（例如 wait_agents 的等待集合）用迁移 00810 之后的号：块 2 = 00810，块 3 = 00820（at_merge_queue.handle），块 6 = 00830，块 5 = 00840（如需要）。
10. **SessionLost 的 kind → `AgentErrorKind`**（`agents.json` 的枚举不加值）：`crashed` → `node_lost`，`node_lost` → `node_lost`，`quota` → `quota`。只有恢复失败、最终落 `failed` 时才写 error_kind；能续接的先进 interrupted 按 §4.1 处理。

### 4.1 run 的中断恢复（续接实测结论）

三种 runtime 都**不会**在 resume / load 后自动续跑，统一由平台补发"继续"。块 2 的 `SessionLost` / interrupted 处理和块 1 的 reopen 照下面做：

| runtime | 恢复方式 | 实测 |
|---|---|---|
| Claude | resume（不设 `CLAUDE_CODE_RESUME_INTERRUPTED_TURN`）后补发"继续"；resume 会给悬空的 tool_use 自动补一条 is_error 结果，模型看到后先核实副作用。resume 失败 → handoff：原指令 + "先检查分支和工作区"重开 | #117 t9 已实测 |
| Antigravity（agy 1.5.20） | `session/resume` 或 `session/load` 后补发"继续"；agy 会告诉模型发生了中断，模型先核实副作用。load 回放里被打断的调用标为 failed、输出为空。失败 → handoff | #119 t3 已实测（`.project-files/thread-119/07-agy-resume.md`） |
| Codex | 和 Claude 走同一条路：resume 后补发"继续"，失败就 handoff 用原指令重开 | **未实测**（节点都没登录 Codex） |

要求：
- "继续"提示（run 版，在阶段 0 的 cutTurnNote 措辞上加一句）：`（平台）你上一个回合被打断了，会话已经恢复。请逐步核实中断前每一步的实际效果（复合命令可能只执行了一半：先查哪些子步骤已经生效），涉及推送、提交、建 PR、发消息、改共享文件的操作先核实现状再决定从哪一步接着做；已生效的步骤不要重做。如果这条消息你已经处理过，请忽略。` 最后一句是给 agy 用的（它没有消息 id，重投会重复）。
- **投递 run 的消息必须串行**：agy 在回合中途收到第二个 prompt 会提前结束上一个回合（`stopReason: end_turn`，工具还在跑）。所以 run 忙时 `DeliverToRun` 不直接发 `session.send`，而是排队，回合结束后再发（块 1 在 `deliverRun` 里对所有 runtime 一视同仁：run 的会话 `in_turn` 时只记消息、等 turn_ended 后由块 2 的 TurnEnded 取出下一条投递）。重投要容忍重复。
- **取消顺序**：先 `session.interrupt`（ACP cancel），再关会话（守护进程 SIGTERM），最后 SIGKILL 兜底；**不要整组 SIGKILL**——整组杀时 agy 的 worker 来不及清理，正在跑的 shell 会成孤儿继续跑。守护进程侧的关闭顺序已经是 interrupt → close；块 1 只需在 `CloseRunSession` 里按这个顺序发命令，不加整组 kill。
- 平台自动重试只针对 node_lost / resume_failed，最多 1 次（`attempts`）。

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

- 暴露：6 个组长工具对所有组长开放（没有 requires）；`report_result` 是 member 工具、`requires = "agent_run"`，只给 run 的会话（`platformTools` 对 run 加 `agent_run` 标志，块 1）。删除的 13 个任务工具由块 5/块 6 删 schema 和 handler（§10）。
- toolsvc 新文件 `toolsvc/agents.go`：每个工具一个 handler，调 `s.Runs.*`；`agentrun` 的错误映射成 `failText`（isError）。`toolsvc/service.go`（身份识别 prepare/callThread、unavailable、handler 表）整个归块 3：加 `Runs` 字段、`agent_run` 判断、run 不在 runTools 白名单的工具拒绝，并从 `table()` 里去掉 13 个删除工具的条目（handler 方法本身由块 5/6 删）。`report_result` / run 的 `report_progress` 调 `Runs.Report` / `Runs.Progress`。
- `merge_branch`：`Result.Later` 里执行（网络 IO 不进事务）。把 `delivery/mergeq.go:354` `directMerge(ctx, t, repo, entry core.MergeEntry)` 和它用到的 checkEntry、fastForward 拆出不依赖 `core.MergeEntry` 的版本 `delivery.MergeBranch(ctx, t core.Thread, src MergeSource) (protocol.MergeBranchResult, error)`，`MergeSource{Branch string; Repos []string; Into string}`；原队列路径改为调用拆出的函数，行为不变。多仓库：先全部试合并，任何一个冲突整体不动。合并后删除 run 分支（远端），记一条 `at_merge_queue`（状态 merged/conflict）作审计。CI 关卡模式：试合并分支 + checkEntry + fastForward 的拆出版本，同步返回 `{status: "ci_running", merge_id: "mgN"}`，CI 结束后异步回填，以消息 `[Merge mgN · merged]` / `[Merge mgN · ci_failed] …` 送达组长（和结果事件同一通道：先落库 at_merge_queue 行再 Deliver）；`mgN` 用 `nextLocalIDIn` 在讨论串内分配（at_merge_queue 加 `handle` 列，迁移 00820 归块 3）。CI 轮询复用现有 ciwatch，不新增周期任务。（#188 去掉 CI 关卡模式：没有冲突就立即合并。）
- 提示词：`orchestrator/prompt.go` 整个归块 3：组长指南改写成子代理版（删掉拆任务、依赖、会审 2b、enqueue_merge 等旧段落，含会议段）：同一回合起所有互不依赖的工作、指令自包含、结果以 `[Agent aN · status]` 到达不要轮询、看 checks 再 merge_branch、返工用 message_agent、复杂合并起合并子代理、有 run 在跑时不能 finish。run 的系统提示词 `runGuide`（约 1k 字）：你是一次性子代理、只做指令里的事、分支已建好、完成前跑相关本地检查、用 report_result 交付（含 checks）、需要等待时用 schedule_create 而不是空等。`systemAppend` 对 `e.IsRun()` 走 runGuide。

## 7. REST 和界面（块 4）

路由都在 `orchapi`（`huma.Register`），每条加 `policy.csv`（`p, user, …`），改完重新生成 `web/src/api/openapi.json` 和 `schema.d.ts`。

| 方法 路径 | 说明 | 请求 | 响应 |
|---|---|---|---|
| GET `/api/threads/{tid}/agents` | 讨论串的 run 列表（handle 顺序） | query `status`（可多值）、`group` | `{items: AgentRunView[]}` |
| GET `/api/threads/{tid}/agents/{handle}` | run 详情 | — | `AgentRunDetail` |
| POST `/api/threads/{tid}/agents/{handle}/message` | 用户给 run 发消息，作者是用户，同时抄送组长（"[用户 → a17] …"） | `{content: string(1..50000), attachments?: string[]}` | 202 `AgentRunView`（引擎的 Message 只返回 run） |
| POST `/api/threads/{tid}/agents/{handle}/cancel` | 取消（ConfirmAction），通知组长 | `{reason?: string}` | 200 `AgentRunView` |
| PATCH `/api/projects/{pid}` | 项目设置：在现有 `ProjectUpdate` 上加 `agent_runs_per_thread *int(1..50)`（一个讨论串同时运行的上限，超出排队）；`ProjectView` 加同名字段 | 现有 | 现有 |
| GET `/api/projects/{pid}/office` | 办公室快照加 `runs: OfficeRun[]`（未结束的 run：handle、def_kind、def_name、thread_no、status），工位标签 `dev · a17` | 现有 | 现有 |

```ts
AgentRunView {
  id, handle, title, def_kind: "employee"|"role", def_name, runtime, model, node_id, node_name,
  status: AgentRunStatus, queue_reason, group, branch, merged, read_only, progress,
  session_id,               // 会话流用：GET /api/sessions/{sid}/stream（现有，SessionContextOf 已认 run）
  timeout_min, timeout_at, attempts, error_kind,
  created_at, started_at, finished_at,
  result?: AgentResult      // 有结果（定稿或 report_result 写入）时才有：卡片显示 sha、checks 通过数
}
// node_name：节点名；merged：merge_branch 已把 run 分支合进讨论串分支（at_merge_queue 里 head_branch = run 分支、status = merged）
AgentRunDetail = AgentRunView & { instruction, repos: {repo, base, base_sha}[], inputs, output_tail: string,
  entries: AgentRunEntry[], entries_source: "archive"|"legacy" }
// entries：run 的对话（最近 500 条）。archive = run 结束时节点上传的归档（对象存储，保留 30 天，id = 节点 seq）；
// legacy = 没有归档时从指令、消息、活动和结果拼的（id 为负）
```

- 会话流：复用现有 `GET /api/sessions/{sid}/stream`（实时增量）+ `GET /api/threads/{tid}/activity`（加可选 query `actor`，run 的活动 actor = handle）+ 详情里的 `output_tail`。不新建会话视图接口。
- 对话归档（#165，protocol.md §4.13）：run 的对话不进 PostgreSQL。run 进入终态时（`agentrun.Engine.set` 的进入终态分支；取消、超时、讨论串结束这些要关会话的路径由 `CloseRunSession` 在 interrupt 之后、close 之前发）控制台给会话所在节点发 `session.archive`，前提是配了对象存储、节点 hello 有 `run_entries`；节点上传 `PUT /nodes/runs/{run_id}/transcript`，控制台写 `at_agent_runs.transcript_key` / `transcript_expires_at`。返工重开后再结束会再归档一次（覆盖）。`session.archived` 失败只记日志。
- 实时更新：项目 SSE 的 `agent_run` 事件（payload `{thread_id, handle, status, run_id}`）→ 失效列表和详情查询；结果消息走现有 `message`。
- 错误：`agentrun.ErrFinal` 409、`ErrUnknownAgent` 404、`core.ErrNotFound` 404、`core.ErrConflict` 409。引擎通过 `orchapi.RunOps`（Get/Message/Cancel）注入：`orchapi.New(...).WithRuns(e.Runs)`（wire.go 和 engine 测试 harness），没注入时 message/cancel 返回 503。handler 只解析、授权、映射错误，规则在 agentrun。
- 网页：新目录 `web/src/components/app/agents/`（`AgentsView.vue` 面板、`AgentCard.vue`、`agents.ts` 纯逻辑 + vitest：状态分组、时长、排序、徽标计数）。子代理面板直接**取代**讨论串详情里的任务面板（⋯ 菜单和视图弹窗的"子代理"页；有 run 在跑或排队时，头部有一个子代理胶囊，手机上在输入框上方和定时器胶囊并排，不占高度）；历史讨论串（有 `at_tasks` 记录的）另显示只读的旧任务列表（现有 `GET /api/threads/{tid}/tasks` 保留只读，TasksView 去掉所有操作按钮）。卡片：状态点、handle、标题、定义 · runtime · 模型、节点、时长、进度、操作（查看输出 → 侧滑会话流；发消息 → 侧滑底部输入框；取消 → ConfirmAction）。移动端：底部抽屉，卡片只显示状态点、标题、时长、节点，长按菜单放操作。已结束（失败、取消、超时）的 run 不显示"发消息"。系统事件 `type: "agent"` 在 `SystemEvent.vue` 里显示成可折叠的一行，展开后"查看 a17"打开对应 run 的输出面板。
- 设置：项目设置页加"单讨论串子代理上限"数字框（默认 8）。
- 文案都走 i18n（中、英、韩、日）。

## 8. 分支和工作区

- 写分支的 run：`thread/<no>/agent/a<n>`，从 `repos[].base`（默认讨论串分支）建出；worktree `projects/<pid>/threads/<no>/agent/a<n>/<owner__name>`。
- 只读 run：从 base 检出同名本地分支 `thread/<no>/agent/a<n>`，从不推送（run.branch 为空，`push_branch` 返回 isError）；会话能力按岗位（#153 起不再把 run 变成只读岗位：可写岗位的只读 run 照常能改文件、跑命令，只是改动不推送、不合并）。
- 回合结束交付时平台推送 run 分支（`delivery.Push(run.Subject(), thread)`，run 的推送一律带 `commit_dirty`：没提交的改动先自动提交，结果 summary 末尾注明文件数）；run 被取消、超时或失败结束时再发一次同样的保底推送（不等结果，summary 注明已尝试；讨论串结束取消的 run 不推，分支会被删），worktree 只在讨论串结束的 cleanup 里删，有未提交/未推送的改动时保留；merge_branch 合并后删远端分支；讨论串结束 cleanup 删 `thread/<no>/agent/*` 和 `threads/<no>/agent/`。
- 节点：见 §3.5，只改 doPush 校验和 hello 特性。

## 9. 删除旧机制后的收尾条件、状态和身份

| 位置 | 块 1/2/3 改什么 | 块 6 删什么 |
|---|---|---|
| `delivery/finish.go` endBlocker | 块 2：任务/合并队列两条换成 `Runs.Blocker` | `unfinishedTasks`、`endheld.go`、finish 里和任务相关的提醒（收尾提醒保留） |
| `status/engine.go` Observe/write | 块 1：run 的 id 直接忽略 | `status/facts.go` 的 currentWork、claiming/waiting/walking_to_board 等任务子状态（facts.go 归块 6） |
| `toolsvc/service.go` prepare/callThread/unavailable/table | 块 3 整个文件（含从 table 去掉 13 个工具） | 不碰 service.go；删 `toolsvc/lead.go`、`member.go`、`taskcards.go` 里的任务工具 handler 和测试 |
| `engine/router.go` turnEnded/sessionState/rateLimited/text | 块 2：开头加 run 分支 | 之后删成员走的 `Sched.*` 调用、turnFailed、nudge（块 2 合入后才动） |
| `engine/router.go` sessionEvent/applyEvent | 块 1：run 跳过 | 删 ResumeBlocked 调用 |
| `orchestrator/sessions.go` Deliver | 块 1：开头 IsRun 分支 | MoveToThread、deliveryTarget 的跨讨论串逻辑、reachElsewhere（块 1 合入后） |
| `engine/engine.go` 接线 | 块 2：加 `e.Runs` | 删 `e.Sched` 的领取派发接线（PushWork、PushTask、EnqueueFix、SettlePanels…，SettlePanels 属块 5） |
| `orchestrator/prompt.go` | 块 3 整个文件 | 不碰 |
| `orchestrator/spec.go` platformTools | 块 1 | 不碰 |

块 6 在块 1/2/3 合入后开工，那时可以改上表"块 6"列的任何文件；块 5 现在就和块 1～4 并行。

## 10. 文件归属

一个文件同一时间只由一个块改；表里没列的文件谁要改先在讨论串里说。

| 块 | 独占文件 |
|---|---|
| 块 1 会话层按 run 解耦 | `orchestrator/runs.go`、`orchestrator/sessions.go`、`orchestrator/spec.go`（含 platformTools）、`orchestrator/nodepick.go`、`orchestrator/inbound.go`（只换取主体那一行）、`orchestrator/redeliver.go`、`orchestrator/move.go`、`orchestrator/anchor.go`、`orchestrator/cards.go`、`core/sessions.go`（3.2 剩余部分）、`core/context.go`、`core/holds.go`、`core/queue.go`、`status/engine.go`、`approvals/*`、`nodegw/owner.go`、`store/remote_servers.go`、`store/nodes.go`、`orchapi/library.go` 的用量 SQL（只改 JOIN）、`delivery/delivery.go`（Push、prepared）、`engine/router.go` 的 sessionEvent / applyEvent、`node/src/git/jobs.ts`、node hello 特性、`protocol/schemas/node/git.push.json` |
| 块 2 run 生命周期引擎 | `agentrun/*`（新包）、`core/agent_runs.go`（追加查询）、`engine/engine.go`、`engine/jobs.go`（末尾加行）、`engine/router.go` 的 turnEnded / sessionState / rateLimited / text / NodeOnline 的 run 分支、`delivery/finish.go`（endBlocker）、`delivery/cleanup.go`、`orchestrator/threads.go`（讨论串结束调 ThreadEnded 一行）、迁移 00810 |
| 块 3 组长工具和提示词 | `toolsvc/agents.go`（新）、`toolsvc/service.go`（整个）、`toolsvc/member.go` 里 push_branch 的 run 分支、`delivery/mergeq.go`（拆 directMerge / 试合并 + CI）、`delivery/merge_branch.go`（新）、`orchestrator/prompt.go`（整个）、`protocol/schemas/tools/` 里 7 个新工具和 `agents.json`、迁移 00820 |
| 块 4 界面 | `orchapi/agents.go`（新）、`orchapi/threads.go`（路由注册、activity 的 actor 参数、:595 讨论串用量 SQL 的 LEFT JOIN）、`httpapi/projects.go`（agent_runs_per_thread）、`httpapi/authz/policy.csv`、`web/src/api/openapi.json` + `schema.d.ts`（最后统一生成）、`web/**`（子代理面板、历史讨论串只读任务列表）、`mobile/**`、i18n 文案 |
| 块 5 删除 #93 会议（dev-8 t4，进行中） | `toolsvc/meeting*.go`、`toolsvc/group.go`、`toolsvc/panel.go`、`scheduler/group*.go`、`scheduler/panel*.go`、`core/meetings.go`、`core/panels.go`、`core/groups.go`、`delivery/panel.go`、`engine/jobs.go` 的 meetings 行、web 会议界面、`workflows/render*.go`（并行步骤渲染成"建议的 spawn 顺序"文字）、`protocol/schemas/tools/{start_meeting,end_meeting,drop_group}.json` 及 `common.json` 里的 MeetingId/GroupName/PanelBranch、`test/schemas.test.mjs` 与 `examples/tools.json` 里这三个工具的行 |
| 块 6 删除其余旧任务机制（t14，块 1/2/3 合入后开始） | `scheduler/` 其余全部（claim、pool、score、named、unclaimed、parallel、progress 的停滞/并行度/待领提醒、softdeps、turnfail、results、complete、session），`delivery/mergeq.go` 的 Tick 循环/租约/退避/requeue/修复任务（`mergeq_retry.go`、`resume.go`、`resubmit.go`、`endheld.go`、`absorbed.go`），审查关和 decision 关，blocked 判定，`MoveToThread`，`status/facts.go`，10 个任务工具（assign_task、cancel_task、set_task_deps、list_tasks、enqueue_merge、complete_task、get_task、request_review、assign_subtask、wait_task）的 schema、handler、测试行，对应 engine 测试；迁移 00830：部署时把未完成的旧任务（非 done/failed/cancelled）一律置 cancelled，并给每个受影响讨论串的组长发一条平台消息"（平台）任务机制已下线，未完成的任务 tN… 已取消，请改用 spawn_agent 重新派出"（t26 已实现：迁移同时取消这些任务的定时器、合并队列里未完成且 handle 为空的条目，并在 `at_task_retirements` 里按讨论串记下取消的任务和领过它们的成员；后台任务 `retired-tasks` 启动时运行，按 `notified_at` 给每个组长 `PostToLead` 一次，消息里列出成员分支 thread/<no>/<成员>，供 repos.base 使用） |

共享热点的归属：`engine/engine.go`、`engine/jobs.go` → 块 2（块 5 只删 meetings 那行，块 6 等块 2 合入）；`policy.csv`、`openapi.json`、i18n → 块 4；`orchestrator/prompt.go`、`toolsvc/service.go` → 块 3；`orchestrator/spec.go`、`orchestrator/sessions.go` → 块 1。接线在 `engine/engine.go`，`cmd/atctl/wire.go` 不用改。

和阶段 0（#118）的边界：它在改 `node` dispatcher/manager 的投递 drain、`orchestrator/inbound.go` reconcileOne、`orchestrator/restart.go`、`nodegw/upgrade.go`。本契约不动它们的逻辑：restart.go 一行不改（靠 Deliver 的 IsRun 分支），inbound.go 只换取主体那一行；迁移号 00770～00790 留给它。

## 11. 和方案 v4 的修订

1. get_agent 列表项的 `role` 改成 `def_kind` + `def_name`（run 的定义可以是员工也可以是岗位）。
2. 方案 §4.1 说"超出单讨论串上限（拒绝时）"报错；按用户 Q3 决定统一**排队**，不拒绝。
3. 方案 §5.1 的列补齐：`queue_reason`、`progress`、`timeout_min`、`updated_at`；`error_kind` 增加 `cancelled_by_user`（界面取消）。
4. 一次性分支保留 `thread/<no>/agent/a<n>`，需要节点放行（§3.1）并用 `agent_runs` 特性挑节点；方案没写这一点。
5. 状态机补了 `starting → queued`（开会话时没节点退回排队）和 `completed → starting`（会话已关时 message_agent 重开）。
6. 方案 §11 的"项目开关并存试用"取消：用户决定直接迁移，阶段 1 和阶段 4 的删除合并（块 5、块 6）；CI 关卡模式的异步 merge_branch 本次就做（#188 去掉：平台不等 CI，merge_branch 总是立即合并）。
