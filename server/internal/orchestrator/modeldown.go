package orchestrator

import (
	"cmp"
	"context"
	"errors"
	"time"

	"github.com/touwaeriol/agent-teams/server/internal/core"
	"github.com/touwaeriol/agent-teams/server/internal/store"
)

// ModelDownTTL is how long nodepick passes over a node for a model its runtime kept failing on
// (MarkModelDown: the node's account lost access to the model, #115).
const ModelDownTTL = 30 * time.Minute

// tightModelDown is nodeState.tight of a pair whose node failed the model lately: a soft
// avoidance, the node is still picked when no other usable pair is left.
const tightModelDown = "model_unavailable"

// CloseRuntimeError closes a member's session after turns its runtime kept ending with an error,
// so its task goes to another node (#115). On the wire it is node_move (wireCloseReason).
const CloseRuntimeError = "runtime_error"

// interruptedTTL bounds the "interrupted lately" mark (markInterrupted): an interrupt that cut
// no turn leaves it behind for at most this long.
const interruptedTTL = 2 * time.Minute

func modelDownKey(nodeID, model string) string { return "modeldown:" + nodeID + ":" + model }

func interruptedKey(sessionID string) string { return "interrupted:" + sessionID }

// MarkModelDown keeps new sessions of the model off the node for ModelDownTTL.
func (o *Orchestrator) MarkModelDown(ctx context.Context, nodeID, model string) error {
	return o.KV.Set(ctx, modelDownKey(nodeID, model), "1", ModelDownTTL)
}

// modelDown reports a MarkModelDown mark on the node and model (a kv error counts as none).
func (o *Orchestrator) modelDown(ctx context.Context, nodeID, model string) bool {
	_, ok, err := o.KV.Get(ctx, modelDownKey(nodeID, model))
	return err == nil && ok
}

// markInterrupted notes that the platform cut the session's turn: Claude ends such a turn with
// error_during_execution (its terminal_reason aborted_* never reaches the console), which must not
// count as a runtime error (TakeInterrupted).
func (o *Orchestrator) markInterrupted(ctx context.Context, sessionID string) {
	if err := o.KV.Set(ctx, interruptedKey(sessionID), "1", interruptedTTL); err != nil {
		o.log.Warn("mark interrupted", "session_id", sessionID, "err", err)
	}
}

// TakeInterrupted reports and clears the session's markInterrupted mark (one ended turn uses it).
func (o *Orchestrator) TakeInterrupted(ctx context.Context, sessionID string) bool {
	_, ok, err := o.KV.Get(ctx, interruptedKey(sessionID))
	if err != nil || !ok {
		return false
	}
	_ = o.KV.Del(ctx, interruptedKey(sessionID))
	return true
}

// SessionRuntime is where a session runs and on which model.
type SessionRuntime struct {
	Node store.Node
	// Model is shown to people: what the node resolved (Controls.Model), else PickModel.
	Model string
	// PickModel is nodepick's key for the model (pickModel; "" for a runtime's default): the one
	// MarkModelDown must use.
	PickModel string
}

// RuntimeOf is the SessionRuntime of a session (a node row gone leaves only Node.ID).
func (o *Orchestrator) RuntimeOf(ctx context.Context, q core.DB, sc core.SessionContext) (SessionRuntime, error) {
	var rt SessionRuntime
	p, err := o.project(ctx, q, sc.Employee.ProjectID)
	if err != nil {
		return rt, err
	}
	rt.PickModel = pickModel(sc.Employee, p)
	rt.Model = cmp.Or(sc.Session.Controls.Model, rt.PickModel)
	if sc.Session.NodeID == nil {
		return rt, nil
	}
	rt.Node, err = o.store.On(q).NodeByID(ctx, *sc.Session.NodeID)
	if errors.Is(err, store.ErrNotFound) {
		rt.Node.ID, err = *sc.Session.NodeID, nil
	}
	return rt, err
}
