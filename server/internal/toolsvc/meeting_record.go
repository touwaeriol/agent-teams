package toolsvc

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/touwaeriol/agent-teams/server/internal/artifacts"
	"github.com/touwaeriol/agent-teams/server/internal/core"
)

// The texts of a meeting: the attendance brief (§5.3), the landing brief (§4.2) and the review
// record the platform publishes when the meeting ends (§5.9).

// refItem is one ref resolved for the texts: its task (if any) and its candidate label.
type refItem struct {
	Ref   core.MeetingRef
	Task  *core.Task
	Label string // A, B, … for a candidate (work) task
}

func isCandidate(t core.Task) bool {
	return !slices.Contains([]string{"review", "decision", "meeting"}, t.Kind)
}

// refItems loads the ref tasks and labels the candidates in ref order; extra (the dropped ref
// tasks) are labelled after them.
func refItems(ctx context.Context, q core.DB, conv string, refs []core.MeetingRef, extra []core.MeetingDrop) ([]refItem, map[string]string) {
	labels := map[string]string{}
	var out []refItem
	add := func(r core.MeetingRef) {
		it := refItem{Ref: r}
		if r.Task != "" {
			if t, err := core.TaskByID(ctx, q, conv, r.Task); err == nil {
				it.Task = &t
				if isCandidate(t) {
					it.Label = string(rune('A' + len(labels)))
					labels[t.ID] = it.Label
				}
			}
		}
		out = append(out, it)
	}
	for _, r := range refs {
		add(r)
	}
	for _, d := range extra {
		if d.Task != "" && d.Member == "" {
			add(core.MeetingRef{Task: d.Task})
		}
	}
	return out, labels
}

// verdictText labels a review's conclusion (negative ones in bold).
func verdictText(t core.Task) string {
	switch {
	case t.Verdict == "pass":
		return "通过"
	case t.Verdict == "reject":
		return "**建议驳回**"
	case t.Verdict == "failed" || (t.Verdict == "" && t.Status == "failed"):
		return "**提交为 failed**（建议驳回或评审未完成，见正文）"
	}
	return "未标结论"
}

// gitLines are the two commands a read-only reviewer runs to see a candidate (no &&, -c or
// --output: the read-only session refuses them), per repository it pushed.
func gitLines(b *strings.Builder, threadBranch, branch string, shas map[string]string) {
	if branch == "" {
		return
	}
	if len(shas) == 0 {
		shas = map[string]string{"": "origin/" + branch}
	}
	repos := make([]string, 0, len(shas))
	for r := range shas {
		repos = append(repos, r)
	}
	slices.Sort(repos)
	for _, r := range repos {
		where := ""
		if r != "" {
			where = "（在仓库 " + r + " 的目录里）"
		}
		fmt.Fprintf(b, "  分支 %s @ %s%s，分两条命令执行：\n    git fetch origin %s\n    git diff origin/%s...%s\n",
			branch, shas[r], where, branch, threadBranch, shas[r])
	}
}

func candidateSHAs(t core.Task) map[string]string {
	if len(t.Pushed) > 0 {
		return t.Pushed
	}
	if t.HeadSHA != "" {
		return map[string]string{"": t.HeadSHA}
	}
	return nil
}

// writeRefs renders the results under review for the brief.
func writeRefs(b *strings.Builder, th core.Thread, items []refItem, labels map[string]string) {
	for _, it := range items {
		switch {
		case it.Task != nil && it.Label != "":
			t := *it.Task
			fmt.Fprintf(b, "- 候选 %s · %s：%s\n", it.Label, t.ID, clipText(t.Summary, 3000))
			if t.Handoff != "" {
				fmt.Fprintf(b, "  交接说明：%s\n", clipText(t.Handoff, 2000))
			}
			gitLines(b, th.Branch, t.Branch, candidateSHAs(t))
		case it.Task != nil:
			t := *it.Task
			of := ""
			if len(t.DependsOn) > 0 {
				of = "（对 " + orText(labels[t.DependsOn[0]], t.DependsOn[0]) + "）"
			}
			fmt.Fprintf(b, "- 评审 %s%s · %s · %s：%s\n", t.ID, of, verdictText(t), orText(t.ClaimedBy, "无执行人"), clipText(t.Summary, 6000))
		case it.Ref.Deliverable != "":
			fmt.Fprintf(b, "- 交付物 %s：用 read_deliverable(deliverable_id=%q) 读\n", it.Ref.Deliverable, it.Ref.Deliverable)
		case it.Ref.Branch != "":
			fmt.Fprintf(b, "- 分支 %s：\n", it.Ref.Branch)
			gitLines(b, th.Branch, it.Ref.Branch, map[string]string{"": it.Ref.SHA})
		case it.Ref.Task != "":
			fmt.Fprintf(b, "- %s（找不到这个任务）\n", it.Ref.Task)
		}
	}
}

// meetingBrief is the attendance task's instruction: topic, rules, roles and what is under review.
func (s *Service) meetingBrief(ctx context.Context, tx *core.Tx, th core.Thread, m core.Meeting) (string, error) {
	var b strings.Builder
	fmt.Fprintf(&b, "会议 %s：%s\n参会：%s。", m.ID, m.Topic, strings.Join(attendeeNames(m), "、"))
	if m.Solo() {
		fmt.Fprintf(&b, "只剩你一人，按单人收尾：你同时是执笔人和主持人，到场后直接给出结果并调用 end_meeting(meeting_id=%q, conclusion, candidates, base, adopt, synth, disputes)。\n", m.ID)
	} else {
		fmt.Fprintf(&b, "执笔人 %s，主持人 %s。\n", m.Writer.Name, hostName(m.Host))
		if len(m.Participants) == 1 {
			b.WriteString("只剩你一人：到场后在会上发出完整结果，由组长确认后结会（你不调用 end_meeting）。\n")
		}
		fmt.Fprintf(&b, "规则：用 send_message(to=\"meeting\", text=…) 发言（同时在多个会议里时写 to=\"meeting:%s\"），消息会实时转给其他在场的人；"+
			"每人最多 %d 次发言（执笔人和主持人不限），每条最长 %d 字；会议最长 %d 分钟，开会前最多等 %d 分钟。"+
			"第一轮按参会者顺序各自陈述评审，执笔人最后；然后自由讨论；最后执笔人在会上发出完整结果（结论、各份优缺点、以哪份为底、采纳了什么、分歧点），"+
			"主持人确认无误后调用 end_meeting(meeting_id=%q, conclusion, candidates, base, adopt, synth, disputes)；每个在场的人至少发言一次后才能结束。\n",
			m.ID, m.MaxTurns, meetingSayMax, m.MaxMinutes, m.GatherMin, m.ID)
	}
	b.WriteString("等别人发言时可以直接结束回合：会议期间不会被提醒或标成 blocked。不要调用 complete_task：会议结束时平台会完成这个任务。\n")
	items, labels := refItems(ctx, tx, th.ID, m.Refs, nil)
	if len(items) > 0 {
		b.WriteString("\n待审结果（候选用平台分配的标签 A、B… 指代，不写执行者名字）：\n")
		writeRefs(&b, th, items, labels)
	}
	if len(m.Dropped) > 0 {
		fmt.Fprintf(&b, "\n就绪时剔掉：%s\n", dropList(m.Dropped))
	}
	return b.String(), nil
}

func hostName(p core.Person) string {
	if p.Name == core.HostLead {
		return "组长"
	}
	return p.Name
}

// landingBrief is the landing task's instruction: the confirmed result, the candidates and the
// absorb rule (every candidate merged: adopted ones normally, the others with -s ours).
func (s *Service) landingBrief(ctx context.Context, tx *core.Tx, th core.Thread, m core.Meeting, branch string) (string, error) {
	r := m.Result
	var b strings.Builder
	fmt.Fprintf(&b, "按会议 %s（%s）的结论落地，在汇总分支 %s 上。\n结论：%s\n合成方式：%s", m.ID, m.Topic, branch, r.Conclusion, r.Synth)
	if r.Base != "" {
		fmt.Fprintf(&b, "；以 %s 为底", r.Base)
	}
	b.WriteString("\n")
	for _, a := range r.Adopt {
		fmt.Fprintf(&b, "- 采纳 %s：%s\n", a.From, a.What)
	}
	adopted := map[string]bool{r.Base: true}
	for _, a := range r.Adopt {
		adopted[a.From] = true
	}
	items, _ := refItems(ctx, tx, th.ID, m.Refs, m.Dropped)
	b.WriteString("\n在你自己的成员分支上工作，平台会把结果快进到 " + branch + "。每份候选都要合进来：\n")
	for _, it := range items {
		if it.Task == nil || it.Label == "" || it.Task.Branch == "" {
			continue
		}
		t := *it.Task
		if adopted[t.ID] {
			fmt.Fprintf(&b, "- 采纳的 %s（%s）：\n    git fetch origin %s\n    git merge origin/%s\n", it.Label, t.ID, t.Branch, t.Branch)
			continue
		}
		fmt.Fprintf(&b, "- 不采纳的 %s（%s），只吸收历史：\n    git fetch origin %s\n    git merge -s ours origin/%s -m \"absorb rejected candidate %s\"\n",
			it.Label, t.ID, t.Branch, t.Branch, t.ID)
	}
	if m.RecordID != "" {
		fmt.Fprintf(&b, "\n完整会审记录：read_deliverable(deliverable_id=%q)。\n", m.RecordID)
	}
	return b.String(), nil
}

// publishRecord publishes the review record (doc) and returns its id; a folder that is not ready
// only costs the record ("" and a warning), never the end of the meeting.
func (s *Service) publishRecord(ctx context.Context, tx *core.Tx, th core.Thread, m core.Meeting) (string, error) {
	body, err := s.recordText(ctx, tx, th, m)
	if err != nil {
		return "", err
	}
	data := []byte(body)
	sum := sha256.Sum256(data)
	files := []artifacts.ArtifactFile{{Path: "record.md", ContentType: artifacts.ContentType("record.md"), Size: len(data),
		SHA256: hex.EncodeToString(sum[:]), Data: data}}
	var id string
	err = tx.Savepoint(ctx, func(sub *core.Tx) error {
		d, err := core.InsertDeliverable(ctx, sub, core.NewDeliverable{ProjectID: th.ProjectID, ThreadID: &th.ID, Kind: "doc",
			Title: fmt.Sprintf("会审记录 %s：%s", m.ID, m.Topic), Detail: artifacts.Detail("platform", 1, "record.md", files, nil), PublishedBy: "platform"})
		if err != nil {
			return err
		}
		if err := s.core.Artifacts().Save(ctx, sub, d.ID, 1, artifacts.Publisher{Name: "platform"}, files); err != nil {
			return err
		}
		id = d.ID
		return sub.EmitDeliverable(ctx, d)
	})
	if err != nil {
		s.log.Warn("publish meeting record", "thread_id", th.ID, "meeting", m.ID, "err", err)
		return "", nil
	}
	return id, nil
}

var endWord = map[string]string{core.MeetingDone: "正常结束", core.MeetingTimeout: "超时未收尾", core.MeetingCancelled: "已取消"}

// recordText is the review record (§5.9) in Markdown.
func (s *Service) recordText(ctx context.Context, tx *core.Tx, th core.Thread, m core.Meeting) (string, error) {
	r := m.Result
	var b strings.Builder
	fmt.Fprintf(&b, "# 会审记录 %s：%s\n\n", m.ID, m.Topic)
	how := endWord[m.State]
	if m.State == core.MeetingDone && m.Solo() {
		how = "单人收尾"
	}
	if r.Reason != "" {
		how += "（" + r.Reason + "）"
	}
	fmt.Fprintf(&b, "- 讨论串：#%d\n- 结束方式：%s\n- 执笔人：%s；主持人：%s；落地人：%s\n- 开会：%s；结束：%s\n",
		th.No, how, orText(m.Writer.Name, "—"), hostName(m.Host), orText(m.Lander, "由组长派"), timeText(m.OpenedAt), time.Now().UTC().Format(time.RFC3339))
	if err := s.writeAttendees(ctx, tx, &b, th, m); err != nil {
		return "", err
	}
	if len(m.Dropped) > 0 {
		fmt.Fprintf(&b, "\n## 就绪时剔除\n\n%s\n", dropList(m.Dropped))
	}
	writeCandidates(ctx, tx, &b, th, m)
	b.WriteString("\n## 结论\n\n")
	if r.Conclusion == "" {
		fmt.Fprintf(&b, "未收尾（%s）。\n", endWord[m.State])
	} else {
		fmt.Fprintf(&b, "%s\n\n- 合成方式：%s\n- 以哪份为底：%s\n", r.Conclusion, orText(r.Synth, "—"), orText(r.Base, "—"))
		for _, a := range r.Adopt {
			fmt.Fprintf(&b, "- 采纳 %s：%s\n", a.From, a.What)
		}
	}
	b.WriteString("\n## 分歧点\n\n")
	if len(r.Disputes) == 0 {
		b.WriteString("无。\n")
	}
	for _, d := range r.Disputes {
		fmt.Fprintf(&b, "- %s\n", d)
	}
	if err := writeTranscript(ctx, tx, &b, th, m); err != nil {
		return "", err
	}
	return b.String(), nil
}

func timeText(t *time.Time) string {
	if t == nil {
		return "未开会"
	}
	return t.UTC().Format(time.RFC3339)
}

func (s *Service) writeAttendees(ctx context.Context, tx *core.Tx, b *strings.Builder, th core.Thread, m core.Meeting) error {
	b.WriteString("\n## 参会者\n\n| 成员 | agent | 模型 | 到场 | 发言次数 |\n|---|---|---|---|---|\n")
	for _, a := range m.Participants {
		agent, model := "—", "—"
		if e, err := core.EmployeeByName(ctx, tx, th.ProjectID, &th.ID, a.Name); err == nil {
			if ag, ok := e.Agent(); ok {
				agent, model = ag.ID+"（"+ag.Runtime+"）", orText(ag.Model, "—")
			}
		}
		fmt.Fprintf(b, "| %s | %s | %s | %s | %d |\n", a.Name, agent, model, presenceWord[a.State], a.Said)
	}
	return nil
}

var presenceWord = map[string]string{core.AttendeePresent: "在场", core.AttendeeLeft: "中途离开", core.AttendeeAbsent: "缺席", core.AttendeeWaiting: "未到"}

// writeCandidates: the candidates table (label, worker, agent and model, branch or summary, the
// reviews' verdicts, the score), then each one's pros and cons.
func writeCandidates(ctx context.Context, q core.DB, b *strings.Builder, th core.Thread, m core.Meeting) {
	items, labels := refItems(ctx, q, th.ID, m.Refs, m.Dropped)
	verdicts := map[string][]string{}
	for _, it := range items {
		if it.Task != nil && it.Label == "" && len(it.Task.DependsOn) > 0 {
			d := it.Task.DependsOn[0]
			verdicts[d] = append(verdicts[d], fmt.Sprintf("%s %s", it.Task.ClaimedBy, verdictText(*it.Task)))
		}
	}
	scores := map[string]core.MeetingCandidate{}
	for _, c := range m.Result.Candidates {
		scores[c.Ref] = c
	}
	b.WriteString("\n## 候选一览\n\n| 标签 | 任务 | 执行者 | agent / 模型 | 分支和 sha | 评审结论 | 打分 |\n|---|---|---|---|---|---|---|\n")
	for _, it := range items {
		if it.Label == "" {
			continue
		}
		t := *it.Task
		where := t.Branch + " " + strings.Join(shaList(candidateSHAs(t)), " ")
		if t.Status == "failed" || t.Status == "cancelled" {
			where += "（执行" + statusWord(t.Status) + "，已剔除，提交仍会被吸收）"
		}
		fmt.Fprintf(b, "| %s | %s | %s | %s / %s | %s | %s | %s |\n", it.Label, t.ID, orText(t.ClaimedBy, "—"), orText(t.Agent, "—"), orText(t.Model, "—"),
			strings.TrimSpace(where), orText(strings.Join(verdicts[t.ID], "；"), "—"), scoreText(scores[t.ID].Score))
	}
	b.WriteString("\n## 各候选优缺点\n\n")
	for _, c := range m.Result.Candidates {
		fmt.Fprintf(b, "### %s\n\n- 优点：%s\n- 缺点：%s\n\n", candidateHeading(c, labels), orText(c.Pros, "—"), orText(c.Cons, "—"))
	}
}

// candidateHeading names an assessed candidate by the platform's label (the host's own label
// only for a ref the platform did not label).
func candidateHeading(c core.MeetingCandidate, labels map[string]string) string {
	if l := labels[c.Ref]; l != "" {
		return l + " " + c.Ref
	}
	for _, l := range labels {
		if l == c.Ref {
			return c.Ref
		}
	}
	return strings.TrimSpace(c.Label + " " + c.Ref)
}

func shaList(shas map[string]string) []string {
	out := make([]string, 0, len(shas))
	for r, sha := range shas {
		out = append(out, strings.TrimSpace(r+" "+sha))
	}
	slices.Sort(out)
	return out
}

func scoreText(v *float64) string {
	if v == nil {
		return "—"
	}
	return fmt.Sprintf("%g", *v)
}

func writeTranscript(ctx context.Context, q core.DB, b *strings.Builder, th core.Thread, m core.Meeting) error {
	mail, err := core.MeetingMail(ctx, q, th.ID, m.ID)
	if err != nil {
		return err
	}
	b.WriteString("\n## 附录：会议记录原文\n\n")
	if len(mail) == 0 {
		b.WriteString("（没有发言）\n")
	}
	for _, x := range mail {
		fmt.Fprintf(b, "**%s · %s**\n\n%s\n\n", x.CreatedAt.UTC().Format("15:04:05"), x.Sender, x.Body)
	}
	return nil
}
