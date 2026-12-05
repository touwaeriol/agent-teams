package orchapi

import (
	"context"
	"strings"

	"github.com/danielgtaylor/huma/v2"

	"github.com/touwaeriol/agent-teams/server/internal/core"
)

type tasksInput struct {
	TID    string `path:"tid" maxLength:"64"`
	Status string `query:"status" doc:"Comma separated statuses"`
	Main   string `query:"main" doc:"Plan step id"`
}

type tasksOutput struct{ Body []core.TaskView }

func (a *API) registerTasks(api huma.API) {
	huma.Register(api, op("list-tasks", "GET", "/api/threads/{tid}/tasks", "tasks", summary("The tasks of a thread from before sub-agents (read only)")), a.listTasks)
}

func (a *API) listTasks(ctx context.Context, in *tasksInput) (*tasksOutput, error) {
	_, t, err := a.thread(ctx, in.TID)
	if err != nil {
		return nil, err
	}
	f := core.TaskFilter{MainID: in.Main}
	if in.Status != "" {
		f.Status = strings.Split(in.Status, ",")
	}
	tasks, err := core.ThreadTasks(ctx, a.e.Core.Pool, t.ID, f)
	out := make([]core.TaskView, 0, len(tasks))
	for _, task := range tasks {
		out = append(out, core.TaskViewOf(task, t.No))
	}
	return &tasksOutput{Body: out}, err
}
