package scheduler

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"strings"
	"time"

	"github.com/touwaeriol/agent-teams/server/internal/core"
	"github.com/touwaeriol/agent-teams/server/internal/orchestrator"
)

// ReleaseAfterFailedTurns is how many turns in a row a member's runtime ends with an error before
// its session is closed and its task goes back to the pool for another node (#115).
const ReleaseAfterFailedTurns = 2

// turnFailTTL bounds a session's failure streak and its "lead told" marks.
const turnFailTTL = time.Hour

// Texts of a failed turn: the lead's notes and the member's retry reminder.
const (
	turnFailNote    = "[Task %s · %s · 运行环境错误] 节点 %s · 模型 %s：%s"
	turnFailRelease = "[Task %s · %s · 已退回队列] 连续 %d 次运行环境错误，节点 %s 暂不调度模型 %s（30 分钟），任务换节点重新领取。"
	turnFailRetry   = "[平台提醒] 上一回合因运行环境错误中断，请继续任务 %s。"
)

// turnFailGenTTL keeps a session's told generation (genKey) well past its told marks.
const turnFailGenTTL = 24 * time.Hour

// TurnFailure is a turn the runtime ended with an error (the router's verdict): the error's text
// and where the session runs.
type TurnFailure struct {
	Text string
	orchestrator.SessionRuntime
}

func streakKey(sessionID string) string { return "turnfail:" + sessionID }

// genKey is the session's told generation: ClearTurnFailures moves it on, which drops every
// "lead told" mark of the streak at once (they expire with turnFailTTL).
func genKey(sessionID string) string { return "turnfail:gen:" + sessionID }

func toldKey(sessionID, gen, sig string) string {
	return "turnfail:told:" + sessionID + ":" + gen + ":" + sig
}

func signature(text string) string {
	sum := sha256.Sum256([]byte(text))
	return hex.EncodeToString(sum[:8])
}

// TurnFailed handles a member's turn that ended in a runtime error instead of TurnEnded: no nudge
// is counted, the lead hears of each kind of error once per session, the first failure gets a
// retry reminder and the ReleaseAfterFailedTurns-th in a row moves the task to another node.
// Skipped like TurnEnded while the member waits on purpose.
func (s *Scheduler) TurnFailed(ctx context.Context, tx *core.Tx, sc core.SessionContext, f TurnFailure) error {
	e := sc.Employee
	task, ok, err := s.runningTask(ctx, tx, sc)
	if err != nil || !ok {
		return err
	}
	if waiting, err := waitingOnPurpose(ctx, tx, e, task); err != nil || waiting {
		return err
	}
	n, err := s.orch.KV.Incr(ctx, streakKey(sc.Session.ID), turnFailTTL)
	if err != nil {
		return err
	}
	th, err := core.ThreadByID(ctx, tx, task.ConversationID)
	if err != nil {
		return err
	}
	if err := s.reportFailure(ctx, tx, th, task, sc, f); err != nil {
		return err
	}
	if n < ReleaseAfterFailedTurns {
		_, err := s.orch.Deliver(ctx, tx, e, orchestrator.Delivery{Text: fmt.Sprintf(turnFailRetry, task.ID), Kind: "system", Priority: "later"})
		return err
	}
	return s.releaseFailed(ctx, tx, th, task, sc, f, n)
}

// reportFailure tells the lead the error once per session and error text.
func (s *Scheduler) reportFailure(ctx context.Context, tx *core.Tx, th core.Thread, task core.Task, sc core.SessionContext, f TurnFailure) error {
	gen, _, err := s.orch.KV.Get(ctx, genKey(sc.Session.ID))
	if err != nil {
		return err
	}
	n, err := s.orch.KV.Incr(ctx, toldKey(sc.Session.ID, gen, signature(f.Text)), turnFailTTL)
	if err != nil || n > 1 {
		return err
	}
	return s.notifyLead(ctx, tx, th, fmt.Sprintf(turnFailNote, task.ID, sc.Employee.Name, cmp.Or(f.Node.Name, f.Node.ID), f.Model, clip(strings.TrimSpace(f.Text), 300)))
}

// releaseFailed keeps the model off the node (under nodepick's key), returns the task to the pool
// and closes the session. The task leaves the session first, and a closed session (unlike a
// crashed one) never reaches SessionLost, so the task is released once. The lead hears "back in
// the queue" only when it is: a task out of attempts failed and was reported by failOrRetry.
func (s *Scheduler) releaseFailed(ctx context.Context, tx *core.Tx, th core.Thread, task core.Task, sc core.SessionContext, f TurnFailure, n int64) error {
	if f.Node.ID != "" {
		if err := s.orch.MarkModelDown(ctx, f.Node.ID, f.PickModel); err != nil {
			return err
		}
	}
	who := sc.Employee.Name
	task, err := s.release(ctx, tx, task, who, fmt.Sprintf("%s 连续 %d 次运行环境错误", who, n))
	if err != nil {
		return err
	}
	if err := s.orch.CloseSession(ctx, tx, sc.Session, orchestrator.CloseRuntimeError); err != nil {
		return err
	}
	s.ClearTurnFailures(ctx, sc.Session.ID)
	if task.Status != "pending" {
		return nil
	}
	return s.notifyLead(ctx, tx, th, fmt.Sprintf(turnFailRelease, task.ID, who, n, cmp.Or(f.Node.Name, f.Node.ID), f.Model))
}

// ClearTurnFailures ends the session's failure streak (a turn that ended normally): the next error
// counts from one and is told to the lead again.
func (s *Scheduler) ClearTurnFailures(ctx context.Context, sessionID string) {
	err := s.orch.KV.Del(ctx, streakKey(sessionID))
	if err == nil {
		_, err = s.orch.KV.Incr(ctx, genKey(sessionID), turnFailGenTTL)
	}
	if err != nil {
		s.log.Warn("clear turn failures", "session_id", sessionID, "err", err)
	}
}
