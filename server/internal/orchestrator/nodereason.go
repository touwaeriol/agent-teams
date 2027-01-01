package orchestrator

import (
	"cmp"
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/touwaeriol/agent-teams/server/internal/core"
	"github.com/touwaeriol/agent-teams/server/internal/platform"
	"github.com/touwaeriol/agent-teams/server/internal/runtimes"
	"github.com/touwaeriol/agent-teams/server/internal/store"
)

// maxNodeReasons caps the nodes a run's queue reason names; the rest are only counted.
const maxNodeReasons = 6

// block is what keeps a node from taking a session, ordered from the furthest from running to the
// nearest: a node's main reason is the highest one over the role's agents.
type block int

const (
	blockUnbound block = iota + 1
	blockUnisolated
	blockAvoided
	blockOldDaemon
	blockOffline
	blockNotInstalled
	blockLoggedOut
	blockExpired
	blockOutdated
	blockUnseen
	blockQuota
	blockNoSlot
	blockOutranked
)

// nodeBlock is a node's main block and its text.
type nodeBlock struct {
	block block
	text  string
}

// noNodeReason tells the lead why no node can take the run now, one clause per node (the nearest
// to running first). nodes are all the user's nodes, states the candidate pairs pickNode weighed.
func (o *Orchestrator) noNodeReason(e core.Employee, agents []store.RoleAgent, nodes []store.Node, states []nodeState) string {
	if len(nodes) == 0 {
		return ErrNoNode.Error()
	}
	now := time.Now()
	list := make([]nodeBlock, 0, len(nodes))
	for _, n := range nodes {
		b := runBlock(e, n, o.gw.Online(n.ID), agents, states, now)
		list = append(list, nodeBlock{b.block, n.Name + "：" + b.text})
	}
	return joinNodeBlocks(list)
}

func joinNodeBlocks(list []nodeBlock) string {
	slices.SortStableFunc(list, func(a, b nodeBlock) int { return cmp.Compare(b.block, a.block) })
	parts := make([]string, 0, maxNodeReasons+1)
	for _, b := range list[:min(len(list), maxNodeReasons)] {
		parts = append(parts, b.text)
	}
	if rest := len(list) - maxNodeReasons; rest > 0 {
		parts = append(parts, fmt.Sprintf("另有 %d 个节点也不可用", rest))
	}
	return "没有可用的节点：" + strings.Join(parts, "；")
}

// runBlock is the main reason node n cannot take the run on any of the agents.
func runBlock(e core.Employee, n store.Node, online bool, agents []store.RoleAgent, states []nodeState, now time.Time) nodeBlock {
	switch runBar(e, n) {
	case blockAvoided:
		return nodeBlock{blockAvoided, "额度用完，本次避开"}
	case blockOldDaemon:
		if !online { // its features are those of the last hello, none before the first
			return nodeBlock{blockOffline, "离线"}
		}
		return nodeBlock{blockOldDaemon, "守护进程版本过旧，不支持子代理"}
	}
	several := len(agentRuntimes(agents)) > 1
	var main nodeBlock
	for _, a := range agents {
		if b := agentBlock(a, n, states, several, now); main.text == "" || b.block > main.block {
			main = b
		}
	}
	return main
}

// agentBlock is why node n cannot run agent a: it is no candidate (core.NodeCandidates), or its
// state says so. several: the role has other runtimes too, so the text names this one.
func agentBlock(a store.RoleAgent, n store.Node, states []nodeState, several bool, now time.Time) nodeBlock {
	title := runtimes.Of(a.Runtime).Title
	i := slices.IndexFunc(states, func(s nodeState) bool { return s.same(nodeState{id: n.ID, agent: a.ID, rt: a.Runtime}) })
	switch {
	case i < 0 && len(a.NodeIDs) > 0 && !slices.Contains(a.NodeIDs, n.ID):
		return nodeBlock{blockUnbound, "不在岗位的 " + title + " 方案绑定的节点里"}
	case i < 0:
		return nodeBlock{blockUnisolated, "未标记隔离（" + title + " 只派到隔离的节点）"}
	case !states[i].usable:
		return unusableBlock(states[i], title, now)
	}
	b := fullBlock(states[i])
	if several && b.block == blockQuota {
		b.text = title + " " + b.text
	}
	return b
}

// unusableBlock: the node is offline or the runtime is not ready there.
func unusableBlock(s nodeState, title string, now time.Time) nodeBlock {
	b := runtimeBlock(s.rt, []nodeState{s})
	switch b {
	case blockOffline:
		return nodeBlock{b, "离线"}
	case blockUnseen:
		return nodeBlock{b, "正在检测 " + title + " 的安装和登录状态"}
	case blockNotInstalled:
		return nodeBlock{b, "未安装 " + title}
	case blockOutdated:
		return nodeBlock{b, title + " 版本过低，需要升级"}
	}
	switch {
	case s.rs == nil: // a daemon without runtime_status does not tell the two apart
		return nodeBlock{blockLoggedOut, "未安装或未登录 " + title}
	case b == blockExpired || (s.rs.AuthExpiresAt != nil && !s.rs.AuthExpiresAt.After(now)):
		return nodeBlock{blockExpired, title + " 登录已过期"}
	case s.rs.Auth == "unknown":
		return nodeBlock{blockLoggedOut, title + " 登录状态未知"}
	}
	return nodeBlock{blockLoggedOut, "未登录 " + title}
}

// fullBlock: the runtime is ready but the pair is hardFull, or (not full) pickRank put a full one first.
func fullBlock(s nodeState) nodeBlock {
	switch {
	case s.used >= QuotaHardFull: // from a window: without numbers used is unknownUsage or 0
		return nodeBlock{blockQuota, quotaText(*s.window)}
	case s.free <= 0:
		return nodeBlock{blockNoSlot, fmt.Sprintf("没有空槽（%d/%d）", s.active, s.active+s.free)}
	}
	return nodeBlock{blockOutranked, "可用，但排在了已满的节点后面"}
}

// quotaText names the window and its used percent, cut (not rounded up) to one decimal.
func quotaText(w platform.UsageWindow) string {
	name := windowLabel(w)
	if name[len(name)-1] < utf8.RuneSelf { // a Latin name is set off from the Chinese after it
		name += " "
	}
	pct := math.Floor(w.UsedPercent*10+1e-6) / 10
	text := name + "额度已用 " + strconv.FormatFloat(pct, 'f', -1, 64) + "%"
	if w.ResetsAt != nil {
		text += "（" + w.ResetsAt.UTC().Format("01-02 15:04 UTC") + " 重置）"
	}
	return text
}

var windowNames = map[string]string{"five_hour": "5 小时", "weekly": "每周", "weekly_opus": "每周 Opus", "weekly_sonnet": "每周 Sonnet"}

// windowLabel names a usage window as the nodes page does (web nodes.ts windowLabel).
func windowLabel(w platform.UsageWindow) string {
	label := strings.TrimSpace(w.Label)
	switch {
	case w.Key == "weekly_model" && label == "":
		return "每周（模型）"
	case w.Key == "weekly_model":
		return "每周 " + label
	case w.Key == "five_hour_model":
		return strings.TrimSpace("5 小时 " + label)
	case label != "":
		return label
	case windowNames[w.Key] != "":
		return windowNames[w.Key]
	case w.WindowMinutes != nil && *w.WindowMinutes > 0:
		return lengthLabel(*w.WindowMinutes)
	case shortWindow(w):
		return "短窗口"
	}
	return "长窗口"
}

func lengthLabel(minutes int) string {
	switch {
	case minutes == 7*24*60:
		return "每周"
	case minutes%(24*60) == 0:
		return fmt.Sprintf("%d 天", minutes/(24*60))
	case minutes%60 == 0:
		return fmt.Sprintf("%d 小时", minutes/60)
	}
	return fmt.Sprintf("%d 分钟", minutes)
}
