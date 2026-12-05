package delivery

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"time"

	protocol "github.com/touwaeriol/agent-teams/protocol"
	"github.com/touwaeriol/agent-teams/server/internal/core"
	"github.com/touwaeriol/agent-teams/server/internal/ghops"
	"github.com/touwaeriol/agent-teams/server/internal/nodegw"
	"github.com/touwaeriol/agent-teams/server/internal/orchestrator"
	"github.com/touwaeriol/agent-teams/server/internal/store"
)

// Defaults for the CI fallback timeout and stale git.push cleanup.
const (
	DefaultCITimeout   = time.Hour
	DefaultPushTimeout = 35 * time.Minute
)

func (e *Engine) ciTimeout() time.Duration {
	if e.CITimeout > 0 {
		return e.CITimeout
	}
	return DefaultCITimeout
}

func (e *Engine) pushTimeout() time.Duration {
	if e.PushTimeout > 0 {
		return e.PushTimeout
	}
	return DefaultPushTimeout
}

func (e *Engine) effectiveCIRules(d core.Delivery) CIRules {
	r := RulesOf(d)
	if r.Timeout <= 0 {
		r.Timeout = e.ciTimeout()
	}
	return r
}

// projectRepoSlugs lists the repositories bound to a project, in project order.
func (e *Engine) projectRepoSlugs(ctx context.Context, projectID string) []string {
	p, err := e.orch.Project(ctx, projectID)
	if err != nil {
		return nil
	}
	out := make([]string, 0, len(p.Repos))
	for _, r := range p.Repos {
		if r.Repo != "" {
			out = append(out, r.Repo)
		}
	}
	return out
}

func (e *Engine) updateMerge(ctx context.Context, tx *core.Tx, id string, set map[string]any) (core.MergeEntry, error) {
	out := make(map[string]any, len(set)+1)
	for col, val := range set {
		out[col] = store.Param(val)
	}
	out["updated_at"] = e.now().UTC()
	if err := core.Changed(tx.Gorm(ctx).Table("at_merge_queue").Where("id = ?", id).Updates(out)); err != nil {
		return core.MergeEntry{}, err
	}
	return core.MergeByID(ctx, tx, id)
}

// HasThreadBranch reports whether any repository of the thread already has its thread branch cut.
func HasThreadBranch(ctx context.Context, q core.DB, threadID string) (bool, error) {
	rows, err := core.ThreadRepos(ctx, q, threadID)
	if err != nil {
		return false, err
	}
	return slices.ContainsFunc(rows, func(r core.ThreadRepo) bool { return r.BranchCreated }), nil
}

// sweepStalePushes fails git.push commands that expired or never reported git.result within
// PushTimeout, releasing any waiting complete_task / push_branch call.
func (e *Engine) sweepStalePushes(ctx context.Context) {
	cutoff := e.now().Add(-e.pushTimeout()).UTC()
	rows, err := store.Query(ctx, e.core.Pool, `SELECT node_id, COALESCE(body->>'job_id', ''), meta FROM at_node_commands
		WHERE type = $1 AND (status IN ('expired', 'superseded')
			OR (status IN ('pending', 'sent', 'acked') AND created_at <= $2))
		ORDER BY created_at LIMIT 100`,
		protocol.TypeGitPush, cutoff)
	if err != nil {
		e.log.Warn("sweep stale pushes", "err", err)
		return
	}
	type stalePush struct {
		nodeID, jobID string
		meta          map[string]any
	}
	var list []stalePush
	for rows.Next() {
		var sp stalePush
		var raw []byte
		if err := rows.Scan(&sp.nodeID, &sp.jobID, &raw); err == nil && sp.jobID != "" {
			_ = json.Unmarshal(raw, &sp.meta)
			list = append(list, sp)
		}
	}
	rows.Close()
	msg := "waiting for node git.push timed out; check that the node is online and retry"
	for _, sp := range list {
		res := protocol.GitResult{JobID: protocol.JobID(sp.jobID), Ok: false, Error: &msg}
		err := e.core.InTx(ctx, func(tx *core.Tx) error {
			if err := nodegw.FinishCommand(ctx, tx, sp.nodeID, protocol.TypeGitPush+":"+sp.jobID, false, &res); err != nil {
				return err
			}
			return e.PushDone(ctx, tx, sp.meta, &res)
		})
		if err != nil {
			e.log.Warn("fail stale push", "node_id", sp.nodeID, "job_id", sp.jobID, "err", err)
		}
	}
}

// isPermanentMergeErr reuses accept.go's permanent() for GitHub 4xx (excluding rate limits) and
// covers local repository configuration errors; all other errors (network, DB, 429, 5xx) retry.
func isPermanentMergeErr(err error) bool {
	return permanent(err) || errors.Is(err, orchestrator.ErrUnknownRepo) || errors.Is(err, ErrNoRepo) ||
		errors.Is(err, ErrBaseUnknown) || errors.Is(err, ghops.ErrEmptyRepo) || errors.Is(err, ghops.ErrUnsupported)
}
