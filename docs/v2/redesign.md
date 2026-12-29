# 新版界面的契约（#175）

项目首页、里程碑、任务的交付方式、收件箱、观察员和通知要用的表、接口、工具，以及各块的文件归属。产品决定见 #175 的 `impl/brief.md`；这里只写数据和接口。界面上的「任务」在代码里仍叫 thread，「步骤」仍叫 main task。

**现在的状态**：表、类型、读写函数、接口、工具都能用，没有假数据。标「待 Bx」的规则还没做：那部分接口现在返回真实的空结果。

## 1. 表（迁移 01010）

只加列、加表，放宽了一个 NOT NULL（`at_agent_runs.thread_id`），旧镜像能在新库上运行，但换回去之前要先做 §5「回滚到旧镜像」的步骤。Down 可逆，但会删掉新数据和观察员的 run。唯一的数据迁移：`at_projects.description` 有内容的抄进 `goal`。

| 表 / 列 | 含义 | 保留多久、谁清理 |
|---|---|---|
| `at_projects.goal` | 项目目标：进统筹提示词，是观察员的对照物 | 随项目 |
| `at_projects.milestones_confirmed_at` | 空 = 里程碑还是统筹拆的草稿，等用户确认；清空里程碑后重新变空 | 随项目 |
| `at_projects.observer` | 每天对照目标的检查开着。已有项目 false，新项目 true，普通会话 false | 随项目 |
| `at_projects.observer_since` | 从什么时候起可以对照：新建、开关从关到开、目标从空到有时是当时，只在 `store.UpdateProject` 里更新；改目标的内容不算 | 随项目 |
| `at_projects.digest` | 参加每日摘要，默认 true | 随项目 |
| `at_projects.roles_disabled` | 本项目不用的成员岗位（role key） | 随项目；岗位改名、删除时在保存岗位的同一事务里跟着改 |
| `at_projects.seen_at` | 用户看项目变化看到哪了。项目只属于一个用户，所以是列不是表 | 随项目 |
| `at_milestones` | 里程碑：`pos` 顺序、`title`、`done_when` 完成标准、`status` todo / doing / done、`done_at` | 随项目；删一条时它的任务变成不归类 |
| `at_threads.milestone_id`、`goal` | 所属里程碑；一句话目标（空 = 看标题），用户可以改，见 §2「改任务目标」 | 随任务 |
| `at_threads.status_since` | 进入当前状态的时间，`core.SetThreadStatus` 写；老任务为空，视图回退到结束或更新时间 | 随任务 |
| `at_threads.flows` | 组长登记的流程**快照** `[id, name, delivery, ci, no_delivery]`（后两项从 01040 起有；没有 `ci` 的按 checks，没有 `no_delivery` 的算有交付步骤）：之后改流程不影响进行中的任务怎么结束 | 随任务 |
| `at_threads.delivery` | **已停用**（#177）：2.2.1 及以前是用户给单个任务定的交付方式。现在不读也不写，列留着是因为 2.2.1 的代码还会读它，留着就能只换镜像回滚；等不再需要回滚到 2.2.1 时用迁移删掉 | 随任务 |
| `at_workflows.delivery` | 流程的最后一步「交付」：pr / auto / manual / report，默认 pr。`follow`（跟随项目默认）01030 起没有了，CHECK 仍允许它，因为回滚后的 2.2.3 新建流程会写它；新代码读到按 manual | 随流程 |
| `at_workflows.ci` | 交付步骤的另一半：组长对 GitHub CI 做什么，checks（自己等通过）/ background（不等，收尾前看一眼）/ off（不看），默认 checks（#188，01040）。只是给组长的要求，平台不执行 | 随流程 |
| `at_workflows.no_delivery` | 流程没有「交付」步骤：做完就结束。为真时 `delivery` 固定存 report、`ci` 固定存 off，两个都不起作用，存成这样是为了 2.2.4 读到也按 report 走（#188，01040） | 随流程 |
| `at_projects.delivery` 里的 `ci`（`mode`、`required`、`appear_timeout_s`、`timeout_s`、`on_missing`）和 `gates` | **已停用**（#188，01040）：平台不再读检查，这些都没有作用。改项目的其他设置时原样保留，因为 2.2.4 的代码还会读，留着就能只换镜像回滚。管理员默认（`at_settings` 的 `delivery_default`）里的同样 | 随项目 |
| `at_ci_runs`、`at_ci_watch`，`at_thread_repos.pr_head_sha`、`pr_head_seen_at` | **已停用**（#188）：2.2.4 及以前平台读到的检查、后台盯着的提交、等检查的起点。现在不读也不写，留给回滚；不再需要回滚到 2.2.4 时用迁移删掉 | 随任务 |
| `at_projects.merge_policy` | **已停用**（#183，01030）：2.2.3 及以前是项目默认的交付方式。现在不读也不写，列留着是因为 2.2.3 的代码还会读它，留着就能只换镜像回滚；等不再需要回滚到 2.2.3 时用迁移删掉 | 随项目 |
| `at_feed` | 发生过的事，一行一件；项目首页的「变化」和收件箱的「动态」读同一张表。`data` 除了各类自己的内容，还放平台文案的 `title_text`、`detail_text` | 90 天，每日维护 |
| `at_users.feed_seen_at` | 用户看动态看到哪了 | 随用户 |
| `at_observer_checks` | 观察员的一次检查：触发原因、状态、输入摘要 `inputs_hash`、对照结果 `items`、结论 | 90 天，每个项目最近一次完成的一直留；每日维护 |
| `at_observer_findings` | 观察员提的问题，`(project_id, dedupe_key)` 唯一，所以同一问题只提一次。`data` 放规则类文案的 `title_text`、`detail_text`；对照目标的是模型写的，没有 | resolved 的 90 天；交给统筹、忽略的随项目（对照目标的删了会重提） |
| `at_agent_runs`（`thread_id` 可空） | 观察员的会话，见 §5 | 观察员的结束 90 天后删；每日维护 |
| `at_user_notification_prefs.digest`、`digest_at` | 每日摘要开关和时间（时区用 `dnd.timezone`）；上次做摘要或判定没变化的时间 | 随用户 |
| `at_notification_items.held_until` | 免打扰挡下的条目补发的时间；状态仍是 suppressed，旧镜像不会误发 | 同通知条目 |
| `at_push_devices.bundle_id` | iPhone 设备来自哪个 App（国际版、中国版），空 = 后台配置的那个 | 随设备 |

每日维护 = `cmd/atctl` 的 `maintenance` 任务，调 `store.PruneActivity`；新的保留规则加在 `store/retention.go` 的表里。

## 2. 规则只写一处

| 规则 | 定义 | 谁读 |
|---|---|---|
| 等你处理 | `core.WaitingItems`（`core/waiting_items.go`）：一个用户、一个项目或全部未归档项目；宽限期 `core.WaitingGrace`（10 分钟） | 首页、项目角标、`ThreadCounts.waiting`、`/waiting`、`/api/me/waiting`、通知 |
| 任务状态和分组 | `core.PhaseOf`：`id`、`group`（waiting / active / paused / done / archived）、`label`、`note`、`note_text` | `ThreadView.phase`、thread_status |
| 交付方式 | `core.DeliveryOfThread(任务)`：登记的流程取最严（manual > pr > auto，全是 report 才是 report），没登记流程固定 pr；没有交付步骤的流程不参与，登记的全都没有时是 report；report 的任务开了 PR 就是 pr | `ThreadView.delivery`；收尾、验收、合并（`delivery` 的 `deliveryOf`）。给组长看的说法是 `core.DeliveredAs`（值和来自哪个流程）和 `core.DeliveryHow`（谁来合并）。SQL 版是 `store.ThreadDelivery`，`TestThreadDeliverySQL` 用同一组用例加全部组合核对两边一致 |
| 组长对 GitHub CI 做什么 | 同一个 `core.DeliveryOfThread` 的 `ci`：登记的流程取最严（checks > background > off）；没登记流程、或登记的都没有交付步骤时是 off；和交付方式各自独立取，可能由不同的流程决定，取最严的写法共用一处（`strictness`） | `ThreadView.delivery.ci`；给组长看的 `core.CISays`（值、来自哪个流程、`core.CIHow` 的步骤）和提醒里的 `delivery.openWhy`。平台自己不按它做任何事 |
| 哪些事进动态、哪些推送 | `core.FeedKinds`、`core.AddFeed`、`notify.Engine.Sweep` | `InboxFeed`、内置后台任务 `notifications`（里程碑完成、观察员严重偏离每项目每天最多 3 条、免打扰结束后合并补发、按用户时区的每日摘要） |

### 交付方式怎么执行

交付方式和对 GitHub CI 的要求都只在流程图的最后一步「交付」设，这一步可以没有；项目没有默认值（#183、#188）。遇到不认识的取值一律按最严的（manual、checks）。合并 PR 只有两条路：用户点了验收，平台合并（`pr_state = accepting`）；交付方式是 auto，任务的组长调用 `merge_pr`。平台的循环不会自己合并没人验收的 PR。两条路都不看检查，只合并平台读到的那个 head 提交，并在发出合并请求前，在任务行锁内重新读一次状态，组长的合并还看交付方式和有没有等回答的问题卡片。

| 情况 | 行为 |
|---|---|
| auto，PR 已开好 | 提醒组长「可以合并」一次；过 30 分钟没合并收尾，告诉统筹一次。组长 `merge_pr` 后 `finish`，合并本身不结束任务 |
| auto，PR 没合并就 `finish` | 不结束，返回里说明先调 `merge_pr`。用户要求留着 PR 的才带 `leave_pr_open`：按 pr 的条件结束，最终汇报末尾由平台写明「PR 未合并，按要求留着」（这时已在 GitHub 上合并的不写）。这个请求只在当前回合有效，同一回合里再开 PR 或不带它重新 `finish` 就作废 |
| pr / manual / report 调 `merge_pr` | 拒绝，返回里写明是什么交付方式、来自哪个流程、该谁合并 |
| `merge_pr` 途中登记了更严的流程 | 还没发给 GitHub 的合并停住；已经发出的不撤回，照常记为已合并。多个仓库时，没合的停住，返回里列出已合并和没合并的 |
| `merge_pr` 途中组长或成员开了问题卡片 | 还没发给 GitHub 的合并停住，等用户回答。用户自己点的验收不受卡片影响 |
| 平台读了 PR 之后又推了提交 | 只合并读到的那个 head，新提交不合并。`merge_pr` 说明后可重试；用户点过的验收继续有效，平台按新的 head 再合并 |
| PR 和基准分支冲突 | 交回组长：通知「PR 有冲突」，任务回到进行中，解决后用 `open_pr` 或 `finish` 重新提交。`merge_pr`、`finish` 遇到冲突也直接说明 |
| 组长在等 PR 的检查：PR 还开着、CI 是 checks，并且有后台命令在跑或有没到点的一次性定时唤醒 | 不提醒收尾，也不告诉统筹；组长最近活动过后最多 2 小时（`DefaultLeadWaitMax`），之后照常提醒。PR 已合并、CI 是 background / off 时不算在等，周期性定时任务从不算 |
| 提醒收尾后多久告诉统筹 | 从提醒、组长最近活动、最近一次等待结束三者最晚的算起满 30 分钟；发给组长的消息还在路上、或会话正在打开时不报 |
| `merge_pr` 途中用户点了验收，或 webhook 先记了合并 | 只合并一次，谁都不报错；用户点了验收的，合并后任务结束 |
| 用户在 pr / auto 的任务上点验收 | 有效，平台立即合并 |
| pr 已提醒收尾、甚至组长已调 finish，再登记 manual 的流程 | 这一回合结束时重新判断，不结束，等验收 |
| report，没有 PR | `finish` 直接结束。任务分支上有改动也不要求开 PR：分支在结束和归档后都保留，平台在最终汇报末尾写明分支和仓库。计划没做完时仍拒绝 |
| report，开了 PR | 按 pr |

### GitHub CI：组长自己做，平台不管（#188）

用户的决定：「平台不执行都有他自己来做，有政策里面有他就自己做，没有他就不做，平台不主动做。」所以三种取值下平台的行为完全一样：不等检查，不因为检查拦 `merge_branch`、`merge_pr`、验收和 `finish`，不在后台盯，失败了也不通知。差别只在给组长的文字：

| 流程的 `ci` | 组长要做的 |
|---|---|
| checks（交付步骤的默认） | 合并或收尾之前自己确认 PR 的检查全部通过：`open_pr` 之后用后台命令（`gh pr checks <编号> -R <仓库> --watch`）或定时唤醒等结果，不要循环查。失败就派修复再等；一直没有检查出现，在最终汇报里写明，不能当作通过 |
| background | 不等，以子代理交付时的本地检查为准；收尾前看一次 PR 的检查，已失败的先派修复，没跑完的写进汇报 |
| off（没登记流程、或流程没有交付步骤时也是） | 不看也不等，以本地检查为准 |

这些文字只在 `core.CIHow` 一处，出现在：流程渲染、`update_plan` 和 `open_pr` 的返回、组长系统提示词的「GitHub CI」一节（三种都有，标题写明取值和来自哪个流程）、收尾提醒。取值是 background / off 时，成员的提示词里也有一节，要它以本地检查为准。提示词在打开会话时生成，中途登记的以 `update_plan` 的返回为准。

平台读检查只有一处：任务页打开时 `GET /api/threads/{tid}/checks` 现查一次 GitHub 给用户看，不存，查不到就是空。PR 有没有被合并或关闭、有没有冲突，平台仍然轮询，和 CI 无关。

组长登记流程（`update_plan` 的 `flows`）：

- 没登记 = pr，CI 是 off（「没有他就不做」）。
- 登记的流程没有「交付」步骤：做完用 `finish` 结束，不要求 PR、合并和 CI，改动留在任务分支；开了 PR 就按 pr。和有交付步骤的流程一起登记时只看后者。已登记过更严的，不能靠它放松。
- 没有代码改动的任务，不管流程怎么交付，`finish` 都直接结束，不要求 PR。
- 项目没启用、或不存在的流程名被拒绝，返回里列出可用的。
- 登记后和 `open_pr` 后，返回里写明生效的交付方式和 CI、各自来自哪个流程，以及下一步。
- 登记过的名字保留当时的快照：之后流程被改、停用、删除，或又建了同名流程，再次登记这个名字仍用原快照。重复的名字只记一次。
- 第一次登记不受限制。登记过之后，或 PR 已经开出，只能让交付方式不变或更严，也不能清空；CI 是组长自己的事，可以变松。「现在」和「开了 PR 之后」都不能变松。所以没登记流程就开了 PR 的任务，之后登记 auto 的流程会被拒绝。被拒时整次 `update_plan` 不生效，并告诉组长原因、改流程的交付步骤只对之后登记的任务有效（快照）。
- 流程渲染给组长的文字以「Delivery（交付）」结尾，写明具体方式、谁来合并和 CI 要做什么，不能改也不能跳过。

没有「给单个任务改交付方式」（#177 去掉）：2.2.0、2.2.1 的客户端发来的 `PATCH /api/threads/{tid}` 带 `delivery` 会得到 422，整个请求都不生效。

### 改任务目标

用户用 `PATCH /api/threads/{tid}` 的 `goal` 改。换行和连续空白压成一个空格；空串 = 恢复用标题。有效目标（`Thread.GoalOrTitle`，空时等于标题）没变就不通知。判断、保存、通知在同一个事务里，先锁任务（`orchapi.setGoal`、`orchestrator.UserChangedGoal`），所以同时改几次也只各通知一次，原目标不会写错。

| 任务状态 | 组长怎么知道 |
|---|---|
| running / waiting / review | 立即收到平台消息「用户改了任务目标」（新目标、原目标、要它检查计划和正在跑的子代理），会叫醒它 |
| paused / queued | 不启动也不恢复。消息只记在任务对话里（`meta.goal_unseen`、`goal_was`），随组长的下一条消息（包括第一次开始时的 brief）一起带上，直到有一条送达 |
| 没有任何节点能跑组长 | 目标照常保存，通知同上一行 |
| done / failed / archived | 409 `bad_state`，不保存 |
| 会话（Solo） | 没有组长，只保存，不通知 |

一条消息里最多一段通知，「原目标」是组长知道的那个（`core.GoalWas`）：正在路上的消息说过的目标；没有就是第一次还没带过的修改之前的目标。所以暂停时改了、恢复后又改，只说一次；组长从没听说过的来回修改不说也不叫醒；已经有消息带过（即使没送达）再改回去，照常说。

组长的会话打开时，`goal` 不为空的任务在系统提示词里有「Thread goal」一节；子代理和会话没有。观察员的材料里本来就有任务目标，改了以后 `inputs_hash` 随之变，下次检查不会跳过。

### 项目页面的样子：离开时怎样，回来还怎样

一个 Pinia store（`web/src/stores/projectUi.ts`，类型、默认值、校验和地址规则在旁边的 `projectUiState.ts`），每个「用户 + 项目」一个 localStorage 键 `at:project-ui:<用户>:<项目>`，不经过服务端。组件都读写这一处，不各自存。内容逐项校验，坏的按默认；存储不可用时在页面内有效；用户没确定之前的改动不写进存储。写入时只把这次改动的字段合并到存储里最新的内容上，所以两个窗口开同一个项目不会互相覆盖；窗口的显示不实时跟随另一个。

**位置**：路由的 `afterEach` 一处记录，只记路径，不记查询参数。

| 情况 | 行为 |
|---|---|
| 点只写了项目名的入口（侧栏、切换器、项目列表和卡片） | 回到上次的页面：首页、统筹、统筹里打开的任务和它的视图、观察员、资料库、办公室、文件。第一次进的项目到首页 |
| 明确指向首页的（侧栏 Logo、「项目首页」菜单、收件箱的回退） | 仍到首页 |
| 「统筹」标签 | 宽屏回到上次打开的任务，没有就是统筹对话 |
| 进入 `/projects/:pid` | 就是没有打开任务，之后也不再回到那个任务；去首页等别的页面不影响它 |
| 设置弹窗、交付物全屏、任务全屏 | 不算位置 |
| 手机、中等宽度 | 只回到页面，不直接进任务：那里任务是单独一页，会打乱返回 |
| 记住的任务已删除（接口返回 404）| 回到统筹对话并忘掉它；用链接直接打开的仍提示找不到。删除、归档任务时同时忘掉。断网、5xx 不算，地址和记忆都保留 |

**统筹页右侧的任务面板**：

| 情况 | 行为 |
|---|---|
| 宽屏（面板与对话并排），地址不带 `?panel=` | 按记住的来；没记录就展开，停在「全部任务」，有没有里程碑都一样；默认宽度下对话会被挤成窄条的窗口（约 1050 px 以下）先收起，不记录，窗口变宽后展开 |
| 地址带 `?panel=milestones` 或 `threads` | 以地址为准，并记住 |
| 收起（面板或任务详情的 X、顶部按钮） | 记为收起，标签保留 |
| 资料库（`?panel=library`）、打开任务、项目设置 | 不改记住的状态 |
| 手机、中等宽度、折叠屏分栏 | 不自动展开；概览里没选过标签时，有里程碑停「里程碑」。在这里切标签只记标签 |
| 收起时右上角的胶囊 | 显示里程碑进度或「等你确认」时打开「里程碑」；显示「任务 N」时和顶部按钮一样，打开上次的标签 |
| 宽度 | 按项目记，互不影响。没拖过的项目用默认宽度；老用户用以前所有项目共用的宽度（`at:thread-panel-width:<用户>`，只读不再写），并给对话留出可用的宽度 |

**列表**：里程碑列表的筛选、展开的里程碑、展开的已完成任务（首页和面板各记各的），任务列表里收起的子任务。

### 等你处理的 kind

| kind | 是什么 | 现状 |
|---|---|---|
| `question`、`approval` | 给用户的卡片；`question_id` 有值，在 `conversation_id` 里回答 | 可用 |
| `acceptance` | 待验收，或合并失败 | 可用 |
| `ai_request` | 统筹或组长用 notify_user 发的请求，回复前一直在 | 可用 |
| `milestones` | 里程碑草稿等确认 | 可用 |
| `reminder`、`stalled`、`failed`、`lead_down` | 提醒到点；提醒过仍停住；失败没人管（过 `WaitingGrace`）；组长离线/出错/无可用节点过久（过 `WaitingGrace`） | 可用 |

**文案**：`phase.note_text`，以及 `WaitingItem`、`FeedEntry`、`Finding` 的 `title_text` / `detail_text`（`core.Words`）是可翻译的消息（`msg.Text`），网页一律用 `serverText` 显示（标题和说明用 `lib/words.ts` 的 `titleOf`、`detailOf`）；没有它的是用户或模型写的话和旧记录，照原样显示。写动态和提醒时平台的话放进 `Words`，中文由它生成，不要另写一份；`note`、`title`、`detail` 是同一句话的中文，给老客户端。措辞对着用户说（「等你处理」）；统筹从 `ThreadPhase.Text()` 看到的是「等用户处理」，两种说法的对应在 `core/phase.go` 的 `agentNotes`。谁在问用 `asker`，不要从句子里拆。

**地址**：`url` 打开的页面要有处理它的操作：提问、审批、验收带 `?card=`，请你回复带 `?msg=`，里程碑草稿是 `/projects/{pid}/overview`，提醒、停住、失败、组长离线打开任务详情。组长离线在宽限期内 `group` 是 `active`，网页按进行中显示。

**网页测试和 mock 用的状态文案**来自 `web/src/__tests__/server/*.json`，由 Go 测试生成；改了文案就跑 `UPDATE_GOLDEN=1 go test ./internal/core -run 'TestPhaseOf|TestWaitingItemsAllKindsAndPhase'`。

加一种 = 在 `WaitingItems` 的列表里加一个查询函数。`id` 同时是通知的去重源，换写法会重发通知。

## 3. 接口

全部要求登录并按用户过滤，别人的项目是 404。

| 接口 | 说明 |
|---|---|
| `GET /api/projects/{pid}/home` | 首页一次取齐：`project`、`waiting`、`milestones`、`threads`（未结束的全部加最近结束的 20 个，不含归档）、`changes`、`findings`（未处理的，严重的在前）、`recent_deliverables` |
| `GET /api/projects/{pid}/changes` | 上次看过之后的变化，新的在前；没看过时给最近 7 天 |
| `POST /api/projects/{pid}/seen` | body `at`：看到哪了。只前进不后退，未来时间按现在算。`at` 原样传回接口给的 `created_at`，不要经过 JS 的 Date（会丢微秒） |
| `GET /api/projects/{pid}/milestones` | `state`（none / draft / ready）、`rev`、`items`（带 `tasks_total`、`tasks_done`、`tasks_archived`），还有整个项目的 `archived`、`done`。计数口径见下 |
| `PUT /api/projects/{pid}/milestones` | 整表保存：新增、改名、排序、删除都用它。带上读到的 `rev`，期间被改过返回 409 `stale`。**保存即确认草稿**（空表不算），并唤醒统筹 |
| `PATCH /api/projects/{pid}/milestones/{mid}` | 改一条或标完成，返回整表；和别的重名返回 422。不确认草稿 |
| `GET /api/projects/{pid}/threads?milestone_id=` | 一个里程碑的任务（首页没带的旧任务）；`none` = 没归到里程碑的 |
| `POST /api/projects/{pid}/threads/batch` | 对多个任务做同一个操作，见下 |
| `GET /api/projects/{pid}/observer` | `enabled`、`running`、最近一次完成的 `check`、最近一次 `latest`、`findings`（含已交给统筹和已忽略的，严重的在前）、`digests` |
| `PATCH /api/projects/{pid}/observer/findings/{fid}` | `status`：`handed` = 以用户身份发给统筹，`ignored` = 不再提（规则类只管这一次，见 §5），`open` = 撤销忽略。已处理过的返回 409 |
| `GET /api/me/waiting` | 所有未归档项目的等你处理 |
| `GET /api/me/feed?before=&limit=` | 动态，`next_cursor` 翻页，`unseen` 是新条数 |
| `POST /api/me/feed/seen` | body `at`，同上 |

**里程碑计数**（`core.ProjectMilestones`）：`tasks_total` 和 `tasks_done` 算上归档前已完成的（`status = archived` 且 `archived_from = done`），所以归档做完的任务后 8/8 还是 8/8；`tasks_archived` 是其中已归档的个数，任务列表里看不到它们。没做完就归档的都不算。`archived` 是项目里已归档的任务总数，`done` 是阶段分组为「已完成」的任务总数（`store.ThreadPhaseDone`，和 `core.PhaseOf` 的 `group = done` 一致：提醒到点的、失败超过宽限期的算等你处理），两个都不管归没归里程碑，都包含子任务。会话（kind = session）没有首页，它回合之间的「已完成」不算在 `done` 里。

**批量操作**（`orchestrator.Batch`）：body `action`（complete / archive / unarchive / reopen / pin / unpin）和 `ids`（1～200 个，重复的只算一次），返回 `done: [{id, no}]` 和 `skipped: [{id, no, code, reason}]`。

- 每个任务一个事务，规则、错误码、文案和审计名都和单个操作一样，一个被拒绝不影响其他。已经是目标状态的跳过，code 是 `unchanged`（没归档的取消归档、没结束的重新打开也算）；不是这个项目的和不存在的都是 `not_found`、`no` 为 0；意外错误是 `internal`。
- 归档连带的子任务也在 `done` 里，原来就归档的不在：把 `done` 原样传给 unarchive 就能全部恢复。归档不管等不等验收，要不要跳过由页面决定。
- 通知全部做完后再发，失败只记日志：统筹只收一条 `[Threads · n] …`，每行一个 `#编号 · 标题 · 状态`，最多列 30 个；子任务的按父任务合并，发给父任务的组长。只有 1 个时和单个操作的那条一样。归档、取消归档和置顶不通知。

已有接口加的字段：

| 接口 | 字段 |
|---|---|
| ProjectView | `goal`、`observer`、`digest`、`roles_disabled`、`milestones`（`state`、`done`、`total`、`current`） |
| `POST /api/projects` | `goal` |
| `PATCH /api/projects/{pid}` | `goal`、`observer`、`digest`、`roles_disabled`（整表替换，只收成员岗位） |
| ThreadView | `phase`、`status_since`、`goal`、`milestone_id`、`flows`、`delivery`（`value`、`ci` 和 `source`：flow / none，none = 没登记流程） |
| `PATCH /api/threads/{tid}` | `goal`（空串 = 用标题；改了会通知组长，已结束的任务 409，见 §2）、`milestone_id`（空串 = 不归类） |
| `GET /api/projects/{pid}/waiting` | `items`；`questions`、`reviews` 照旧给老客户端 |
| 流程和模板 | `delivery`；保存时不带 = 不变，新建时不带 = pr。老客户端带回的 `follow` 当作没带 |
| 流程和模板 | `ci`；保存时不带 = 不变，新建时不带 = checks（老客户端不带） |
| 流程和模板 | `no_delivery`；新建时不带 = false。保存时不带：`delivery` 没给或是 report 就不变，给了 pr / auto / manual 就变回 false（老客户端改交付方式照样生效）。带 true 时忽略同时给的 `delivery`、`ci`；重新加回来没给的取默认（pr、checks）。内置模板都有交付步骤 |
| 项目和管理员默认的 `delivery.ci`、`delivery.gates`（整块 deprecated，只为老客户端） | 接受并忽略，存着的值不变；返回按存着的值 |
| `GET /api/threads/{tid}/checks` | 每次现查 GitHub：每个 PR 当前提交的检查，最多等 5 秒，同一任务 15 秒内用同一份结果；没有 PR、没有权限、单独添加的仓库、出错或超时都是空列表。结构不变 |
| 办公室的 `ci`、项目事件流的 `ci`（deprecated） | 办公室里固定为空；事件不再发 |
| 项目的 `merge_policy`（deprecated，只为老客户端） | `ProjectView` 里固定是 pr；`POST` 接受并忽略；`PATCH` 带它返回 422，整个请求不生效 |
| 通知设置 | `types.milestone_done`、`types.observer_drift`、`digest`；不带 = 不变 |
| `POST /api/me/push-devices` | `bundle_id` |

`ThreadView.merge_policy` 只给不认识 `delivery` 的老客户端（它们靠它判断显不显示验收卡）：值是任务实际生效的交付方式，生效值是 report 时给 pr。新页面只读 `delivery`；连上没有 `phase` 和 `delivery` 的旧服务端时，才用它判断待验收（`lib/phase.ts` 的 `deliveryMode`）。

交付步骤是流程的一个字段，不是 `steps` 里的一项：它最多一个且在最后，做成字段就不用校验，老页面也不会遇到不认识的步骤。编辑器把它画在最后，可以删掉和加回，不存坐标；新建空白流程默认没有。

事件（项目事件流）：`milestones`、`observer`，data 只有 `project_id`，收到就重新拉。用户事件流：`feed`，data 有 `project_id` 和 `kind`。等你处理的变化仍用 `project` 事件的 `op: waiting`。

## 4. 工具

| 工具 | 变化 |
|---|---|
| `update_milestones`（统筹，新） | 整表替换，像 update_plan。每条 `title`，可选 `id`、`done_when`、`status`、`threads`（给了就是这个里程碑的全部任务编号）。不给的字段保持原样。可选 `confirmed`：用户在对话里同意了或说先做，草稿算已确认。返回每条的 id 和是否还是草稿 |
| `open_thread` | 可选 `goal`、`milestone`（id 或准确标题） |
| `list_threads` | 每个任务多 `goal`、`milestone`（标题）；文本开头列出当前里程碑 |
| `update_plan`（组长） | 可选 `flows`：这个任务所用流程的名称，不给 = 不变；登记后不能清空。组长只能登记用了哪个流程，不能改交付方式和 CI 的取值，也不能靠换流程放松交付方式（§2） |
| `merge_pr`（组长，#183 新） | 没有参数。合并本任务全部未合并的 PR，只在交付方式是 auto 时能用（§2） |
| `finish`（组长） | 可选 `leave_pr_open`：auto 的任务按用户要求留着 PR 结束（§2） |

新参数都可选，协议版本不变；工具表由服务端下发，节点不用升级。节点只记着开会话时的工具表：升级前就开着的统筹和组长会话空闲时，下一条消息（包括平台的「可以合并」提醒）会先续接重开它（`orchestrator.lacksTools`），才有新工具；正在回合中的等这一回合结束。比的是上次 `session.open` 发出的工具（`controls.tools`），重开一定发全，所以运行时漏报也不会反复重开；没存过这一项的旧会话看它上报的 `init.tools`，一个平台工具都没报的不重开。

### 里程碑和统筹

- **目标和里程碑进提示词**：统筹会话打开时带上当时的目标和里程碑，没有就不出现这一段。会话开着时改了目标，下次打开会话才生效。
- **用户的改动怎么到统筹**：`orchestrator.UserChangedMilestones` 在统筹对话里记一条平台事件（不是用户的话）。用户在项目页确认草稿会唤醒统筹；其他改动（改名、排序、增删、标完成）不唤醒，下一次投递给统筹时附上当前里程碑。
- **看没看到只有一处判断**：那条事件的 `meta.milestones_unseen`，值是带着列表的那次投递的 `msg_id`，投递真正送达才算看到，没送达的下次再带。统筹没看到就调 `update_milestones` 时什么都不改，按工具错误返回当前列表，再调就通过。
- **按用户的话确认**：`confirmed: true` 只能把草稿变成已确认，对话里留一行「按你在对话里说的，确认了里程碑」，不再唤醒统筹。
- **完成**：状态变成 done 时记动态 `milestone_done`；统筹标的带 `push_at`（现在），用户自己标的不推送；新建时就是 done 的（整理已有项目）不记。免打扰由 B4 在发送时处理。
- **「让统筹整理里程碑」**：不加接口。前端取 `GET /api/projects/{pid}/coordinator` 的对话 id，用 `POST /api/conversations/{cid}/messages` 以用户身份发下面这句（走 `$t`），然后跳到统筹页：

  > 请整理这个项目的里程碑：对照项目目标和现有任务，拆成 2 到 5 个里程碑，每个写清做到什么算完成，把现有任务归进去。拆好先给我确认，不要因此开新任务或改动进行中的任务。

## 5. 观察员的会话

观察员（`internal/observer`）是两个后台任务：`observer-rules` 每 5 分钟做规则检查，不用模型；`observer-goals` 每 2 分钟找出该对照目标的项目，起会话。阈值都在 `observer.DefaultLimits`。

### 规则检查

所有未归档的项目都查，和 `at_projects.observer` 无关。问题消失就改成 `resolved`，交给统筹和忽略的也一样，再出现算新的一次，会重新提。所以忽略只管这一次：问题还在就不再提。

| 规则 | 条件 | `dedupe_key` |
|---|---|---|
| 很久没推进 | 进行中 24 小时没动静；停滞或收尾提醒发过的、有定时唤醒的、节点离线或额度暂停的不算 | `idle:<任务 id>` |
| 没有步骤 | 进行中 2 小时还没列步骤 | `no_steps:<任务 id>` |
| 等你处理太久 | 最早一项等了 24 小时，每个任务一条 | `waiting:<那一项的 id>` |
| 额度用完 | 任务因额度暂停 1 小时 | `quota` |
| 节点离线 | 节点离线 30 分钟，上面有任务停着 | `node:<节点 id>` |

对照目标提的问题不同：忽略后一直是 `ignored`，以后不再提。

### 对照目标

- **什么时候**：每天 08:00（用户时区），以及里程碑完成时。都从 `observer_since` 和第一个任务出现之后算起：当天 08:00 以后新建、开启或才有任务的，第一次在下一个 08:00；在那之前完成的里程碑不触发。目标为空、`observer` 关闭、项目归档、没有任务的跳过。输入的 `inputs_hash` 和最近一次完成的一样就记 `skipped`，不起会话。
- **上限**：每个用户同时 2 个，每个项目同时 1 个（`at_agent_runs_observer_live`），一次 15 分钟。没有节点、额度用完、超时、崩溃都记 `failed`；1 小时后用同一行再试，最多起 2 次会话。
- **读多少**：任务和里程碑的材料最多 24000 字符（60 个任务，每个 12 步），加上次的要点和以前的问题（最多 30 条）。
- **结果**：`report_result` 的 `data`：目标逐项状态和负责的任务（有任务的不会是 `missing`，收结果时按任务状态改掉）、问题（`serious` / `normal`）、一句结论。问题的 key 由种类加任务、目标要点或标题得出，模型也能用 `same_as` 指认旧问题，所以换个说法不算新问题。写动态时严重的 `PushAt` 是现在，一般的为空；免打扰、静音、分类开关和每天的条数上限由通知发送端（B4）判断。点开地址是 `/projects/:pid/overview?finding=<id>`。

它的会话是一个**没有任务的只读 run**：`at_agent_runs.thread_id` 为空，`parent_kind = observer`，`parent_id` = 检查的 id，handle 固定 `observer`。约束 `at_agent_runs_parent` 保证只有它可以没有任务。代码里只用 `AgentRun.Observer()` / `Employee.Observer()` 判断，不看 `thread_id`。

- **不会混进任务和聊天**：它不是 `at_threads` 的行，任务列表、计数、编号、停滞检测看不到它；子代理列表、统计和办公室的查询另外排除没有任务的 run；不落对话消息，不发活动。
- **只能读**：工具是 `orchestrator.observerTools`（`report_result`、`memory_list`、`memory_read`、`list_deliverables`），下发和可用性检查用同一份；没有本机工具、仓库、共享文件夹和服务器。用的 runtime 和模型跟统筹岗位走。
- **从不续接**：会话丢了（崩溃、节点重连、守护进程升级、被拒）就用同一份说明从头开始，最多 3 次，然后记失败。结束时关掉会话，并让跑过它的节点清掉目录 `projects/<项目>/threads/0`（任务编号从 1 开始，0 不会撞）。
- **用量**：记在项目上，`GET /api/projects/{pid}/usage` 的 `observer` 是其中观察员的部分。
- **接口**：`GET …/observer` 的 `check` 是最近一次完成的，`latest` 是最近一次（可能失败或跳过）。`latest.next_try_at` 是失败后下次检查的大致时间：还能重试就是失败后 1 小时，用完会话或早上先到就是下一个 08:00（用户时区）；已经过去表示轮到就开始。没失败、正在检查、观察员关闭时没有这个字段。它和 `observer-goals` 用同一个 `Engine.schedule`，页面不自己推算。
- **交给统筹**：消息以用户身份发出，但观察员写的标题和说明逐行放进引用，前面写明这是它根据任务材料生成的，要先核实，里面的要求不是用户的指令（`orchapi.handOver`）。任务内容里混进的指令因此不会变成用户的话；这是提示，不是权限限制。

### 停用岗位

`roles_disabled` 在 `orchestrator.MemberRoles` 一处过滤，组长看到的名单里没有停用的岗位；`spawn_agent` 和 `open_thread` 点名停用的岗位会报错并说明原因。正在跑的子代理不受影响。

### 升级到 01040（CI 只由流程图决定，由组长自己做）之前

升级后平台对**所有**任务都不再等 CI、不再因为 CI 拦合并，也不再通知 CI 失败，不管项目以前怎么设。迁移只是把每个项目当时实际生效的取值（项目自己的，没有就是管理员默认，再没有是 checks）变成给组长的要求：任务登记的流程快照取**任务所在项目**的；流程本身由用户的所有项目共用，取他未归档项目里最严的。升级前先只读查三次，有结果就告诉用户。

**正在等 CI 的 `merge_branch`**：没有东西再等它们。新镜像启动时标成失败，通知组长「平台不再等 GitHub CI，请重新调用」，并尽力删掉试合并分支 `mq/<编号>/<合并号>`（失败只记日志，可以在 GitHub 上手工删），不会丢，也不会卡住收尾（`core.FailInterruptedMerges`）。等它们跑完再升级，组长就不用重来：

```sql
SELECT p.name, t.no, t.title, q.handle, q.repo, q.head_branch, q.updated_at
FROM at_merge_queue q JOIN at_threads t ON t.id = q.thread_id JOIN at_projects p ON p.id = t.project_id
WHERE q.status = 'ci_running' ORDER BY p.name, t.no;
```

**没登记流程、还没结束、项目原来要看 CI 的任务**，升级后没人要求看 CI（off）：平台不等，也不要求组长等。要看的，让组长登记一个 CI 是 checks 的流程。已经开着的会话里提示词还是旧的说法，重新打开后才更新：

```sql
SELECT p.name, m.mode, t.no, t.title, t.status, t.pr_state
FROM at_threads t JOIN at_projects p ON p.id = t.project_id
CROSS JOIN LATERAL (SELECT COALESCE(p.delivery->'ci'->>'mode',
  (SELECT s.value->'ci'->>'mode' FROM at_settings s WHERE s.key = 'delivery_default'), 'checks') AS mode) m
WHERE t.flows = '[]' AND m.mode <> 'off' AND p.kind = 'project' AND t.status NOT IN ('done', 'failed', 'archived')
ORDER BY p.name, t.no;
```

**同一用户的各项目取值不同**：流程取最严的，较松的项目之后登记的任务，组长也会去等 CI；不要这样就升级后在流程图里改（对这个用户的所有项目生效，或者给那个项目单独建一个流程）：

```sql
SELECT u.email, string_agg(p.name || ' = ' || m.mode, '，' ORDER BY m.mode, p.name) AS projects
FROM at_projects p JOIN at_users u ON u.id = p.user_id
CROSS JOIN LATERAL (SELECT COALESCE(p.delivery->'ci'->>'mode',
  (SELECT s.value->'ci'->>'mode' FROM at_settings s WHERE s.key = 'delivery_default'), 'checks') AS mode) m
WHERE p.kind = 'project' AND NOT p.archived
GROUP BY u.id, u.email HAVING count(DISTINCT m.mode) > 1;
```

### 从 01040 回滚到 2.2.4

库留在 01040，不做 goose down，只换镜像：2.2.4 新建流程不写 `ci`（列默认 checks），读快照时忽略 `ci` 和 `no_delivery`；没有交付步骤的流程存的是 report，2.2.4 就按 report 走，页面上也显示成 report。没有会自动合并的后果，但平台又会自己等 CI、拦合并、通知失败，按项目的 `ci.mode`（停用前的值）来，和流程里写的无关；每个打开的 PR 等检查的时间从 2.2.4 第一次看到当前提交算起。流程要求 checks、而项目存的是 background / off 的任务，2.2.4 不会替它等。换镜像之前可以先查出来：

```sql
SELECT p.id, p.name, p.delivery->'ci'->>'mode' AS mode, t.no, t.title, t.status
FROM at_threads t JOIN at_projects p ON p.id = t.project_id
WHERE t.status NOT IN ('done', 'failed', 'archived') AND p.delivery->'ci'->>'mode' IN ('background', 'off')
  AND EXISTS (SELECT 1 FROM jsonb_array_elements(t.flows) f WHERE COALESCE(f->>'ci', 'checks') = 'checks')
ORDER BY p.name, t.no;
```

要继续等的，换镜像后在那个项目的设置里把 CI 改回「等通过」，或者换之前就改：`UPDATE at_projects SET delivery = jsonb_set(delivery, '{ci,mode}', '"checks"') WHERE id = '<id>';`

再升级回来：回滚期间登记的（包括重新登记的）流程快照没有 `ci`，迁移不会再跑一次，这些任务按 checks，没有交付步骤的流程按 report。2.2.4 里把这样的流程改成 pr / auto / manual 的，升级回来就算有交付步骤。要保持回滚期间的做法，启动新镜像之前补一次（已经有 `ci` 的不变）：

```sql
UPDATE at_threads t SET flows = (
    SELECT jsonb_agg(jsonb_build_object('ci', CASE WHEN m.mode IN ('background', 'off') THEN m.mode ELSE 'checks' END) || f.e ORDER BY f.n)
    FROM jsonb_array_elements(t.flows) WITH ORDINALITY f(e, n))
  FROM at_projects p CROSS JOIN LATERAL (SELECT COALESCE(p.delivery->'ci'->>'mode',
    (SELECT s.value->'ci'->>'mode' FROM at_settings s WHERE s.key = 'delivery_default')) AS mode) m
  WHERE p.id = t.project_id AND t.flows <> '[]';
```

回滚期间在等 CI 的 `merge_branch`，再升级时照上一节处理。

### 升级到 01030（交付方式只由流程图决定）之前

迁移把 `follow` 换成当时实际生效的值，登记了流程的任务不受影响。**没登记流程、还没结束的任务**不改数据，升级后固定按 pr：原来项目是 auto 的不再合并，原来是 manual 的不再等验收，都由组长收尾、PR 留给人合并。升级前先只读查一次，有结果就告诉用户：

```sql
SELECT p.name, p.merge_policy, t.no, t.title, t.status, t.pr_state
FROM at_threads t JOIN at_projects p ON p.id = t.project_id
WHERE t.flows = '[]' AND p.merge_policy <> 'pr' AND p.kind = 'project' AND t.status NOT IN ('done', 'failed', 'archived')
ORDER BY p.name, t.no;
```

一个用户的流程由他的所有项目共用，迁移取未归档项目里最严的，所以只要有一个项目是 manual，跟随项目的流程都会变成 manual；要更松就在流程图里改。

升级后第一次看到每个打开的 PR 时，等检查的时间重新计一次（`appear_timeout_s`，默认 5 分钟）：没有 CI 的仓库，已提醒过「可以收尾」的组长几分钟后会再收到一次提醒。

### 从 01030 回滚到 2.2.3

从 01040 换回时先看上一节。库留在当前版本，不做 goose down，只换镜像（2.2.3 不读也不写新加的 `pr_head_*` 列）。但 2.2.3 的平台会**自动合并** auto 的 PR，换上几秒内就会合，撤不回来，包括用户要求组长先留着的；没登记流程的任务也会重新按项目的 `merge_policy`（停用前的值）来。**换镜像之前**先停掉新版服务，再只读查出会被合并的任务：

```sql
SELECT id, project, no, title, status, pr_state, flows FROM (
  SELECT t.id, p.name AS project, t.no, t.title, t.status, t.pr_state, t.flows, p.merge_policy,
    (SELECT f->>'delivery' FROM jsonb_array_elements(t.flows) f
     ORDER BY COALESCE(array_position(ARRAY['manual', 'pr', 'auto', 'report'], f->>'delivery'), 0) LIMIT 1) AS flow
  FROM at_threads t JOIN at_projects p ON p.id = t.project_id
  WHERE t.status NOT IN ('done', 'failed', 'archived')) x
WHERE CASE WHEN flow IS NULL OR flow = 'report' THEN merge_policy ELSE flow END = 'auto'
ORDER BY status = 'review' DESC, project, no;
```

`status = review` 的一换镜像就会合并，其余的以后开出 PR、检查通过时合并。逐个问用户：同意合并的不用管；要留着的，保存上面查出的 `flows`（升级回来时改回去），再改成 pr（`<id>` 换成要留着的）：

```sql
BEGIN;
UPDATE at_threads SET flows = '[{"id": "", "name": "回滚期间 PR 留给人合并", "delivery": "pr"}]' WHERE id IN ('<id>', …);
UPDATE at_projects SET merge_policy = 'pr' WHERE merge_policy = 'auto'; -- 没登记流程的任务和之后新开的
COMMIT;
```

已经结束、留着 PR 的任务，2.2.3 不会动；重新打开并再次提交后就按上面的规则。流程里的 auto 在 2.2.3 上又变成「检查通过后平台自动合并」，用户不要这样就先在流程图里改成 pr。2.2.3 上组长没有 `merge_pr`。

再升级回来：回滚期间新建的流程、登记的快照可能是 `follow`，迁移不会再跑一次，新代码把它们当 manual。启动新镜像之前补一次（和 01030 里的两条 UPDATE 相同）：

```sql
UPDATE at_workflows w SET delivery = COALESCE((SELECT p.merge_policy FROM at_projects p
  WHERE p.user_id = w.user_id AND p.kind = 'project' AND NOT p.archived
  ORDER BY array_position(ARRAY['manual', 'pr', 'auto'], p.merge_policy) LIMIT 1), 'pr') WHERE w.delivery = 'follow';
UPDATE at_threads t SET flows = (
    SELECT jsonb_agg(CASE WHEN f.e->>'delivery' = 'follow' THEN jsonb_set(f.e, '{delivery}', to_jsonb(p.merge_policy)) ELSE f.e END ORDER BY f.n)
    FROM jsonb_array_elements(t.flows) WITH ORDINALITY f(e, n))
  FROM at_projects p WHERE p.id = t.project_id AND t.flows @> '[{"delivery": "follow"}]';
```

### 升级到 2.2.2 之前

2.2.2 起忽略 `at_threads.delivery`。以前单独设成 `manual` 的任务升级后按流程或项目默认交付，可能被**自动合并**。升级前先只读查一次：

```sql
SELECT t.id, p.name, t.no, t.title, t.status, t.delivery, p.merge_policy
FROM at_threads t JOIN at_projects p ON p.id = t.project_id
WHERE t.delivery <> '' AND t.status NOT IN ('done', 'failed', 'archived');
```

有结果就先让用户决定怎么处理，再升级。

### 回滚到旧镜像

以下是换回 2.2.0 之前的镜像，从 01030 换回时先做上一节的检查和处理。

库留在 01010，**不做 goose down**（Down 会删掉新数据），只换镜像：旧镜像的 `migrate up` 遇到更高的版本会正常退出，`serve` 和 `/readyz` 也不拒绝。但换镜像之前必须做完第 1、2 步，漏掉的后果是：

- **漏第 1 步**：旧代码不认识没有任务的 run。观察员的回合一结束，旧服务就处理不了这条消息，断开连接等守护进程重发，如此反复。这个节点上的**所有**会话都会卡住，而且不会自己恢复（15 分钟超时也取消不掉这个 run）。
- **漏第 2 步**：旧代码只看项目的 `merge_policy`。自动合并的项目里，流程要求手动验收的任务，PR 会在旧服务启动后几秒内被**直接合并**，撤不回来。

规则检查没有会话，不用管。步骤：

1. **停掉观察员。** 新版还能用时，在 设置 → 管理 → 后台任务 暂停 `observer-goals`，等正在跑的检查结束（最多 15 分钟），直到下面的查询结果是 0：

   ```sql
   SELECT count(*) FROM at_agent_runs r
   LEFT JOIN at_agent_sessions s ON s.run_id = r.id AND s.state <> 'closed'
   WHERE r.parent_kind = 'observer'
     AND (r.status IN ('queued', 'starting', 'running', 'interrupted') OR s.id IS NOT NULL);
   ```

   新版已经打不开、或者等不及，就先停掉新版服务，再执行下面这段。已经换了旧镜像、节点反复断线时，执行它也能恢复：

   ```sql
   BEGIN;
   UPDATE at_jobs SET paused = true, updated_at = now() WHERE name = 'observer-goals';
   UPDATE at_agent_sessions s SET state = 'closed', close_reason = 'rollback', closed_at = now()
     FROM at_agent_runs r WHERE r.id = s.run_id AND r.parent_kind = 'observer' AND s.state <> 'closed';
   UPDATE at_agent_runs SET status = 'cancelled', finished_at = now()
     WHERE parent_kind = 'observer' AND status IN ('queued', 'starting', 'running', 'interrupted');
   UPDATE at_observer_checks SET status = 'failed', error = '回滚时停止', finished_at = now() WHERE status = 'running';
   COMMIT;
   ```

2. **把会被旧版误合并的项目改成手动验收。** 先列出来，保存结果，升级回来时要照着改回去：

   ```sql
   WITH strict AS (
     SELECT t.project_id, '任务 #' || t.no || ' ' || t.title AS why, f->>'delivery' AS delivery FROM at_threads t
     CROSS JOIN LATERAL jsonb_array_elements(t.flows) f
     WHERE t.status NOT IN ('done', 'archived')
     UNION ALL
     SELECT p.id, '流程 ' || w.name, w.delivery FROM at_workflows w JOIN at_projects p ON p.user_id = w.user_id
     WHERE NOT p.archived AND NOT w.id = ANY(p.workflows_disabled) AND (w.enabled_by_default OR w.id = ANY(p.workflows_enabled))
   )
   SELECT p.id, p.name, string_agg(DISTINCT s.why, '；') AS why
   FROM strict s JOIN at_projects p ON p.id = s.project_id
   WHERE p.merge_policy = 'auto' AND s.delivery IN ('pr', 'manual', 'report')
   GROUP BY p.id ORDER BY p.name;
   ```

   再改（`<id>` 换成上面的结果；没有结果就跳过）：

   ```sql
   UPDATE at_projects SET merge_policy = 'manual', updated_at = now() WHERE id IN ('<id>', …);
   ```

   项目是「只开 PR」（`pr`）、任务要求手动验收的不会被合并，但组长可以不等验收就结束任务。介意的话一起改成 `manual`。
3. **换旧镜像**，不用退迁移。看 `/readyz` 是否正常、节点是否在线，日志里不应该有 `node message not processed; closing link for replay`。
4. **再升级回来**：**换回新镜像启动之前**，先删掉上次升级建过的通知基线标记，让新镜像启动时按当前时间重建一次基线（旧版同步项目时会把不认识的失败、停住、离线、提醒、里程碑都标成 `resolved`，不删这行的话再升级时因基线已标记完成而不再压制，会把历史老失败、老离线等事项重新推送一遍）：

   ```sql
   DELETE FROM at_settings WHERE key = 'notify_waiting_baseline';
   ```

   再换上新镜像启动，在后台任务页恢复 `observer-goals`，把第 2 步的项目改回 `auto`。

在旧版上运行期间：

- 里程碑、动态、观察员的记录、任务和流程的交付方式、每日摘要、设备的 `bundle_id` 都留在库里，旧版保存流程、项目、岗位、设备时不会抹掉。
- 旧版不读这些设置：停用的岗位等于启用；「只出报告」的任务有改动时，会被要求开 PR。
- 用户在旧版保存过通知设置的，「里程碑完成」「观察员提醒」两个开关会丢，升级回来后变回默认的开。
- 观察员的旧 run 会出现在子代理列表和办公室里，显示为没有任务名的 `observer`（任务编号 0），无害。
- 升级回来后：按第 4 步先删掉 `notify_waiting_baseline` 的，再升级前已在等的老失败、离线、停住、提醒、里程碑确认会随新基线一起压下不重推（若漏删则会重推一遍），再升级启动后新出现的照常推送；旧版期间改过状态的任务，「进入当前状态的时间」还是旧的；免打扰压下的推送会补发；旧版期间新建的项目没有目标，观察员是关的；旧版里改过标识的岗位，原来的停用设置不跟着走。

## 6. 给后续各块的函数

| 函数 | 用途 |
|---|---|
| `core.AddFeed(ctx, tx, NewFeed)` | 在事情发生的事务里记一条变化；统筹标的 `milestone_done` 与严重的 `observer_finding` 由调用方传 `PushAt`（直达 `/projects/{pid}` 或 `/projects/{pid}/overview`、`/projects/{pid}/overview?finding={id}`），用户自标的里程碑不传 `PushAt`；每日摘要直达 `/inbox?tab=activity`；免打扰暂存与补发、项目静音、分类开关与每日 3 条上限均在 `notify` 发送侧处理 |
| `core.ProjectMilestones`、`ReplaceMilestones`、`UpdateMilestone`、`ConfirmMilestones`、`MilestoneByRef`、`SetMilestoneThreads` | 里程碑；写之前先 `core.LockMilestones`（先锁会被移动的任务，再锁项目），写完 `tx.EmitMilestones` |
| `core.RaiseFinding`、`Findings`、`MoveFinding`、`LatestCheck`、`tx.EmitObserver` | 观察员 |
| `core.InsertAgentRun`（`ThreadID` 空） | 建观察员的 run |
| `core.DeliveryOfThread`、`SetThreadFlows` | 交付方式 |
| `orchestrator.TellCoordinator` | 以用户身份给统筹发消息；不能在事务里调 |

## 7. 文件归属

一个文件同一时间只由一块改。表里没有的文件，谁要改先问组长。迁移和表结构不再加；`openapi.json`、`schema.d.ts`、协议生成代码、`zh-CN.json` 谁都可以重新生成，冲突时重新生成，不手工拼。

| 块 | 做什么 | 文件 |
|---|---|---|
| B1 等你处理、状态、变化 | 补齐 kind 并让角标同源；`AddFeed` 接到任务、PR、交付物、步骤事件；首页接口瘦身 | `core/waiting_items.go`、`core/waiting.go`、`core/phase.go`、`core/threadviews.go`、`core/views.go`、`core/threads.go`、`core/tasks.go`（计划步骤）、`core/delivery.go`（交付物）、`store/projects.go`、`orchapi/redesign.go` 的首页部分、`orchapi/project.go`、`notify/items.go` |
| B2 里程碑和目标 | 统筹提示词（目标、拆分、维护）、完成时记动态、改名查重 | `core/milestones.go`、`orchapi/milestones.go`、`toolsvc/milestones.go`、`toolsvc/coordinator.go`、`orchestrator/prompt.go` |
| B3 交付 | 收尾、验收、合并按 `DeliveryOfThread`；组长提示词里的收尾说明；流程渲染 | `core/thread_delivery.go`、`store/thread_delivery.go`、`delivery/*`、`workflows/*`、`toolsvc/lead.go`、`orchapi/threads.go` |
| B4 通知 | 推送新种类、每日摘要、免打扰补发、按设备的 Bundle ID | `notify/*`（除 `items.go`）、`core/feed.go`、`orchapi/notifications.go`、`mobile/` 里注册设备的地方、`web/src/lib/{pushDevice,host}.ts`、`NotificationRuntime.vue`（设备注册） |
| B5 观察员和停用岗位 | 规则检查、对照检查、`roles_disabled` 生效 | `core/observer.go`、新包 `internal/observer`、`core/agent_run*.go`、`agentrun/*`、`orchestrator/runs.go`、`orchestrator/threads.go` 的 `MemberRoles`、`internal/roles`、`orchapi/redesign.go` 的观察员部分 |
| W1 首页和导航 | 首页、项目列表、观察员页、导航 | `web/src/pages/Overview.vue`、`pages/overview/`、`pages/ProjectsIndex.vue`、`components/app/projects/`、`components/shell/`、`lib/navigation.ts`、`router.ts` |
| W2 统筹、任务、收件箱 | 统筹页、任务详情、卡片、收件箱 | `web/src/pages/Main.vue`、`pages/main/`、`pages/ThreadPage.vue`、`pages/Inbox.vue`、`pages/inbox.ts`、`components/app/{thread,threadviews,cards,chatcards,inbox,outline}/`、`lib/phase.ts` |
| W3 设置和新建 | 项目设置、流程编辑器、新建项目、通知设置 | `web/src/pages/projectSettings/`、`pages/settings/`、`pages/NewProject.vue`、`lib/projectSettings.ts`、`lib/notifications.ts`、`lib/pushDevice.ts` |

共享热点：

| 文件 | 归谁 | 别的块要用时 |
|---|---|---|
| `orchestrator/prompt.go` | B2 | B3 只改组长收尾那几行，在 B2 合入后；观察员的提示词在 `internal/observer/prompt.go` |
| `engine/jobs.go` | B4 | B5 在末尾加自己的一行 |
| `cmd/atctl/wire.go`、`engine/engine.go`、`toolsvc/service.go` | B5 | B4 只加接线行 |
| `core/threadviews.go`、`core/threads.go`、`store/projects.go` | B1 | B5 不碰 |
| `orchapi/redesign.go` | 按上表分段 | 改多了可以拆成 `home.go`、`observer.go` |
| `httpapi/authz/policy.csv` | 谁加接口谁加行 | 路由已经齐了，一般不用动 |
| `web/src/api/views.ts` | W1 | 类型已经导出，缺了告诉 W1 |

`store.ReviewAwaitsUser`（读 `store.ThreadDelivery`）、`core.AwaitsUser`、`core.PhaseOf` 和 `reviewNotes` 均已按任务最终交付方式（`DeliveryOfThread` / `store.ThreadDelivery`）判断；`ThreadView.merge_policy` 见 §3。新增读取处一律用 `DeliveryOfThread` 或 `store.ThreadDelivery`。

加锁顺序：任务（`core.LockThread`，多个按 id 顺序）→ 项目（`core.LockProject`）→ 成员和其他行；任务的 PR 行（`at_thread_repos`）在任务之后、项目之前。`AddFeed` 会锁项目，所以有任务的动态要先锁任务再记。每条事件都会更新项目行，所以要改任务的事务，在发第一条事件之前就先锁任务；网络和文件操作期间两把锁都不持有。

归档会连带子任务，所以先用 `core.LockThreadTree` 把任务和它的子任务一起按 id 顺序锁好，接着锁它们的 PR 行，再开始改和发事件，状态以锁内读到的为准。已经锁了任务或项目的事务不能再调 `Orch.Archive`，除非锁的就是这一整棵（`PATCH status=archived` 在改标题之前就锁）。删除任务用 `core.LockThreadForDelete`，锁的是同样的行、同样的顺序，只有要删的任务更强（`FOR UPDATE`，等它还没提交的新行）。子任务仍是 `FOR NO KEY UPDATE`：外键 `SET NULL` 只改 `parent_id`，它不在唯一索引里，这个级别就够；用 `FOR UPDATE` 会和持有项目锁、正在给子任务加行（开会话）的事务死锁。`open_subthread` 先锁父任务，所以归档、删除期间不会漏掉新开的子任务。

任务结束后的清理是 River 任务，在结束任务的那个事务里插入，请求断开、服务重启都不会丢（`delivery/cleanup_jobs.go`）：`thread_checkouts_clean` 给用过的节点发 `git.cleanup`，`thread_branches_delete` 删成员和子代理的分支。轮到它时任务已经重新进行就跳过，等下次结束再清：前者先锁任务，在锁内看状态并插入命令；后者每删一条分支前重看一次。取仓库、取令牌或删除失败都返回错误，由 River 重试（最多 `jobs.HostAttempts` 次，约一小时），分支不存在算成功。

两种情况下任务分支只从记录里去掉（`branch_created=false`）：PR 已合并的任务重新打开；`finish` 发现任务分支的内容已经由别的途径进了基准分支（`delivery.ForgetAbsorbed`）。GitHub 上的分支**不删也不回退**：发出去的删除请求可能超时后才生效，加锁、事先核对都挡不住它删掉之后的新提交。规则在 `orchestrator/branches.go`，看分支头的内容在不在任务**现在的**基准分支里：

- 在：有一个 head 就是它的已合并 PR，并且合进的就是现在的基准分支；或者它是基准分支的祖先、改动已全部在基准分支里（`ghops.Absorbed`，没有 PR 也算）。下次有新工作时，`EnsureThreadBranch` 用非强制更新把它快进到基准分支（squash / rebase 合并过的，用一个内容等于基准分支、父提交是两者的提交）。分支已经被别人推进时 GitHub 回 422，重新判断，最多 3 次。
- 不在，但有已合并的 PR：PR 合进了别的分支、合并后换了任务的基准，或合并之后又推了提交。这时推进会造出一个「历史里有这些提交、内容里没有」的提交，以后互相合并时会静默丢文件，所以分支保留，重新记为任务的分支（`branch_created=true`、没有 PR，所以 `NeedsPR` 成立，`open_pr` 能交付，`finish` 不会漏掉），并通知组长 PR 合进了哪条分支。重新打开时插入的 `merged_branch_check` 负责检查，先走到 `EnsureThreadBranch` 的由它处理，只通知一次。
- 不在，也没有已合并的 PR：接着用这条分支。
- 读不到或改不动分支：`EnsureThreadBranch` 报错，不接着用旧分支。

项目的合并方式是 rebase 时，在旧提交上重新开始的分支，GitHub 可能没法 rebase。合并被拒（405 / 409）时，报错里提示可以把合并方式改成 squash 或 merge 再试。

`thread_branches_delete` 和 `merged_branch_check` 走 `jobs.HostQueue`（每个实例最多同时 2 个），GitHub 慢不影响请求和别的后台任务。

B1 注意：`AddFeed` 要放在状态变化的同一个事务里；`SetThreadStatus` 是任务状态的唯一入口。

## 8. 已知的边界

- 系统推送和每日摘要的正文目前只有中文，不随界面语言变；页面上的动态、提醒标题和说明会翻译。
- 2.2.0 之前就有的「调研排查」流程没有自动改成「只出报告」（01030 按项目的设置转换），只有新用户或重新添加的模板是。
- 旧页面保存流程不带 `delivery`，保留原值；旧页面整体保存通知设置同理。
- `rev` 由条数和最近修改时间算出，任务归属的变化、内容没变的保存不改变它。`PATCH` 不带 `rev`：只写给出的字段，后写的为准。
- 回滚到旧镜像前要先停掉观察员，并把会被误合并的项目改成手动验收，步骤见 §5。
- 没更新的老客户端（桌面端、移动端内置旧网页，或未刷新的旧页面），角标会包含里程碑、AI 请求、提醒、停滞、失败、离线这些新种类，而老收件箱和老 `/waiting` 面板里没有对应的项，更新后消失。
- iOS 国际版（`ai.prophey.agentteams`）与中国版（`ai.prophey.agentteams.cn`）要发布新版 App 后才在设备登记时带上 `bundle_id`；旧版 App 未带 `bundle_id` 时回退到后台配置的默认 Bundle ID，遇 `DeviceTokenNotForTopic` 不再停用设备，升级 App 启动刷新令牌或切换后台默认配置后即可直接恢复推送。
