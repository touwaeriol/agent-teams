package core

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"

	"gorm.io/gorm"

	"github.com/touwaeriol/agent-teams/server/internal/store"
)

func sessions(ctx context.Context, q DB) *gorm.DB { return q.Gorm(ctx).Model(&AgentSession{}) }

// SessionByID loads a logical session.
func SessionByID(ctx context.Context, q DB, id string) (AgentSession, error) {
	return take[AgentSession](sessions(ctx, q).Where("id = ?", id))
}

// LockSession loads a session FOR UPDATE.
func LockSession(ctx context.Context, tx *Tx, id string) (AgentSession, error) {
	return take[AgentSession](sessions(ctx, tx).Clauses(ForUpdate).Where("id = ?", id))
}

// LiveSession returns the subject's session that is not closed. subjectID is an employee id
// (em_…) or a run id (ar_…, a run's Subject): the two never collide.
func LiveSession(ctx context.Context, q DB, subjectID string) (AgentSession, error) {
	return take[AgentSession](sessions(ctx, q).Where("(employee_id = ? OR run_id = ?) AND state <> 'closed'", subjectID, subjectID))
}

// LatestSession returns the subject's most recent session (closed or not), as LiveSession.
func LatestSession(ctx context.Context, q DB, subjectID string) (AgentSession, error) {
	return take[AgentSession](sessions(ctx, q).Where("employee_id = ? OR run_id = ?", subjectID, subjectID).Order("opened_at DESC"))
}

// LiveMemberSessions lists the members' employee sessions that are not closed: the task
// mechanism's resident members, which nothing feeds any more since it was retired (#119).
func LiveMemberSessions(ctx context.Context, q DB) ([]AgentSession, error) {
	return find[AgentSession](sessions(ctx, q).Where(`state <> 'closed' AND run_id IS NULL
		AND employee_id IN (SELECT id FROM at_employees WHERE tier = 'member')`))
}

// NodeLiveSessions lists the sessions that are not closed on a node.
func NodeLiveSessions(ctx context.Context, q DB, nodeID string) ([]AgentSession, error) {
	return find[AgentSession](sessions(ctx, q).Where("node_id = ? AND state <> 'closed'", nodeID))
}

// ActiveSessionCount counts sessions that are not closed or parked on a node (node selection).
func ActiveSessionCount(ctx context.Context, q DB, nodeID string) (int, error) {
	return count(sessions(ctx, q).Where("node_id = ? AND state NOT IN ('closed','parked','crashed')", nodeID))
}

// NewSession is what InsertSession stores.
type NewSession struct {
	EmployeeID     string  // '' when RunID is set
	RunID          *string // a sub-agent run's session
	NodeID         string
	Runtime        string
	Cwd            string
	Branch         string
	PermissionMode string
	ThreadID       *string // the thread whose worktree it opens in (nil: coordinator)
}

// InsertSession creates a logical session at open_gen 1.
func InsertSession(ctx context.Context, tx *Tx, n NewSession) (AgentSession, error) {
	id := NewID("s")
	err := tx.Gorm(ctx).Table("at_agent_sessions").Create(map[string]any{"id": id, "employee_id": nilIfEmpty(n.EmployeeID), "run_id": n.RunID,
		"node_id": n.NodeID, "runtime": n.Runtime, "cwd": n.Cwd, "branch": n.Branch, "state": "opening", "open_gen": 1,
		"permission_mode": n.PermissionMode, "thread_id": n.ThreadID}).Error
	if err != nil {
		return AgentSession{}, err
	}
	return SessionByID(ctx, tx, id)
}

// BumpOpenGen starts a new open generation (resume) and returns it. The SSH certificates of older
// generations are revoked (remote-servers.md §7.7).
func BumpOpenGen(ctx context.Context, tx *Tx, id string) (int, error) {
	var gen int
	err := store.QueryRow(ctx, tx, `UPDATE at_agent_sessions SET open_gen = open_gen + 1, state = 'opening', in_turn = false WHERE id = $1
		RETURNING open_gen`, id).Scan(&gen)
	if err != nil {
		return gen, MapErr(err)
	}
	return gen, tx.revokeSSHCerts(ctx, id, gen, "open_gen_advanced")
}

// SSHRevokeChannel is the pub/sub channel (relayed through Valkey) that tells every replica's SSH
// gateway to re-check its connections now; the message is informative only (sshgw re-reads PG).
const SSHRevokeChannel = "ssh:revoke"

// revokeSSHCerts revokes a session's live SSH certificates (of generations before gen when gen > 0)
// and, after the commit, tells the gateways to re-check their connections.
func (tx *Tx) revokeSSHCerts(ctx context.Context, sessionID string, gen int, reason string) error {
	res, err := store.Exec(ctx, tx, `UPDATE at_ssh_certs SET revoked_at = now(), revoke_reason = $3
		 WHERE session_id = $1 AND revoked_at IS NULL AND ($2 = 0 OR open_gen < $2)`, sessionID, gen, reason)
	if err != nil {
		return err
	}
	if res.RowsAffected() > 0 {
		tx.hint(SSHRevokeChannel, `{"session_id":"`+sessionID+`"}`)
	}
	return nil
}

// openSession selects a session that is not closed.
func openSession(ctx context.Context, tx *Tx, id string) *gorm.DB {
	return tx.Gorm(ctx).Table("at_agent_sessions").Where("id = ? AND state <> 'closed'", id)
}

// SetSessionState records the node-reported session state; a session that is not active runs
// no turn. A run's session is marked in a turn with its open (orchestrator turnStarts): opening
// and the slot wait (queued) keep the mark while the session is still opening, a turn_running
// keeps it too.
func SetSessionState(ctx context.Context, tx *Tx, id, state string) error {
	set := map[string]any{"state": state, "last_active_at": gorm.Expr("now()")}
	switch state {
	case "active", "turn_running":
	case "opening", "queued":
		set["in_turn"] = gorm.Expr("in_turn AND state IN ('opening','queued')")
	default:
		set["in_turn"] = false
	}
	if err := Changed(openSession(ctx, tx, id).Updates(set)); err != nil {
		return err
	}
	if state == "crashed" {
		return tx.revokeSSHCerts(ctx, id, 0, "session_crashed")
	}
	return nil
}

// SetInTurn records whether a turn runs in the session (turn_started / turn_ended): a project
// member mid-turn takes no task of another thread (shared-members.md §4.1).
func SetInTurn(ctx context.Context, tx *Tx, id string, on bool) error {
	return openSession(ctx, tx, id).Update("in_turn", on).Error
}

// RecordOpened stores session.opened (SDK session id, init) and marks the session active.
func RecordOpened(ctx context.Context, tx *Tx, id string, sdkID, codexID *string, init json.RawMessage) error {
	if init == nil {
		init = json.RawMessage(`{}`)
	}
	return Changed(openSession(ctx, tx, id).Updates(map[string]any{"state": "active", "init": []byte(init),
		"last_active_at":  gorm.Expr("now()"),
		"sdk_session_id":  gorm.Expr("COALESCE(?, sdk_session_id)", sdkID),
		"codex_thread_id": gorm.Expr("COALESCE(?, codex_thread_id)", codexID)}))
}

// unackedCommands selects a session's node commands that were not acknowledged yet.
func unackedCommands(ctx context.Context, tx *Tx, sessionID string) *gorm.DB {
	return tx.Gorm(ctx).Table("at_node_commands").Where("session_id = ? AND status IN ('pending','sent')", sessionID)
}

// CloseSession marks a session closed; its unacked commands are superseded, except tool
// results queued before the close (the call that ended the thread still gets its answer).
func CloseSession(ctx context.Context, tx *Tx, id, reason string) error {
	err := openSession(ctx, tx, id).Updates(map[string]any{"state": "closed", "in_turn": false, "closed_at": gorm.Expr("now()"),
		"close_reason": reason}).Error
	if err != nil {
		return err
	}
	if err := tx.revokeSSHCerts(ctx, id, 0, "session_closed"); err != nil {
		return err
	}
	return unackedCommands(ctx, tx, id).Where("type NOT IN ('session.close','tool.result')").Update("status", "superseded").Error
}

// SupersedeOldGen marks unacked commands of older open generations superseded.
func SupersedeOldGen(ctx context.Context, tx *Tx, id string, gen int) error {
	return unackedCommands(ctx, tx, id).Where("open_gen < ?", gen).Update("status", "superseded").Error
}

// TouchSessionEvent advances last_event_no; false when the event was already seen.
func TouchSessionEvent(ctx context.Context, tx *Tx, id string, eventNo int64) (bool, error) {
	res := tx.Gorm(ctx).Table("at_agent_sessions").Where("id = ? AND last_event_no < ?", id, eventNo).
		Updates(map[string]any{"last_event_no": eventNo, "last_active_at": gorm.Expr("now()")})
	return res.RowsAffected > 0, res.Error
}

// SessionContext is a session with its employee (a run's Subject for a run's session) and the
// project owner.
type SessionContext struct {
	Session  AgentSession
	Employee Employee
	OwnerID  string
}

// SessionContextOf loads a session, its employee and the project owner.
func SessionContextOf(ctx context.Context, q DB, sessionID string) (SessionContext, error) {
	var sc SessionContext
	var err error
	if sc.Session, err = SessionByID(ctx, q, sessionID); err != nil {
		return sc, err
	}
	if sc.Session.RunID != nil { // a sub-agent run's session runs as the run's Subject
		run, err := take[AgentRun](agentRuns(ctx, q).Where("id = ?", *sc.Session.RunID))
		sc.Employee, sc.OwnerID = run.Subject(), run.UserID
		return sc, err
	}
	if sc.Employee, err = EmployeeByID(ctx, q, sc.Session.EmployeeID); err != nil {
		return sc, err
	}
	if sc.Employee.ProjectMember() && sc.Session.ThreadID != nil {
		// A project member's session acts in the thread it was opened in, even after the member
		// moved on (the tail of a closed session): conversation, usage and activity stay there.
		sc.Employee.CurrentThreadID = sc.Session.ThreadID
	}
	sc.OwnerID, err = ProjectOwner(ctx, q, sc.Employee.ProjectID)
	return sc, err
}

// SessionTask is the employee's current task when it belongs to the session: a project member's
// session of another thread (closed when it moved) has nothing to do with the task it has now.
func SessionTask(ctx context.Context, q DB, sc SessionContext) (Task, error) {
	task, err := CurrentTaskOf(ctx, q, sc.Employee)
	if err != nil {
		return task, err
	}
	if sc.Employee.ProjectMember() && sc.Session.ThreadID != nil && *sc.Session.ThreadID != task.ConversationID {
		return task, ErrNotFound
	}
	return task, nil
}

// HasBlockedTask reports whether member e has a TurnEnded-blocked task (status = 'blocked' and
// nudges > 0) in live threadID (matching taskID when non-empty) and holds no claimed or running
// task now.
func HasBlockedTask(ctx context.Context, q DB, e Employee, threadID, taskID string) (bool, error) {
	g, ok, err := blockedTask(ctx, q, e, threadID, taskID)
	if err != nil || !ok {
		return false, err
	}
	n, err := count(g)
	return n > 0, err
}

// LockBlockedTask locks FOR UPDATE member e's TurnEnded-blocked task in live threadID (matching
// taskID when non-empty, else the newest claimed one); ErrNotFound when there is none or e holds a
// claimed/running task. Lock the project row first when emitting events on the task.
func LockBlockedTask(ctx context.Context, tx *Tx, e Employee, threadID, taskID string) (Task, error) {
	g, ok, err := blockedTask(ctx, tx, e, threadID, taskID)
	if err != nil {
		return Task{}, err
	}
	if !ok {
		return Task{}, ErrNotFound
	}
	return take[Task](g.Clauses(ForUpdate).Order("claimed_at DESC"))
}

func blockedTask(ctx context.Context, q DB, e Employee, threadID, taskID string) (*gorm.DB, bool, error) {
	if e.Tier != "member" || threadID == "" {
		return nil, false, nil
	}
	if _, err := CurrentTaskOf(ctx, q, e); err == nil {
		return nil, false, nil
	} else if !errors.Is(err, ErrNotFound) {
		return nil, false, err
	}
	g := tasks(ctx, q).
		Where("thread_id = ? AND claimed_by = ? AND status = 'blocked' AND nudges > 0", threadID, e.Name).
		Where("thread_id IN (SELECT id FROM at_threads WHERE id = ? AND status NOT IN ('done','failed','archived'))", threadID)
	if taskID != "" {
		g = g.Where("id = ?", taskID)
	}
	if e.ProjectMember() {
		g = g.Where("NOT EXISTS (SELECT 1 FROM at_employees l WHERE l.thread_id = at_tasks.thread_id AND l.name = at_tasks.claimed_by)")
	}
	return g, true, nil
}

// SessionThread returns the thread a live member session acts in (nil when closed or not a member).
func SessionThread(sc SessionContext) *string {
	if sc.Employee.Tier != "member" || sc.Session.State == "closed" {
		return nil
	}
	if !sc.Employee.ProjectMember() {
		return sc.Employee.WorkThreadID()
	}
	if sc.Session.ThreadID != nil {
		return sc.Session.ThreadID
	}
	return sc.Employee.CurrentThreadID
}

// ProjectOwner returns the id of the user who owns a project.
func ProjectOwner(ctx context.Context, q DB, projectID string) (string, error) {
	p, err := take[struct{ UserID string }](q.Gorm(ctx).Table("at_projects").Select("user_id").Where("id = ?", projectID))
	return p.UserID, err
}

// liveSessionsJoined selects live sessions through their subject: the employee (alias e) or the
// sub-agent run (alias r).
func liveSessionsJoined(ctx context.Context, q DB) *gorm.DB {
	return q.Gorm(ctx).Table("at_agent_sessions a").Select("a.*").Joins("LEFT JOIN at_employees e ON e.id = a.employee_id").
		Joins("LEFT JOIN at_agent_runs r ON r.id = a.run_id").Where("a.state <> 'closed'")
}

// ThreadLiveSessions lists the live sessions of a thread's employees and the sessions project
// members opened in the thread.
func ThreadLiveSessions(ctx context.Context, q DB, threadID string) ([]AgentSession, error) {
	return find[AgentSession](liveSessionsJoined(ctx, q).Where("e.thread_id = ? OR a.thread_id = ?", threadID, threadID))
}

// ProjectLiveSessions lists the live sessions of a project.
func ProjectLiveSessions(ctx context.Context, q DB, projectID string) ([]AgentSession, error) {
	return find[AgentSession](liveSessionsJoined(ctx, q).Where("COALESCE(e.project_id, r.project_id) = ?", projectID))
}

// UserLiveSessions lists the live sessions of all of a user's projects.
func UserLiveSessions(ctx context.Context, q DB, userID string) ([]AgentSession, error) {
	return find[AgentSession](liveSessionsJoined(ctx, q).Joins("JOIN at_projects p ON p.id = COALESCE(e.project_id, r.project_id)").
		Where("p.user_id = ?", userID))
}

// NodeHasFeature reports whether the node's last hello listed the feature.
func NodeHasFeature(ctx context.Context, q DB, nodeID, feature string) (bool, error) {
	var n int64
	err := q.Gorm(ctx).Table("at_nodes").Where("id = ? AND last_hello->'features' @> jsonb_build_array(?::text)", nodeID, feature).Count(&n).Error
	return n > 0, err
}

// RecordContext stores the context a session used at its last turn end, and the window it was
// measured against (shared-members.md §5.3).
func RecordContext(ctx context.Context, tx *Tx, id string, used, max int) error {
	return openSession(ctx, tx, id).Updates(map[string]any{"context_used": used, "context_max": max}).Error
}

// CountTaskBrief counts a task brief that reached the session (clear_after_tasks).
func CountTaskBrief(ctx context.Context, tx *Tx, id string) error {
	return openSession(ctx, tx, id).Update("tasks_done", gorm.Expr("tasks_done + 1")).Error
}

// LastContextWindow is the context window the employee's latest session of this runtime reported
// (tokens; nil when none did): session.open's window_tokens (shared-members.md §5.1).
func LastContextWindow(ctx context.Context, q DB, employeeID, runtime string) (*int, error) {
	var max []int
	err := q.Gorm(ctx).Table("at_agent_sessions").Where("(employee_id = ? OR run_id = ?) AND runtime = ? AND context_max > 0", employeeID, employeeID, runtime).
		Order("opened_at DESC").Limit(1).Pluck("context_max", &max).Error
	if err != nil || len(max) == 0 {
		return nil, err
	}
	return &max[0], nil
}

// SetSessionDigest stores a session's live handoff digest (session.digest).
func SetSessionDigest(ctx context.Context, q DB, sessionID, digest string) error {
	return q.Gorm(ctx).Table("at_agent_sessions").Where("id = ?", sessionID).Update("digest", digest).Error
}

// LatestSessionDigest is the newest live handoff digest of the employee's sessions in the same
// working directory as its latest session (a member that changed threads starts without one);
// "" when there is none.
func LatestSessionDigest(ctx context.Context, q DB, employeeID string) (string, error) {
	var digests []string
	err := q.Gorm(ctx).Raw(`SELECT s.digest FROM at_agent_sessions s
		WHERE (s.employee_id = @id OR s.run_id = @id) AND s.digest <> ''
		AND s.cwd = (SELECT l.cwd FROM at_agent_sessions l WHERE l.employee_id = @id OR l.run_id = @id ORDER BY l.opened_at DESC LIMIT 1)
		ORDER BY s.opened_at DESC LIMIT 1`, sql.Named("id", employeeID)).Scan(&digests).Error
	if err != nil || len(digests) == 0 {
		return "", err
	}
	return digests[0], nil
}
