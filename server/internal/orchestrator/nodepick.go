package orchestrator

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/touwaeriol/agent-teams/server/internal/core"
	"github.com/touwaeriol/agent-teams/server/internal/platform"
	"github.com/touwaeriol/agent-teams/server/internal/runtimes"
	"github.com/touwaeriol/agent-teams/server/internal/store"
)

// QuotaHardFull is the used percent (of any window that applies) at which a node's quota counts as
// used up whatever the user's thresholds: a session that must stay (stay) leaves such a node even
// when every other node is tight too, and a session being moved (moveTarget) skips it. The user's
// lower thresholds (quotaTight) keep new sessions off a node, and a session that would stay leaves
// a node over them while another usable node is under them (openElsewhere).
const QuotaHardFull = 95.0

// shortWindowMinutes: a usage window up to this long counts as a 5-hour window for the thresholds
// (store.QuotaLimits.FiveHourPct), a longer one as a weekly window (WeeklyPct).
const shortWindowMinutes = 24 * 60

// unknownUsage ranks a node whose runtime reported no quota numbers (no report yet, an older
// daemon, an API key): between a fresh account and a busy one.
const unknownUsage = 50.0

// SessionWeight is how many percent of used quota one live session on a node counts as in the
// load score (loadScore = used + SessionWeight × active): new sessions spread over the usable
// nodes, the ones with less quota used getting more of them, instead of all going to the least
// used node until its quota report (refreshed every minute) catches up.
const SessionWeight = 10.0

// pickNode chooses the node and the role agent (runtime, model, candidate nodes) for an employee's
// new session. An employee is not tied to a node, and a role with several agents not to one of
// them: each new session goes to the (agent, node) pair with the lowest load score (pickRank: used
// quota plus SessionWeight per live session on the node, so sessions spread over the nodes and the
// less used ones get more) over every enabled agent of the role and its candidate nodes (the
// order of the agents only breaks ties; a hardFull pair comes last), and the employee
// stays on its current node and agent only while it must
// (stay: it resumes a conversation or has a worktree in its thread) and that node is online,
// still a candidate, not hardFull (a free slot, every window under QuotaHardFull) and either not
// tight (under the user's thresholds) or tight with no other usable pair under them and
// not hardFull (openElsewhere). With no usable pair online it is the current node and
// runtime (the session waits for it), else the first candidate; when that node is online and
// reports its runtime CLIs (runtime_status) but the runtime is not ready there, the pick is held
// instead (hold = why no node can take the session, see holdReason). A run never waits on a node:
// without a usable pair its pick is always held, with each node's reason (noNodeReason).
// A task binding (core.Employee.Bound, #93) narrows the agents to the ones it allows: the pick
// stays among them, the user's thresholds still only rank their nodes, and the current agent is
// no fallback when the binding excludes it.
// purpose names the caller in the "pick node" log: pickOpen (a new session) or pickSync (the
// pre-task sync of a review).
func (o *Orchestrator) pickNode(ctx context.Context, tx *core.Tx, e core.Employee, p store.Project, stay bool, purpose string) (nodePick, error) {
	all, err := o.store.On(tx).ListNodes(ctx, p.UserID)
	if err != nil {
		return nodePick{}, err
	}
	nodes := runCapable(e, all)
	current := nodeState{rt: e.Runtime}
	if a, ok := e.Agent(); ok {
		current.agent = a.ID
	}
	if e.NodeID != nil && slices.ContainsFunc(nodes, func(n store.Node) bool { return n.ID == *e.NodeID }) {
		current.id = *e.NodeID
	}
	reports, err := o.store.On(tx).NodeRuntimes(ctx, nodeIDs(nodes))
	if err != nil {
		return nodePick{}, err
	}
	limits, err := o.quotaLimits(ctx, tx, p.UserID)
	if err != nil {
		return nodePick{}, err
	}
	agents, current, hold := boundAgents(e, current)
	if hold != "" {
		return nodePick{hold: hold}, nil
	}
	var states []nodeState
	for _, a := range agents {
		as := onAgent(e, a)
		states = append(states, o.nodeStates(ctx, tx, core.NodeCandidates(as, nodes), a.ID, a.Runtime, pickModel(as, p), reports, limits)...)
	}
	if current.id == "" && len(states) == 0 {
		if e.PinAgent != nil { // the switch waits for its agent rather than failing
			return nodePick{hold: holdReason(agentRuntimes(agents), states)}, nil
		}
		if e.IsRun() {
			return nodePick{hold: o.noNodeReason(e, agents, all, states)}, nil
		}
		return nodePick{}, ErrNoNode
	}
	got := chooseNode(current, states, stay)
	i := slices.IndexFunc(nodes, func(n store.Node) bool { return n.ID == got.id })
	pick := nodePick{node: nodes[i], rt: got.rt, agent: got.agent, usable: got.usable && !got.hardFull()}
	switch {
	case e.IsRun() && !pick.usable:
		pick.hold = o.noNodeReason(e, agents, all, states)
	case held(got, states):
		pick.hold = holdReason(agentRuntimes(agents), states)
	}
	o.logPick(e, p, stay, purpose, nodes, states, pick)
	return pick, nil
}

// quotaLimits are the user's scheduling thresholds (defaults when the user row is gone).
func (o *Orchestrator) quotaLimits(ctx context.Context, tx core.DB, userID string) (store.QuotaLimits, error) {
	l, err := o.store.On(tx).UserQuotaLimits(ctx, userID)
	if errors.Is(err, store.ErrNotFound) {
		return store.DefaultQuotaLimits(), nil
	}
	return l, err
}

// pickNode purposes (the "purpose" field of the "pick node" log).
const (
	pickOpen = "open"
	pickSync = "sync"
)

// pickCandidate is one candidate pair in the "pick node" log line.
type pickCandidate struct {
	Node   string  `json:"node"`
	NodeID string  `json:"node_id"`
	RT     string  `json:"rt"`
	Agent  string  `json:"agent"`
	Usable bool    `json:"usable"`
	Online bool    `json:"online"`
	Used   float64 `json:"used"`
	Active int     `json:"active"`
	Free   int     `json:"free"`
	Score  float64 `json:"score"`
	Tight  string  `json:"tight,omitempty"`
}

// logPick records why pickNode chose the node: every candidate pair with its load score (no
// account details: no email, no token).
func (o *Orchestrator) logPick(e core.Employee, p store.Project, stay bool, purpose string, nodes []store.Node, states []nodeState, pick nodePick) {
	if o.log == nil {
		return
	}
	names := make(map[string]string, len(nodes))
	for _, n := range nodes {
		names[n.ID] = n.Name
	}
	cands := make([]pickCandidate, len(states))
	for i, s := range states {
		cands[i] = pickCandidate{Node: names[s.id], NodeID: s.id, RT: s.rt, Agent: s.agent, Usable: s.usable, Online: s.online,
			Used: s.used, Active: s.active, Free: s.free, Score: s.score(), Tight: s.tight}
	}
	thread := ""
	if e.CurrentThreadID != nil {
		thread = *e.CurrentThreadID
	} else if e.ThreadID != nil {
		thread = *e.ThreadID
	}
	o.log.Info("pick node", "employee", e.Name, "employee_id", e.ID, "project_id", p.ID, "thread_id", thread,
		"purpose", purpose, "stay", stay, "candidates", cands, "picked", pick.node.Name, "picked_id", pick.node.ID, "picked_rt", pick.rt, "picked_agent", pick.agent,
		"hold", pick.hold != "", "hold_reason", pick.hold)
}

// nodePick is pickNode's answer: the node, the role agent and its runtime, or why the session must
// wait (hold).
type nodePick struct {
	node   store.Node
	rt     string
	agent  string
	hold   string
	usable bool // the pair can take a session now (a run opens only on such a pair)
}

func nodeIDs(nodes []store.Node) []string {
	out := make([]string, len(nodes))
	for i, n := range nodes {
		out[i] = n.ID
	}
	return out
}

// held: the chosen pair cannot run the session and the console knows it (the node is online and
// reports its runtime CLIs) rather than waiting for an offline node or trusting an old daemon.
func held(got nodeState, states []nodeState) bool {
	if got.usable {
		return false
	}
	i := slices.IndexFunc(states, func(c nodeState) bool { return c.same(got) })
	return i >= 0 && states[i].online && states[i].gated
}

// pickModel is the model nodeStates weighs the employee's pairs by (quotas, MarkModelDown): the
// configured model on its current agent (onAgent), "" when the runtime picks its own default.
func pickModel(e core.Employee, p store.Project) string {
	if a, ok := e.Agent(); ok {
		e = onAgent(e, a)
	}
	return core.Model(e, p)
}

// onAgent is the employee as it would run on agent a: its runtime and agent id, and no /model
// pick when a runs another runtime (the picked id is one of the employee's current runtime). A
// switch's model (pin, #143) belongs to the pinned agent's runtime and stays.
func onAgent(e core.Employee, a store.RoleAgent) core.Employee {
	if a.Runtime != e.Runtime && e.PinAgent == nil {
		e.Model = ""
	}
	e.Runtime, e.AgentID = a.Runtime, a.ID
	return e
}

// agentRuntimes are the agents' runtimes, each once, in order.
func agentRuntimes(agents []store.RoleAgent) []string {
	var out []string
	for _, a := range agents {
		if !slices.Contains(out, a.Runtime) {
			out = append(out, a.Runtime)
		}
	}
	return out
}

// nodeState is what chooseNode knows about a candidate (agent, node) pair.
type nodeState struct {
	id     string
	agent  string // the role agent (store.RoleAgent.ID; "" in tests of a single agent)
	rt     string // the agent's runtime ("" in tests of a single runtime)
	usable bool   // online and the runtime is logged in there
	online bool   // the node has a live link
	gated  bool   // online with runtime_status: usable only when the runtime is ready (rs)
	unseen bool   // gated, but the node's first node.runtimes has not arrived yet (no rows)
	rs     *store.NodeRuntime
	free   int                   // freeSlots
	active int                   // live sessions on the node (core.ActiveSessionCount)
	used   float64               // quotaUsed of the runtime
	window *platform.UsageWindow // the window used comes from (fullestWindow)
	tight  string                // quotaTight: which window is over the user's threshold ("" = none)
}

// score is the pair's load score, lower first: used quota plus SessionWeight per live session.
func (s nodeState) score() float64 { return s.used + SessionWeight*float64(s.active) }

func (s nodeState) same(o nodeState) bool { return s.id == o.id && s.agent == o.agent && s.rt == o.rt }

// full: no free slot, or the quota is tight (a window over the user's threshold). A full pair is
// only picked when every usable pair is full or hardFull.
func (s nodeState) full() bool { return s.free <= 0 || s.tight != "" }

// hardFull: no free slot, or a window at QuotaHardFull. A session that must stay leaves its node
// then even when every other node is over the user's thresholds too.
func (s nodeState) hardFull() bool { return s.free <= 0 || s.used >= QuotaHardFull }

func (o *Orchestrator) nodeStates(ctx context.Context, tx core.DB, cands []store.Node, agent, runtime, model string,
	reports map[string][]store.NodeRuntime, limits store.QuotaLimits) []nodeState {
	now := time.Now()
	out := make([]nodeState, 0, len(cands))
	for _, n := range cands {
		st := nodeState{id: n.ID, agent: agent, rt: runtime}
		active, err := core.ActiveSessionCount(ctx, tx, n.ID)
		if o.gw.Online(n.ID) && err == nil {
			ru := runtimeUsage(o.gw.Usage(n.ID), runtime)
			st.online = true
			// Old daemons (no runtime_status): login from usage, plus the hello's runtimes entry for
			// runtimes whose quota the daemon does not report (Antigravity before node.usage had it).
			st.usable = loggedIn(ru) && o.gw.RuntimeReady(n.ID, runtime)
			if o.gw.SupportsRuntimeStatus(n.ID) {
				// A daemon with runtime_status decides by its report only; until the first one of
				// this connection arrives (right after welcome) the runtime counts as not ready,
				// whatever an earlier connection left in at_node_runtimes.
				st.gated, st.unseen = true, !o.gw.RuntimesReported(n.ID) || len(reports[n.ID]) == 0
				if !st.unseen {
					st.rs = runtimeReport(reports[n.ID], runtime)
				}
				st.usable = st.rs != nil && st.rs.Ready(now)
			}
			st.free = freeSlots(o.gw.Capacity(n), active)
			st.active = active
			st.used, st.window = quotaUsed(ru, model, now), fullestWindow(ru, model, now)
			st.tight = quotaTight(ru, model, now, limits)
			if o.modelDown(ctx, n.ID, model) {
				st.tight = tightModelDown
			}
		}
		out = append(out, st)
	}
	return out
}

// runtimeReport is the node's stored state of the runtime (nil when the daemon does not know it).
func runtimeReport(rows []store.NodeRuntime, runtime string) *store.NodeRuntime {
	id := runtimes.Of(runtime).ID
	for i := range rows {
		if rows[i].Runtime == id {
			return &rows[i]
		}
	}
	return nil
}

// holdReason tells the user why no candidate node can take the session, one clause per runtime
// of the role (Claude Code, Codex…), e.g. "没有已登录 Codex 的在线节点".
func holdReason(rts []string, states []nodeState) string {
	parts := make([]string, 0, len(rts))
	for _, rt := range rts {
		parts = append(parts, runtimeHoldReason(rt, states))
	}
	return strings.Join(parts, "；") + "（在节点上安装并登录后会自动开始）"
}

func runtimeHoldReason(rt string, states []nodeState) string {
	title := runtimes.Of(rt).Title
	switch runtimeBlock(rt, states) {
	case blockOffline:
		return "没有能运行 " + title + " 的在线节点"
	case blockUnseen:
		return "正在检测节点上 " + title + " 的安装和登录状态"
	case blockNotInstalled:
		return title + " 没有安装在任何在线的候选节点上"
	case blockExpired:
		return title + " 在在线节点上的登录已过期"
	case blockOutdated:
		return title + " 在在线节点上的版本过低，需要升级"
	}
	return "没有已登录 " + title + " 的在线节点"
}

// runtimeBlock is why none of the states' nodes can run rt, given that none is usable.
func runtimeBlock(rt string, states []nodeState) block {
	var online, installed, expired, outdated, unseen bool
	for _, s := range states {
		if s.rt != rt || !s.online {
			continue
		}
		online = true
		installed = installed || !s.gated || (s.rs != nil && s.rs.Installed)
		expired = expired || (s.rs != nil && s.rs.Installed && s.rs.Expired)
		outdated = outdated || (s.rs != nil && s.rs.Outdated())
		unseen = unseen || s.unseen
	}
	switch {
	case !online:
		return blockOffline
	case unseen:
		return blockUnseen
	case !installed:
		return blockNotInstalled
	case expired:
		return blockExpired
	case outdated:
		return blockOutdated
	}
	return blockLoggedOut
}

// boundAgents are the agents e's session may run on (core.Employee.Agents: narrowed by its task's
// binding, or to the agent a switch pinned) and its current pair as a fallback: none when the
// binding or the pin excludes the current agent (a switch waits for its agent, it never falls
// back to the old one). hold: the binding matches no enabled agent of the role any more.
func boundAgents(e core.Employee, current nodeState) ([]store.RoleAgent, nodeState, string) {
	agents := e.Agents()
	switch {
	case e.PinAgent != nil && !slices.ContainsFunc(agents, func(a store.RoleAgent) bool { return a.ID == current.agent && a.Runtime == current.rt }):
		return agents, nodeState{}, ""
	case !e.Bound.Set():
		return agents, current, ""
	case len(agents) == 0:
		return nil, nodeState{}, boundHoldReason(e.Bound)
	case !slices.ContainsFunc(agents, func(a store.RoleAgent) bool { return a.ID == current.agent }):
		return agents, nodeState{}, ""
	}
	return agents, current, ""
}

// boundHoldReason: the agent or model the employee's task binds matches no enabled agent of its
// role any more (it was edited after the task was assigned).
func boundHoldReason(b core.TaskBinding) string {
	what := b.Agent
	if what == "" {
		what = "模型 " + b.Model
	}
	return "任务绑定的 " + what + " 不是这个岗位启用的方案（组长可以 cancel_agent 后用别的 agent 重新 spawn_agent）"
}

// chooseNode is pickNode's rule over the candidate pairs' states; current is the employee's node
// (id "" when it has none or it was deleted) and runtime, which may not be a candidate any more.
func chooseNode(current nodeState, cands []nodeState, stay bool) nodeState {
	cur := slices.IndexFunc(cands, func(c nodeState) bool { return c.same(current) })
	if stay && stays(current, cands) {
		return cands[cur]
	}
	best := -1
	for i, c := range cands {
		if c.usable && (best < 0 || pickRank(c, i == cur, cands[best], best == cur) < 0) {
			best = i
		}
	}
	switch {
	case best >= 0:
		return cands[best]
	case current.id != "":
		return current
	default:
		return cands[0]
	}
}

// stays: the employee's current pair is a candidate it may stay on (usable, not hardFull, and not
// tight unless no other usable pair is under the user's thresholds and not hardFull).
func stays(current nodeState, cands []nodeState) bool {
	cur := slices.IndexFunc(cands, func(c nodeState) bool { return c.same(current) })
	return cur >= 0 && cands[cur].usable && !cands[cur].hardFull() && (!cands[cur].full() || !openElsewhere(cands, cur))
}

// openElsewhere: a usable pair other than cands[cur] has a free slot and quota that is neither
// tight nor at QuotaHardFull (with a threshold of 100 such a pair is not tight), so a session that
// would stay on a tight node (over the user's thresholds) goes there instead.
func openElsewhere(cands []nodeState, cur int) bool {
	for i, c := range cands {
		if i != cur && c.usable && !c.full() && !c.hardFull() {
			return true
		}
	}
	return false
}

// pickRank orders two usable pairs, negative when a goes first: a hardFull one last, then one with a
// free slot and quota that is not tight (quotaTight: under the user's 5-hour and weekly
// thresholds) before a full one, then the lowest load score (score: the used quota — 5 h, weekly, the model's
// weekly window; Codex: every window — plus SessionWeight per live session on the node, so a
// lightly used node gets more new sessions without taking all of them), then the employee's
// current node and runtime (it keeps its clones), then the most free slots. Equal pairs keep
// the candidates' order (chooseNode takes the first), so the pick is deterministic.
func pickRank(a nodeState, aCur bool, b nodeState, bCur bool) int {
	switch {
	case a.hardFull() != b.hardFull():
		return boolRank(!a.hardFull())
	case a.full() != b.full():
		return boolRank(!a.full())
	case a.score() != b.score():
		return boolRank(a.score() < b.score())
	case aCur != bCur:
		return boolRank(aCur)
	case a.free != b.free:
		return boolRank(a.free > b.free)
	}
	return 0
}

func boolRank(first bool) int {
	if first {
		return -1
	}
	return 1
}

// freeSlots ranks a node: an unlimited node (capacity 0) counts as far roomier than any capped one.
func freeSlots(capacity, active int) int {
	if capacity <= 0 {
		capacity = 1 << 20
	}
	return capacity - active
}

func runtimeUsage(u *platform.NodeUsage, runtime string) *platform.RuntimeUsage {
	if u == nil {
		return nil
	}
	return usageOf[runtimes.Of(runtime).ID](u)
}

// usageOf is where node.usage reports each runtime (TestRuntimeOptionsCoverRegistry).
var usageOf = map[string]func(*platform.NodeUsage) *platform.RuntimeUsage{
	runtimes.Claude:      func(u *platform.NodeUsage) *platform.RuntimeUsage { return u.Claude },
	runtimes.Codex:       func(u *platform.NodeUsage) *platform.RuntimeUsage { return u.Codex },
	runtimes.Antigravity: func(u *platform.NodeUsage) *platform.RuntimeUsage { return u.Antigravity },
}

// loggedIn: a node whose daemon reported the runtime as not logged in cannot run it; without a
// report (older daemon, none received yet) the node is given the benefit of the doubt.
func loggedIn(ru *platform.RuntimeUsage) bool {
	return ru == nil || ru.Auth != "none"
}

// quotaUsed is the fullest of the runtime's windows that apply to the model (Claude: five_hour,
// weekly, and the weekly window of the model's family; Codex: every window), ignoring windows
// that have already reset; unknownUsage without numbers.
func quotaUsed(ru *platform.RuntimeUsage, model string, now time.Time) float64 {
	if ru == nil || ru.Status != "ok" || len(ru.Windows) == 0 {
		return unknownUsage
	}
	if w := fullestWindow(ru, model, now); w != nil {
		return w.UsedPercent
	}
	return 0
}

// fullestWindow is the window quotaUsed reads (nil: no numbers, or none applies).
func fullestWindow(ru *platform.RuntimeUsage, model string, now time.Time) *platform.UsageWindow {
	if ru == nil || ru.Status != "ok" {
		return nil
	}
	var top *platform.UsageWindow
	for i, w := range ru.Windows {
		if (w.ResetsAt != nil && !w.ResetsAt.After(now)) || !windowApplies(w, model) {
			continue
		}
		if top == nil || w.UsedPercent > top.UsedPercent {
			top = &ru.Windows[i]
		}
	}
	return top
}

// quotaTight tells which of the runtime's windows that apply to the model and have not reset is
// at or over the user's threshold, e.g. "five_hour 86% ≥ 85%" ("" when none is): windows up to a
// day long (Claude five_hour, Codex primary) against FiveHourPct, longer ones (weekly, the
// per-model weekly windows, Codex secondary) against WeeklyPct.
func quotaTight(ru *platform.RuntimeUsage, model string, now time.Time, limits store.QuotaLimits) string {
	if ru == nil || ru.Status != "ok" {
		return ""
	}
	for _, w := range ru.Windows {
		if (w.ResetsAt != nil && !w.ResetsAt.After(now)) || !windowApplies(w, model) {
			continue
		}
		limit := limits.WeeklyPct
		if shortWindow(w) {
			limit = limits.FiveHourPct
		}
		if w.UsedPercent >= float64(limit) {
			return fmt.Sprintf("%s %g%% ≥ %d%%", w.Key, w.UsedPercent, limit)
		}
	}
	return ""
}

// shortWindow: the window counts as a 5-hour one (its length when reported, else its key).
func shortWindow(w platform.UsageWindow) bool {
	if w.WindowMinutes != nil && *w.WindowMinutes > 0 {
		return *w.WindowMinutes <= shortWindowMinutes
	}
	return w.Key == "five_hour" || w.Key == "primary"
}

// windowApplies: the per-model weekly windows (weekly_opus, weekly_sonnet, weekly_model with the
// provider's label such as "Fable") count only for a model of that family; the others always.
func windowApplies(w platform.UsageWindow, model string) bool {
	if model == "" {
		return true // the CLI's own default (Antigravity without a model): unknown family, every window counts
	}
	model = strings.ToLower(model)
	switch w.Key {
	case "weekly_opus":
		return strings.Contains(model, "opus")
	case "weekly_sonnet":
		return strings.Contains(model, "sonnet")
	case "weekly_model", "five_hour_model":
		// "Fable" or "Fable 5": the family is the first word; Antigravity's groups list several ("Claude/GPT").
		for _, f := range strings.Split(strings.ToLower(w.Label), "/") {
			if family := strings.Fields(f); len(family) > 0 && strings.Contains(model, family[0]) {
				return true
			}
		}
		return false
	}
	return true
}
