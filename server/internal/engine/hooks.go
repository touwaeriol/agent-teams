package engine

import (
	"context"
	"encoding/json"
	"errors"
	"strings"

	"github.com/touwaeriol/agent-teams/server/internal/browsers"
	"github.com/touwaeriol/agent-teams/server/internal/core"
	"github.com/touwaeriol/agent-teams/server/internal/orchestrator"
	"github.com/touwaeriol/agent-teams/server/internal/platform"
	"github.com/touwaeriol/agent-teams/server/internal/store"
	"github.com/touwaeriol/agent-teams/server/internal/userfs"
)

// Hooks implements platform.Hooks for the REST layer.
type Hooks struct{ e *Engine }

var _ platform.Hooks = (*Hooks)(nil)

// ProjectCreated delivers first_message to the (new) coordinator, which starts on the project's
// coordinator_pick.
func (h *Hooks) ProjectCreated(ctx context.Context, p store.Project, firstMessage string) error {
	if strings.TrimSpace(firstMessage) == "" {
		return nil
	}
	_, conv, err := h.e.Orch.EnsureCoordinator(ctx, p.UserID, p.ID)
	if err != nil {
		return err
	}
	_, err = h.e.Orch.PostUserMessage(ctx, p.UserID, conv, firstMessage, false, nil)
	return err
}

// CoordinatorPicked switches the project's coordinator to its new coordinator_pick.
func (h *Hooks) CoordinatorPicked(ctx context.Context, projectID string, pick store.AgentPick) error {
	return h.e.Orch.SetCoordinatorPick(ctx, projectID, pick)
}

// ProjectDeleting closes the project's sessions and purges its directories on the nodes.
func (h *Hooks) ProjectDeleting(ctx context.Context, _ string, projectID string) error {
	return h.e.Core.InTx(ctx, func(tx *core.Tx) error {
		if err := h.e.Orch.ProjectDeleting(ctx, tx, projectID); err != nil {
			return err
		}
		return h.e.Delivery.Purge(ctx, tx, projectID)
	})
}

// ProjectDeleted removes the deleted project's folder (projects/<pid>, its deliverable versions
// included) from the owner's shared folder; a failure is logged and retried by the sweep. Its browser's sign-ins go too.
func (h *Hooks) ProjectDeleted(ctx context.Context, userID, projectID string) {
	go h.e.Browsers.ProjectGone(projectID)
	if err := h.e.FS.RemoveProject(ctx, userID, projectID); err != nil {
		h.e.log.Warn("project folder not removed from the shared folder", "user_id", userID, "project_id", projectID, "err", err)
	}
}

// UserDeleting destroys the user's shared folder (in the background, from the volume as it stands
// now: the row goes with the user). Not having one is fine; one being switched on refuses the
// deletion (it would be left behind); other failures are logged.
func (h *Hooks) UserDeleting(ctx context.Context, userID string) error {
	if err := h.dropFolder(ctx, userID); err != nil {
		return err
	}
	return h.dropBrowsers(ctx, userID)
}

// dropBrowsers removes the sign-ins of the user's project browsers (their rows go with the user).
func (h *Hooks) dropBrowsers(ctx context.Context, userID string) error {
	projects, err := browsers.ProjectsOf(ctx, h.e.Core.Pool, userID)
	for _, id := range projects {
		go h.e.Browsers.ProjectGone(id)
	}
	return err
}

func (h *Hooks) dropFolder(ctx context.Context, userID string) error {
	if !h.e.FS.Enabled() {
		return nil
	}
	err := h.e.FS.Disable(ctx, userID)
	if errors.Is(err, userfs.ErrBusy) {
		return err
	}
	if err != nil && !userfs.IsNotFound(err) {
		h.e.log.Warn("shared folder of a deleted user not destroyed", "user_id", userID, "err", err)
	}
	return nil
}

// ProjectArchived pauses the project's going threads and closes every session it has.
func (h *Hooks) ProjectArchived(ctx context.Context, _ string, projectID string) error {
	return h.e.Core.InTx(ctx, func(tx *core.Tx) error { return h.e.Orch.ProjectArchived(ctx, tx, projectID) })
}

// UserCutOff closes every session of the user and cancels the questions they wait on.
func (h *Hooks) UserCutOff(ctx context.Context, userID string) error {
	return h.e.Core.InTx(ctx, func(tx *core.Tx) error {
		live, err := core.UserLiveSessions(ctx, tx, userID)
		if err != nil {
			return err
		}
		for _, s := range live {
			if err := h.e.Orch.CloseSession(ctx, tx, s, "employee_removed"); err != nil {
				return err
			}
		}
		var projects []string
		err = tx.Gorm(ctx).Raw(`UPDATE at_questions q SET status = 'cancelled', decided_by = 'system:user_cutoff', answered_at = now()
			FROM at_projects p WHERE p.id = q.project_id AND p.user_id = ? AND q.status = 'open'
			RETURNING q.project_id`, userID).Scan(&projects).Error
		for _, pid := range projects {
			tx.NotifyProjectWaiting(pid)
		}
		return err
	})
}

// NodeDeleting moves the node's employees off it (fresh sessions with a handoff on the next message).
func (h *Hooks) NodeDeleting(ctx context.Context, _ string, nodeID string) error {
	h.e.Gateway.Disconnect(ctx, nodeID, "node deleted")
	return h.e.Core.InTx(ctx, func(tx *core.Tx) error { return h.e.Orch.NodeRemoved(ctx, tx, nodeID) })
}

// NodeUpdated retries held sessions and queued sub-agent runs after a node's capacity or isolation changed.
func (h *Hooks) NodeUpdated(ctx context.Context, userID, _ string) {
	h.e.Orch.ReleaseHolds(ctx, userID)
	h.e.Runs.KickUser(ctx, userID)
}

// RolesSaved syncs the coordinator and lead models with the saved role templates and retries
// queued sub-agent runs (a role may have gained an agent that fits a node).
func (h *Hooks) RolesSaved(ctx context.Context, userID string) error {
	if err := h.e.Orch.RolesSaved(ctx, userID); err != nil {
		return err
	}
	h.e.Runs.KickUser(ctx, userID)
	return nil
}

// ProjectUpdated starts queued sub-agent runs a raised agent_runs_per_thread lets through.
func (h *Hooks) ProjectUpdated(ctx context.Context, projectID string) { h.e.Runs.Kick(ctx, projectID) }

// GitHubEvent forwards verified webhooks to delivery.
func (h *Hooks) GitHubEvent(ctx context.Context, event string, payload json.RawMessage) error {
	return h.e.Delivery.GitHubEvent(ctx, event, payload)
}

// SessionCreated opens the session's thread: its employee gets the first message once it starts.
func (h *Hooks) SessionCreated(ctx context.Context, p store.Project, s platform.SessionStart) (platform.SessionThread, error) {
	t, err := h.e.Orch.OpenSession(ctx, orchestrator.SessionRequest{UserID: p.UserID, ProjectID: p.ID, Title: s.Title,
		Message: s.Message, Role: s.Role, Runtime: s.Runtime, Model: s.Model, PermissionMode: s.PermissionMode, Effort: s.Effort, NodeID: s.NodeID, Branch: s.Branch, Repos: focusOf(s.Repos),
		Attachments: s.Attachments})
	return platform.SessionThread{ID: t.ID, No: t.No}, err
}

// SessionReposChanged checks out added repositories, drops removed ones and tells the employee.
func (h *Hooks) SessionReposChanged(ctx context.Context, projectID string, added []platform.SessionRepo, removed []string) error {
	return h.e.Orch.SessionReposChanged(ctx, projectID, focusOf(added), removed)
}

func focusOf(repos []platform.SessionRepo) []orchestrator.RepoFocus {
	out := make([]orchestrator.RepoFocus, len(repos))
	for i, r := range repos {
		out[i] = orchestrator.RepoFocus{Repo: r.Repo, Base: r.Branch}
	}
	return out
}
