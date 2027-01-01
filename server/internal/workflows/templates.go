package workflows

import "github.com/touwaeriol/agent-teams/server/internal/msg"

// Template is a built-in flow a user can add as is or start from (docs/v2/workflows.md 内置模板).
// Its texts are message keys (Chinese); the web app translates them into the user's language
// before saving. Steps name no member role (the lead decides who does each one); the lead's own
// steps (decisions, merging, wrapping up) are role lead. The platform does not review: the
// development flows have a code review step (codeReview) between the changes and the merge.
type Template struct {
	Key              string     `json:"key" doc:"feature / bugfix / research / security"`
	Name             string     `json:"name"`
	Description      string     `json:"description"`
	Delivery         string     `json:"delivery" enum:"pr,auto,manual,report"`
	CI               string     `json:"ci" enum:"checks,background,off"`
	NoDelivery       bool       `json:"no_delivery" doc:"The flow has no delivery step (see the flow)"`
	EnabledByDefault bool       `json:"enabled_by_default" doc:"The suggested default; the user may change it when adding"`
	Steps            []FlowStep `json:"steps"`
	Edges            []FlowEdge `json:"edges"`
}

// Canvas grid of the templates (web editor flow.ts COL / ROW).
const (
	gridCol = 240
	gridRow = 130
)

// Templates is the built-in library in display order.
func Templates() []Template {
	return []Template{featureTemplate(), bugfixTemplate(), researchTemplate(), securityTemplate()}
}

// Draft is the template as a flow to create.
func (t Template) Draft() FlowDraft {
	on := t.EnabledByDefault
	return FlowDraft{Name: t.Name, Description: t.Description, Steps: t.Steps, Edges: t.Edges, Delivery: t.Delivery, CI: t.CI, NoDelivery: &t.NoDelivery, EnabledByDefault: &on}
}

func step(id, kind string, col, row int, name, instructions string) FlowStep {
	return FlowStep{ID: id, Kind: kind, Name: name, Instructions: instructions, X: float64(col * gridCol), Y: float64(row * gridRow)}
}

func optional(s FlowStep) FlowStep {
	s.Optional = true
	return s
}

// lead marks a step the lead does itself (a decision, merging), not a task to assign.
func lead(s FlowStep) FlowStep {
	s.Role = leadRole
	return s
}

// edges is one kind of arrow from each of froms to each of tos.
func edges(kind, label string, froms []string, tos ...string) []FlowEdge {
	var out []FlowEdge
	for _, f := range froms {
		for _, t := range tos {
			out = append(out, FlowEdge{From: f, To: t, Kind: kind, Label: label})
		}
	}
	return out
}

// chain is "then" arrows along ids.
func chain(ids ...string) []FlowEdge {
	var out []FlowEdge
	for i := 1; i < len(ids); i++ {
		out = append(out, FlowEdge{From: ids[i-1], To: ids[i], Kind: nextEdge})
	}
	return out
}

func from(ids ...string) []string { return ids }

func joined(parts ...[]FlowEdge) []FlowEdge {
	var out []FlowEdge
	for _, p := range parts {
		out = append(out, p...)
	}
	return out
}

// codeReview is the review of all changes before the merge, shared by the development flows.
func codeReview(col, row int) FlowStep {
	return step("code_review", reviewKind, col, row, msg.K("代码审查"), msg.K("合并前起独立的只读子代理审查全部改动，不能由写代码的子代理自己审。下面两方面都要审：\n1. 代码逻辑：行为正确，边界和出错情况都处理，测试覆盖到改动（修缺陷要覆盖根因），没有安全隐患。\n2. 编码规范：抽象、复用、解耦、低嵌套、简洁、低侵入，逐项给结论；项目另有规范的一并遵守。\n改动大或风险高时，可以用不同模型的审查员各审一遍（可选）。\n做完的标准：必须修的问题都已修完并复审通过，才能合并、开 PR、请用户验收；审查结论写进最终汇报。"))
}

// reviewEdges puts codeReview between the steps that change code and the merge, back to each on a failed review.
func reviewEdges(changes []string) []FlowEdge {
	return joined(
		edges(nextEdge, "", changes, "code_review"),
		edges(rejectEdge, msg.K("审查不通过：退回修改"), from("code_review"), changes...),
		chain("code_review", "pr_ci"),
	)
}

func featureTemplate() Template {
	devs := from("dev_a", "dev_b", "dev_n")
	return Template{
		Key: "feature", Name: msg.K("功能开发"), Delivery: defaultDelivery, CI: defaultCI, EnabledByDefault: true,
		Description: msg.K("做一个新功能或较大的改动：方案和调研同时进行，定好契约后拆开并行开发，审查和检查通过后合并。"),
		Steps: []FlowStep{
			step("design", "work", 0, 0, msg.K("需求和方案"), msg.K("问清目标、范围和验收标准，比较可行方案，定下推荐方案；改动大的写成设计文档并发布成交付物。\n做完的标准：目标、验收标准和方案都写清楚了。")),
			step("survey", "work", 0, 2, msg.K("调研现有代码"), msg.K("和需求方案同时进行：读相关代码，找出要改的文件、可复用的部分和测试的写法，只读不改。\n做完的标准：改动点和可复用的代码列清楚，带文件路径。")),
			step("contract", "work", 1, 1, msg.K("定契约"), msg.K("按方案定下各块共用的契约：接口签名、数据结构（表结构、协议、类型），以及共享热点文件（外壳、导航、词条等）归哪一块改。契约很小时组长直接写进各块的指令，不单独起子代理。\n做完的标准：契约已提交推送或写进各块指令，各块开发互不等待。")),
			step("dev_a", "work", 2, 0, msg.K("开发 A"), msg.K("按方案和契约拆成可以并行的几块，块数按方案定（图里画 A、B……N 示意），每块一个子代理，各自改代码、测试、文档和配置，同一回合起。\n做完的标准：按改动范围跑过检查（语法、类型、lint、相关测试等）并通过，跑了什么、结果如何写进 report_result，已提交推送。")),
			step("dev_b", "work", 2, 1, msg.K("开发 B"), msg.K("同上，和其他块同时进行。\n做完的标准：同开发 A。")),
			optional(step("dev_n", "work", 2, 2, msg.K("开发 N"), msg.K("同上，块数按方案定，用不到的块不起。\n做完的标准：同开发 A。"))),
			codeReview(3, 1),
			lead(step("pr_ci", "review", 4, 1, msg.K("合并、开 PR、检查"), msg.K("代码审查通过后，用 merge_branch 合并各块的分支、开 PR，在合并结果上做检查。\n做完的标准：检查全部通过、PR 已开；失败退回对应的开发；需要更新服务时进入部署，否则结束。"))),
			optional(step("deploy", "work", 5, 1, msg.K("部署更新服务"), msg.K("部署前备份数据库，在要部署的提交上做一次全量检查，然后更新服务并验证。\n做完的标准：新版本在线、功能可用。"))),
		},
		Edges: joined(
			edges(nextEdge, "", from("design", "survey"), "contract"),
			edges(nextEdge, "", from("contract"), devs...),
			reviewEdges(devs),
			edges(rejectEdge, msg.K("检查失败：退回开发"), from("pr_ci"), devs...),
			edges(branchEdge, msg.K("需要更新服务"), from("pr_ci"), "deploy"),
		),
	}
}

func bugfixTemplate() Template {
	fixes := from("fix", "test")
	return Template{
		Key: "bugfix", Name: msg.K("Bug 修复"), Delivery: defaultDelivery, CI: defaultCI, EnabledByDefault: true,
		Description: msg.K("修一个已知的缺陷：复现和定位根因同时进行，修复和回归测试同时进行，审查和检查通过后合并，再验证。"),
		Steps: []FlowStep{
			step("reproduce", "work", 0, 0, msg.K("复现问题"), msg.K("按描述、日志、截图做出最小复现，最好写成一个失败的测试。\n做完的标准：能稳定复现，或说清复现不了的原因。")),
			step("root_cause", "work", 0, 2, msg.K("定位根因"), msg.K("和复现同时进行：读代码、日志，找到出问题的代码和触发条件。\n做完的标准：根因能解释全部现象。")),
			lead(step("decide", "decision", 1, 1, msg.K("复现了吗？选修法"), msg.K("看复现和根因，评估修法和影响面。\n做完的标准：复现不了就问用户补信息再试；修法明确就直接修；影响大或有几种修法就先问用户。"))),
			step("fix_ok", approvalKind, 2, 0, msg.K("等用户确认修法"), msg.K("给出几种修法、影响面和推荐。\n做完的标准：用户选定修法；不同意就重新出方案。")),
			step("fix", "work", 3, 0, msg.K("修复"), msg.K("按选定的修法改代码，和回归测试同时进行。\n做完的标准：复现用例修后通过；按改动范围跑过检查（语法、类型、lint、相关测试等）并通过，跑了什么、结果如何写进 report_result，已提交推送。")),
			step("test", "work", 3, 2, msg.K("回归测试"), msg.K("基于复现用例补回归测试，覆盖根因和相关的边界情况，和修复同时进行。\n做完的标准：测试在修复前失败、在修复后的代码上通过（修复还没合并时在修复分支上验证）；跑了什么、结果如何写进 report_result，已提交推送。")),
			codeReview(4, 1),
			lead(step("pr_ci", "review", 5, 1, msg.K("合并、开 PR、检查"), msg.K("代码审查通过后，用 merge_branch 合并分支，在合并后的提交上做检查，通过就开 PR。\n做完的标准：检查全部通过、PR 已开；失败退回修复或回归测试。"))),
			optional(step("deploy_ok", approvalKind, 6, 0, msg.K("等用户授权部署"), msg.K("需要更新服务时，说明修复内容和目标机器，请用户授权。\n做完的标准：用户明确说部署。"))),
			optional(step("deploy", "work", 7, 0, msg.K("部署更新服务"), msg.K("部署前在要部署的提交上做一次全量检查、备份数据库，然后更新服务。\n做完的标准：修复已上线。"))),
			step("verify", "review", 8, 1, msg.K("验证关闭"), msg.K("按原来的复现步骤再走一遍，写关闭说明。\n做完的标准：问题不再出现；还在就回去重新定位。")),
		},
		Edges: joined(
			edges(nextEdge, "", from("reproduce", "root_cause"), "decide"),
			edges(rejectEdge, msg.K("复现不了：问用户补信息"), from("decide"), "reproduce"),
			edges(branchEdge, msg.K("影响大或几种修法"), from("decide"), "fix_ok"),
			edges(branchEdge, msg.K("修法明确"), from("decide"), fixes...),
			edges(nextEdge, "", from("fix_ok"), fixes...),
			edges(rejectEdge, msg.K("不同意：重出方案"), from("fix_ok"), "decide"),
			reviewEdges(fixes),
			edges(rejectEdge, msg.K("检查失败"), from("pr_ci"), fixes...),
			edges(branchEdge, msg.K("需要更新服务"), from("pr_ci"), "deploy_ok"),
			edges(branchEdge, msg.K("不需要更新服务"), from("pr_ci"), "verify"),
			chain("deploy_ok", "deploy", "verify"),
			edges(rejectEdge, msg.K("没修好：重新定位"), from("verify"), "root_cause"),
		),
	}
}

func researchTemplate() Template {
	probes := []string{"code", "logs", "external"}
	return Template{
		Key: "research", Name: msg.K("调研排查"), Delivery: "report", CI: defaultCI, EnabledByDefault: true,
		Description: msg.K("弄清一个问题或比较几个选项：只读调查、给出结论，不改代码、不开 PR。"),
		Steps: []FlowStep{
			lead(step("scope", "work", 0, 1, msg.K("明确问题、拆分方向"), msg.K("写清要回答什么问题、查到什么程度为止，按代码、日志数据、外部资料等方向拆开，每个方向一个子代理，同一回合起。\n做完的标准：问题和范围写清楚（不清楚先问用户），每个方向有明确要查的点。"))),
			step("code", "work", 1, 0, msg.K("查代码"), msg.K("读相关代码和提交记录，只读不改。\n做完的标准：相关逻辑讲清楚，带文件和行号。")),
			step("logs", "work", 1, 1, msg.K("查日志和数据"), msg.K("只读地查日志、数据库、运行状态。\n做完的标准：关键现象有证据（日志片段、查询结果）。")),
			optional(step("external", "work", 1, 2, msg.K("查外部资料"), msg.K("需要时查官方文档、issue、同类做法。\n做完的标准：引用的资料注明出处。"))),
			step("report", "work", 2, 1, msg.K("汇总分析并写报告"), msg.K("把各方向的发现合起来，得出结论和建议，写成调研报告，较长的发布成交付物。\n做完的标准：结论有证据支撑；报告包含结论、证据、建议和待定问题。")),
			step("conclusion_ok", approvalKind, 3, 1, msg.K("核对证据、等用户确认结论"), msg.K("先看证据够不够，够了把报告和待定问题交给用户。\n做完的标准：用户认可结论；证据不足或有追问就退回补充调查。")),
			lead(step("wrap_up", "work", 4, 1, msg.K("记忆和收尾"), msg.K("以后还会用到的事实和决定写进项目记忆（不写凭证）；汇报结论，要动手改的另开任务按功能开发或 Bug 修复流程做。\n做完的标准：报告已发给用户，需要记的已写进记忆。"))),
		},
		Edges: joined(
			edges(nextEdge, "", from("scope"), probes...),
			edges(nextEdge, "", probes, "report"),
			chain("report", "conclusion_ok", "wrap_up"),
			edges(rejectEdge, msg.K("证据不足或有追问：补充调查"), from("conclusion_ok"), probes...),
		),
	}
}

func securityTemplate() Template {
	checks := []string{"code_audit", "config_check", "net_test"}
	return Template{
		Key: "security", Name: msg.K("安全审计"), Delivery: defaultDelivery, CI: defaultCI,
		Description: msg.K("对自己的代码和部署做安全检查：先确认范围和授权，只测自己拥有或已授权的目标。"),
		Steps: []FlowStep{
			step("targets", "work", 0, 1, msg.K("明确目标和归属"), msg.K("列出要审计的代码、服务、机器，确认都归用户所有。\n做完的标准：每个目标的归属都清楚。")),
			step("scope_ok", approvalKind, 1, 1, msg.K("等用户确认范围"), msg.K("把目标清单和测试方式交给用户。\n做完的标准：用户明确授权范围；不清楚就回去重新确认。")),
			step("code_audit", "review", 2, 0, msg.K("代码审计"), msg.K("按安全检查要点过一遍代码：鉴权、输入校验、令牌和密钥的处理。\n做完的标准：发现的问题带文件和行号。")),
			step("config_check", "review", 2, 1, msg.K("配置和部署检查"), msg.K("查端口、防火墙、TLS、权限、密钥存放。\n做完的标准：每项给出现状和结论。")),
			optional(step("net_test", "review", 2, 2, msg.K("网络测试"), msg.K("只对授权目标做非破坏性测试。\n做完的标准：测试命令和结果有记录。"))),
			lead(step("findings", "work", 3, 1, msg.K("汇总发现并定级"), msg.K("合并发现，按高、中、低定级，写修复建议。\n做完的标准：每条发现有等级、证据和建议。"))),
			lead(step("any_fix", "decision", 4, 1, msg.K("有要修的吗？"), msg.K("看有没有需要修复的问题。\n做完的标准：有就请用户决定修哪些；没有直接写报告。"))),
			step("fix_ok", approvalKind, 5, 0, msg.K("等用户决定修哪些"), msg.K("列出问题、风险和修复成本，给出推荐。\n做完的标准：用户选定要修的问题；都不修就直接写报告。")),
			optional(step("fix", "work", 6, 0, msg.K("修复"), msg.K("按 Bug 修复流程修，较大的另开任务。\n做完的标准：修复已合并（需要时已部署）。"))),
			optional(step("retest", "review", 7, 0, msg.K("复测"), msg.K("用原来的方法再测一遍。\n做完的标准：问题已消除；没消除退回修复。"))),
			step("report", "work", 8, 1, msg.K("审计报告"), msg.K("写报告：范围、发现、已修和遗留风险，遗留风险记进项目记忆。\n做完的标准：报告已发给用户。")),
		},
		Edges: joined(
			chain("targets", "scope_ok"),
			edges(rejectEdge, msg.K("范围不清：重新确认"), from("scope_ok"), "targets"),
			edges(nextEdge, "", from("scope_ok"), checks...),
			edges(nextEdge, "", checks, "findings"),
			chain("findings", "any_fix"),
			edges(branchEdge, msg.K("有要修的"), from("any_fix"), "fix_ok"),
			edges(branchEdge, msg.K("没有"), from("any_fix"), "report"),
			edges(branchEdge, msg.K("修选中的"), from("fix_ok"), "fix"),
			edges(branchEdge, msg.K("都不修"), from("fix_ok"), "report"),
			chain("fix", "retest", "report"),
			edges(rejectEdge, msg.K("没消除"), from("retest"), "fix"),
		),
	}
}
