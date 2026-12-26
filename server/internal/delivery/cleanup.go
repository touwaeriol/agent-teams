package delivery

import (
	"context"
	"errors"
	"fmt"
	pathpkg "path"
	"slices"
	"strings"

	"gorm.io/gorm"

	protocol "github.com/touwaeriol/agent-teams/protocol"
	"github.com/touwaeriol/agent-teams/server/internal/core"
	"github.com/touwaeriol/agent-teams/server/internal/ghops"
	"github.com/touwaeriol/agent-teams/server/internal/msg"
	"github.com/touwaeriol/agent-teams/server/internal/nodegw"
	"github.com/touwaeriol/agent-teams/server/internal/orchestrator"
	"github.com/touwaeriol/agent-teams/server/internal/store"
)

// localSession reports whether t is a session whose employee works in a local folder (Spec.Local).
func localSession(ctx context.Context, q core.DB, t core.Thread) bool {
	if !t.Solo() {
		return false
	}
	lead, err := core.Lead(ctx, q, t.ID)
	return err == nil && lead.Spec.Local
}

// PurgeThread queues the removal of every checkout of a deleted thread, unpushed work
// included, and deletes the branches of the members that worked there after the transaction
// commits. Project members are not deleted with the thread.
func (e *Engine) PurgeThread(ctx context.Context, tx *core.Tx, t core.Thread) error {
	if err := e.queueCleanupTx(ctx, tx, t, false); err != nil {
		return err
	}
	emps, err := core.ThreadWorkers(ctx, tx, t.ID)
	if err != nil {
		return err
	}
	if err := e.purgeThreadDirs(ctx, tx, t, emps); err != nil {
		return err
	}
	branches, err := workBranches(ctx, tx, t) // the rows are gone with the thread after the commit
	if err != nil {
		return err
	}
	tx.AfterCommit(func(ctx context.Context) {
		always := func() (bool, error) { return true, nil }
		if err := e.deleteBranches(context.WithoutCancel(ctx), t, branches, always); err != nil {
			e.log.Warn("delete the branches of a deleted thread", "thread_id", t.ID, "err", err)
		}
	})
	return nil
}

// purgeThreadDirs removes projects/<pid>/threads/<no> (lead notes, members' checkouts,
// leftovers) on every node the thread used: the nodes it recorded, its lead's and the nodes of
// the members that worked there.
func (e *Engine) purgeThreadDirs(ctx context.Context, tx *core.Tx, t core.Thread, workers []core.Employee) error {
	ids := make([]string, 0, len(workers))
	for _, w := range workers {
		ids = append(ids, w.ID)
	}
	nodes, err := store.Strings(ctx, tx, `SELECT node_id FROM at_thread_nodes WHERE thread_id = $1
		UNION SELECT node_id FROM at_employees WHERE (thread_id = $1 OR id = ANY($2)) AND node_id IS NOT NULL`, t.ID, ids)
	if err != nil {
		return err
	}
	dir := fmt.Sprintf("projects/%s/threads/%d", t.ProjectID, t.No)
	for _, id := range nodes {
		body := protocol.GitPurge{JobID: protocol.JobID(core.NewID("g")), Path: dir}
		if _, err := e.gw.Enqueue(ctx, tx, id, nodegw.Command{Type: protocol.TypeGitPurge, Body: body}); err != nil {
			return err
		}
	}
	return nil
}

func (e *Engine) queueCleanupTx(ctx context.Context, tx *core.Tx, t core.Thread, keepUnpushed bool) error {
	var places []struct {
		NodeID string
		Paths  []string `gorm:"serializer:pgtext"`
	}
	err := tx.Gorm(ctx).Table("at_thread_nodes").Select("node_id, paths").Where("thread_id = ? AND cleaned_at IS NULL", t.ID).
		Find(&places).Error
	if err != nil {
		return err
	}
	p, err := e.orch.ProjectIn(ctx, tx, t.ProjectID)
	if err != nil {
		return err
	}
	for _, pl := range places {
		for shared, paths := range byShared(p, pl.Paths) {
			if err := e.cleanupNode(ctx, tx, t, pl.NodeID, shared, paths, keepUnpushed); err != nil {
				return err
			}
		}
	}
	return nil
}

// byShared groups checkout paths by the shared clone they belong to: a path ending in a
// repository's directory (owner__name) hangs off that repository's clone, anything else off the
// legacy single clone.
func byShared(p store.Project, paths []string) map[string][]string {
	dirs := map[string]string{}
	for _, r := range p.Repos {
		dirs[ghops.Dir(r.Repo)] = orchestrator.SharedDir(p.ID, r.Repo)
	}
	out := map[string][]string{}
	for _, path := range paths {
		shared, ok := dirs[pathpkg.Base(path)]
		if !ok {
			shared = orchestrator.LegacySharedDir(p.ID)
		}
		out[shared] = append(out[shared], path)
	}
	return out
}

func (e *Engine) cleanupNode(ctx context.Context, tx *core.Tx, t core.Thread, nodeID, shared string, paths []string, keepUnpushed bool) error {
	rel := make([]protocol.RelPath, len(paths))
	for i, p := range paths {
		rel[i] = protocol.RelPath(p)
	}
	body := protocol.GitCleanup{JobID: protocol.JobID(core.NewID("g")), Shared: protocol.RelPath(shared), Paths: rel,
		KeepUnpushed: keepUnpushed, DeleteLocalBranches: true}
	_, err := e.gw.Enqueue(ctx, tx, nodeID, nodegw.Command{Type: protocol.TypeGitCleanup, Body: body,
		Meta: map[string]any{"purpose": "cleanup", "thread_id": t.ID}})
	return err
}

// workBranches are the branches a thread's members and sub-agent runs (thread/<no>/agent/a<n>) worked on.
func workBranches(ctx context.Context, q core.DB, t core.Thread) ([]string, error) {
	emps, err := core.ThreadWorkers(ctx, q, t.ID)
	if err != nil {
		return nil, err
	}
	runs, err := core.ListAgentRuns(ctx, q, t.UserID, t.ID, core.RunFilter{})
	if err != nil {
		return nil, err
	}
	var out []string
	for _, m := range emps {
		if b := orchestrator.MemberBranch(t.No, m.Name); m.Tier == "member" && !slices.Contains(out, b) {
			out = append(out, b)
		}
	}
	for _, r := range runs {
		if r.Branch != "" {
			out = append(out, r.Branch)
		}
	}
	return out, nil
}

// deleteBranches deletes branches in every repository of the thread's project, going on after a failure
// (all are returned; a missing branch is none) for as long as next says so before each.
func (e *Engine) deleteBranches(ctx context.Context, t core.Thread, branches []string, next func() (bool, error)) error {
	_, repos, err := e.reposOf(ctx, t.ProjectID)
	if errors.Is(err, ghops.ErrNoRepo) {
		return nil
	}
	if err != nil {
		return err
	}
	var failed []error
	for _, repo := range repos {
		for _, branch := range branches {
			if ok, err := next(); err != nil || !ok {
				return errors.Join(append(failed, err)...)
			}
			if err := e.gh.DeleteRef(ctx, repo, branch); err != nil {
				failed = append(failed, fmt.Errorf("delete %s in %s: %w", branch, repo.Slug, err))
			}
		}
	}
	return errors.Join(failed...)
}

// cleaned records a cleanup result: the node is done, kept worktrees are reported.
func (e *Engine) cleaned(ctx context.Context, tx *core.Tx, node store.Node, meta map[string]any, r *protocol.GitResult) error {
	threadID := str(meta["thread_id"])
	if threadID == "" {
		return nil
	}
	if err := tx.Gorm(ctx).Table("at_thread_nodes").Where("thread_id = ? AND node_id = ?", threadID, node.ID).
		Update("cleaned_at", gorm.Expr("now()")).Error; err != nil {
		return err
	}
	if len(r.Kept) == 0 {
		return nil
	}
	t, err := core.ThreadByID(ctx, tx, threadID)
	if err != nil {
		return ignoreMissing(err)
	}
	var kept []string
	for _, k := range r.Kept {
		kept = append(kept, k.Path+"（"+k.Reason+"）")
	}
	return tx.EmitActivity(ctx, t.ProjectID, &t.ID, "platform",
		msg.T("节点 {node} 上保留了有未推送改动的工作目录：{dirs}", "node", node.Name, "dirs", strings.Join(kept, "、")))
}

// Purge removes a project's directory on every node it used (project deletion).
func (e *Engine) Purge(ctx context.Context, tx *core.Tx, projectID string) error {
	nodes, err := store.Strings(ctx, tx, `SELECT DISTINCT n.node_id FROM at_thread_nodes n JOIN at_threads t ON t.id = n.thread_id
		WHERE t.project_id = $1 UNION SELECT DISTINCT node_id FROM at_employees WHERE project_id = $1 AND node_id IS NOT NULL`,
		projectID)
	if err != nil {
		return err
	}
	for _, id := range nodes {
		body := protocol.GitPurge{JobID: protocol.JobID(core.NewID("g")), Path: "projects/" + projectID}
		if _, err := e.gw.Enqueue(ctx, tx, id, nodegw.Command{Type: protocol.TypeGitPurge, Body: body}); err != nil {
			return err
		}
	}
	return nil
}
