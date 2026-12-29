package orchestrator

import (
	"strings"
	"testing"

	"github.com/touwaeriol/agent-teams/server/internal/core"
	"github.com/touwaeriol/agent-teams/server/internal/runtimes"
	"github.com/touwaeriol/agent-teams/server/internal/store"
)

// TestLeadReceiptPrompt: the lead's guide and the brief both ask for a short tell_user receipt
// (understanding, split, decisions) before the work, without ending the turn; the brief carries
// the user's own words when the thread has a source message.
func TestLeadReceiptPrompt(t *testing.T) {
	th := core.Thread{No: 3, Title: "登录", Brief: "修登录", Branch: "thread/3-x"}
	g := guide(staff("lead", ""), &th)
	for _, want := range []string{"tell_user", "receipt", "3–8 lines", "how you understand", "how you plan to split", "the user to decide", "do not end the turn"} {
		if !strings.Contains(g, want) {
			t.Fatalf("lead guide lacks %q", want)
		}
	}
	if strings.Contains(guide(core.Employee{Tier: "member"}, &th), "tell_user") || strings.Contains(guide(staff("coordinator", ""), nil), "tell_user") {
		t.Fatal("tell_user offered outside the lead")
	}
	b := briefText(th, store.Project{}, nil)
	if !strings.Contains(b, "tell_user") || strings.Contains(b, "用户原话") {
		t.Fatalf("brief %q", b)
	}
	b = briefText(th, store.Project{}, &core.Message{Content: "按截图修"})
	if !strings.Contains(b, "触发这个任务的用户原话") || !strings.Contains(b, "按截图修") {
		t.Fatalf("brief with source %q", b)
	}
}

// TestReplyLanguagePrompt: every tier gets the platform's reply-language rule; the project
// instructions come right after the guide (before the role spec), the rule right after them,
// and without instructions the rule still sets the default language. Leads and coordinators are
// told that their end-of-turn text is shown to the user.
func TestReplyLanguagePrompt(t *testing.T) {
	th := core.Thread{No: 3, Title: "登录", Branch: "thread/3-x"}
	spec := store.Role{Instructions: "你是工程师。"}
	cases := []struct {
		name string
		e    core.Employee
		t    *core.Thread
	}{
		{"coordinator", core.Employee{Tier: "coordinator", Spec: withTierDefaults(spec, "coordinator")}, nil},
		{"lead", core.Employee{Tier: "lead", Spec: withTierDefaults(spec, "lead")}, &th},
		{"member", core.Employee{Tier: "member", Name: "dev-1", Role: "dev", Spec: spec}, &th},
	}
	for _, c := range cases {
		with := strings.Join(leadingSections(c.e, c.t, "使用中文进行沟通"), "\n\n")
		ins, lang, role := strings.Index(with, "## Project instructions"), strings.Index(with, "## Reply language"), strings.Index(with, "## Role instructions")
		if ins < 0 || lang < ins || role < lang {
			t.Fatalf("%s: order 项目指令=%d 回复语言=%d 岗位说明=%d:\n%s", c.name, ins, lang, role, with)
		}
		without := strings.Join(leadingSections(c.e, c.t, ""), "\n\n")
		if strings.Contains(without, "## Project instructions") || !strings.Contains(without, "## Reply language") || !strings.Contains(without, "default is Chinese") {
			t.Fatalf("%s: no default language rule:\n%s", c.name, without)
		}
		for _, want := range []string{"end of each turn", "tell_user", "report_result", "message_agent", "ask_lead", "does not mean you should reply in English"} {
			if !strings.Contains(without, want) {
				t.Fatalf("%s: language rule lacks %q", c.name, want)
			}
		}
		if lead := strings.Contains(without, "not a console log"); lead != (c.e.Tier != "member") {
			t.Fatalf("%s: end-of-turn emphasis %v", c.name, lead)
		}
		if words := strings.Contains(without, `a thread is a "任务" to the user`); words != (c.e.Tier != "member") {
			t.Fatalf("%s: user-facing words rule %v", c.name, words)
		}
	}
	solo := core.Employee{Tier: "lead", Spec: store.Role{Solo: true}}
	if strings.Contains(languageSection(solo, &th), "步骤") {
		t.Fatal("a session has no 任务 or 步骤")
	}
}

// TestAntigravityLeadPrompt: an Antigravity lead is told agy's tool names, to write
// git -C and to change the memory only with the memory_* tools; a Claude lead keeps Read/Glob/Bash.
// An Antigravity member writes the memory files with its own file tools; a read-only one (no
// memory_write) leaves them to the lead.
func TestAntigravityLeadPrompt(t *testing.T) {
	th := core.Thread{No: 3, Title: "登录", Branch: "thread/3-x"}
	agy := staff("lead", runtimes.Antigravity)
	g := guide(agy, &th)
	for _, want := range []string{"view_file", "grep_search", "run_command", "git -C", "memory_write", "gh with -R owner/repo", "no TodoWrite"} {
		if !strings.Contains(g, want) {
			t.Fatalf("antigravity lead guide lacks %q", want)
		}
	}
	if strings.Contains(g, "Read/Glob/Grep") || strings.Contains(g, "%!") {
		t.Fatalf("antigravity lead guide %q", g)
	}
	if c := guide(staff("lead", runtimes.Claude), &th); !strings.Contains(c, "Read/Glob/Grep") || c != guide(staff("lead", ""), &th) {
		t.Fatal("claude lead guide changed")
	}
	if m := memorySection(agy, "", ""); !strings.Contains(m, "change them only with memory_write") || strings.Contains(m, "change them with Edit") {
		t.Fatalf("antigravity lead memory %q", m)
	}
	if m := memorySection(core.Employee{Tier: "member", Runtime: runtimes.Antigravity}, "", ""); !strings.Contains(m, "your file-writing tools") || strings.Contains(m, "refused") {
		t.Fatalf("antigravity member memory %q", m)
	}
	ro := true
	reviewer := core.Employee{Tier: "member", Runtime: runtimes.Antigravity}
	reviewer.Spec.ReadOnly = &ro
	if m := memorySection(reviewer, "", ""); !strings.Contains(m, "put what is worth remembering in your report_result summary") || strings.Contains(m, "change them only with memory_write") {
		t.Fatalf("antigravity read-only member memory %q", m)
	}
}

// TestRuntimeCoordinatorAndCodexLeadPrompt: a Codex or Antigravity coordinator keeps its checklist with
// update_plan (no TodoWrite); a Codex coordinator changes the memory only with the memory_* tools,
// an Antigravity one with its file tools. A Codex lead reads with read-only commands in its
// read-only sandbox and changes the memory only with the memory_* tools.
func TestRuntimeCoordinatorAndCodexLeadPrompt(t *testing.T) {
	for rt, todo := range map[string]bool{runtimes.Claude: true, runtimes.Codex: false, runtimes.Antigravity: false} {
		g := guide(staff("coordinator", rt), nil)
		if strings.Contains(g, "no TodoWrite: where this guide mentions it, track progress with update_plan") == todo {
			t.Fatalf("%s coordinator guide: TodoWrite note %v", rt, !todo)
		}
	}
	if m := memorySection(staff("coordinator", runtimes.Codex), "", ""); !strings.Contains(m, "change them only with memory_write") || strings.Contains(m, "change them with Edit") {
		t.Fatalf("codex coordinator memory %q", m)
	}
	if m := memorySection(staff("coordinator", runtimes.Antigravity), "", ""); !strings.Contains(m, "your file-writing tools") {
		t.Fatalf("antigravity coordinator memory %q", m)
	}
	codex := staff("lead", runtimes.Codex)
	g := guide(codex, &core.Thread{No: 3, Title: "登录", Branch: "thread/3-x"})
	for _, want := range []string{"read-only sandbox", "git -C", "memory_write", "no TodoWrite"} {
		if !strings.Contains(g, want) {
			t.Fatalf("codex lead guide lacks %q", want)
		}
	}
	if strings.Contains(g, "Read/Glob/Grep") {
		t.Fatal("codex lead guide names Claude's tools")
	}
	if m := memorySection(codex, "", ""); !strings.Contains(m, "read-only commands") || !strings.Contains(m, "change them only with memory_write") {
		t.Fatalf("codex lead memory %q", m)
	}
}

// TestLeadParallelPrompt: the lead's guide works with sub-agents (docs/v2/subagents.md §6): spawn
// independent runs in one turn, contracts and hot-spot owners first, self-contained instructions,
// results arrive as messages (no polling), checks before merge_branch, rework with message_agent,
// own read-only reviewers (no platform review), the panel recipe, merge before open_pr and no
// finish while runs are active; the task mechanism is gone from it.
func TestLeadParallelPrompt(t *testing.T) {
	g := guide(staff("lead", ""), &core.Thread{No: 3, Title: "登录", Branch: "thread/3-x"})
	for _, want := range []string{
		"spawn them all in the same turn", "fix the contracts", "exactly one run", "self-contained", "[Agent a3 · completed]",
		"mid-turn", "in the current turn", "without ending the turn first", "the result wakes you",
		"Do not poll", "wait_agents", "message_agent", "Read the checks", "merge_branch", "The platform does not review",
		"read_only=true", "N candidates", "panel/<thread no>/<name>", "call open_pr", "cannot finish while a sub-agent is still running",
		"do them yourself",
	} {
		if !strings.Contains(g, want) {
			t.Fatalf("lead guide lacks %q", want)
		}
	}
	for _, gone := range []string{"assign_task", "enqueue_merge", "start_meeting", "depends_on", "review gate", "complete_task", "list_team"} {
		if strings.Contains(g, gone) {
			t.Fatalf("lead guide still has %q", gone)
		}
	}
}

// TestRunGuide: a run's guide is the one-off sub-agent's (its handle, branch or read-only
// checkout, local checks, report_result and ending the turn), with no task, anchor or team words.
func TestRunGuide(t *testing.T) {
	th := core.Thread{No: 7, Title: "登录", Branch: "thread/7-x"}
	run := core.AgentRun{ID: "ar_1", ThreadID: "th", Handle: "a4", DefName: "dev", Branch: "thread/7/agent/a4"}
	g := guide(run.Subject(), &th)
	for _, want := range []string{"sub-agent a4 of thread #7", "definition: dev", "thread/7/agent/a4", "local checks", "report_result(", "end your turn"} {
		if !strings.Contains(g, want) {
			t.Fatalf("run guide lacks %q:\n%s", want, g)
		}
	}
	for _, gone := range []string{"complete_task", "task anchor", "send_message", "list_team", "%!"} {
		if strings.Contains(g, gone) {
			t.Fatalf("run guide has %q", gone)
		}
	}
	run.ReadOnly, run.Branch = true, ""
	if g := guide(run.Subject(), &th); !strings.Contains(g, "You have no branch of your own") {
		t.Fatalf("read-only run guide:\n%s", g)
	}
	if m := memorySection(run.Subject(), "", ""); !strings.Contains(m, "your report_result summary") || strings.Contains(m, "complete_task") {
		t.Fatalf("run memory guide:\n%s", m)
	}
	if !strings.Contains(languageSection(run.Subject(), &th), "report_result summary") {
		t.Fatal("language rule lacks report_result")
	}
}

// staff is a coordinator or lead with its tier's default role (platform_only, read_only).
func staff(tier, runtime string) core.Employee {
	return core.Employee{Tier: tier, Runtime: runtime, Spec: withTierDefaults(store.Role{}, tier)}
}

// TestGuideFollowsProfile: the coordinator's and the lead's guides say what their session may do
// by its role (platform-only, read-only, writer), not by the tier.
func TestGuideFollowsProfile(t *testing.T) {
	th := core.Thread{No: 3, Title: "登录", Branch: "thread/3-x"}
	no, yes := false, true
	coord := guide(core.Employee{Tier: "coordinator", Spec: store.Role{PlatformOnly: &no}}, nil)
	if strings.Contains(coord, "You cannot run commands") || !strings.Contains(coord, "file and command tools") || !strings.Contains(coord, "- open_thread") {
		t.Fatalf("writing coordinator guide %q", coord[:200])
	}
	if g := guide(staff("coordinator", ""), nil); !strings.HasPrefix(g, "You are this project's coordinator. You cannot run commands") {
		t.Fatalf("default coordinator guide %q", g[:200])
	}
	lead := guide(core.Employee{Tier: "lead", Spec: store.Role{ReadOnly: &no}}, &th)
	if strings.Contains(lead, "You can only read code") || !strings.Contains(lead, "cannot push") {
		t.Fatalf("writing lead guide %q", lead[:300])
	}
	if g := guide(core.Employee{Tier: "lead", Spec: store.Role{PlatformOnly: &yes}}, &th); !strings.Contains(g, "you only use platform tools") {
		t.Fatalf("platform-only lead guide %q", g[:300])
	}
}

// TestServersText: the lead does server work itself when its session reaches servers, else spawns
// a role granted them; it never hands it to the coordinator or another thread.
func TestServersText(t *testing.T) {
	granted := []string{"ops（ovh、dmit）"}
	if s := serversText(granted, []string{"ovh"}); !strings.Contains(s, "ops（ovh、dmit）") || !strings.Contains(s, "ssh 访问 ovh") || !strings.Contains(s, "自己做") {
		t.Fatalf("lead with servers %q", s)
	}
	if s := serversText(granted, nil); !strings.Contains(s, "spawn_agent") || !strings.Contains(s, "不要推给统筹或别的任务") {
		t.Fatalf("lead without servers %q", s)
	}
	if s := serversText(nil, nil); !strings.Contains(s, "还没有岗位被授权服务器") {
		t.Fatalf("no grants %q", s)
	}
	no, yes := false, true
	byRole := map[string][]string{"lead": {"ovh"}}
	if m := mineOf(core.Employee{Tier: "lead", Role: "lead", Spec: store.Role{ReadOnly: &no}}, byRole); len(m) != 1 {
		t.Fatalf("writing lead servers %v", m)
	}
	if m := mineOf(core.Employee{Tier: "lead", Role: "lead", Spec: store.Role{ReadOnly: &yes}}, byRole); m != nil {
		t.Fatalf("read-only lead servers %v", m)
	}
}

// TestCoordinatorMilestonesPrompt: the coordinator splits a new project's goal into a draft and waits
// for the user, leaves an existing project alone, and sees the goal and the milestones there are;
// with neither there is no empty section.
func TestCoordinatorMilestonesPrompt(t *testing.T) {
	g := guide(staff("coordinator", ""), nil)
	for _, want := range []string{
		"update_milestones(milestones, confirmed?)", "usually 2 to 5", "done_when", "The split is a draft", "once they confirm it",
		"tells you to just start", "confirmed=true", "never confirm on your own", "not merely because its threads ended",
		"Keep the titles, order and criteria the user changed", "split it only when the user asks", "goal?, milestone?",
	} {
		if !strings.Contains(g, want) {
			t.Fatalf("coordinator guide lacks %q", want)
		}
	}
	if strings.Contains(guide(staff("lead", ""), &core.Thread{No: 3}), "update_milestones") {
		t.Fatal("a lead is told of update_milestones")
	}
	one := core.MilestoneList{State: store.MilestonesDraft, Items: []core.Milestone{{ID: "ms_1", Title: "登录", DoneWhen: "能登录", Status: "doing"}}}
	ready := one
	ready.State = store.MilestonesReady
	for _, c := range []struct {
		goal string
		list core.MilestoneList
		want string
	}{
		{"", core.MilestoneList{}, ""},
		{"做商城", core.MilestoneList{}, "## Project goal (written by the user)\n做商城"},
		{"", ready, "## Milestones (as of now)\n1. ms_1 [doing] 登录 — 能登录"},
		{"做商城", one, "## Project goal (written by the user)\n做商城\n\n## Milestones (as of now; a draft the user has not confirmed)\n1. ms_1 [doing] 登录 — 能登录"},
	} {
		if got := goalSection(c.goal, c.list); got != c.want {
			t.Errorf("goal %q: %q, want %q", c.goal, got, c.want)
		}
	}
}

// TestThreadGoalSection: a thread's lead sees the goal written for the thread; none, no section.
// Sub-agents and sessions have none.
func TestThreadGoalSection(t *testing.T) {
	lead, th := core.Employee{Tier: "lead"}, &core.Thread{Title: "登录", Goal: "能登录"}
	if got := threadGoalSection(lead, th); !strings.HasPrefix(got, "## Thread goal") || !strings.HasSuffix(got, "\n能登录") {
		t.Fatalf("lead: %q", got)
	}
	solo := lead
	solo.Spec.Solo = true
	for name, got := range map[string]string{
		"no goal":     threadGoalSection(lead, &core.Thread{Title: "登录"}),
		"coordinator": threadGoalSection(core.Employee{Tier: "coordinator"}, nil),
		"sub-agent":   threadGoalSection(core.Employee{Tier: "member", Run: &core.AgentRun{}}, th),
		"session":     threadGoalSection(solo, th),
	} {
		if got != "" {
			t.Errorf("%s: %q", name, got)
		}
	}
}

// TestLeadGuideDelivery: the wrap-up goes by the recorded workflows only: who merges in each case, and a
// report thread ends without a PR.
func TestLeadGuideDelivery(t *testing.T) {
	g := guide(core.Employee{Tier: "lead"}, &core.Thread{})
	for _, want := range []string{"the last step of its recorded workflows, or pr when none is recorded", "you merge the PR yourself with merge_pr",
		"leave_pr_open=true", "any other PR (or several), spawn a run", "Delivered as a report, it needs no PR",
		"what you do about GitHub CI (nothing when none is recorded"} {
		if !strings.Contains(g, want) {
			t.Errorf("lead guide lacks %q", want)
		}
	}
	for _, gone := range []string{"merge_policy", "the user's choice for it", "else the project's setting", "the platform to merge it after the checks", "checks when none is recorded"} {
		if strings.Contains(g, gone) {
			t.Errorf("lead guide still says %q", gone)
		}
	}
}
