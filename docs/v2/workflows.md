# 工作流程（流程图）

用户在 设置 → 工作流程 里画流程图，写下一件事怎么做：有哪些步骤、先后顺序、哪些步骤并行、审查不通过退回到哪里。讨论串的组长拆任务时**参考**项目的流程（2026-11-28 定：只给组长参考，平台不按图自动展开任务，也不拦流程外的任务；#74 定：步骤不绑定岗位，每一步谁来做由组长决定）。

## 数据（迁移 00560、00620）

- `at_workflows`：用户级模板，`(user_id, name)` 唯一，最多 20 个流程，列表按名称排序。
  - `steps`：`[{id, name, role, kind, instructions, x, y, optional}]`，最多 30 个。`role` **可选**：成员岗位的 key（如 `dev`）或 `lead`（组长自己做），填了就是建议的岗位，空 = 组长决定谁来做；`kind` = `work` 做事 / `review` 审查 / `decision` 决策 / `approval` 等用户确认；`optional: true` = 可选步骤，组长按需执行（如部署、更新服务）。`x`、`y` 只是画布位置。`optional` 存在 `steps` 的 JSON 里，没有单独的列。
  - #93 起步骤还可以有（同样只存在 `steps` 的 JSON 里，不需要迁移）：`agent`（runtime 或岗位方案 id）、`model`；`kind` 多了 `meeting` 会议合并；`multi: {count 2–6, agents[]}` 表示由多个成员各自独立做（work）或审（review），渲染成同一个 group 的多份任务，组名 = 步骤 id（`m<数字>` 形式的 id 渲染成 `g-<id>`，`GroupName`）；`meet: {writer, host, lander, max_minutes, max_turns}` 只用于 meeting 步骤，writer/host 是步骤 id（host 还可以是 `lead`），lander 是岗位或步骤 id。不是 work/review 的步骤保存时丢掉 `multi`，不是 meeting 的丢掉 `meet`。
  - 组长看到的渲染里，每个有 ≥2 条入线的步骤带一行 `Join:`，由 `JoinScenarios` 按"所走分支下可达的入线"算出：纯并行（等全部）、纯条件（只等走到的那条）、按分支场景分别说明，场景超过 8 个时用通用文字；`reject` 回环不算入线。web 编辑器的 flow.ts 和服务端共用测试样例 `server/internal/workflows/testdata/join_scenarios.json`。
  - `edges`：`[{from, to, kind, label}]`，最多 60 条。`kind` = `next`（然后）、`branch`（条件分支，`label` 写条件，必填）或 `reject`（不通过退回）。同一对步骤同一种连线只能有一条，不能连回自己。
  - `enabled_by_default`（00620 由 `is_default` 改来，默认 TRUE）：默认启用的流程对所有没手动关掉它的项目生效；默认禁用的只对手动启用它的项目生效。
- `at_projects.workflows_enabled` / `workflows_disabled`（TEXT[]，00620）：项目存的是**相对默认值的调整**，不是“选了哪些”——`workflows_enabled` = 默认禁用、本项目手动启用的流程，`workflows_disabled` = 默认启用、本项目手动关掉的流程。生效集合（按列表顺序）= （默认启用且不在 `workflows_disabled` 里）或在 `workflows_enabled` 里（`workflows.Effective`）。流程的默认值改了以后，没手动调整过它的项目跟着变；新建的默认启用流程自动进所有项目。一个项目可以生效多个流程，组长按每个任务挑合适的。删除流程时从各项目的两列里去掉它。
- 00620 之前项目存的是 `at_projects.workflows`（`{}` = 全部流程，`{none}` = 不用，否则是选中的 id）。迁移把所有已有流程设成默认启用，并把旧值转成 `workflows_disabled`（`{}` → 空；`{none}` → 全部流程；选了 id → 没选中的那些），行为不变。

一个步骤连出几条“然后”，这几步并行；几条“然后”指向同一步，它要等前面全部完成。一个步骤连出几条“条件分支”，只走条件成立的那一条（组长判断），没走的分支不建任务，汇合处只等走过的那条。

## 接口

`GET/POST /api/workflows`、`POST /api/workflows/batch`、`PUT/DELETE /api/workflows/{id}`、`GET /api/workflow-templates`（`internal/httpapi/workflows_routes.go`），岗位只是建议，保存时不校验它在不在团队里（已经删掉的岗位不挡保存和切“默认启用”，渲染提示词时标成已不在团队），空岗位任何类型的步骤都可以。`enabled_by_default` 创建时不传为 `true`，更新时不传保留原值（`FlowDraft.EnabledByDefault` 是指针，`OnByDefault(fallback)` 取值）。项目用 `PATCH /api/projects/{pid}` 的 `workflows_enabled` / `workflows_disabled` 调整（各自整列替换，id 必须是自己的流程，去重，每列最多 20 个）；`ProjectView` 返回这两列。

## 内置模板

服务端内置 4 套模板（`internal/workflows/templates.go`，设计稿 #72 v4）。步骤都**不填岗位**（组长决定谁来做），文字是中文消息键。

- **自动补建**（#76）：每个用户的流程库第一次被读到时（`GET /api/workflows`、组长提示词取流程、项目改流程调整时，都经过 `workflows.List`），`workflows.Seed` 按模板自带的默认启用状态把 4 套建好，并记下 `at_users.workflows_seeded_at`。新用户和上线前就有的用户都一样，每人只补一次，用户删掉的模板不会再冒出来。用户已经有的模板（同名，或者步骤 id 完全相同，即用别的语言添加过的）不重复建；流程库满 20 个后剩下的不建。补建在一个事务里先 `FOR UPDATE` 锁住用户行，并发的第一次读也只建一份。服务端没有翻译表，所以补建的文字是中文。
- 设置 → 工作流程 里的“从模板新建”和“一次添加全部”照旧可用，可以用来找回删掉的模板。前端会按界面语言翻译后再保存（en/ja/ko 在 `web/src/i18n/locales`）。

| key | 名称 | 用途 | 步骤 | 建议默认启用 |
|---|---|---|---|---|
| `feature` | 功能开发 | 新功能或较大改动：问清需求、设计给用户确认、拆开并行开发、审核、PR、本地检查，可选部署 | 14 | 是 |
| `bugfix` | Bug 修复 | 已知缺陷：复现、定位根因、选修法（影响大先问用户）、修复带回归测试、审核、PR+本地检查，可选部署、验证关闭 | 11 | 是 |
| `research` | 调研排查 | 只读调查给结论：并行查代码 / 日志数据 / 外部资料，汇总、写报告、用户确认，可选记进项目记忆 | 11 | 否 |
| `security` | 安全审计 | 自己的代码和部署：确认归属和授权范围、并行代码审计 / 配置检查 / 网络测试、定级，用户决定修哪些后修复复测 | 11 | 否 |

- 步骤说明 = 设计稿“每一步”的说明 + 换行 + “做完的标准：…”；类型、可选标记、连线（然后 / 条件分支 / 不通过退回）照图转写，坐标按编辑器网格（列 × 240，行 × 130）。
- 图上指向整个并行框的退回线，模型里没有“组”，转成给框里每个步骤各连一条同样文字的退回线：功能开发的“代码审核”“本地检查”连到开发 A、开发 B（可选的“文档和配置”不连）；调研排查的“证据够吗？”“等用户确认结论”连到三个“查…”步骤。
- **本地检查代替等 GitHub CI**（#104）：开发和修复步骤做完的标准是按改动范围在本地跑过 `.github/workflows/ci.yml` 里对应 job 的命令（server：`gofmt -l`、`go vet`、`go test`；web：`npm test`、`typecheck`、`lint`、`build`；node：`npm test`、`typecheck`；protocol：`make test-protocol` 加生成代码校验），语法、类型、lint 一定跑，慢的测试至少跑受影响的包，命令和结果写进 `complete_task`；审核步骤核对这份结果，没写或没通过就退回。本地检查通过就合并、开 PR，不等 GitHub CI：它在后台兜底，失败了平台通知组长派修复，不挡合并和部署。部署前在要部署的提交上跑一次全量本地检查，以它为准。成员提示词（`orchestrator.memberGuide`）、审查员预设（`roles.Presets`）和 `complete_task` 的工具描述里有同样的要求；已有项目里用户自己写的岗位说明不会被改。
- 有 3 个“等用户确认”步骤图上没有退回线，照图不补：功能开发和 Bug 修复的“等用户授权部署”本身在“需要更新服务”分支上（不授权就是走另一条分支），安全审计的“等用户决定修哪些”出去是“修选中的”（→ 修复）和“都不修”（→ 审计报告）两条条件分支，二选一。
- 接口：`GET /api/workflow-templates` → `{templates: [{key, name, description, enabled_by_default, steps, edges}]}`，顺序固定；`POST /api/workflows/batch`，body `{workflows: FlowDraft[]}`（1～20 个），在一个事务里逐个校验并创建，任何一个不合法、重名或超过每用户 20 个的上限就整体回滚，返回那个问题（422）；成功 201 → `{workflows: Flow[]}`（`workflows.CreateAll`）。

## 生效

`orchestrator.systemAppend` 给组长（`tier = lead`）的系统提示末尾加一节“## 工作流程：<名称>”（`workflows.RenderAll`；选了多个流程时是“## 工作流程（N 个）”，先说明按任务性质挑最合适的流程并在回复里说明按哪个走，再每个流程一节“### 流程：<名称>”）：一段怎么用的说明（流程是参考，每一步谁来做由组长决定，写了岗位的是建议岗位；`depends_on` 体现先后和汇合、并行步骤不串起来、退回时开返工任务、等用户确认的步骤用 `ask_user`，用户不同意时沿这一步的退回线重做再请用户确认；可选步骤按需执行；流程外的情况可以调整但要说明），然后附一份 Mermaid 流程图（`workflows.Mermaid`，和用户画的图一致：实线然后、带条件的实线条件分支、虚线退回；节点写名称、岗位（有才写）、类型、可选标记），再按“然后 / 条件分支”连线的拓扑顺序列出每一步的详细说明（岗位（有才写）、类型、可选标记、说明、然后 → / 不通过退回 →）。没填岗位的步骤不写岗位；已经不在团队里的岗位会标出来，让组长换一个合适的。统筹和成员不收到流程。新的组长会话才读到改动。

## 以后

- 平台按图展开任务、退回时自动开返工任务（需要时再加，当前只做参考）。
- 讨论串里显示走到哪一步。
- 步骤级的额外技能、插件、MCP。
