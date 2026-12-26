package core

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"time"

	"github.com/touwaeriol/agent-teams/server/internal/store"
)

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

// WaitingItem is one thing waiting on the user (等你处理).
type WaitingItem struct {
	ID             string    `json:"id" doc:"Names the thing while it waits (also the notification's source)"`
	Kind           string    `json:"kind" enum:"question,approval,acceptance,ai_request,milestones,reminder,stalled,failed,lead_down"`
	ProjectID      string    `json:"project_id"`
	Project        string    `json:"project_name"`
	ThreadID       *string   `json:"-"`
	ThreadNo       *int      `json:"thread_no" doc:"null: the project's coordinator"`
	ThreadTitle    string    `json:"thread_title"`
	ConversationID string    `json:"conversation_id" doc:"Where to answer it"`
	QuestionID     *string   `json:"question_id" doc:"question, approval: the card (POST /conversations/{cid}/questions/{qid}/answer)"`
	Title          string    `json:"title" doc:"What waits: the question, the command to approve, the thread"`
	Detail         string    `json:"detail" doc:"Who waits, or why"`
	URL            string    `json:"url" doc:"Page to open (a path of this site)"`
	At             time.Time `json:"at" doc:"Since when it waits"`
}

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
	for _, list := range []func(context.Context, DB, string, string) ([]WaitingItem, error){waitingCards, waitingReviews} {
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
	Asker       string
	Session     bool
	Card        []byte
	MergeError  *string
}

func waitingCards(ctx context.Context, q DB, userID, projectID string) ([]WaitingItem, error) {
	rows, err := rawAll[waitingRow](ctx, q, `SELECT q.kind, q.project_id, p.name AS project, q.thread_id, t.no AS thread_no,
		COALESCE(t.title, '') AS thread_title, q.conversation_id, q.id AS question_id, q.text AS title, q.asker, q.detail AS card,
		q.created_at AS at, p.kind = 'session' AS session
		FROM at_questions q JOIN at_projects p ON p.id = q.project_id LEFT JOIN at_threads t ON t.id = q.thread_id
		WHERE `+waitingScope+` AND `+store.UserCardOpen+` AND q.kind IN ('question', 'approval')`, userID, projectID)
	out := make([]WaitingItem, len(rows))
	for i, r := range rows {
		it := r.WaitingItem
		it.ID = "q:" + it.ConversationID + ":" + *it.QuestionID
		it.Detail = r.Asker + map[string]string{WaitQuestion: " 提问", WaitApproval: " 请求确认"}[it.Kind]
		if it.Title == "" {
			it.Title = firstQuestion(r.Card)
		}
		it.URL = ProjectPath(it.ProjectID, r.Session, it.ThreadNo) + "?card=" + *it.QuestionID
		out[i] = it
	}
	return out, err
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
		it.Kind, it.ID, it.Detail = WaitAcceptance, "review:"+it.ConversationID, "PR 已就绪，等你验收合并"
		if deref(r.MergeError) != "" {
			it.Detail = "合并未完成，等你处理：" + *r.MergeError
		}
		it.URL = ProjectPath(it.ProjectID, false, it.ThreadNo) + "?card=review"
		out[i] = it
	}
	return out, err
}
