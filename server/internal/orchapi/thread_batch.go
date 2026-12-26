package orchapi

import (
	"context"
	"errors"
	"log/slog"
	"net/http"

	"github.com/danielgtaylor/huma/v2"

	"github.com/touwaeriol/agent-teams/server/internal/httpapi"
)

type threadBatchInput struct {
	PID  string `path:"pid" maxLength:"64"`
	Body struct {
		Action string   `json:"action" enum:"complete,archive,unarchive,reopen,pin,unpin"`
		IDs    []string `json:"ids" minItems:"1" maxItems:"200" nullable:"false" doc:"Thread ids; repeated ones count once"`
	}
}

// ThreadRef names a thread.
type ThreadRef struct {
	ID string `json:"id"`
	No int    `json:"no"`
}

// SkippedThread is a thread a batch left as it was.
type SkippedThread struct {
	ID     string `json:"id"`
	No     int    `json:"no" doc:"0 when it is not a thread of the project"`
	Code   string `json:"code" doc:"The error code of the single action; unchanged = it was as asked already; not_found; internal"`
	Reason string `json:"reason" doc:"Why, in Chinese (also its translation key)"`
}

// ThreadBatchResult is what a batch did to each thread.
type ThreadBatchResult struct {
	Done    []ThreadRef     `json:"done" nullable:"false" doc:"The threads that changed, subthreads archived with their parent included: undoing takes the same ids"`
	Skipped []SkippedThread `json:"skipped" nullable:"false"`
}

type threadBatchOutput struct{ Body ThreadBatchResult }

func (a *API) registerThreadBatch(api huma.API) {
	huma.Register(api, op("batch-threads", "POST", "/api/projects/{pid}/threads/batch", "threads",
		summary("Do one action to several threads, each on its own: one refused does not stop the others; the coordinator is told once")), a.batchThreads)
}

func (a *API) batchThreads(ctx context.Context, in *threadBatchInput) (*threadBatchOutput, error) {
	u, p, err := a.project(ctx, in.PID)
	if err != nil {
		return nil, err
	}
	done, skipped, err := a.e.Orch.Batch(ctx, u.ID, p.ID, in.Body.Action, in.Body.IDs)
	if err != nil {
		return nil, fail(err, "没有这个任务")
	}
	out := ThreadBatchResult{Done: make([]ThreadRef, len(done)), Skipped: make([]SkippedThread, len(skipped))}
	for i, t := range done {
		out.Done[i] = ThreadRef{ID: t.ID, No: t.No}
	}
	for i, s := range skipped {
		e := skipReason(s.ID, s.Err)
		out.Skipped[i] = SkippedThread{ID: s.ID, No: s.No, Code: e.Code, Reason: e.Detail}
	}
	return &threadBatchOutput{Body: out}, nil
}

// skipReason is the error the single action would answer; one without a code of its own is logged.
func skipReason(id string, err error) *httpapi.APIError {
	var e *httpapi.APIError
	if errors.As(fail(err, "没有这个任务"), &e) {
		return e
	}
	slog.Error("batch thread", "thread_id", id, "err", err)
	errors.As(httpapi.Fail(http.StatusInternalServerError, "internal", "服务器出错了"), &e)
	return e
}
