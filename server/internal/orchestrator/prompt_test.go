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
	g := guide(core.Employee{Tier: "lead"}, &th)
	for _, want := range []string{"tell_user", "receipt", "3–8 lines", "how you understand", "how you plan to split", "the user to decide", "do not end the turn"} {
		if !strings.Contains(g, want) {
			t.Fatalf("lead guide lacks %q", want)
		}
	}
	if strings.Contains(guide(core.Employee{Tier: "member"}, &th), "tell_user") || strings.Contains(guide(core.Employee{Tier: "coordinator"}, nil), "tell_user") {
		t.Fatal("tell_user offered outside the lead")
	}
	b := briefText(th, store.Project{}, nil)
	if !strings.Contains(b, "tell_user") || strings.Contains(b, "用户原话") {
		t.Fatalf("brief %q", b)
	}
	b = briefText(th, store.Project{}, &core.Message{Content: "按截图修"})
	if !strings.Contains(b, "触发这个讨论串的用户原话") || !strings.Contains(b, "按截图修") {
		t.Fatalf("brief with source %q", b)
	}
}

// TestMemberNotesPrompt: members are asked to keep working notes of long tasks in .agent-notes/
// and to report progress (shared-members.md §5.2); the lead is not.
func TestMemberNotesPrompt(t *testing.T) {
	th := core.Thread{No: 3, Title: "登录", Branch: "thread/3-x"}
	g := guide(core.Employee{Tier: "member", Name: "dev-1", Role: "dev"}, &th)
	for _, want := range []string{".agent-notes/<task id>.md", "report_progress", "task anchor"} {
		if !strings.Contains(g, want) {
			t.Fatalf("member guide lacks %q", want)
		}
	}
	if strings.Contains(guide(core.Employee{Tier: "lead"}, &th), ".agent-notes") {
		t.Fatal("lead guide asks for notes")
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
		{"coordinator", core.Employee{Tier: "coordinator", Spec: spec}, nil},
		{"lead", core.Employee{Tier: "lead", Spec: spec}, &th},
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
		for _, want := range []string{"end of each turn", "tell_user", "complete_task", "send_message", "ask_lead", "does not mean you should reply in English"} {
			if !strings.Contains(without, want) {
				t.Fatalf("%s: language rule lacks %q", c.name, want)
			}
		}
		if lead := strings.Contains(without, "not a console log"); lead != (c.e.Tier != "member") {
			t.Fatalf("%s: end-of-turn emphasis %v", c.name, lead)
		}
	}
}

// TestAntigravityLeadPrompt: an Antigravity lead is told agy's tool names, to write
// git -C and to change the memory only with the memory_* tools; a Claude lead keeps Read/Glob/Bash.
// An Antigravity member writes the memory files with its own file tools; a read-only one (no
// memory_write) leaves them to the lead.
func TestAntigravityLeadPrompt(t *testing.T) {
	th := core.Thread{No: 3, Title: "登录", Branch: "thread/3-x"}
	agy := core.Employee{Tier: "lead", Runtime: runtimes.Antigravity}
	g := guide(agy, &th)
	for _, want := range []string{"view_file", "grep_search", "run_command", "git -C", "memory_write", "gh with -R owner/repo", "no TodoWrite"} {
		if !strings.Contains(g, want) {
			t.Fatalf("antigravity lead guide lacks %q", want)
		}
	}
	if strings.Contains(g, "Read/Glob/Grep") || strings.Contains(g, "%!") {
		t.Fatalf("antigravity lead guide %q", g)
	}
	if c := guide(core.Employee{Tier: "lead", Runtime: runtimes.Claude}, &th); !strings.Contains(c, "Read/Glob/Grep") || c != guide(core.Employee{Tier: "lead"}, &th) {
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
	if m := memorySection(reviewer, "", ""); !strings.Contains(m, "put what is worth remembering in the complete_task summary") || strings.Contains(m, "change them only with memory_write") {
		t.Fatalf("antigravity read-only member memory %q", m)
	}
}

// TestLeadParallelPrompt: the lead's guide asks for parallel splitting (one turn, depends_on only
// for real needs and unlocked on hand-in unless wait_for done, contracts and hot-spot owners first), keeps decision and wrap-up steps with the
// lead, rules out separate code review tasks and explains why naming a member makes a task wait.
func TestLeadParallelPrompt(t *testing.T) {
	g := guide(core.Employee{Tier: "lead"}, &core.Thread{No: 3, Title: "登录", Branch: "thread/3-x"})
	for _, want := range []string{
		"assign them all in the same turn", "Write depends_on only when a task really needs the upstream's code or conclusion",
		"goes into its instruction", "fix the contracts", "exactly one task", "check what else can start right now",
		"split further", "do them yourself instead of assigning tasks", "Do not create separate code review tasks when the project has a review gate",
		"a named task waits for that one member",
		"as soon as the upstream is handed in", `wait_for="done" only when the task needs the merged result`,
	} {
		if !strings.Contains(g, want) {
			t.Fatalf("lead guide lacks %q", want)
		}
	}
}
