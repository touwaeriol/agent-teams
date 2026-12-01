package toolsvc

import (
	"context"
	"errors"

	"github.com/touwaeriol/agent-teams/server/internal/core"
)

// taskEndedNote is the answer a card gets when its task ends while it is still open.
const taskEndedNote = "任务已结束，卡片自动关闭"

// closeTaskCards closes the cards still open on a task that has ended (done, failed,
// cancelled): nobody acts on their answers any more, and an open card would keep the thread
// from wrapping up. A waiting call (ask_user, ask_lead) returns with the note; a permission
// request is denied so the turn goes on.
func (s *Service) closeTaskCards(ctx context.Context, tx *core.Tx, task core.Task) error {
	open, err := core.OpenTaskQuestions(ctx, tx, task.ConversationID, task.ID)
	if err != nil {
		return err
	}
	for _, q := range open {
		if err := s.closeTaskCard(ctx, tx, q); err != nil {
			return err
		}
	}
	return nil
}

func (s *Service) closeTaskCard(ctx context.Context, tx *core.Tx, q core.Question) error {
	err := s.endTaskCard(ctx, tx, q)
	if errors.Is(err, core.ErrConflict) {
		return nil // answered meanwhile (the user, the lead): nothing left to close
	}
	return err
}

// endTaskCard closes one card: a permission request is denied; a question is cancelled and its
// waiting call returns with the note (a server_git_access call fails: nothing was installed).
func (s *Service) endTaskCard(ctx context.Context, tx *core.Tx, q core.Question) error {
	if q.Kind == "approval" {
		if s.Reviews == nil {
			return nil
		}
		return s.Reviews.TaskEnded(ctx, tx, q, taskEndedNote)
	}
	note := taskEndedNote
	closed, err := core.CloseQuestion(ctx, tx, q, "cancelled", &note, "task:ended")
	if err != nil {
		return err
	}
	if err := tx.EmitQuestion(ctx, closed); err != nil {
		return err
	}
	if err := s.refreshThread(ctx, tx, closed.ThreadID); err != nil {
		return err
	}
	if serverGitRequest(closed) != nil {
		_, err := s.answerCall(ctx, tx, closed, note, "task:ended")
		return err
	}
	return s.releaseCall(ctx, tx, closed, note)
}

// CleanEndedTaskCards closes cards still open on tasks that have already ended (done, failed,
// cancelled), such as rows left open before task completion closed them automatically. Idempotent.
func (s *Service) CleanEndedTaskCards(ctx context.Context) {
	open, err := core.EndedTaskOpenQuestions(ctx, s.core.Pool)
	if err != nil {
		if ctx.Err() == nil {
			s.log.Warn("list open cards of ended tasks", "err", err)
		}
		return
	}
	cleaned := 0
	for _, q := range open {
		ok, err := s.cleanEndedTaskCard(ctx, q)
		if err != nil {
			if ctx.Err() == nil {
				s.log.Warn("clean ended task card", "conversation_id", q.ConversationID, "question_id", q.ID, "err", err)
			}
			continue
		}
		if ok {
			cleaned++
		}
	}
	if cleaned > 0 {
		s.log.Info("cleaned open cards of ended tasks", "cards", cleaned)
	}
}

func (s *Service) cleanEndedTaskCard(ctx context.Context, q core.Question) (bool, error) {
	closed := false
	err := s.core.InTx(ctx, func(tx *core.Tx) error {
		if q.ProjectID != nil && *q.ProjectID != "" {
			if err := core.LockProject(ctx, tx, *q.ProjectID); err != nil {
				return ignoreMissing(err)
			}
		}
		cur, err := core.LockQuestion(ctx, tx, q.ConversationID, q.ID)
		if err != nil || cur.Status != "open" || cur.TaskID == nil {
			return ignoreMissing(err)
		}
		task, err := core.TaskByID(ctx, tx, cur.ConversationID, *cur.TaskID)
		if err != nil || !task.Finished() {
			return ignoreMissing(err)
		}
		closed = true
		return s.closeTaskCard(ctx, tx, cur)
	})
	return closed && err == nil, err
}
