package orchestrator

import (
	"context"
	"fmt"
	"strings"

	protocol "github.com/touwaeriol/agent-teams/protocol"
	"github.com/touwaeriol/agent-teams/server/internal/core"
	"github.com/touwaeriol/agent-teams/server/internal/store"
)

// A daemon restart (or a session process restart) cuts the turns that were running: the
// employee was working, waiting for an approval card (its own, or one at the lead) or for a
// blocking tool such as ask_user. Nothing on the node continues such a turn, so the console
// resumes it with a system note (the session reopens by its SDK session id).

// cutTurnNote starts the note; the last tool call and the open requests are appended.
const cutTurnNote = "（平台）你上一个回合被节点维护（守护进程重启）打断了，会话已经恢复。请先检查中断前最后一步的结果：标注了'结果未知 / interrupted'的工具调用可能已经部分或全部生效，涉及推送、提交、建 PR、发消息、改共享文件的操作，要先核实现状（git status / git log / 查询目标）再决定要不要重做。已完成的步骤不要重做，然后从中断处继续原来的任务。"

// cutTurn reports whether a state change means the running turn was cut off: a running
// session only parks when the daemon shuts down and only restarts when its process died.
func cutTurn(prev, next string) bool {
	return prev == "turn_running" && (next == "parked" || next == "opening")
}

// ResumeCutTurn resumes the employee of a session whose pending requests a restart lost.
func (o *Orchestrator) ResumeCutTurn(ctx context.Context, tx *core.Tx, s core.AgentSession) error {
	return o.resumeCutTurn(ctx, tx, s)
}

func (o *Orchestrator) resumeCutTurn(ctx context.Context, tx *core.Tx, s core.AgentSession) error {
	return o.resumeCut(ctx, tx, s, nil)
}

// resumeCut sends the employee of s the restart note naming the turn's last tool call (cut,
// when the node reported one), once per interruption (the shutdown's parked state, the report
// and the lost cards may all notice the same restart).
func (o *Orchestrator) resumeCut(ctx context.Context, tx *core.Tx, s core.AgentSession, cut *protocol.SessionStateCut) error {
	sc, err := core.SessionContextOf(ctx, tx, s.ID)
	if err != nil {
		return ignoreMissing(err)
	}
	e := sc.Employee // a project member in the session's thread
	if e.ProjectMember() && e.CurrentThreadID == nil {
		return nil // its thread is gone: nothing to resume there
	}
	conv, err := o.conversationOf(ctx, tx, e)
	if err != nil {
		return err
	}
	var pending int64
	err = tx.Gorm(ctx).Table("at_messages").Where(`conversation_id = ?
		AND (delivered_at IS NULL OR created_at > now() - interval '2 minutes')
		AND meta->>'to' = ? AND (meta->>'resume_cut')::boolean`, conv, e.Name).Count(&pending).Error
	if err != nil {
		return err
	}
	if pending > 0 {
		return nil
	}
	text, err := cutTurnText(ctx, tx, e, cut)
	if err != nil {
		return err
	}
	rec := core.EventRecord(conv, text, core.SystemEvent{Type: core.EventNotice, Title: "会话中断，继续未完成的工作"},
		map[string]any{"to": e.Name, "resume_cut": true})
	_, err = o.Deliver(ctx, tx, e, Delivery{Text: text, Kind: "system", Priority: "next", Record: rec})
	return err
}

// cutTurnText explains what the interruption did to the employee's open requests.
func cutTurnText(ctx context.Context, q core.DB, e core.Employee, cut *protocol.SessionStateCut) (string, error) {
	cards, err := openRequests(ctx, q, e, `kind = 'approval' AND jsonb_exists(detail, 'detached_at') AND status IN ('open','answered')`)
	if err != nil {
		return "", err
	}
	asked, err := openRequests(ctx, q, e, `kind <> 'approval' AND blocking AND status = 'open'`)
	if err != nil {
		return "", err
	}
	var b strings.Builder
	b.WriteString(cutTurnNote)
	if len(cards) > 0 {
		fmt.Fprintf(&b, "\n\n你之前等待的权限审批在中断时被取消了：%s。请原样重新发起同一个操作（同样的工具和参数），"+
			"平台会把它接回原来的审批卡片继续等待；卡片如果已经有了答复，会立即生效。", strings.Join(cards, "；"))
	} else {
		b.WriteString("之前等待的审批已失效，需要的话重新申请。")
	}
	if len(asked) > 0 {
		fmt.Fprintf(&b, "\n\n你之前提出的问题仍在等待回答：%s。回答会以消息送达，不要重复提问。", strings.Join(asked, "；"))
	}
	if cut != nil {
		fmt.Fprintf(&b, "\n\n中断前最后一步：%s（%s）", cut.Tool, cut.InputDigest)
	}
	return b.String(), nil
}

// openRequests lists the employee's questions matching where as "q3 Bash make test".
func openRequests(ctx context.Context, q core.DB, e core.Employee, where string) ([]string, error) {
	var qs []core.Question
	err := q.Gorm(ctx).Select("id, kind, text, detail").
		Where("project_id = ? AND COALESCE(thread_id, '') = COALESCE(?, '') AND asker = ?", e.ProjectID, e.WorkThreadID(), e.Name).
		Where(where).Order("created_at").Find(&qs).Error
	if err != nil {
		return nil, err
	}
	out := make([]string, 0, len(qs))
	for _, x := range qs {
		out = append(out, x.ID+" "+requestLine(x.Kind, x.Text, x.Detail))
	}
	return out, nil
}

func requestLine(kind, text string, detail map[string]any) string {
	if kind != "approval" {
		return clipRunes(text, 80)
	}
	input, _ := detail["input"].(map[string]any)
	for _, key := range []string{"command", "cmd", "file_path", "path"} {
		if v, ok := input[key].(string); ok && v != "" {
			return fmt.Sprintf("%v %s", detail["tool_name"], clipHead(v, 160))
		}
	}
	return fmt.Sprint(detail["tool_name"])
}

// clipHead keeps the end of a long command or path (the file name matters most).
func clipHead(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return "…" + string(r[len(r)-n:])
}

func clipRunes(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n]) + "…"
}

// stalledNote wakes a lead whose running thread has nobody working after a restart. It is a
// platform → lead note (the chat hides it), sent once per stall.
const stalledNote = "（平台）节点守护进程重启后检查：这个线程仍是运行中，但现在没有成员在工作，也没有待处理的卡片或消息。" +
	"请确认进度：所有工作都已完成，就调用 finish(summary) 收尾（没有代码改动时不需要 PR，线程直接结束）；" +
	"在等用户决定或回复，就用 ask_user 问一次，然后等待；还有工作就继续推进（分派、催促成员）。" +
	"用户说过会自己关闭这个线程的话，什么都不用做，也不要回复这条检查。这条检查同一次停滞只发一次。"

// stalledDebounce: never two stalled notes within this time (reconnect bursts).
const stalledDebounce = "10 minutes"

// wakeStalledThreads: after a reconnect (sessions.report), a running thread of the node whose
// employees are all idle, with no open card or question and no message on its way, would sit
// in "running" forever; its lead gets a note, once per stall: at_threads.stalled_note_at
// remembers the last one, and another goes out only after something meaningful happened in the
// thread since (a user message or answer, a task, plan, merge or CI change, a PR update; a
// resume clears the mark) and never within stalledDebounce of the last one.
func (o *Orchestrator) wakeStalledThreads(ctx context.Context, tx *core.Tx, node store.Node) error {
	rows, err := store.Query(ctx, tx, `SELECT DISTINCT t.id FROM at_threads t JOIN at_agent_sessions a ON a.thread_id = t.id
		AND a.state <> 'closed'
		WHERE a.node_id = $1 AND t.status = 'running'
		AND NOT EXISTS (SELECT 1 FROM at_agent_sessions a2 WHERE a2.thread_id = t.id
			AND a2.state IN ('turn_running','opening','queued'))
		AND NOT EXISTS (SELECT 1 FROM at_questions q WHERE q.thread_id = t.id AND q.status = 'open')
		AND NOT EXISTS (SELECT 1 FROM at_messages m WHERE m.conversation_id = t.id AND m.delivered_at IS NULL
			AND jsonb_exists(m.meta, 'msg_id') AND m.created_at > now() - interval '1 day')
		AND `+stalledArmed, node.ID)
	if err != nil {
		return err
	}
	var ids []string
	for rows.Next() {
		var id string
		if rows.Scan(&id) == nil {
			ids = append(ids, id)
		}
	}
	rows.Close()
	for _, id := range ids {
		if t, err := core.ThreadByID(ctx, tx, id); err != nil || t.Solo() {
			continue // a session's employee idles while it waits for the user: not a stall
		}
		lead, err := core.Lead(ctx, tx, id)
		if err != nil {
			continue
		}
		if claimed, err := claimStalled(ctx, tx, id, stalledArmed); err != nil || !claimed {
			if err != nil {
				return err
			}
			continue
		}
		rec := core.EventRecord(id, stalledNote, core.SystemEvent{Type: core.EventCheck, Title: "守护进程重启后检查：没有成员在工作"},
			map[string]any{"to": lead.Name, "stalled": true})
		if _, err := o.Deliver(ctx, tx, lead, Delivery{Text: stalledNote, Kind: "system", Priority: "later", Record: rec}); err != nil {
			return err
		}
	}
	return nil
}

// stalledStirred (on thread t) holds when something meaningful happened in the thread since its
// last stalled note: a user message or answer, a wake-up or comment, a task, plan, merge or CI
// change, a PR update.
const stalledStirred = `(EXISTS (SELECT 1 FROM at_messages m WHERE m.conversation_id = t.id AND m.created_at > t.stalled_note_at
		AND (m.role = 'user' OR (m.kind = 'event' AND m.meta->'event'->>'type' IN ('schedule','wake','comment'))))
	OR EXISTS (SELECT 1 FROM at_questions q WHERE q.thread_id = t.id AND q.answered_at > t.stalled_note_at)
	OR EXISTS (SELECT 1 FROM at_events ev WHERE ev.thread_id = t.id AND ev.created_at > t.stalled_note_at
		AND ev.type IN ('task','main_task','merge','ci'))
	OR EXISTS (SELECT 1 FROM at_thread_repos r WHERE r.thread_id = t.id AND r.updated_at > t.stalled_note_at))`

// stalledArmed (on thread t) holds when the thread may get a stalled note after a reconnect: none
// was sent yet in this stall, or the last one is older than stalledDebounce and something
// happened since.
const stalledArmed = `(t.stalled_note_at IS NULL OR (t.stalled_note_at < now() - interval '` + stalledDebounce + `' AND ` + stalledStirred + `))`

// turnArmed is stalledArmed at a lead's turn end: no debounce, a turn end is no reconnect burst
// and nothing else would look again before the next one.
const turnArmed = `(t.stalled_note_at IS NULL OR ` + stalledStirred + `)`

// claimStalled marks the thread's stalled note sent when armed holds, under the row lock, so
// concurrent checks send it once; it reports whether this call claimed it.
func claimStalled(ctx context.Context, tx *core.Tx, threadID, armed string) (bool, error) {
	res := tx.Gorm(ctx).Exec(`UPDATE at_threads t SET stalled_note_at = now() WHERE t.id = ? AND `+armed, threadID)
	return res.RowsAffected > 0, res.Error
}

// ClaimTurnStall claims the one stalled note of the current stall at a lead's turn end
// (turnArmed): the note goes out only when it reports true.
func ClaimTurnStall(ctx context.Context, tx *core.Tx, threadID string) (bool, error) {
	return claimStalled(ctx, tx, threadID, turnArmed)
}
