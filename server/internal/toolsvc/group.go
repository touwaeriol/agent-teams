package toolsvc

import (
	"context"

	protocol "github.com/touwaeriol/agent-teams/protocol"

	"github.com/touwaeriol/agent-teams/server/internal/core"
	"github.com/touwaeriol/agent-teams/server/internal/delivery"
)

// Independent execution groups (#93 §3.1): members of one group do not reach each other while the
// group works, a failed candidate is pushed before it ends, and a cancelled one's push is recorded.

// groupWall refuses a member's message, subtask or review request to another member of a group
// they both work in (the lead is never walled off).
func (s *Service) groupWall(ctx context.Context, tx *core.Tx, t core.Thread, from core.Employee, to string) error {
	if from.Tier != "member" || to == "lead" || to == "" {
		return nil
	}
	g, err := core.SharedGroup(ctx, tx, t.ID, from.Name, to)
	if err != nil || g == "" {
		return err
	}
	return refuse("you and %s work independently in group %s: you cannot reach each other until the group's tasks end (write to the lead instead)", to, g)
}

// groupTaskWall refuses get_task on a task of the caller's group done by someone else.
func (s *Service) groupTaskWall(ctx context.Context, tx *core.Tx, t core.Thread, from core.Employee, task core.Task) error {
	if task.Group == "" || task.ClaimedBy == from.Name {
		return nil
	}
	return s.groupWall(ctx, tx, t, from, task.ClaimedBy)
}

// pushesFirst: complete_task pushes the member's branch first (a done code task; a failed group
// candidate too, so its commits reach the remote and are absorbed later).
func (s *Service) pushesFirst(ctx context.Context, t core.Thread, task core.Task, ok bool) bool {
	return (ok || core.GroupWork(task)) && !isReviewOnly(task) && s.orch.HasRepo(ctx, t.ProjectID)
}

// failedCandidate: the push was for a group candidate completed as failed; it ends failed even
// when the push fails (the commits stay in the worktree: a known residue).
func failedCandidate(meta map[string]any) bool {
	failed, _ := meta["failed"].(bool)
	return failed
}

// okOutcomes keeps the repositories whose push went through.
func okOutcomes(outcomes []delivery.PushOutcome) []delivery.PushOutcome {
	var out []delivery.PushOutcome
	for _, o := range outcomes {
		if o.OK {
			out = append(out, o)
		}
	}
	return out
}

// recordFor marks a push_branch of a member working on a candidate to record its result as the
// candidate's pushed.
func (s *Service) recordFor(ctx context.Context, tx *core.Tx, t core.Thread, e core.Employee, meta map[string]any) {
	if cur, err := core.CurrentTask(ctx, tx, t.ID, e.Name); err == nil && core.GroupWork(cur) {
		meta["record_task"] = cur.ID
	}
}

// recordPushed stores what a push made for a task's sake delivered as the task's pushed, once
// every repository reported (a candidate's autoPush, push_branch or cancel push).
func (s *Service) recordPushed(ctx context.Context, tx *core.Tx, meta map[string]any, r *protocol.GitResult) error {
	if str(meta["record_task"]) == "" {
		return nil
	}
	// lock the task first: the results of a multi-repository push arrive concurrently, and the
	// last one must see every other one committed
	task, err := core.LockTask(ctx, tx, str(meta["thread_id"]), str(meta["record_task"]))
	if err != nil {
		return ignoreMissing(err)
	}
	outcomes, done, err := s.pushOutcomes(ctx, tx, meta, r)
	if err != nil || !done {
		return err
	}
	pushed, _ := pushedRepos(okOutcomes(outcomes))
	if len(pushed) == 0 {
		return nil
	}
	for repo, sha := range task.Pushed {
		if _, ok := pushed[repo]; !ok {
			pushed[repo] = sha
		}
	}
	_, err = core.UpdateTask(ctx, tx, task, map[string]any{"pushed": pushed})
	return err
}
