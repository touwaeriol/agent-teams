package orchapi

import (
	"context"

	"github.com/danielgtaylor/huma/v2"

	"github.com/touwaeriol/agent-teams/server/internal/core"
)

type meetingsInput struct {
	TID string `path:"tid" maxLength:"64"`
}

type meetingsOutput struct{ Body []core.MeetingView }

// registerMeetings: a thread's review meetings (#93 §6.2); the "meeting" event carries each change.
func (a *API) registerMeetings(api huma.API) {
	huma.Register(api, op("list-meetings", "GET", "/api/threads/{tid}/meetings", "tasks", summary("Review meetings of a thread")), a.listMeetings)
}

func (a *API) listMeetings(ctx context.Context, in *meetingsInput) (*meetingsOutput, error) {
	_, t, err := a.thread(ctx, in.TID)
	if err != nil {
		return nil, err
	}
	list, err := core.ThreadMeetings(ctx, a.e.Core.Pool, t.ID)
	out := make([]core.MeetingView, 0, len(list))
	for _, m := range list {
		if err != nil {
			break
		}
		var v core.MeetingView
		v, err = core.MeetingViewIn(ctx, a.e.Core.Pool, m, t.No)
		out = append(out, v)
	}
	return &meetingsOutput{Body: out}, err
}
