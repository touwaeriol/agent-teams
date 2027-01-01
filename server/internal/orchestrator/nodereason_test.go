package orchestrator

import (
	"encoding/json"
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/touwaeriol/agent-teams/server/internal/core"
	"github.com/touwaeriol/agent-teams/server/internal/platform"
	"github.com/touwaeriol/agent-teams/server/internal/runtimes"
	"github.com/touwaeriol/agent-teams/server/internal/store"
)

func runOn(avoid string, readOnly bool) core.Employee {
	e := emp("member", "dev", agentSpec())
	e.Run = &core.AgentRun{AvoidNode: avoid, ReadOnly: readOnly}
	return e
}

func nodeWith(id string, features ...string) store.Node {
	hello, _ := json.Marshal(map[string]any{"features": features})
	return store.Node{ID: id, Name: id, LastHello: hello}
}

// TestRunBlock: a node's main reason for every way it can be ruled out.
func TestRunBlock(t *testing.T) {
	now := time.Date(2027, 1, 1, 8, 0, 0, 0, time.UTC)
	past, reset := now.Add(-time.Hour), now.Add(48*time.Hour)
	agy := store.RoleAgent{ID: "agy", Runtime: runtimes.Antigravity, Enabled: true}
	claude := store.RoleAgent{ID: "claude", Runtime: runtimes.Claude, Enabled: true}
	bound := claude
	bound.NodeIDs = []string{"other"}
	at := func(a store.RoleAgent, s nodeState) nodeState {
		s.id, s.agent, s.rt, s.online = "n1", a.ID, a.Runtime, true
		return s
	}
	report := func(r store.NodeRuntime) []nodeState {
		return []nodeState{at(claude, nodeState{gated: true, rs: &r, free: 1})}
	}
	quota := func(a store.RoleAgent, key string, pct float64, resets *time.Time) nodeState {
		return at(a, nodeState{usable: true, free: 1, used: pct, window: &platform.UsageWindow{Key: key, UsedPercent: pct, ResetsAt: resets}})
	}
	one := []store.RoleAgent{claude}
	cases := []struct {
		name    string
		e       core.Employee
		old     bool
		offline bool
		agents  []store.RoleAgent
		states  []nodeState
		want    string
	}{
		{name: "not isolated", agents: []store.RoleAgent{agy}, want: "未标记隔离（Antigravity 只派到隔离的节点）"},
		{name: "not one of the agent's nodes", agents: []store.RoleAgent{bound}, want: "不在岗位的 Claude Code 方案绑定的节点里"},
		{name: "offline", agents: one, states: []nodeState{{id: "n1", agent: "claude", rt: "claude"}}, want: "离线"},
		{name: "not installed", agents: one, states: report(store.NodeRuntime{}), want: "未安装 Claude Code"},
		{name: "not logged in", agents: one, states: report(store.NodeRuntime{Installed: true, Auth: "none"}), want: "未登录 Claude Code"},
		{name: "login unknown: no error text", agents: one, states: report(store.NodeRuntime{Installed: true, Auth: "unknown", Error: "secret@example.com"}), want: "Claude Code 登录状态未知"},
		{name: "expired", agents: one, states: report(store.NodeRuntime{Installed: true, Auth: "subscription", Expired: true}), want: "Claude Code 登录已过期"},
		{name: "past its expiry", agents: one, states: report(store.NodeRuntime{Installed: true, Auth: "subscription", AuthExpiresAt: &past}), want: "Claude Code 登录已过期"},
		{name: "outdated", agents: one, states: report(store.NodeRuntime{Installed: true, Auth: "unknown", Error: "outdated: 1.0"}), want: "Claude Code 版本过低，需要升级"},
		{name: "first report not in yet", agents: one, states: []nodeState{at(claude, nodeState{gated: true, unseen: true})}, want: "正在检测 Claude Code 的安装和登录状态"},
		{name: "not ready on a daemon without runtime_status", agents: one, states: []nodeState{at(claude, nodeState{})}, want: "未安装或未登录 Claude Code"},
		{name: "old daemon", old: true, agents: one, want: "守护进程版本过旧，不支持子代理"},
		{name: "old daemon, read-only run: no bar", e: runOn("", true), old: true, agents: one, states: report(store.NodeRuntime{}), want: "未安装 Claude Code"},
		{name: "never connected: offline, not old", old: true, offline: true, agents: one, want: "离线"},
		{name: "the node to leave", e: runOn("n1", false), agents: one, want: "额度用完，本次避开"},
		{name: "no free slot", agents: one, states: []nodeState{at(claude, nodeState{usable: true, active: 8})}, want: "没有空槽（8/8）"},
		{name: "weekly quota", agents: one, states: []nodeState{quota(claude, "weekly", 96.4, nil)}, want: "每周额度已用 96.4%"},
		{name: "5-hour quota with its reset, cut not rounded", agents: one, states: []nodeState{quota(claude, "five_hour", 99.97, &reset)}, want: "5 小时额度已用 99.9%（01-03 08:00 UTC 重置）"},
		{name: "two runtimes: the nearest to running, named", agents: []store.RoleAgent{agy, claude}, states: []nodeState{quota(claude, "weekly", 95, nil)}, want: "Claude Code 每周额度已用 95%"},
		{name: "two runtimes, both offline: said once", agents: []store.RoleAgent{agy, claude},
			states: []nodeState{{id: "n1", agent: "agy", rt: "antigravity"}, {id: "n1", agent: "claude", rt: "claude"}}, want: "离线"},
		{name: "usable but ranked after a full one", agents: one, states: []nodeState{at(claude, nodeState{usable: true, free: 1, used: 90})}, want: "可用，但排在了已满的节点后面"},
	}
	for _, c := range cases {
		n := nodeWith("n1", FeatureAgentRuns)
		if c.old {
			n = nodeWith("n1")
		}
		if c.e.Run == nil {
			c.e = runOn("", false)
		}
		if got := runBlock(c.e, n, !c.offline, c.agents, c.states, now).text; got != c.want {
			t.Errorf("%s: got %q, want %q", c.name, got, c.want)
		}
	}
}

// TestJoinNodeBlocks: the nodes nearest to running come first, and the ones over the cap are counted.
func TestJoinNodeBlocks(t *testing.T) {
	list := []nodeBlock{{blockUnisolated, "a"}, {blockQuota, "b"}, {blockUnisolated, "c"}}
	if got, want := joinNodeBlocks(list), "没有可用的节点：b；a；c"; got != want {
		t.Errorf("got %q, want %q", got, want)
	}
	var many []nodeBlock
	for i := range maxNodeReasons + 3 {
		many = append(many, nodeBlock{blockOffline, fmt.Sprint(i)})
	}
	if got, want := joinNodeBlocks(many), "没有可用的节点：0；1；2；3；4；5；另有 3 个节点也不可用"; got != want {
		t.Errorf("got %q, want %q", got, want)
	}
	if got := (&Orchestrator{}).noNodeReason(runOn("", false), nil, nil, nil); got != ErrNoNode.Error() {
		t.Errorf("no nodes at all: %q", got)
	}
}

// TestRunCapable: the nodes a run may open on.
func TestRunCapable(t *testing.T) {
	nodes := []store.Node{nodeWith("old"), nodeWith("new", FeatureAgentRuns), nodeWith("left", FeatureAgentRuns)}
	cases := []struct {
		name string
		e    core.Employee
		want []string
	}{
		{"an employee: every node", emp("member", "dev", agentSpec()), []string{"old", "new", "left"}},
		{"a run that writes", runOn("left", false), []string{"new"}},
		{"a read-only run", runOn("left", true), []string{"old", "new"}},
	}
	for _, c := range cases {
		if got := nodeIDs(runCapable(c.e, nodes)); !slices.Equal(got, c.want) {
			t.Errorf("%s: %v, want %v", c.name, got, c.want)
		}
	}
}

// TestQuotaText: the window is named as on the nodes page, with its model group.
func TestQuotaText(t *testing.T) {
	mins := func(m int) *int { return &m }
	cases := []struct {
		w    platform.UsageWindow
		want string
	}{
		{platform.UsageWindow{Key: "five_hour"}, "5 小时额度已用 96.4%"},
		{platform.UsageWindow{Key: "weekly"}, "每周额度已用 96.4%"},
		{platform.UsageWindow{Key: "weekly_opus"}, "每周 Opus 额度已用 96.4%"},
		{platform.UsageWindow{Key: "weekly_sonnet"}, "每周 Sonnet 额度已用 96.4%"},
		{platform.UsageWindow{Key: "weekly_model", Label: "Gemini", WindowMinutes: mins(10080)}, "每周 Gemini 额度已用 96.4%"},
		{platform.UsageWindow{Key: "weekly_model", Label: " "}, "每周（模型）额度已用 96.4%"},
		{platform.UsageWindow{Key: "five_hour_model", Label: "Claude/GPT"}, "5 小时 Claude/GPT 额度已用 96.4%"},
		{platform.UsageWindow{Key: "five_hour_model"}, "5 小时额度已用 96.4%"},
		{platform.UsageWindow{Key: "primary", WindowMinutes: mins(300)}, "5 小时额度已用 96.4%"},
		{platform.UsageWindow{Key: "secondary", WindowMinutes: mins(10080)}, "每周额度已用 96.4%"},
		{platform.UsageWindow{Key: "secondary", WindowMinutes: mins(2880)}, "2 天额度已用 96.4%"},
		{platform.UsageWindow{Key: "primary", WindowMinutes: mins(90)}, "90 分钟额度已用 96.4%"},
		{platform.UsageWindow{Key: "primary"}, "短窗口额度已用 96.4%"},
		{platform.UsageWindow{Key: "secondary"}, "长窗口额度已用 96.4%"},
		{platform.UsageWindow{Key: "primary", Label: "Fast"}, "Fast 额度已用 96.4%"},
	}
	for _, c := range cases {
		c.w.UsedPercent = 96.4
		if got := quotaText(c.w); got != c.want {
			t.Errorf("%s %q: got %q, want %q", c.w.Key, c.w.Label, got, c.want)
		}
	}
}
