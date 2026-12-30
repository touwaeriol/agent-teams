package core

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"time"

	"github.com/touwaeriol/agent-teams/server/internal/browsers"
	"github.com/touwaeriol/agent-teams/server/internal/msg"
	"github.com/touwaeriol/agent-teams/server/internal/store"
)

// WaitingGrace is how long a failed thread or a down lead waits before entering 等你处理.
const WaitingGrace = store.WaitingGrace

// Kinds of things waiting on the user (WaitingItem.Kind, also the keys of notify.Types).
const (
	WaitQuestion   = "question"
	WaitApproval   = "approval"
	WaitAcceptance = "acceptance"
	WaitAIRequest  = "ai_request"
	WaitMilestones = "milestones" // the draft waits for the user's confirmation
	WaitReminder   = "reminder"
	WaitStalled    = "stalled"
	WaitFailed     = "failed"
	WaitLeadDown   = "lead_down"
)

// WaitingKinds lists every kind core.WaitingItems manages.
var WaitingKinds = []string{
	WaitQuestion, WaitApproval, WaitAcceptance, WaitAIRequest,
	WaitMilestones, WaitReminder, WaitStalled, WaitFailed, WaitLeadDown,
}

// WaitingItem is one thing waiting on the user (等你处理).
type WaitingItem struct {
	ID             string  `json:"id" doc:"Names the thing while it waits (also the notification's source)"`
	Kind           string  `json:"kind" enum:"question,approval,acceptance,ai_request,milestones,reminder,stalled,failed,lead_down"`
	ProjectID      string  `json:"project_id"`
	Project        string  `json:"project_name"`
	ThreadID       *string `json:"-"`
	ThreadNo       *int    `json:"thread_no" doc:"null: the project's coordinator"`
	ThreadTitle    string  `json:"thread_title"`
	ConversationID string  `json:"conversation_id" doc:"Where to answer it"`
	QuestionID     *string `json:"question_id" doc:"question, approval: the card (POST /conversations/{cid}/questions/{qid}/answer)"`
	Title          string  `json:"title" doc:"What waits: the question, the command to approve, the thread"`
	Detail         string  `json:"detail" doc:"Who waits, or why"`
	Asker          string  `json:"asker,omitempty" doc:"question, approval, ai_request: who asks (an employee's name, as on the card)"`
	// Browser: a request for the user's help in the browser (request_browser_help).
	Browser *browsers.HelpRequest `json:"browser,omitempty" gorm:"-" doc:"question: the browser and tab an employee wants help in, answered done or skipped (absent on any other)"`
	URL     string                `json:"url" doc:"Page to open (a path of this site)"`
	At      time.Time             `json:"at" doc:"Since when it waits"`

	Words
}

// say sets why it waits, for the page to translate and in Chinese.
func (it *WaitingItem) say(detail msg.Text) { it.Detail, it.DetailText = detail.String(), &detail }

// ProjectPath is the page of a project, of its thread no, or of a session (whose one thread it is).
func ProjectPath(projectID string, session bool, no *int) string {
	switch {
	case session:
		return "/sessions/" + projectID
	case no != nil:
		return fmt.Sprintf("/projects/%s/threads/%d", projectID, *no)
	}
	return "/projects/" + projectID
}

// WaitingItems is the one definition of what waits on the user, newest first: in one project, or in
// every unarchived one (projectID "").
func WaitingItems(ctx context.Context, q DB, userID, projectID string) ([]WaitingItem, error) {
	out := []WaitingItem{}
	for _, list := range []func(context.Context, DB, string, string) ([]WaitingItem, error){
		waitingCards, waitingReviews, waitingAIRequests, waitingMilestones, waitingThreadStates,
	} {
		items, err := list(ctx, q, userID, projectID)
		if err != nil {
			return nil, err
		}
		out = append(out, items...)
	}
	slices.SortStableFunc(out, func(a, b WaitingItem) int { return b.At.Compare(a.At) })
	return out, nil
}

// waitingScope narrows to the user's projects (alias p): $1 the user, $2 one project or the empty string.
const waitingScope = `p.user_id = $1 AND (p.id = $2 OR $2 = '' AND NOT p.archived)`

type waitingRow struct {
	WaitingItem `gorm:"embedded"`
	Session     bool
	Card        []byte
	MergeError  *string
	Count       int
}

func waitingCards(ctx context.Context, q DB, userID, projectID string) ([]WaitingItem, error) {
	rows, err := rawAll[waitingRow](ctx, q, `SELECT q.kind, q.project_id, p.name AS project, q.thread_id, t.no AS thread_no,
		COALESCE(t.title, '') AS thread_title, q.conversation_id, q.id AS question_id, q.text AS title, q.asker, q.detail AS card,
		q.created_at AS at, p.kind = 'session' AS session
		FROM at_questions q JOIN at_projects p ON p.id = q.project_id LEFT JOIN at_threads t ON t.id = q.thread_id
		WHERE `+waitingScope+` AND `+store.UserCardOpen, userID, projectID)
	out := make([]WaitingItem, len(rows))
	for i, r := range rows {
		it := r.WaitingItem
		it.ID = "q:" + it.ConversationID + ":" + *it.QuestionID
		if it.Kind == WaitApproval {
			it.say(msg.T("{asker} 请求确认", "asker", it.Asker))
		} else {
			it.say(msg.T("{asker} 提问", "asker", it.Asker))
		}
		if it.Title == "" {
			it.Title = firstQuestion(r.Card)
		}
		it.Browser = helpOfCard(r.Card)
		it.URL = ProjectPath(it.ProjectID, r.Session, it.ThreadNo) + "?card=" + *it.QuestionID
		out[i] = it
	}
	return out, err
}

// helpOfCard is BrowserHelp of a question's detail as stored.
func helpOfCard(card []byte) *browsers.HelpRequest {
	var q Question
	if json.Unmarshal(card, &q.Detail) != nil {
		return nil
	}
	return BrowserHelp(q)
}

// firstQuestion is the text of a card that holds several questions.
func firstQuestion(detail []byte) string {
	var d struct {
		Questions []struct {
			Question string `json:"question"`
		} `json:"questions"`
	}
	if json.Unmarshal(detail, &d) != nil || len(d.Questions) == 0 {
		return ""
	}
	return d.Questions[0].Question
}

func waitingReviews(ctx context.Context, q DB, userID, projectID string) ([]WaitingItem, error) {
	rows, err := rawAll[waitingRow](ctx, q, `SELECT t.project_id, p.name AS project, t.id AS thread_id, t.no AS thread_no,
		t.title AS thread_title, t.title, t.id AS conversation_id, t.merge_error, COALESCE(t.status_since, t.updated_at) AS at
		FROM at_threads t JOIN at_projects p ON p.id = t.project_id
		WHERE `+waitingScope+` AND `+store.ReviewAwaitsUser, userID, projectID)
	out := make([]WaitingItem, len(rows))
	for i, r := range rows {
		it := r.WaitingItem
		it.Kind, it.ID = WaitAcceptance, "review:"+it.ConversationID
		if e := deref(r.MergeError); e != "" {
			it.say(msg.T("合并未完成，等你处理：{error}", "error", e))
		} else {
			it.say(msg.T("PR 已就绪，等你验收合并"))
		}
		it.URL = ProjectPath(it.ProjectID, false, it.ThreadNo) + "?card=review"
		out[i] = it
	}
	return out, err
}

func waitingAIRequests(ctx context.Context, q DB, userID, projectID string) ([]WaitingItem, error) {
	rows, err := rawAll[waitingRow](ctx, q, `SELECT i.source_id AS id, i.project_id, p.name AS project, i.thread_id, t.no AS thread_no,
		COALESCE(t.title, '') AS thread_title, i.conversation_id, i.summary AS title, i.url,
		COALESCE(m.author, '') AS asker, COALESCE(m.created_at, i.created_at) AS at, p.kind = 'session' AS session
		FROM at_notification_items i JOIN at_projects p ON p.id = i.project_id LEFT JOIN at_threads t ON t.id = i.thread_id
		LEFT JOIN at_messages m ON m.conversation_id = i.conversation_id
		  AND m.id = CASE WHEN i.source_id ~ '^msg:[0-9]+$' THEN substr(i.source_id, 5)::bigint ELSE -1 END
		WHERE `+waitingScope+` AND `+store.AIRequestOpen, userID, projectID)
	out := make([]WaitingItem, len(rows))
	for i, r := range rows {
		it := r.WaitingItem
		it.Kind = WaitAIRequest
		switch {
		case it.Asker != "":
			it.say(msg.T("{asker} 请你回复", "asker", it.Asker))
		case it.ThreadID != nil:
			it.say(msg.T("组长 请你回复"))
		default:
			it.say(msg.T("统筹 请你回复"))
		}
		if it.URL == "" {
			it.URL = ProjectPath(it.ProjectID, r.Session, it.ThreadNo)
		}
		out[i] = it
	}
	return out, err
}

func waitingMilestones(ctx context.Context, q DB, userID, projectID string) ([]WaitingItem, error) {
	rows, err := rawAll[waitingRow](ctx, q, `SELECT p.id AS project_id, p.name AS project,
		COALESCE((SELECT c.id FROM at_conversations c WHERE c.project_id = p.id AND c.kind = 'coordinator' ORDER BY c.created_at LIMIT 1), p.id) AS conversation_id,
		(SELECT count(*) FROM at_milestones m WHERE m.project_id = p.id) AS count,
		(SELECT max(m.updated_at) FROM at_milestones m WHERE m.project_id = p.id) AS at
		FROM at_projects p WHERE `+waitingScope+` AND `+store.MilestonesDraftOpen, userID, projectID)
	out := make([]WaitingItem, len(rows))
	for i, r := range rows {
		it := r.WaitingItem
		it.ID, it.Kind = "milestones:"+it.ProjectID, WaitMilestones
		title := msg.T("里程碑草稿待确认")
		it.Title, it.TitleText = title.String(), &title
		it.say(msg.T("统筹拆了 {n} 个里程碑，等你确认后生效", "n", r.Count))
		it.URL = ProjectPath(it.ProjectID, false, nil) + "/overview" // the home has the draft and its 确认
		out[i] = it
	}
	return out, err
}

type waitingThreadRow struct {
	ID           string
	ProjectID    string
	Project      string
	Session      bool
	No           int
	Title        string
	RemindedAt   *time.Time
	StalledAt    *time.Time
	FailedAt     time.Time
	Reminded     bool
	Stalled      bool
	Failed       bool
	LeadDown     bool
	LeadState    string
	LeadSubstate string
	LeadBubble   string
	LeadSince    *time.Time
}

func waitingThreadStates(ctx context.Context, q DB, userID, projectID string) ([]WaitingItem, error) {
	rows, err := rawAll[waitingThreadRow](ctx, q, `WITH th AS (
		SELECT t.id, t.project_id, p.name AS project, p.kind = 'session' AS session, t.no, t.title,
			t.reminded_at, t.stalled_at, COALESCE(t.status_since, t.finished_at, t.updated_at) AS failed_at,
			(`+store.ReminderAwaitsUser+`) AS reminded,
			(`+store.StalledAwaitsUser+`) AS stalled,
			(`+store.FailedAwaitsUser+`) AS failed,
			(`+store.LeadDownAwaitsUser+`) AS lead_down
		FROM at_threads t JOIN at_projects p ON p.id = t.project_id
		WHERE `+waitingScope+` AND (t.reminded_at IS NOT NULL OR t.stalled_at IS NOT NULL
			OR t.status IN ('failed', 'running', 'waiting', 'review'))
	)
	SELECT th.*, COALESCE(ld.state, '') AS lead_state, COALESCE(ld.substate, '') AS lead_substate,
		COALESCE(ld.bubble, '') AS lead_bubble, ld.since AS lead_since
	FROM th LEFT JOIN LATERAL (
		SELECT st.state, st.substate, st.bubble, st.since
		FROM at_employees e JOIN at_employee_status st ON st.employee_id = e.id
		WHERE th.lead_down AND e.thread_id = th.id AND e.tier = 'lead' AND e.active LIMIT 1
	) ld ON true
	WHERE th.reminded OR th.stalled OR th.failed OR th.lead_down`, userID, projectID)
	if err != nil {
		return nil, err
	}
	var out []WaitingItem
	for _, r := range rows {
		tid, no := r.ID, r.No
		add := func(kind, id string, detail msg.Text, at time.Time) {
			it := WaitingItem{ID: id, Kind: kind, ProjectID: r.ProjectID, Project: r.Project,
				ThreadID: &tid, ThreadNo: &no, ThreadTitle: r.Title, ConversationID: r.ID,
				Title: r.Title, URL: ProjectPath(r.ProjectID, r.Session, &no), At: at}
			it.say(detail)
			out = append(out, it)
		}
		if r.Reminded && r.RemindedAt != nil {
			add(WaitReminder, "reminder:"+r.ID, msg.T("提醒时间到了，等你处理"), *r.RemindedAt)
		}
		if r.Stalled && r.StalledAt != nil {
			add(WaitStalled, "stalled:"+r.ID, msg.T("组长停下了，计划还没完成，需要你发条消息推一下"), *r.StalledAt)
		}
		if r.Failed {
			add(WaitFailed, "failed:"+r.ID, msg.T("任务失败，统筹未在宽限期内处理，等你查看"), r.FailedAt)
		}
		if r.LeadDown && r.LeadSince != nil {
			add(WaitLeadDown, "lead_down:"+r.ID, leadDownText(r.LeadState, r.LeadSubstate, r.LeadBubble), *r.LeadSince)
		}
	}
	return out, nil
}
