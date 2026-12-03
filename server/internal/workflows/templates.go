package workflows

import "github.com/touwaeriol/agent-teams/server/internal/msg"

// Template is a built-in flow a user can add as is or start from (docs/v2/workflows.md 内置模板).
// Its texts are message keys (Chinese); the web app translates them into the user's language
// before saving. Steps name no role: the lead decides who does each one.
type Template struct {
	Key              string     `json:"key" doc:"feature / bugfix / research / security"`
	Name             string     `json:"name"`
	Description      string     `json:"description"`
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
	return FlowDraft{Name: t.Name, Description: t.Description, Steps: t.Steps, Edges: t.Edges, EnabledByDefault: &on}
}

func step(id, kind string, col, row int, name, instructions string) FlowStep {
	return FlowStep{ID: id, Kind: kind, Name: name, Instructions: instructions, X: float64(col * gridCol), Y: float64(row * gridRow)}
}

func optional(s FlowStep) FlowStep {
	s.Optional = true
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

func featureTemplate() Template {
	devs := from("dev_a", "dev_b")
	return Template{
		Key: "feature", Name: msg.K("功能开发"), EnabledByDefault: true,
		Description: msg.K("做一个新功能或较大的改动：先问清需求、出设计给用户确认，再拆开并行开发。"),
		Steps: []FlowStep{
			step("requirements", "work", 0, 1, msg.K("确认需求"), msg.K("问清目标、范围和验收标准，不清楚的地方问用户。\n做完的标准：目标和验收标准写清楚了。")),
			step("explore", "work", 1, 1, msg.K("探索方案"), msg.K("列出 2~3 个可行方案，比较改动面、风险和工作量。\n做完的标准：有推荐方案和理由。")),
			step("design", "work", 2, 1, msg.K("编写设计文档"), msg.K("把推荐方案写成设计文档或原型，发布成交付物。\n做完的标准：用户能在浏览器里打开看。")),
			step("design_ok", approvalKind, 3, 1, msg.K("等用户确认设计"), msg.K("请用户看设计，收集意见。\n做完的标准：用户明确同意；不同意就回去改设计。")),
			step("plan", "work", 4, 1, msg.K("规划和拆分任务"), msg.K("按设计拆成几块可以并行的任务，写清每块的产出和依赖。\n做完的标准：拆分覆盖设计的全部内容。")),
			step("dev_a", "work", 5, 0, msg.K("开发 A"), msg.K("按任务写代码和测试（并行的块数按拆分结果定，图里只画两块示意）。\n做完的标准：按改动范围在本地跑过 CI 对应的检查（语法、类型、lint、相关测试）并通过，命令和结果写进 complete_task，已提交推送。")),
			step("dev_b", "work", 5, 1, msg.K("开发 B"), msg.K("同上，和开发 A 同时进行。\n做完的标准：同开发 A。")),
			optional(step("docs", "work", 5, 2, msg.K("文档和配置"), msg.K("有文档、配置、文案要改时顺手做掉。\n做完的标准：改动已提交。"))),
			step("code_review", "review", 6, 1, msg.K("代码审核"), msg.K("审查全部改动。编码规范：抽象、复用、解耦、低嵌套、简洁、低侵入；测试覆盖到改动，没有安全隐患；核对本地检查结果。\n做完的标准：审核通过；不通过或本地检查没写、没通过，退回对应的开发返工。")),
			step("pr", "work", 7, 1, msg.K("合并、开 PR"), msg.K("合并各分支，开 PR，不等 GitHub CI：它在后台兜底，失败了平台通知组长派修复，不挡合并和部署。\n做完的标准：PR 已开。")),
			step("ci", "review", 8, 1, msg.K("本地检查"), msg.K("在合并后的提交上按改动范围跑本地检查（CI 对应的命令）。\n做完的标准：检查全部通过；失败就退回修复。")),
			optional(step("deploy_ok", approvalKind, 9, 0, msg.K("等用户授权部署"), msg.K("需要更新服务时，说明改动和目标机器，请用户授权。\n做完的标准：用户明确说部署。"))),
			optional(step("deploy", "work", 10, 0, msg.K("部署更新服务"), msg.K("部署前在要部署的提交上跑一次全量本地检查（以它为准）、备份数据库，然后更新服务并验证。\n做完的标准：新版本在线、功能可用。"))),
			step("report", "work", 11, 1, msg.K("汇报收尾"), msg.K("写收尾报告：改了什么、本地检查结果、是否已部署。\n做完的标准：报告已发给用户。")),
		},
		Edges: joined(
			chain("requirements", "explore", "design", "design_ok", "plan"),
			edges(rejectEdge, msg.K("不同意：改设计"), from("design_ok"), "design"),
			edges(nextEdge, "", from("plan"), "dev_a", "dev_b", "docs"),
			edges(nextEdge, "", from("dev_a", "dev_b", "docs"), "code_review"),
			edges(rejectEdge, msg.K("不通过：退回对应的开发"), from("code_review"), devs...),
			chain("code_review", "pr", "ci"),
			edges(rejectEdge, msg.K("本地检查失败：修复"), from("ci"), devs...),
			edges(branchEdge, msg.K("需要更新服务"), from("ci"), "deploy_ok"),
			edges(branchEdge, msg.K("不需要更新服务"), from("ci"), "report"),
			chain("deploy_ok", "deploy", "report"),
		),
	}
}

func bugfixTemplate() Template {
	return Template{
		Key: "bugfix", Name: msg.K("Bug 修复"), EnabledByDefault: true,
		Description: msg.K("修一个已知的缺陷：先复现、找到根因再修，修完带回归测试并验证。"),
		Steps: []FlowStep{
			step("reproduce", "work", 0, 1, msg.K("复现问题"), msg.K("按描述、日志、截图做出最小复现，最好写成一个失败的测试。\n做完的标准：能稳定复现，或说清复现不了的原因。")),
			step("reproduced", "decision", 1, 1, msg.K("复现了吗？"), msg.K("看复现结果决定往下走还是先补信息。\n做完的标准：已复现就往下；复现不了就问用户补信息再试。")),
			step("root_cause", "work", 2, 1, msg.K("定位根因"), msg.K("找到出问题的代码和触发条件。\n做完的标准：根因能解释全部现象。")),
			step("pick_fix", "decision", 3, 1, msg.K("选修法"), msg.K("评估修法和影响面。\n做完的标准：修法明确就直接修；影响大或有几种修法就先问用户。")),
			step("fix_ok", approvalKind, 4, 0, msg.K("等用户确认修法"), msg.K("给出几种修法、影响面和推荐。\n做完的标准：用户选定修法；不同意就重新出方案。")),
			step("fix", "work", 5, 1, msg.K("修复和回归测试"), msg.K("改代码，补回归测试。\n做完的标准：复现用例修前失败、修后通过；按改动范围在本地跑过 CI 对应的检查（语法、类型、lint、相关测试）并通过，命令和结果写进 complete_task，已提交推送。")),
			step("code_review", "review", 6, 1, msg.K("代码审核"), msg.K("审查修复。编码规范：抽象、复用、解耦、低嵌套、简洁、低侵入；回归测试确实覆盖根因；核对本地检查结果。\n做完的标准：审核通过；不通过或本地检查没写、没通过，退回修复。")),
			step("pr_ci", "review", 7, 1, msg.K("合并、开 PR、本地检查"), msg.K("合并分支，在合并后的提交上跑本地检查，通过就开 PR，不等 GitHub CI（后台兜底，失败了平台通知组长派修复，不挡合并和部署）。\n做完的标准：本地检查全部通过、PR 已开；失败退回修复。")),
			optional(step("deploy_ok", approvalKind, 8, 0, msg.K("等用户授权部署"), msg.K("需要更新服务时，说明修复内容和目标机器，请用户授权。\n做完的标准：用户明确说部署。"))),
			optional(step("deploy", "work", 9, 0, msg.K("部署更新服务"), msg.K("部署前在要部署的提交上跑一次全量本地检查（以它为准）、备份数据库，然后更新服务。\n做完的标准：修复已上线。"))),
			step("verify", "review", 10, 1, msg.K("验证关闭"), msg.K("按原来的复现步骤再走一遍，写关闭说明。\n做完的标准：问题不再出现；还在就回去重新定位。")),
		},
		Edges: joined(
			chain("reproduce", "reproduced", "root_cause", "pick_fix"),
			edges(rejectEdge, msg.K("复现不了：问用户补信息"), from("reproduced"), "reproduce"),
			edges(branchEdge, msg.K("影响大或几种修法"), from("pick_fix"), "fix_ok"),
			edges(branchEdge, msg.K("修法明确"), from("pick_fix"), "fix"),
			chain("fix_ok", "fix", "code_review", "pr_ci"),
			edges(rejectEdge, msg.K("不同意：重出方案"), from("fix_ok"), "pick_fix"),
			edges(rejectEdge, msg.K("不通过"), from("code_review"), "fix"),
			edges(rejectEdge, msg.K("本地检查失败"), from("pr_ci"), "fix"),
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
		Key: "research", Name: msg.K("调研排查"),
		Description: msg.K("弄清一个问题或比较几个选项：只读调查、给出结论，不改代码、不开 PR。"),
		Steps: []FlowStep{
			step("scope", "work", 0, 1, msg.K("明确问题和范围"), msg.K("写清要回答什么问题、查到什么程度为止。\n做完的标准：问题和范围写清楚；不清楚先问用户。")),
			step("split", "work", 1, 1, msg.K("拆分调查方向"), msg.K("按代码、日志数据、外部资料等方向拆开。\n做完的标准：每个方向有明确要查的点。")),
			step("code", "work", 2, 0, msg.K("查代码"), msg.K("读相关代码和提交记录，只读不改。\n做完的标准：相关逻辑讲清楚，带文件和行号。")),
			step("logs", "work", 2, 1, msg.K("查日志和数据"), msg.K("只读地查日志、数据库、运行状态。\n做完的标准：关键现象有证据（日志片段、查询结果）。")),
			optional(step("external", "work", 2, 2, msg.K("查外部资料"), msg.K("需要时查官方文档、issue、同类做法。\n做完的标准：引用的资料注明出处。"))),
			step("analyze", "work", 3, 1, msg.K("汇总分析"), msg.K("把各方向的发现合起来，得出结论和建议。\n做完的标准：结论有证据支撑，待定问题列出来。")),
			step("enough", "decision", 4, 1, msg.K("证据够吗？"), msg.K("检查结论是否站得住。\n做完的标准：够了就写报告；不够退回补充调查。")),
			step("report", "work", 5, 1, msg.K("写报告"), msg.K("写调研报告，较长的发布成交付物。\n做完的标准：报告包含结论、证据、建议和待定问题。")),
			step("conclusion_ok", approvalKind, 6, 1, msg.K("等用户确认结论"), msg.K("把报告和待定问题交给用户。\n做完的标准：用户认可结论；有追问就退回补充调查。")),
			optional(step("memory", "work", 7, 1, msg.K("记录到项目记忆"), msg.K("以后还会用到的事实和决定写进项目记忆（不写凭证）。\n做完的标准：记忆已更新。"))),
			step("wrap_up", "work", 8, 1, msg.K("收尾"), msg.K("汇报结论；要动手改的，另开讨论串按功能开发或 Bug 修复流程做。\n做完的标准：报告已发给用户。")),
		},
		Edges: joined(
			chain("scope", "split"),
			edges(nextEdge, "", from("split"), probes...),
			edges(nextEdge, "", probes, "analyze"),
			chain("analyze", "enough", "report", "conclusion_ok", "memory", "wrap_up"),
			edges(rejectEdge, msg.K("证据不足：补充调查"), from("enough"), probes...),
			edges(rejectEdge, msg.K("有追问：补充调查"), from("conclusion_ok"), probes...),
		),
	}
}

func securityTemplate() Template {
	checks := []string{"code_audit", "config_check", "net_test"}
	return Template{
		Key: "security", Name: msg.K("安全审计"),
		Description: msg.K("对自己的代码和部署做安全检查：先确认范围和授权，只测自己拥有或已授权的目标。"),
		Steps: []FlowStep{
			step("targets", "work", 0, 1, msg.K("明确目标和归属"), msg.K("列出要审计的代码、服务、机器，确认都归用户所有。\n做完的标准：每个目标的归属都清楚。")),
			step("scope_ok", approvalKind, 1, 1, msg.K("等用户确认范围"), msg.K("把目标清单和测试方式交给用户。\n做完的标准：用户明确授权范围；不清楚就回去重新确认。")),
			step("code_audit", "review", 2, 0, msg.K("代码审计"), msg.K("按安全检查要点过一遍代码：鉴权、输入校验、令牌和密钥的处理。\n做完的标准：发现的问题带文件和行号。")),
			step("config_check", "review", 2, 1, msg.K("配置和部署检查"), msg.K("查端口、防火墙、TLS、权限、密钥存放。\n做完的标准：每项给出现状和结论。")),
			optional(step("net_test", "review", 2, 2, msg.K("网络测试"), msg.K("只对授权目标做非破坏性测试。\n做完的标准：测试命令和结果有记录。"))),
			step("findings", "work", 3, 1, msg.K("汇总发现并定级"), msg.K("合并发现，按高、中、低定级，写修复建议。\n做完的标准：每条发现有等级、证据和建议。")),
			step("any_fix", "decision", 4, 1, msg.K("有要修的吗？"), msg.K("看有没有需要修复的问题。\n做完的标准：有就请用户决定修哪些；没有直接写报告。")),
			step("fix_ok", approvalKind, 5, 0, msg.K("等用户决定修哪些"), msg.K("列出问题、风险和修复成本，给出推荐。\n做完的标准：用户选定要修的问题；都不修就直接写报告。")),
			optional(step("fix", "work", 6, 0, msg.K("修复"), msg.K("按 Bug 修复流程修，较大的另开讨论串。\n做完的标准：修复已合并（需要时已部署）。"))),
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
