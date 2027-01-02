package engine_test

import (
	"net/http"
	"strings"
	"testing"

	protocol "github.com/touwaeriol/agent-teams/protocol"
	"github.com/touwaeriol/agent-teams/server/internal/nodegw/nodetest"
	"github.com/touwaeriol/agent-teams/server/internal/store"
)

const unpreparedBrief = "做一个登录页，带表单校验"

// startUnprepared is a thread in o/r whose lead's first session.open and git.prepare are out, unanswered.
func startUnprepared(t *testing.T) (*runTeam, *fakeGitHub, string, *fakeAgent, protocol.GitPrepare) {
	t.Helper()
	gh, ghSrv := newFakeGitHub(t)
	w := newWorld(t, ghSrv)
	rt := &runTeam{w: w, b: w.signUp("unprepared@example.com")}
	var node nodeCreated
	rt.b.must(201, "POST", "/api/nodes", map[string]string{"name": "fake"}, &node)
	rt.b.must(200, "GET", "/api/roles", nil, nil)
	var conn struct{ ID string }
	rt.b.must(201, "POST", "/api/git/connections", map[string]string{"name": "gh", "token": "ghp_good"}, &conn)
	var project struct{ ID string }
	rt.b.must(201, "POST", "/api/projects", map[string]any{"name": "web", "repos": []map[string]any{{"repo": "o/r", "git_connection_id": conn.ID}}}, &project)
	rt.projectID = project.ID
	rt.n = w.connect(node.Token, nodetest.Options{Features: runFeatures})
	rt.b.must(201, "POST", "/api/projects/"+project.ID+"/threads", map[string]any{"title": "Login", "brief": unpreparedBrief}, &rt.thread)
	// As open_thread records an explicit base.
	if _, err := store.Exec(w.ctx, w.e.Core.Pool, `INSERT INTO at_thread_repos (thread_id, repo, base_branch) VALUES ($1, 'o/r', 'main') ON CONFLICT DO NOTHING`, rt.thread.ID); err != nil {
		t.Fatal(err)
	}
	lead, prep := rt.leadReopened(t, nil)
	return rt, gh, conn.ID, lead, prep
}

// leadReopened takes the lead's next session.open (checked by check) and its git.prepare.
func (rt *runTeam) leadReopened(t *testing.T, check func(protocol.SessionOpen)) (*fakeAgent, protocol.GitPrepare) {
	t.Helper()
	open, _ := waitOpen(t, rt.n, `"name":"lead-1"`)
	if check != nil {
		check(open)
	}
	ctx, cancel := rt.w.waitCtx()
	defer cancel()
	f, err := rt.n.Wait(ctx, protocol.TypeGitPrepare, nil)
	if err != nil {
		t.Fatal(err)
	}
	var p protocol.GitPrepare
	if err := f.Decode(&p); err != nil {
		t.Fatal(err)
	}
	return &fakeAgent{t: t, w: rt.w, node: rt.n, session: string(open.SessionID), gen: int(open.OpenGen)}, p
}

// spawnFails reports a session that could not start with reason, as SessionManager.openFailed does.
func spawnFails(a *fakeAgent, reason string) {
	a.t.Helper()
	a.event("error", func(ev *protocol.SessionEvent) {
		code := protocol.SessionEventCode("spawn_failed")
		ev.Code, ev.Message, ev.Fatal = &code, &reason, new(true)
	})
	gen := protocol.OpenGen(a.gen)
	a.send(protocol.TypeSessionState, protocol.SessionState{SessionID: protocol.SessionID(a.session), OpenGen: &gen, State: "crashed", Detail: &reason})
}

func prepareReason(p protocol.GitPrepare) string {
	return "prepare " + string(p.JobID) + " failed: start point not found"
}

// TestFailedPrepareToldOnce: a lead whose checkout cannot be prepared is one error in the thread,
// whichever of git.result and the session's failure comes first; the session is crashed and the
// lead broken. Failures that no git.result tells keep their errors.
func TestFailedPrepareToldOnce(t *testing.T) {
	for name, report := range map[string]func(a *fakeAgent, p protocol.GitPrepare){
		"result first":  func(a *fakeAgent, p protocol.GitPrepare) { baseMissing(a, p); spawnFails(a, prepareReason(p)) },
		"session first": func(a *fakeAgent, p protocol.GitPrepare) { spawnFails(a, prepareReason(p)); baseMissing(a, p) },
	} {
		t.Run(name, func(t *testing.T) {
			rt, _, _, lead, prep := startUnprepared(t)
			report(lead, prep)
			if errs := rt.threadErrors(t); len(errs) != 1 || !strings.Contains(errs[0], "准备 lead-1 的工作目录失败") {
				t.Fatalf("thread errors %q", errs)
			}
			rt.expectBroken(t, lead)
		})
	}
	for name, reason := range map[string]func(p protocol.GitPrepare) string{
		"cli": func(protocol.GitPrepare) string { return "claude exited with code 1" },
		"timeout": func(p protocol.GitPrepare) string {
			return "prepare " + string(p.JobID) + " failed: git job " + string(p.JobID) + " did not finish in time"
		},
	} {
		t.Run(name, func(t *testing.T) {
			rt, _, _, lead, prep := startUnprepared(t)
			spawnFails(lead, reason(prep))
			if errs := rt.threadErrors(t); len(errs) != 2 || !strings.Contains(errs[0], reason(prep)) {
				t.Fatalf("thread errors %q", errs)
			}
			rt.expectBroken(t, lead)
		})
	}
}

func (rt *runTeam) expectBroken(t *testing.T, lead *fakeAgent) {
	t.Helper()
	if s := sessionOf(t, rt.w, lead.session); s.State != "crashed" {
		t.Fatalf("session %s", s.State)
	}
	eventually(t, "lead broken", func() bool {
		var state string
		err := store.QueryRow(rt.w.ctx, rt.w.e.Core.Pool, `SELECT state FROM at_employee_status WHERE employee_id = $1`, sessionOf(t, rt.w, lead.session).EmployeeID).Scan(&state)
		return err == nil && state == "broken"
	})
}

// TestUnpreparedLeadRecovers: after the user gives the repository another start branch, a message or
// 继续 reopens the crashed lead from it, with the brief it never got (once) and what came after it.
func TestUnpreparedLeadRecovers(t *testing.T) {
	for name, c := range map[string]struct {
		again func(rt *runTeam)
		want  []string
	}{
		"message": {func(rt *runTeam) { rt.say(t, "继续吧") }, []string{unpreparedBrief, "继续吧"}},
		"resume":  {func(rt *runTeam) { rt.setStatus("paused"); rt.setStatus("running") }, []string{unpreparedBrief}},
	} {
		t.Run(name, func(t *testing.T) {
			rt, gh, conn, lead, prep := startUnprepared(t)
			if *prep.Base != "main" {
				t.Fatalf("first base %s", *prep.Base)
			}
			baseMissing(lead, prep)
			spawnFails(lead, prepareReason(prep))
			rt.say(t, "先试一次") // reopened while the branch is still missing: fails the same way
			lead, prep = rt.leadReopened(t, func(o protocol.SessionOpen) { wantInOrder(t, o, unpreparedBrief, "先试一次") })
			baseMissing(lead, prep)
			spawnFails(lead, prepareReason(prep))

			gh.setRef("develop", "sha-develop")
			rt.b.must(200, "PATCH", "/api/projects/"+rt.projectID, map[string]any{"repos": []map[string]any{{"repo": "o/r", "git_connection_id": conn, "base_branch": "develop"}}}, nil)
			c.again(rt)
			_, prep = rt.leadReopened(t, func(o protocol.SessionOpen) {
				if o.Resume != nil {
					t.Fatalf("resumes a conversation that never was: %+v", o.Resume)
				}
				wantInOrder(t, o, append([]string{unpreparedBrief, "先试一次"}, c.want[1:]...)...)
			})
			if *prep.Base != "develop" {
				t.Fatalf("reopened from %s", *prep.Base)
			}
		})
	}
}

func (rt *runTeam) say(t *testing.T, text string) {
	t.Helper()
	rt.b.must(202, "POST", "/api/conversations/"+rt.thread.ID+"/messages", map[string]any{"content": text}, nil)
}

func (rt *runTeam) setStatus(status string) {
	rt.b.must(200, "PATCH", "/api/threads/"+rt.thread.ID, map[string]any{"status": status}, nil)
}

// wantInOrder checks that the first message has each part once, in order.
func wantInOrder(t *testing.T, o protocol.SessionOpen, parts ...string) {
	t.Helper()
	if o.FirstMessage == nil {
		t.Fatal("opened without a first message")
	}
	text, at := o.FirstMessage.Text, -1
	for _, p := range parts {
		i := strings.Index(text, p)
		if i <= at || strings.Count(text, p) != 1 {
			t.Fatalf("want %q once and in order in:\n%s", parts, text)
		}
		at = i
	}
}

// TestOpenThreadChecksBase: open_thread and open_subthread refuse a base that the repository does not
// have (or any base in an empty one) and open nothing; one that cannot be looked up now passes.
func TestOpenThreadChecksBase(t *testing.T) {
	rt := startRunTeam(t)
	gh := rt.gh
	tm := &team{w: rt.w, b: rt.b, n: rt.n, projectID: rt.projectID, thread: rt.thread, lead: rt.lead}
	_, coord := projectChat(t, tm, tm.coordinatorConv(t), map[string]any{"content": "开个任务"})
	threads := func() int { return tm.count(t, `SELECT count(*) FROM at_threads WHERE project_id = $1`, rt.projectID) }
	args := func(repo, base string) map[string]any {
		return map[string]any{"title": "T", "brief": "b", "repos": []map[string]string{{"repo": repo, "base": base}}}
	}
	refused := func(a *fakeAgent, tool string, in map[string]any, parts ...string) {
		t.Helper()
		before := threads()
		res := a.call(tool, in)
		if res.Ok || !containsAll(text(res), parts) || threads() != before {
			t.Fatalf("%s %v: ok %v %q, %d threads (were %d)", tool, in, res.Ok, text(res), threads(), before)
		}
	}
	for tool, a := range map[string]*fakeAgent{"open_thread": coord, "open_subthread": rt.lead} {
		refused(a, tool, args("o/r", "nope"), `"nope" does not exist`, "o/r")
		refused(a, tool, args("o/other", "nope"), "项目没有绑定这个仓库")
		a.mustCall(tool, args("O/R", " main "))
		a.mustCall(tool, map[string]any{"title": "T", "brief": "b", "repos": []map[string]string{{"repo": "o/r"}}})
	}
	answer := func(status int, message string) {
		gh.mu.Lock()
		defer gh.mu.Unlock()
		gh.intercept = func(w http.ResponseWriter, r *http.Request) bool {
			if !strings.Contains(r.URL.Path, "/git/ref/heads/") {
				return false
			}
			write(w, status, map[string]string{"message": message})
			return true
		}
	}
	answer(409, "Git Repository is empty.")
	refused(coord, "open_thread", args("o/r", "main"), "o/r is empty", "no branch")
	answer(502, "Bad Gateway")
	coord.mustCall("open_thread", args("o/r", "main"))
}

// TestEmptyRepoBaseNotRecorded: GitHub names a default branch for a repository nobody pushed to;
// it is not recorded as the start branch until it exists.
func TestEmptyRepoBaseNotRecorded(t *testing.T) {
	for status, message := range map[int]string{409: "Git Repository is empty.", 404: "Not Found"} {
		rt := startRunTeam(t)
		rt.w.e.Orch.WarmProject(rt.w.ctx, rt.projectID)
		tm := &team{w: rt.w}
		// Bound before base branches were stored, and not in the default branch cache.
		tm.exec(t, `UPDATE at_project_repos SET base_branch = '', repo = 'o/empty' WHERE project_id = $1`, rt.projectID)
		rt.gh.mu.Lock()
		rt.gh.intercept = func(w http.ResponseWriter, r *http.Request) bool {
			if !strings.Contains(r.URL.Path, "/git/ref/heads/") {
				return false
			}
			write(w, status, map[string]string{"message": message})
			return true
		}
		rt.gh.mu.Unlock()
		rt.w.e.Orch.WarmProject(rt.w.ctx, rt.projectID)
		if n := tm.count(t, `SELECT count(*) FROM at_project_repos WHERE project_id = $1 AND base_branch = ''`, rt.projectID); n != 1 {
			t.Fatalf("%d: recorded a branch that does not exist", status)
		}
	}
}
