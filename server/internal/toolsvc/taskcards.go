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
