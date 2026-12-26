package observer

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"slices"
	"strings"

	"github.com/touwaeriol/agent-teams/server/internal/core"
	"github.com/touwaeriol/agent-teams/server/internal/store"
)

// What one goal check reads, at most: it is written into the session's first message, so the model
// need not look around.
const (
	maxThreads   = 60
	maxSteps     = 12
	maxSummary   = 300
	maxGoal      = 4000
	maxMaterial  = 24000 // characters of the whole
	maxKnown     = 30    // findings raised before
	knownDetails = 120
)

// taskStates are the thread states the check tells apart. Running, waiting and queued are one: a
// task moves between them all day, which is no change worth another check.
var taskStates = map[string]string{"paused": "暂停", "review": "待验收或待收尾", "done": "已完成", "failed": "失败", "archived": "已完成"}

type taskRow struct {
	ID, Title, Goal, Status, Summary string
	No                               int
	MilestoneID                      *string
	Steps                            string
}

// material is the project as the goal check reads it: goal, milestones, tasks (the going ones
// first, then the latest ended).
func material(ctx context.Context, q core.DB, p store.Project) (string, error) {
	ms, err := core.ProjectMilestones(ctx, q, p.ID)
	if err != nil {
		return "", err
	}
	var tasks []taskRow
	err = store.Raw(ctx, q, `SELECT t.id, t.no, t.title, t.goal, t.status, t.summary, t.milestone_id, COALESCE((SELECT string_agg(
			CASE m.status WHEN 'done' THEN '✓ ' WHEN 'doing' THEN '→ ' ELSE '· ' END || m.title, '；' ORDER BY m.pos)
			FROM (SELECT * FROM at_main_tasks WHERE thread_id = t.id ORDER BY pos LIMIT $3) m), '') AS steps
		FROM at_threads t WHERE t.project_id = $1 AND (t.status <> 'archived' OR t.started_at IS NOT NULL AND t.finished_at IS NOT NULL)
		ORDER BY (t.status IN ('done', 'failed', 'archived')), t.no DESC LIMIT $2`, p.ID, maxThreads+1, maxSteps).Scan(&tasks).Error
	if err != nil {
		return "", err
	}
	var b strings.Builder
	fmt.Fprintf(&b, "# 项目目标\n%s\n", clip(p.Goal, maxGoal))
	writeMilestones(&b, ms)
	writeTasks(&b, ms, tasks)
	return clip(b.String(), maxMaterial), nil
}

func writeMilestones(b *strings.Builder, ms core.MilestoneList) {
	if len(ms.Items) == 0 {
		return
	}
	b.WriteString("\n# 里程碑\n")
	states := map[string]string{core.MilestoneTodo: "未开始", core.MilestoneDoing: "进行中", core.MilestoneDone: "已完成"}
	for _, m := range ms.Items {
		fmt.Fprintf(b, "- [%s] %s", states[m.Status], m.Title)
		if m.DoneWhen != "" {
			fmt.Fprintf(b, "（完成标准：%s）", m.DoneWhen)
		}
		b.WriteString("\n")
	}
}

func writeTasks(b *strings.Builder, ms core.MilestoneList, tasks []taskRow) {
	titles := map[string]string{}
	for _, m := range ms.Items {
		titles[m.ID] = m.Title
	}
	b.WriteString("\n# 任务\n")
	for i, t := range tasks {
		if i == maxThreads {
			b.WriteString("（更早的任务没有列出）\n")
			return
		}
		state, ok := taskStates[t.Status]
		if !ok {
			state = "进行中"
		}
		fmt.Fprintf(b, "## #%d %s\n状态：%s", t.No, t.Title, state)
		for _, line := range [][2]string{{"目标", t.Goal}, {"里程碑", titles[deref(t.MilestoneID)]}, {"步骤", t.Steps}, {"总结", clip(oneLine(t.Summary), maxSummary)}} {
			if line[1] != "" {
				fmt.Fprintf(b, "\n%s：%s", line[0], line[1])
			}
		}
		b.WriteString("\n")
	}
}

// goalFindings are the latest findings of the project's goal checks, whatever became of them.
func goalFindings(ctx context.Context, q core.DB, projectID string) ([]core.Finding, error) {
	all, err := core.Findings(ctx, q, projectID, []string{core.FindingOpen, core.FindingHanded, core.FindingIgnored, core.FindingResolved}, 10*maxKnown)
	all = slices.DeleteFunc(all, func(f core.Finding) bool { return f.Source != core.FindingFromGoal })
	return all[:min(len(all), maxKnown)], err
}

// known lists what was raised before, for the model to refer to by id (issue.same_as) instead of
// raising it in other words.
func known(findings []core.Finding) string {
	if len(findings) == 0 {
		return ""
	}
	states := map[string]string{core.FindingOpen: "已提醒用户", core.FindingHanded: "已交给统筹", core.FindingIgnored: "用户已忽略",
		core.FindingResolved: "当时已消失"}
	var b strings.Builder
	b.WriteString("\n\n# 以前提过的问题\n")
	for _, f := range findings {
		fmt.Fprintf(&b, "- %s（%s）%s：%s\n", f.ID, states[f.Status], f.Title, clip(oneLine(f.Detail), knownDetails))
	}
	return b.String()
}

func hashOf(text string) string {
	sum := sha256.Sum256([]byte(text))
	return hex.EncodeToString(sum[:])
}

func oneLine(s string) string { return strings.Join(strings.Fields(s), " ") }

func deref(p *string) string {
	if p == nil {
		return ""
	}
	return *p
}
