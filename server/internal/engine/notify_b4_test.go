package engine_test

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/touwaeriol/agent-teams/server/internal/core"
	"github.com/touwaeriol/agent-teams/server/internal/notify"
	"github.com/touwaeriol/agent-teams/server/internal/orchapi"
)

// TestNotificationsJobWakesOnFeedPush: the built-in "notifications" job is registered and woken at
// once by fanout when AddFeed stores a milestone completion, pushing to the user stream and Web Push.
func TestNotificationsJobWakesOnFeedPush(t *testing.T) {
	w := newWorld(t, nil)
	tm := teamIn(t, w)
	sink := newWebPushSink(t)
	w.e.Notify.HTTP = sink.srv.Client()

	var jobList []orchapi.JobView
	tm.b.must(200, "GET", "/api/admin/jobs", nil, &jobList)
	if !slices.ContainsFunc(jobList, func(j orchapi.JobView) bool { return j.Name == "notifications" && j.Kind == "builtin" }) {
		t.Fatalf("notifications job missing from /api/admin/jobs: %+v", jobList)
	}

	tm.b.must(200, "POST", "/api/me/push-devices", map[string]any{
		"platform": "web", "device_name": "Chrome", "web_push": sink.subscription(),
	}, nil)

	owner := tm.ownerID(t)
	seen := len(tm.notes(t))
	tm.inTx(t, func(tx *core.Tx) error {
		now := time.Now()
		return core.AddFeed(tm.w.ctx, tx, core.NewFeed{
			UserID: owner, ProjectID: &tm.projectID, Kind: core.FeedMilestoneDone,
			Title: "首期闭环", Detail: "全部核心任务已合并", PushAt: &now,
		})
	})

	n := tm.nextNote(t, seen, notify.OpSend)
	if n.Kind != notify.KindMilestoneDone || n.Title != "p · 里程碑完成" ||
		n.URL != "/projects/"+tm.projectID+"/overview" || !strings.Contains(n.Body, "首期闭环") {
		t.Fatalf("milestone notification %+v", n)
	}
	eventually(t, "milestone web push delivered", func() bool {
		return strings.Join(sink.ops(), ",") == "send"
	})
}
