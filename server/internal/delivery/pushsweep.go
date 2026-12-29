package delivery

import (
	"context"
	"encoding/json"
	"time"

	protocol "github.com/touwaeriol/agent-teams/protocol"
	"github.com/touwaeriol/agent-teams/server/internal/core"
	"github.com/touwaeriol/agent-teams/server/internal/nodegw"
	"github.com/touwaeriol/agent-teams/server/internal/store"
)

// DefaultPushTimeout is how long a git.push may go without its git.result (stale git.push cleanup).
const DefaultPushTimeout = 35 * time.Minute

func (e *Engine) pushTimeout() time.Duration {
	if e.PushTimeout > 0 {
		return e.PushTimeout
	}
	return DefaultPushTimeout
}

// sweepStalePushes fails git.push commands that expired or never reported git.result within
// PushTimeout, releasing any waiting push_branch call.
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
