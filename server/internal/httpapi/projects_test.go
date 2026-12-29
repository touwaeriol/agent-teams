package httpapi

import (
	"context"
	"strings"
	"testing"

	"github.com/touwaeriol/agent-teams/server/internal/auth"
	"github.com/touwaeriol/agent-teams/server/internal/store"
)

func TestProjectsCRUD(t *testing.T) {
	h := newHarness(t)
	c, _ := h.signUp("a@example.com")
	other, _ := h.signUp("b@example.com")
	var p ProjectView
	c.must(201, "POST", "/api/projects", map[string]any{"name": " Alpha ", "description": "first"}, &p)
	if p.Name != "Alpha" || p.WorkMode != "worktree" || p.MergePolicy != "pr" || len(p.Repos) != 0 {
		t.Fatalf("created %+v", p)
	}
	if !p.Delivery.Gates.Review || p.Delivery.MergeMethod != "squash" || p.Delivery.CI.TimeoutS != 3600 || !p.Delivery.NotifyOnAsk {
		t.Fatalf("delivery defaults %+v", p.Delivery)
	}
	if r := c.do("POST", "/api/projects", map[string]any{"name": "Alpha"}); r.Status != 409 {
		t.Fatalf("duplicate = %d", r.Status)
	}
	if r := c.do("POST", "/api/projects", map[string]any{"name": "  "}); r.Status != 422 {
		t.Fatalf("empty name = %d", r.Status)
	}
	c.must(201, "POST", "/api/projects", map[string]any{"name": "Beta"}, nil)
	var updated ProjectView
	c.must(200, "PATCH", "/api/projects/"+p.ID, map[string]any{"pinned": true, "name": "Alpha 2", "work_mode": "clone",
		"delivery": map[string]any{"merge_method": "rebase"}}, &updated)
	if !updated.Pinned || updated.Name != "Alpha 2" || updated.WorkMode != "clone" {
		t.Fatalf("updated %+v", updated)
	}
	if updated.Delivery.MergeMethod != "rebase" || !updated.Delivery.Gates.Review {
		t.Fatalf("delivery patch %+v", updated.Delivery)
	}
	var list []ProjectView
	c.must(200, "GET", "/api/projects", nil, &list)
	if len(list) != 2 || list[0].ID != p.ID {
		t.Fatalf("pinned first: %+v", list)
	}
	c.must(200, "GET", "/api/projects?q=bet", nil, &list)
	if len(list) != 1 || list[0].Name != "Beta" {
		t.Fatalf("search %+v", list)
	}
	if r := other.do("GET", "/api/projects/"+p.ID, nil); r.Status != 404 {
		t.Fatalf("other user's project = %d", r.Status)
	}
	if r := other.do("DELETE", "/api/projects/"+p.ID, nil); r.Status != 404 {
		t.Fatalf("other user delete = %d", r.Status)
	}
	c.must(204, "DELETE", "/api/projects/"+p.ID, nil, nil)
	if r := c.do("GET", "/api/projects/"+p.ID, nil); r.Status != 404 {
		t.Fatalf("deleted = %d", r.Status)
	}
	// Older clients (2.2.3 and before): a new project's merge_policy is ignored; changing it is refused as a whole.
	c.must(201, "POST", "/api/projects", map[string]any{"name": "Gamma", "merge_policy": "auto"}, &p)
	if p.MergePolicy != "pr" {
		t.Fatalf("merge_policy %q", p.MergePolicy)
	}
	if r := c.do("PATCH", "/api/projects/"+p.ID, map[string]any{"merge_policy": "manual", "name": "Delta"}); r.Status != 422 || !strings.Contains(string(r.Body), "流程图的最后一步") {
		t.Fatalf("patched merge_policy = %d %s", r.Status, r.Body)
	}
	c.must(200, "GET", "/api/projects/"+p.ID, nil, &p)
	if p.Name != "Gamma" || p.MergePolicy != "pr" {
		t.Fatalf("a refused request changed %+v", p)
	}
	if !h.events.has("user:") {
		t.Fatal("no project events published")
	}
}

// TestProjectGatesAndCIIgnored: nothing reads a project's gates and ci any more. Older clients may still send them,
// for a project and in the admin default: accepted, without effect, and what is stored stays, also when other
// settings are saved (2.2.4 reads it after a rollback).
func TestProjectGatesAndCIIgnored(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	c, _ := h.signUp("a@example.com")
	const kept = `{"ci": {"mode": "background", "required": ["verify"], "appear_timeout_s": 5, "timeout_s": 60, "on_missing": "fail"}, "gates": {"review": false, "decision": true, "merge_queue": false}}`
	exec := func(query string) {
		t.Helper()
		if _, err := store.Exec(ctx, h.db.Pool, query); err != nil {
			t.Fatal(err)
		}
	}
	unchanged := func(col, from string) {
		t.Helper()
		var same bool
		if err := store.QueryRow(ctx, h.db.Pool, `SELECT jsonb_contains(`+col+`, $1::jsonb) FROM `+from, kept).Scan(&same); err != nil || !same {
			t.Fatalf("%s of %s changed (%v)", col, from, err)
		}
	}
	sent := map[string]any{"mode": "off", "required": []string{}, "appear_timeout_s": 1, "timeout_s": 1, "on_missing": "pass"}
	gates := map[string]any{"review": true, "decision": false, "merge_queue": true}
	var p ProjectView
	c.must(201, "POST", "/api/projects", map[string]any{"name": "New", "delivery": map[string]any{"ci": sent, "gates": gates}}, &p)
	if p.Delivery.CI.Mode != "checks" || p.Delivery.CI.TimeoutS != 3600 {
		t.Fatalf("created %+v", p.Delivery)
	}
	exec(`UPDATE at_projects SET delivery = '` + kept + `'`)
	for _, patch := range []map[string]any{{"ci": sent, "gates": gates}, {"merge_method": "merge"}} {
		c.must(200, "PATCH", "/api/projects/"+p.ID, map[string]any{"delivery": patch}, &p)
		unchanged("delivery", "at_projects")
	}
	if p.Delivery.MergeMethod != "merge" || p.Delivery.CI.Mode != "background" || p.Delivery.CI.Required == nil {
		t.Fatalf("%+v", p.Delivery)
	}

	exec(`INSERT INTO at_settings (key, value) VALUES ('delivery_default', '` + kept + `')`)
	var s AdminSettings
	c.must(200, "GET", "/api/admin/settings", nil, &s)
	s.DeliveryDefault.CI, s.DeliveryDefault.Gates = CISettings{Required: []string{}, OnMissing: "pass"}, Gates{} // without a mode too
	s.DeliveryDefault.MergeMethod = "rebase"
	c.must(200, "PUT", "/api/admin/settings", s, &s)
	unchanged("value", "at_settings WHERE key = 'delivery_default'")
	if s.DeliveryDefault.MergeMethod != "rebase" {
		t.Fatalf("%+v", s.DeliveryDefault)
	}
}

func TestProjectWithRepoAndConnection(t *testing.T) {
	h := newHarness(t)
	c, _ := h.signUp("a@example.com")
	var conn GitConnectionView
	c.must(201, "POST", "/api/git/connections", map[string]string{"token": "ghp_good"}, &conn)
	if conn.Login != "octo" || conn.Name != "GitHub · octo" || conn.Kind != "token" {
		t.Fatalf("connection %+v", conn)
	}
	if r := c.do("POST", "/api/projects", map[string]any{"name": "R", "repos": []map[string]any{{"repo": "o/r"}}}); r.Status != 422 {
		t.Fatalf("repo without connection = %d", r.Status)
	}
	var p ProjectView
	c.must(201, "POST", "/api/projects", map[string]any{"name": "R", "repos": []map[string]any{
		{"repo": "https://github.com/o/r.git", "git_connection_id": conn.ID}}}, &p)
	if len(p.Repos) != 1 || p.Repos[0].Repo != "o/r" || *p.Repos[0].GitConnectionID != conn.ID {
		t.Fatalf("repos %+v", p.Repos)
	}
	if r := c.do("PATCH", "/api/projects/"+p.ID, map[string]any{"repos": []map[string]any{{"repo": "o/missing", "git_connection_id": conn.ID}}}); r.Status != 422 {
		t.Fatalf("missing repo = %d %s", r.Status, r.Body)
	}
	if r := c.do("PATCH", "/api/projects/"+p.ID, map[string]any{"repos": []map[string]any{
		{"repo": "o/r", "git_connection_id": conn.ID}, {"repo": "O/R", "git_connection_id": conn.ID}}}); r.Status != 422 {
		t.Fatalf("duplicate repo = %d %s", r.Status, r.Body)
	}
	c.must(200, "PATCH", "/api/projects/"+p.ID, map[string]any{"name": "R2", "repos": []map[string]any{
		{"repo": "o/web", "git_connection_id": conn.ID}, {"repo": "o/r", "git_connection_id": conn.ID}}}, &p)
	if p.Name != "R2" || len(p.Repos) != 2 || p.Repos[0].Repo != "o/web" || p.Repos[1].Repo != "o/r" {
		t.Fatalf("reordered repos %+v", p)
	}
	c.must(200, "PATCH", "/api/projects/"+p.ID, map[string]any{"description": "kept"}, &p)
	if len(p.Repos) != 2 {
		t.Fatalf("PATCH without repos changed them: %+v", p.Repos)
	}
	c.must(200, "PATCH", "/api/projects/"+p.ID, map[string]any{"repos": []map[string]any{}}, &p)
	if len(p.Repos) != 0 {
		t.Fatalf("unbind all %+v", p.Repos)
	}
}

// TestProjectRepoBaseBranch: adding a repository stores the branch threads start from (its
// default branch unless one is given); a branch that does not exist or an empty repository is
// refused when the repository is added, and the base can be changed later.
func TestProjectRepoBaseBranch(t *testing.T) {
	h := newHarness(t)
	c, _ := h.signUp("a@example.com")
	var conn GitConnectionView
	c.must(201, "POST", "/api/git/connections", map[string]string{"token": "ghp_good"}, &conn)
	var p ProjectView
	c.must(201, "POST", "/api/projects", map[string]any{"name": "R", "repos": []map[string]any{
		{"repo": "o/r", "git_connection_id": conn.ID}, {"repo": "o/web", "git_connection_id": conn.ID, "base_branch": "dev"}}}, &p)
	if p.Repos[0].BaseBranch != "main" || p.Repos[1].BaseBranch != "dev" {
		t.Fatalf("bases %+v", p.Repos)
	}
	r := c.do("PATCH", "/api/projects/"+p.ID, map[string]any{"repos": []map[string]any{{"repo": "o/r", "git_connection_id": conn.ID, "base_branch": "develop"}}})
	if r.Status != 422 || !strings.Contains(string(r.Body), "没有分支 develop") {
		t.Fatalf("missing branch = %d %s", r.Status, r.Body)
	}
	r = c.do("PATCH", "/api/projects/"+p.ID, map[string]any{"repos": []map[string]any{{"repo": "o/empty", "git_connection_id": conn.ID}}})
	if r.Status != 422 || !strings.Contains(string(r.Body), "是空的") {
		t.Fatalf("empty repo = %d %s", r.Status, r.Body)
	}
	c.must(200, "PATCH", "/api/projects/"+p.ID, map[string]any{"repos": []map[string]any{
		{"repo": "o/r", "git_connection_id": conn.ID, "base_branch": "feature/x"}, {"repo": "o/web", "git_connection_id": conn.ID}}}, &p)
	if p.Repos[0].BaseBranch != "feature/x" || p.Repos[1].BaseBranch != "dev" {
		t.Fatalf("changed bases %+v", p.Repos)
	}
}

// TestAutoApproveAnyNode: "全部放行" no longer needs an isolated node.
func TestAutoApproveAnyNode(t *testing.T) {
	h := newHarness(t)
	c, _ := h.signUp("a@example.com")
	var p ProjectView
	c.must(201, "POST", "/api/projects", map[string]any{"name": "A"}, &p)
	c.must(201, "POST", "/api/nodes", map[string]string{"name": "box"}, nil)
	c.must(200, "PATCH", "/api/projects/"+p.ID, map[string]any{"auto_approve": true}, &p)
	if !p.AutoApprove {
		t.Fatal("auto_approve not saved")
	}
}

// TestUserMemory: my own memory is mine alone (another user sees an empty list), keeps its index
// like a project's and takes a type.
func TestUserMemory(t *testing.T) {
	h := newHarness(t)
	c, me := h.signUp("a@example.com")
	other, _ := h.signUp("b@example.com")
	var f struct {
		Name, Type, Content string
	}
	c.must(200, "PUT", "/api/me/memory/style", map[string]string{"description": "写作风格", "type": "feedback", "content": "简洁"}, &f)
	if f.Name != "style.md" || f.Type != "feedback" {
		t.Fatalf("file %+v", f)
	}
	if !h.events.has("user:" + me.ID + ":memory") {
		t.Fatal("my memory pages not refreshed")
	}
	c.must(200, "GET", "/api/me/memory/MEMORY.md", nil, &f)
	if !strings.HasPrefix(f.Content, "# 用户记忆\n") || !strings.Contains(f.Content, "- [style.md](style.md) — 写作风格") {
		t.Fatalf("index %q", f.Content)
	}
	var list []struct{ Name string }
	other.must(200, "GET", "/api/me/memory", nil, &list)
	if len(list) != 0 {
		t.Fatalf("another user's memory %+v", list)
	}
	if r := other.do("GET", "/api/me/memory/style.md", nil); r.Status != 404 {
		t.Fatalf("another user reads it: %d", r.Status)
	}
	c.must(204, "DELETE", "/api/me/memory/style.md", nil, nil)
	c.must(200, "GET", "/api/me/memory", nil, &list)
	if len(list) != 1 || list[0].Name != "MEMORY.md" {
		t.Fatalf("after delete %+v", list)
	}
}

// TestMemory: memory files are the owner's only; a topic file keeps its line in MEMORY.md,
// deleting it drops the line; MEMORY.md cannot be deleted; bad names and missing descriptions are 422.
func TestMemory(t *testing.T) {
	h := newHarness(t)
	c, _ := h.signUp("a@example.com")
	other, _ := h.signUp("b@example.com")
	var p ProjectView
	c.must(201, "POST", "/api/projects", map[string]any{"name": "A"}, &p)
	base := "/api/projects/" + p.ID + "/memory"
	var f struct {
		Name      string `json:"name"`
		Content   string `json:"content"`
		UpdatedBy string `json:"updated_by"`
	}
	c.must(200, "PUT", base+"/testing", map[string]string{"description": "怎么跑测试", "content": "make test"}, &f)
	if f.Name != "testing.md" || f.Content != "make test" {
		t.Fatalf("file %+v", f)
	}
	c.must(200, "GET", base+"/MEMORY.md", nil, &f)
	if !strings.Contains(f.Content, "- [testing.md](testing.md) — 怎么跑测试") {
		t.Fatalf("index %q", f.Content)
	}
	c.must(200, "PUT", base+"/MEMORY.md", map[string]string{"content": f.Content + "- 用 pnpm\n"}, &f)
	for _, path := range []string{base, base + "/MEMORY.md"} {
		if r := other.do("GET", path, nil); r.Status != 404 {
			t.Fatalf("other user %s = %d", path, r.Status)
		}
	}
	if r := other.do("PUT", base+"/x.md", map[string]string{"description": "x", "content": "x"}); r.Status != 404 {
		t.Fatalf("other user put = %d", r.Status)
	}
	var list []struct {
		Name string
		Size int
	}
	c.must(200, "GET", base, nil, &list)
	if len(list) != 2 || list[0].Name != "MEMORY.md" || list[1].Name != "testing.md" || list[1].Size != 9 {
		t.Fatalf("list %+v", list)
	}
	for _, bad := range []struct{ name, desc string }{{"bad$name", "d"}, {"notes", ""}} {
		if r := c.do("PUT", base+"/"+bad.name, map[string]string{"description": bad.desc, "content": "x"}); r.Status != 422 {
			t.Fatalf("put %s = %d", bad.name, r.Status)
		}
	}
	if r := c.do("DELETE", base+"/MEMORY.md", nil); r.Status != 422 {
		t.Fatalf("delete MEMORY.md = %d", r.Status)
	}
	c.must(204, "DELETE", base+"/testing.md", nil, nil)
	c.must(200, "GET", base+"/MEMORY.md", nil, &f)
	if strings.Contains(f.Content, "testing.md") || !strings.Contains(f.Content, "- 用 pnpm") || f.UpdatedBy != "user" {
		t.Fatalf("index after delete %+v", f)
	}
	if r := c.do("GET", base+"/testing.md", nil); r.Status != 404 {
		t.Fatalf("deleted file = %d", r.Status)
	}
	if !h.events.has("project:" + p.ID + ":memory") {
		t.Fatal("memory event missing")
	}
}

func TestPATIsSealedWithV1Format(t *testing.T) {
	h := newHarness(t)
	c, u := h.signUp("a@example.com")
	var conn GitConnectionView
	c.must(201, "POST", "/api/git/connections", map[string]string{"token": "ghp_good", "name": "mine"}, &conn)
	sealed, err := h.db.ConnectionSecret(context.Background(), u.ID, conn.ID)
	if err != nil {
		t.Fatal(err)
	}
	plain, err := auth.NewSecretBox(testSecret).Open(sealed)
	if err != nil || plain != "ghp_good" {
		t.Fatalf("sealed value %q %v", plain, err)
	}
	if r := c.do("POST", "/api/git/connections", map[string]string{"token": "bad"}); r.Status != 422 {
		t.Fatalf("bad token = %d", r.Status)
	}
	if r := c.do("POST", "/api/git/connections", map[string]string{"token": "ghp_good", "name": "mine"}); r.Status != 409 {
		t.Fatalf("duplicate name = %d", r.Status)
	}
}

// TestProjectOrder (#88): new projects come first, only PUT /api/projects/order moves them, and
// activity (updated_at, settings, pinning) never does.
func TestProjectOrder(t *testing.T) {
	h := newHarness(t)
	c, _ := h.signUp("a@example.com")
	other, _ := h.signUp("b@example.com")
	ids := map[string]string{}
	for _, name := range []string{"A", "B", "C", "D"} {
		var p ProjectView
		c.must(201, "POST", "/api/projects", map[string]any{"name": name}, &p)
		ids[name] = p.ID
	}
	order := func() string {
		var list []ProjectView
		c.must(200, "GET", "/api/projects", nil, &list)
		names := make([]string, len(list))
		for i, p := range list {
			names[i] = p.Name
		}
		return strings.Join(names, "")
	}
	if got := order(); got != "DCBA" {
		t.Fatalf("new first: %s", got)
	}
	// Reorder a group (B, D) among themselves: they swap slots, A and C keep theirs.
	c.must(204, "PUT", "/api/projects/order", map[string]any{"ids": []string{ids["B"], ids["D"]}}, nil)
	if got := order(); got != "BCDA" {
		t.Fatalf("after partial reorder: %s", got)
	}
	c.must(204, "PUT", "/api/projects/order", map[string]any{"ids": []string{ids["A"], ids["B"], ids["C"], ids["D"]}}, nil)
	if got := order(); got != "ABCD" {
		t.Fatalf("after full reorder: %s", got)
	}
	// Activity: updated_at moves, settings change, pin and unpin; the order stays.
	ctx := context.Background()
	if _, err := store.Exec(ctx, h.db.Pool, `UPDATE at_projects SET updated_at = now() + interval '1 hour' WHERE id = $1`, ids["D"]); err != nil {
		t.Fatal(err)
	}
	c.must(200, "PATCH", "/api/projects/"+ids["C"], map[string]any{"description": "busy", "auto_resume": true}, nil)
	c.must(200, "PATCH", "/api/projects/"+ids["B"], map[string]any{"pinned": true}, nil)
	if got := order(); got != "BACD" {
		t.Fatalf("pinned first, rest kept: %s", got)
	}
	c.must(200, "PATCH", "/api/projects/"+ids["B"], map[string]any{"pinned": false}, nil)
	if got := order(); got != "ABCD" {
		t.Fatalf("after activity: %s", got)
	}
	var e ProjectView
	c.must(201, "POST", "/api/projects", map[string]any{"name": "E"}, &e)
	if got := order(); got != "EABCD" {
		t.Fatalf("new project first: %s", got)
	}
	// Refused: another user's project, an unknown id, an archived project, no ids.
	var theirs ProjectView
	other.must(201, "POST", "/api/projects", map[string]any{"name": "X"}, &theirs)
	if r := c.do("PUT", "/api/projects/order", map[string]any{"ids": []string{ids["A"], theirs.ID}}); r.Status != 404 {
		t.Fatalf("other user's id = %d", r.Status)
	}
	if r := c.do("PUT", "/api/projects/order", map[string]any{"ids": []string{"nope", ids["A"]}}); r.Status != 404 {
		t.Fatalf("unknown id = %d", r.Status)
	}
	c.must(200, "PATCH", "/api/projects/"+ids["D"], map[string]any{"archived": true}, nil)
	if r := c.do("PUT", "/api/projects/order", map[string]any{"ids": []string{ids["D"], ids["A"]}}); r.Status != 400 {
		t.Fatalf("archived id = %d", r.Status)
	}
	if r := c.do("PUT", "/api/projects/order", map[string]any{"ids": []string{}}); r.Status != 422 {
		t.Fatalf("no ids = %d", r.Status)
	}
	if got := order(); got != "EABCD" {
		t.Fatalf("refused reorders changed the order: %s", got)
	}
}
