# 工作流程（流程图）

用户在 设置 → 工作流程 里画流程图，写下一件事怎么做：有哪些步骤、先后顺序、哪些步骤并行、审查不通过退回到哪里。讨论串的组长拆任务时**参考**项目的流程（2026-11-28 定：只给组长参考，平台不按图自动展开任务，也不拦流程外的任务；#74 定：步骤不绑定岗位，每一步谁来做由组长决定）。

## 数据（迁移 00560、00620）

- `at_workflows`：用户级模板，`(user_id, name)` 唯一，最多 20 个流程，列表按名称排序。
  - `steps`：`[{id, name, role, kind, instructions, x, y, optional}]`，最多 30 个。`role` **可选**：成员岗位的 key（如 `dev`）或 `lead`（组长自己做），填了就是建议的岗位，空 = 组长决定谁来做；`kind` = `work` 做事 / `review` 审查 / `decision` 决策 / `approval` 等用户确认；`optional: true` = 可选步骤，组长按需执行（如部署、更新服务）。`x`、`y` 只是画布位置。`optional` 存在 `steps` 的 JSON 里，没有单独的列。
  - `edges`：`[{from, to, kind, label}]`，最多 60 条。`kind` = `next`（然后）、`branch`（条件分支，`label` 写条件，必填）或 `reject`（不通过退回）。同一对步骤同一种连线只能有一条，不能连回自己。
  - `enabled_by_default`（00620 由 `is_default` 改来，默认 TRUE）：默认启用的流程对所有没手动关掉它的项目生效；默认禁用的只对手动启用它的项目生效。
- `at_projects.workflows_enabled` / `workflows_disabled`（TEXT[]，00620）：项目存的是**相对默认值的调整**，不是“选了哪些”——`workflows_enabled` = 默认禁用、本项目手动启用的流程，`workflows_disabled` = 默认启用、本项目手动关掉的流程。生效集合（按列表顺序）= （默认启用且不在 `workflows_disabled` 里）或在 `workflows_enabled` 里（`workflows.Effective`）。流程的默认值改了以后，没手动调整过它的项目跟着变；新建的默认启用流程自动进所有项目。一个项目可以生效多个流程，组长按每个任务挑合适的。删除流程时从各项目的两列里去掉它。
- 00620 之前项目存的是 `at_projects.workflows`（`{}` = 全部流程，`{none}` = 不用，否则是选中的 id）。迁移把所有已有流程设成默认启用，并把旧值转成 `workflows_disabled`（`{}` → 空；`{none}` → 全部流程；选了 id → 没选中的那些），行为不变。

一个步骤连出几条“然后”，这几步并行；几条“然后”指向同一步，它要等前面全部完成。一个步骤连出几条“条件分支”，只走条件成立的那一条（组长判断），没走的分支不建任务，汇合处只等走过的那条。

## 接口

`GET/POST /api/workflows`、`PUT/DELETE /api/workflows/{id}`（`internal/httpapi/workflows_routes.go`），保存时校验填了的岗位必须在用户的团队里（成员岗位或 `lead`），空岗位任何类型的步骤都可以。`enabled_by_default` 创建时不传为 `true`，更新时不传保留原值（`FlowDraft.EnabledByDefault` 是指针，`OnByDefault(fallback)` 取值）。项目用 `PATCH /api/projects/{pid}` 的 `workflows_enabled` / `workflows_disabled` 调整（各自整列替换，id 必须是自己的流程，去重，每列最多 20 个）；`ProjectView` 返回这两列。

## 生效

`orchestrator.systemAppend` 给组长（`tier = lead`）的系统提示末尾加一节“## 工作流程：<名称>”（`workflows.RenderAll`；选了多个流程时是“## 工作流程（N 个）”，先说明按任务性质挑最合适的流程并在回复里说明按哪个走，再每个流程一节“### 流程：<名称>”）：一段怎么用的说明（流程是参考，每一步谁来做由组长决定，写了岗位的是建议岗位；`depends_on` 体现先后和汇合、并行步骤不串起来、退回时开返工任务、等用户确认的步骤用 `ask_user`，用户不同意时沿这一步的退回线重做再请用户确认；可选步骤按需执行；流程外的情况可以调整但要说明），然后附一份 Mermaid 流程图（`workflows.Mermaid`，和用户画的图一致：实线然后、带条件的实线条件分支、虚线退回；节点写名称、岗位（有才写）、类型、可选标记），再按“然后 / 条件分支”连线的拓扑顺序列出每一步的详细说明（岗位（有才写）、类型、可选标记、说明、然后 → / 不通过退回 →）。没填岗位的步骤不写岗位；已经不在团队里的岗位会标出来，让组长换一个合适的。统筹和成员不收到流程。新的组长会话才读到改动。

## 以后

- 平台按图展开任务、退回时自动开返工任务（需要时再加，当前只做参考）。
- 讨论串里显示走到哪一步。
- 步骤级的额外技能、插件、MCP。
