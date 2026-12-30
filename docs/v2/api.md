# v2 网页接口（REST + SSE）

由 Go 控制台（Gin + huma，Casbin 做路由授权）提供，OpenAPI 3.1 文档在 `GET /api/openapi.json`（网页类型由它生成）。本文按设计稿画板分组；表结构见 `data-model.md`。

## 0. 通用约定

- **前缀**：`/api`。沿用 v1 时期的路径（语义不变的保持原样）；GitHub 回调路径 `/api/git/github-app/created|installed|install` 必须保持不变（GitHub 的 App 设置指向它们）。
- **认证**：cookie `agent_teams_session`（HttpOnly、SameSite=Lax、https 时 Secure）或 `Authorization: Bearer <session token>`。失败 401 `{"detail":"请先登录"}`。
- **CSRF**：头 `X-CSRF-Token`，值等于 cookie `agent_teams_csrf`（登录时下发，非 HttpOnly）；所有 cookie 认证的非 GET/HEAD 请求都要求该头。Bearer 认证的请求免 CSRF。见 `architecture.md` §10.1。
- **错误**：保持 v1 形状 `{"detail": "<中文消息>"}`，另加 `code`（机器可读，如 `thread_not_found`、`node_quota`）和可选 `fields`（校验错误 `[{path, message}]`，替代 v1 前端里拍平 pydantic 数组的逻辑）。状态码：400 参数、401、403、404（别人的资源也返回 404）、409 冲突/状态不允许、422 校验、429 限流、503 依赖不可用。
- **分页**：列表默认 50 条，游标分页 `?cursor=<opaque>&limit=`，响应 `{items: [...], next_cursor: string|null}`。v1 兼容路径仍返回裸数组。
- **时间**：ISO 8601 UTC 字符串；界面按浏览器时区显示。
- **幂等**：创建类 POST 接受 `Idempotency-Key` 头（24 h），重复请求返回第一次的结果（发消息、开讨论串、答复卡片都用它，防网络重试导致重复）。
- **限流**：登录/注册 10 次/分钟/IP，节点创建 10 次/小时/用户，发消息 60 次/分钟/用户（Valkey 令牌桶），超出 429 + `Retry-After`。

## 1. 实时事件

### 1.1 项目事件流 `GET /api/projects/{pid}/events`

- SSE，`Content-Type: text/event-stream`，`Cache-Control: no-cache`，`X-Accel-Buffering: no`，项目流和用户流 15 s 一次 `event: ping`（`id` = 当前位置，首帧也是它；网页 45 s 收不到任何帧就从最后的 id 重连），会话输出流仍是 `: ping` 注释。
- 每帧带 `id:` 和 `event:` 名。`id` = **项目事件序号 `seq`**：`at_events` 和 `at_status_events` 共用 `at_projects.event_seq` 分配的同一个序号，按 seq 顺序提交（`architecture.md` §11.1），所以一个数字就能同时标记两类事件的位置。断线重连浏览器自动带 `Last-Event-ID`，服务端从两张表补发 `seq > Last-Event-ID` 的事件（按 seq 合并，再按 `topics`/`thread` 过滤；最多补 24 h / 5000 条，超出则发 `event: reset`，前端整体重新拉取）。过滤掉的事件不发帧，但游标照样前进（服务端在下一帧或每次 ping 前发一条只有 `id:` 的空注释帧 `id: <seq>\n: skip`，保证浏览器记住的位置不落后）。
- 过滤：`?topics=message,thread,task,question,status…`（默认全部）、`?thread=<no>`（只要某讨论串）。办公室页用 `topics=status,thread,task,merge,ci,node,layout`。

| `event:` | `data` | 发生于 |
| --- | --- | --- |
| `message` | `{conversation_id, thread_no?, message: MessageView}` | 用户、统筹、组长、平台说话 |
| `message_delta` | `{project_id, thread_id, thread_no, employee_id, author, segment_id, seq, text, at}` | 统筹（`thread_id`、`thread_no` 为 null）或组长正在写的一段回复（#169，来自节点的 `session.text_delta`，protocol.md §4.8）：每帧是该段（`segment_id`）第 `seq` 帧新增的文字。**不落库、没有 `id:`、不补发**（不改变 `Last-Event-ID`，重连或刷新后从下一帧开始），经 Valkey 发给各副本上打开的项目流，照样按 `topics`/`thread` 过滤。网页按 `seq` 拼成草稿画在对话末尾（`lib/liveDeltas.ts`），同 `segment_id` 的 `message`（`meta.segment_id`）到了或员工状态不再工作时去掉 |
| `thread` | `{thread: ThreadView}`，删除时 `{deleted: {id, no}}` | 讨论串新建 / 状态 / PR / 计数变化 / 删除 |
| `main_task` | `{thread_no, main_tasks: MainTaskView[]}` | 计划变化、自动打勾 |
| `agent_run` | `{thread_id, handle, status, run_id}` | 子代理 run 状态变化（#119，[subagents.md](subagents.md) §5）：网页据此失效 run 列表和详情查询；结果消息本身走 `message` |
| `task` | `{thread_no, task: TaskView, counts: ThreadCounts}` | 历史：#119 删除任务机制前的小任务变化（不再发出）；`counts` 是变化后讨论串的计数（含 `tasks_open`），网页据此更新列表里的讨论串，不用等 `thread` 事件 |
| `question` | `{thread_no?, question: QuestionView}` | 提问 / 审批新建、答复、取消 |
| `mail` | `{thread_no, mail: MailView}` | 员工间留言 |
| `activity` | `{thread_no?, employee, text, at}` | 员工活动摘要（工具开始/结束、进度；**落库**，可回看） |
| `status` | `{employee: EmployeeRef, status: EmployeeStatusView}` | 员工状态变化（办公室、讨论串“进度”页；来自 `at_status_events`，**不在 `at_events` 里**，与其他事件同一序号） |
| `deliverable` | `{deliverable: DeliverableView}`；删除时是 `{deliverable: {id}, op: "delete"}` | 交付物登记 / 更新 / 删除（网页据此直接改缓存里的交付物列表，删除时把这个 id 移出各列表） |
| `merge` | `{thread_no, entry: MergeEntryView}` | merge_branch 的合并记录变化（`at_merge_queue`） |
| `ci` | `{thread_no, sha, checks: CheckView[]}` | 不再发（#188） |
| `memory` | `{op: "write"|"delete", name}` | 记忆文件变了（网页重新拉列表和打开的文件） |
| `server` | `{server, server_id, employee, session_id, conn_id, duration_ms, commands, bytes_in, bytes_out, reason, last_command?, exit_code?, summary}` | 员工一条到远程服务器的 SSH 连接结束（architecture.md §10.6）；`last_command` 已脱敏、最多 200 字；`summary` 是给讨论串动态的一句话 |
| `session_controls` | `{thread_id, applied, error?}` | 会话（多仓库会话）的权限模式、模型或思考强度变了：`applied: false` 是切换已发出、等节点回音，`true` 是节点回了（`error` 为失败原因，这次切换一项都没生效）；网页重新拉 `GET /api/projects/{pid}/session-controls`（sessions.md） |
| `conversation_model` | `{conversation_id}` | 对话的组长 / 统筹的模型切换状态变了（#143：保存、节点回执、等待本轮结束 / 读旧会话记录、完成、失败；统筹对话也发）；网页重新拉 `GET /api/conversations/{cid}/model` |
| `schedule` | `{id, thread_id}` | 定时任务新建、修改、触发后挪到下一次、结束（agent `schedule_cancel`、讨论串或任务结束自动取消）或删除；网页重新拉 `GET /api/projects/{pid}/schedules`（讨论串输入框上方的待触发唤醒随之消失） |
| `node` | `{node: NodeBrief}` | 该项目用到的节点上下线、槽位变化 |
| `context` | `{thread_no, conversation_id, session_id, reason: "turn"\|"refresh", refresh_id?, error?, updated_at?}` | 会话（多仓库会话）的上下文细分存好了（每轮结束或刷新），或刷新失败（`error`）；网页重新拉 `GET /api/conversations/{cid}/context/detail` |
| `milestones`、`observer` | `{project_id}` | 里程碑变了；观察员的检查或发现变了（#175，[redesign.md](redesign.md) §3）：网页重新拉 |
| `browser` | `{browser_id?, conversation_id?}` | 员工浏览器、标签页、协助请求或项目的浏览器设置变了（[browser.md](browser.md) §6）：网页重新拉 |
| `layout` | `{layout_id, version}` | 办公室布局更新（前端重新拉布局并重画） |
| `reset` | `{}` | 补发窗口不够，前端需整体重新拉取 |

### 1.2 用户事件流 `GET /api/events`

侧栏和设置页用：`project`（项目列表变化；`{project_id, op: "waiting"}` 表示该项目“等你处理”的数可能变了：用户卡片打开/作答/取消、讨论串进出 review、merge_error 变化、讨论串删除，提交后发出，不带数字，客户端重拉 `/api/projects`）、`node`（节点上下线）、`notice`（平台提醒，如节点令牌被盗用 `kind: "node_takeover"`；提问 / 审批走 `notification`）。`feed`（动态多了一条，`{project_id, kind}`，[redesign.md](redesign.md)）。同样支持 `Last-Event-ID`（序号来自 `at_users.event_seq`，只补 1 h，之后 `reset`）。

### 1.3 只在需要时的实时输出

`GET /api/sessions/{sid}/stream`：SSE，逐字输出（`delta`），用于讨论串里“看实时输出”。打开时控制台向节点发 `session.watch on`，所有观看者断开 30 s 后 `off`。不落库、不补发。

- `event: delta`，`data: {"text": "…"}`：逐字输出（`stream.delta`）。
- `event: entries`，`data: {"snapshot": bool, "entries": AgentRunEntry[]}`：子代理会话的对话条目（节点 `session.entries`，protocol.md §4.13），条目形状同 `GET /api/threads/{tid}/agents/{handle}` 的 `entries`，`id` = 节点的 `seq`，`created_at` = `at`。`snapshot: true` 是整表（最多 500 条，替换前端手里的）；`false` 是新增或更新的条目（同 `id` 或同 `tool_use_id` 的替换旧的，工具结束时用它补上 `ok`、`duration_ms`、`output`）。控制台只在会话有人看期间（含最后一人离开后的 30 s）在内存里留最新的条目表，新观看者连上时有表就先收到一帧 `snapshot: true`；节点重连或会话重新打开时，控制台对有人看的会话再发一次 `session.watch on`，节点随后发快照。

## 2. 视图对象

```ts
UserView        = {id, email, display_name, role: "admin"|"user", active, max_nodes: number|null, must_change_password, created_at}
ProjectView     = {id, name, description, context, repos: RepoRef[],   // context = 项目指令（≤16,000 字，每个会话都读）；绑定的仓库有顺序；基准分支等约定写在 context 里
RepoRef         = {repo: "owner/name", git_connection_id: string|null}
                   /* ProjectView 其余字段： */
                   pinned, archived, work_mode: "worktree"|"clone", auto_approve,
                   sort_order: number,      // 用户手动排的顺序（升序，排在 pinned 之后）：新建的排最前，只有 PUT /api/projects/order 会改，活动不改（#88）
                   agent_runs_per_thread: number,  // 一个讨论串同时运行的子代理上限（1–50，默认 8，超出排队；#119）
                   merge_policy,            // deprecated：固定 pr，留给老客户端；交付方式在流程图里设（architecture.md §8.4）
                   delivery: DeliverySettings, office_layout: string, waiting: number, threads_active: number,
                   icon: string,            // '' = 名字首字母配稳定底色；一个表情；或 "color:#RRGGBB" = 首字母配该颜色
                   coordinator_pick: AgentPick, lead_pick: AgentPick,  // #151：统筹用的方案（在统筹对话里切换也写这里），新讨论串组长起步的方案（agent '' = 自动：组长岗位启用方案纯负载分摊）；成员和子代理不受项目影响
                   // AgentPick = {agent: string, model: string, effort: '' | low | medium | high | xhigh | max}：agent = 岗位方案 id（含停用的），model '' = 方案的，effort '' = 岗位的
                   auto_resume: boolean,    // 使用限额重置后自动继续讨论串（data-model.md §2.10）
                   workflows_enabled: string[], workflows_disabled: string[],  // 相对流程默认值的调整：手动启用的默认禁用流程、手动关掉的默认启用流程（workflows.md）
                   kind: "project"|"session",  // session = 会话（多仓库会话，一个员工，第 1 号讨论串）
                   title_source: "manual"|"generated"|"truncated"|"fallback",  // name 的来源（#83）：manual = 用户填的或改过名（不会被覆盖）；generated = 取自员工回复里的第一个 # 标题；
                                            //   truncated = 会话首条消息首行截断 40 字；fallback = 只有附件的会话「附件会话（N 张图片、M 个文件）」
                   session_status: string,  // 只对会话：侧栏状态，规则和会话页（web phase.ts、core.PhaseOf）相同；项目为 ''。
                                            //   working = 员工在回合中 / 正被消息唤醒 / 在用工具或在等别人（进行中）；
                                            //   finished = 员工不在回合中、没有要用户回答的（已完成：回复后、用户停止后、本轮没回复都算）；
                                            //   resolved = 讨论串 done，用户点了“已解决”（已解决）；
                                            //   attention = 员工的节点离线、会话出错或没有节点能跑它（等你处理）；queued = 等节点空位；
                                            //   其余是讨论串状态（queued/waiting/review/paused/failed）。待处理卡片算在 waiting 数字里
                   created_at, updated_at}
DeliverySettings = {gates: {review, decision, merge_queue},   // deprecated，没有作用（#119、#188）：接受并忽略，返回存着的值
                   ci: {required, appear_timeout_s, timeout_s, on_missing},  // deprecated，没有作用（#188）：同上，还有 mode。对 CI 的要求在流程图里设（at_workflows.ci）
                   merge_method: "squash"|"merge"|"rebase", approval_timeout_s: number|null,
                   notify_on_ask: boolean,          // “成员提问时通知我”（默认 true）；关掉后这个项目的提问 / 审批不发 `notification` send 帧和系统推送（notify 引擎记为 suppressed），卡片、待处理计数和角标照常；notify_user 和验收不受影响
                   lead_review_timeout_s: number}   // 组长判断时限，10–3600，默认 120；到期转给用户
ThreadView      = {id, project_id, no, title, brief, status, queue_position: number|null, pause_reason: string, branch, base_branch /*旧字段*/, pr_number, pr_url, pr_state, summary,
                   merge_error: string|null,  // 验收后没能合并的原因（检查未通过/还在跑、冲突、没有权限…，中文可读）；accept、reject 和合并成功时清空
                   merge_policy: 'pr'|'auto'|'manual',  // 任务实际生效的交付方式（delivery.value；是 report 时给 pr），留给老客户端；review 只在 manual 或有 merge_error 时算“等你处理”（counts.waiting）
                   repos: ThreadRepoView[],   // 每个仓库：{repo, base_branch, branch_created, pr_number, pr_url, pr_state}；pr_number/pr_url = 第一个 PR，pr_state = 汇总
                   auto_approve, opened_by, main_tasks: MainTaskView[],
                   members: EmployeeBrief[],  // 讨论串参与者（shared-members.md §3）：组长、讨论串自己的旧成员、在这里有任务或开过会话的项目成员；busy_elsewhere 只在这里有意义
                   counts: {waiting, questions_open, approvals_open, tasks_total, tasks_done, main_total, main_done},
                   lead_last: {text, at} | null, cost_usd_est: number|null, created_at, updated_at,
                   last_activity_at,                          // 状态变化、讨论串里的消息、它发布的交付物中最新的时间
                   dispatch: {opened_by, at /*讨论串创建时间*/,  // 派发给组长的交接信息（brief 本身看 thread.brief）；brief 为空或是转发的原话（副本已在对话里）时整个为 null
                              source: {message_id: number, content, attachments: AttachmentRef[] /*同 meta.attachments*/, created_at} | null} | null,
                              // source = 触发 open_thread 的用户原话（见 data-model source_message_id），没有关联或已删除时为 null
                   latest_deliverable: DeliverableView | null, // 讨论串发布的最新一个交付物
                   solo: boolean,             // 会话（多仓库会话）的讨论串：组长就是用户直接对话的那一个员工
                   session: {node_id: string|null, runtime, state, cwd, context_used: number|null, context_max: number|null} | null}
                   // session 只对会话：员工最近一个 agent 会话。cwd = 节点上的工作目录（节点上报了 root 时为绝对路径，否则相对守护进程根目录）；
                   // context_used / context_max = 最近一轮结束时的上下文用量和窗口（token，运行时报的分母，不写死）；不提供用量的运行时（Antigravity）或还没结束过一轮时为 null。
                   // 员工每轮上报上下文时推一次 thread 事件。别的讨论串、员工还没开过会话时为 null
MainTaskView    = {id, pos, title, status: "todo"|"doing"|"done", auto_done, tasks_total, tasks_done}
TaskView        = {id, thread_no, main_task_id, assignee, role, claimed_by, kind, instruction, status, depends_on: string[],
                   parent, priority, attempt, summary, branch, head_sha, created_at, claimed_at, finished_at}
QuestionView    = {id, thread_no, asker, task_id, audience: "lead"|"user", kind: "question"|"approval", text, options: string[],
                   detail: {tool_name?, input?, title?, description?, diff?, source?,
                            questions?: [{question, header, multi_select?, options: [{label, description?, recommended?}]}],  // 结构化提问
                            answers?: [{question, header?, selected: string[], other?}], via?: "AskUserQuestion"},
                   blocking, answer, status, decided_by,
                   created_at, answered_at}
MessageView     = {id, role: "user"|"leader"|"employee"|"system"|"error", author,
                   kind: "chat"|"note"|"interrupt"|"todos"|"plan"|"artifact"|"image"|"browser"|"resumed",   // 后六种是对话卡片（architecture.md §6.6）
                   content, meta: {thread_no?, task_id?, opens_thread?: number, employee?, todos?: [{content, status, active_form?}],
                   deliverable?: {id, kind, title, url, hosted, entry, render, version},
                   attachments?: [{id, name, content_type, size}], title?,
                   browser?: {browser_id, target_id}}, created_at}   // image 卡片：员工用 publish_file 发的截图（不是交付物）
                   // browser 卡片：员工在这个会话里第一次有了自己的标签页（browser.md §6），每个员工每个会话一条；只在网页显示，不通知、不计未读、不投递给任何会话
                   // todos 卡片原地更新：同一 id 的 message 事件再来一次，网页按 id 替换
MailView        = {id, sender, recipient, body, created_at}
EmployeeBrief   = {id, name, tier, role, title, runtime, agent_id, node: {id, name, online} | null, look: Look,
                   // agent_id：员工实际用的岗位方案（RoleView.agents[].id，最近一次会话的，或下一次会话起步的）；按员工的岗位副本解析，'' = 它的 runtime 在副本里已没有启用的方案
                   status: EmployeeStatusView | null,
                   thread_no: number|null,    // 组长 / 旧成员 = 自己的讨论串；项目成员 = 当前 claimed / running 任务的讨论串，否则最近干活的讨论串；统筹和闲着的成员为 null
                   sort: number,              // 岗位在岗位模板里的顺序（办公室工位按岗位分排）
                   instance: number,          // 同岗位里的实例编号（dev-2 → 2）
                   busy_elsewhere: boolean}   // 讨论串成员列表里：这个项目成员当前的任务在别的讨论串（thread_no 是哪个），网页显示“在 #12 忙”；其他地方恒为 false
EmployeeStatusView = {state, substate, bubble, bubble_kind, task_id, task_kind, tier, role, since, seq}
                  // state = "queued" 且 substate = "no_runtime"：没有候选节点装好并登录了它的运行时，会话暂存在控制台（data-model.md §2.7），bubble 是原因（如“没有已登录 Codex 的在线节点（在节点上安装并登录后会自动开始）”），bubble_kind = "ask"
Look            = {color, outfit: string, accessory: string, hair: string|null}
                  // outfit/accessory 是字符串，不是枚举：取值 = 当前全局布局 looks.outfits / looks.accessories 的键
                  // （内置 tee|hoodie|suit|coat、none|glasses|headset|cap 必有），服务端保存时按布局校验，422 带 fields
DeliverableView = {id, project_id, thread_no, kind: string, title, url, detail, published_by, created_at, updated_at}
                  // kind 已知集合：doc | design | slides | dashboard | board | data；其他字符串按“链接”卡片显示。pr 不是交付物（PR 记在讨论串上），发布时拒绝
MergeEntryView  = {id, thread_no, task_id, employee, repo, head_branch, status, attempts, error, created_at, updated_at}   // 每个仓库一个条目
CheckView       = {name, status, conclusion, url, summary}
NodeView        = {id, name, online, since, last_seen_at, version, protocol, isolation: "agent_user"|"sandbox"|"none", runtimes: {...}, capacity: {...},
                   active_sessions, parked_sessions, queued, usage: NodeUsage|null, usage_supported, isolated, labels, max_active_sessions, park_after_s, created_at,
                   runtime_status, clis: NodeCLI[]}
                  // runtime_status：守护进程支持 CLI 状态上报（hello.features 含 `runtime_status`，离线时看 last_hello），为 true 时 POST /api/nodes/{id}/recheck 可用，且调度只派该节点上已登录的运行时
                  // clis：最近一次 node.runtimes 上报（at_node_runtimes，按 runtime 排序），旧守护进程为空数组（它发来的 node.runtimes 会被忽略）
                  // usage_supported：守护进程是否支持余量（在线用当前 hello.features，离线用 at_nodes.last_hello.features，里面有 `usage` 为 true，没有记录为 false）；false 时网页不显示“余量获取中…”、也不发悬停刷新，已有的 usage 照常显示
NodeCLI         = {runtime, installed, version?, path?, auth: "subscription"|"chatgpt"|"api_key"|"none"|"unknown", auth_expires_at?, expired, error?,
                   checked_at,   // 守护进程检测时间
                   updated_at,   // 控制台最近一次存到变化的时间
                   ready}        // 已安装、已登录、未过期：可以往这个节点派该运行时的会话
NodeUsage       = {claude?: RuntimeUsage, codex?: RuntimeUsage}   // 节点最近一次 node.usage 上报（protocol.md §9），控制台只存内存：重启后为 null 直到下次上报；节点离线后保留最后一次，用 received_at 判断新旧
RuntimeUsage    = {auth: "subscription"|"chatgpt"|"api_key"|"none", status: "ok"|"error"|"unsupported", plan?, error?,
                   plan_tier?,             // 只有 Claude：pro|max_5x|max_20x|max_other|other（claude auth status 的 planTier）
                   email?,                 // 订阅登录的账号邮箱（API Key 登录没有）；节点接口都只对所有者开放，所以只有所有者看得到
                   windows: [{key: "five_hour"|"weekly"|"weekly_opus"|"weekly_sonnet"|"weekly_model"|"primary"|"secondary"|…, label?, used_percent: 0..100, window_minutes?, resets_at: ISO|null}],  // 最多 8 个
                   fetched_at: ISO|null,   // 守护进程取数的时间
                   received_at}            // 控制台收到上报的时间
                   // 只保留这些字段（不含任何凭证）；used_percent 超出 0..100 会被截到边界，字符串截断（plan 64、error 500、key 64 字节，label 40 个字符；label 是服务方给的显示名，如 weekly_model 窗口的模型名）
RoleView        = {id, tier, role, title, agents: RoleAgent[], runtime, node_ids, description, instructions, model, effort,
                   // agents（#70）：有序的 agent 方案列表，至少一个 enabled，最多 12 个。每个新会话在所有启用方案的 (方案, 节点) 组合里按负载分选
                   // （和 #52 同一套规则：就绪、有空槽、额度阈值、负载分；列表顺序只用于显示和打平）。续接（resume、已有工作区）留在原方案原节点；
                   // 原节点不可用时换方案，换了节点或 runtime 就不 resume，带交接摘要开新会话；成员的 /model 只在同一种 runtime 下生效。
                   // runtime / runtimes / models / model / node_ids 由启用的方案派生（只读意义；旧客户端仍可写：PUT 里 agents 和已保存的相同、
                   // 旧字段不同时，按旧字段重建方案；PUT 不带 agents 也按旧字段生成）
                   permission_mode: "bypass"|"ask",  // 省略 = bypass（直接执行，任何节点）；旧值 auto 读作 bypass；任何层级都按配置（#125）
                   can_delegate, read_only, platform_only, allowed_tools, disallowed_tools, builtin_tools, sandbox, max_turns, task_kinds, look, sort,
                   compact_at_tokens?, compact_focus}
                  // compact_at_tokens（#157）：自动压缩阈值（token，null 或 100000–10000000）；null = 跟随用户默认（RolesBody.defaults），
                  // 默认也没设就用运行时自己的默认。超过模型窗口不拦，由运行时封顶（Claude 窗口 − 33K、Codex 窗口 × 90%）；Antigravity 不支持。
                  // compact_focus：压缩要保留什么；新建的写代码成员没设时给默认重点。#157 前的 context_limit / compact_between_pct /
                  // compact_in_task_pct / clear_after_tasks 不再读写（旧客户端带来的值静默忽略，响应不含；库列保留）
RoleAgent       = {id?, runtime: "claude"|"codex"|"antigravity", model?, node_ids?: string[], enabled: boolean, effort?}
                  // id：岗位内唯一，不带或重复时服务端补（runtime、runtime-2…），之后保持不变；model 空 = 内置默认（统筹 / 组长选这个方案时
                  // 项目或切换指定的模型优先，#151）；node_ids 空 = 任意节点（列出的节点都删了也按任意节点）
                  // effort（#157）：这个方案会话的思考强度，取值同项目指定（Claude low/medium/high/xhigh/max，Antigravity 到 xhigh，
                  // Codex 不能设）；空 = 岗位的 effort。分层：会话里选的 → 项目 / 切换指定的 → 方案的 → 岗位的
                  // read_only：只读会话（Codex = sandbox read-only）；省略 = false（gate 已随审查关在 #119 删除，00850 把原 review/decision 岗位改成 read_only = true）。默认组长 read_only = true（00870 把已有组长落成显式值）。
                  // platform_only：只用平台工具（没有内置的文件和命令工具，不拿仓库凭证）；省略 = false。默认统筹 platform_only = true（00870 落地）。两者任何层级都可以改（#125）。
                  // builtin_tools（#96）：{mode: "all"|"allow"|"deny", tools: string[]}，省略 = all（真正全开）；allow + 空列表 = 只有平台必需工具；列表混放各 runtime 的名字，每个 runtime 只认自己的：allow 的列表非空但没有当前 runtime 认识的名字时这个 runtime 按 all，deny 只处理认识的名字；tools 去首尾空格后去重；写代码会话用，统筹和只读会话仍是固定工具集。
                  // 工具名用 runtime 自己的（Claude 工具名、Codex 的 feature 开关如 shell_tool/view_image/web_search/agents），各 runtime 支持度见 RuntimeInfo.builtin_tools
                  // Team 页规则行显示“只读：git diff/log/show、gh pr view，不改代码”
GitConnectionView = {id, name, kind: "token"|"app", login, installation_id, created_at, permissions, needs_permission_approval,
                   installation_settings_url: string|null}   // App 连接：https://github.com/settings/installations/<id>（组织安装为 /organizations/<org>/settings/installations/<id>）
RepoItem        = {full_name, private, default_branch, used_by_projects: [{id, name}]}   // 仓库下拉，“已被项目使用”标签
```

## 3. 按画板分组

### 3.1 Login（登录 / 注册）

| 方法 | 路径 | 请求 → 响应 |
| --- | --- | --- |
| POST | `/auth/register` | `{email, password}` → 201 `UserView` + 设 cookie（规则同 v1：首个用户或 `AGENT_TEAMS_ADMIN_EMAILS` 为 admin；`registration_open=false` 时 403；重复 409） |
| POST | `/auth/login` | `{email, password}` → `UserView` + cookie（401 `邮箱或密码不对`，停用 403） |
| POST | `/auth/logout` | → 204 |
| GET | `/api/me` | → `UserView` |
| POST | `/api/me/password` | `{current, new}` → 204（新：v1 没有改密码），同时注销其他会话 |
| GET | `/api/me/sessions` / DELETE `/api/me/sessions/{id}` | 查看 / 注销自己的登录会话（新） |
| GET | `/api/me/scheduling` | → `{five_hour_pct, weekly_pct, defaults: {five_hour_pct, weekly_pct}}`：自己的调度阈值（没设过 = 默认 85 / 95），shared-members.md §4.3 |
| PUT | `/api/me/scheduling` | `{five_hour_pct, weekly_pct}`（整数 1～100，两项都要）→ 同 GET；越界或缺项 422。存 `at_users.quota_five_hour_pct` / `quota_weekly_pct`（00430），下一次选节点就生效 |

`/auth/*` 路径与 v1 相同（v1 网页兼容）。

### 3.2 Main（项目工作区：统筹对话 + 讨论串面板）与 Sidebar

| 方法 | 路径 | 说明 |
| --- | --- | --- |
| GET | `/api/projects` | → `ProjectView[]`（置顶优先，再按 `sort_order`、`created_at` 倒序、`id`；发消息、讨论串状态、改设置、置顶都不改顺序；带 `waiting` 用于侧栏数字）。`?q=` 搜索名字/描述 |
| PUT | `/api/projects/order` | 用户拖动排序后保存：`{ids: string[]}`（1–1000 个，同一分组的项目按新顺序，可以只是部分项目）→ 204，发用户事件 `project`（`op: "order"`）。这些项目原来占的 `sort_order` 排序后按新顺序重新分给它们，分组外的项目位置不变。有不是自己的或不存在的 id 404 `not_found`，有已归档的 400 `archived`，空列表 422 |
| PATCH | `/api/projects/{pid}` | 侧栏菜单：`{pinned?, archived?, name?}`（完整字段见 3.6）。`name` 改了就记 `title_source=manual`，之后自动生成的标题不覆盖它；重名 409 `project_exists`，不自动加编号 |
| DELETE | `/api/projects/{pid}` | → 204；关闭全部会话，向用过的节点发 `git.purge` |
| GET | `/api/projects/{pid}/coordinator` | → `{conversation_id, employee: EmployeeBrief, session_state}`；不存在则创建统筹（员工 + 对话），**不立即开会话**（第一条消息时才开） |
| GET | `/api/conversations/{cid}/messages?before=&limit=` | → `{items: MessageView[], next_cursor}`（v1 路径；v2 增加分页参数，不带参数时返回全部以兼容 v1） |
| GET | `/api/conversations/{cid}/turns` | → `TurnView[]`：这个会话全部用户消息的轻量索引（导航条、大纲用），按时间先后，每项 `{id, created_at, preview, attachments, interrupt, reply_preview}`。`preview` 取正文前 120 字；`attachments` 是附件数；`interrupt` 表示插话消息；`reply_preview` 是这条之后、下一条用户消息之前的第一条组长/员工回复的首行（去掉 Markdown 标题、引用、列表符号，最多 120 字，还没回复时为空）。权限和 messages 接口一样，别人的会话返回 404。前端拉一次后，用 message 事件追加新轮次 |
| POST | `/api/conversations/{cid}/messages` | `{content, interrupt?: bool, attachments?: string[], refs?: MessageRef[]}` → 202 `MessageView`。`refs`（最多 10 个）是输入框里用 @ 引用的 `{kind: file\|thread\|deliverable\|memory, repo+path \| no \| id \| name}`：控制台逐个按本项目查（别人的或不存在 → 422），解析成一段“用户用 @ 引用的上下文”接在投递给员工的文字后面（文件：仓库默认分支上的内容，经 GitHub contents API，最多 30000 字节；讨论串：标题、状态、任务说明、总结、组长最新消息；交付物：标题、id、类型、地址、摘要，托管的再加最新一版的文件列表和入口文件内容（html、md、svg、json、csv 等文本类，最多 30000 字节；图片、PDF 只说明类型）及 `read_deliverable` 取回提示；记忆文件：内容），存下的消息只有用户自己的话，`meta.refs` 记下 chip（`{kind, label, …}`）。附件里的文本文件内容同样接在投递文字后面（每个最多 60000 字节），图片和 PDF 作为文件投递。以 `/名字` 开头的消息原样投递，Claude 会话把它当斜杠命令执行（守护进程把岗位技能的短名补成 `agent-teams-skills:名字`，见 `protocol.md` §4.3）。投递到对应员工会话（统筹或组长）；投给统筹的文字末尾带 `[message_id: N]`（消息的 id，统筹据此调用 `forward_to_thread`），存下的消息不带。`interrupt: true` = “插话并打断当前操作”。`attachments` = 本项目已上传附件的 id（最多 20 个，按顺序；#58 起任意类型），有图片时 `content` 可以为空；消息的 `meta.attachments` 记下 `{id, name, content_type, size}`（读消息列表时，已过期或已删除的附件项多一个 `expired: true`），员工收到的是图片内容块（Claude）或本地图片（Codex），见 `protocol.md` §4.3。讨论串已结束（done / failed）时先自动重新打开（同 `POST /api/threads/{tid}/reopen`，备注写“用户发来新消息，讨论串重新打开。”）再投递，组长按旧会话恢复；已归档 → 409 `thread_archived`（先取消归档） |
| POST | `/api/conversations/{cid}/forward` | 把自己在项目对话里发的消息原样转发到讨论串：`{message_ids: int[]（1–20 条，必须是调用者在这个项目统筹对话里的 user 消息，否则 422）, thread_no?: int, new_thread?: {title?, lead_agent?, lead_model?}, note?: string}`，`thread_no` 和 `new_thread` 二选一 → 200 `ForwardView {thread_no, thread_id, title, count, created, duplicate, messages: MessageView[]}`。每条消息（文字、`meta.attachments`、`meta.refs`）复制成讨论串对话里的用户消息，`meta.forwarded_from = {conversation_id, message_id, message_ids, count, index, by: user\|coordinator, note?}`（note 只在最后一条）；组长收到一条投递：开头说明这是用户本人的原话、附言，再逐条列出（文本附件内容和 @ 引用按发送时的规则重新展开，图片和 PDF 作为文件，合计最多 20 个附件，超过 → 422）。讨论串已结束先重新打开再投递（同普通消息），parked / closed 的组长被唤醒；已归档 → 409 `thread_archived`。`new_thread`：开一个新讨论串（标题默认取第一条的第一行），任务说明就是这段转发文字，图片和 PDF 随任务说明一起发给组长；`lead_agent` / `lead_model` 是组长第一次会话的方案和模型（组长岗位里配置过的，含停用的，否则 422 `agent_not_in_role`；#143）。项目对话里留一条备注“已转发 N 条消息到 #12 · 标题”（`meta.forwarded_to = {no, count, created, by, message_ids, key}`，网页点它打开讨论串）。30 秒内把同一组消息再转发到同一处（双击）不重复投递，返回第一次的讨论串和 `duplicate: true`；也支持 `Idempotency-Key`。统筹用平台工具 `forward_to_thread` 做同一件事（`architecture.md` §6.3） |
| POST | `/api/projects/{pid}/attachments` | `{name, data}`（base64）→ 201 `{id, name, content_type, size, sha256, created_at, url}`。#58 之前的上传方式，保留给小文件和没有对象存储的环境：收 PNG、JPEG、GIF、WebP 图片和 PDF（按文件头判断，不信扩展名，每个最多 5 MB），以及 UTF-8 文本文件（md、txt、json、csv、代码等，按扩展名，最多 1 MB，`content_type: text/plain`），否则 422；字节写进对象存储（没配对象存储时 503 `storage_unavailable`）。网页默认走 §3.5.2 的分片直传（任意类型、最多 200 MB），只有对象存储返回 503 时才对 5 MB 以内的文件退回这个接口。输入框粘贴、拖入或从“+ → 添加文件或照片”选择时立即上传，发送时带上 id |
| GET | `/api/conversations/{cid}/commands` | → `{employee, tier, runtime, from: session\|role, commands: [{name, description, argument_hint, source: skill\|plugin}]}`：输入框 “/” 弹出列表里的技能部分。优先用员工最近一次会话 `session.opened.init.commands` 报上来的（岗位技能去掉 `agent-teams-skills:` 前缀），还没有会话时按岗位配置的技能和插件列；岗位没配技能或 Codex 员工为空。平台命令（/model、/effort、/status、/context、/skills、/usage、/memory、/config）由前端自己执行，不经过员工；`hidden` 是岗位不显示的平台命令，`custom: [{name, description, mode: prompt\|passthrough, prompt, source: role\|platform}]` 是岗位的自定义命令加平台内置命令（岗位同名优先；透传命令不给 Codex 和成员）。弹出列表：平台命令 → 自定义 → 技能，输入时名字完全相同或前缀匹配的排在最前（“最佳匹配”） |
| GET | `/api/conversations/{cid}/model` | → `{scope: coordinator\|thread, employee, runtime, model, override, inherited, session, live, members: [{name, tier, runtime, model, override}], agent: {id, runtime, model}, pinned, effort, source: project\|thread\|auto, switch_pending: null\|{agent, runtime, model, since, stage: turn\|transcript}, choices: [{id, runtime, model, enabled, ready, reason}]}`：/model 面板。`model` / `runtime` / `agent` 是员工现在用（或下次打开会话用）的，按 `core.Model` 的优先级算：统筹和组长选定了方案（`pinned: true`；统筹总是 = 项目 `coordinator_pick`，`source: project`；组长 = 在讨论串里切换过或开讨论串时给的项目 `lead_pick`，`source: thread`）时：选的模型（`override`）→ 方案的模型 → 内置兜底；组长没选定（`source: auto`）：岗位方案的模型 → 内置兜底。`effort` 是它用的思考强度（统筹：`coordinator_pick.effort` → 岗位；组长：选定的 → 项目 `lead_pick.effort` → 岗位）。#151 起选择一直保留到下次切换（会话结束、重开都不变）。只有跨 runtime 切换在等旧会话（`stage: turn` 等本轮结束，`stage: transcript` 正在读旧会话记录）时，`agent` / `model` 才是旧会话的，新的在 `switch_pending`；没有会话可等时立刻显示新的。`inherited` 是不考虑用户选择时会用的模型（统筹 / 组长：岗位默认方案、不切换；其他员工：不算 /model）。`choices` 是统筹 / 组长岗位里的全部方案（含停用的，`ready` = 有在线且已登录该 runtime 的候选节点，否则 `reason` 说明）。成员（`members` 里 `tier = member` 的）：员工自己的（/model 设的，即 `override`）→ 岗位模型 → 内置兜底（不受项目设置影响）。内置兜底：Claude 为 `claude-opus-5-6`（Opus 5.6，2.1.21 起；之前为 `claude-opus-5-5`），Codex 为空（交给 Codex CLI 自己的默认）；`session` 是会话上一轮实际用的模型（`at_usage.model`） |
| PUT | `/api/conversations/{cid}/model` | `{model, scope?: lead\|thread, agent?, effort?, reset?, when?: after_turn\|now}` → `{applied: [{employee, model, live}], skipped: [名字], switch?: {from_runtime, to_runtime, how: live\|handoff\|after_turn\|next_open}, state}`（`state` = 改完之后 GET 的结果：跨 runtime 正在读旧会话记录时是 `switch_pending.stage: transcript`，界面直接用它，不再自己猜）。`scope: lead`（默认；统筹对话也用它）切换对话的组长 / 统筹（#143，`orchestrator/switch.go`）：`agent` 是组长 / 统筹岗位里配置过的方案（方案 id，或 runtime 取它的第一个方案；停用的也行，岗位里没有 → 422 `agent_not_in_role`），不写 = 现在的方案；`model` 可以是该 runtime 的任意模型 ID（`''` = 方案默认；该 runtime 跑不了的 ID，比如给 Codex 选 Claude 模型 → 422）；`effort` 不写 = 不变（`''` = 岗位的；带过去的强度目标 runtime 不接受时丢掉），写了但目标 runtime 不接受（Codex 任何强度、Antigravity 的 `max`）→ 422。GET 对不接受岗位强度的 runtime 返回 `effort: ''`。统筹的切换同时写项目 `coordinator_pick`（发用户事件 `project {project_id, op: update}`）；组长的切换写在它自己的员工行上（`pin_agent`），一直保留到下次切换。`reset: true`：组长回到项目 `lead_pick`（自动 = 清掉选择，岗位启用方案纯负载分摊）；统筹必须有方案 → 422 `coordinator_reset`。同 runtime：在跑的会话收到带 `request_id` 的 `session.set_mode`（`how: live`，节点回 `session.mode_set` 后插卡片，失败时模型退回）；没有会话只保存，下次开会话生效（`next_open`；跨 runtime 时开新会话前同样先向旧会话的节点要会话记录，读不到才用交接摘要）；跨 runtime：正在跑回合时默认等它结束（`after_turn`），`when: now` 立即打断，空闲立即切（`handoff`）：关掉旧会话，向旧节点要会话记录（`session.transcript`，protocol.md §4.12），新会话的第一条消息是记录的转写，读不到（节点不支持 / 离线 / 150 秒没回 / 失败）退回交接摘要。切换一直有效（#151）：会话结束、重建、重开都继续用它，直到下次切换。正在读旧会话记录时再切换 → 409 `switch_pending`；普通会话（多仓库会话）→ 409 `model_fixed`（用会话控制）。`scope: thread`（只在讨论串对话，统筹对话 422）写讨论串里和组长同类型的全部成员（`tier = member`）的 `at_employees.model`；组长和其他类型的成员列在 `skipped`。`model` 为空 = 回到设置；只校验模型 ID 格式（`^[A-Za-z0-9][A-Za-z0-9._:/@\[\]-]{0,99}$`）。在节点上有会话的成员马上收到 `session.set_mode {model}`（Claude `Query.setModel`，Codex 下一轮 `turn/start` 带 `model`），从下一轮起生效（`live: true`）；否则下次打开会话时生效。切换状态变化（保存、回执、等待中、完成、失败）发项目事件 `conversation_model`，切换完成时对话里插卡片 `model_switched`（`meta.model_switch: {from: {runtime, model}, to: {runtime, model}, how}`）。审计 `model_change`（含 agent、when、reset） |
| GET | `/api/conversations/{cid}/context` | → `{employee, runtime, instructions_chars, memory_index_chars, memory_files, messages, message_chars, session: {state, model, turns, total, last_turn, cost_usd} \| null}`：/context 面板。token 数来自 `at_usage`（每个回合的 SDK result usage），只算最近一个会话 |
| POST | `/api/sessions` | 会话（多仓库会话，sessions.md）：`{message, title?, repos: [{repo, git_connection_id \| git_repo_id, branch?}], role?, runtime?, model?, node_id?, branch?, permission_mode?, effort?}` → 201 `{project, thread_id, thread_no}`。`repos` 可以为空：员工在节点上的本地文件夹里干，会话钉在开始时的节点上（t48）。`node_id` 指定的节点跑不了所选 agent（要隔离但节点没有、CLI 没装或没登录）时 422（`field: "node_id"`）。`runtime` 是选的 agent，必须是岗位配置的 runtimes 之一（否则 422，`field: "runtime"`），不带 = 岗位的；会话开始后节点、岗位、agent 不能再改。`permission_mode`（`auto`/`default`/`acceptEdits`/`plan`/`bypassPermissions`）和 `effort` 是新会话页选的值，不带 = 会话默认（Claude 自动，模型不支持时手动；Codex、Antigravity 沿用岗位）；按岗位的运行时和模型校验，不合法 422（带 `field`），存进员工的 `session_mode` / `session_effort`。`message` 可以为空，只要带了 `attachments`（都没有 422）。标题（#83）：填了 `title` 记 `title_source=manual`；否则取 `message` 首行截断 40 字（`truncated`）；没有文字时叫「附件会话（N 张图片、M 个文件）」（`fallback`）；重名加「 (N)」，最多到 50。之后员工（leader）的回复入库时，只要标题还是 `truncated` / `fallback`，就取回复正文里第一个 Markdown 一级标题（行首 `# `，不认 `##`，跳过 ``` / ~~~ 代码块，去掉行内标记，截到 40 字）作标题，记 `generated`（条件更新，重名加「 (N)」），并推 project 事件；没有一级标题就不动，之后的回复还能补上；`manual`、`generated` 不再覆盖（`internal/titles`） |
| GET | `/api/session-options?role=&runtime=&model=` | → `SessionOptions {runtime, default_mode, model, modes, models, efforts}`：新会话页的强度和模式菜单（字段同 `SessionControls`）。`role` 为空 = 第一个成员岗位；也可以是组长 / 统筹岗位（#143 切换菜单取模型列表，`runtime` 可以是它任何方案的，含停用的）。`runtime` 为空 = 岗位的第一个，不在岗位里 422；`model` 为空 = 岗位给这个 runtime 配的模型；`models` 取这个用户最近一次同运行时、报过模型列表的会话 |
| GET | `/api/projects/{pid}/session-controls` | → `SessionControls {thread_id, runtime, live, permission_mode, model, effort, pending: {permission_mode?, model?, effort?, since} \| null, error?, modes: [{id, label, hint, applies: now\|next_turn}], models: [{id, name?, description?, efforts, default_effort?, supports_auto, default?}], efforts, node_outdated}`：会话页输入框底部的模型·强度和权限模式菜单。`modes` 已按运行时、模型、岗位、节点过滤好，按顺序编号 1..n；`node_outdated` = 节点守护进程较旧，菜单受限。普通项目 409 `not_session` |
| PUT | `/api/projects/{pid}/session-controls` | `{permission_mode?, model?, effort?}`（只带要改的）→ 同上视图，`pending` 非空 = 切换中，等节点回音（项目事件 `session_controls`）。不合法 422，上一次还没回音 409 `switch_pending`（最多 2 分钟后自动解除，值回到原来的）。只改这个会话，不改岗位 |
| GET | `/api/conversations/{cid}/context/detail` | → `ContextDetailView {supported, runtime, session_id, state, can_refresh, detail, updated_at, model, total_tokens, max_tokens, raw_max_tokens, auto_compact, auto_compact_threshold, categories: [{id, name, tokens, kind}], mcp_tools: [{name, server, tokens, loaded}], mcp_servers: [{server, tokens}], memory_files: [{path, type, tokens}], skills: [{name, source, tokens}]}`：只对会话（多仓库会话）开放，别的对话 404。最近一个会话的上下文细分（protocol.md §4.10 上下文细分，节点每轮结束上报 summary，刷新时 full），存在 `at_agent_sessions.context_detail`。`supported=false`（Codex / Antigravity）时网页整块隐藏；`detail=''`、`updated_at=null` 表示还没上报过；进度条 = `total_tokens / max_tokens`（自动压缩窗口）；`categories` 按 `id`/`kind` 分类（`kind`：used/free/buffer/deferred，deferred 不占窗口） |
| POST | `/api/conversations/{cid}/context/refresh` | → 202 `{refresh_id, session_id}`：向节点发 `session.context_refresh` 取精确值（full），结果到达后发项目事件 `context`（带同一个 `refresh_id`；失败时带 `error`，原细分不变；结果的 `sampled_at` 比已存的细分旧时——比如刷新期间又跑完一轮——也不覆盖，事件不带 `updated_at`），网页再 GET 一次 detail。409：`unsupported`（不是 Claude 会话）、`session_not_running`（会话已停放/关闭，不为刷新拉起进程）、`node_offline`、`node_unsupported`（守护进程太旧） |
| GET | `/api/projects/{pid}/references?q=&kind=` | → `{items: [{kind, label, detail, repo?, path?, no?, id?, name?}], files_note}`：输入框 “@” 弹出列表。文件来自各仓库默认分支的 git trees API（每仓库缓存 5 分钟，最多 20000 个路径），模糊匹配取前 30 个；讨论串、交付物、记忆文件各取前 8 个。读不到仓库时 `files_note` 说明原因，其余照常返回 |
| GET | `/api/voice/config` | 任何登录用户 → `{enabled, provider?, transport?: "relay" \| "webrtc", languages: [{code, name, zh}]}`。`provider` 是当前路由渠道的类型；`languages` 为空表示只能自动识别（豆包）。管理员没开语音输入、路由渠道没有 Key 或控制台解不开 Key 时 `enabled: false`，输入框不显示麦克风。不含 Key 和接口地址 |
| GET | `/api/voice/stream` | WebSocket（默认的"经服务器中转"）。子协议 `["agent-teams-voice", "csrf.<agent_teams_csrf cookie>"]`（浏览器不能给 WebSocket 加请求头，CSRF 令牌放在子协议里；Origin 必须与 Host 一致），`?language=auto\|<code>`。没登录 401、CSRF 不对或跨站 403、语言不在列表 422（都在升级前）。连上后服务器用路由渠道密封的 Key 连上游（OpenAI：`wss://<base>/realtime?intent=transcription` 并发 `session.update`；豆包：`bigmodel_async` 发首包，音频重采样成 16 kHz，事件翻译成同样的格式），上游接受后发 `{"type":"ready","model","client_commits","max_seconds"}`。浏览器发二进制帧（24 kHz 单声道 PCM16 小端，约 100 ms 一帧，单条 ≤ 64 KiB）和 `{"type":"commit"}` / `{"type":"stop"}`；服务器只回 `input_audio_buffer.committed`、`conversation.item.input_audio_transcription.delta/completed/failed`、`error`（只留 `type/item_id/delta/transcript/error{code,message}`，Key 被替换成 `***`）。结束前发 `{"type":"error","fatal":true,"error":{code,message}}`：`voice_disabled`、`rate_limited`（每人每分钟 20 路）、`voice_too_many`（每人同时 2 路，Valkey 计数，跨副本）、`voice_unreachable` / `voice_key_rejected` / `voice_model_not_granted`（豆包账号没开通该模型）/ `voice_busy` / `voice_upstream` / `voice_timeout`（10 秒内连不上上游或会话没被接受）、`voice_idle`（30 秒没收到消息）、`voice_max_duration`（5 分钟）、`voice_too_fast`、`voice_bad_frame`、`voice_upstream_closed`、`voice_protocol`。审计 `voice_stream_start` / `voice_stream_stop`（模型、语言、时长、音频秒数、commit 次数、结束原因；没有声音和文字）。详见 `voice.md` |
| POST | `/api/voice/session` | 仅"浏览器直连"模式使用，只对支持直连的渠道类型（OpenAI）有效，否则 409 `voice_no_direct`。`{language?: ISO-639-1 \| "auto"}` → `{provider, transport: "webrtc", connect_url, client_secret, expires_at, model, language, client_commits}`：控制台用平台的 OpenAI Key 调 `POST /v1/realtime/client_secrets` 签一个 120 秒的转写会话临时密钥（`ek_…`），浏览器拿它直接和 OpenAI 建 WebRTC（声音不经过平台）。每人每分钟 20 次（429 + `Retry-After`）；语言不在列表里 → 422；没开 → 404 `voice_disabled`；OpenAI 拒绝 Key → 502 `voice_key_rejected`。审计 `voice_session`（只记模型、语言、会话 id）。详见 `voice.md` |
| GET | `/api/attachments/{id}` | 附件本身（文本文件为 `text/plain; charset=utf-8`）（只给项目所有者；`X-Content-Type-Options: nosniff`、`Content-Security-Policy: default-src 'none'; sandbox`）。聊天记录里的缩略图用它 |
| POST | `/api/attachments/{id}/save-shared` | `{path, overwrite?: false}` → 200 `UploadedSharedFile`（同共享文件上传 complete 的返回）。把附件复制成所属项目的共享文件（对象存储内复制，不经过控制台），只给项目所有者；同名 409 `file_exists`（`overwrite: true` 覆盖）、超配额 409 `quota_exceeded`（说明里带已用量）、已过期 410 `attachment_expired`、还没归到项目的附件 404。成功算一次使用，顺延附件保留期（#58 D6） |
| POST | `/api/uploads`、`/api/uploads/{upload_id}/parts`、`/api/uploads/{upload_id}/complete`；DELETE `/api/uploads/{upload_id}` | 不带项目的附件上传（新建普通会话的第一条消息用），body、返回值和分片流程与 `/api/projects/{pid}/uploads…` 完全一样，`kind` 只能是 `attachment`（否则 422）。对象放在 `users/<uid>/attachments/<id>`，`at_attachments.project_id` 为空；只有上传者本人能续传、完成、取消和预览；没用上的照常 24 小时后过期清理。`POST /api/sessions` 的 `attachments: string[]` 在建项目的同一事务里把它们归到新项目（必须是本人的、ready、未过期、还没归属项目，否则 422；过期 410 `attachment_expired`，都不建会话），第一条消息带上它们投递（规则同普通消息；排队期间过期的只显示不投递，并告诉员工） |
| POST | `/api/conversations/{cid}/interrupt` | → 202。中止该对话员工的当前回合（停止按钮） |
| GET | `/api/projects/{pid}/threads?status=&group=waiting\|active\|done` | → `ThreadView[]`（右侧讨论串列表：等你处理 / 进行中 / 已完成，归档的折叠在底部“已归档 N”里）。**列表形式**（#75，`/search`、`/overview` 的 `threads` 同样）：`brief`、`summary`、`lead_last.text`、`dispatch.source.content` 截到 300 个字符，截过的讨论串 `truncated: true`；已结束（done / failed / archived）的讨论串，`members[].status` 为 null。详情一律用 `GET /api/threads/{tid}`（完整，`truncated: false`）。SSE `thread` 帧带的是完整视图 |
| GET | `/api/projects/{pid}/waiting` | → `{questions: QuestionView[], reviews: ThreadView[]}`（跨讨论串的“等你处理”：给用户的未关卡片 + 等用户的 review 讨论串，即 manual 或有 merge_error 的；和 `ProjectView.waiting` 同一口径） |
| POST | `/api/conversations/{cid}/questions/{qid}/answer` | `{answer?, answers?, reason?}`；审批用 `answer` = `allow`、`deny`、`allow_always`，可附 `reason`（拒绝理由，发给员工）；提问用 `answer`（文字）或 `answers: [{selected: string[], other?}]`（结构化提问，按问题顺序，对不上卡片 → 422 `validation`）→ `QuestionView`（v1 路径，语义扩展） |
| GET | `/api/conversations/{cid}/questions?status=open\|all` | → `QuestionView[]`（v1 路径） |
| GET | `/api/projects/{pid}/search?q=&no_events=` | 搜索消息、讨论串标题、任务、交付物（PG `tsvector` + `pg_trgm`，中文用 trigram）→ `{threads, messages, tasks, deliverables}`；`no_events=true` 时消息结果不含平台写的系统事件（`kind=event`） |

讨论串详情面板（右侧展开）用 3.3 的接口。面板顶部是面包屑“讨论串 > #12 标题”（点“讨论串”回列表），下面四个页签（#119 起“任务”页换成“子代理”页，见 3.3a）：**进度**（为什么在等、每个员工此刻在做什么——工具和命令来自 `status` 事件的 bubble，等审批的员工下面直接是放行 / 拒绝卡片——以及实时“动态”，默认只显示最后几条，可展开）、**任务**、**交付物**（本讨论串的设计稿、文档、文件卡片，点开进查看器）、**成员**。面板宽度可拖动（默认 440 px，最窄 340 px，最宽给统筹对话留 80 px 窄条），列表和打开的讨论串共用同一个宽度，进出讨论串时面板边缘不动；宽度按用户记在浏览器 localStorage，双击拖动条恢复默认。统筹对话被挤到不足 360 px 时显示成可点击的窄条，点它关掉讨论串并把面板收窄到统筹对话够用的宽度。中间统筹对话里讨论串卡片下面显示一行实时状态（谁在跑什么 / 等你审批几条）。

### 3.3 Thread（讨论串详情：计划与子代理）与 MobileThread

| 方法 | 路径 | 说明 |
| --- | --- | --- |
| POST | `/api/projects/{pid}/threads` | `{title, brief, roles?: [{role, count}]}` → 201 `ThreadView`（用户直接开串，跳过统筹）。**`roles` 的含义变了**：以前是按岗位覆盖这个讨论串的人数，现在成员只是定义（没有编制），`roles` 只取岗位名，**限定**组长只能用这些岗位的定义 spawn 子代理（`only_roles`），`count` 忽略；不传 = 所有岗位。传了模板里没有的岗位 → 422 |
| GET | `/api/threads/{tid}` | → `ThreadView`（完整，不截断） |
| PATCH | `/api/threads/{tid}` | `{title?, status?: "paused"|"running"|"archived", auto_approve?, goal?, milestone_id?}` → `ThreadView`。`goal` = 一句话目标，改了会通知组长（redesign.md §2「改任务目标」）；`auto_approve` = “本讨论串内全部放行”（只影响 `ask` 岗位，任何节点都能开；打开时一并放行当前所有待审批，并审计） |
| POST | `/api/threads/{tid}/archive` | → `ThreadView`。归档：讨论串结束（会话关闭、节点上的检出按 `git.cleanup keep_unpushed` 清理），从主列表移到“已归档”，记下归档前的状态（`at_threads.archived_from`）。已结束的讨论串（done / failed）常用它在“解决后归档” |
| POST | `/api/projects/{pid}/threads/batch` | `{action: "complete"\|"archive"\|"unarchive"\|"reopen"\|"pin"\|"unpin", ids: string[]（1～200 个）}` → `{done: [{id, no}], skipped: [{id, no, code, reason}]}`。逐个执行，互不影响；统筹只收一条汇总。细节见 `redesign.md` §3 |
| POST | `/api/threads/{tid}/complete` | body `{summary?}` → `ThreadView`。用户把讨论串标记为完成（组长做完了但没自己收尾）：状态改成 `done`（和 finish 同一条路径：会话关闭、未答卡片取消、检出清理），协调员收到 `[Thread #n · 标题 · done] 用户在页面上把讨论串标记为完成。`。已是 done → 原样返回；failed / archived → 409 `thread_not_active`；PR 等待接受/拒绝（review）或正在合并 → 409 `pr_awaiting`；还有 merge_branch 在等 CI → 409 `merge_in_progress` |
| POST | `/api/threads/{tid}/reopen` | → `ThreadView`。重新打开 done / failed 的讨论串：状态回到 `running`（运行中的讨论串已达上限时为 `queued`），`finished_at` 清空，旧总结写进讨论串里一条 `note`（`meta.reopened = true`、`meta.previous_summary`）后清空，停滞检查重新计数，协调员收到 `[Thread #n · 标题 · running] 用户重新打开了讨论串 #n。`。不立即开会话：下一条消息唤醒组长（按 SDK 会话 id 恢复旧对话，节点丢了记录时用回顾），恢复后的第一条消息带“[平台] 讨论串已重新打开，接着之前的对话继续。”。已合并 / 已关闭的 PR 成为历史：对应仓库行和讨论串的 `pr_number`/`pr_url`/`pr_state` 清空，`open_pr` 可以为新改动再开 PR、`finish` 重新按“有无改动”判断；PR 已合并的仓库同时忘掉讨论串分支（`branch_created = false`），提交后在 GitHub 上删除旧分支，新的工作从更新后的基准分支重新切出；已关闭未合并的 PR 保留分支和提交。还在进行中 → 原样返回；archived → 409 `thread_archived`（先 `unarchive`，done/failed 归档的会回到原状态，再重新打开） |
| POST | `/api/threads/{tid}/unarchive` | → `ThreadView`。done / failed 归档的回到原状态；进行中归档的回到 `paused`（`pause_reason = "user"`），点“继续”接着做。没归档 → 409 `not_archived` |
| DELETE | `/api/threads/{tid}` | → 204。关闭全部会话，向用过的节点发 `git.cleanup`（`keep_unpushed: false`，未推送的改动也删）和 `git.purge projects/<pid>/threads/<no>`，删除成员和子代理分支（`thread/<no>/agent/*`）；讨论串、员工、run、任务、对话、审批记录一并删除（级联），交付物留在资料库（`thread_no` 变成 null）。SSE 发 `thread {deleted}`。网页上先弹确认框 |
| GET | `/api/threads/{tid}/main-tasks` | → `MainTaskView[]` |
| PATCH | `/api/threads/{tid}/main-tasks/{mid}` | `{status}`（用户手动打勾/取消） |
| GET | `/api/threads/{tid}/tasks?status=&main=` | → `TaskView[]`，只读：历史讨论串（有 `at_tasks` 记录的）的旧任务列表。#119 起任务的取消、重试接口已删除 |
| GET | `/api/threads/{tid}/members` | → `EmployeeBrief[]`（含实时状态） |
| POST | `/api/threads/{tid}/members/{name}/interrupt` | 打断某个成员的当前回合 |
| POST | `/api/threads/{tid}/members/{name}/message` | `{content}` → 直接给成员发话（以“用户”身份，进该成员会话，同时记到讨论串对话里）。讨论串已结束（done / failed）时先自动重新打开；已归档 → 409 `thread_archived` |
| GET | `/api/threads/{tid}/mail?before=` | → 分页 `MailView` |
| GET | `/api/threads/{tid}/activity?before=&actor=` | → 分页 activity（来自 `at_events`，v1 不落库；`actor` 只看一个员工或 run，run 的 actor = handle）。“进度”页的动态列表先拉这里，之后由 SSE `activity` 追加 |
| GET | `/api/threads/{tid}/merge-queue` | → `MergeEntryView[]`（merge_branch 的合并记录和历史讨论串的合并队列条目） |
| GET | `/api/threads/{tid}/checks` | → `CheckView[]`：现查 GitHub 上每个 PR 当前提交的检查（最多等 5 秒，同一任务缓存 15 秒）；没有 PR、没有 `checks: read`、单独添加的仓库、出错或超时 → `[]` |
| POST | `/api/threads/{tid}/open-pr` | `{title?, body?, force?: bool}` → `ThreadView`（Thread 页“开 PR”按钮；每个已有讨论串分支、还没有 PR 的仓库各开一个，base 为本讨论串在该仓库的基准分支，409 `nothing_to_pr` = 还没有合并进任何仓库的改动；前提同组长 `open_pr`：无 `merging` 条目、主任务全部 done（`force` 可跳过这一条）；标题/正文缺省时平台由讨论串标题、主任务和小任务总结生成；409 `pr_exists`、409 `merge_in_progress`） |
| POST | `/api/threads/{tid}/accept` | → 200 `ThreadView`，立即返回，不在请求里调 GitHub：讨论串必须是自己的、在 `review`、有未合并的 PR（没有 PR → 409 `no_pr`；不在 review 或 PR 已合并/关闭 → 409 `not_in_review`），然后 `pr_state` 置为 `accepting`、清空 `merge_error`（推 `thread` 事件）。已经是 `accepting` 时原样返回，不会重复合并（同一进程内去重；跨副本靠讨论串行锁，合并前在锁里再确认一次 `pr_state`，已被别处合并的 PR 算成功）。交付方式是 `manual`：合并循环等 PR 必需 check 通过后按 `merge_method` 合并 → `pr_state = merged`、讨论串 done；GitHub 4xx（无权限、405 不可合并、409 冲突等）→ `pr_state` 回到 `open` 并写 `merge_error`；限流和 5xx / 网络错误下一轮自动重试。`pr` / `auto`：accept = “不等了，现在合并”，平台在后台（最长 3 分钟）检查并合并：check 还在跑或没通过、GitHub 4xx、5xx 或网络错误、超时 → `pr_state` 回到 `open`、原因写进 `merge_error`，由用户再点 accept 重试；GitHub 限流（429，或正文含 rate limit 的 403）不算失败，讨论串保持 `accepting`，交给合并循环下一轮接着重试。合并前若用户已 reject，合并停止，失败也不会覆盖 reject 的结果。check 失败时组长也会收到通知、讨论串回到 running（组长修好后用 finish / open_pr 重新提交到 review）；PR 上没有出现要求的 check（on_missing=fail）时讨论串留在 review，只写 merge_error、不通知组长 |
| POST | `/api/threads/{tid}/reject` | `{reason}` → `ThreadView`（原因发给组长，回到 running，清空 `merge_error`；不在 review → 409 `not_in_review`；`pr` / `auto` 下也可用，在完成或合并前拦下） |
| GET | `/api/threads/{tid}/usage` | → `{cost_usd_est, tokens: {...}, by_employee: [...]}` |

讨论串里的员工碰到 Claude **使用限额**（`session.event` 的 `rate_limited` 带 `retry_at`，且离现在至少 2 分钟；几秒的 API 重试不算）时，平台记下等待（`at_rate_limit_waits`），把讨论串暂停成 `status = "paused"`、`pause_reason = "rate_limit"`，等待期间该员工回合结束不再催（不发“任务还没完成”的提醒）。到 `retry_at` 后：项目开了 `auto_resume` 就恢复讨论串，并给碰到限额的员工发一条系统消息让它从中断处继续；没开则只清掉等待，讨论串保持暂停，由用户手动继续。统筹碰到限额同理（没有讨论串可暂停，到点只发消息）。

和组长的对话就是该讨论串的 `conversation_id`（= `tid`），复用 3.2 的消息接口。

### 3.3a 子代理（#119）

讨论串详情里的子代理面板（取代任务面板）和移动端底部抽屉用这组接口。契约、`AgentRunView` / `AgentRunDetail` 字段见 [subagents.md](subagents.md) §7；handler 只解析、授权、映射错误，规则在 `agentrun`。

| 方法 | 路径 | 说明 |
| --- | --- | --- |
| GET | `/api/threads/{tid}/agents?status=&group=` | → `{items: AgentRunView[]}`，按 handle 顺序；`status` 可多值 |
| GET | `/api/threads/{tid}/agents/{handle}` | → `AgentRunDetail`（`AgentRunView` + 指令、仓库和 base sha、inputs、`output_tail`、`entries` 和 `entries_source`）；`entries` 是 run 的对话（最近 500 条，旧的在前）：有未过期的归档（`transcript_key`）就从对象存储读，`entries_source = archive`，`id` 是节点的 `seq`；否则（#165 之前的 run、没配对象存储、旧守护进程、归档已过期或读不出来）从指令、发给它的消息、活动和结果拼，`entries_source = legacy`，`id` 为负。读归档失败不报错；会话流用现有 `GET /api/sessions/{sid}/stream` |
| POST | `/api/threads/{tid}/agents/{handle}/message` | `{content (1–50000 字), attachments?: string[]}` → 202 `AgentRunView`。以用户身份给 run 发消息，同时抄送组长（“[用户 → a17] …”）；已完成的 run 会重开会话接着做 |
| POST | `/api/threads/{tid}/agents/{handle}/cancel` | `{reason?}` → `AgentRunView`。取消 run（网页 ConfirmAction），通知组长，`error_kind = cancelled_by_user` |

错误：run 已终态 409（`agentrun.ErrFinal`）；没有这个 handle 404；引擎没接线时 message / cancel 返回 503。`GET /api/projects/{pid}/office` 的快照另有 `runs: OfficeRun[]`（未结束的 run：handle、def_kind、def_name、thread_no、status）。

### 3.4 Overview（项目首页：讨论串一览）

| 方法 | 路径 | 说明 |
| --- | --- | --- |
| GET | `/api/projects/{pid}` | → `ProjectView` |
| GET | `/api/projects/{pid}/overview` | → `{project: ProjectView, threads: ThreadView[], waiting: {questions, reviews}, recent_deliverables: DeliverableView[], memory: MemoryBrief[] (MEMORY.md 在前，最多 6 个), usage_7d: {cost_usd_est, by_day: [...]}, nodes: NodeBrief[]}`（一个请求出首屏） |

### 3.5 Deliverables（交付物一览）

| 方法 | 路径 | 说明 |
| --- | --- | --- |
| GET | `/api/projects/{pid}/deliverables?kind=&thread=&q=&cursor=&no_images=&ids=` | → `{items: DeliverableView[], next_cursor, storage_bytes}`；`ids=dl_a,dl_b`（逗号分隔，最多 50 个）只返回其中属于这个项目的交付物，不存在或别的项目/用户的 id 直接不在结果里（网页用它把消息正文里提到的交付物 id 画成卡片，#60）；`thread=<no>` 返回该讨论串发布的全部交付物（组长和成员的都算；讨论串交付物视图和结束后的汇总用它）；`q` 搜索标题和 `detail.summary`（`pg_trgm`）；`no_images=true` 不返回截图不再算交付物之前发布的托管图片（`detail.hosted` 且 `render = image`），网页的交付物区、资料库和讨论串交付物视图都带上它，按 id 查看的查看器不带；`storage_bytes` = 项目托管文件（每个版本都算）占用的字节数，资料库底部“已使用” |
| POST | `/api/projects/{pid}/deliverables` | `{kind, title, url, thread_no?}` → 201（用户手动登记链接）；`kind = pr` → 400 `pr_not_deliverable`（PR 由平台在讨论串上自动跟踪，不是交付物） |
| POST | `/api/projects/{pid}/deliverables/request` | `{kind, brief}` → 202 `MessageView`（“新做一个”磁贴） |
| PATCH / DELETE | `/api/deliverables/{id}` | 改标题 / 删除 |
| POST | `/api/projects/{pid}/library` | 资料库“添加”：`{name, data: base64, title?}` → 201 `DeliverableView`。单个文件，只收 html、md、pdf、txt、json、csv（扩展名白名单，≤ 5 MB；截图、图片和 SVG 不是交付物，一律 422 `validation`），存成托管交付物第 1 版：`published_by = "user"`，`detail = {by: "user", hosted: true, version: 1, entry, content_type, render, files: 1, size}`，`kind` 按渲染方式（html → design，Markdown/PDF/文本 → doc，json/csv → data），之后和员工发布的文件一样经签名 URL 沙箱访问 |
| GET | `/api/deliverables/{id}/files?version=` | 托管交付物（`detail.hosted`）的一版（默认最新）→ `{deliverable_id, version, versions: [{version, files, size, published_by, publisher_thread_no?, created_at}]（新到旧；`publisher_thread_no` = 发布这一版的员工所在讨论串）, entry, render: html\|markdown\|image\|pdf\|text, files: [{path, content_type, size, sha256}], base_url, entry_url, expires_at, isolated}`；`base_url` 是 2 小时有效的签名目录 URL（`architecture.md` §6.5），`isolated` = 配置了 `AGENT_TEAMS_ARTIFACT_ORIGIN` |
| GET | `/api/deliverables/{id}/comments` | → `{items: [{id, version, text, sent_to, created_at, attachments: AttachmentRef[]}]}`（附件过期的带 `expired: true`） |
| POST | `/api/deliverables/{id}/comments` | `{text, version?, attachments?: string[]}` → 201：`attachments` 是本项目附件 id（最多 20 个，随批注一起投递，算一次使用；别的项目的 404、过期 410）。保存并作为消息投递给被批注那一版（默认最新版）的发布员工，不在了给他讨论串的组长（消息里带 `read_deliverable` → 修改 → `publish_file` 的改稿方法），`sent_to` 是收到它的员工 |
| GET | `/files/<token>/<path>` | 签名 URL 下的文件（不需要 cookie；CSP sandbox、nosniff，见 `architecture.md` §6.5） |

**“新做一个”磁贴**（设计、文档、幻灯片、看板 dashboard、白板 board）：不是新流程，而是给统筹发一条模板消息。`POST …/deliverables/request` 等价于 `POST /api/conversations/<统筹对话>/messages`，正文 = `做一个<kind 的中文名>：<brief>`（例如“做一个幻灯片：给投资人的 v2 进展介绍”），`meta.request_kind = <kind>`；统筹照常决定是否开讨论串，产出由员工 `publish_deliverable(kind, …)` 登记。前端在弹出框里收 `brief`，提交后跳到 Main 页的统筹对话。

网页里“资料库”就是这个列表：主界面右侧的面板（`/projects/:pid?panel=library`）和全屏页 `/projects/:pid/deliverables`，表格列 名称 / 所有者（`published_by`，`user` 显示为“你”）/ 修改日期 / 大小（`detail.size`）/ 类型（托管文件按扩展名，其余按 kind），可按类型筛选、搜索、切换网格。

PR 不在资料库里：它的状态在 `ThreadView.repos[].pr_*` 上，由平台轮询 / webhook 更新。设计类和托管交付物（员工用 `publish_file` 发布）在查看器 DesignViewer（`/projects/:pid/deliverables/:id`）里打开：HTML 在 sandbox iframe 里，Markdown 安全渲染，图片内联（只有截图不再算交付物之前发布的旧数据），可切换版本，批注发回给员工。

### 3.5.1 项目文件（共享文件页）

项目文件是用户共享文件夹（`shared-folder.md`）里的 `projects/<pid>/`，也就是员工工作目录里的 `.project-files/`。控制台用平台密钥经 S3 读写，不进 git，没有配额以外的限制（容量见 `AGENT_TEAMS_FS_CAPACITY_GB`）。路径相对项目目录、`/` 分隔、≤ 1024 字节，不能有空段、`.`、`..`、反斜杠和控制字符（`userfs.CleanPath`，不合法 422）。`.deliverables/` 是交付物版本，只能看，写入、删除、建文件夹一律 403 `managed_folder`。用户的共享文件夹没开或不可用时，列表返回 `available: false` 和原因，其余接口 409 `folder_unavailable`。别人的项目一律 404。

| 方法 | 路径 | 说明 |
| --- | --- | --- |
| GET | `/api/projects/{pid}/files?dir=` | → `ProjectFiles {available, reason?, dir, entries: FileEntry[]}`，文件夹在前、再按名字；`FileEntry = {name, path, dir, size, content_type?, mod_time}`。项目目录还不存在时是空列表 |
| POST | `/api/projects/{pid}/files` | `multipart/form-data`：一个或多个 `file` 部分；可选 `dir`；可选 `path`（要么不给、用文件名，要么每个文件一个、按顺序，可带子目录，相对 `dir`）→ 201 `{files: FileEntry[]}`，同名替换。请求体上限 1 GiB，网页按批发送。一次上传不是原子的：中途某个文件写失败时，它之前的文件已经写进去了、不会撤回，错误码是 `upload_partial`，`detail` 里列出失败的路径和已经写入的路径（第一个文件就失败时是原来的错误） |
| GET | `/api/projects/{pid}/files/download?path=` | 文件内容：总是 `Content-Disposition: attachment`、`nosniff`、`Content-Security-Policy: default-src 'none'; sandbox`、`Cache-Control: private, no-store`；HTML、SVG、XML、JS 以 `application/octet-stream` 发送。没有 404 |
| DELETE | `/api/projects/{pid}/files?path=` | 204：删一个文件，或一个文件夹连同里面的一切。没有 404；`path` 是项目目录本身（`/`、`//`）422 |
| POST | `/api/projects/{pid}/files/folders` | `{path}` → 204：建文件夹（含上级）；项目目录本身 422 |
| POST | `/api/attachments/{id}/save-shared` | `{path, overwrite?}` → `FileEntry`：把附件存进项目文件；同名 409 `file_exists`（除非 overwrite），附件过期 410，项目目录本身 422 |

删项目时（`DELETE /api/projects/{pid}`），行删掉提交之后再尽力删卷里的 `projects/<pid>/`（含 `.deliverables/`），失败只记日志。

### 3.5.2 分片直传（附件，#58）

浏览器把附件直接 PUT 到对象存储（RustFS，S3 兼容），控制台只签名、记账，字节不经过控制台；
没配对象存储（`AGENT_TEAMS_S3_*`）时 `create` 返回 503 `storage_unavailable`，网页对 5 MB 以内的附件退回 `POST /api/projects/{pid}/attachments`。

| 方法 | 路径 | 说明 |
| --- | --- | --- |
| POST | `/api/projects/{pid}/uploads` | `UploadCreate {kind: attachment, name（≤ 300 字符）, size（精确字节数，≤ 200 MB，超过 413 `file_too_large`）}` → 201 `UploadSession {upload_id, kind, id, part_size, parts, expires_at}`。`upload_id` 是 `img_…`（同时就是附件 id）；`part_size` 固定 16 MB，`parts` = ⌈size / part_size⌉（空文件 1 片）。每个用户同时进行中的上传（按声明大小）最多 16 个、共 2 GB，超出 429 `too_many_uploads`（`core.MaxUploadsInFlight` / `MaxUploadBytesInFlight`）。24 小时没完成的上传由 blobgc 取消清理 |
| POST | `/api/projects/{pid}/uploads/{upload_id}/parts` | `{numbers: int[]}`（一次最多 100 个）→ `{urls: [{number, url}]}`：每片的预签名 PUT 地址，1 小时有效。每片的确切长度（前面各片 `part_size`，最后一片是剩余字节）签进了地址，长度不符的 PUT 会被对象存储拒绝。网页消息框的附件同一页面同时最多传 4 个（`UPLOADS_AT_ONCE`）（其余排队，免得撞上 429 `too_many_uploads`），每个文件 3 片并发、单片失败重试 3 次，地址过期（403/400）时重新取 |
| POST | `/api/projects/{pid}/uploads/{upload_id}/complete` | `{parts: [{number, etag}]}`（PUT 响应头里的 ETag；RustFS 的 CORS 已暴露 ETag，来源放行 `*`：预签名地址本身就是鉴权、请求不带凭证，桌面 `app://bundle`、iOS `capacitor://localhost`、安卓 `https://localhost` 都直传，见 attachments-rollout.md §3.1）→ `UploadDone {kind, attachment?: AttachmentView}`。控制台完成分片合并，核对对象大小（不符 422 `size_mismatch`，对象删除），附件按前 512 字节嗅探类型（png/jpeg/gif/webp/pdf 以嗅探为准，其余按扩展名，未知 `application/octet-stream`；浏览器声明的类型不采用），sha256 由后台任务流式补算（算出之前为空）。片不全 409 `upload_incomplete`；重复 complete 安全 |
| DELETE | `/api/projects/{pid}/uploads/{upload_id}` | 204：取消（abort 分片上传、删暂存行）。已完成或不存在 404 |
| POST … | `/api/uploads…` | 不带项目的附件上传（新建普通会话用），见 §3.2 |

附件的保留期：最后一次使用后 `AGENT_TEAMS_ATTACHMENT_TTL`（默认 24 小时）。发消息、转发、派任务、批注、网页或节点下载、存到项目文件都算使用，会把 `at_attachments.expires_at` 顺延；到期后 blobgc 把附件标成 `expired`、删掉字节和对象，行保留：消息里显示“已过期”，`GET /api/attachments/{id}` 返回 410 `attachment_expired`，再引用它的发送被拒（410）。

节点用的接口（节点令牌 `Authorization: Bearer`，不是 huma 接口；错误体 `{detail, code, status}`）：

| 方法 | 路径 | 说明 |
| --- | --- | --- |
| GET | `/nodes/attachments/{id}/url` | 节点投递附件前现取下载地址（session.send 只带附件引用，地址不进可重放的节点命令）：→ `{size, sha256, name, content_type, url?, expires_at?}`，`url` 是 15 分钟有效的预签名 GET；#58 之前字节还在库里的附件没有 `url`，节点退回 `GET /nodes/attachments/{id}`（流式输出字节）。只能取本节点所属用户的项目附件；算一次使用。过期 410 `attachment_expired`，不存在 404，没配对象存储 503 |
| PUT | `/nodes/runs/{run_id}/transcript` | 子代理 run 结束时节点上传它的对话归档（protocol.md §4.13，收到 `session.archive` 后）：body 是 gzip 的 JSONL（每行一个 `RunEntry`），`X-Content-SHA256` = body 的 sha256，最大 32 MB。只接受这个 run 当前所在的节点（别的节点、不存在的 run 404），摘要不符 400，过大 413，没配对象存储 503；成功 204。写到 `projects/<pid>/runs/<run_id>/entries.jsonl.gz`（同一 run 再传覆盖），`at_agent_runs.transcript_key` / `transcript_expires_at` = 现在 + 30 天 |

### 3.6 NewProject 与 ProjectSettings

| 方法 | 路径 | 说明 |
| --- | --- | --- |
| POST | `/api/projects` | `{name, description?, context?, repos?: RepoRef[], work_mode?, auto_approve?, delivery?, first_message?, coordinator_pick?, lead_pick?}` → 201 `ProjectView`。`first_message` 有值时投递给统筹（v1 是新建对话再发消息）；`coordinator_pick` 是统筹用的方案、模型、思考强度（`agent` 不写 = 统筹岗位第一个启用方案），`lead_pick` 是新讨论串组长起步的（不写 = 自动），校验同 PATCH（#151）。旧字段 `merge_policy` 接受但忽略；`coordinator_agent`（= `coordinator_pick.agent`）、`coordinator_model`、`thread_model`、`thread_codex_model` 仍接受，映射规则同 PATCH（deprecated） |
| PATCH | `/api/projects/{pid}` | `name, description, context, pinned, archived`，`repos?: RepoRef[]`（整体替换并保持顺序，`[]` 解绑全部；每个仓库要有能访问它的连接，重复 422）+ `work_mode, auto_approve, delivery, office_layout`（老客户端带 `merge_policy` → 422，整个请求不生效；`delivery.notify_on_ask` = “成员提问时通知我”；`auto_approve` 只影响 `ask` 岗位，任何节点都能开）+ `icon`（`''`、一个表情或 `color:#RRGGBB`，其他 422）、`coordinator_pick` / `lead_pick`（`AgentPick`，#151）、`auto_resume`、`workflows_enabled` / `workflows_disabled`（整列替换；每个 id 必须是自己的流程，否则 422，去重，每列最多 20 个；见 `workflows.md`）。Pick 校验（只校验这次请求涉及的那一份，另一份原样保留；422 字段级错误，路径如 `coordinator_pick.agent`）：`agent` 必须是对应岗位（用户的统筹 / 组长岗位，没有就用内置的）里的方案（id 或 runtime，含停用的；保存时换成方案 id），`coordinator_pick.agent` 不能为空；`model` 格式合法且该方案的 runtime 能跑，`lead_pick` 自动时 `model` 必须为空；`effort` 在枚举里，并且是该方案 runtime 接受的岗位强度（Codex 不接受任何强度，Antigravity 最高 `xhigh`）。其他字段保存成功之后，`coordinator_pick` 变了 → 统筹立刻按和对话里切换相同的方式切过去（有会话按 #143 交接，没会话下次用新方案；切换的错误码同 PUT /model，例如正在迁移会话记录时 409 `switch_pending`），发 `conversation_model`；`lead_pick` 只影响之后新开的讨论串（open_thread / 转发显式指定的 `lead_agent` 优先）。给旧客户端：`coordinator_model` → `coordinator_pick.model`（现方案跑不了就换成第一个能跑的启用方案）；`thread_codex_model` / `thread_model` → `lead_pick` = 组长岗位第一个启用的 Codex / Claude 方案 + 该模型（两个都有时 Claude 优先；岗位没有该 runtime 的启用方案时忽略；`''` 让该 runtime 的 `lead_pick` 回到自动）；`thread_effort` → `lead_pick.effort`（都标 deprecated）。成员和子代理只按自己的岗位方案，不受项目设置影响 |
| GET | `/api/projects/{pid}/usage?days=7` | 项目用量（`at_usage`，每个回合结束时 SDK 报告的 token 和费用）→ `{days, cost_usd_est, tokens: {input, output, cache_read, cache_write}, turns, by_day: [{day, cost_usd, tokens}], by_thread: [{thread_no: number\|null, title, cost_usd, tokens}], by_employee: [{employee, thread_no, cost_usd, tokens}]}`；`thread_no = null` 是项目统筹；`days` 1–90，缺省 7；按天按 UTC 日期分组 |
| GET | `/api/projects/{pid}/schedules` | 定时任务 → `ScheduleView[]` = `{id, project_id, name, kind: cron\|once, cron, run_at, timezone, message, target: coordinator\|lead\|member, thread_id, thread_no, thread_title, employee_id, employee, task_id, created_by: user\|coordinator\|lead\|member, ends_at, max_runs, run_count, enabled, status: active\|done\|cancelled\|missed, next_run_at, last_run_at, last_error, ended_at, created_at, updated_at}`；进行中的在前（按创建时间），结束 7 天内的在后 |
| POST | `/api/projects/{pid}/schedules` | `{name, kind?, cron? \| run_at?, timezone?, message, enabled?, ends_at?, max_runs?, thread_no?}` → 201，`created_by = user`。`kind = cron`（缺省）用 `cron`：五段（分 时 日 月 周，支持 `*`、数字、`a-b`、`/n`、逗号；周 0 和 7 都是周日；日和周都限定时任一满足即可）或描述符（`@daily`、`@every 2h`…），由 robfig/cron 解析；`kind = once` 用 `run_at`（要在将来）。`timezone` 是 IANA 名（缺省 UTC，网页传浏览器时区）。`thread_no` 有值时到点唤醒该讨论串的组长（`target = lead`），否则唤醒统筹。不合法 422（`fields[0].path` 指出字段）；每个项目最多 20 个进行中的周期任务、50 个待触发的一次性任务 |
| PATCH / DELETE | `/api/schedules/{id}` | 同上字段的部分更新（`thread_no` 除外；保存后从现在重新算 `next_run_at`，停用时为 null；已结束的 422）/ 删除 |
| POST | `/api/schedules/{id}/run` | → 202：现在发一次（不改 `next_run_at`）；目标已不在（员工的任务结束等）422 |
| GET | `/api/schedules/{id}/runs` | 运行记录 → `Run[]` = `{id, schedule_id, planned_at, fired_at, manual, outcome: delivered\|skipped\|failed\|missed, message_id, error}`，新的在前，最多 100 条 |

定时任务到点时，平台把消息投给目标（统筹和组长的会话按用户消息收到，原文不变）；对话里存成系统事件（#105：`role=system, kind=event`，`meta = {system_post, schedule_id, schedule_name, to, event}`，`event = {type: schedule|wake, title: <name>, status?: late, ref: {schedule_id}}`），页面画成一行紧凑的事件，不算用户的话：用户设置的是 `【定时任务：<name>】\n<message>`（统筹设给组长的加“（统筹设置的定时任务）”），agent 给自己设的是 `【定时唤醒：<name>】（你用 schedule_create 设置的，id …）\n<message>`；晚了 2 分钟以上会注明原定时间。用户设置的以 `next` 优先级投递，agent 设置的以 `later`（等当前回合结束）。目标是组长时：讨论串 done / failed 由 `Reopen(cause "schedule")` 重新打开（“定时任务到点，讨论串重新打开。”）；组长自己设置的定时任务在讨论串结束或归档时直接取消；归档的讨论串跳过并记 `last_error`。项目归档时到点只推进不投递。目标是员工时（员工自己用 schedule_create 设的，只能一次性、24 小时内、每人最多 3 个）：到点时员工仍拿着绑定的任务（claimed / running）才投递（`system` 消息、`later` 优先级），否则跳过并取消；任务结束（done / failed / cancelled）或退回队列时直接取消，讨论串结束时组长和员工自己设的都取消。

每次到点记一行 `at_schedule_runs`（重试中的失败不记，只写 `last_error`）。重叠合并：上一次发出的消息（`message_id`）3 天内还没送达目标（`delivered_at` 为空，例如会话离线），这次记 `skipped`（“上一次的消息还没送到，这次合并跳过”）并照常推进，目标回来只收到一条。agent 设置或取消定时任务时，平台在它所在的对话里写一条 `meta = {schedule_note, schedule_id, schedule_undo}` 的系统行（讨论串对话也显示）；设置的那条在任务还待触发时带“撤销”按钮（删除这个定时任务）。讨论串面板在输入框上方列出这个讨论串待触发的唤醒，可以取消。

调度跑在 River 上（riverqueue/river，表来自 00380，`riverdatabasesql` 驱动、poll 模式）：每个进行中、启用的定时任务恰有一个 `schedule_fire{schedule_id, run_at}` 作业（`ScheduledAt = run_at`，按参数唯一），和设置 `next_run_at` 的写入在同一事务里插入。作业锁住这一行，只有 `next_run_at` 仍等于作业的 `run_at` 时才触发（编辑后留下的旧作业、提交后的重试、别的副本都什么也不做），投递、推进 `next_run_at`（从现在和原定时间较晚者算起，停机错过的多次只补一次）、插入下一次作业都在同一事务。投递失败由 River 退避重试（共 5 次），期间写 `last_error`，最后一次仍失败就照常推进。一次性任务晚了 24 小时以上（控制台停机）标为 `missed` 不再投递。周期作业 `schedule_reconcile` 每 5 分钟（启动时先跑一次）给缺作业的定时任务补上作业，并删掉结束超过 7 天的行。agent 用 `schedule_*` 工具管理定时任务，见 `architecture.md` §6.3。
| GET | `/api/projects/{pid}/memory` | → `MemoryBrief[]`（`{name, description, size, updated_by, updated_at}`，MEMORY.md 在前，不含内容） |
| GET | `/api/projects/{pid}/memory/{name}` | → `MemoryFile`（`{name, description, content, updated_by, created_at, updated_at}`）；没有 404 |
| PUT | `/api/projects/{pid}/memory/{name}` | `{description?, content}` → `MemoryFile`（新建或替换，`updated_by = user`；名字不带 `.md` 会补上；主题文件必须有描述，平台同步 MEMORY.md 的索引行；名字不合法、太长、超过 200 个文件 422） |
| DELETE | `/api/projects/{pid}/memory/{name}` | 204，同时去掉 MEMORY.md 里的索引行；MEMORY.md 本身 422 |
| GET | `/api/projects/{pid}/ci/detect?repo=` | 一个仓库（缺省第一个）在其默认分支上的检测 → `{repo, branch, workflows: [{path, triggers}], covers_thread_branches: bool, covers_mq_branches: bool, app_has_checks_permission: bool, ruleset: {present: bool, recommended: {...}}}`（设置页 CI 部分的检测结果；`ruleset.recommended` 是建议的 GitHub 规则集：保护基准分支和 `thread/*`，绕过者为平台 App，见 `architecture.md` §8.1） |
| POST | `/api/projects/{pid}/ci/setup-pr?repo=` | → `{pr_url}`：平台在该仓库（缺省第一个）开一个 PR，给 workflows 加上 `thread/**`、`mq/**` 的 push 触发 |
| GET | `/api/git/connections/{id}/repos?q=&cursor=` | 仓库下拉 → 分页 `RepoItem`（带 `used_by_projects`；v2 支持分页和搜索，v1 只取前 100） |
| GET | `/api/git/connections/{id}/branches?repo=&q=` | 分支下拉 |

### 3.7 Team（团队岗位模板 + 员工形象）

| 方法 | 路径 | 说明 |
| --- | --- | --- |
| GET | `/api/roles` | → `{roles: RoleView[], defaults: {compact_at_tokens}, context_windows: {[model]: tokens}, warnings: [{role, message}], runtimes}`（`defaults`：用户给所有岗位的默认值，#157；`context_windows`：该用户每个模型最近一次会话报的上下文窗口，没跑过的模型不出现，网页用来提示阈值超出窗口）（warnings 按方案报，例如“Claude Code（opus）的候选节点已删除”“Codex 没有 agent_user 或 isolated 节点”） |
| PUT | `/api/roles` | `{roles: RoleView[], defaults?: {compact_at_tokens}}` 整体保存（`defaults` 一起存到用户上，省略 = 不改；`compact_at_tokens` null 或 100000–10000000，错误路径 `defaults.compact_at_tokens`）（按 `id` 匹配，缺失的删除）→ 同 GET。校验：恰好一个 coordinator 和一个 lead（这两个内置岗位不能删除，少了 → 422；除此之外各层级没有别的限制，#125；每个层级的方案都可以用任何 runtime；运行时只能尽量做到的限制只在网页提示，不拒绝保存：Antigravity 当组长或只读岗位时命令不受限制，可以通过命令写文件；Antigravity 当统筹时读文件和搜索拦不住；Codex 当统筹时新版本新增的内置工具关不掉）；方案（`agents`）至少启用一个、最多 12 个，错误路径写到 `roles[i].agents[j].runtime|model|node_ids`；新加的方案（岗位里原来没有这个 id，或改了 runtime、`node_ids`；新岗位的方案都算）的候选节点（空 = 全部节点）里要有一个此刻能运行它的：在线、隔离级别够、CLI 报告里装了且登录了（从未上报的守护进程不判），没有 → 422 `roles[i].agents[j].runtime`“没有可用节点能运行 {runtime}…不能添加这个方案”；未改动的已有方案不查（节点临时离线不影响保存），也不会被自动改动；每个方案的 `model`（以及派生的 `model`）对所有岗位（含 coordinator 和 lead）都是手填的模型 ID（去掉首尾空格后保存），空 = 跟随项目指定再落到内置默认，非空只校验格式（`^[A-Za-z0-9][A-Za-z0-9._:/@\[\]-]{0,99}$`，没有模型列表）；保存后，统筹和组长模板的 `model`（以及方案、`compact_at_tokens`、`compact_focus`）会同步到已有的统筹和未结束讨论串的组长，模型在有活会话的从下一轮起生效，压缩设置从下一个会话起生效；`role` 键唯一且符合 `^[a-z][a-z0-9-]{0,23}$`；岗位没有人数（#127 删除编制；旧客户端或旧 YAML 带的 `count` 静默忽略，导出不再写）；节点属于本人；`look.outfit`/`look.accessory` 是当前全局布局里存在的键；`permission_mode` 是 `bypass`/`ask`（`auto` 和空值按 `bypass` 保存），任何层级、任何节点都按配置；需要隔离的 runtime（Codex、Antigravity）的方案的候选节点不能是 `sandbox`/`none` 级别（`architecture.md` §10.3；没有任何启用方案能放上节点时报错，否则只在 warnings 里按方案提示）；`read_only`、`platform_only` 省略时为 false（YAML 视图里省略时取层级默认：组长 `read_only: true`、统筹 `platform_only: true`，导出时等于层级默认的不写；旧导出的 `gate: review|decision` 读成 `read_only: true`）；`skills` 每项须是内置或自己上传的技能，最多 16 个；`mcp_servers` 每项须是自己的 MCP 服务器，最多 16 个；`servers` 每项须是自己的服务器（任何层级都可以勾）；`plugins` 每项是 `name` 或 `name@N`，须是自己的或内置的插件（钉住的版本须存在），最多 8 个、不重复；`hidden_commands` 每项须是平台命令名；`compact_at_tokens` 为 null 或 100000–10000000（错误路径 `roles[i].compact_at_tokens`），方案的 `effort` 须是该 runtime 能用的强度（`roles[i].agents[j].effort`），`compact_focus` 最多 2000 字（YAML 视图里是岗位的 `context: {compact_at_tokens, focus}`，没设置的岗位不写；顶层可选 `defaults: {compact_at_tokens}`，导入时没有这一段就不改用户默认；旧导出里的 `limit`、`compact_between_pct`、`compact_in_task_pct`、`clear_after_tasks` 读入后忽略）；`commands` 最多 30 个，名字 `^[a-z][a-z0-9_-]{0,31}(:[a-z0-9][a-z0-9_-]{0,31})?$`、岗位内不重复、不能是平台命令名，`mode` 是 `prompt`（`prompt` 必填，最多 8000 字，不能以 `/` 开头；`{{args}}` 换成命令后面的文字，原样一次替换，没有 `{{args}}` 时附在后面）或 `passthrough`（原样发给 Claude Code；Codex 岗位和成员不能用）。命令按员工的岗位模板现值生效（改了不用重开讨论串）；成员的命令在组长 `send_message` 和用户直接发给成员的消息以 `/名字` 开头时展开 |
| GET | `/api/commands` | → `{commands: CustomCommand[], platform: [平台命令名]}`：平台内置的自定义命令 |
| GET | `/api/roles/presets` | → `{roles: RoleView[]}`：Team 页“从预设添加”的现成岗位（“设计师” = `design` + `docs` 技能；“审查员” = 只读岗位；“助手”） |
| GET | `/api/workflows` | → `{workflows: Flow[]}`：自己的工作流程，按名称排序；第一次读时先把 4 套内置模板补建进来，只补一次（`Flow = {id, name, description, steps, edges, enabled_by_default, created_at, updated_at}`，见 `workflows.md`） |
| POST | `/api/workflows` | `FlowDraft = {name, description?, steps, edges?, enabled_by_default?}`（`enabled_by_default` 不传为 true）→ 201 `Flow`；校验失败、重名、超过每用户 20 个 → 422 |
| POST | `/api/workflows/batch` | `{workflows: FlowDraft[]}`（1～20 个）→ 201 `{workflows: Flow[]}`：一个事务里逐个校验并创建，任何一个不合法、重名或超过每用户 20 个就整体回滚并返回那个问题（422）；“一次添加全部”内置模板用 |
| PUT / DELETE | `/api/workflows/{id}` | 整体替换（body 同 POST）/ 删除（同时从各项目的 `workflows_enabled`、`workflows_disabled` 里去掉） |
| GET | `/api/workflow-templates` | → `{templates: [{key, name, description, enabled_by_default, steps, edges}]}`：4 套内置模板，顺序固定为 `feature`、`bugfix`、`research`、`security`；步骤不填岗位，文字是中文消息键，前端翻译后再保存（`workflows.md` 内置模板） |
| GET | `/api/skills` | → `{skills: [{id, name, description, builtin, size}]}`：随平台发布的技能（`id` 为空）+ 管理员发布的内置技能（`builtin`，有 `id`；自己有同名技能时不列出）+ 自己上传的 |
| POST | `/api/skills` | `{zip?: base64, files?: [{path, content}]}` → 201 `Skill`（`SKILL.md` front matter 给出 name/description；只收文本，≤ 64 个文件、≤ 512 KB） |
| DELETE | `/api/skills/{id}` | 删除自己上传的技能，并从岗位的 `skills` 里去掉 |
| GET | `/api/plugins` | → `{plugins: Plugin[]}`：自己的插件（含停用的）+ 已启用的内置插件（自己有同名插件时不列出）。`Plugin = {id, name, builtin, enabled, latest, versions: [{version, manifest_version, description, size, sha256, contents: {skills, commands, agents, hooks, mcp_servers: [名字]}, created_at}]}`（新版本在前） |
| POST | `/api/plugins` | `{zip: base64}` → 201 `Plugin`：新插件，或同名插件的新版本。校验见 architecture.md §6.5（≤ 2 MB zip、≤ 200 个文件、单个 ≤ 512 KB、合计 ≤ 1 MB、无符号链接和越界路径、合法清单）；不能与内置插件同名 → 422 |
| PATCH | `/api/plugins/{id}` | `{enabled}` → `Plugin`；停用的插件留在岗位上但不加载 |
| DELETE | `/api/plugins/{id}` | 删除自己的插件（所有版本），并从岗位的 `plugins` 里去掉 |
| POST | `/api/roles/look/random` | `{role}` → `Look`（“随机一个”，从布局的调色板和服装里选） |
| GET | `/api/roles/yaml` / PUT `/api/roles/yaml` | YAML 视图（与 v1 的 YAML 标签页对应；格式为 threads.md 的新格式，旧格式自动转换）；保存走与 PUT `/api/roles` 相同的校验。方案（#70）写成岗位的 `agents:` 列表，每项 `type`（claude_code / codex / antigravity）、`model`、`nodes`（节点名）、`enabled`（默认 true）、`effort`（可选），`id` 只在不是服务端会补的默认值时写出；方案就是旧字段能表达的样子（每种 runtime 一个、都启用、节点相同、默认 id）时导出仍用旧的 `type` / `types` / `models` / `model` / `nodes`；旧格式照样能导入 |

形象预览由前端用布局 JSON 里的 `sprites`/`looks` 本地渲染（与办公室同一套渲染代码），不需要接口。

### 3.8 Nodes（节点）

| 方法 | 路径 | 说明 |
| --- | --- | --- |
| GET | `/api/nodes` | → `NodeView[]` |
| POST | `/api/nodes` | `{name}` → 201 `{node, token, install, docker, compose}`（规则同 v1：名字正则、配额、409；`install` 指向 v2 `install-node.sh`；`docker` 是已填好令牌的 `docker run` 命令，`compose` 是已填好令牌的 `compose.yml`，镜像取 `AGENT_TEAMS_NODE_IMAGE`，容器名和卷名是 `agent-teams-node-<名字>[-<卷>]`，两种方式用同名卷，可以互换） |
| PATCH | `/api/nodes/{id}` | `{max_active_sessions?, park_after_s?, isolated?, labels?}` → `NodeView`（即时下发 `node.config`） |
| POST | `/api/nodes/{id}/token` | → `{token, install, docker, compose}`（同 POST `/api/nodes`，填的是新令牌）；轮换并立即断开 |
| POST | `/api/nodes/{id}/upgrade` | `{mode?: wait_idle\|now\|cancel, deadline_s?}` → 202；发 `node.upgrade`。管理员可以升级任意用户的节点（审计 `node_upgrade` 记 `admin: true`、`owner_user_id`），普通用户只能升级自己的节点，别人的返回 404；版本取当前发布（`at_settings.node_release`，没有时取 `NODE_DIST_DIR` 最新的 tgz）。409 `no_release` / `node_offline` / `upgrade_unsupported`（守护进程不在更新启动器下，要先重新运行安装命令）。进度在 `NodeView.upgrade {target, phase, mode, active_turns, error?}`，另有 `latest_version`、`update_available`、`self_update` |
| POST | `/api/nodes/{id}/drain` | `{deadline_s}` → 202 |
| POST | `/api/nodes/{id}/recheck` | → `{node: NodeView, stale?: true}`（权限同 `GET /api/nodes`；每个节点每分钟最多 20 次）。给守护进程发 `node.runtimes_refresh`（守护进程支持 `usage` 时同时发 `node.usage_refresh`，余量照 `usage/refresh` 的规则更新），等回复 `in_reply_to` 是这条命令的 `node.runtimes`，最多 15 s；回复存库后返回节点（`clis` 是新状态），超时返回已有状态并带 `stale: true`。不在任何数据库事务里等待。有运行时变为可用时，暂存的会话会自动开出（data-model.md §2.7）。节点不在线 → 409 `node_offline`；守护进程不支持（`hello.features` 没有 `runtime_status`）→ 409 `unsupported_daemon` |
| POST | `/api/nodes/{id}/usage/refresh` | → `{usage: NodeUsage\|null, stale?: true}`（权限同 `GET /api/nodes`）。最近一次上报的 `received_at` 在 60 s 内直接返回缓存，不打扰节点；否则发 `node.usage_refresh`（protocol.md §9），等下一条 `node.usage`，最多 15 s，同一节点的并发请求合并成一次等待；超时返回已有的 usage 并带 `stale: true`；`node.usage_refresh` 发送失败、或调用方提前断开时同样返回 200 加 `stale: true`（等待挂在节点上、15 s 后自行结束，不依赖发起请求的连接）。不在任何数据库事务里等待。节点不在线 → 409 `node_offline`；守护进程不支持（`hello.features` 没有 `usage`）→ 409 `usage_unsupported` |
| DELETE | `/api/nodes/{id}` | → 204；断开链路；该节点上的员工改派：在新节点开新会话并附交接摘要（`architecture.md` §6.2） |
| GET | `/api/nodes/{id}/sessions` | → `[{session_id, employee, runtime, project, thread_no, state, last_active_at}]`（`employee` 是员工名或 run 的 handle，`runtime` 是会话实际跑的 runtime） |
| GET | `/api/nodes/{id}/logs?level=&before=` | → 节点回传的 warn/error 日志 |
| GET | `/install-node.sh` | 公开；v2 安装/升级脚本 |
| GET | `/node-docker.md` | 公开（不登录），`text/markdown`；用 Docker / Docker Compose 部署节点的说明（控制面板地址和镜像已填好），可以直接交给 AI 助手照做 |
| GET | `/node/dist/{file}` | 公开；守护进程发布包（tgz + `.sha256`） |

### 3.9 GitHub（连接）

与 v1 相同（路径、行为、重定向目标），只列变化：

| 方法 | 路径 | 说明 |
| --- | --- | --- |
| GET | `/api/git/connections` | v1；`GitConnectionView` 加 `permissions`、`needs_permission_approval: bool`（App 连接的权限快照里缺 manifest 申请的任一权限，含从未读取或为 `{}` 的情况）、`installation_settings_url`（GitHub 页“在 GitHub 上调整仓库”链接） |
| POST | `/api/git/connections` | v1（粘贴 PAT）；网页目前没有新建 PAT 连接的表单（“连接 GitHub”只走 GitHub App 安装），PAT 连接只能经这个接口建。注意：PAT 连接的 PAT 会原样交给项目里的每个 AI 会话（组长和成员）用于 git/gh，请用只授权到项目仓库、设了过期时间的 fine-grained PAT；要更严格的隔离用 GitHub App 连接（会话只拿收窄过的短期令牌）。网页在 PAT 连接卡片和项目选仓库处显示同样的警告（#55 M4） |
| DELETE | `/api/git/connections/{id}` | v1 |
| GET | `/api/git/github-app` | v1；加 `permissions`、`webhook_active` |
| GET | `/api/git/github-app/install` | v1（重定向） |
| GET | `/api/git/github-app/created` | v1（manifest 回调，签名 state，路径不可变） |
| GET | `/api/git/github-app/installed` | v1（安装回调，路径不可变） |
| POST | `/api/git/github-app/webhook` | 新；`X-Hub-Signature-256` 校验；处理 `check_run`、`check_suite`、`pull_request`、`installation`（权限变化时刷新 `permissions`） |
| POST | `/api/git/connections/{id}/refresh` | 新；重新读取安装权限。连接没有绑定安装（`installation_id` 为空）→ 409 `no_installation` |

### 3.9.1 远程服务器（讨论串 #38，remote-servers.md）

服务器在**用户设置**里配置，属于用户；项目在设置里选用其中几台，并按岗位授权。任何接口都**不返回**密码、私钥、口令和密文，凭证只能替换。所有接口只对本人生效，别人的服务器和项目一律 404。实现：`server/internal/httpapi/servers_routes.go`。

```
ServerView = {
  id: "srv_…", name: "prod",                 // name：会话 ssh_config 里的 Host 别名，^[a-z0-9][a-z0-9-]{0,62}$，用户内唯一
  host: "203.0.113.10", port: 22, username: "deploy",
  auth_kind: "password"|"private_key",
  has_passphrase: false,                     // 私钥带口令
  key_fingerprint: "SHA256:…"|"",            // 私钥对应公钥的指纹；密码认证为 ""
  host_key_fp: "SHA256:…"|"",                // 已固定的目标主机公钥指纹；"" = 还没测试成功过
  host_key_confirmed_at: "…"|null,
  cred_updated_at: "…", created_at: "…", updated_at: "…",
  projects: [{id, name}],                    // 选用了这台服务器的项目
  roles: ["dev"],                            // 勾了这台服务器的岗位模板
  ssh_key?: {id: "sk_…", name, kind: "ed25519"|"rsa"|"ecdsa", fingerprint},   // #163：private_key 用的密钥；密码、密钥已删、旧数据还没迁移时没有这个字段
  key_missing: false                         // #163：private_key 的密钥被删了，选另一把之前连不上
  via_server_id: "srv_…"|null                // #180：经由哪台服务器（跳板）连接；null = 直接连接
}
ServerAuth = {kind: "password", password}
           | {kind: "private_key", key_id: "sk_…"}                     // #163：选密钥列表里的一把
           | {kind: "private_key", private_key: "-----BEGIN OPENSSH PRIVATE KEY-----…", passphrase?}   // 老客户端：按指纹找到或新建（名字“服务器名-key”）再选上
```

| 方法 | 路径 | 说明 |
| --- | --- | --- |
| GET | `/api/servers` | → `ServerView[]`（按名字排序） |
| POST | `/api/servers` | `{name, host, port?: 22, username, via_server_id?, auth: ServerAuth}` → 201 `ServerView`。带 `via_server_id` 时 `host` 由跳板解析和连接，这里只检查格式 |
| GET | `/api/servers/{id}` | → `ServerView` |
| PATCH | `/api/servers/{id}` | `{name?, host?, port?, username?, via_server_id?, auth?: ServerAuth}` → `ServerView`。改认证方式（`auth.kind`）时**必须**同时提交 `auth`；密码服务器（和还没迁移的旧私钥服务器）改 `host`、`port`、`via_server_id`、`username` 也必须，否则 422 `credential_required`；用密钥列表的服务器改这几项不用。`via_server_id: ""` 改回直接连接（这时按直连重新校验 `host`）。只带 `auth` 就是替换凭证或另选密钥。改 `host`/`port`/`via_server_id` 会清掉已固定的主机公钥 |
| DELETE | `/api/servers/{id}` | 204；从所有项目移除，吊销相关会话证书（网关断开现有连接），审计保留。别的服务器正经由它连接 → 409 `server_in_use`（`detail` 写明是哪些） |
| POST | `/api/servers/{id}/test` | 主节点连一次目标（有跳板就经跳板）→ `ServerTestResult`（见下） |
| POST | `/api/servers/{id}/host-key/reset` | 清掉已固定的主机公钥，下一次测试重新固定 → `ServerView` |
| GET | `/api/servers/{id}/audit?kind=&employee=&cursor=&limit=` | 这台服务器的访问记录 → `SshAuditPage` |
| GET | `/api/ssh-keys` | #163：SSH 密钥列表 → `SshKeyView[]`（按名字排序） |
| POST | `/api/ssh-keys` | 上传 `{name, private_key, passphrase?}` 或生成 `{name, generate: true}` → 201 `SshKeyView`；生成时响应多一个 `private_key`（OpenSSH PEM，只此一次） |
| PATCH | `/api/ssh-keys/{id}` | `{name}` 只能改名 → `SshKeyView` |
| DELETE | `/api/ssh-keys/{id}` | 204；在用的也能删，用它的服务器 `ssh_key_id` 置空、`key_missing: true`，点名它们的会话证书立即吊销（`key_deleted`）并推 `ssh.servers_update`，删除立即生效 |
| GET | `/api/projects/{pid}/servers` | → `ProjectServersView` |
| PUT | `/api/projects/{pid}/servers` | `{servers: [{server_id, roles: ["dev"]}]}` 整体替换本项目选用的服务器和授权 → `ProjectServersView` |
| GET | `/api/projects/{pid}/server-audit?server_id=&thread_id=&kind=&employee=&cursor=&limit=` | 本项目所有服务器的访问记录 → `SshAuditPage` |

**校验**（422，`code` 如下）：`via_server_id` 不能当跳板（不是自己的服务器、是它自己、它也有跳板，或本服务器正被别人当跳板）→ `jump_server_invalid`；名字、用户名格式 → `validation`（`fields` 指出字段）；凭证不合法（密码为空、私钥解析不了、私钥有口令没填或填错）→ `validation`（`fields[0].path = "body.auth"`）；主机名解析不到 → `resolve_failed`；解析到回环、链路本地（含云元数据 169.254.169.254）、未指定、组播地址或主节点所在的内网 → `address_blocked`（管理员可在 `at_settings.ssh_allowed_private_cidrs = {"cidrs": ["10.0.0.0/8"]}` 放行）；同名 → 409 `server_name_taken`；`auth.key_id` 不是自己的密钥 → 422 `key_not_found`；`private_key` 认证既没 `key_id` 也没 `private_key` → `validation`（`body.auth.key_id`）。服务端没配 `AGENT_TEAMS_SECRET_KEYS` → 503 `no_secret_key`。

```
SshKeyView = {
  id: "sk_…", name: "laptop",                // 1–80 字，用户内唯一
  kind: "ed25519"|"rsa"|"ecdsa", bits: 256,
  fingerprint: "SHA256:…", public_key: "ssh-ed25519 AAAA…",
  has_passphrase: false,                     // 上传的私钥原来有口令（口令不保存，私钥去口令后密封）
  generated: false,                          // 平台生成
  used_by: [{id: "srv_…", name: "prod"}],    // 用它的服务器（按名字）
  created_at: "…", updated_at: "…"
}
```

SSH 密钥（#163）的错误：名字为空、私钥解析不了、有口令没填或填错、RSA 不到 2048 位、DSA 等不支持的类型、生成时又填了私钥、既没私钥也没 `generate` → 422 `validation`（`fields[0].path` 是 `body.name` 或 `body.private_key`）；同名 → 409 `key_name_taken`；同一把私钥已经在列表里 → 409 `key_exists`，`message.params` 带已有密钥的 `id` 和 `name`；不是自己的 → 404。除了生成那次的响应，任何接口都不返回私钥。

**测试连接** `POST /api/servers/{id}/test`：限速每台服务器每分钟 10 次、每个用户每分钟 30 次（429）。连接结果总是 200：

```
ServerTestResult = {
  ok: true,                         // 主机公钥符合（或这次刚固定）且用保存的凭证登录成功
  error?: "host_key_mismatch"|"host_key_invalid"|"auth_failed"|"address_blocked"|"resolve_failed"
        |"connect_failed"|"timeout"|"handshake_failed"|"credential_unreadable"|"ssh_key_deleted"|"jump_failed",
  message?: "认证失败：密码或私钥不对，或用户不存在",   // 给人看的说明
  host_key_fp?: "SHA256:…", host_key_type?: "ssh-ed25519",   // 目标这次出示的主机公钥
  host_key_pinned: true,            // 这次测试把它固定成了 host_key（第一次测试；认证失败也会固定）
  expected_host_key_fp?: "SHA256:…",   // host_key_mismatch：已固定的指纹
  latency_ms: 120
}
```

- 第一次测试（`host_key_fp` 为空）：把目标出示的主机公钥固定下来，再用凭证登录；网页显示指纹，提示用户到服务器上核对（`ssh-keygen -lf /etc/ssh/ssh_host_ed25519_key.pub`）。
- 之后：主机公钥不符 → `host_key_mismatch`，**不发送凭证**；用户核实后点“重置主机密钥”（`POST …/host-key/reset`）再测试。`host_key_invalid` 表示库里的主机公钥校验码不对（被直接改过库），同样重置后再测。
- `credential_unreadable`：保存的凭证解不开（主密钥变过，或主机等字段被绕过接口改过），请重新填写凭证。
- `ssh_key_deleted`（#163）：这台服务器用的 SSH 密钥已删除，给它另选一把（网关对会话的连接也以同样原因拒绝，审计 `reason = ssh_key_deleted`）。
- `jump_failed`（#180）：跳板那一段失败，没有连到目标；`message` 写明跳板 X 的问题（主机密钥未确认或不一致、登录失败、连不上、不允许转发…）。跳板要先单独测试成功，不会在这里首次信任。
- 每次测试写一行访问记录（`kind: "test"`，`employee: "user"`）。

```
ProjectServersView = {
  servers: [{server: ServerView, roles: ["dev", "ops"]}],   // 本项目选用的服务器（按名字），roles 为空 = 选了但谁都不能用
  available: ServerView[],                                  // 用户的全部服务器（供勾选）
  roles: [{role: "dev", title: "工程师", tier: "member", grantable: true},
          {role: "lead", title: "组长", tier: "lead", grantable: true},
          {role: "reviewer", title: "审查员", tier: "member", grantable: true}]
          // 任何岗位都能授权（#125）：grantable 恒为 true，reason 不再设置，只为兼容老客户端保留
}
```

`roles` 是本项目的岗位（项目里的岗位副本优先，否则用模板），能否授权和 `PUT` 的校验用同一个函数（`store.ProjectServerRoles`），所以网页上可勾的岗位保存时一定被接受、置灰的一定被拒。

`PUT` 时：列表外的服务器从项目移除；`roles` 里有不存在的岗位 → 422 `role_not_grantable`（`detail` 写明哪个岗位）；不是自己的服务器 → 404；同一台出现两次 → 422 `validation`。授权变化后，失去授权的会话证书立即吊销，控制台给本项目存活的会话发 `ssh.servers_update`（protocol.md §8.1）。改服务器名字、删除服务器也会通知用到它的项目。

```
SshAuditPage = {items: SshAuditView[], next_cursor: string|null}   // 新的在前；limit 默认 50，最多 200；cursor 不对 → 400 bad_cursor
SshAuditView = {id, created_at, project_id, thread_id, session_id, employee_id, employee, role, node_id,
                server_id, server_name, cert_serial: number|null, conn_id,
                kind: "connect"|"disconnect"|"exec"|"shell"|"subsystem"|"forward"|"denied"|"auth_fail"|"host_key_mismatch"|"test",
                command,                 // 脱敏后，最多 8 KB
                command_truncated, exit_code: number|null, duration_ms: number|null, bytes_in, bytes_out,
                reason, detail: {}}
```

写操作记入 `at_audit_log`：`server_create`、`server_update`（含 `credential_replaced`）、`server_delete`、`server_host_key_pin`、`server_host_key_reset`、`project_servers_set`。

### 3.10 Admin（管理）

| 方法 | 路径 | 说明 |
| --- | --- | --- |
| GET | `/api/admin/users` | 加 `nodes`、`running_tasks`（进行中的任务数） |
| POST | `/api/admin/users` | 新；管理员创建账号，不受 `registration_open` 影响。`{email, display_name?（≤100，去首尾空格）, role?: "admin"\|"user"（默认 user）, password?, must_change_password?（默认 true）}` → 201 `{user: AdminUserView, temp_password?}`。`password` 留空 = 服务器生成临时密码，只在这时回 `temp_password`（一次性显示）；填了就按注册规则校验（不合格 422 `weak_password`），不回显。邮箱先 trim + 小写，格式不对 422 `invalid_email`，已存在 409 `email_taken`。`must_change_password=true` 时新用户登录后只能访问 `/api/me`、`/api/me/password`，改密后才能用。审计 `user_create`（`{email, role, generated_password, must_change_password}`，不含密码） |
| PATCH | `/api/admin/users/{id}` | `active`、`max_nodes`、`role`、`display_name` + `max_running_threads: number|null`（覆盖全局默认）。不能停用自己或取消自己的管理员身份（400 `self_demote`）；停用后立刻踢掉该用户的所有会话和节点链路，之后登录 403 `inactive` |
| DELETE | `/api/admin/users/{id}` | 删除用户（关闭其节点链路） |
| POST | `/api/admin/users/{id}/password-reset` | 新；→ `{temp_password}`（一次性显示，用户登录后必须修改） |
| PUT | `/api/admin/commands` | `{commands}` 整体替换平台内置命令（`at_settings.composer_commands`，校验同岗位命令，两种方式都可以）。审计 `builtin_commands_change` |
| GET / PUT | `/api/admin/settings` | v1 的 `{registration_open, default_max_nodes}` + `max_running_threads`（“每人最多同时运行的讨论串”，默认 3）、`delivery_default`、`office_default`、`node_release` |
| POST | `/api/admin/github-app/manifest` | v1；manifest 权限为 `contents: write, pull_requests: write, issues: write, workflows: write, actions: write, checks: read, statuses: read, metadata: read`，webhook active |
| DELETE | `/api/admin/github-app` | 删除平台 App 配置并清掉安装令牌缓存 |
| GET | `/api/admin/audit?user=&action=&cursor=` | 新；审计日志 |
| GET | `/api/admin/plugins` | → `{plugins: Plugin[]}`：所有内置插件（含停用的） |
| POST | `/api/admin/plugins` | `{zip}` → 201 `Plugin`：内置插件或它的新版本，所有用户都能勾选 |
| PATCH | `/api/admin/plugins/{id}` | `{enabled}`；停用后用户看不到，已勾选的岗位不再加载 |
| DELETE | `/api/admin/plugins/{id}` | 删除内置插件，并从所有（没有同名自有插件的）用户的岗位上去掉 |
| POST | `/api/admin/skills` | 同 `POST /api/skills` → 201：管理员发布的内置技能，所有用户都能勾选；不能与随平台发布的技能重名 |
| DELETE | `/api/admin/skills/{id}` | 删除管理员发布的内置技能，并从所有（没有同名自有技能的）用户的岗位上去掉 |
| GET | `/api/admin/voice` | 语音输入设置（多渠道 + 当前路由）→ `{enabled, route: {channel_id, model}, usable, channels: [{id, name, type, models, key_set, key_last4, base_url, noise_reduction, delay, transport, usable}], types: [{type, name, models: [{id, name}], default_model, transports, options}], updated_at}`，从不返回 Key。`types` 是可选的渠道类型（`openai`、`doubao`），`options` 列出该类型用到的可选字段。存在 `at_settings.voice`；旧的单 OpenAI 配置读出来是一个名为 OpenAI 的渠道（路由指向它），下次保存写成新形状。详见 `voice.md` |
| PUT | `/api/admin/voice` | `{enabled, route: {channel_id, model}}`：切换路由 / 启用。`route` 必须指向存在的渠道、`model` 在它的 `models` 里；启用时还要该渠道有 Key（否则 422） |
| POST | `/api/admin/voice/channels` | `{name?, type, models?, api_key, base_url?, noise_reduction?, delay?, transport?}` → 同 GET。`api_key` 必填、只写（SecretBox 密封，只回末四位）；`models` 为空 = 类型的默认模型；类型不用的字段被清掉（豆包只有 relay）。第一个渠道自动成为路由。审计 `voice_settings_change`（`action: create`、`channel_id`、`type`，不含 Key） |
| PUT | `/api/admin/voice/channels/{id}` | 同上，`api_key` 省略 = 保留原 Key；`type` 不能改（422）；当前路由的模型从 `models` 里删掉 422；已存 Key 时改 `base_url` 必须同时重填 Key（422），保存的 Key 只发往保存时的地址；没有这个渠道 404 |
| DELETE | `/api/admin/voice/channels/{id}` | → 同 GET。当前路由指向它时 409 `voice_channel_in_use`（"这个渠道正在使用，先切换到其他渠道"） |
| POST | `/api/admin/voice/test` | `{channel_id?, type, model?, api_key?, base_url?, noise_reduction?, delay?, transport?}` → `{ok, model, latency_ms}`：用填的 Key（或 `channel_id` 已存的 Key，此时 `base_url` 必须与保存的一致、类型相同）调一次该类型的测试（OpenAI 签 10 秒临时密钥；豆包建一次识别会话发 100 ms 静音）；每个管理员每分钟 10 次；审计 `voice_test`（`channel_id`、`type`、`model`、`ok`） |
| GET | `/api/admin/office/layouts` | 新；→ `[{id, source: "file"|"db", version, updated_at, valid, errors?}]` |
| PUT | `/api/admin/office/layouts/{id}` | 新；`{doc}` → 校验（Schema + 语义检查）后存 `at_office_layouts` 并广播 `layout` 事件；422 带 `fields` |
| DELETE | `/api/admin/office/layouts/{id}` | 新；删除数据库布局（文件布局只能改文件） |

### 3.11 Office（项目办公室）

| 方法 | 路径 | 说明 |
| --- | --- | --- |
| GET | `/api/office/layouts/{id}` | → 布局 JSON（`ETag` = 内容 hash；`If-None-Match` 304）。`id` 省略规则：项目设置 → 全局默认 → `default` |
| GET | `/api/projects/{pid}/office` | → 首屏快照 `{layout_id, layout_version, threads: ThreadView[] (活跃的), employees: [EmployeeBrief + {thread_no, status}], board: {claimable, waiting, by_thread: {...}, pool: {thread_no: {claimable, waiting}}, queue: [{thread_no, id, role, assignee, locked, reserved_for, upstream?}]}, nodes: [NodeView 简版 + slots], merge_queue: MergeEntryView[], ci: {}（deprecated，固定为空）, last_event_id}`。`last_event_id` = 快照读取时（同一个 `REPEATABLE READ` 事务内）的 `at_projects.event_seq`，快照里的一切都反映到这个序号为止。之后用 `GET /api/projects/{pid}/events?topics=status,thread,task,merge,ci,node,layout` 并带 `Last-Event-ID: <last_event_id>` 增量更新。`board.queue` 只列成员领取中的讨论串（运行中 / 等待中 / 待验收）里 `pending` 的任务（排队、暂停的讨论串只在 `by_thread` 里计数）；其中 `board.claimable` 只算已就绪（`ready_at` 非空）的，`board.waiting` 是还在等依赖的，`pool` 按讨论串分开给这两个数。`board.queue` 按讨论串号、再按领取顺序（`priority` 小的先，同优先级下游多的先：`downstream`，再等得久的先：`ready_at`，没有时用创建时间）排，每个讨论串最多 12 个、总共最多 120 个，后面的讨论串不会被前面的长队列挤掉：`locked` = 还不能领（`ready_at` 为空，即还有依赖没 `done`，和领取用同一个判断），`upstream` = 带锁卡片没完成的依赖 `[{id, state}]`（按 `depends_on` 顺序；`state`：pending / running / reviewing 审查中 / deciding 决策中 / awaiting_merge 审查已过待入合并队列 / merging / merge_failed 合并冲突或 CI 失败而 blocked / blocked / failed / cancelled / missing），`reserved_for` = 返工预留给谁（预留过期后为空），`assignee` = 点名的在职成员（岗位池、或点名的实例已撤编时为空）；网页在 `task` 事件后重新取快照（同一项目节流约 750 ms） |
| GET | `/api/projects/{pid}/office/replay?from=&to=&thread=` | → `{snapshot: (同上，取 from 时刻), events: [{id, at, type, data}]}`；单次最多 6 h，超出 422 |
| GET | `/api/employees/{id}` | → `EmployeeBrief + {recent_activity: [...], session: {state, node}}`（点人物弹出的卡片） |

### 3.12 Mobile

不单独设接口：手机版用同一套接口，讨论串面板变成独立页（`/projects/:pid/threads/:no`）。为减少请求，`GET /api/threads/{tid}?include=messages,questions` 可一次带回最近 30 条消息和 open 卡片。

### 3.13 旧对话（已删除）

v1 的旧对话只读页和它的接口（`GET /api/conversations`、`…/{cid}/tasks|mail|plan|events`、`POST /api/conversations`）已随迁移 `00120_drop_v1` 删除，v1 的对话数据也一并删除；`/api/conversations/{cid}/…` 下只剩统筹和讨论串对话用的消息、提问、插话接口（§3.2）。

### 3.14 新版界面（#175）

项目首页、里程碑、变化、动态、观察员的接口，以及已有视图加的字段：见 [redesign.md](redesign.md) §3。

### 3.15 员工浏览器（#191）

接口、画面 WebSocket 和错误码：见 [browser.md](browser.md) §6、§7。

## 4. 网页路由（v2）

| 路由 | 画板 |
| --- | --- |
| `/login` | Login |
| `/projects` → 最近项目 | — |
| `/projects/new` | NewProject |
| `/projects/:pid` | Main（统筹对话 + 讨论串面板；`?panel=library` 右侧换成资料库，`?panel=threads`、`?panel=milestones` 打开对应标签；不带参数时，宽屏右侧按这个用户在这个项目里上次留下的展开/收起和标签显示，没记录就展开「全部任务」，见 redesign.md §2；`?msg=<id>` 滚动到统筹对话里的这条消息并短暂高亮，讨论串里转发消息下的“已从项目对话转发 N 条消息”就链到这里）。统筹对话里自己的消息悬停出现“转发到讨论串”，点了进入多选（再点别的消息加选，输入框换成“已选 N 条 · 转发到讨论串 · 取消”，Esc 取消），“转发到讨论串”打开选择框（搜索、按讨论串列表分组、已归档的不能选、最上面“新建讨论串”带标题）。顶栏：项目图标和名字（切换项目）、资料库、讨论串面板开关、办公室、“…”菜单（项目首页 / 定时任务 / 设置） |
| `/projects/:pid/overview` | Overview |
| `/projects/:pid/threads/:no` · `/projects/:pid/threads/:no/:tab` | 宽屏（≥1024 px）：Main，右侧面板打开这个讨论串，`tab` = `progress`（默认，可省）· `tasks` · `deliverables` · `members`；窄屏：Thread / MobileThread。旧链接 `/projects/:pid?thread=N` 跳到这里 |
| `/projects/:pid/threads/:no/full` | Thread（全屏，主要任务 / 子代理 / 和组长的对话 / 交付） |
| `/projects/:pid/deliverables` | Deliverables |
| `/projects/:pid/files` | ProjectFiles（侧栏“共享文件”，旧地址 `/shared-files` 跳转过来）：浏览项目文件（§3.5.1），面包屑进出文件夹（`?dir=`）；上传文件或文件夹到当前目录（保留子目录，`.DS_Store`、`.git` 等系统文件跳过），同名替换先确认一次；新建文件夹、下载、删除（文件夹连同内容）；共享文件夹没开时提示并链接到 设置 → 共享文件夹 |
| `/projects/:pid/office` | Office |
| `/projects/:pid/settings` · `/projects/:pid/settings/:section` | ProjectSettings：Main 上打开的设置对话框，两组 8 个分区：完成项目必需 = `general`（目标和名称：项目目标 `goal`、名称图标、项目指令 = `context`、归档删除）· `environment`（代码和环境：仓库、工作树开关 = `work_mode`、服务器授权）· `delivery`（流程和交付：启用的流程和各自的交付方式与 CI、合并方式、分支说明）· `notifications`（通知和确认：本项目推送、提问通知、观察员 `observer`、每日摘要 `digest`、审批）；增强 = `models`（模型、子代理上限、自动继续）· `roles`（本项目停用的岗位 `roles_disabled`）· `memory`（自动记忆）· `usage`（用量和服务器访问记录）。旧地址 `advanced` 转到 `delivery`；手机上不带分区是列表，关闭回到 `/projects/:pid` |
| `/settings/team` · `/settings/nodes` · `/settings/git` · `/settings/appearance` | Team · Nodes · GitHub · 外观（用户端设置，侧栏里没有管理入口） |
| `/admin` → `/admin/users` | 管理后台（只给管理员；独立侧栏，顶部“管理后台”，“返回用户端”回 `/projects`）。非管理员访问任何 `/admin/*` 看到 404 页，地址不变，不加载管理后台也不请求管理接口 |
| `/admin/users` · `/admin/platform` · `/admin/library` · `/admin/feedback` · `/admin/github-app` · `/admin/audit` | 用户 · 平台设置（注册、限额、语音输入）· 内置命令和插件（内置命令、插件、技能）· 反馈 · GitHub App（创建和状态；服务端的 manifest 回调直接跳到这里，带 `?github_app=<slug>` 或 `?error=…`）· 审计日志 |
| `/settings/admin` · `/setup/github` | 旧地址，分别重定向到 `/admin` 和 `/admin/github-app`，保留 query |
| 其他不存在的地址 | NotFound（404 页，“返回首页”到 `/projects`）。未登录访问任何非公开地址跳 `/login?from=<原地址含 query>`，登录后回去；`from` 只接受站内路径（以 `/` 开头，不能是 `//` 或 `/\`） |
