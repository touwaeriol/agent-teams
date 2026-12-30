package migrations_test

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"os"
	"reflect"
	"strings"
	"testing"

	"github.com/pressly/goose/v3"

	"github.com/touwaeriol/agent-teams/server/internal/core"
	"github.com/touwaeriol/agent-teams/server/internal/testdb"
	"github.com/touwaeriol/agent-teams/server/migrations"
)

func open(t *testing.T, url string) *sql.DB {
	t.Helper()
	db, err := migrations.Open(url)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	return db
}

func TestUpOnEmptyDatabase(t *testing.T) {
	db := open(t, testdb.URL(t))
	ctx := context.Background()
	applied, err := migrations.Up(ctx, db)
	if err != nil {
		t.Fatal(err)
	}
	if len(applied) == 0 || applied[len(applied)-1] != migrations.Latest() {
		t.Fatalf("applied %v latest %d", applied, migrations.Latest())
	}
	again, err := migrations.Up(ctx, db)
	if err != nil || len(again) != 0 {
		t.Fatalf("second up: %v %v", again, err)
	}
	assertTables(t, db, "at_users", "at_roles", "at_threads", "at_events_"+monthSuffix(t, db), "at_office_layouts", "at_audit_log",
		"at_schedules", "at_rate_limit_waits")
}

// v1Seed is a little production-like data written with the v1 schema.
const v1Seed = `
INSERT INTO public.at_users (id, email, password_hash, role) VALUES
  ('u1', 'a@example.com', 'scrypt$16384$8$1$PxUEquqEbArdkCvV9hG8TA$VMWl4PC4Nq4DTX5a7C4Pa1GLyuvATGtrCtibICk7EfgH8kbk-O41sEOTFU0Qob-1C24pivfi8yZLPi0Qjl0HTw', 'admin');
INSERT INTO public.at_sessions (token_hash, user_id, expires_at) VALUES ('c8963414bf6c4c869eeac5f8a057c3dc574d422f1b108397b66f67bab3d2f981', 'u1', now() + interval '1 day');
INSERT INTO public.at_nodes (id, user_id, name, token_hash) VALUES ('n1', 'u1', 'rc-erio', 'abc');
INSERT INTO public.at_git_connections (id, user_id, name, login, token_secret, kind, installation_id) VALUES ('g1', 'u1', 'GitHub App · me', 'me', '', 'app', 42);
INSERT INTO public.at_projects (id, user_id, name, repo, branch, git_connection_id, pinned) VALUES ('p1', 'u1', 'Proj', 'o/r', 'main', 'g1', true);
INSERT INTO public.at_conversations (id, user_id, title, project_id) VALUES ('c00000000001', 'u1', 'old chat', 'p1');
INSERT INTO public.at_messages (conversation_id, role, content) VALUES ('c00000000001', 'user', 'hi');
INSERT INTO public.at_tasks (conversation_id, id, assignee, instruction, depends_on, status, output) VALUES ('c00000000001', 't1', 'dev', 'do', '[]', 'done', 'ok');
INSERT INTO public.at_teams (user_id, config) VALUES ('u1', 'leader: lead');
INSERT INTO public.at_settings (key, value) VALUES ('platform', '{"registration_open": false, "default_max_nodes": 3}');
`

func TestUpOnProductionV1Schema(t *testing.T) {
	url := testdb.URL(t)
	schema, err := os.ReadFile("testdata/v1_schema.sql")
	if err != nil {
		t.Fatal(err)
	}
	testdb.Exec(t, url, string(schema))
	testdb.Exec(t, url, v1Seed)
	db := open(t, url)
	ctx := context.Background()
	before := snapshot(t, db)

	// P0 exit criterion: the baseline changes nothing on the production schema.
	p, err := goose.NewProvider(goose.DialectPostgres, db, migrations.FS)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.UpTo(ctx, 1); err != nil {
		t.Fatal(err)
	}
	if after := snapshot(t, db); after != before {
		t.Fatalf("baseline changed the v1 schema:\nbefore:\n%s\nafter:\n%s", before, after)
	}
	if _, err := migrations.Up(ctx, db); err != nil {
		t.Fatalf("migrate up on v1 schema: %v", err)
	}
	assertV1AccountsKept(t, db)
	assertV1ColumnsKept(t, db, before)
	var rule string
	if err := db.QueryRow(`SELECT ptype || ',' || v0 || ',' || v1 FROM casbin_rule`).Scan(&rule); err != nil || rule != "g,u1,admin" {
		t.Fatalf("v1 admin's grouping rule %q (%v)", rule, err)
	}
}

// droppedV1 are the v1 schema elements later migrations removed on purpose (v1 is retired):
// at_users.role became a Casbin grouping rule (00110); 00120 dropped the v1-only table and
// columns (at_teams, conversation history/plan, task output, the project's single repository).
var droppedV1 = []string{"at_users.role ", "at_teams.", "constraint at_teams_", "index CREATE UNIQUE INDEX at_teams_pkey",
	"at_conversations.history ", "at_conversations.plan ", "at_conversations.kind ", "at_tasks.output ",
	"at_projects.repo ", "at_projects.branch ", "at_projects.git_connection_id ", "constraint at_projects_git_connection_id_fkey"}

// assertV1AccountsKept: accounts, sessions, nodes, Git connections, projects and settings
// survive; the v1 chat conversation and everything hanging off it are gone (00120).
func assertV1AccountsKept(t *testing.T, db *sql.DB) {
	t.Helper()
	var email string
	var pinned bool
	var policy string
	row := db.QueryRow(`SELECT u.email, p.pinned, p.merge_policy FROM at_users u JOIN at_projects p ON p.user_id = u.id`)
	if err := row.Scan(&email, &pinned, &policy); err != nil {
		t.Fatal(err)
	}
	if email != "a@example.com" || !pinned || policy != "pr" {
		t.Fatalf("data changed: %s %v %v", email, pinned, policy)
	}
	var sessions, nodes, conns, settings, repos int
	_ = db.QueryRow(`SELECT count(*) FROM at_sessions WHERE csrf_secret = ''`).Scan(&sessions)
	_ = db.QueryRow(`SELECT count(*) FROM at_nodes`).Scan(&nodes)
	_ = db.QueryRow(`SELECT count(*) FROM at_git_connections WHERE installation_id = 42`).Scan(&conns)
	_ = db.QueryRow(`SELECT count(*) FROM at_settings`).Scan(&settings)
	_ = db.QueryRow(`SELECT count(*) FROM at_project_repos WHERE repo = 'o/r' AND git_connection_id = 'g1'`).Scan(&repos)
	if sessions != 1 || nodes != 1 || conns != 1 || settings != 1 || repos != 1 {
		t.Fatalf("sessions %d nodes %d conns %d settings %d repos %d", sessions, nodes, conns, settings, repos)
	}
	var convs, msgs, tasks int
	_ = db.QueryRow(`SELECT count(*) FROM at_conversations`).Scan(&convs)
	_ = db.QueryRow(`SELECT count(*) FROM at_messages`).Scan(&msgs)
	_ = db.QueryRow(`SELECT count(*) FROM at_tasks`).Scan(&tasks)
	if convs != 0 || msgs != 0 || tasks != 0 {
		t.Fatalf("v1 chat left: conversations %d messages %d tasks %d", convs, msgs, tasks)
	}
	assertNoTable(t, db, "at_teams")
}

// snapshot lists every column of the public schema with its type, default and nullability,
// plus every index and constraint.
func snapshot(t *testing.T, db *sql.DB) string {
	t.Helper()
	rows, err := db.Query(`
		SELECT table_name || '.' || column_name || ' ' || data_type || ' ' || is_nullable || ' ' || COALESCE(column_default, '')
		FROM information_schema.columns WHERE table_schema = 'public'
		UNION ALL SELECT 'index ' || indexdef FROM pg_indexes WHERE schemaname = 'public'
		UNION ALL SELECT 'constraint ' || conname || ' ' || pg_get_constraintdef(oid) FROM pg_constraint
		  WHERE connamespace = 'public'::regnamespace
		ORDER BY 1`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var lines []string
	for rows.Next() {
		var l string
		if err := rows.Scan(&l); err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(l, "goose_db_version") {
			lines = append(lines, l)
		}
	}
	return strings.Join(lines, "\n")
}

func assertV1ColumnsKept(t *testing.T, db *sql.DB, before string) {
	t.Helper()
	after := snapshot(t, db)
	for _, line := range strings.Split(before, "\n") {
		if !strings.Contains(after, line) && !dropped(line) {
			t.Errorf("v1 schema element changed or removed: %s", line)
		}
	}
}

func dropped(line string) bool {
	for _, c := range droppedV1 {
		if strings.HasPrefix(line, c) {
			return true
		}
	}
	return false
}

func assertTables(t *testing.T, db *sql.DB, names ...string) {
	t.Helper()
	for _, n := range names {
		var found bool
		if err := db.QueryRow(`SELECT to_regclass('public.' || $1) IS NOT NULL`, n).Scan(&found); err != nil || !found {
			t.Errorf("table %s missing (%v)", n, err)
		}
	}
}

func monthSuffix(t *testing.T, db *sql.DB) string {
	var s string
	if err := db.QueryRow(`SELECT to_char(now(), 'YYYY_MM')`).Scan(&s); err != nil {
		t.Fatal(err)
	}
	return s
}

func TestLatest(t *testing.T) {
	if migrations.Latest() != 1050 {
		t.Fatalf("latest %d", migrations.Latest())
	}
}

// TestProjectReposMigration: 00070 moves each project's repository into at_project_repos, writes a
// non-default base branch into the context, and gives existing threads and queue entries their repository.
func TestProjectReposMigration(t *testing.T) {
	db := open(t, testdb.URL(t))
	ctx := context.Background()
	p, err := goose.NewProvider(goose.DialectPostgres, db, migrations.FS)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.UpTo(ctx, 50); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(reposSeed); err != nil {
		t.Fatal(err)
	}
	if _, err := migrations.Up(ctx, db); err != nil {
		t.Fatal(err)
	}
	var repos, conn, ctxDev, ctxMain string
	if err := db.QueryRow(`SELECT string_agg(r.repo || '@' || r.position, ',' ORDER BY r.project_id), max(r.git_connection_id)
		FROM at_project_repos r`).Scan(&repos, &conn); err != nil {
		t.Fatal(err)
	}
	if repos != "o/api@0,o/web@0" || conn != "g1" {
		t.Fatalf("project repos %s conn %s", repos, conn)
	}
	_ = db.QueryRow(`SELECT context FROM at_projects WHERE id = 'p1'`).Scan(&ctxDev)
	_ = db.QueryRow(`SELECT context FROM at_projects WHERE id = 'p2'`).Scan(&ctxMain)
	if ctxDev != "约定\n\n仓库 o/api 的基准分支：develop" || ctxMain != "" {
		t.Fatalf("contexts %q %q", ctxDev, ctxMain)
	}
	var threadRepo, base, queueRepo string
	var created bool
	if err := db.QueryRow(`SELECT repo, base_branch, branch_created FROM at_thread_repos WHERE thread_id = 'th1'`).Scan(&threadRepo, &base, &created); err != nil {
		t.Fatal(err)
	}
	_ = db.QueryRow(`SELECT repo FROM at_merge_queue WHERE id = 'mq1'`).Scan(&queueRepo)
	if threadRepo != "o/api" || base != "develop" || !created || queueRepo != "o/api" {
		t.Fatalf("thread repo %s %s %v queue %s", threadRepo, base, created, queueRepo)
	}
}

const reposSeed = `
INSERT INTO at_users (id, email, password_hash, role) VALUES ('u1', 'a@example.com', 'x', 'admin');
INSERT INTO at_git_connections (id, user_id, name, login, token_secret) VALUES ('g1', 'u1', 'gh', 'me', 's');
INSERT INTO at_projects (id, user_id, name, context, repo, branch, git_connection_id)
  VALUES ('p1', 'u1', 'A', '约定', 'https://github.com/o/api.git', 'develop', 'g1'),
         ('p2', 'u1', 'B', '', 'o/web', 'main', 'g1'),
         ('p3', 'u1', 'C', '', NULL, '', NULL);
INSERT INTO at_conversations (id, user_id, title, project_id, kind) VALUES ('th1', 'u1', 't', 'p1', 'thread');
INSERT INTO at_threads (id, project_id, user_id, no, title, branch, base_branch, started_at)
  VALUES ('th1', 'p1', 'u1', 1, 't', 'thread/1-t', 'develop', now());
INSERT INTO at_merge_queue (id, thread_id, employee, head_branch) VALUES ('mq1', 'th1', 'dev-1', 'thread/1/dev-1');
`

// TestPermissionModesMigration: 00096 turns skip_permissions into permission_mode (true →
// bypass, else auto) on roles and on the role copies in at_employees.spec, and back on Down.
func TestPermissionModesMigration(t *testing.T) {
	db := open(t, testdb.URL(t))
	ctx := context.Background()
	p, err := goose.NewProvider(goose.DialectPostgres, db, migrations.FS)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.UpTo(ctx, 95); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(modesSeed); err != nil {
		t.Fatal(err)
	}
	if _, err := p.UpTo(ctx, 96); err != nil {
		t.Fatal(err)
	}
	var modes, specs string
	_ = db.QueryRow(`SELECT string_agg(role || '=' || permission_mode, ',' ORDER BY role) FROM at_roles`).Scan(&modes)
	_ = db.QueryRow(`SELECT string_agg(name || '=' || (spec->>'permission_mode') || ':' || (spec ? 'skip_permissions')::text, ',' ORDER BY name)
		FROM at_employees`).Scan(&specs)
	if modes != "dev=auto,lead=auto,ops=bypass" || specs != "dev-1=auto:false,ops-1=bypass:false" {
		t.Fatalf("roles %s employees %s", modes, specs)
	}
	if _, err := db.Exec(`UPDATE at_roles SET read_only = true WHERE role = 'ops'`); err == nil {
		t.Fatal("a read-only role cannot bypass")
	}
	if _, err := p.DownTo(ctx, 95); err != nil {
		t.Fatal(err)
	}
	var skip bool
	_ = db.QueryRow(`SELECT skip_permissions FROM at_roles WHERE role = 'ops'`).Scan(&skip)
	if !skip {
		t.Fatal("down lost skip_permissions")
	}
}

const modesSeed = `
INSERT INTO at_users (id, email, password_hash, role) VALUES ('u1', 'a@example.com', 'x', 'admin');
INSERT INTO at_projects (id, user_id, name) VALUES ('p1', 'u1', 'A');
INSERT INTO at_roles (id, user_id, tier, role) VALUES ('r1', 'u1', 'lead', 'lead');
INSERT INTO at_roles (id, user_id, tier, role) VALUES ('r2', 'u1', 'member', 'dev');
INSERT INTO at_roles (id, user_id, tier, role, skip_permissions) VALUES ('r3', 'u1', 'member', 'ops', true);
INSERT INTO at_employees (id, project_id, name, tier, role, runtime, spec)
  VALUES ('e1', 'p1', 'dev-1', 'member', 'dev', 'claude', '{"role":"dev","skip_permissions":false}'),
         ('e2', 'p1', 'ops-1', 'member', 'ops', 'claude', '{"role":"ops","skip_permissions":true}');
`

// TestBypassDefaultMigration: 00097 drops auto (auto roles and employee copies become bypass,
// ask stays), lets read-only roles carry bypass, and maps bypass back to auto on Down.
func TestBypassDefaultMigration(t *testing.T) {
	db := open(t, testdb.URL(t))
	ctx := context.Background()
	p, err := goose.NewProvider(goose.DialectPostgres, db, migrations.FS)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.UpTo(ctx, 96); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(bypassSeed); err != nil {
		t.Fatal(err)
	}
	if _, err := p.UpTo(ctx, 97); err != nil {
		t.Fatal(err)
	}
	var modes, specs string
	_ = db.QueryRow(`SELECT string_agg(role || '=' || permission_mode, ',' ORDER BY role) FROM at_roles`).Scan(&modes)
	_ = db.QueryRow(`SELECT string_agg(name || '=' || (spec->>'permission_mode'), ',' ORDER BY name) FROM at_employees`).Scan(&specs)
	if modes != "dev=bypass,lead=bypass,ops=bypass,qa=ask" || specs != "dev-1=bypass,ops-1=bypass,qa-1=ask,rev-1=bypass" {
		t.Fatalf("roles %s employees %s", modes, specs)
	}
	if _, err := db.Exec(`UPDATE at_roles SET read_only = true WHERE role = 'ops'`); err != nil {
		t.Fatalf("a read-only role may carry bypass now: %v", err)
	}
	if _, err := db.Exec(`UPDATE at_roles SET permission_mode = 'auto' WHERE role = 'dev'`); err == nil {
		t.Fatal("auto is no longer a mode")
	}
	var def string
	_ = db.QueryRow(`INSERT INTO at_roles (id, user_id, tier, role) VALUES ('r9', 'u1', 'member', 'new') RETURNING permission_mode`).Scan(&def)
	if def != "bypass" {
		t.Fatalf("default %q", def)
	}
	if _, err := p.DownTo(ctx, 96); err != nil {
		t.Fatal(err)
	}
	_ = db.QueryRow(`SELECT string_agg(role || '=' || permission_mode, ',' ORDER BY role) FROM at_roles`).Scan(&modes)
	_ = db.QueryRow(`SELECT string_agg(name || '=' || (spec->>'permission_mode'), ',' ORDER BY name) FROM at_employees`).Scan(&specs)
	if modes != "dev=auto,lead=auto,new=auto,ops=auto,qa=ask" || specs != "dev-1=auto,ops-1=auto,qa-1=ask,rev-1=auto" {
		t.Fatalf("down: roles %s employees %s", modes, specs)
	}
}

const bypassSeed = `
INSERT INTO at_users (id, email, password_hash, role) VALUES ('u1', 'a@example.com', 'x', 'admin');
INSERT INTO at_projects (id, user_id, name) VALUES ('p1', 'u1', 'A');
INSERT INTO at_roles (id, user_id, tier, role) VALUES ('r1', 'u1', 'lead', 'lead');
INSERT INTO at_roles (id, user_id, tier, role) VALUES ('r2', 'u1', 'member', 'dev');
INSERT INTO at_roles (id, user_id, tier, role, permission_mode) VALUES ('r3', 'u1', 'member', 'ops', 'bypass');
INSERT INTO at_roles (id, user_id, tier, role, permission_mode) VALUES ('r4', 'u1', 'member', 'qa', 'ask');
INSERT INTO at_employees (id, project_id, name, tier, role, runtime, spec)
  VALUES ('e1', 'p1', 'dev-1', 'member', 'dev', 'claude', '{"role":"dev","permission_mode":"auto"}'),
         ('e2', 'p1', 'ops-1', 'member', 'ops', 'claude', '{"role":"ops","permission_mode":"bypass"}'),
         ('e3', 'p1', 'qa-1', 'member', 'qa', 'claude', '{"role":"qa","permission_mode":"ask"}'),
         ('e4', 'p1', 'rev-1', 'member', 'rev', 'claude', '{"role":"rev"}');
`

// TestCasbinRuleMigration: 00110 turns at_users.role into one grouping row per user in
// casbin_rule and drops the column; Down restores the column from the rows.
func TestCasbinRuleMigration(t *testing.T) {
	db := open(t, testdb.URL(t))
	ctx := context.Background()
	p, err := goose.NewProvider(goose.DialectPostgres, db, migrations.FS)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.UpTo(ctx, 97); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO at_users (id, email, password_hash, role) VALUES
		('u1', 'a@example.com', 'x', 'admin'), ('u2', 'b@example.com', 'x', 'user'), ('u3', 'c@example.com', 'x', 'odd')`); err != nil {
		t.Fatal(err)
	}
	if _, err := p.UpTo(ctx, 110); err != nil {
		t.Fatal(err)
	}
	var rules string
	_ = db.QueryRow(`SELECT string_agg(ptype || ',' || v0 || ',' || v1 || ',' || v2 || v3 || v4 || v5, ';' ORDER BY v0) FROM casbin_rule`).Scan(&rules)
	if rules != "g,u1,admin,;g,u2,user,;g,u3,user," {
		t.Fatalf("rules %s", rules)
	}
	var hasRole bool
	_ = db.QueryRow(`SELECT EXISTS (SELECT 1 FROM information_schema.columns WHERE table_name = 'at_users' AND column_name = 'role')`).Scan(&hasRole)
	if hasRole {
		t.Fatal("at_users.role still there")
	}
	if _, err := db.Exec(`INSERT INTO casbin_rule (ptype, v0, v1) VALUES ('g', 'u1', 'admin')`); err == nil {
		t.Fatal("duplicate rule accepted")
	}
	if _, err := db.Exec(`UPDATE casbin_rule SET v1 = 'admin' WHERE v0 = 'u3'`); err != nil {
		t.Fatal(err)
	}
	if _, err := p.DownTo(ctx, 97); err != nil {
		t.Fatal(err)
	}
	var roles string
	_ = db.QueryRow(`SELECT string_agg(id || '=' || role, ',' ORDER BY id) FROM at_users`).Scan(&roles)
	if roles != "u1=admin,u2=user,u3=admin" {
		t.Fatalf("down: roles %s", roles)
	}
	assertNoTable(t, db, "casbin_rule")
}

func assertNoTable(t *testing.T, db *sql.DB, name string) {
	t.Helper()
	var found bool
	if err := db.QueryRow(`SELECT to_regclass('public.' || $1) IS NOT NULL`, name).Scan(&found); err != nil || found {
		t.Errorf("table %s still there (%v)", name, err)
	}
}

// TestDropV1Migration: 00120 deletes v1 chat conversations with their messages, tasks, mail
// and questions, keeps coordinator and thread conversations, folds at_tasks.output into an
// empty summary and drops the v1-only table and columns. Down is a no-op.
func TestDropV1Migration(t *testing.T) {
	db := open(t, testdb.URL(t))
	ctx := context.Background()
	p, err := goose.NewProvider(goose.DialectPostgres, db, migrations.FS)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.UpTo(ctx, 110); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(dropV1Seed); err != nil {
		t.Fatal(err)
	}
	if _, err := p.UpTo(ctx, 120); err != nil {
		t.Fatal(err)
	}
	var convs, chatRows string
	_ = db.QueryRow(`SELECT string_agg(id || '=' || kind, ',' ORDER BY id) FROM at_conversations`).Scan(&convs)
	_ = db.QueryRow(`SELECT (SELECT count(*) FROM at_messages WHERE conversation_id = 'old1') || ',' ||
		(SELECT count(*) FROM at_tasks WHERE conversation_id = 'old1') || ',' ||
		(SELECT count(*) FROM at_mail WHERE conversation_id = 'old1') || ',' ||
		(SELECT count(*) FROM at_questions WHERE conversation_id = 'old1')`).Scan(&chatRows)
	if convs != "co1=coordinator,th1=thread" || chatRows != "0,0,0,0" {
		t.Fatalf("conversations %s chat rows %s", convs, chatRows)
	}
	var summaries string
	_ = db.QueryRow(`SELECT string_agg(id || '=' || summary, ',' ORDER BY id) FROM at_tasks`).Scan(&summaries)
	if summaries != "t1=old result,t2=kept" {
		t.Fatalf("summaries %s", summaries)
	}
	var msgs int
	_ = db.QueryRow(`SELECT count(*) FROM at_messages`).Scan(&msgs)
	if msgs != 2 {
		t.Fatalf("messages %d", msgs)
	}
	for _, col := range []string{"at_conversations.history", "at_conversations.plan", "at_tasks.output", "at_users.platform_version",
		"at_projects.repo", "at_projects.branch", "at_projects.git_connection_id"} {
		var found bool
		parts := strings.SplitN(col, ".", 2)
		_ = db.QueryRow(`SELECT EXISTS (SELECT 1 FROM information_schema.columns WHERE table_name = $1 AND column_name = $2)`,
			parts[0], parts[1]).Scan(&found)
		if found {
			t.Errorf("%s still there", col)
		}
	}
	assertNoTable(t, db, "at_teams")
	if _, err := db.Exec(`INSERT INTO at_conversations (id, user_id, title, project_id) VALUES ('x1', 'u1', 'x', 'p1')`); err == nil {
		t.Fatal("conversation without a kind accepted")
	}
	if _, err := db.Exec(`INSERT INTO at_conversations (id, user_id, title, project_id, kind) VALUES ('x2', 'u1', 'x', 'p1', 'chat')`); err == nil {
		t.Fatal("chat conversation accepted")
	}
	if _, err := p.DownTo(ctx, 110); err != nil {
		t.Fatalf("down is a no-op: %v", err)
	}
}

const dropV1Seed = `
INSERT INTO at_users (id, email, password_hash) VALUES ('u1', 'a@example.com', 'x');
INSERT INTO at_teams (user_id, config) VALUES ('u1', 'leader: lead');
INSERT INTO at_projects (id, user_id, name, repo, branch) VALUES ('p1', 'u1', 'A', 'o/r', 'main');
INSERT INTO at_conversations (id, user_id, title, project_id, history, plan) VALUES ('old1', 'u1', 'old chat', 'p1', '{"lead": "s"}', '[{"title": "x"}]');
INSERT INTO at_messages (conversation_id, role, content) VALUES ('old1', 'user', 'hi'), ('old1', 'leader', 'hello');
INSERT INTO at_tasks (conversation_id, id, assignee, instruction, depends_on, status, output) VALUES ('old1', 't1', 'dev', 'do', '[]', 'done', 'ok');
INSERT INTO at_mail (conversation_id, sender, recipient, body) VALUES ('old1', 'a', 'b', 'note');
INSERT INTO at_questions (conversation_id, id, asker, audience, kind, text, status) VALUES ('old1', 'q1', 'dev', 'user', 'ask', '?', 'open');
INSERT INTO at_conversations (id, user_id, title, project_id, kind) VALUES ('co1', 'u1', '项目统筹', 'p1', 'coordinator'), ('th1', 'u1', 't', 'p1', 'thread');
INSERT INTO at_threads (id, project_id, user_id, no, title, branch, base_branch) VALUES ('th1', 'p1', 'u1', 1, 't', 'thread/1-t', 'main');
INSERT INTO at_messages (conversation_id, role, content) VALUES ('co1', 'user', 'hi'), ('th1', 'user', 'go');
INSERT INTO at_tasks (conversation_id, id, thread_id, assignee, instruction, depends_on, status, output, summary)
  VALUES ('th1', 't1', 'th1', 'dev', 'do', '[]', 'done', 'old result', ''),
         ('th1', 't2', 'th1', 'dev', 'do', '[]', 'done', 'ignored', 'kept');
`

// TestMemoryFilesMigration: 00140 turns at_project_memory into memory files: notes become
// MEMORY.md bullets (pinned first), thread summaries become thread-summaries.md sections linked
// from MEMORY.md; Down puts every file back as one note.
func TestMemoryFilesMigration(t *testing.T) {
	db := open(t, testdb.URL(t))
	ctx := context.Background()
	p, err := goose.NewProvider(goose.DialectPostgres, db, migrations.FS)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.UpTo(ctx, 130); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(memorySeed); err != nil {
		t.Fatal(err)
	}
	if _, err := migrations.Up(ctx, db); err != nil {
		t.Fatal(err)
	}
	files := map[string]string{}
	rows, err := db.Query(`SELECT project_id || '/' || name, content FROM at_memory_files`)
	if err != nil {
		t.Fatal(err)
	}
	for rows.Next() {
		var k, v string
		_ = rows.Scan(&k, &v)
		files[k] = v
	}
	rows.Close()
	want := map[string]string{
		"p1/MEMORY.md":           "# 项目记忆\n\n- 置顶 的一条\n- 用 pnpm\n- [thread-summaries.md](thread-summaries.md) — 已结束讨论串的总结（最近 30 个）",
		"p1/thread-summaries.md": "## #1 登录\n第一个总结\n\n## #2\n第二个总结",
		"p2/MEMORY.md":           "# 项目记忆\n\n- 只有一条",
	}
	if len(files) != len(want) {
		t.Fatalf("files %q", files)
	}
	for k, v := range want {
		if files[k] != v {
			t.Errorf("%s = %q, want %q", k, files[k], v)
		}
	}
	assertNoTable(t, db, "at_project_memory")
	if _, err := p.DownTo(ctx, 130); err != nil {
		t.Fatal(err)
	}
	var n, pinned int
	_ = db.QueryRow(`SELECT count(*), count(*) FILTER (WHERE pinned) FROM at_project_memory`).Scan(&n, &pinned)
	if n != 3 || pinned != 2 {
		t.Fatalf("down notes %d pinned %d", n, pinned)
	}
}

const memorySeed = `
INSERT INTO at_users (id, email, password_hash) VALUES ('u1', 'a@example.com', 'x');
INSERT INTO at_projects (id, user_id, name) VALUES ('p1', 'u1', 'A'), ('p2', 'u1', 'B'), ('p3', 'u1', 'C');
INSERT INTO at_conversations (id, user_id, title, project_id, kind) VALUES ('th1', 'u1', 't', 'p1', 'thread');
INSERT INTO at_threads (id, project_id, user_id, no, title, branch, base_branch) VALUES ('th1', 'p1', 'u1', 1, '登录', 'thread/1-x', 'main');
INSERT INTO at_project_memory (id, project_id, text, source, pinned, created_at) VALUES
  ('m1', 'p1', '用 pnpm', 'user', false, now() - interval '5 minutes'),
  ('m2', 'p1', '第一个总结', '#1', false, now() - interval '4 minutes'),
  ('m3', 'p1', E'置顶\n 的一条', 'coordinator', true, now() - interval '3 minutes'),
  ('m4', 'p1', '第二个总结', 'thread:2', false, now() - interval '2 minutes'),
  ('m5', 'p2', '只有一条', 'coordinator', false, now());
`

// TestThreadMenuMigration: 00160 adds pinned_at / remind_at / reminded_at to existing threads
// (null) and the at_feedback table; Down removes them again.
func TestThreadMenuMigration(t *testing.T) {
	db := open(t, testdb.URL(t))
	ctx := context.Background()
	p, err := goose.NewProvider(goose.DialectPostgres, db, migrations.FS)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.UpTo(ctx, 140); err != nil {
		t.Fatal(err)
	}
	seed := `INSERT INTO at_users (id, email, password_hash) VALUES ('u1', 'a@example.com', 'x');
INSERT INTO at_projects (id, user_id, name) VALUES ('p1', 'u1', 'A');
INSERT INTO at_conversations (id, user_id, title, project_id, kind) VALUES ('th1', 'u1', 't', 'p1', 'thread');
INSERT INTO at_threads (id, project_id, user_id, no, title, branch, base_branch) VALUES ('th1', 'p1', 'u1', 1, 'x', 'thread/1-x', 'main');`
	if _, err := db.Exec(seed); err != nil {
		t.Fatal(err)
	}
	if _, err := migrations.Up(ctx, db); err != nil {
		t.Fatal(err)
	}
	var unset int
	if err := db.QueryRow(`SELECT count(*) FROM at_threads WHERE pinned_at IS NULL AND remind_at IS NULL AND reminded_at IS NULL`).Scan(&unset); err != nil || unset != 1 {
		t.Fatalf("thread columns: %d %v", unset, err)
	}
	if _, err := db.Exec(`INSERT INTO at_feedback (id, user_id, text) VALUES ('f1', 'u1', '好用')`); err != nil {
		t.Fatal(err)
	}
	if _, err := p.DownTo(ctx, 140); err != nil {
		t.Fatal(err)
	}
	assertNoTable(t, db, "at_feedback")
	if _, err := db.Exec(`SELECT pinned_at FROM at_threads`); err == nil {
		t.Fatal("pinned_at survived down")
	}
}

// TestModelsCommandsMigration: 00170 adds at_models with the platform Opus 5.5 default, the role
// command columns and at_employees.model with empty defaults on existing rows; Down removes them.
func TestModelsCommandsMigration(t *testing.T) {
	db := open(t, testdb.URL(t))
	ctx := context.Background()
	p, err := goose.NewProvider(goose.DialectPostgres, db, migrations.FS)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.UpTo(ctx, 160); err != nil {
		t.Fatal(err)
	}
	seed := `INSERT INTO at_users (id, email, password_hash) VALUES ('u1', 'a@example.com', 'x');
INSERT INTO at_roles (id, user_id, tier, role) VALUES ('r1', 'u1', 'lead', 'lead');`
	if _, err := db.Exec(seed); err != nil {
		t.Fatal(err)
	}
	if _, err := p.UpTo(ctx, 170); err != nil { // 00210 moves the platform list to the users
		t.Fatal(err)
	}
	var hidden, cmds string
	if err := db.QueryRow(`SELECT hidden_commands::text, commands::text FROM at_roles WHERE id = 'r1'`).Scan(&hidden, &cmds); err != nil || hidden != "{}" || cmds != "[]" {
		t.Fatalf("role columns: %q %q %v", hidden, cmds, err)
	}
	var model string
	if err := db.QueryRow(`SELECT model FROM at_models WHERE user_id IS NULL AND runtime = 'claude' AND is_default`).Scan(&model); err != nil || model != "claude-opus-5-5" {
		t.Fatalf("default model: %q %v", model, err)
	}
	if _, err := db.Exec(`INSERT INTO at_models (id, runtime, model, is_default) VALUES ('m2', 'claude', 'x', true)`); err == nil {
		t.Fatal("second platform default accepted")
	}
	if _, err := p.DownTo(ctx, 160); err != nil {
		t.Fatal(err)
	}
	assertNoTable(t, db, "at_models")
	if _, err := db.Exec(`SELECT hidden_commands FROM at_roles`); err == nil {
		t.Fatal("hidden_commands survived down")
	}
}

// TestDeliverablePublisherMigration: 00180 adds at_deliverable_files.publisher_id (” on existing
// versions); Down removes it.
func TestDeliverablePublisherMigration(t *testing.T) {
	db := open(t, testdb.URL(t))
	ctx := context.Background()
	p, err := goose.NewProvider(goose.DialectPostgres, db, migrations.FS)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.UpTo(ctx, 170); err != nil {
		t.Fatal(err)
	}
	seed := `INSERT INTO at_users (id, email, password_hash) VALUES ('u1', 'a@example.com', 'x');
INSERT INTO at_projects (id, user_id, name) VALUES ('p1', 'u1', 'A');
INSERT INTO at_deliverables (id, project_id, kind, title) VALUES ('dl_1', 'p1', 'design', 'x');
INSERT INTO at_deliverable_files (deliverable_id, version, path, content_type, size, sha256, data, published_by)
VALUES ('dl_1', 1, 'a.md', 'text/markdown', 1, 'x', 'a', 'designer-1');`
	if _, err := db.Exec(seed); err != nil {
		t.Fatal(err)
	}
	if _, err := migrations.Up(ctx, db); err != nil {
		t.Fatal(err)
	}
	var id string
	if err := db.QueryRow(`SELECT publisher_id FROM at_deliverable_files WHERE deliverable_id = 'dl_1'`).Scan(&id); err != nil || id != "" {
		t.Fatalf("publisher_id: %q %v", id, err)
	}
	if _, err := p.DownTo(ctx, 170); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`SELECT publisher_id FROM at_deliverable_files`); err == nil {
		t.Fatal("publisher_id survived down")
	}
}

// TestPRNotDeliverableMigration: 00190 adds at_thread_repos.pr_opened_at, fills it from the
// created_at of the thread's kind='pr' deliverable (any case, surrounding blanks) with the same URL (null without one), deletes
// every pr deliverable (its comments cascade) and keeps the other deliverables; Down drops the column.
func TestPRNotDeliverableMigration(t *testing.T) {
	db := open(t, testdb.URL(t))
	ctx := context.Background()
	p, err := goose.NewProvider(goose.DialectPostgres, db, migrations.FS)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.UpTo(ctx, 180); err != nil {
		t.Fatal(err)
	}
	seed := `INSERT INTO at_users (id, email, password_hash) VALUES ('u1', 'a@example.com', 'x');
INSERT INTO at_projects (id, user_id, name) VALUES ('p1', 'u1', 'A');
INSERT INTO at_conversations (id, user_id, title, project_id, kind) VALUES ('th1', 'u1', 't', 'p1', 'thread');
INSERT INTO at_threads (id, project_id, user_id, no, title, branch, base_branch) VALUES ('th1', 'p1', 'u1', 1, 'x', 'thread/1-x', 'main');
INSERT INTO at_thread_repos (thread_id, repo, pr_number, pr_url, pr_state) VALUES
  ('th1', 'o/a', 1, 'https://github.com/o/a/pull/1', 'open'),
  ('th1', 'o/b', 2, 'https://github.com/o/b/pull/2', 'merged'),
  ('th1', 'o/c', NULL, NULL, '');
INSERT INTO at_deliverables (id, project_id, thread_id, kind, title, url, created_at) VALUES
  ('dl_pr', 'p1', 'th1', 'pr', 'o/a#1', 'https://github.com/o/a/pull/1', '2026-01-02T03:04:05Z'),
  ('dl_pr_upper', 'p1', 'th1', 'PR', 'o/b#2', 'https://github.com/o/b/pull/2', '2026-01-03T00:00:00Z'),
  ('dl_pr_spaced', 'p1', NULL, ' pr ', 'x', 'https://github.com/o/x/pull/9', now()),
  ('dl_doc', 'p1', 'th1', 'doc', '设计', 'https://example.com/doc', now());
INSERT INTO at_deliverable_comments (id, deliverable_id, author, text) VALUES ('c1', 'dl_pr', 'user', 'x');`
	if _, err := db.Exec(seed); err != nil {
		t.Fatal(err)
	}
	if _, err := migrations.Up(ctx, db); err != nil {
		t.Fatal(err)
	}
	var opened sql.NullTime
	if err := db.QueryRow(`SELECT pr_opened_at FROM at_thread_repos WHERE repo = 'o/a'`).Scan(&opened); err != nil ||
		!opened.Valid || opened.Time.UTC().Format("2006-01-02T15:04:05Z") != "2026-01-02T03:04:05Z" {
		t.Fatalf("o/a pr_opened_at: %v %v", opened, err)
	}
	if err := db.QueryRow(`SELECT pr_opened_at FROM at_thread_repos WHERE repo = 'o/b'`).Scan(&opened); err != nil ||
		!opened.Valid || opened.Time.UTC().Format("2006-01-02") != "2026-01-03" {
		t.Fatalf("o/b pr_opened_at from kind 'PR': %v %v", opened, err)
	}
	var unset int
	if err := db.QueryRow(`SELECT count(*) FROM at_thread_repos WHERE repo = 'o/c' AND pr_opened_at IS NULL`).Scan(&unset); err != nil || unset != 1 {
		t.Fatalf("unmatched rows: %d %v", unset, err)
	}
	var kinds string
	if err := db.QueryRow(`SELECT string_agg(kind, ',' ORDER BY kind) FROM at_deliverables`).Scan(&kinds); err != nil || kinds != "doc" {
		t.Fatalf("deliverables left: %q %v", kinds, err)
	}
	var comments int
	if err := db.QueryRow(`SELECT count(*) FROM at_deliverable_comments`).Scan(&comments); err != nil || comments != 0 {
		t.Fatalf("comments left: %d %v", comments, err)
	}
	if _, err := p.DownTo(ctx, 180); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`SELECT pr_opened_at FROM at_thread_repos`); err == nil {
		t.Fatal("pr_opened_at survived down")
	}
}

// userModelsSeed (at 00200): u1 already has Opus 5.5 (own label) and an own model, and its
// project, role and employee name models missing from every list; u2 has nothing. The platform
// list is Opus 5.5 (Claude default), Sonnet, gpt-p (Codex default).
const userModelsSeed = `INSERT INTO at_users (id, email, password_hash) VALUES ('u1', 'a@example.com', 'x'), ('u2', 'b@example.com', 'x');
INSERT INTO at_models (id, user_id, runtime, model, label, sort, is_default) VALUES
  ('mp2', NULL, 'claude', 'claude-sonnet-p', 'Sonnet', 1, FALSE),
  ('mp3', NULL, 'codex', 'gpt-p', '', 2, TRUE),
  ('mu1', 'u1', 'claude', 'claude-opus-5-5', 'mine', 0, FALSE),
  ('mu2', 'u1', 'claude', 'claude-mine', '', 1, FALSE);
INSERT INTO at_projects (id, user_id, name, coordinator_model, thread_model) VALUES ('p1', 'u1', 'A', 'claude-coord', 'claude-opus-5-5');
INSERT INTO at_roles (id, user_id, tier, role, runtime, model) VALUES ('r1', 'u1', 'member', 'dev', 'codex', 'gpt-role'),
  ('r2', 'u1', 'member', 'qa', 'claude', 'bad model id'), ('r3', 'u1', 'member', 'ops', 'claude', 'us.anthropic.claude-x:0[1m]');
INSERT INTO at_employees (id, project_id, name, tier, role, runtime, model, spec) VALUES
  ('e1', 'p1', 'lead', 'lead', 'lead', 'claude', 'claude-emp', '{"model": "claude-spec"}');`

func userModels(t *testing.T, db *sql.DB, user string) string {
	t.Helper()
	var s string
	if err := db.QueryRow(`SELECT string_agg(runtime || ':' || model || ':' || label || CASE WHEN is_default THEN ':*' ELSE '' END, ' ' ORDER BY sort)
		FROM at_models WHERE user_id = $1`, user).Scan(&s); err != nil {
		t.Fatal(err)
	}
	return s
}

// TestUserModelsMigration: 00210 copies the platform list to every user (after their own rows,
// skipping models they have), adds the models their projects, roles and employees name, gives each
// user the platform defaults, deletes the platform rows and makes user_id required with one
// default per user and runtime. Down brings back the platform preset.
func TestUserModelsMigration(t *testing.T) {
	db := open(t, testdb.URL(t))
	ctx := context.Background()
	p, err := goose.NewProvider(goose.DialectPostgres, db, migrations.FS)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.UpTo(ctx, 200); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(userModelsSeed); err != nil {
		t.Fatal(err)
	}
	if _, err := p.UpTo(ctx, 210); err != nil { // 00320 drops at_models
		t.Fatal(err)
	}
	// 'bad model id' (not a valid id) is left out; the id with : [ ] is kept.
	want1 := "claude:claude-opus-5-5:mine:* claude:claude-mine: claude:claude-sonnet-p:Sonnet codex:gpt-p::* " +
		"claude:claude-coord: claude:claude-emp: claude:claude-spec: claude:us.anthropic.claude-x:0[1m]: codex:gpt-role:"
	if got := userModels(t, db, "u1"); got != want1 {
		t.Fatalf("u1:\n got %s\nwant %s", got, want1)
	}
	want2 := "claude:claude-opus-5-5:Opus 5.5:* claude:claude-sonnet-p:Sonnet codex:gpt-p::*"
	if got := userModels(t, db, "u2"); got != want2 {
		t.Fatalf("u2:\n got %s\nwant %s", got, want2)
	}
	var platform int
	if err := db.QueryRow(`SELECT count(*) FROM at_models WHERE user_id IS NULL`).Scan(&platform); err != nil || platform != 0 {
		t.Fatalf("platform rows left: %d %v", platform, err)
	}
	if _, err := db.Exec(`INSERT INTO at_models (id, runtime, model) VALUES ('mx', 'claude', 'x')`); err == nil {
		t.Fatal("row without a user accepted")
	}
	if _, err := db.Exec(`INSERT INTO at_models (id, user_id, runtime, model, is_default) VALUES ('mx', 'u2', 'claude', 'x', TRUE)`); err == nil {
		t.Fatal("second claude default of u2 accepted")
	}
	if _, err := db.Exec(`INSERT INTO at_models (id, user_id, runtime, model) VALUES ('mx', 'u2', 'claude', 'claude-sonnet-p')`); err == nil {
		t.Fatal("duplicate model of u2 accepted")
	}

	if _, err := p.DownTo(ctx, 200); err != nil {
		t.Fatal(err)
	}
	var model string
	if err := db.QueryRow(`SELECT model FROM at_models WHERE user_id IS NULL AND is_default`).Scan(&model); err != nil || model != "claude-opus-5-5" {
		t.Fatalf("platform preset after down: %q %v", model, err)
	}
	var defaults int
	if err := db.QueryRow(`SELECT count(*) FROM at_models WHERE user_id IS NOT NULL AND is_default`).Scan(&defaults); err != nil || defaults != 0 {
		t.Fatalf("user defaults after down: %d %v", defaults, err)
	}
	if _, err := p.UpTo(ctx, 210); err != nil {
		t.Fatalf("up again: %v", err)
	}
}

// TestUserModelsMigrationCheck: when a user did not get every platform row, 00210 fails and
// rolls back: the platform list stays, no user row was written and the version stays at 00200.
func TestUserModelsMigrationCheck(t *testing.T) {
	db := open(t, testdb.URL(t))
	ctx := context.Background()
	p, err := goose.NewProvider(goose.DialectPostgres, db, migrations.FS)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.UpTo(ctx, 200); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(userModelsSeed); err != nil {
		t.Fatal(err)
	}
	// Silently drop u2's copies, as a broken copy step would.
	block := `CREATE FUNCTION at_test_skip_u2() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN IF NEW.user_id = 'u2' THEN RETURN NULL; END IF; RETURN NEW; END $$;
CREATE TRIGGER at_test_skip_u2 BEFORE INSERT ON at_models FOR EACH ROW EXECUTE FUNCTION at_test_skip_u2();`
	if _, err := db.Exec(block); err != nil {
		t.Fatal(err)
	}
	if _, err := migrations.Up(ctx, db); err == nil || !strings.Contains(err.Error(), "platform models not copied") {
		t.Fatalf("up = %v, want the copy check to fail", err)
	}
	var platform, u1 int
	if err := db.QueryRow(`SELECT count(*) FILTER (WHERE user_id IS NULL), count(*) FILTER (WHERE user_id = 'u1') FROM at_models`).Scan(&platform, &u1); err != nil ||
		platform != 3 || u1 != 2 {
		t.Fatalf("after the failed up: %d platform rows, %d u1 rows %v", platform, u1, err)
	}
	if v, err := p.GetDBVersion(ctx); err != nil || v != 200 {
		t.Fatalf("version %d %v", v, err)
	}
	if _, err := db.Exec(`DROP TRIGGER at_test_skip_u2 ON at_models`); err != nil {
		t.Fatal(err)
	}
	if _, err := migrations.Up(ctx, db); err != nil {
		t.Fatal(err)
	}
}

// TestUnlimitedSessionsMigration: 00240 clears the stored running-thread and node-session limits
// (platform setting to 0, user and node overrides to NULL) and leaves other platform settings alone.
func TestUnlimitedSessionsMigration(t *testing.T) {
	db := open(t, testdb.URL(t))
	ctx := context.Background()
	p, err := goose.NewProvider(goose.DialectPostgres, db, migrations.FS)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.UpTo(ctx, 230); err != nil {
		t.Fatal(err)
	}
	seed := `INSERT INTO at_users (id, email, password_hash, max_running_threads) VALUES ('u1', 'a@example.com', 'x', 2);
INSERT INTO at_nodes (id, user_id, name, token_hash, max_active_sessions) VALUES ('n1', 'u1', 'box', 'h', 4);
INSERT INTO at_settings (key, value) VALUES ('platform', '{"registration_open": false, "default_max_nodes": 5, "max_running_threads": 3}');`
	if _, err := db.Exec(seed); err != nil {
		t.Fatal(err)
	}
	if _, err := migrations.Up(ctx, db); err != nil {
		t.Fatal(err)
	}
	var platform string
	if err := db.QueryRow(`SELECT value::text FROM at_settings WHERE key = 'platform'`).Scan(&platform); err != nil ||
		platform != `{"default_max_nodes": 5, "registration_open": false, "max_running_threads": 0}` {
		t.Fatalf("platform %s %v", platform, err)
	}
	var user, node sql.NullInt64
	if err := db.QueryRow(`SELECT (SELECT max_running_threads FROM at_users WHERE id = 'u1'), (SELECT max_active_sessions FROM at_nodes WHERE id = 'n1')`).Scan(&user, &node); err != nil || user.Valid || node.Valid {
		t.Fatalf("user %v node %v %v", user, node, err)
	}
}

// TestThreadSourceMessageMigration: 00220 adds source_message_id (NULL on existing threads, set
// to NULL when the message is deleted) and forwarded_brief, backfilled for threads whose brief is
// forwarded user messages; Down removes both.
func TestThreadSourceMessageMigration(t *testing.T) {
	db := open(t, testdb.URL(t))
	ctx := context.Background()
	p, err := goose.NewProvider(goose.DialectPostgres, db, migrations.FS)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.UpTo(ctx, 210); err != nil {
		t.Fatal(err)
	}
	seed := `INSERT INTO at_users (id, email, password_hash) VALUES ('u1', 'a@example.com', 'x');
INSERT INTO at_projects (id, user_id, name) VALUES ('p1', 'u1', 'A');
INSERT INTO at_conversations (id, user_id, title, project_id, kind) VALUES ('th1', 'u1', 't', 'p1', 'thread'), ('th2', 'u1', 't', 'p1', 'thread'),
  ('th3', 'u1', 't', 'p1', 'thread');
INSERT INTO at_threads (id, project_id, user_id, no, title, branch, brief) VALUES
  ('th1', 'p1', 'u1', 1, 'x', 'thread/1-x', '修登录页'),
  ('th2', 'p1', 'u1', 2, 'y', 'thread/2-y', '[用户把用户在项目对话里说的 1 条消息原样转发给你。下面是用户本人的原话]' || chr(10) || '加暗色'),
  ('th3', 'p1', 'u1', 3, 'z', 'thread/3-z', '[项目统筹把用户在项目对话里说的 2 条消息原样转发给你。下面是用户本人的原话]');`
	if _, err := db.Exec(seed); err != nil {
		t.Fatal(err)
	}
	if _, err := p.UpTo(ctx, 220); err != nil {
		t.Fatal(err)
	}
	var got string
	if err := db.QueryRow(`SELECT string_agg(id || ':' || forwarded_brief || ':' || (source_message_id IS NULL), ' ' ORDER BY id) FROM at_threads`).Scan(&got); err != nil ||
		got != "th1:false:true th2:true:true th3:true:true" {
		t.Fatalf("threads after 00220: %q %v", got, err)
	}
	var msg int64
	if err := db.QueryRow(`INSERT INTO at_messages (conversation_id, role, content) VALUES ('th1', 'user', 'hi') RETURNING id`).Scan(&msg); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`UPDATE at_threads SET source_message_id = $1 WHERE id = 'th1'`, msg); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`DELETE FROM at_messages WHERE id = $1`, msg); err != nil {
		t.Fatal(err)
	}
	var left *int64
	if err := db.QueryRow(`SELECT source_message_id FROM at_threads WHERE id = 'th1'`).Scan(&left); err != nil || left != nil {
		t.Fatalf("source after delete: %v %v", left, err)
	}
	if _, err := p.DownTo(ctx, 210); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`SELECT source_message_id FROM at_threads`); err == nil {
		t.Fatal("source_message_id survived down")
	}
	if _, err := db.Exec(`SELECT forwarded_brief FROM at_threads`); err == nil {
		t.Fatal("forwarded_brief survived down")
	}
}

// TestThreadCodexModelMigration: 00230 adds at_projects.thread_codex_model (” for existing
// projects) and turns Codex leads into Claude leads following the defaults; other roles keep
// their runtime and model. Down drops the column and leaves the leads on Claude.
func TestThreadCodexModelMigration(t *testing.T) {
	db := open(t, testdb.URL(t))
	ctx := context.Background()
	p, err := goose.NewProvider(goose.DialectPostgres, db, migrations.FS)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.UpTo(ctx, 210); err != nil {
		t.Fatal(err)
	}
	seed := `INSERT INTO at_users (id, email, password_hash) VALUES ('u1', 'a@example.com', 'x');
INSERT INTO at_projects (id, user_id, name, thread_model) VALUES ('p1', 'u1', 'A', 'claude-t');
INSERT INTO at_roles (id, user_id, tier, role, runtime, model) VALUES
  ('r1', 'u1', 'lead', 'lead', 'codex', 'gpt-lead'),
  ('r3', 'u1', 'member', 'dev', 'codex', 'gpt-dev');
INSERT INTO at_users (id, email, password_hash) VALUES ('u2', 'b@example.com', 'x');
INSERT INTO at_roles (id, user_id, tier, role, runtime, model) VALUES ('r2', 'u2', 'lead', 'lead', 'claude', 'claude-lead');`
	if _, err := db.Exec(seed); err != nil {
		t.Fatal(err)
	}
	if _, err := p.UpTo(ctx, 230); err != nil {
		t.Fatal(err)
	}
	var codex, thread string
	if err := db.QueryRow(`SELECT thread_codex_model, thread_model FROM at_projects WHERE id = 'p1'`).Scan(&codex, &thread); err != nil ||
		codex != "" || thread != "claude-t" {
		t.Fatalf("project: %q %q %v", codex, thread, err)
	}
	if _, err := db.Exec(`UPDATE at_projects SET thread_codex_model = 'gpt-x' WHERE id = 'p1'`); err != nil {
		t.Fatal(err)
	}
	roles := func() string {
		t.Helper()
		var s string
		if err := db.QueryRow(`SELECT string_agg(id || ':' || runtime || ':' || model, ' ' ORDER BY id) FROM at_roles`).Scan(&s); err != nil {
			t.Fatal(err)
		}
		return s
	}
	want := "r1:claude: r2:claude:claude-lead r3:codex:gpt-dev"
	if got := roles(); got != want {
		t.Fatalf("roles:\n got %s\nwant %s", got, want)
	}
	if _, err := p.DownTo(ctx, 210); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`SELECT thread_codex_model FROM at_projects`); err == nil {
		t.Fatal("thread_codex_model survived down")
	}
	if got := roles(); got != want {
		t.Fatalf("roles after down: %s", got)
	}
	if _, err := p.UpTo(ctx, 230); err != nil {
		t.Fatalf("up again: %v", err)
	}
}

// TestMergePolicyMigration: 00250 turns require_acceptance into merge_policy — acceptance required
// (the old default) becomes pr, automatic merging stays auto — and Down maps back (manual and pr
// required acceptance, auto did not).
func TestMergePolicyMigration(t *testing.T) {
	db := open(t, testdb.URL(t))
	ctx := context.Background()
	p, err := goose.NewProvider(goose.DialectPostgres, db, migrations.FS)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.UpTo(ctx, 240); err != nil {
		t.Fatal(err)
	}
	seed := `INSERT INTO at_users (id, email, password_hash) VALUES ('u1', 'a@example.com', 'x');
INSERT INTO at_projects (id, user_id, name, require_acceptance) VALUES ('p1', 'u1', 'A', TRUE), ('p2', 'u1', 'B', FALSE);`
	if _, err := db.Exec(seed); err != nil {
		t.Fatal(err)
	}
	if _, err := p.UpTo(ctx, 250); err != nil {
		t.Fatal(err)
	}
	var got string
	if err := db.QueryRow(`SELECT string_agg(id || ':' || merge_policy, ' ' ORDER BY id) FROM at_projects`).Scan(&got); err != nil || got != "p1:pr p2:auto" {
		t.Fatalf("after 00250: %q %v", got, err)
	}
	if _, err := db.Exec(`INSERT INTO at_projects (id, user_id, name, merge_policy) VALUES ('p3', 'u1', 'C', 'manual')`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`UPDATE at_projects SET merge_policy = 'bogus' WHERE id = 'p1'`); err == nil {
		t.Fatal("merge_policy accepted an unknown value")
	}
	if _, err := p.DownTo(ctx, 240); err != nil {
		t.Fatal(err)
	}
	if err := db.QueryRow(`SELECT string_agg(id || ':' || require_acceptance, ' ' ORDER BY id) FROM at_projects`).Scan(&got); err != nil || got != "p1:true p2:false p3:true" {
		t.Fatalf("after down: %q %v", got, err)
	}
}

// TestTaskHandoffMigration: 00260 adds the pre-task sync, hand-off and merged-range columns
// to at_tasks and base_sha to at_merge_queue, with empty defaults; Down drops them.
func TestTaskHandoffMigration(t *testing.T) {
	db := open(t, testdb.URL(t))
	ctx := context.Background()
	p, err := goose.NewProvider(goose.DialectPostgres, db, migrations.FS)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.UpTo(ctx, 260); err != nil {
		t.Fatal(err)
	}
	var got string
	if err := db.QueryRow(`SELECT string_agg(column_name || '=' || coalesce(column_default, ''), ' ' ORDER BY column_name)
		FROM information_schema.columns WHERE (table_name = 'at_tasks' AND column_name IN ('sync','sync_pending','sync_round','handoff','handoff_asked','merged'))
		OR (table_name = 'at_merge_queue' AND column_name = 'base_sha')`).Scan(&got); err != nil {
		t.Fatal(err)
	}
	want := "base_sha=''::text handoff=''::text handoff_asked=false merged='{}'::jsonb sync='{}'::jsonb sync_pending=0 sync_round=''::text"
	if got != want {
		t.Fatalf("columns:\n got %s\nwant %s", got, want)
	}
	if _, err := p.DownTo(ctx, 250); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`SELECT handoff FROM at_tasks`); err == nil {
		t.Fatal("handoff survived down")
	}
}

// TestSharedMembersMigration: 00270 adds the shared-member columns, backfills a session's thread
// from its employee (coordinator sessions stay NULL) and ready_at of the pending tasks whose
// dependencies are done, and current_thread_id / session thread_id go NULL when the thread is
// deleted. Down drops them.
func TestSharedMembersMigration(t *testing.T) {
	db := open(t, testdb.URL(t))
	ctx := context.Background()
	p, err := goose.NewProvider(goose.DialectPostgres, db, migrations.FS)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.UpTo(ctx, 260); err != nil {
		t.Fatal(err)
	}
	seed := `INSERT INTO at_users (id, email, password_hash) VALUES ('u1', 'a@example.com', 'x');
INSERT INTO at_projects (id, user_id, name) VALUES ('p1', 'u1', 'A');
INSERT INTO at_conversations (id, user_id, title, project_id, kind) VALUES ('th1', 'u1', 't', 'p1', 'thread');
INSERT INTO at_threads (id, project_id, user_id, no, title, branch) VALUES ('th1', 'p1', 'u1', 1, 'x', 'thread/1-x');
INSERT INTO at_employees (id, project_id, thread_id, name, tier, role, runtime) VALUES
  ('e1', 'p1', 'th1', 'dev-1', 'member', 'dev', 'claude'), ('e2', 'p1', NULL, 'coordinator', 'coordinator', 'coordinator', 'claude');
INSERT INTO at_agent_sessions (id, employee_id, runtime, cwd, state) VALUES ('s1', 'e1', 'claude', '/w', 'closed'), ('s2', 'e2', 'claude', '/w', 'closed');
INSERT INTO at_tasks (conversation_id, id, thread_id, assignee, instruction, depends_on, status) VALUES
  ('th1', 't1', 'th1', 'dev', 'free', '[]', 'pending'), ('th1', 't2', 'th1', 'dev', 'waits', '["t3"]', 'pending'),
  ('th1', 't3', 'th1', 'dev', 'runs', '[]', 'running'), ('th1', 't4', 'th1', 'dev', 'dep done', '["t5"]', 'pending'),
  ('th1', 't5', 'th1', 'dev', 'done', '[]', 'done');`
	if _, err := db.Exec(seed); err != nil {
		t.Fatal(err)
	}
	if _, err := p.UpTo(ctx, 270); err != nil {
		t.Fatal(err)
	}
	var got string
	if err := db.QueryRow(`SELECT string_agg(id || ':' || (ready_at IS NOT NULL)::text, ' ' ORDER BY id) FROM at_tasks`).Scan(&got); err != nil ||
		got != "t1:true t2:false t3:false t4:true t5:false" {
		t.Fatalf("ready_at after 00270: %q %v", got, err)
	}
	if err := db.QueryRow(`SELECT count(*)::text FROM at_agent_sessions WHERE NOT in_turn`).Scan(&got); err != nil || got != "2" {
		t.Fatalf("in_turn after 00270: %q %v", got, err)
	}
	if err := db.QueryRow(`SELECT string_agg(id || ':' || COALESCE(thread_id, '-'), ' ' ORDER BY id) FROM at_agent_sessions`).Scan(&got); err != nil ||
		got != "s1:th1 s2:-" {
		t.Fatalf("sessions after 00270: %q %v", got, err)
	}
	if err := db.QueryRow(`SELECT string_agg(column_name || '=' || coalesce(column_default, '') || ':' || is_nullable, ' ' ORDER BY column_name)
		FROM information_schema.columns WHERE table_name = 'at_tasks' AND column_name IN ('reserved_for','reserved_until','ready_at')`).Scan(&got); err != nil {
		t.Fatal(err)
	}
	if want := "ready_at=:YES reserved_for=''::text:NO reserved_until=:YES"; got != want {
		t.Fatalf("task columns:\n got %s\nwant %s", got, want)
	}
	if _, err := db.Exec(`UPDATE at_employees SET current_thread_id = 'th1' WHERE id = 'e2';
UPDATE at_threads SET only_roles = '["dev"]' WHERE id = 'th1';
DELETE FROM at_tasks WHERE thread_id = 'th1';
DELETE FROM at_employees WHERE id = 'e1';
DELETE FROM at_threads WHERE id = 'th1'`); err != nil {
		t.Fatal(err)
	}
	var cur *string
	if err := db.QueryRow(`SELECT current_thread_id FROM at_employees WHERE id = 'e2'`).Scan(&cur); err != nil || cur != nil {
		t.Fatalf("current_thread_id after delete: %v %v", cur, err)
	}
	if _, err := p.DownTo(ctx, 260); err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{`SELECT current_thread_id FROM at_employees`, `SELECT thread_id FROM at_agent_sessions`,
		`SELECT reserved_for FROM at_tasks`, `SELECT only_roles FROM at_threads`, `SELECT in_turn FROM at_agent_sessions`} {
		if _, err := db.Exec(q); err == nil {
			t.Fatalf("%s survived down", q)
		}
	}
}

// TestRoleContextMigration: 00280 adds the session-management columns to at_roles with the defaults
// of each kind of role (dev 60/80/8 + focus, gates —/80/1, lead and coordinator —/70/—) and copies
// them into the employees' role snapshots. Down drops them again.
func TestRoleContextMigration(t *testing.T) {
	db := open(t, testdb.URL(t))
	ctx := context.Background()
	p, err := goose.NewProvider(goose.DialectPostgres, db, migrations.FS)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.UpTo(ctx, 270); err != nil {
		t.Fatal(err)
	}
	seed := `INSERT INTO at_users (id, email, password_hash) VALUES ('u1', 'a@example.com', 'x');
INSERT INTO at_projects (id, user_id, name) VALUES ('p1', 'u1', 'A');
INSERT INTO at_roles (id, user_id, tier, role, runtime, gate) VALUES ('r1', 'u1', 'coordinator', 'coordinator', 'claude', ''),
  ('r2', 'u1', 'lead', 'lead', 'claude', ''), ('r3', 'u1', 'member', 'dev', 'claude', ''), ('r4', 'u1', 'member', 'review', 'claude', 'review');
INSERT INTO at_employees (id, project_id, name, tier, role, role_id, runtime, spec) VALUES
  ('e1', 'p1', 'dev-1', 'member', 'dev', 'r3', 'claude', '{"role": "dev"}');`
	if _, err := db.Exec(seed); err != nil {
		t.Fatal(err)
	}
	if _, err := p.UpTo(ctx, 280); err != nil {
		t.Fatal(err)
	}
	var got string
	if err := db.QueryRow(`SELECT string_agg(role || ':' || COALESCE(context_limit::text, '-') || '/' || COALESCE(compact_between_pct::text, '-')
		|| '/' || COALESCE(compact_in_task_pct::text, '-') || '/' || COALESCE(clear_after_tasks::text, '-') || '/' || (compact_focus <> '')::text,
		' ' ORDER BY id) FROM at_roles`).Scan(&got); err != nil {
		t.Fatal(err)
	}
	if want := "coordinator:-/-/70/-/false lead:-/-/70/-/false dev:-/60/80/8/true review:-/-/80/1/false"; got != want {
		t.Fatalf("roles after 00280:\n got %s\nwant %s", got, want)
	}
	if err := db.QueryRow(`SELECT spec->>'role' || ' ' || (spec->>'compact_between_pct') || ' ' || (spec->>'clear_after_tasks') || ' ' ||
		COALESCE(spec->>'context_limit', 'null') FROM at_employees WHERE id = 'e1'`).Scan(&got); err != nil || got != "dev 60 8 null" {
		t.Fatalf("spec after 00280: %q %v", got, err)
	}
	if _, err := p.DownTo(ctx, 270); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`SELECT context_limit FROM at_roles`); err == nil {
		t.Fatal("context_limit survived down")
	}
	if err := db.QueryRow(`SELECT spec::text FROM at_employees WHERE id = 'e1'`).Scan(&got); err != nil || got != `{"role": "dev"}` {
		t.Fatalf("spec after down: %q %v", got, err)
	}
}

// TestSessionContextMigration: 00290 adds the session counters and the task's compaction wait,
// progress and metrics columns with their defaults; Down drops them.
func TestSessionContextMigration(t *testing.T) {
	db := open(t, testdb.URL(t))
	ctx := context.Background()
	p, err := goose.NewProvider(goose.DialectPostgres, db, migrations.FS)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.UpTo(ctx, 290); err != nil {
		t.Fatal(err)
	}
	var got string
	if err := db.QueryRow(`SELECT string_agg(table_name || '.' || column_name || '=' || coalesce(column_default, '') || ':' || is_nullable, ' '
		ORDER BY table_name, column_name) FROM information_schema.columns WHERE (table_name = 'at_agent_sessions'
		AND column_name IN ('context_used','context_max','tasks_done')) OR (table_name = 'at_tasks' AND column_name IN
		('compact_id','wait_since','progress','compactions','ctx_start','ctx_end','split_hinted'))`).Scan(&got); err != nil {
		t.Fatal(err)
	}
	want := "at_agent_sessions.context_max=:YES at_agent_sessions.context_used=:YES at_agent_sessions.tasks_done=0:NO " +
		"at_tasks.compact_id=''::text:NO at_tasks.compactions=0:NO at_tasks.ctx_end=:YES at_tasks.ctx_start=:YES " +
		"at_tasks.progress=''::text:NO at_tasks.split_hinted=false:NO at_tasks.wait_since=:YES"
	if got != want {
		t.Fatalf("columns:\n got %s\nwant %s", got, want)
	}
	if _, err := p.DownTo(ctx, 280); err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{`SELECT tasks_done FROM at_agent_sessions`, `SELECT compact_id FROM at_tasks`} {
		if _, err := db.Exec(q); err == nil {
			t.Fatalf("%s survived down", q)
		}
	}
}

// TestTaskDownstreamMigration: 00300 counts each task's distinct unfinished transitive
// dependents (a diamond counts once, a cancelled dependent not at all), stamps ready_at on
// pending tasks whose dependencies are done, and Down drops the column again.
func TestTaskDownstreamMigration(t *testing.T) {
	db := open(t, testdb.URL(t))
	ctx := context.Background()
	p, err := goose.NewProvider(goose.DialectPostgres, db, migrations.FS)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.UpTo(ctx, 290); err != nil {
		t.Fatal(err)
	}
	seed := `INSERT INTO at_users (id, email, password_hash) VALUES ('u1', 'a@example.com', 'x');
INSERT INTO at_projects (id, user_id, name) VALUES ('p1', 'u1', 'A');
INSERT INTO at_conversations (id, user_id, title, project_id, kind) VALUES ('th1', 'u1', 't', 'p1', 'thread');
INSERT INTO at_threads (id, project_id, user_id, no, title, branch) VALUES ('th1', 'p1', 'u1', 1, 'x', 'thread/1-x');
INSERT INTO at_tasks (conversation_id, id, thread_id, assignee, instruction, depends_on, status) VALUES
  ('th1', 't1', 'th1', 'dev', 'root', '[]', 'pending'), ('th1', 't2', 'th1', 'dev', 'left', '["t1"]', 'pending'),
  ('th1', 't3', 'th1', 'dev', 'right', '["t1"]', 'pending'), ('th1', 't4', 'th1', 'dev', 'join', '["t2","t3"]', 'pending'),
  ('th1', 't5', 'th1', 'dev', 'done', '[]', 'done'), ('th1', 't6', 'th1', 'dev', 'gone', '["t2"]', 'cancelled'),
  ('th1', 't7', 'th1', 'dev', 'after done', '["t5"]', 'pending');`
	if _, err := db.Exec(seed); err != nil {
		t.Fatal(err)
	}
	if _, err := p.UpTo(ctx, 300); err != nil {
		t.Fatal(err)
	}
	var got string
	if err := db.QueryRow(`SELECT string_agg(id || ':' || downstream || ':' || (ready_at IS NOT NULL)::text, ' ' ORDER BY id)
		FROM at_tasks`).Scan(&got); err != nil {
		t.Fatal(err)
	}
	if want := "t1:3:true t2:1:false t3:1:false t4:0:false t5:1:false t6:0:false t7:0:true"; got != want {
		t.Fatalf("after 00300:\n got %s\nwant %s", got, want)
	}
	if _, err := p.DownTo(ctx, 290); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`SELECT downstream FROM at_tasks`); err == nil {
		t.Fatal("downstream survived down")
	}
}

// TestFixedLeadModelsMigration: 00310 clears every model the coordinator and leads could carry
// (role templates and project copies, the project coordinator model, the /model override and the
// role snapshot of their employees); members keep theirs. Down changes nothing.
func TestFixedLeadModelsMigration(t *testing.T) {
	db := open(t, testdb.URL(t))
	ctx := context.Background()
	p, err := goose.NewProvider(goose.DialectPostgres, db, migrations.FS)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.UpTo(ctx, 300); err != nil {
		t.Fatal(err)
	}
	seed := `INSERT INTO at_users (id, email, password_hash) VALUES ('u1', 'a@example.com', 'x');
INSERT INTO at_projects (id, user_id, name, coordinator_model, thread_model, thread_codex_model) VALUES ('p1', 'u1', 'A', 'm-coord', 'm-thread', 'm-codex');
INSERT INTO at_roles (id, user_id, project_id, tier, role, runtime, gate, model) VALUES
  ('r1', 'u1', NULL, 'coordinator', 'coordinator', 'claude', '', 'm1'), ('r2', 'u1', NULL, 'lead', 'lead', 'claude', '', 'm2'),
  ('r3', 'u1', NULL, 'member', 'dev', 'claude', '', 'm3'), ('r4', 'u1', 'p1', 'lead', 'lead', 'claude', '', 'm4');
INSERT INTO at_employees (id, project_id, name, tier, role, role_id, runtime, model, spec) VALUES
  ('e1', 'p1', 'coordinator', 'coordinator', 'coordinator', 'r1', 'claude', 'o1', '{"role": "coordinator", "model": "m1"}'),
  ('e2', 'p1', 'lead-1', 'lead', 'lead', 'r2', 'claude', 'o2', '{"role": "lead", "model": "m2"}'),
  ('e3', 'p1', 'dev-1', 'member', 'dev', 'r3', 'claude', 'o3', '{"role": "dev", "model": "m3"}');`
	if _, err := db.Exec(seed); err != nil {
		t.Fatal(err)
	}
	if _, err := p.UpTo(ctx, 310); err != nil {
		t.Fatal(err)
	}
	var got string
	if err := db.QueryRow(`SELECT string_agg(id || ':' || model, ' ' ORDER BY id) FROM at_roles`).Scan(&got); err != nil {
		t.Fatal(err)
	}
	if want := "r1: r2: r3:m3 r4:"; got != want {
		t.Fatalf("roles after 00310:\n got %s\nwant %s", got, want)
	}
	if err := db.QueryRow(`SELECT string_agg(id || ':' || model || ':' || COALESCE(spec->>'model', '-'), ' ' ORDER BY id) FROM at_employees`).Scan(&got); err != nil {
		t.Fatal(err)
	}
	if want := "e1:: e2:: e3:o3:m3"; got != want {
		t.Fatalf("employees after 00310:\n got %s\nwant %s", got, want)
	}
	if err := db.QueryRow(`SELECT coordinator_model || '|' || thread_model || '|' || thread_codex_model FROM at_projects`).Scan(&got); err != nil {
		t.Fatal(err)
	}
	if want := "|m-thread|m-codex"; got != want {
		t.Fatalf("project after 00310: got %s want %s", got, want)
	}
	if _, err := p.DownTo(ctx, 300); err != nil {
		t.Fatal(err)
	}
}

// TestDropUserModelsMigration: 00320 writes each owner's default of a runtime into the roles
// (templates and project copies, every tier) and the employees' role copies that had no model,
// matching the runtime, skipping a Claude default equal to the built-in claude-opus-5-5 and
// leaving set models and other users alone; then drops at_models. Down brings back the empty
// table (00210's structure), the backfill stays.
func TestDropUserModelsMigration(t *testing.T) {
	db := open(t, testdb.URL(t))
	ctx := context.Background()
	p, err := goose.NewProvider(goose.DialectPostgres, db, migrations.FS)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.UpTo(ctx, 311); err != nil {
		t.Fatal(err)
	}
	// u1: Claude default claude-haiku-y, Codex default gpt-def. u2: Claude default = the built-in, no Codex default.
	seed := `INSERT INTO at_users (id, email, password_hash) VALUES ('u1', 'a@example.com', 'x'), ('u2', 'b@example.com', 'x');
INSERT INTO at_models (id, user_id, runtime, model, sort, is_default) VALUES
  ('m1', 'u1', 'claude', 'claude-opus-5-5', 0, FALSE), ('m2', 'u1', 'claude', 'claude-haiku-y', 1, TRUE),
  ('m3', 'u1', 'codex', 'gpt-def', 2, TRUE), ('m4', 'u2', 'claude', 'claude-opus-5-5', 0, TRUE), ('m5', 'u2', 'codex', 'gpt-other', 1, FALSE);
INSERT INTO at_projects (id, user_id, name) VALUES ('p1', 'u1', 'A'), ('p2', 'u2', 'B');
INSERT INTO at_roles (id, user_id, project_id, tier, role, runtime, gate, model) VALUES
  ('r1', 'u1', NULL, 'coordinator', 'coordinator', 'claude', '', ''), ('r2', 'u1', NULL, 'lead', 'lead', 'claude', '', ''),
  ('r3', 'u1', NULL, 'member', 'dev', 'claude', '', 'claude-set'), ('r4', 'u1', NULL, 'member', 'cx', 'codex', '', ''),
  ('r5', 'u1', 'p1', 'lead', 'lead', 'claude', '', ''), ('r6', 'u1', 'p1', 'member', 'qa', 'claude', '', ''),
  ('r7', 'u2', NULL, 'lead', 'lead', 'claude', '', ''), ('r8', 'u2', NULL, 'member', 'cx', 'codex', '', '');
INSERT INTO at_employees (id, project_id, name, tier, role, runtime, model, spec) VALUES
  ('e1', 'p1', 'coordinator', 'coordinator', 'coordinator', 'claude', '', '{"role": "coordinator", "model": ""}'),
  ('e2', 'p1', 'lead-1', 'lead', 'lead', 'claude', '', '{"role": "lead"}'),
  ('e3', 'p1', 'dev-1', 'member', 'dev', 'claude', 'claude-picked', '{"role": "dev", "model": "claude-set"}'),
  ('e4', 'p1', 'cx-1', 'member', 'cx', 'codex', '', '{"role": "cx", "model": ""}'),
  ('e5', 'p2', 'lead-1', 'lead', 'lead', 'claude', '', '{"role": "lead", "model": ""}'),
  ('e6', 'p2', 'cx-1', 'member', 'cx', 'codex', '', '{"role": "cx"}');`
	if _, err := db.Exec(seed); err != nil {
		t.Fatal(err)
	}
	if _, err := p.UpTo(ctx, 320); err != nil {
		t.Fatal(err)
	}
	var got string
	if err := db.QueryRow(`SELECT string_agg(id || ':' || model, ' ' ORDER BY id) FROM at_roles`).Scan(&got); err != nil {
		t.Fatal(err)
	}
	if want := "r1:claude-haiku-y r2:claude-haiku-y r3:claude-set r4:gpt-def r5:claude-haiku-y r6:claude-haiku-y r7: r8:"; got != want {
		t.Fatalf("roles after 00320:\n got %s\nwant %s", got, want)
	}
	if err := db.QueryRow(`SELECT string_agg(id || ':' || model || ':' || COALESCE(spec->>'model', '-') || ':' || (spec->>'role'), ' ' ORDER BY id) FROM at_employees`).Scan(&got); err != nil {
		t.Fatal(err)
	}
	if want := "e1::claude-haiku-y:coordinator e2::claude-haiku-y:lead e3:claude-picked:claude-set:dev e4::gpt-def:cx e5:::lead e6::-:cx"; got != want {
		t.Fatalf("employees after 00320:\n got %s\nwant %s", got, want)
	}
	assertNoTable(t, db, "at_models")

	if _, err := p.DownTo(ctx, 311); err != nil {
		t.Fatal(err)
	}
	var n int
	if err := db.QueryRow(`SELECT count(*) FROM at_models`).Scan(&n); err != nil || n != 0 {
		t.Fatalf("at_models after down: %d %v", n, err)
	}
	if _, err := db.Exec(`INSERT INTO at_models (id, runtime, model) VALUES ('mx', 'claude', 'x')`); err == nil {
		t.Fatal("row without a user accepted after down")
	}
	if err := db.QueryRow(`SELECT model FROM at_roles WHERE id = 'r1'`).Scan(&got); err != nil || got != "claude-haiku-y" {
		t.Fatalf("backfill undone: %q %v", got, err)
	}
	if _, err := p.UpTo(ctx, 320); err != nil {
		t.Fatalf("up again: %v", err)
	}
}

// TestGitReposMigration: 00340 adds standalone repositories and their credentials. A project
// repository names a GitHub connection or a standalone repository, never both; a credential or
// repository still in use cannot be deleted; a slug must look like host/path. Down removes the
// project rows that named a standalone repository, then the tables.
func TestGitReposMigration(t *testing.T) {
	db := open(t, testdb.URL(t))
	ctx := context.Background()
	p, err := goose.NewProvider(goose.DialectPostgres, db, migrations.FS)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.UpTo(ctx, 340); err != nil {
		t.Fatal(err)
	}
	seed := `INSERT INTO at_users (id, email, password_hash) VALUES ('u1', 'a@example.com', 'x'), ('u2', 'b@example.com', 'x');
INSERT INTO at_projects (id, user_id, name) VALUES ('p1', 'u1', 'A');
INSERT INTO at_git_connections (id, user_id, name, provider, login, token_secret, kind) VALUES ('g1', 'u1', 'gh', 'github', 'me', '', 'app');
INSERT INTO at_git_credentials (id, user_id, name, host, kind, cred_ciphertext, cred_nonce, wrapped_dek, dek_nonce, kek_id)
  VALUES ('gc1', 'u1', 'token', 'gitlab.com', 'https_token', '\x00', '\x00', '\x00', '\x00', 'k');
INSERT INTO at_git_repos (id, user_id, slug, url, transport, host, credential_id)
  VALUES ('gr1', 'u1', 'gitlab.com/acme/web', 'https://gitlab.com/acme/web.git', 'https', 'gitlab.com', 'gc1');
INSERT INTO at_project_repos (project_id, repo, git_repo_id) VALUES ('p1', 'gitlab.com/acme/web', 'gr1');
INSERT INTO at_project_repos (project_id, repo, git_connection_id) VALUES ('p1', 'acme/api', 'g1');`
	if _, err := db.Exec(seed); err != nil {
		t.Fatal(err)
	}
	bad := map[string]string{
		"both sources":      `INSERT INTO at_project_repos (project_id, repo, git_connection_id, git_repo_id) VALUES ('p1', 'x/y', 'g1', 'gr1')`,
		"credential in use": `DELETE FROM at_git_credentials WHERE id = 'gc1'`,
		"repo in use":       `DELETE FROM at_git_repos WHERE id = 'gr1'`,
		"bad slug":          `INSERT INTO at_git_repos (id, user_id, slug, url, transport, host) VALUES ('gr2', 'u1', 'no-path', 'https://x/y', 'https', 'x')`,
		"other user's cred": `INSERT INTO at_git_repos (id, user_id, slug, url, transport, host, credential_id) VALUES ('gr3', 'u2', 'gitlab.com/b/c', 'https://gitlab.com/b/c', 'https', 'gitlab.com', 'gc1')`,
	}
	for name, q := range bad {
		if _, err := db.Exec(q); err == nil {
			t.Fatalf("%s: accepted", name)
		}
	}
	if _, err := p.DownTo(ctx, 330); err != nil {
		t.Fatal(err)
	}
	var repos string
	if err := db.QueryRow(`SELECT string_agg(repo, ',') FROM at_project_repos`).Scan(&repos); err != nil {
		t.Fatal(err)
	}
	if repos != "acme/api" {
		t.Fatalf("project repos after down: %s", repos)
	}
}

// TestRoleRuntimesMigration: 00350 gives every role and role snapshot its single runtime as the
// runtimes list and empty further models; Down drops them again.
func TestRoleRuntimesMigration(t *testing.T) {
	db := open(t, testdb.URL(t))
	ctx := context.Background()
	p, err := goose.NewProvider(goose.DialectPostgres, db, migrations.FS)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.UpTo(ctx, 340); err != nil {
		t.Fatal(err)
	}
	seed := `INSERT INTO at_users (id, email, password_hash) VALUES ('u1', 'a@example.com', 'x');
INSERT INTO at_projects (id, user_id, name) VALUES ('p1', 'u1', 'A');
INSERT INTO at_roles (id, user_id, tier, role, runtime) VALUES ('r1', 'u1', 'member', 'dev', 'claude'), ('r2', 'u1', 'member', 'qa', 'codex');
INSERT INTO at_employees (id, project_id, name, tier, role, role_id, runtime, spec) VALUES
  ('e1', 'p1', 'qa-1', 'member', 'qa', 'r2', 'codex', '{"role": "qa", "runtime": "codex"}');`
	if _, err := db.Exec(seed); err != nil {
		t.Fatal(err)
	}
	if _, err := p.UpTo(ctx, 350); err != nil {
		t.Fatal(err)
	}
	var got string
	if err := db.QueryRow(`SELECT string_agg(role || ':' || array_to_string(runtimes, ',') || ':' || models::text, ' ' ORDER BY id) FROM at_roles`).Scan(&got); err != nil ||
		got != "dev:claude:{} qa:codex:{}" {
		t.Fatalf("roles after 00350: %q %v", got, err)
	}
	if err := db.QueryRow(`SELECT (spec->'runtimes')::text || ' ' || (spec->'models')::text FROM at_employees WHERE id = 'e1'`).Scan(&got); err != nil || got != `["codex"] {}` {
		t.Fatalf("spec after 00350: %q %v", got, err)
	}
	if _, err := p.DownTo(ctx, 340); err != nil {
		t.Fatal(err)
	}
	if err := db.QueryRow(`SELECT spec::text FROM at_employees WHERE id = 'e1'`).Scan(&got); err != nil || got != `{"role": "qa", "runtime": "codex"}` {
		t.Fatalf("spec after down: %q %v", got, err)
	}
}

// TestNodeRuntimesMigration: 00360 adds at_node_runtimes (one row per node and runtime, removed
// with the node) and at_session_holds (one per employee); Down drops both.
func TestNodeRuntimesMigration(t *testing.T) {
	db := open(t, testdb.URL(t))
	ctx := context.Background()
	p, err := goose.NewProvider(goose.DialectPostgres, db, migrations.FS)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.UpTo(ctx, 360); err != nil {
		t.Fatal(err)
	}
	seed := `INSERT INTO at_users (id, email, password_hash) VALUES ('u1', 'a@example.com', 'x');
INSERT INTO at_nodes (id, user_id, name, token_hash) VALUES ('n1', 'u1', 'n1', 'h');
INSERT INTO at_projects (id, user_id, name) VALUES ('p1', 'u1', 'A');
INSERT INTO at_employees (id, project_id, name, tier, role, runtime) VALUES ('e1', 'p1', 'lead-1', 'lead', 'lead', 'claude');
INSERT INTO at_node_runtimes (node_id, runtime, installed, auth, checked_at) VALUES ('n1', 'claude', true, 'subscription', now());
INSERT INTO at_session_holds (employee_id, project_id, reason, first) VALUES ('e1', 'p1', 'r', '{"msg_id": "m1", "text": "x"}');`
	if _, err := db.Exec(seed); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO at_node_runtimes (node_id, runtime, checked_at) VALUES ('n1', 'claude', now())`); err == nil {
		t.Fatal("duplicate (node, runtime) accepted")
	}
	var more string
	if err := db.QueryRow(`SELECT more::text FROM at_session_holds`).Scan(&more); err != nil || more != "[]" {
		t.Fatalf("more default %q %v", more, err)
	}
	// A hold made in a thread goes with the thread (thread_id ON DELETE CASCADE).
	if _, err := db.Exec(`INSERT INTO at_conversations (id, user_id, title, project_id, kind) VALUES ('th1', 'u1', 't', 'p1', 'thread');
INSERT INTO at_threads (id, project_id, user_id, no, title, branch, base_branch) VALUES ('th1', 'p1', 'u1', 1, 't', 'thread/1-t', 'main');
INSERT INTO at_employees (id, project_id, name, tier, role, runtime) VALUES ('e2', 'p1', 'dev-1', 'member', 'dev', 'claude');
INSERT INTO at_session_holds (employee_id, project_id, thread_id, reason, first) VALUES ('e2', 'p1', 'th1', 'r', '{"msg_id": "m2", "text": "y"}');
DELETE FROM at_threads WHERE id = 'th1'`); err != nil {
		t.Fatal(err)
	}
	var left int
	if err := db.QueryRow(`SELECT count(*) FROM at_session_holds WHERE employee_id = 'e2'`).Scan(&left); err != nil || left != 0 {
		t.Fatalf("hold left after its thread was deleted: %d %v", left, err)
	}
	if _, err := db.Exec(`DELETE FROM at_nodes WHERE id = 'n1'; DELETE FROM at_employees WHERE id = 'e1'`); err != nil {
		t.Fatal(err)
	}
	var n int
	if err := db.QueryRow(`SELECT (SELECT count(*) FROM at_node_runtimes) + (SELECT count(*) FROM at_session_holds)`).Scan(&n); err != nil || n != 0 {
		t.Fatalf("rows left after delete: %d %v", n, err)
	}
	if _, err := p.DownTo(ctx, 350); err != nil {
		t.Fatal(err)
	}
	var reg *string
	if err := db.QueryRow(`SELECT to_regclass('at_node_runtimes')::text`).Scan(&reg); err != nil || reg != nil {
		t.Fatalf("table after down: %v %v", reg, err)
	}
}

// TestAntigravityRuntimeMigration: 00370 lets at_roles.runtime be antigravity; Down moves roles
// off it (the next runtime with its model, else Claude) and restores the old CHECK.
func TestAntigravityRuntimeMigration(t *testing.T) {
	db := open(t, testdb.URL(t))
	ctx := context.Background()
	p, err := goose.NewProvider(goose.DialectPostgres, db, migrations.FS)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.UpTo(ctx, 360); err != nil {
		t.Fatal(err)
	}
	seed := `INSERT INTO at_users (id, email, password_hash) VALUES ('u1', 'a@example.com', 'x');`
	if _, err := db.Exec(seed); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO at_roles (id, user_id, tier, role, runtime) VALUES ('r0', 'u1', 'member', 'x', 'antigravity')`); err == nil {
		t.Fatal("antigravity accepted before 00370")
	}
	if _, err := p.UpTo(ctx, 370); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO at_roles (id, user_id, tier, role, runtime, runtimes, model, models) VALUES
  ('r1', 'u1', 'member', 'rev', 'antigravity', '{antigravity,codex}', 'gemini-4-neon-high', '{"codex": "gpt-5"}'),
  ('r2', 'u1', 'member', 'solo', 'antigravity', '{antigravity}', 'gemini-4-neon-high', '{}'),
  ('r3', 'u1', 'member', 'dev', 'claude', '{claude,antigravity}', 'claude-opus-5-5', '{"antigravity": "gemini-4-carbon-high"}'),
  ('r4', 'u1', 'member', 'qa', 'codex', '{codex}', 'gpt-5', '{}')`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO at_roles (id, user_id, tier, role, runtime) VALUES ('r5', 'u1', 'member', 'y', 'gemini')`); err == nil {
		t.Fatal("unknown runtime accepted after 00370")
	}
	if _, err := p.DownTo(ctx, 360); err != nil {
		t.Fatal(err)
	}
	var got string
	if err := db.QueryRow(`SELECT string_agg(role || ':' || runtime || ':' || array_to_string(runtimes, ',') || ':' || model || ':' || models::text, ' ' ORDER BY id) FROM at_roles`).Scan(&got); err != nil ||
		got != "rev:codex:codex:gpt-5:{} solo:claude:claude::{} dev:claude:claude:claude-opus-5-5:{} qa:codex:codex:gpt-5:{}" {
		t.Fatalf("roles after down: %q %v", got, err)
	}
	if _, err := db.Exec(`UPDATE at_roles SET runtime = 'antigravity' WHERE id = 'r4'`); err == nil {
		t.Fatal("antigravity accepted after down")
	}
}

// TestScheduleTargetsMigration: 00380 adds River's tables (recorded in river_migration), 00390
// gives existing schedules their defaults (the user's recurring messages to the coordinator) and
// adds at_schedule_runs, and both go down again.
func TestScheduleTargetsMigration(t *testing.T) {
	db := open(t, testdb.URL(t))
	ctx := context.Background()
	p, err := goose.NewProvider(goose.DialectPostgres, db, migrations.FS)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.UpTo(ctx, 370); err != nil {
		t.Fatal(err)
	}
	seed := `INSERT INTO at_users (id, email, password_hash) VALUES ('u1', 'a@example.com', 'x');
INSERT INTO at_projects (id, user_id, name) VALUES ('p1', 'u1', 'A');
INSERT INTO at_schedules (id, project_id, name, cron, message) VALUES ('sc1', 'p1', '日报', '0 9 * * *', '汇报');`
	if _, err := db.Exec(seed); err != nil {
		t.Fatal(err)
	}
	if _, err := p.UpTo(ctx, 390); err != nil {
		t.Fatal(err)
	}
	var got string
	if err := db.QueryRow(`SELECT kind || ' ' || target || ' ' || created_by || ' ' || status || ' ' || run_count FROM at_schedules`).Scan(&got); err != nil ||
		got != "cron coordinator user active 0" {
		t.Fatalf("schedule after 00390: %q %v", got, err)
	}
	var versions int
	if err := db.QueryRow(`SELECT count(*) FROM river_migration WHERE line = 'main'`).Scan(&versions); err != nil || versions != 8 {
		t.Fatalf("river_migration: %d %v", versions, err)
	}
	if _, err := db.Exec(`INSERT INTO at_schedules (id, project_id, name, cron, message, kind) VALUES ('sc2', 'p1', 'x', '', 'y', 'once')`); err == nil {
		t.Fatal("once schedule without run_at accepted")
	}
	if _, err := db.Exec(`INSERT INTO at_schedules (id, project_id, name, cron, message, kind, run_at, target) VALUES ('sc3', 'p1', 'x', '', 'y', 'once', now(), 'member')`); err == nil {
		t.Fatal("member schedule without employee and task accepted")
	}
	if _, err := db.Exec(`INSERT INTO at_schedule_runs (schedule_id, planned_at, outcome) VALUES ('sc1', now(), 'delivered')`); err != nil {
		t.Fatal(err)
	}
	if _, err := p.DownTo(ctx, 370); err != nil {
		t.Fatal(err)
	}
	var river *string
	if err := db.QueryRow(`SELECT to_regclass('river_job')::text`).Scan(&river); err != nil || river != nil {
		t.Fatalf("river_job after down: %v %v", river, err)
	}
	if err := db.QueryRow(`SELECT name FROM at_schedules`).Scan(&got); err != nil || got != "日报" {
		t.Fatalf("schedule after down: %q %v", got, err)
	}
}

// TestUpgradeFrom370: production ran 00360_node_runtimes and 00370_antigravity_runtime before
// PR #46's River and schedule migrations were renumbered to 00380 and 00390; a database at 370
// with data from both sides goes up to the latest and back down to 370 keeping its 370 state.
func TestUpgradeFrom370(t *testing.T) {
	db := open(t, testdb.URL(t))
	ctx := context.Background()
	p, err := goose.NewProvider(goose.DialectPostgres, db, migrations.FS)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.UpTo(ctx, 370); err != nil {
		t.Fatal(err)
	}
	seed := `INSERT INTO at_users (id, email, password_hash) VALUES ('u1', 'a@example.com', 'x');
INSERT INTO at_nodes (id, user_id, name, token_hash) VALUES ('n1', 'u1', 'n1', 'h');
INSERT INTO at_projects (id, user_id, name) VALUES ('p1', 'u1', 'A');
INSERT INTO at_node_runtimes (node_id, runtime, installed, auth, checked_at) VALUES ('n1', 'antigravity', true, 'subscription', now());
INSERT INTO at_roles (id, user_id, tier, role, runtime, runtimes) VALUES ('r1', 'u1', 'member', 'rev', 'antigravity', '{antigravity}');
INSERT INTO at_schedules (id, project_id, name, cron, message) VALUES ('sc1', 'p1', '日报', '0 9 * * *', '汇报');`
	if _, err := db.Exec(seed); err != nil {
		t.Fatal(err)
	}
	if _, err := p.Up(ctx); err != nil {
		t.Fatal(err)
	}
	if v, err := p.GetDBVersion(ctx); err != nil || v != migrations.Latest() {
		t.Fatalf("version %d %v", v, err)
	}
	var got string
	if err := db.QueryRow(`SELECT (SELECT kind || ' ' || target || ' ' || status FROM at_schedules) || ' ' ||
		(SELECT runtime FROM at_roles) || ' ' || (SELECT auth FROM at_node_runtimes) || ' ' ||
		(SELECT count(*) FROM river_migration WHERE line = 'main')`).Scan(&got); err != nil || got != "cron coordinator active antigravity subscription 8" {
		t.Fatalf("after up: %q %v", got, err)
	}
	if _, err := p.DownTo(ctx, 370); err != nil {
		t.Fatal(err)
	}
	var river *string
	if err := db.QueryRow(`SELECT to_regclass('river_job')::text`).Scan(&river); err != nil || river != nil {
		t.Fatalf("river_job after down: %v %v", river, err)
	}
	if err := db.QueryRow(`SELECT (SELECT runtime FROM at_roles) || ' ' || (SELECT auth FROM at_node_runtimes) || ' ' ||
		(SELECT name FROM at_schedules)`).Scan(&got); err != nil || got != "antigravity subscription 日报" {
		t.Fatalf("after down to 370: %q %v", got, err)
	}
}

// TestThreadParentMigration: 00400 adds at_threads.parent_id; deleting the parent keeps the
// subthread as a top-level thread, and the column goes down again.
func TestThreadParentMigration(t *testing.T) {
	db := open(t, testdb.URL(t))
	ctx := context.Background()
	p, err := goose.NewProvider(goose.DialectPostgres, db, migrations.FS)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.UpTo(ctx, 400); err != nil {
		t.Fatal(err)
	}
	seed := `INSERT INTO at_users (id, email, password_hash) VALUES ('u1', 'a@example.com', 'x');
INSERT INTO at_projects (id, user_id, name) VALUES ('p1', 'u1', 'A');
INSERT INTO at_conversations (id, user_id, title, project_id, kind) VALUES ('t1', 'u1', 'a', 'p1', 'thread'), ('t2', 'u1', 'b', 'p1', 'thread');
INSERT INTO at_threads (id, project_id, user_id, no, title, branch) VALUES ('t1', 'p1', 'u1', 1, 'a', 'thread/1-a');
INSERT INTO at_threads (id, project_id, user_id, no, title, branch, parent_id, opened_by) VALUES ('t2', 'p1', 'u1', 2, 'b', 'thread/2-b', 't1', 'lead');`
	if _, err := db.Exec(seed); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`DELETE FROM at_threads WHERE id = 't1'`); err != nil {
		t.Fatal(err)
	}
	var parent *string
	if err := db.QueryRow(`SELECT parent_id FROM at_threads WHERE id = 't2'`).Scan(&parent); err != nil || parent != nil {
		t.Fatalf("parent after delete: %v %v", parent, err)
	}
	if _, err := p.DownTo(ctx, 390); err != nil {
		t.Fatal(err)
	}
	var col *string
	if err := db.QueryRow(`SELECT column_name FROM information_schema.columns WHERE table_name = 'at_threads' AND column_name = 'parent_id'`).Scan(&col); err == nil {
		t.Fatalf("parent_id after down: %v", col)
	}
}

// TestSessionMovesMigration: 00410 adds at_session_moves (statuses checked, rows go with their
// employee), and the table goes down again.
func TestSessionMovesMigration(t *testing.T) {
	db := open(t, testdb.URL(t))
	ctx := context.Background()
	p, err := goose.NewProvider(goose.DialectPostgres, db, migrations.FS)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.UpTo(ctx, 410); err != nil {
		t.Fatal(err)
	}
	seed := `INSERT INTO at_users (id, email, password_hash) VALUES ('u1', 'a@example.com', 'x');
INSERT INTO at_projects (id, user_id, name) VALUES ('p1', 'u1', 'A');
INSERT INTO at_nodes (id, user_id, name, token_hash, max_active_sessions) VALUES ('n1', 'u1', 'a', 'h1', 4), ('n2', 'u1', 'b', 'h2', 4);
INSERT INTO at_employees (id, project_id, name, tier, role, runtime, spec) VALUES ('e1', 'p1', 'dev-1', 'member', 'dev', 'claude', '{}');
INSERT INTO at_session_moves (id, employee_id, project_id, from_session_id, from_node_id, to_node_id, runtime)
VALUES ('mv_1', 'e1', 'p1', 's1', 'n1', 'n2', 'claude');`
	if _, err := db.Exec(seed); err != nil {
		t.Fatal(err)
	}
	var status string
	if err := db.QueryRow(`SELECT status FROM at_session_moves WHERE id = 'mv_1'`).Scan(&status); err != nil || status != "exporting" {
		t.Fatalf("status %q %v", status, err)
	}
	if _, err := db.Exec(`UPDATE at_session_moves SET status = 'lost' WHERE id = 'mv_1'`); err == nil {
		t.Fatal("unknown status accepted")
	}
	if _, err := db.Exec(`DELETE FROM at_employees WHERE id = 'e1'`); err != nil {
		t.Fatal(err)
	}
	var n int
	if err := db.QueryRow(`SELECT count(*) FROM at_session_moves`).Scan(&n); err != nil || n != 0 {
		t.Fatalf("moves after employee delete: %d %v", n, err)
	}
	if _, err := p.DownTo(ctx, 400); err != nil {
		t.Fatal(err)
	}
	if err := db.QueryRow(`SELECT count(*) FROM at_session_moves`).Scan(&n); err == nil {
		t.Fatal("at_session_moves after down")
	}
}

// TestProjectKindMigration: 00420 gives every project kind 'project', accepts 'session', refuses
// anything else, and the column goes down again.
func TestProjectKindMigration(t *testing.T) {
	db := open(t, testdb.URL(t))
	ctx := context.Background()
	p, err := goose.NewProvider(goose.DialectPostgres, db, migrations.FS)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.UpTo(ctx, 410); err != nil {
		t.Fatal(err)
	}
	seed := `INSERT INTO at_users (id, email, password_hash) VALUES ('u1', 'a@example.com', 'x');
INSERT INTO at_projects (id, user_id, name) VALUES ('p1', 'u1', 'A');`
	if _, err := db.Exec(seed); err != nil {
		t.Fatal(err)
	}
	if _, err := p.UpTo(ctx, 420); err != nil {
		t.Fatal(err)
	}
	var kind string
	if err := db.QueryRow(`SELECT kind FROM at_projects WHERE id = 'p1'`).Scan(&kind); err != nil || kind != "project" {
		t.Fatalf("kind %q %v", kind, err)
	}
	if _, err := db.Exec(`INSERT INTO at_projects (id, user_id, name, kind) VALUES ('p2', 'u1', 'B', 'session')`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`UPDATE at_projects SET kind = 'chat' WHERE id = 'p1'`); err == nil {
		t.Fatal("unknown kind accepted")
	}
	if _, err := p.DownTo(ctx, 410); err != nil {
		t.Fatal(err)
	}
	if err := db.QueryRow(`SELECT kind FROM at_projects WHERE id = 'p1'`).Scan(&kind); err == nil {
		t.Fatal("kind after down")
	}
}

// TestUserQuotaLimitsMigration: 00430 adds the per-user scheduling thresholds (NULL = default),
// accepts 1–100, refuses anything else, and the columns go down again.
func TestUserQuotaLimitsMigration(t *testing.T) {
	db := open(t, testdb.URL(t))
	ctx := context.Background()
	p, err := goose.NewProvider(goose.DialectPostgres, db, migrations.FS)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.UpTo(ctx, 420); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO at_users (id, email, password_hash) VALUES ('u1', 'a@example.com', 'x')`); err != nil {
		t.Fatal(err)
	}
	if _, err := p.UpTo(ctx, 430); err != nil {
		t.Fatal(err)
	}
	var five, weekly *int
	if err := db.QueryRow(`SELECT quota_five_hour_pct, quota_weekly_pct FROM at_users WHERE id = 'u1'`).Scan(&five, &weekly); err != nil || five != nil || weekly != nil {
		t.Fatalf("defaults %v %v %v", five, weekly, err)
	}
	if _, err := db.Exec(`UPDATE at_users SET quota_five_hour_pct = 80, quota_weekly_pct = 100 WHERE id = 'u1'`); err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{"quota_five_hour_pct = 0", "quota_weekly_pct = 101"} {
		if _, err := db.Exec(`UPDATE at_users SET ` + bad + ` WHERE id = 'u1'`); err == nil {
			t.Fatalf("%s accepted", bad)
		}
	}
	if _, err := p.DownTo(ctx, 420); err != nil {
		t.Fatal(err)
	}
	if err := db.QueryRow(`SELECT quota_five_hour_pct FROM at_users WHERE id = 'u1'`).Scan(&five); err == nil {
		t.Fatal("quota_five_hour_pct after down")
	}
}

// TestBlobStorageMigration: 00460 keeps existing attachments and shared files readable from data
// (no storage key, ready, expiring 24 h after the migration), lets new rows live only in the object store, and refuses to go
// down while such rows exist.
func TestBlobStorageMigration(t *testing.T) {
	db := open(t, testdb.URL(t))
	ctx := context.Background()
	p, err := goose.NewProvider(goose.DialectPostgres, db, migrations.FS)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.UpTo(ctx, 450); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`
INSERT INTO at_users (id, email, password_hash) VALUES ('u1', 'a@example.com', 'x');
INSERT INTO at_projects (id, user_id, name) VALUES ('p1', 'u1', 'A');
INSERT INTO at_attachments (id, project_id, user_id, name, content_type, size, sha256, data)
	VALUES ('img_old', 'p1', 'u1', 'a.png', 'image/png', 3, 'abc', '\x010203');
INSERT INTO at_shared_files (project_id, path, content_type, size, sha256, data, uploaded_by)
	VALUES ('p1', 'a.txt', 'text/plain', 2, 'def', '\x6869', 'user');`); err != nil {
		t.Fatal(err)
	}
	if _, err := p.UpTo(ctx, 460); err != nil {
		t.Fatal(err)
	}
	var state string
	var inADay bool
	var key *string
	if err := db.QueryRow(`SELECT state, expires_at BETWEEN now() + interval '23 hours' AND now() + interval '25 hours', storage_key
		FROM at_attachments WHERE id = 'img_old'`).Scan(&state, &inADay, &key); err != nil || state != "ready" || !inADay || key != nil {
		t.Fatalf("old attachment state=%s expires in a day=%v key=%v err=%v", state, inADay, key, err)
	}
	if err := db.QueryRow(`SELECT state FROM at_shared_files WHERE path = 'a.txt'`).Scan(&state); err != nil || state != "ready" {
		t.Fatalf("old shared file %s %v", state, err)
	}
	if _, err := db.Exec(`
INSERT INTO at_attachments (id, project_id, user_id, name, content_type, size, storage_key, state, upload_id)
	VALUES ('img_up', 'p1', 'u1', 'big.zip', 'application/zip', 209715200, 'projects/p1/attachments/img_up', 'uploading', 'u-1');
INSERT INTO at_attachments (id, project_id, user_id, name, content_type, size, storage_key)
	VALUES ('img_new', 'p1', 'u1', 'big.zip', 'application/zip', 209715200, 'projects/p1/attachments/img_new');
INSERT INTO at_attachments (id, project_id, user_id, name, content_type, size, state)
	VALUES ('img_exp', 'p1', 'u1', 'gone.zip', 'application/zip', 10, 'expired');
INSERT INTO at_blob_deletions (key, prefix) VALUES ('projects/p9/', true);`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`UPDATE at_attachments SET state = 'expired' WHERE id = 'img_old'`); err != nil {
		t.Fatalf("expired state: %v", err)
	}
	if _, err := db.Exec(`UPDATE at_attachments SET state = 'ready' WHERE id = 'img_old'`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`UPDATE at_attachments SET state = 'bogus' WHERE id = 'img_new'`); err == nil {
		t.Fatal("state check missing")
	}
	if _, err := p.DownTo(ctx, 450); err == nil || !strings.Contains(err.Error(), "atctl storage restore") {
		t.Fatalf("down with object-only rows: %v", err)
	}
	if _, err := db.Exec(`DELETE FROM at_attachments WHERE id = 'img_new'`); err != nil {
		t.Fatal(err)
	}
	if _, err := p.DownTo(ctx, 450); err != nil {
		t.Fatal(err)
	}
	var left int
	if err := db.QueryRow(`SELECT count(*) FROM at_attachments WHERE id IN ('img_up', 'img_exp')`).Scan(&left); err != nil || left != 0 {
		t.Fatalf("down kept expired or unfinished attachments: %d %v", left, err)
	}
	var data []byte
	if err := db.QueryRow(`SELECT data FROM at_attachments WHERE id = 'img_old'`).Scan(&data); err != nil || len(data) != 3 {
		t.Fatalf("down lost data: %v %v", data, err)
	}
}

// TestUnownedAttachmentsMigration: 00470 lets an attachment have no project (POST /api/uploads),
// gives threads brief_attachments and comments attachments ([] for existing rows); down drops the
// unowned attachments and queues their objects.
func TestUnownedAttachmentsMigration(t *testing.T) {
	db := open(t, testdb.URL(t))
	ctx := context.Background()
	p, err := goose.NewProvider(goose.DialectPostgres, db, migrations.FS)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.UpTo(ctx, 470); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`
INSERT INTO at_users (id, email, password_hash) VALUES ('u1', 'a@example.com', 'x');
INSERT INTO at_projects (id, user_id, name) VALUES ('p1', 'u1', 'A');
INSERT INTO at_attachments (id, project_id, user_id, name, content_type, size, storage_key)
	VALUES ('img_p', 'p1', 'u1', 'a.png', 'image/png', 3, 'projects/p1/attachments/img_p'),
	       ('img_u', NULL, 'u1', 'b.png', 'image/png', 3, 'users/u1/attachments/img_u');`); err != nil {
		t.Fatal(err)
	}
	if _, err := p.DownTo(ctx, 460); err != nil {
		t.Fatal(err)
	}
	var ids string
	if err := db.QueryRow(`SELECT string_agg(id, ',' ORDER BY id) FROM at_attachments`).Scan(&ids); err != nil || ids != "img_p" {
		t.Fatalf("after down: %q %v", ids, err)
	}
	var queued int
	if err := db.QueryRow(`SELECT count(*) FROM at_blob_deletions WHERE key = 'users/u1/attachments/img_u'`).Scan(&queued); err != nil || queued != 1 {
		t.Fatalf("unowned object not queued: %d %v", queued, err)
	}
	if _, err := db.Exec(`INSERT INTO at_attachments (id, project_id, user_id, name, content_type, size, storage_key)
		VALUES ('img_x', NULL, 'u1', 'c.png', 'image/png', 3, 'k')`); err == nil {
		t.Fatal("project_id still nullable after down")
	}
	if _, err := p.UpTo(ctx, 470); err != nil {
		t.Fatal(err)
	}
}

// TestProjectRepoBaseMigration: 00480 gives each project repository a base branch, from a base
// written into the project context or else a standalone repository's saved default branch;
// a GitHub repository without one stays ” (the control plane fills it from GitHub).
func TestProjectRepoBaseMigration(t *testing.T) {
	db := open(t, testdb.URL(t))
	ctx := context.Background()
	p, err := goose.NewProvider(goose.DialectPostgres, db, migrations.FS)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.UpTo(ctx, 470); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`
INSERT INTO at_users (id, email, password_hash) VALUES ('u1', 'a@example.com', 'x');
INSERT INTO at_git_connections (id, user_id, name, token_secret) VALUES ('c1', 'u1', 'gh', 'x');
INSERT INTO at_git_repos (id, user_id, slug, url, transport, host, default_branch)
	VALUES ('g1', 'u1', 'git.example.com/team/app', 'https://git.example.com/team/app.git', 'https', 'git.example.com', 'trunk');
INSERT INTO at_projects (id, user_id, name, context) VALUES
	('p1', 'u1', 'A', E'说明\n\n仓库 acme/web.app 的基准分支：develop\n仓库 Acme/Docs 的基准分支: release/1.x。\n其他'),
	('p2', 'u1', 'B', ''),
	('p3', 'u1', 'C', '仓库 git.example.com/team/app 的基准分支：next');
INSERT INTO at_project_repos (project_id, repo, git_connection_id, git_repo_id) VALUES
	('p1', 'acme/web.app', 'c1', NULL),
	('p1', 'acme/webXapp', 'c1', NULL),
	('p1', 'acme/docs', 'c1', NULL),
	('p1', 'acme/api', 'c1', NULL),
	('p2', 'git.example.com/team/app', NULL, 'g1'),
	('p3', 'git.example.com/team/app', NULL, 'g1');`); err != nil {
		t.Fatal(err)
	}
	if _, err := p.UpTo(ctx, 480); err != nil {
		t.Fatal(err)
	}
	var got string
	if err := db.QueryRow(`SELECT string_agg(project_id || ':' || repo || '=' || base_branch, ',' ORDER BY project_id, repo) FROM at_project_repos`).Scan(&got); err != nil {
		t.Fatal(err)
	}
	// Half-width colon, other case and a trailing full stop still match; "." in a slug is not a
	// wildcard; the context wins over a standalone repository's default branch.
	if want := "p1:acme/api=,p1:acme/docs=release/1.x,p1:acme/web.app=develop,p1:acme/webXapp=,p2:git.example.com/team/app=trunk,p3:git.example.com/team/app=next"; got != want {
		t.Fatalf("bases %q, want %q", got, want)
	}
	if _, err := p.DownTo(ctx, 470); err != nil {
		t.Fatal(err)
	}
	if _, err := p.UpTo(ctx, 480); err != nil {
		t.Fatal(err)
	}
}

// TestUserFsMigration: 00490 adds at_user_fs (one volume per user, deleted with the user),
// at_nodes.fs_status ({} by default) and deliverable files kept in a volume (no data, only then);
// down drops them.
func TestUserFsMigration(t *testing.T) {
	db := open(t, testdb.URL(t))
	ctx := context.Background()
	p, err := goose.NewProvider(goose.DialectPostgres, db, migrations.FS)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.UpTo(ctx, 490); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`
INSERT INTO at_users (id, email, password_hash) VALUES ('u1', 'a@example.com', 'x');
INSERT INTO at_user_fs (user_id, volume, meta_role, s3_access_key, secrets, capacity_gb)
	VALUES ('u1', 'at-u1', 'jfs_u1', 'jfs-u1', '{}', 20);`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO at_user_fs (user_id, volume, meta_role, s3_access_key, secrets, capacity_gb, state)
		VALUES ('u1', 'at-u2', 'jfs_u2', 'jfs-u2', '{}', 20, 'bogus')`); err == nil {
		t.Fatal("bad state accepted")
	}
	var state string
	if err := db.QueryRow(`SELECT state FROM at_user_fs WHERE user_id = 'u1'`).Scan(&state); err != nil || state != "provisioning" {
		t.Fatalf("state %q %v", state, err)
	}
	var gen1, gen2 int64
	if err := db.QueryRow(`SELECT generation FROM at_user_fs WHERE user_id = 'u1'`).Scan(&gen1); err != nil || gen1 < 1 {
		t.Fatalf("generation %d %v", gen1, err)
	}
	if _, err := db.Exec(`DELETE FROM at_user_fs; INSERT INTO at_user_fs (user_id, volume, meta_role, s3_access_key, secrets, capacity_gb)
	VALUES ('u1', 'at-u1', 'jfs_u1', 'jfs-u1', '{}', 20)`); err != nil {
		t.Fatal(err)
	}
	if err := db.QueryRow(`SELECT generation FROM at_user_fs WHERE user_id = 'u1'`).Scan(&gen2); err != nil || gen2 <= gen1 {
		t.Fatalf("re-created volume reuses generation: %d after %d %v", gen2, gen1, err)
	}
	if _, err := db.Exec(`DELETE FROM at_users WHERE id = 'u1'`); err != nil {
		t.Fatal(err)
	}
	var n int
	if err := db.QueryRow(`SELECT count(*) FROM at_user_fs`).Scan(&n); err != nil || n != 0 {
		t.Fatalf("volume row not deleted with the user: %d %v", n, err)
	}
	if _, err := db.Exec(`
INSERT INTO at_users (id, email, password_hash) VALUES ('u2', 'b@example.com', 'x');
INSERT INTO at_projects (id, user_id, name) VALUES ('p1', 'u2', 'p');
INSERT INTO at_deliverables (id, project_id, kind, title) VALUES ('dl_1', 'p1', 'doc', 't');
INSERT INTO at_deliverable_files (deliverable_id, version, path, content_type, size, sha256, data) VALUES ('dl_1', 1, 'a.md', 'text/markdown', 1, 'x', 'a');
INSERT INTO at_deliverable_files (deliverable_id, version, path, content_type, size, sha256, in_volume) VALUES ('dl_1', 2, 'a.md', 'text/markdown', 1, 'x', true);`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO at_deliverable_files (deliverable_id, version, path, content_type, size, sha256) VALUES ('dl_1', 3, 'a.md', 'text/markdown', 1, 'x')`); err == nil {
		t.Fatal("file without data outside a volume accepted")
	}
	if _, err := p.DownTo(ctx, 480); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`SELECT fs_status FROM at_nodes`); err == nil {
		t.Fatal("fs_status still there after down")
	}
	if err := db.QueryRow(`SELECT count(*) FROM at_deliverable_files`).Scan(&n); err != nil || n != 1 {
		t.Fatalf("deliverable files after down: %d %v", n, err)
	}
	if _, err := p.UpTo(ctx, 490); err != nil {
		t.Fatal(err)
	}
}

// TestMemoryInFolderMigration: 00500 marks every memory row pending (to be written into the
// folder), adds the user's own memory (deleted with the user) and the touches; down drops them.
func TestMemoryInFolderMigration(t *testing.T) {
	db := open(t, testdb.URL(t))
	ctx := context.Background()
	p, err := goose.NewProvider(goose.DialectPostgres, db, migrations.FS)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.UpTo(ctx, 490); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`
INSERT INTO at_users (id, email, password_hash) VALUES ('u1', 'a@example.com', 'x');
INSERT INTO at_projects (id, user_id, name) VALUES ('p1', 'u1', 'p');
INSERT INTO at_memory_files (project_id, name, content) VALUES ('p1', 'MEMORY.md', '- a');`); err != nil {
		t.Fatal(err)
	}
	if _, err := p.UpTo(ctx, 500); err != nil {
		t.Fatal(err)
	}
	var pending bool
	if err := db.QueryRow(`SELECT pending FROM at_memory_files WHERE project_id = 'p1'`).Scan(&pending); err != nil || !pending {
		t.Fatalf("old memory not pending: %v %v", pending, err)
	}
	if _, err := db.Exec(`
INSERT INTO at_user_memory_files (user_id, name, content) VALUES ('u1', 'MEMORY.md', '- 中文');
INSERT INTO at_memory_touches (scope, scope_id, name, by) VALUES ('project', 'p1', 'a.md', 'lead-1');`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO at_memory_touches (scope, scope_id, name, by) VALUES ('team', 'x', 'a.md', 'x')`); err == nil {
		t.Fatal("bad scope accepted")
	}
	if _, err := db.Exec(`DELETE FROM at_users WHERE id = 'u1'`); err != nil {
		t.Fatal(err)
	}
	var n int
	if err := db.QueryRow(`SELECT count(*) FROM at_user_memory_files`).Scan(&n); err != nil || n != 0 {
		t.Fatalf("user memory not deleted with the user: %d %v", n, err)
	}
	if _, err := p.DownTo(ctx, 490); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`SELECT pending FROM at_memory_files`); err == nil {
		t.Fatal("pending still there after down")
	}
	if _, err := p.UpTo(ctx, 500); err != nil {
		t.Fatal(err)
	}
}

// TestFsRemovalsMigration: 00510 adds at_fs_removals (one row per user and path, gone with the
// user); Down drops it.
func TestFsRemovalsMigration(t *testing.T) {
	db := open(t, testdb.URL(t))
	ctx := context.Background()
	p, err := goose.NewProvider(goose.DialectPostgres, db, migrations.FS)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.UpTo(ctx, 510); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO at_users (id, email, password_hash) VALUES ('u1', 'a@example.com', 'x');
INSERT INTO at_fs_removals (user_id, path) VALUES ('u1', 'projects/p1')`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO at_fs_removals (user_id, path) VALUES ('u1', 'projects/p1')`); err == nil {
		t.Fatal("duplicate path accepted")
	}
	if _, err := db.Exec(`DELETE FROM at_users WHERE id = 'u1'`); err != nil {
		t.Fatal(err)
	}
	var n int
	if err := db.QueryRow(`SELECT count(*) FROM at_fs_removals`).Scan(&n); err != nil || n != 0 {
		t.Fatalf("rows after user delete %d %v", n, err)
	}
	if _, err := p.DownTo(ctx, 500); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`SELECT 1 FROM at_fs_removals`); err == nil {
		t.Fatal("at_fs_removals survived down")
	}
}

// TestJobsMigration: 00520 adds at_jobs (built in by default, kind builtin or added; an interval
// override must be positive) and at_job_runs; Down drops them.
func TestJobsMigration(t *testing.T) {
	db := open(t, testdb.URL(t))
	ctx := context.Background()
	p, err := goose.NewProvider(goose.DialectPostgres, db, migrations.FS)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.UpTo(ctx, 520); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO at_jobs (name, every_seconds, cron, timezone) VALUES ('a', 60, '0 3 * * *', 'UTC');
INSERT INTO at_job_runs (job, started_at, finished_at, ok) VALUES ('a', now(), now(), true)`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO at_jobs (name, every_seconds) VALUES ('b', 0)`); err == nil {
		t.Fatal("zero interval accepted")
	}
	var kind string
	if err := db.QueryRow(`SELECT kind FROM at_jobs WHERE name = 'a'`).Scan(&kind); err != nil || kind != "builtin" {
		t.Fatalf("kind %q %v", kind, err)
	}
	if _, err := db.Exec(`INSERT INTO at_jobs (name, kind) VALUES ('c', 'other')`); err == nil {
		t.Fatal("unknown kind accepted")
	}
	if _, err := p.DownTo(ctx, 510); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`SELECT 1 FROM at_jobs`); err == nil {
		t.Fatal("at_jobs survived down")
	}
}

// TestUserFsObjectStoreMigration: 00530 drops the rows of per-user JuiceFS volumes, then a row
// names its bucket and prefix (unique together: two users never share a folder), a key id that
// may be empty for several rows until issued, and read_only (false by default); Down drops the rows.
func TestUserFsObjectStoreMigration(t *testing.T) {
	db := open(t, testdb.URL(t))
	ctx := context.Background()
	p, err := goose.NewProvider(goose.DialectPostgres, db, migrations.FS)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.UpTo(ctx, 520); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`
INSERT INTO at_users (id, email, password_hash) VALUES ('u1', 'a@example.com', 'x'), ('u2', 'b@example.com', 'x');
INSERT INTO at_user_fs (user_id, volume, meta_role, s3_access_key, secrets, capacity_gb, state)
	VALUES ('u1', 'at-u1', 'jfs_u1', 'jfs-u1', '{}', 20, 'ready');`); err != nil {
		t.Fatal(err)
	}
	if _, err := p.UpTo(ctx, 530); err != nil {
		t.Fatal(err)
	}
	var n int
	if err := db.QueryRow(`SELECT count(*) FROM at_user_fs`).Scan(&n); err != nil || n != 0 {
		t.Fatalf("old rows left: %d %v", n, err)
	}
	if _, err := db.Exec(`INSERT INTO at_user_fs (user_id, bucket, prefix, s3_access_key, secrets, capacity_gb)
		VALUES ('u1', 'b', 'users/a/', '', '{}', 20), ('u2', 'b', 'users/b/', '', '{}', 20)`); err != nil {
		t.Fatalf("two users: %v", err)
	}
	var ro bool
	if err := db.QueryRow(`SELECT read_only FROM at_user_fs WHERE user_id = 'u1'`).Scan(&ro); err != nil || ro {
		t.Fatalf("read_only %v %v", ro, err)
	}
	if _, err := db.Exec(`UPDATE at_user_fs SET prefix = 'users/b/' WHERE user_id = 'u1'`); err == nil {
		t.Fatal("two users share a folder")
	}
	if _, err := p.DownTo(ctx, 520); err != nil {
		t.Fatal(err)
	}
	if err := db.QueryRow(`SELECT count(*) FROM at_user_fs`).Scan(&n); err != nil || n != 0 {
		t.Fatalf("rows left after down: %d %v", n, err)
	}
	if _, err := db.Exec(`INSERT INTO at_user_fs (user_id, volume, meta_role, s3_access_key, secrets, capacity_gb) VALUES ('u1', 'at-u1', 'jfs_u1', 'jfs-u1', '{}', 20)`); err != nil {
		t.Fatalf("old shape after down: %v", err)
	}
}

// TestUserLocaleMigration: 00550 gives existing accounts an empty locale (follow the browser),
// accepts the shipped languages, refuses others, and the column goes down again.
func TestUserLocaleMigration(t *testing.T) {
	db := open(t, testdb.URL(t))
	ctx := context.Background()
	p, err := goose.NewProvider(goose.DialectPostgres, db, migrations.FS)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.UpTo(ctx, 530); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO at_users (id, email, password_hash) VALUES ('u1', 'a@example.com', 'x')`); err != nil {
		t.Fatal(err)
	}
	if _, err := p.UpTo(ctx, 550); err != nil {
		t.Fatal(err)
	}
	var l string
	if err := db.QueryRow(`SELECT locale FROM at_users WHERE id = 'u1'`).Scan(&l); err != nil || l != "" {
		t.Fatalf("default %q %v", l, err)
	}
	for _, ok := range []string{"zh-CN", "en", "ko", "ja", ""} {
		if _, err := db.Exec(`UPDATE at_users SET locale = $1 WHERE id = 'u1'`, ok); err != nil {
			t.Fatalf("%q refused: %v", ok, err)
		}
	}
	if _, err := db.Exec(`UPDATE at_users SET locale = 'fr' WHERE id = 'u1'`); err == nil {
		t.Fatal("fr accepted")
	}
	if _, err := p.DownTo(ctx, 530); err != nil {
		t.Fatal(err)
	}
	if err := db.QueryRow(`SELECT locale FROM at_users WHERE id = 'u1'`).Scan(&l); err == nil {
		t.Fatal("locale after down")
	}
}

// TestWorkflowsMigration: 00560 adds at_workflows (names unique per user, at most one default
// per user) and at_projects.workflows ({} for existing projects); Down drops both.
func TestWorkflowsMigration(t *testing.T) {
	db := open(t, testdb.URL(t))
	ctx := context.Background()
	p, err := goose.NewProvider(goose.DialectPostgres, db, migrations.FS)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.UpTo(ctx, 550); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`
INSERT INTO at_users (id, email, password_hash) VALUES ('u1', 'a@example.com', 'x'), ('u2', 'b@example.com', 'x');
INSERT INTO at_projects (id, user_id, name) VALUES ('p1', 'u1', 'P');`); err != nil {
		t.Fatal(err)
	}
	if _, err := p.UpTo(ctx, 560); err != nil {
		t.Fatal(err)
	}
	var n int
	if err := db.QueryRow(`SELECT cardinality(workflows) FROM at_projects WHERE id = 'p1'`).Scan(&n); err != nil || n != 0 {
		t.Fatalf("existing project picks %d %v", n, err)
	}
	if _, err := db.Exec(`INSERT INTO at_workflows (id, user_id, name, is_default) VALUES
		('wf1', 'u1', 'a', TRUE), ('wf2', 'u1', 'b', FALSE), ('wf3', 'u2', 'a', TRUE)`); err != nil {
		t.Fatalf("insert: %v", err)
	}
	if _, err := db.Exec(`INSERT INTO at_workflows (id, user_id, name) VALUES ('wf4', 'u1', 'a')`); err == nil {
		t.Fatal("duplicate name for one user")
	}
	if _, err := db.Exec(`UPDATE at_workflows SET is_default = TRUE WHERE id = 'wf2'`); err == nil {
		t.Fatal("two defaults for one user")
	}
	if _, err := p.DownTo(ctx, 550); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`SELECT 1 FROM at_workflows`); err == nil {
		t.Fatal("at_workflows survived down")
	}
	if _, err := db.Exec(`SELECT workflows FROM at_projects`); err == nil {
		t.Fatal("at_projects.workflows survived down")
	}
}

// TestMcpServersMigration: 00570 adds at_mcp_servers (names unique per user, a known transport),
// at_roles.mcp_servers ({} for existing roles) and at_skills.icon (” for existing skills); Down
// drops them.
func TestMcpServersMigration(t *testing.T) {
	db := open(t, testdb.URL(t))
	ctx := context.Background()
	p, err := goose.NewProvider(goose.DialectPostgres, db, migrations.FS)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.UpTo(ctx, 560); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`
INSERT INTO at_users (id, email, password_hash) VALUES ('u1', 'a@example.com', 'x'), ('u2', 'b@example.com', 'x');
INSERT INTO at_roles (id, user_id, tier, role, title) VALUES ('r1', 'u1', 'member', 'dev', '开发');
INSERT INTO at_skills (id, user_id, name, files, size) VALUES ('sk1', 'u1', 'tests', '[]', 0);`); err != nil {
		t.Fatal(err)
	}
	if _, err := p.UpTo(ctx, 570); err != nil {
		t.Fatal(err)
	}
	var n int
	if err := db.QueryRow(`SELECT cardinality(mcp_servers) FROM at_roles WHERE id = 'r1'`).Scan(&n); err != nil || n != 0 {
		t.Fatalf("existing role servers %d %v", n, err)
	}
	if _, err := db.Exec(`INSERT INTO at_mcp_servers (id, user_id, name, transport, command) VALUES
		('m1', 'u1', 'pg', 'stdio', 'npx'), ('m2', 'u2', 'pg', 'http', '')`); err != nil {
		t.Fatalf("insert: %v", err)
	}
	if _, err := db.Exec(`INSERT INTO at_mcp_servers (id, user_id, name, transport) VALUES ('m3', 'u1', 'pg', 'http')`); err == nil {
		t.Fatal("duplicate server name for one user")
	}
	if _, err := db.Exec(`INSERT INTO at_mcp_servers (id, user_id, name, transport) VALUES ('m4', 'u1', 'x', 'ws')`); err == nil {
		t.Fatal("unknown transport")
	}
	var icon string
	if err := db.QueryRow(`SELECT icon FROM at_skills WHERE id = 'sk1'`).Scan(&icon); err != nil || icon != "" {
		t.Fatalf("existing skill icon %q %v", icon, err)
	}
	if _, err := p.DownTo(ctx, 560); err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{`SELECT 1 FROM at_mcp_servers`, `SELECT icon FROM at_skills`, `SELECT mcp_servers FROM at_roles`} {
		if _, err := db.Exec(q); err == nil {
			t.Fatalf("%s survived down", q)
		}
	}
}

// TestDropPluginsMigration: 00580 drops the retired plugin tables and role column; Down brings
// the empty schema back.
func TestDropPluginsMigration(t *testing.T) {
	db := open(t, testdb.URL(t))
	ctx := context.Background()
	p, err := goose.NewProvider(goose.DialectPostgres, db, migrations.FS)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.UpTo(ctx, 570); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`
INSERT INTO at_users (id, email, password_hash) VALUES ('u1', 'a@example.com', 'x');
INSERT INTO at_roles (id, user_id, tier, role, title, plugins) VALUES ('r1', 'u1', 'member', 'dev', '开发', '{lint}');
INSERT INTO at_plugins (id, user_id, name) VALUES ('pl1', 'u1', 'lint');
INSERT INTO at_plugin_versions (plugin_id, version, files, contents, size, sha256) VALUES ('pl1', 1, '[]', '{}', 0, 'x');`); err != nil {
		t.Fatal(err)
	}
	if _, err := p.UpTo(ctx, 580); err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{`SELECT 1 FROM at_plugins`, `SELECT 1 FROM at_plugin_versions`, `SELECT plugins FROM at_roles`} {
		if _, err := db.Exec(q); err == nil {
			t.Fatalf("still there after up: %s", q)
		}
	}
	var role string
	if err := db.QueryRow(`SELECT role FROM at_roles WHERE id = 'r1'`).Scan(&role); err != nil || role != "dev" {
		t.Fatalf("role kept %q %v", role, err)
	}
	if _, err := p.DownTo(ctx, 570); err != nil {
		t.Fatal(err)
	}
	var n int
	if err := db.QueryRow(`SELECT count(*) FROM at_plugins`).Scan(&n); err != nil || n != 0 {
		t.Fatalf("down plugins %d %v", n, err)
	}
	if err := db.QueryRow(`SELECT cardinality(plugins) FROM at_roles WHERE id = 'r1'`).Scan(&n); err != nil || n != 0 {
		t.Fatalf("down role plugins %d %v", n, err)
	}
}

// TestRoleServersMigration: 00590 adds at_roles.servers and fills each user's member templates with
// the servers their projects grant to the role (not other users', not project copies, not read-only
// templates); Down drops the column.
func TestRoleServersMigration(t *testing.T) {
	db := open(t, testdb.URL(t))
	ctx := context.Background()
	p, err := goose.NewProvider(goose.DialectPostgres, db, migrations.FS)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.UpTo(ctx, 580); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`
INSERT INTO at_users (id, email, password_hash) VALUES ('u1', 'a@example.com', 'x'), ('u2', 'b@example.com', 'x');
INSERT INTO at_projects (id, user_id, name) VALUES ('p1', 'u1', 'P1'), ('p2', 'u1', 'P2'), ('p3', 'u2', 'P3');
INSERT INTO at_roles (id, user_id, tier, role, title) VALUES
  ('r1', 'u1', 'member', 'dev', '开发'), ('r2', 'u1', 'member', 'ops', '运维'), ('r4', 'u2', 'member', 'dev', '开发');
INSERT INTO at_roles (id, user_id, tier, role, title, gate) VALUES ('r3', 'u1', 'member', 'qa', '测试', 'review');
INSERT INTO at_roles (id, user_id, project_id, tier, role, title) VALUES ('r5', 'u1', 'p1', 'member', 'dev', '开发');
INSERT INTO at_remote_servers (id, user_id, name, host, username, auth_kind, cred_ciphertext, cred_nonce, wrapped_dek, dek_nonce, kek_id) VALUES
  ('s1', 'u1', 'web', 'h', 'u', 'password', '', '', '', '', 'k'), ('s2', 'u1', 'db', 'h', 'u', 'password', '', '', '', '', 'k'),
  ('s3', 'u2', 'other', 'h', 'u', 'password', '', '', '', '', 'k');
INSERT INTO at_project_servers (project_id, server_id, user_id) VALUES ('p1', 's1', 'u1'), ('p2', 's1', 'u1'), ('p2', 's2', 'u1'), ('p3', 's3', 'u2');
INSERT INTO at_project_server_grants (project_id, server_id, role) VALUES
  ('p1', 's1', 'dev'), ('p2', 's2', 'dev'), ('p2', 's1', 'dev'), ('p2', 's1', 'qa');`); err != nil {
		t.Fatal(err)
	}
	if _, err := p.UpTo(ctx, 590); err != nil {
		t.Fatal(err)
	}
	for id, want := range map[string]string{"r1": "{db,web}", "r2": "{}", "r3": "{}", "r4": "{}", "r5": "{}"} {
		var got string
		if err := db.QueryRow(`SELECT servers::text FROM at_roles WHERE id = $1`, id).Scan(&got); err != nil || got != want {
			t.Fatalf("%s servers %q %v, want %q", id, got, err, want)
		}
	}
	if _, err := p.DownTo(ctx, 580); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`SELECT servers FROM at_roles`); err == nil {
		t.Fatal("at_roles.servers survived down")
	}
}

// TestServerGitTokensMigration: 00600 adds at_server_git_tokens with its open-token index; Down drops it.
func TestServerGitTokensMigration(t *testing.T) {
	db := open(t, testdb.URL(t))
	ctx := context.Background()
	p, err := goose.NewProvider(goose.DialectPostgres, db, migrations.FS)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.UpTo(ctx, 600); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO at_server_git_tokens (id, user_id, project_id, session_id, server_id, server_name, repo, expires_at)
		VALUES ('g1', 'u1', 'p1', 's1', 'srv1', 'web', 'o/r', now())`); err != nil {
		t.Fatal(err)
	}
	var write bool
	if err := db.QueryRow(`SELECT write FROM at_server_git_tokens WHERE id = 'g1' AND cleaned_at IS NULL`).Scan(&write); err != nil || write {
		t.Fatalf("row write=%v %v", write, err)
	}
	if _, err := p.DownTo(ctx, 590); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`SELECT 1 FROM at_server_git_tokens`); err == nil {
		t.Fatal("at_server_git_tokens survived down")
	}
}

// TestRoleAgentsMigration: 00610 gives every role one agent per runtime (id = the runtime, the
// first one with model, further ones with their models entry, all with the role's node_ids,
// enabled) and every employee its runtime as agent_id; Down drops both columns.
func TestRoleAgentsMigration(t *testing.T) {
	db := open(t, testdb.URL(t))
	ctx := context.Background()
	p, err := goose.NewProvider(goose.DialectPostgres, db, migrations.FS)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.UpTo(ctx, 600); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`
INSERT INTO at_users (id, email, password_hash) VALUES ('u1', 'a@example.com', 'x');
INSERT INTO at_projects (id, user_id, name) VALUES ('p1', 'u1', 'A');
INSERT INTO at_roles (id, user_id, tier, role, runtime, runtimes, model) VALUES ('r1', 'u1', 'member', 'dev', 'claude', '{claude}', 'opus');
INSERT INTO at_roles (id, user_id, tier, role, runtime, runtimes, model, models, node_ids) VALUES
  ('r2', 'u1', 'member', 'qa', 'codex', '{codex,claude}', 'gpt-x', '{"claude":"sonnet"}', '{n1,n2}');
INSERT INTO at_roles (id, user_id, tier, role, runtime, runtimes) VALUES ('r3', 'u1', 'member', 'ops', 'codex', '{}');
INSERT INTO at_employees (id, project_id, name, tier, role, role_id, runtime, spec) VALUES
  ('e1', 'p1', 'qa-1', 'member', 'qa', 'r2', 'claude', '{"role": "qa"}');`); err != nil {
		t.Fatal(err)
	}
	if _, err := p.UpTo(ctx, 610); err != nil {
		t.Fatal(err)
	}
	want := map[string]string{
		"r1": `[{"id": "claude", "model": "opus", "enabled": true, "runtime": "claude", "node_ids": []}]`,
		"r2": `[{"id": "codex", "model": "gpt-x", "enabled": true, "runtime": "codex", "node_ids": ["n1", "n2"]}, ` +
			`{"id": "claude", "model": "sonnet", "enabled": true, "runtime": "claude", "node_ids": ["n1", "n2"]}]`,
		"r3": `[{"id": "codex", "model": "", "enabled": true, "runtime": "codex", "node_ids": []}]`,
	}
	for id, w := range want {
		var got string
		if err := db.QueryRow(`SELECT agents::text FROM at_roles WHERE id = $1`, id).Scan(&got); err != nil || got != w {
			t.Fatalf("%s agents %s %v\nwant %s", id, got, err, w)
		}
	}
	var agent string
	if err := db.QueryRow(`SELECT agent_id FROM at_employees WHERE id = 'e1'`).Scan(&agent); err != nil || agent != "claude" {
		t.Fatalf("agent_id %q %v", agent, err)
	}
	if _, err := p.DownTo(ctx, 600); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`SELECT agents FROM at_roles`); err == nil {
		t.Fatal("at_roles.agents survived down")
	}
	if _, err := db.Exec(`SELECT agent_id FROM at_employees`); err == nil {
		t.Fatal("at_employees.agent_id survived down")
	}
}

// TestWorkflowDefaultsMigration: 00620 turns is_default into enabled_by_default (TRUE for every
// flow, no longer unique) and each project's pick list into adjustments ({} → none; {none} →
// every flow off; ids → the flows not picked off, gone ids dropped); Down turns them back.
func TestWorkflowDefaultsMigration(t *testing.T) {
	db := open(t, testdb.URL(t))
	ctx := context.Background()
	p, err := goose.NewProvider(goose.DialectPostgres, db, migrations.FS)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.UpTo(ctx, 600); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`
INSERT INTO at_users (id, email, password_hash) VALUES ('u1', 'a@example.com', 'x'), ('u2', 'b@example.com', 'x');
INSERT INTO at_workflows (id, user_id, name, is_default) VALUES ('wa', 'u1', 'a', TRUE), ('wb', 'u1', 'b', FALSE), ('wc', 'u1', 'c', FALSE),
  ('wz', 'u2', 'z', FALSE);
INSERT INTO at_projects (id, user_id, name, workflows) VALUES ('p1', 'u1', 'P1', '{}'), ('p2', 'u1', 'P2', '{none}'),
  ('p3', 'u1', 'P3', '{wb}'), ('p4', 'u1', 'P4', '{wf_gone,wc}');`); err != nil {
		t.Fatal(err)
	}
	if _, err := p.UpTo(ctx, 620); err != nil {
		t.Fatal(err)
	}
	var off int
	if err := db.QueryRow(`SELECT count(*) FROM at_workflows WHERE NOT enabled_by_default`).Scan(&off); err != nil || off != 0 {
		t.Fatalf("flows off by default %d %v", off, err)
	}
	if _, err := db.Exec(`INSERT INTO at_workflows (id, user_id, name) VALUES ('wd', 'u1', 'd')`); err != nil {
		t.Fatalf("a second flow on by default: %v", err)
	}
	if _, err := db.Exec(`SELECT workflows FROM at_projects`); err == nil {
		t.Fatal("at_projects.workflows survived up")
	}
	want := map[string]string{"p1": "{} {}", "p2": "{} {wa,wb,wc}", "p3": "{} {wa,wc}", "p4": "{} {wa,wb}"}
	for id, w := range want {
		var got string
		if err := db.QueryRow(`SELECT workflows_enabled::text || ' ' || workflows_disabled::text FROM at_projects WHERE id = $1`, id).Scan(&got); err != nil || got != w {
			t.Fatalf("%s adjustments %q %v, want %q", id, got, err, w)
		}
	}
	if _, err := db.Exec(`DELETE FROM at_workflows WHERE id = 'wd';
		UPDATE at_workflows SET enabled_by_default = FALSE WHERE id = 'wc';
		UPDATE at_projects SET workflows_enabled = '{wc}' WHERE id = 'p3';
		INSERT INTO at_projects (id, user_id, name, workflows_enabled) VALUES ('p5', 'u1', 'P5', '{wc}')`); err != nil {
		t.Fatal(err)
	}
	if _, err := p.DownTo(ctx, 600); err != nil {
		t.Fatal(err)
	}
	want = map[string]string{"p1": "{wa,wb}", "p2": "{none}", "p3": "{wb,wc}", "p4": "{none}", "p5": "{}"}
	for id, w := range want {
		var got string
		if err := db.QueryRow(`SELECT workflows::text FROM at_projects WHERE id = $1`, id).Scan(&got); err != nil || got != w {
			t.Fatalf("%s picks after down %q %v, want %q", id, got, err, w)
		}
	}
	var defaults int
	if err := db.QueryRow(`SELECT count(*) FROM at_workflows WHERE is_default`).Scan(&defaults); err != nil || defaults != 0 {
		t.Fatalf("defaults after down %d %v", defaults, err)
	}
}

// TestPerfIndexesMigration: 00630 adds the per-thread lookup indexes of the thread view and
// rebuilds at_messages_msg_id partial on what its lookups imply; Down drops the new ones and
// restores 00040's msg_id index, and Up redoes it.
func TestPerfIndexesMigration(t *testing.T) {
	db := open(t, testdb.URL(t))
	ctx := context.Background()
	p, err := goose.NewProvider(goose.DialectPostgres, db, migrations.FS)
	if err != nil {
		t.Fatal(err)
	}
	names := []string{"at_usage_thread", "at_deliverables_thread", "at_questions_thread_open", "at_agent_sessions_thread"}
	state := func() (int, string) {
		var n int
		var msgID string
		if err := db.QueryRow(`SELECT count(*) FILTER (WHERE indexname = ANY($1)),
			COALESCE(max(indexdef) FILTER (WHERE indexname = 'at_messages_msg_id'), '')
			FROM pg_indexes WHERE tablename LIKE 'at_%'`, names).Scan(&n, &msgID); err != nil {
			t.Fatal(err)
		}
		return n, msgID
	}
	const rebuilt, original = "IS NOT NULL", "meta ? 'msg_id'"
	for _, step := range []struct {
		run   func() error
		want  int
		msgID string
	}{
		{func() error { _, err := p.UpTo(ctx, 630); return err }, len(names), rebuilt},
		{func() error { _, err := p.DownTo(ctx, 620); return err }, 0, original},
		{func() error { _, err := p.UpTo(ctx, 630); return err }, len(names), rebuilt},
	} {
		if err := step.run(); err != nil {
			t.Fatal(err)
		}
		if n, def := state(); n != step.want || !strings.Contains(def, step.msgID) {
			t.Fatalf("indexes %d (want %d), msg_id index %q (want %q)", n, step.want, def, step.msgID)
		}
	}
}

// TestWorkflowsSeededMigration: 00640 adds at_users.workflows_seeded_at, NULL for existing users
// (their library gets the built-in templates on its next read); Down drops it.
func TestWorkflowsSeededMigration(t *testing.T) {
	db := open(t, testdb.URL(t))
	ctx := context.Background()
	p, err := goose.NewProvider(goose.DialectPostgres, db, migrations.FS)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.UpTo(ctx, 630); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO at_users (id, email, password_hash) VALUES ('u1', 'a@example.com', 'x')`); err != nil {
		t.Fatal(err)
	}
	if _, err := p.UpTo(ctx, 640); err != nil {
		t.Fatal(err)
	}
	var unseeded bool
	if err := db.QueryRow(`SELECT workflows_seeded_at IS NULL FROM at_users WHERE id = 'u1'`).Scan(&unseeded); err != nil || !unseeded {
		t.Fatalf("existing user seeded %v %v", !unseeded, err)
	}
	if _, err := p.DownTo(ctx, 630); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`SELECT workflows_seeded_at FROM at_users`); err == nil {
		t.Fatal("at_users.workflows_seeded_at survived down")
	}
}

// TestProjectTitleMigration: 00650 adds at_projects.title_source (manual for existing rows, so no
// title is ever generated over them) and title_state; Down drops both.
func TestProjectTitleMigration(t *testing.T) {
	db := open(t, testdb.URL(t))
	ctx := context.Background()
	p, err := goose.NewProvider(goose.DialectPostgres, db, migrations.FS)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.UpTo(ctx, 640); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO at_users (id, email, password_hash) VALUES ('u1', 'a@example.com', 'x')`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO at_projects (id, user_id, name, delivery) VALUES ('p1', 'u1', 'old', '{}')`); err != nil {
		t.Fatal(err)
	}
	if _, err := p.UpTo(ctx, 650); err != nil {
		t.Fatal(err)
	}
	var source, state string
	if err := db.QueryRow(`SELECT title_source, title_state FROM at_projects WHERE id = 'p1'`).Scan(&source, &state); err != nil || source != "manual" || state != "idle" {
		t.Fatalf("existing project %q %q %v", source, state, err)
	}
	if _, err := db.Exec(`UPDATE at_projects SET title_source = 'guessed' WHERE id = 'p1'`); err == nil {
		t.Fatal("title_source accepted an unknown value")
	}
	if _, err := p.DownTo(ctx, 640); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`SELECT title_source FROM at_projects`); err == nil {
		t.Fatal("at_projects.title_source survived down")
	}
}

// TestDropTitleStateMigration: 00660 drops at_projects.title_state and the title model settings
// (sessions are named from replies, #83); Down brings the column back, idle.
func TestDropTitleStateMigration(t *testing.T) {
	db := open(t, testdb.URL(t))
	ctx := context.Background()
	p, err := goose.NewProvider(goose.DialectPostgres, db, migrations.FS)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.UpTo(ctx, 650); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO at_users (id, email, password_hash) VALUES ('u1', 'a@example.com', 'x');
		INSERT INTO at_projects (id, user_id, name, delivery, title_source, title_state) VALUES ('p1', 'u1', 'old', '{}', 'generated', 'failed');
		INSERT INTO at_settings (key, value) VALUES ('title_model', '{"enabled": true}'), ('voice', '{"enabled": true}')`); err != nil {
		t.Fatal(err)
	}
	if _, err := p.UpTo(ctx, 660); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`SELECT title_state FROM at_projects`); err == nil {
		t.Fatal("at_projects.title_state survived up")
	}
	var source, keys string
	if err := db.QueryRow(`SELECT title_source FROM at_projects WHERE id = 'p1'`).Scan(&source); err != nil || source != "generated" {
		t.Fatalf("title_source %q %v", source, err)
	}
	if err := db.QueryRow(`SELECT string_agg(key, ',' ORDER BY key) FROM at_settings WHERE key IN ('title_model', 'voice')`).Scan(&keys); err != nil || keys != "voice" {
		t.Fatalf("settings %q %v", keys, err)
	}
	if _, err := p.DownTo(ctx, 650); err != nil {
		t.Fatal(err)
	}
	var state string
	if err := db.QueryRow(`SELECT title_state FROM at_projects WHERE id = 'p1'`).Scan(&state); err != nil || state != "idle" {
		t.Fatalf("title_state after down %q %v", state, err)
	}
}

// TestProjectSortOrderMigration: 00670 adds at_projects.sort_order, numbered per user newest
// created first (#88); Down drops it.
func TestProjectSortOrderMigration(t *testing.T) {
	db := open(t, testdb.URL(t))
	ctx := context.Background()
	p, err := goose.NewProvider(goose.DialectPostgres, db, migrations.FS)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.UpTo(ctx, 660); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO at_users (id, email, password_hash) VALUES ('u1', 'a@example.com', 'x'), ('u2', 'b@example.com', 'x');
		INSERT INTO at_projects (id, user_id, name, delivery, created_at, updated_at) VALUES
		  ('a', 'u1', 'old', '{}', now() - interval '3 days', now()),
		  ('b', 'u1', 'mid', '{}', now() - interval '2 days', now() - interval '9 days'),
		  ('c', 'u1', 'new', '{}', now() - interval '1 day', now() - interval '5 days'),
		  ('d', 'u2', 'only', '{}', now() - interval '7 days', now())`); err != nil {
		t.Fatal(err)
	}
	if _, err := p.UpTo(ctx, 670); err != nil {
		t.Fatal(err)
	}
	var order string
	if err := db.QueryRow(`SELECT string_agg(user_id || ':' || id || '=' || sort_order, ',' ORDER BY user_id, sort_order) FROM at_projects`).Scan(&order); err != nil || order != "u1:c=0,u1:b=1,u1:a=2,u2:d=0" {
		t.Fatalf("sort_order %q %v", order, err)
	}
	if _, err := p.DownTo(ctx, 660); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`SELECT sort_order FROM at_projects`); err == nil {
		t.Fatal("at_projects.sort_order survived down")
	}
}

// TestRoleBuiltinToolsMigration: 00700 gives every role builtin_tools {"mode":"all","tools":[]}
// (#96); Down drops it.
func TestRoleBuiltinToolsMigration(t *testing.T) {
	db := open(t, testdb.URL(t))
	ctx := context.Background()
	p, err := goose.NewProvider(goose.DialectPostgres, db, migrations.FS)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.UpTo(ctx, 670); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO at_users (id, email, password_hash) VALUES ('u1', 'a@example.com', 'x');
		INSERT INTO at_roles (id, user_id, tier, role, runtime, runtimes, model) VALUES ('r1', 'u1', 'member', 'dev', 'claude', '{claude}', 'opus')`); err != nil {
		t.Fatal(err)
	}
	if _, err := p.UpTo(ctx, 700); err != nil {
		t.Fatal(err)
	}
	var mode, tools string
	if err := db.QueryRow(`SELECT builtin_tools->>'mode', builtin_tools->>'tools' FROM at_roles WHERE id = 'r1'`).Scan(&mode, &tools); err != nil || mode != "all" || tools != "[]" {
		t.Fatalf("builtin_tools %q %q %v", mode, tools, err)
	}
	if _, err := p.DownTo(ctx, 670); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`SELECT builtin_tools FROM at_roles`); err == nil {
		t.Fatal("at_roles.builtin_tools survived down")
	}
}

// TestTaskDepWaitMigration: 00740 gives every task dep_wait 'done' (the rule tasks kept before
// soft dependencies, #113), accepts only submitted / done, and Down drops it.
func TestTaskDepWaitMigration(t *testing.T) {
	db := open(t, testdb.URL(t))
	ctx := context.Background()
	p, err := goose.NewProvider(goose.DialectPostgres, db, migrations.FS)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.UpTo(ctx, 730); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO at_users (id, email, password_hash) VALUES ('u1', 'a@example.com', 'x');
		INSERT INTO at_conversations (id, user_id, title, kind) VALUES ('c1', 'u1', 'c', 'coordinator');
		INSERT INTO at_tasks (conversation_id, id, assignee, instruction, depends_on, status) VALUES ('c1', 't1', 'dev', 'do', '[]', 'pending')`); err != nil {
		t.Fatal(err)
	}
	if _, err := p.UpTo(ctx, 740); err != nil {
		t.Fatal(err)
	}
	var wait string
	if err := db.QueryRow(`SELECT dep_wait FROM at_tasks WHERE id = 't1'`).Scan(&wait); err != nil || wait != "done" {
		t.Fatalf("dep_wait %q %v", wait, err)
	}
	if _, err := db.Exec(`UPDATE at_tasks SET dep_wait = 'submitted' WHERE id = 't1'`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`UPDATE at_tasks SET dep_wait = 'soon' WHERE id = 't1'`); err == nil {
		t.Fatal("dep_wait accepted 'soon'")
	}
	if _, err := p.DownTo(ctx, 730); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`SELECT dep_wait FROM at_tasks`); err == nil {
		t.Fatal("at_tasks.dep_wait survived down")
	}
}

// TestTaskReviewScopeMigration: 00760 gives every task an empty review_scope; Down drops it.
func TestTaskReviewScopeMigration(t *testing.T) {
	db := open(t, testdb.URL(t))
	ctx := context.Background()
	p, err := goose.NewProvider(goose.DialectPostgres, db, migrations.FS)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.UpTo(ctx, 740); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO at_users (id, email, password_hash) VALUES ('u1', 'a@example.com', 'x');
		INSERT INTO at_conversations (id, user_id, title, kind) VALUES ('c1', 'u1', 'c', 'coordinator');
		INSERT INTO at_tasks (conversation_id, id, assignee, instruction, depends_on, status) VALUES ('c1', 't1', 'dev', 'do', '[]', 'review')`); err != nil {
		t.Fatal(err)
	}
	if _, err := p.UpTo(ctx, 760); err != nil {
		t.Fatal(err)
	}
	var scope string
	if err := db.QueryRow(`SELECT review_scope::text FROM at_tasks WHERE id = 't1'`).Scan(&scope); err != nil || scope != "{}" {
		t.Fatalf("review_scope %q %v", scope, err)
	}
	if _, err := p.DownTo(ctx, 740); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`SELECT review_scope FROM at_tasks`); err == nil {
		t.Fatal("at_tasks.review_scope survived down")
	}
}

// eventCase is a message before 00730 and the system event it becomes ("" type: left alone).
type eventCase struct {
	role, author, kind, content, meta string
	want                              core.SystemEvent
	// sameAsText: the backfill must agree with core.EventFromText on this content.
	sameAsText bool
}

var eventCases = []eventCase{
	{"user", "user", "chat", "【定时唤醒：检查 CI】（你用 schedule_create 设置的，id sc_1）\n看两个 PR", `{"system_post":true,"schedule_id":"sc_1","schedule_name":"检查 CI"}`,
		core.SystemEvent{Type: "wake", Title: "检查 CI", Ref: &core.SystemEventRef{ScheduleID: "sc_1"}}, false},
	{"user", "user", "chat", "【定时任务：日报】（原定 12-03 09:00，晚了 6 分钟）\n汇总", `{"schedule_id":"sc_2","schedule_name":"每日日报"}`,
		core.SystemEvent{Type: "schedule", Title: "每日日报", Status: "late", Ref: &core.SystemEventRef{ScheduleID: "sc_2"}}, false},
	{"user", "user", "chat", "汇总今天的进展", `{"schedule_id":"sc_3","schedule_name":"老日报"}`,
		core.SystemEvent{Type: "schedule", Title: "老日报", Ref: &core.SystemEventRef{ScheduleID: "sc_3"}}, false},
	{"system", "platform", "note", "【定时唤醒：等 CI】（你用 schedule_create 设置的，id sc_4）（任务 t2）\n查 CI", `{"to":"dev-1"}`,
		core.SystemEvent{Type: "wake", Title: "等 CI"}, true},
	{"system", "platform", "note", "[Thread #12 · 修复 · 时区 · review] PR 等合并", `{"thread_no":12}`,
		core.SystemEvent{Type: "thread_status", Title: "#12 修复 · 时区", Status: "review", Ref: &core.SystemEventRef{ThreadNo: 12}}, true},
	{"system", "platform", "note", "[Thread #7 · 系统事件]\n把定时唤醒做成紧凑行\n\n讨论串分支：thread/7-work", `{"to":"lead-7"}`,
		core.SystemEvent{Type: "brief", Title: "#7 系统事件", Ref: &core.SystemEventRef{ThreadNo: 7}}, true},
	{"system", "platform", "note", "[Thread #8 · 修复 · 时区]\n修定时器\n\n讨论串分支：thread/8-work", `{"to":"lead-8"}`,
		core.SystemEvent{Type: "brief", Title: "#8 修复 · 时区", Ref: &core.SystemEventRef{ThreadNo: 8}}, true},
	{"system", "platform", "note", "[Thread #7 · 验收未通过] 少了测试", `{"to":"lead-7"}`,
		core.SystemEvent{Type: "check", Title: "#7 验收未通过", Ref: &core.SystemEventRef{ThreadNo: 7}}, true},
	{"system", "platform", "note", "（平台）[Thread #7 · 可以收尾] 请写报告", `{"to":"lead-7"}`,
		core.SystemEvent{Type: "check", Title: "#7 可以收尾", Ref: &core.SystemEventRef{ThreadNo: 7}}, true},
	{"system", "platform", "note", "[Task t3 · dev-2 · done] 改好了", `{"to":"lead-7","result_task":"t3"}`,
		core.SystemEvent{Type: "task", Title: "t3 · dev-2", Status: "done", Ref: &core.SystemEventRef{TaskID: "t3"}}, true},
	{"system", "platform", "note", "[Task t4 · 待领取提醒] 等了 20 分钟", `{"to":"lead-7"}`,
		core.SystemEvent{Type: "task", Title: "t4 · 待领取提醒", Ref: &core.SystemEventRef{TaskID: "t4"}}, true},
	{"system", "platform", "note", "[Task t5 · 设计 · work]\n做原型", `{"to":"dev-4","task_id":"t5"}`,
		core.SystemEvent{Type: "brief", Title: "t5 · 设计 · work", Ref: &core.SystemEventRef{TaskID: "t5"}}, false},
	{"system", "platform", "note", "[Meeting m1 · 开会] 到场：dev-1、dev-2", `{"to":"dev-1"}`,
		core.SystemEvent{Type: "meeting", Title: "m1 · 开会", Ref: &core.SystemEventRef{MeetingID: "m1"}}, false}, // #119: meetings are gone, EventFromText no longer knows them
	{"system", "platform", "note", "[Meeting m1 · dev-1]\n第一轮：我看好 A", `{"to":"dev-2"}`, core.SystemEvent{}, false},
	{"system", "platform", "note", "[Meeting m1 · 目前的记录]\n- 12:00 dev-1：A", `{"to":"dev-3"}`, core.SystemEvent{}, false},
	{"system", "platform", "note", "[Meeting m1 done] 以 dev-2 为底", `{"to":"lead-7","meeting_id":"m1"}`,
		core.SystemEvent{Type: "meeting", Title: "m1 done", Ref: &core.SystemEventRef{MeetingID: "m1"}}, false},
	{"system", "platform", "note", "[Answer to q5] 今晚 22:00", `{}`,
		core.SystemEvent{Type: "answer", Title: "q5", Quote: "今晚 22:00", Ref: &core.SystemEventRef{QuestionID: "q5"}}, true},
	{"system", "platform", "note", "[Question q6 from dev-1 · t2]\n用哪个库？\n(answer with reply_to)", `{"to":"lead-7"}`,
		core.SystemEvent{Type: "question", Title: "q6 · dev-1 · t2", Ref: &core.SystemEventRef{QuestionID: "q6"}}, true},
	{"system", "platform", "note", "[Permission request q7 from dev-1]\n工具：Bash", `{"to":"lead-7"}`,
		core.SystemEvent{Type: "permission", Title: "q7 · dev-1", Ref: &core.SystemEventRef{QuestionID: "q7"}}, true},
	{"user", "user", "chat", "[交付物批注] 对「设计稿」 第 2 版的批注：图标太跳\n换成灰色\n改稿：先 read_deliverable(deliverable_id=dl_1)", `{"to":"dev-4","deliverable_id":"dl_1"}`,
		core.SystemEvent{Type: "comment", Title: "「设计稿」 第 2 版", Quote: "图标太跳\n换成灰色", Ref: &core.SystemEventRef{DeliverableID: "dl_1"}}, false},
	{"system", "platform", "note", "（平台）节点守护进程重启后检查：这个线程仍是运行中", `{"to":"lead-7","stalled":true}`,
		core.SystemEvent{Type: "check", Title: "守护进程重启后检查：没有成员在工作"}, false},
	{"system", "platform", "note", "（平台）Claude 使用限额已重置，请从中断的地方继续未完成的工作。", `{"to":"dev-1"}`,
		core.SystemEvent{Type: "notice", Title: "Claude 使用限额已重置，请从中断的地方继续未完成的工作。"}, true},
	// Left alone: the user's own words, a relay, a schedule note, a forward line, an unknown note.
	{"user", "user", "chat", "【定时任务：我自己打的】", `{}`, core.SystemEvent{}, false},
	{"user", "user", "chat", "[Task t1 · dev-1 · done] 我粘贴来的", `{}`, core.SystemEvent{}, false},
	{"user", "user", "chat", "【定时唤醒：转发的】\n原话", `{"forwarded_from":{"conversation_id":"c0","message_id":1}}`, core.SystemEvent{}, false},
	{"system", "lead-3", "relay", "[Message from thread #3 · x · lead-3]\nhi", `{"relay":{"dir":"in"}}`, core.SystemEvent{}, false},
	{"system", "platform", "note", "lead-7 设置了定时唤醒", `{"schedule_note":true,"schedule_id":"sc_9"}`, core.SystemEvent{}, false},
	{"system", "coordinator", "note", "已转发 2 条消息到 #7", `{"forwarded_to":{"no":7}}`, core.SystemEvent{}, false},
	{"system", "platform", "note", "定时任务到点，讨论串重新打开。", `{"reopened":true}`, core.SystemEvent{}, false},
}

// TestMessageEventsMigration: 00730 turns the platform's messages into system events (#105) with
// the event core.EventFromText gives the same text, leaves the rest alone, changes nothing when
// run again, and Down restores role, kind and author.
func TestMessageEventsMigration(t *testing.T) {
	db := open(t, testdb.URL(t))
	ctx := context.Background()
	p, err := goose.NewProvider(goose.DialectPostgres, db, migrations.FS)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.UpTo(ctx, 700); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO at_users (id, email, password_hash) VALUES ('u1', 'a@example.com', 'x');
		INSERT INTO at_projects (id, user_id, name) VALUES ('p1', 'u1', 'A');
		INSERT INTO at_conversations (id, user_id, title, project_id, kind) VALUES ('c1', 'u1', 'c', 'p1', 'coordinator')`); err != nil {
		t.Fatal(err)
	}
	ids := make([]int64, len(eventCases))
	for i, c := range eventCases {
		if err := db.QueryRow(`INSERT INTO at_messages (conversation_id, role, author, kind, content, meta)
			VALUES ('c1', $1, $2, $3, $4, $5::jsonb) RETURNING id`, c.role, c.author, c.kind, c.content, c.meta).Scan(&ids[i]); err != nil {
			t.Fatal(err)
		}
	}
	before := messageRows(t, db)
	if _, err := p.UpTo(ctx, 730); err != nil {
		t.Fatal(err)
	}
	for i, c := range eventCases {
		var role, author, kind string
		var raw []byte
		if err := db.QueryRow(`SELECT role, author, kind, COALESCE(meta->'event', 'null') FROM at_messages WHERE id = $1`, ids[i]).
			Scan(&role, &author, &kind, &raw); err != nil {
			t.Fatal(err)
		}
		if c.want.Type == "" {
			if kind == "event" || string(raw) != "null" {
				t.Errorf("case %d %q: became %s %s", i, c.content, kind, raw)
			}
			continue
		}
		var got struct {
			core.SystemEvent
			LegacyRole   string `json:"legacy_role"`
			LegacyKind   string `json:"legacy_kind"`
			LegacyAuthor string `json:"legacy_author"`
		}
		if err := json.Unmarshal(raw, &got); err != nil {
			t.Fatal(err)
		}
		wantAuthor := "platform"
		if c.want.Type == "comment" {
			wantAuthor = c.author
		}
		if role != "system" || kind != "event" || author != wantAuthor {
			t.Errorf("case %d %q: %s/%s/%s", i, c.content, role, kind, author)
		}
		if got.LegacyRole != c.role || got.LegacyKind != c.kind || got.LegacyAuthor != c.author {
			t.Errorf("case %d %q: legacy %s/%s/%s", i, c.content, got.LegacyRole, got.LegacyKind, got.LegacyAuthor)
		}
		if !reflect.DeepEqual(got.SystemEvent, c.want) {
			t.Errorf("case %d %q:\n got %+v %+v\nwant %+v %+v", i, c.content, got.SystemEvent, got.Ref, c.want, c.want.Ref)
		}
		if fromText := core.EventFromText(c.content); c.sameAsText && (fromText.Type != got.Type || fromText.Title != got.Title ||
			fromText.Status != got.Status || fromText.Quote != got.Quote) {
			t.Errorf("case %d %q: EventFromText %+v, backfill %+v", i, c.content, fromText, got.SystemEvent)
		}
	}

	// Running the backfill again changes nothing.
	once := messageRows(t, db)
	src, err := os.ReadFile("00730_message_events.sql")
	if err != nil {
		t.Fatal(err)
	}
	up := strings.Split(strings.Split(string(src), "-- +goose StatementBegin")[1], "-- +goose StatementEnd")[0]
	if _, err := db.Exec(up); err != nil {
		t.Fatal(err)
	}
	if again := messageRows(t, db); again != once {
		t.Fatalf("second run changed rows:\n%s\n---\n%s", once, again)
	}

	if _, err := p.DownTo(ctx, 700); err != nil {
		t.Fatal(err)
	}
	if after := messageRows(t, db); after != before {
		t.Fatalf("down did not restore:\n%s\n---\n%s", before, after)
	}
}

// messageRows prints every message row (role, author, kind, meta) in id order.
func messageRows(t *testing.T, db *sql.DB) string {
	t.Helper()
	var out string
	if err := db.QueryRow(`SELECT string_agg(id || ' ' || role || ' ' || author || ' ' || kind || ' ' || meta::text, E'\n' ORDER BY id)
		FROM at_messages`).Scan(&out); err != nil {
		t.Fatal(err)
	}
	return out
}

// TestParallelNoteMigration: 00750 adds at_threads.parallel_note_key (the low-parallelism state
// the lead was told about, #114), NULL on existing threads; Down drops it.
func TestParallelNoteMigration(t *testing.T) {
	db := open(t, testdb.URL(t))
	ctx := context.Background()
	p, err := goose.NewProvider(goose.DialectPostgres, db, migrations.FS)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.UpTo(ctx, 730); err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{
		`INSERT INTO at_users (id, email, password_hash) VALUES ('u1', 'a@example.com', 'x')`,
		`INSERT INTO at_projects (id, user_id, name, delivery) VALUES ('p1', 'u1', 'p', '{}')`,
		`INSERT INTO at_conversations (id, user_id, title, project_id, kind) VALUES ('th1', 'u1', 't', 'p1', 'thread')`,
		`INSERT INTO at_threads (id, project_id, user_id, no, title) VALUES ('th1', 'p1', 'u1', 1, 't')`,
	} {
		if _, err := db.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := p.UpTo(ctx, 750); err != nil {
		t.Fatal(err)
	}
	var key sql.NullString
	if err := db.QueryRow(`SELECT parallel_note_key FROM at_threads WHERE id = 'th1'`).Scan(&key); err != nil || key.Valid {
		t.Fatalf("existing thread %v %v", key, err)
	}
	if _, err := p.DownTo(ctx, 730); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`SELECT parallel_note_key FROM at_threads`); err == nil {
		t.Fatal("at_threads.parallel_note_key survived down")
	}
}

// TestNodeUpgradeMigration: 00770 adds at_nodes.upgrade (the last update's progress, #118 G6),
// NULL on existing nodes; Down drops it.
func TestNodeUpgradeMigration(t *testing.T) {
	db := open(t, testdb.URL(t))
	ctx := context.Background()
	p, err := goose.NewProvider(goose.DialectPostgres, db, migrations.FS)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.UpTo(ctx, 760); err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{
		`INSERT INTO at_users (id, email, password_hash) VALUES ('u1', 'a@example.com', 'x')`,
		`INSERT INTO at_nodes (id, user_id, name, token_hash) VALUES ('n1', 'u1', 'n', 'h')`,
	} {
		if _, err := db.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := p.UpTo(ctx, 770); err != nil {
		t.Fatal(err)
	}
	var up sql.NullString
	if err := db.QueryRow(`SELECT upgrade FROM at_nodes WHERE id = 'n1'`).Scan(&up); err != nil || up.Valid {
		t.Fatalf("existing node %v %v", up, err)
	}
	if _, err := p.DownTo(ctx, 760); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`SELECT upgrade FROM at_nodes`); err == nil {
		t.Fatal("at_nodes.upgrade survived down")
	}
}

// TestAgentRunsMigration: 00800 adds at_agent_runs (thread-local handle), lets a session belong to
// a run instead of an employee (exactly one of the two) and the per-thread cap (default 8);
// Down drops the run sessions, the column, the table and the cap.
func TestAgentRunsMigration(t *testing.T) {
	db := open(t, testdb.URL(t))
	ctx := context.Background()
	p, err := goose.NewProvider(goose.DialectPostgres, db, migrations.FS)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.UpTo(ctx, 760); err != nil {
		t.Fatal(err)
	}
	exec := func(qs ...string) {
		t.Helper()
		for _, q := range qs {
			if _, err := db.Exec(q); err != nil {
				t.Fatalf("%s: %v", q, err)
			}
		}
	}
	exec(`INSERT INTO at_users (id, email, password_hash) VALUES ('u1', 'a@example.com', 'x')`,
		`INSERT INTO at_projects (id, user_id, name, delivery) VALUES ('p1', 'u1', 'p', '{}')`,
		`INSERT INTO at_conversations (id, user_id, title, project_id, kind) VALUES ('th1', 'u1', 't', 'p1', 'thread')`,
		`INSERT INTO at_threads (id, project_id, user_id, no, title) VALUES ('th1', 'p1', 'u1', 1, 't')`,
		`INSERT INTO at_employees (id, project_id, name, tier, role, runtime, spec) VALUES ('e1', 'p1', 'dev-1', 'member', 'dev', 'claude', '{}')`,
		`INSERT INTO at_agent_sessions (id, employee_id, runtime, cwd) VALUES ('s1', 'e1', 'claude', '/w')`)
	if _, err := p.UpTo(ctx, 800); err != nil {
		t.Fatal(err)
	}
	var perThread int
	if err := db.QueryRow(`SELECT agent_runs_per_thread FROM at_projects WHERE id = 'p1'`).Scan(&perThread); err != nil || perThread != 8 {
		t.Fatalf("per-thread cap %d %v", perThread, err)
	}
	exec(`INSERT INTO at_agent_runs (id, thread_id, project_id, user_id, handle, def_kind, def_name, instruction)
		VALUES ('r1', 'th1', 'p1', 'u1', 'a1', 'role', 'dev', 'x')`,
		`INSERT INTO at_agent_sessions (id, run_id, runtime, cwd) VALUES ('s2', 'r1', 'claude', '/w')`)
	for _, q := range []string{
		`INSERT INTO at_agent_runs (id, thread_id, project_id, user_id, handle, def_kind, def_name, instruction)
			VALUES ('r2', 'th1', 'p1', 'u1', 'a1', 'role', 'dev', 'x')`,
		`INSERT INTO at_agent_runs (id, thread_id, project_id, user_id, handle, def_kind, def_name, instruction, status)
			VALUES ('r3', 'th1', 'p1', 'u1', 'a3', 'role', 'dev', 'x', 'blocked')`,
		`INSERT INTO at_agent_sessions (id, runtime, cwd) VALUES ('s3', 'claude', '/w')`,
		`INSERT INTO at_agent_sessions (id, employee_id, run_id, runtime, cwd) VALUES ('s4', 'e1', 'r1', 'claude', '/w')`,
		`INSERT INTO at_agent_sessions (id, run_id, runtime, cwd) VALUES ('s5', 'r1', 'claude', '/w')`,
	} {
		if _, err := db.Exec(q); err == nil {
			t.Fatalf("accepted: %s", q)
		}
	}
	if _, err := p.DownTo(ctx, 760); err != nil {
		t.Fatal(err)
	}
	var n int
	if err := db.QueryRow(`SELECT count(*) FROM at_agent_sessions`).Scan(&n); err != nil || n != 1 {
		t.Fatalf("sessions after down %d %v", n, err)
	}
	for _, q := range []string{`SELECT 1 FROM at_agent_runs`, `SELECT run_id FROM at_agent_sessions`, `SELECT agent_runs_per_thread FROM at_projects`} {
		if _, err := db.Exec(q); err == nil {
			t.Fatalf("survived down: %s", q)
		}
	}
}

// TestMergeBranchMigration: 00820 adds at_merge_queue.handle (merge_branch's mg<n>), nullable so
// the task queue's rows stay as they are, and Down drops it again.
func TestMergeBranchMigration(t *testing.T) {
	db := open(t, testdb.URL(t))
	ctx := context.Background()
	p, err := goose.NewProvider(goose.DialectPostgres, db, migrations.FS)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.UpTo(ctx, 800); err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{`INSERT INTO at_users (id, email, password_hash) VALUES ('u1', 'a@example.com', 'x')`,
		`INSERT INTO at_projects (id, user_id, name, delivery) VALUES ('p1', 'u1', 'p', '{}')`,
		`INSERT INTO at_conversations (id, user_id, title, project_id, kind) VALUES ('th1', 'u1', 't', 'p1', 'thread')`,
		`INSERT INTO at_threads (id, project_id, user_id, no, title) VALUES ('th1', 'p1', 'u1', 1, 't')`,
		`INSERT INTO at_merge_queue (id, thread_id, employee, head_branch) VALUES ('mq1', 'th1', 'dev-1', 'thread/1/dev-1')`} {
		if _, err := db.Exec(q); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	if _, err := p.UpTo(ctx, 820); err != nil {
		t.Fatal(err)
	}
	var handle *string
	if err := db.QueryRow(`SELECT handle FROM at_merge_queue WHERE id = 'mq1'`).Scan(&handle); err != nil || handle != nil {
		t.Fatalf("old row handle %v %v", handle, err)
	}
	if _, err := db.Exec(`INSERT INTO at_merge_queue (id, thread_id, employee, head_branch, handle, status)
		VALUES ('mq2', 'th1', 'lead-1', 'thread/1/agent/a1', 'mg1', 'merged')`); err != nil {
		t.Fatal(err)
	}
	if _, err := p.DownTo(ctx, 800); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`SELECT handle FROM at_merge_queue`); err == nil {
		t.Fatal("handle survived Down")
	}
}

// TestRetireTasksMigration: 00830 cancels the open tasks of open threads (meetings and group
// candidates too), their schedules and the task queue's unfinished entries, leaves finished tasks,
// ended threads and merge_branch rows alone, and lists per thread what its lead is told.
func TestRetireTasksMigration(t *testing.T) {
	db := open(t, testdb.URL(t))
	ctx := context.Background()
	p, err := goose.NewProvider(goose.DialectPostgres, db, migrations.FS)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.UpTo(ctx, 820); err != nil {
		t.Fatal(err)
	}
	exec := func(qs ...string) {
		t.Helper()
		for _, q := range qs {
			if _, err := db.Exec(q); err != nil {
				t.Fatalf("%s: %v", q, err)
			}
		}
	}
	exec(`INSERT INTO at_users (id, email, password_hash) VALUES ('u1', 'a@example.com', 'x')`,
		`INSERT INTO at_projects (id, user_id, name, delivery) VALUES ('p1', 'u1', 'p', '{}')`,
		`INSERT INTO at_conversations (id, user_id, title, project_id, kind) VALUES ('th1', 'u1', 't', 'p1', 'thread'), ('th2', 'u1', 't', 'p1', 'thread')`,
		`INSERT INTO at_threads (id, project_id, user_id, no, title, status) VALUES ('th1', 'p1', 'u1', 1, 't', 'running'), ('th2', 'p1', 'u1', 2, 't', 'done')`,
		`INSERT INTO at_tasks (conversation_id, id, thread_id, assignee, instruction, depends_on, status, claimed_by, kind, task_group, target_branch) VALUES
			('th1', 't10', 'th1', 'dev', 'x', '[]', 'running', 'dev-1', 'work', '', ''),
			('th1', 't2', 'th1', 'dev', 'x', '[]', 'review', 'dev-2', 'work', 'g1', ''),
			('th1', 't3', 'th1', 'dev', 'x', '[]', 'pending', '', 'meeting', '', ''),
			('th1', 't4', 'th1', 'dev', 'x', '[]', 'blocked', 'dev-1', 'work', '', 'panel/x'),
			('th1', 't5', 'th1', 'dev', 'x', '[]', 'done', 'dev-3', 'work', '', ''),
			('th2', 't1', 'th2', 'dev', 'x', '[]', 'running', 'dev-1', 'work', '', '')`,
		`INSERT INTO at_schedules (id, project_id, thread_id, task_id, name, cron, message, kind, run_at) VALUES
			('sc1', 'p1', 'th1', 't10', 'w', '', 'y', 'once', now() + interval '1 hour')`,
		`INSERT INTO at_merge_queue (id, thread_id, employee, head_branch, status, handle) VALUES
			('mq1', 'th1', 'dev-1', 'thread/1/dev-1', 'queued', NULL),
			('mq2', 'th1', 'dev-2', 'thread/1/dev-2', 'conflict', NULL),
			('mq3', 'th1', 'lead-1', 'thread/1/agent/a1', 'queued', 'mg1'),
			('mq4', 'th1', 'dev-3', 'thread/1/dev-3', 'merged', NULL),
			('mq5', 'th2', 'dev-1', 'thread/2/dev-1', 'queued', NULL)`)
	if _, err := p.UpTo(ctx, 830); err != nil {
		t.Fatal(err)
	}
	var tasks, queue, sched string
	if err := db.QueryRow(`SELECT string_agg(conversation_id || '/' || id || '=' || status, ' ' ORDER BY conversation_id, id) FROM at_tasks`).Scan(&tasks); err != nil {
		t.Fatal(err)
	}
	if want := "th1/t10=cancelled th1/t2=cancelled th1/t3=cancelled th1/t4=cancelled th1/t5=done th2/t1=running"; tasks != want {
		t.Fatalf("tasks %s", tasks)
	}
	if err := db.QueryRow(`SELECT string_agg(id || '=' || status, ' ' ORDER BY id) FROM at_merge_queue`).Scan(&queue); err != nil {
		t.Fatal(err)
	}
	if want := "mq1=cancelled mq2=cancelled mq3=queued mq4=merged mq5=queued"; queue != want {
		t.Fatalf("queue %s", queue)
	}
	if err := db.QueryRow(`SELECT status FROM at_schedules WHERE id = 'sc1'`).Scan(&sched); err != nil || sched != "cancelled" {
		t.Fatalf("schedule %s %v", sched, err)
	}
	var thread, ids, members string
	if err := db.QueryRow(`SELECT thread_id, task_ids::text, members::text FROM at_task_retirements`).Scan(&thread, &ids, &members); err != nil {
		t.Fatal(err)
	}
	if thread != "th1" || ids != `["t2", "t3", "t4", "t10"]` || members != `["dev-1", "dev-2"]` {
		t.Fatalf("retirement %s %s %s", thread, ids, members)
	}
	if _, err := p.DownTo(ctx, 820); err != nil {
		t.Fatal(err)
	}
	if err := db.QueryRow(`SELECT status FROM at_tasks WHERE id = 't10'`).Scan(&sched); err != nil || sched != "cancelled" {
		t.Fatalf("down restored %s %v", sched, err)
	}
	if _, err := db.Exec(`SELECT 1 FROM at_task_retirements`); err == nil {
		t.Fatal("at_task_retirements survived Down")
	}
}

// TestAgentRunWaitsMigration: 00810 gives runs their wait_agents set (default none) and schedules
// an optional run that goes with it (a run's own wake-up: target member with the run instead of an
// employee and task); Down drops both columns.
func TestAgentRunWaitsMigration(t *testing.T) {
	db := open(t, testdb.URL(t))
	ctx := context.Background()
	p, err := goose.NewProvider(goose.DialectPostgres, db, migrations.FS)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.UpTo(ctx, 810); err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{`INSERT INTO at_users (id, email, password_hash) VALUES ('u1', 'a@example.com', 'x')`,
		`INSERT INTO at_projects (id, user_id, name, delivery) VALUES ('p1', 'u1', 'p', '{}')`,
		`INSERT INTO at_conversations (id, user_id, title, project_id, kind) VALUES ('th1', 'u1', 't', 'p1', 'thread')`,
		`INSERT INTO at_threads (id, project_id, user_id, no, title) VALUES ('th1', 'p1', 'u1', 1, 't')`,
		`INSERT INTO at_agent_runs (id, thread_id, project_id, user_id, handle, def_kind, def_name, instruction)
			VALUES ('r1', 'th1', 'p1', 'u1', 'a1', 'role', 'dev', 'x')`,
		`INSERT INTO at_schedules (id, project_id, name, cron, message, kind, run_at, target, thread_id, run_id, created_by)
			VALUES ('sc1', 'p1', 'n', '', 'm', 'once', now(), 'member', 'th1', 'r1', 'member')`} {
		if _, err := db.Exec(q); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	if _, err := db.Exec(`INSERT INTO at_schedules (id, project_id, name, cron, message, kind, run_at, target, thread_id, created_by)
		VALUES ('sc2', 'p1', 'n', '', 'm', 'once', now(), 'member', 'th1', 'member')`); err == nil {
		t.Fatal("a member wake-up without employee nor run")
	}
	var wait string
	if err := db.QueryRow(`SELECT wait_id FROM at_agent_runs WHERE id = 'r1'`).Scan(&wait); err != nil || wait != "" {
		t.Fatalf("wait_id %q %v", wait, err)
	}
	if _, err := db.Exec(`DELETE FROM at_agent_runs WHERE id = 'r1'`); err != nil {
		t.Fatal(err)
	}
	var n int
	if err := db.QueryRow(`SELECT count(*) FROM at_schedules`).Scan(&n); err != nil || n != 0 {
		t.Fatalf("schedules of a deleted run: %d %v", n, err)
	}
	if _, err := p.DownTo(ctx, 800); err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{`SELECT wait_id FROM at_agent_runs`, `SELECT run_id FROM at_schedules`} {
		if _, err := db.Exec(q); err == nil {
			t.Fatalf("survived down: %s", q)
		}
	}
}

// TestReadOnlyNotGateMigration: 00850 makes roles with gate review / decision read_only explicitly
// (templates, employees' copies, thread snapshots) and leaves the others alone.
func TestReadOnlyNotGateMigration(t *testing.T) {
	db := open(t, testdb.URL(t))
	ctx := context.Background()
	p, err := goose.NewProvider(goose.DialectPostgres, db, migrations.FS)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.UpTo(ctx, 830); err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{`INSERT INTO at_users (id, email, password_hash) VALUES ('u1', 'a@example.com', 'x')`,
		`INSERT INTO at_projects (id, user_id, name, delivery) VALUES ('p1', 'u1', 'p', '{}')`,
		`INSERT INTO at_roles (id, user_id, tier, role, gate, read_only) VALUES ('r1', 'u1', 'member', 'reviewer', 'review', false),
			('r2', 'u1', 'member', 'dev', '', false), ('r3', 'u1', 'member', 'judge', 'decision', false)`,
		`INSERT INTO at_employees (id, project_id, name, tier, role, runtime, spec) VALUES
			('e1', 'p1', 'reviewer-1', 'member', 'reviewer', 'claude', '{"role":"reviewer","gate":"review"}'),
			('e2', 'p1', 'dev-1', 'member', 'dev', 'claude', '{"role":"dev","gate":"","read_only":false}')`,
		`INSERT INTO at_conversations (id, user_id, title, project_id, kind) VALUES ('th1', 'u1', 't', 'p1', 'thread')`,
		`INSERT INTO at_threads (id, project_id, user_id, no, title, roles_snapshot) VALUES ('th1', 'p1', 'u1', 1, 't',
			'[{"role":"dev","gate":""},{"role":"reviewer","gate":"review","read_only":false}]')`} {
		if _, err := db.Exec(q); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	if _, err := p.UpTo(ctx, 850); err != nil {
		t.Fatal(err)
	}
	var roles, emps, snap string
	if err := db.QueryRow(`SELECT string_agg(role || '=' || read_only::text, ',' ORDER BY role) FROM at_roles`).Scan(&roles); err != nil ||
		roles != "dev=false,judge=true,reviewer=true" {
		t.Fatalf("roles %q %v", roles, err)
	}
	if err := db.QueryRow(`SELECT string_agg(name || '=' || COALESCE(spec->>'read_only', '-'), ',' ORDER BY name) FROM at_employees`).Scan(&emps); err != nil ||
		emps != "dev-1=false,reviewer-1=true" {
		t.Fatalf("employees %q %v", emps, err)
	}
	if err := db.QueryRow(`SELECT string_agg((r->>'role') || '=' || COALESCE(r->>'read_only', '-'), ',' ORDER BY i)
		FROM at_threads, jsonb_array_elements(roles_snapshot) WITH ORDINALITY AS e(r, i)`).Scan(&snap); err != nil || snap != "dev=-,reviewer=true" {
		t.Fatalf("snapshot %q %v", snap, err)
	}
}

// TestSessionThreadCascadeMigration: 00860 makes at_agent_sessions.thread_id ON DELETE CASCADE
// (a deleted thread takes its sessions), and Down puts SET NULL back.
func TestSessionThreadCascadeMigration(t *testing.T) {
	db := open(t, testdb.URL(t))
	ctx := context.Background()
	p, err := goose.NewProvider(goose.DialectPostgres, db, migrations.FS)
	if err != nil {
		t.Fatal(err)
	}
	rule := func() string {
		t.Helper()
		var r string
		if err := db.QueryRow(`SELECT confdeltype FROM pg_constraint WHERE conname = 'at_agent_sessions_thread_id_fkey'`).Scan(&r); err != nil {
			t.Fatal(err)
		}
		return r
	}
	if _, err := p.UpTo(ctx, 860); err != nil {
		t.Fatal(err)
	}
	if r := rule(); r != "c" {
		t.Fatalf("up: on delete %q", r)
	}
	if _, err := p.DownTo(ctx, 850); err != nil {
		t.Fatal(err)
	}
	if r := rule(); r != "n" {
		t.Fatalf("down: on delete %q", r)
	}
}

// TestRolePlatformOnlyMigration: 00870 adds at_roles.platform_only and makes the implied profiles
// explicit: coordinators platform_only, leads read_only (templates, project copies, employees'
// copies, thread snapshots), a session's employee (solo lead) and members untouched; Down drops it.
func TestRolePlatformOnlyMigration(t *testing.T) {
	db := open(t, testdb.URL(t))
	ctx := context.Background()
	p, err := goose.NewProvider(goose.DialectPostgres, db, migrations.FS)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.UpTo(ctx, 860); err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{`INSERT INTO at_users (id, email, password_hash) VALUES ('u1', 'a@example.com', 'x')`,
		`INSERT INTO at_projects (id, user_id, name, delivery) VALUES ('p1', 'u1', 'p', '{}')`,
		`INSERT INTO at_roles (id, user_id, project_id, tier, role, read_only) VALUES ('r1', 'u1', NULL, 'coordinator', 'coordinator', false),
			('r2', 'u1', NULL, 'lead', 'lead', false), ('r3', 'u1', NULL, 'member', 'dev', false),
			('r4', 'u1', NULL, 'member', 'rev', true), ('r5', 'u1', 'p1', 'lead', 'lead', false)`,
		`INSERT INTO at_employees (id, project_id, name, tier, role, runtime, spec) VALUES
			('e1', 'p1', 'coordinator', 'coordinator', 'coordinator', 'claude', '{"role":"coordinator"}'),
			('e2', 'p1', 'lead-1', 'lead', 'lead', 'claude', '{"role":"lead","read_only":false}'),
			('e3', 'p1', 'solo-1', 'lead', 'solo', 'claude', '{"role":"solo","solo":true}'),
			('e4', 'p1', 'dev-1', 'member', 'dev', 'claude', '{"role":"dev"}')`,
		`INSERT INTO at_conversations (id, user_id, title, project_id, kind) VALUES ('th1', 'u1', 't', 'p1', 'thread'), ('th2', 'u1', 't', 'p1', 'thread')`,
		`INSERT INTO at_threads (id, project_id, user_id, no, title, roles_snapshot) VALUES
			('th1', 'p1', 'u1', 1, 't', '[{"tier":"lead","role":"lead"},{"tier":"member","role":"dev"}]'),
			('th2', 'p1', 'u1', 2, 't', '[{"tier":"lead","role":"solo","solo":true}]')`} {
		if _, err := db.Exec(q); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	if _, err := p.UpTo(ctx, 870); err != nil {
		t.Fatal(err)
	}
	var roles, emps, snap string
	if err := db.QueryRow(`SELECT string_agg(id || '=' || read_only::text || '/' || platform_only::text, ',' ORDER BY id) FROM at_roles`).Scan(&roles); err != nil ||
		roles != "r1=false/true,r2=true/false,r3=false/false,r4=true/false,r5=true/false" {
		t.Fatalf("roles %q %v", roles, err)
	}
	if err := db.QueryRow(`SELECT string_agg(name || '=' || COALESCE(spec->>'read_only', '-') || '/' || COALESCE(spec->>'platform_only', '-'), ',' ORDER BY name)
		FROM at_employees`).Scan(&emps); err != nil ||
		emps != "coordinator=-/true,dev-1=-/-,lead-1=true/-,solo-1=-/-" {
		t.Fatalf("employees %q %v", emps, err)
	}
	if err := db.QueryRow(`SELECT string_agg((r->>'role') || '=' || COALESCE(r->>'read_only', '-'), ',' ORDER BY t.no, i)
		FROM at_threads t, jsonb_array_elements(roles_snapshot) WITH ORDINALITY AS e(r, i)`).Scan(&snap); err != nil || snap != "lead=true,dev=-,solo=-" {
		t.Fatalf("snapshot %q %v", snap, err)
	}
	if _, err := p.DownTo(ctx, 860); err != nil {
		t.Fatal(err)
	}
	var cols int
	if err := db.QueryRow(`SELECT count(*) FROM information_schema.columns WHERE table_name = 'at_roles' AND column_name = 'platform_only'`).Scan(&cols); err != nil || cols != 0 {
		t.Fatalf("down: platform_only columns %d %v", cols, err)
	}
	if err := db.QueryRow(`SELECT count(*) FROM at_employees WHERE spec ? 'platform_only'`).Scan(&cols); err != nil || cols != 0 {
		t.Fatalf("down: employees with platform_only %d %v", cols, err)
	}
}

// TestRetireProjectStaffMigration: 00880 deactivates the project-level members (not a session's
// employee nor a thread's own rows), closes their open sessions and cancels those sessions' running
// tool calls; other sessions stay open. Down changes nothing.
func TestRetireProjectStaffMigration(t *testing.T) {
	db := open(t, testdb.URL(t))
	ctx := context.Background()
	p, err := goose.NewProvider(goose.DialectPostgres, db, migrations.FS)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.UpTo(ctx, 870); err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{`INSERT INTO at_users (id, email, password_hash) VALUES ('u1', 'a@example.com', 'x')`,
		`INSERT INTO at_projects (id, user_id, name, delivery) VALUES ('p1', 'u1', 'p', '{}')`,
		`INSERT INTO at_conversations (id, user_id, title, project_id, kind) VALUES ('th1', 'u1', 't', 'p1', 'thread')`,
		`INSERT INTO at_threads (id, project_id, user_id, no, title) VALUES ('th1', 'p1', 'u1', 1, 't')`,
		`INSERT INTO at_employees (id, project_id, thread_id, name, tier, role, runtime, spec, active) VALUES
			('e1', 'p1', NULL, 'dev-1', 'member', 'dev', 'claude', '{"role":"dev"}', true),
			('e2', 'p1', NULL, 'dev-2', 'member', 'dev', 'claude', '{"role":"dev"}', false),
			('e3', 'p1', 'th1', 'dev-3', 'member', 'dev', 'claude', '{"role":"dev"}', true),
			('e4', 'p1', NULL, 'solo-1', 'member', 'solo', 'claude', '{"role":"solo","solo":true}', true),
			('e5', 'p1', 'th1', 'lead-1', 'lead', 'lead', 'claude', '{"role":"lead"}', true)`,
		`INSERT INTO at_agent_sessions (id, employee_id, runtime, cwd, state) VALUES
			('s1', 'e1', 'claude', 'x', 'idle'), ('s5', 'e5', 'claude', 'x', 'idle')`,
		`INSERT INTO at_tool_calls (session_id, call_id, tool, args, status) VALUES
			('s1', 'c1', 'report_progress', '{}', 'running'), ('s5', 'c5', 'report_progress', '{}', 'running')`} {
		if _, err := db.Exec(q); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	state := func() string {
		t.Helper()
		var emps, sessions, calls string
		if err := db.QueryRow(`SELECT string_agg(name || '=' || active::text, ',' ORDER BY name) FROM at_employees`).Scan(&emps); err != nil {
			t.Fatal(err)
		}
		if err := db.QueryRow(`SELECT string_agg(id || '=' || state || '/' || close_reason, ',' ORDER BY id) FROM at_agent_sessions`).Scan(&sessions); err != nil {
			t.Fatal(err)
		}
		if err := db.QueryRow(`SELECT string_agg(call_id || '=' || status, ',' ORDER BY call_id) FROM at_tool_calls`).Scan(&calls); err != nil {
			t.Fatal(err)
		}
		return emps + " " + sessions + " " + calls
	}
	if _, err := p.UpTo(ctx, 880); err != nil {
		t.Fatal(err)
	}
	want := "dev-1=false,dev-2=false,dev-3=true,lead-1=true,solo-1=true s1=closed/employee_removed,s5=idle/ c1=cancelled,c5=running"
	if got := state(); got != want {
		t.Fatalf("up:\n%s\nwant\n%s", got, want)
	}
	if _, err := p.DownTo(ctx, 870); err != nil {
		t.Fatal(err)
	}
	if got := state(); got != want {
		t.Fatalf("down changed %s", got)
	}
}

// TestCoordinatorAnyRuntimeMigration: 00890 drops 00010's CHECK that kept the coordinator on Claude
// (and only it); Down puts such a coordinator back on Claude and restores the CHECK.
func TestCoordinatorAnyRuntimeMigration(t *testing.T) {
	db := open(t, testdb.URL(t))
	ctx := context.Background()
	p, err := goose.NewProvider(goose.DialectPostgres, db, migrations.FS)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.UpTo(ctx, 880); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO at_users (id, email, password_hash) VALUES ('u1', 'a@example.com', 'x')`); err != nil {
		t.Fatal(err)
	}
	coordinator := `INSERT INTO at_roles (id, user_id, tier, role, runtime) VALUES ('r1', 'u1', 'coordinator', 'coordinator', 'codex')`
	if _, err := db.Exec(coordinator); err == nil {
		t.Fatal("880 accepted a Codex coordinator")
	}
	if _, err := p.UpTo(ctx, 890); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(coordinator); err != nil {
		t.Fatalf("Codex coordinator: %v", err)
	}
	var checks int
	if err := db.QueryRow(`SELECT count(*) FROM pg_constraint WHERE conrelid = 'at_roles'::regclass AND contype = 'c'
		AND conname IN ('at_roles_tier_check', 'at_roles_runtime_check', 'at_roles_permission_mode')`).Scan(&checks); err != nil || checks != 3 {
		t.Fatalf("other checks %d %v", checks, err)
	}
	if _, err := p.DownTo(ctx, 880); err != nil {
		t.Fatal(err)
	}
	var runtime string
	if err := db.QueryRow(`SELECT runtime FROM at_roles WHERE id = 'r1'`).Scan(&runtime); err != nil || runtime != "claude" {
		t.Fatalf("down runtime %q %v", runtime, err)
	}
	if _, err := db.Exec(`UPDATE at_roles SET runtime = 'codex' WHERE id = 'r1'`); err == nil {
		t.Fatal("down did not restore the check")
	}
}

// TestNotificationsMigration: 00900 adds the notification tables; a push device goes with the login
// session it was registered from, an item is notified once per source, and Down drops them all.
func TestNotificationsMigration(t *testing.T) {
	db := open(t, testdb.URL(t))
	ctx := context.Background()
	p, err := goose.NewProvider(goose.DialectPostgres, db, migrations.FS)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.UpTo(ctx, 900); err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{
		`INSERT INTO at_users (id, email, password_hash) VALUES ('u1', 'a@example.com', 'x')`,
		`INSERT INTO at_sessions (token_hash, user_id, expires_at) VALUES ('h1', 'u1', now() + interval '1 day')`,
		`INSERT INTO at_projects (id, user_id, name) VALUES ('p1', 'u1', 'P')`,
		`INSERT INTO at_push_devices (id, user_id, session_id, platform, token_hash, sealed) VALUES
			('d1', 'u1', 'h1', 'ios', 't1', '{}'), ('d2', 'u1', NULL, 'web', 't2', '{}')`,
		`INSERT INTO at_notification_items (id, user_id, project_id, conversation_id, collapse_key, kind, source_id, summary, url, status)
			VALUES ('n1', 'u1', 'p1', 'c1', 'conv:c1', 'question', 'q:c1:q1', 's', '/', 'pending')`,
		`INSERT INTO at_user_notification_prefs (user_id) VALUES ('u1')`,
	} {
		if _, err := db.Exec(q); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	if _, err := db.Exec(`INSERT INTO at_notification_items (id, user_id, project_id, conversation_id, collapse_key, kind, source_id, summary, url, status)
		VALUES ('n2', 'u1', 'p1', 'c1', 'conv:c1', 'question', 'q:c1:q1', 's', '/', 'pending')`); err == nil {
		t.Fatal("a source was recorded twice")
	}
	var dnd string
	if err := db.QueryRow(`SELECT dnd->>'timezone' FROM at_user_notification_prefs WHERE user_id = 'u1'`).Scan(&dnd); err != nil || dnd != "Asia/Shanghai" {
		t.Fatalf("dnd default %q %v", dnd, err)
	}
	if _, err := db.Exec(`DELETE FROM at_sessions WHERE token_hash = 'h1'`); err != nil {
		t.Fatal(err)
	}
	var devices string
	if err := db.QueryRow(`SELECT string_agg(id, ',' ORDER BY id) FROM at_push_devices`).Scan(&devices); err != nil || devices != "d2" {
		t.Fatalf("devices after sign-out %q %v", devices, err)
	}
	if _, err := p.DownTo(ctx, 890); err != nil {
		t.Fatal(err)
	}
	var left int
	if err := db.QueryRow(`SELECT count(*) FROM pg_tables WHERE tablename IN ('at_push_devices', 'at_notification_items',
		'at_notification_audit', 'at_user_notification_prefs')`).Scan(&left); err != nil || left != 0 {
		t.Fatalf("tables left %d %v", left, err)
	}
}

// TestAgentRunEntriesMigration: 00910 adds a run's conversation entries; they go with their run and
// Down drops the table.
func TestAgentRunEntriesMigration(t *testing.T) {
	db := open(t, testdb.URL(t))
	ctx := context.Background()
	p, err := goose.NewProvider(goose.DialectPostgres, db, migrations.FS)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.UpTo(ctx, 910); err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{
		`INSERT INTO at_users (id, email, password_hash) VALUES ('u1', 'a@example.com', 'x')`,
		`INSERT INTO at_projects (id, user_id, name, delivery) VALUES ('p1', 'u1', 'p', '{}')`,
		`INSERT INTO at_conversations (id, user_id, title, project_id, kind) VALUES ('th1', 'u1', 't', 'p1', 'thread')`,
		`INSERT INTO at_threads (id, project_id, user_id, no, title) VALUES ('th1', 'p1', 'u1', 1, 't')`,
		`INSERT INTO at_agent_runs (id, thread_id, project_id, user_id, handle, def_kind, def_name, instruction)
			VALUES ('r1', 'th1', 'p1', 'u1', 'a1', 'role', 'dev', 'x')`,
		`INSERT INTO at_agent_run_entries (run_id, kind, role, content) VALUES ('r1', 'message', 'lead', 'x')`,
		`INSERT INTO at_agent_run_entries (run_id, kind, tool, tool_use_id, input) VALUES ('r1', 'tool', 'Bash', 'tu1', 'ls')`,
	} {
		if _, err := db.Exec(q); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	var ok *bool
	if err := db.QueryRow(`SELECT ok FROM at_agent_run_entries WHERE tool_use_id = 'tu1'`).Scan(&ok); err != nil || ok != nil {
		t.Fatalf("ok %v %v", ok, err)
	}
	if _, err := db.Exec(`DELETE FROM at_agent_runs WHERE id = 'r1'`); err != nil {
		t.Fatal(err)
	}
	var n int
	if err := db.QueryRow(`SELECT count(*) FROM at_agent_run_entries`).Scan(&n); err != nil || n != 0 {
		t.Fatalf("entries after the run went %d %v", n, err)
	}
	if _, err := p.DownTo(ctx, 900); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`SELECT 1 FROM at_agent_run_entries`); err == nil {
		t.Fatal("table survived down")
	}
}

// TestAccountDeletionRequestsMigration: 00920 adds at_users.deletion_requested_at (empty for
// existing accounts) and drops it on the way down.
func TestAccountDeletionRequestsMigration(t *testing.T) {
	db := open(t, testdb.URL(t))
	ctx := context.Background()
	p, err := goose.NewProvider(goose.DialectPostgres, db, migrations.FS)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.UpTo(ctx, 910); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO at_users (id, email, password_hash) VALUES ('u1', 'a@example.com', 'x')`); err != nil {
		t.Fatal(err)
	}
	if _, err := p.UpTo(ctx, 920); err != nil {
		t.Fatal(err)
	}
	var at sql.NullTime
	if err := db.QueryRow(`SELECT deletion_requested_at FROM at_users WHERE id = 'u1'`).Scan(&at); err != nil || at.Valid {
		t.Fatalf("existing account %v %v", at, err)
	}
	if _, err := db.Exec(`UPDATE at_users SET deletion_requested_at = now() WHERE id = 'u1'`); err != nil {
		t.Fatal(err)
	}
	if _, err := p.DownTo(ctx, 910); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`SELECT deletion_requested_at FROM at_users`); err == nil {
		t.Fatal("column survived down")
	}
}

// TestEmployeePinAgentMigration: 00930 adds at_employees.pin_agent, NULL for existing employees.
func TestEmployeePinAgentMigration(t *testing.T) {
	db := open(t, testdb.URL(t))
	ctx := context.Background()
	p, err := goose.NewProvider(goose.DialectPostgres, db, migrations.FS)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.UpTo(ctx, 920); err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{
		`INSERT INTO at_users (id, email, password_hash) VALUES ('u1', 'a@example.com', 'x')`,
		`INSERT INTO at_projects (id, user_id, name, delivery) VALUES ('p1', 'u1', 'p', '{}')`,
		`INSERT INTO at_employees (id, project_id, name, tier, role, runtime) VALUES ('e1', 'p1', 'coordinator', 'coordinator', 'coordinator', 'claude')`,
	} {
		if _, err := db.Exec(q); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	if _, err := p.UpTo(ctx, 930); err != nil {
		t.Fatal(err)
	}
	var pin sql.NullString
	if err := db.QueryRow(`SELECT pin_agent FROM at_employees WHERE id = 'e1'`).Scan(&pin); err != nil || pin.Valid {
		t.Fatalf("existing employee %v %v", pin, err)
	}
	if _, err := db.Exec(`UPDATE at_employees SET pin_agent = '{"id":"codex","runtime":"codex"}' WHERE id = 'e1'`); err != nil {
		t.Fatal(err)
	}
	if _, err := p.DownTo(ctx, 920); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`SELECT pin_agent FROM at_employees`); err == nil {
		t.Fatal("column survived down")
	}
}

// TestProjectAgentPicksMigration: the old model overrides become the project's agent choices
// (#151): the coordinator's switch or its role's first enabled agent with coordinator_model where
// it runs, the lead role's Claude agent with thread_model, else its Codex agent with
// thread_codex_model, else auto (no such agent too); thread_effort goes to lead_pick.
func TestProjectAgentPicksMigration(t *testing.T) {
	db := open(t, testdb.URL(t))
	ctx := context.Background()
	p, err := goose.NewProvider(goose.DialectPostgres, db, migrations.FS)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.UpTo(ctx, 930); err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{
		`INSERT INTO at_users (id, email, password_hash) VALUES ('u1', 'a@example.com', 'x'), ('u2', 'b@example.com', 'x')`,
		`INSERT INTO at_roles (id, user_id, tier, role, agents) VALUES
			('r1', 'u1', 'coordinator', 'coordinator', '[{"id":"cdx","runtime":"codex","enabled":true},{"id":"cl","runtime":"claude","enabled":true}]'),
			('r2', 'u1', 'lead', 'lead', '[{"id":"cx1","runtime":"codex","enabled":true},{"id":"c1","runtime":"claude","enabled":false},{"id":"c2","runtime":"claude","enabled":true}]')`,
		`INSERT INTO at_projects (id, user_id, name, delivery, coordinator_model, thread_model, thread_codex_model, thread_effort) VALUES
			('p1', 'u1', 'p1', '{}', 'claude-opus-5-5', 'opus', 'gpt-5.5', 'high'),
			('p2', 'u1', 'p2', '{}', '', '', 'gpt-5.5', 'high'),
			('p3', 'u1', 'p3', '{}', 'opus', '', '', ''),
			('p4', 'u2', 'p4', '{}', 'gpt-5.5', '', 'gpt-5.5', 'low')`,
		`INSERT INTO at_employees (id, project_id, name, tier, role, runtime, model, pin_agent) VALUES
			('e3', 'p3', 'coordinator', 'coordinator', 'coordinator', 'codex', 'sonnet', '{"id":"cl","runtime":"claude"}'),
			('e1', 'p1', 'coordinator', 'coordinator', 'coordinator', 'claude', '', NULL)`,
	} {
		if _, err := db.Exec(q); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	if _, err := p.UpTo(ctx, 940); err != nil {
		t.Fatal(err)
	}
	want := map[string][2]string{
		// coordinator: cdx (Codex) cannot run a Claude id, cl can; lead: c1 is off, c2 runs opus.
		"p1": {`{"agent": "cl", "model": "claude-opus-5-5", "effort": ""}`, `{"agent": "c2", "model": "opus", "effort": "high"}`},
		// a Codex lead pick takes no effort.
		"p2": {`{"agent": "cdx", "model": "", "effort": ""}`, `{"agent": "cx1", "model": "gpt-5.5", "effort": ""}`},
		// the coordinator's #143 switch wins; nothing for threads: auto.
		"p3": {`{"agent": "cl", "model": "sonnet", "effort": ""}`, `{"agent": "", "model": "", "effort": ""}`},
		// built-in roles (Claude only): a Codex model goes nowhere.
		"p4": {`{"agent": "claude", "model": "", "effort": ""}`, `{"agent": "", "model": "", "effort": "low"}`},
	}
	for id, w := range want {
		var coord, lead string
		if err := db.QueryRow(`SELECT coordinator_pick::text, lead_pick::text FROM at_projects WHERE id = $1`, id).Scan(&coord, &lead); err != nil {
			t.Fatal(err)
		}
		if coord != w[0] || lead != w[1] {
			t.Errorf("%s: coordinator %s lead %s, want %s %s", id, coord, lead, w[0], w[1])
		}
	}
	// The coordinator without a switch is pinned to its pick; the switched one keeps its pin.
	var pinned, model, kept string
	if err := db.QueryRow(`SELECT pin_agent->>'id' || '/' || (pin_agent->>'runtime') || '/' || (pin_agent->>'enabled'), model FROM at_employees WHERE id = 'e1'`).Scan(&pinned, &model); err != nil ||
		pinned != "cl/claude/true" || model != "claude-opus-5-5" {
		t.Fatalf("e1 pin %q model %q %v", pinned, model, err)
	}
	if err := db.QueryRow(`SELECT pin_agent::text FROM at_employees WHERE id = 'e3'`).Scan(&kept); err != nil || kept != `{"id": "cl", "runtime": "claude"}` {
		t.Fatalf("e3 pin %q %v", kept, err)
	}
	var roles string
	_ = db.QueryRow(`SELECT string_agg(agents::text, '|' ORDER BY id) FROM at_roles`).Scan(&roles)
	if !strings.Contains(roles, `"cdx"`) || strings.Count(roles, `"id"`) != 5 {
		t.Fatalf("roles changed: %s", roles)
	}
	if _, err := p.DownTo(ctx, 930); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`SELECT coordinator_pick FROM at_projects`); err == nil {
		t.Fatal("column survived down")
	}
	if _, err := p.UpTo(ctx, 940); err != nil {
		t.Fatalf("up again: %v", err)
	}
}

// TestReviewerWritableMigration: 00950 makes the read-only reviewer templates writable and swaps the
// preset's read-only texts where the user left them; other roles and edited texts stay.
func TestReviewerWritableMigration(t *testing.T) {
	db := open(t, testdb.URL(t))
	ctx := context.Background()
	p, err := goose.NewProvider(goose.DialectPostgres, db, migrations.FS)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.UpTo(ctx, 940); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO at_users (id, email, password_hash) VALUES ('u1', 'a@example.com', 'x'), ('u2', 'b@example.com', 'x')`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO at_roles (id, user_id, tier, role, runtime, read_only, description, instructions) VALUES
		('r1', 'u1', 'member', 'reviewer', 'claude', true, '只读审查每个开发任务的改动，不改代码', '你是只读审查子代理，不要改代码。按组长的说明审查。'),
		('r2', 'u2', 'member', 'reviewer', 'claude', true, '我的审查员', '自己写的说明'),
		('r3', 'u1', 'member', 'auditor', 'claude', true, '只读审查每个开发任务的改动，不改代码', ''),
		('r4', 'u1', 'lead', 'lead', 'claude', true, '', '')`); err != nil {
		t.Fatal(err)
	}
	if _, err := p.UpTo(ctx, 950); err != nil {
		t.Fatal(err)
	}
	want := map[string]struct {
		ro          bool
		desc, instr string
	}{
		"r1": {false, "审查每个开发任务的改动，不改被审代码", "你是审查子代理，不要改被审的代码（可以跑测试、写临时文件来验证）。按组长的说明审查。"},
		"r2": {false, "我的审查员", "自己写的说明"},
		"r3": {true, "只读审查每个开发任务的改动，不改代码", ""},
		"r4": {true, "", ""},
	}
	for id, w := range want {
		var ro bool
		var desc, instr string
		if err := db.QueryRow(`SELECT read_only, description, instructions FROM at_roles WHERE id = $1`, id).Scan(&ro, &desc, &instr); err != nil {
			t.Fatal(err)
		}
		if ro != w.ro || desc != w.desc || instr != w.instr {
			t.Fatalf("%s: read_only %v %q %q", id, ro, desc, instr)
		}
	}
	if _, err := p.DownTo(ctx, 940); err != nil {
		t.Fatal(err)
	}
}

// TestThreadStallMigration: 00960 adds the stall reminder marks to at_threads; Down drops them.
func TestThreadStallMigration(t *testing.T) {
	db := open(t, testdb.URL(t))
	ctx := context.Background()
	p, err := goose.NewProvider(goose.DialectPostgres, db, migrations.FS)
	if err != nil {
		t.Fatal(err)
	}
	has := func(col string) bool {
		var found bool
		_ = db.QueryRow(`SELECT EXISTS (SELECT 1 FROM information_schema.columns WHERE table_name = 'at_threads' AND column_name = $1)`,
			col).Scan(&found)
		return found
	}
	if _, err := p.UpTo(ctx, 960); err != nil {
		t.Fatal(err)
	}
	if !has("stall_nudged_at") || !has("stalled_at") {
		t.Fatal("stall columns missing")
	}
	if _, err := p.DownTo(ctx, 950); err != nil {
		t.Fatal(err)
	}
	if has("stall_nudged_at") || has("stalled_at") {
		t.Fatal("stall columns left after down")
	}
}

// TestSessionBackgroundTasksMigration: 00970 adds at_agent_sessions.background_tasks (0 for existing
// sessions); Down drops it.
func TestSessionBackgroundTasksMigration(t *testing.T) {
	db := open(t, testdb.URL(t))
	ctx := context.Background()
	p, err := goose.NewProvider(goose.DialectPostgres, db, migrations.FS)
	if err != nil {
		t.Fatal(err)
	}
	has := func() bool {
		var found bool
		_ = db.QueryRow(`SELECT EXISTS (SELECT 1 FROM information_schema.columns WHERE table_name = 'at_agent_sessions' AND column_name = 'background_tasks')`).Scan(&found)
		return found
	}
	if _, err := p.UpTo(ctx, 970); err != nil {
		t.Fatal(err)
	}
	var def string
	_ = db.QueryRow(`SELECT column_default FROM information_schema.columns WHERE table_name = 'at_agent_sessions' AND column_name = 'background_tasks'`).Scan(&def)
	if !has() || def != "0" {
		t.Fatalf("background_tasks missing or default %q", def)
	}
	if _, err := p.DownTo(ctx, 960); err != nil {
		t.Fatal(err)
	}
	if has() {
		t.Fatal("background_tasks left after down")
	}
}

// TestCompactThresholdMigration: 00980 adds the nullable compact_at_tokens to at_roles and at_users
// (#157) and keeps the retired context columns; Down drops only the new ones.
func TestCompactThresholdMigration(t *testing.T) {
	db := open(t, testdb.URL(t))
	ctx := context.Background()
	p, err := goose.NewProvider(goose.DialectPostgres, db, migrations.FS)
	if err != nil {
		t.Fatal(err)
	}
	has := func(table, column string) bool {
		var found bool
		_ = db.QueryRow(`SELECT EXISTS (SELECT 1 FROM information_schema.columns WHERE table_name = $1 AND column_name = $2 AND is_nullable = 'YES')`, table, column).Scan(&found)
		return found
	}
	if _, err := p.UpTo(ctx, 980); err != nil {
		t.Fatal(err)
	}
	for _, c := range [][2]string{{"at_roles", "compact_at_tokens"}, {"at_users", "compact_at_tokens"}, {"at_roles", "context_limit"}, {"at_roles", "compact_in_task_pct"}} {
		if !has(c[0], c[1]) {
			t.Fatalf("%s.%s missing", c[0], c[1])
		}
	}
	if _, err := p.DownTo(ctx, 970); err != nil {
		t.Fatal(err)
	}
	if has("at_roles", "compact_at_tokens") || has("at_users", "compact_at_tokens") || !has("at_roles", "context_limit") {
		t.Fatal("down did not drop exactly the new columns")
	}
}

// TestSSHKeysMigration: 00990 adds at_ssh_keys and at_remote_servers.ssh_key_id (#163): deleting a
// key leaves its servers without one, a key server needs no inline credential while a password one
// still does; Down restores the old columns while every server still has its inline credential.
func TestSSHKeysMigration(t *testing.T) {
	db := open(t, testdb.URL(t))
	ctx := context.Background()
	p, err := goose.NewProvider(goose.DialectPostgres, db, migrations.FS)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.UpTo(ctx, 990); err != nil {
		t.Fatal(err)
	}
	mustExec(t, db, `INSERT INTO at_users (id, email, password_hash) VALUES ('u_k', 'k@example.com', 'x')`)
	mustExec(t, db, `INSERT INTO at_ssh_keys (id, user_id, name, kind, bits, fingerprint, public_key, cred_ciphertext, cred_nonce, wrapped_dek, dek_nonce, kek_id)
		VALUES ('sk_1', 'u_k', 'laptop', 'ed25519', 256, 'SHA256:a', 'ssh-ed25519 AAAA', '\x01', '\x01', '\x01', '\x01', 'k')`)
	if _, err := db.Exec(`INSERT INTO at_ssh_keys (id, user_id, name, kind, fingerprint, public_key, cred_ciphertext, cred_nonce, wrapped_dek, dek_nonce, kek_id)
		VALUES ('sk_2', 'u_k', 'again', 'ed25519', 'SHA256:a', 'ssh-ed25519 AAAA', '\x01', '\x01', '\x01', '\x01', 'k')`); err == nil {
		t.Fatal("same fingerprint stored twice")
	}
	mustExec(t, db, `INSERT INTO at_remote_servers (id, user_id, name, host, username, auth_kind, ssh_key_id) VALUES ('srv_k', 'u_k', 'k', 'h', 'u', 'private_key', 'sk_1')`)
	if _, err := db.Exec(`INSERT INTO at_remote_servers (id, user_id, name, host, username, auth_kind) VALUES ('srv_p', 'u_k', 'p', 'h', 'u', 'password')`); err == nil {
		t.Fatal("password server without a credential")
	}
	mustExec(t, db, `DELETE FROM at_ssh_keys WHERE id = 'sk_1'`)
	var keyID sql.NullString
	if err := db.QueryRow(`SELECT ssh_key_id FROM at_remote_servers WHERE id = 'srv_k'`).Scan(&keyID); err != nil || keyID.Valid {
		t.Fatalf("server after key delete: %v %v", keyID, err)
	}
	if _, err := p.DownTo(ctx, 980); err == nil {
		t.Fatal("down with a server that has no inline credential")
	}
	mustExec(t, db, `DELETE FROM at_remote_servers WHERE id = 'srv_k'`)
	if _, err := p.DownTo(ctx, 980); err != nil {
		t.Fatal(err)
	}
	var found bool
	_ = db.QueryRow(`SELECT EXISTS (SELECT 1 FROM information_schema.tables WHERE table_name = 'at_ssh_keys')`).Scan(&found)
	if found {
		t.Fatal("at_ssh_keys left after down")
	}
}

// TestAgentRunTranscriptsMigration: 01000 drops at_agent_run_entries (#165) and gives runs an
// archive key and expiry, empty for existing runs; Down drops the columns and makes the table
// again, empty.
func TestAgentRunTranscriptsMigration(t *testing.T) {
	db := open(t, testdb.URL(t))
	ctx := context.Background()
	p, err := goose.NewProvider(goose.DialectPostgres, db, migrations.FS)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.UpTo(ctx, 990); err != nil {
		t.Fatal(err)
	}
	mustExec(t, db, `INSERT INTO at_users (id, email, password_hash) VALUES ('u1', 'a@example.com', 'x')`)
	mustExec(t, db, `INSERT INTO at_projects (id, user_id, name, delivery) VALUES ('p1', 'u1', 'p', '{}')`)
	mustExec(t, db, `INSERT INTO at_conversations (id, user_id, title, project_id, kind) VALUES ('th1', 'u1', 't', 'p1', 'thread')`)
	mustExec(t, db, `INSERT INTO at_threads (id, project_id, user_id, no, title) VALUES ('th1', 'p1', 'u1', 1, 't')`)
	mustExec(t, db, `INSERT INTO at_agent_runs (id, thread_id, project_id, user_id, handle, def_kind, def_name, instruction)
		VALUES ('r1', 'th1', 'p1', 'u1', 'a1', 'role', 'dev', 'x')`)
	mustExec(t, db, `INSERT INTO at_agent_run_entries (run_id, kind, role, content) VALUES ('r1', 'message', 'lead', 'x')`)
	if _, err := p.UpTo(ctx, 1000); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`SELECT 1 FROM at_agent_run_entries`); err == nil {
		t.Fatal("at_agent_run_entries survived up")
	}
	var key sql.NullString
	var expires sql.NullTime
	if err := db.QueryRow(`SELECT transcript_key, transcript_expires_at FROM at_agent_runs WHERE id = 'r1'`).Scan(&key, &expires); err != nil ||
		key.Valid || expires.Valid {
		t.Fatalf("existing run %v %v %v", key, expires, err)
	}
	mustExec(t, db, `UPDATE at_agent_runs SET transcript_key = 'projects/p1/runs/r1/entries.jsonl.gz', transcript_expires_at = now() WHERE id = 'r1'`)
	if _, err := p.DownTo(ctx, 990); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`SELECT transcript_key FROM at_agent_runs`); err == nil {
		t.Fatal("transcript_key survived down")
	}
	var n int
	if err := db.QueryRow(`SELECT count(*) FROM at_agent_run_entries`).Scan(&n); err != nil || n != 0 {
		t.Fatalf("entries after down %d %v", n, err)
	}
	mustExec(t, db, `INSERT INTO at_agent_run_entries (run_id, kind, tool, tool_use_id) VALUES ('r1', 'tool', 'Bash', 'tu1')`)
}

// TestRedesignMigration: 01010 takes the goal from the description, leaves existing projects without
// the observer, lets only an observer's run go without a thread (one live per project) and keeps what
// the previous image writes valid; Down removes those runs and every addition.
func TestRedesignMigration(t *testing.T) {
	db := open(t, testdb.URL(t))
	ctx := context.Background()
	p, err := goose.NewProvider(goose.DialectPostgres, db, migrations.FS)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.UpTo(ctx, 1000); err != nil {
		t.Fatal(err)
	}
	mustExec(t, db, `INSERT INTO at_users (id, email, password_hash) VALUES ('u1', 'a@example.com', 'x')`)
	mustExec(t, db, `INSERT INTO at_projects (id, user_id, name, description, delivery) VALUES ('p1', 'u1', 'p', 'sell tickets', '{}'), ('p2', 'u1', 'q', '  ', '{}')`)
	thread := func(id string, no int) {
		mustExec(t, db, fmt.Sprintf(`INSERT INTO at_conversations (id, user_id, title, project_id, kind) VALUES ('%s', 'u1', 't', 'p1', 'thread')`, id))
		mustExec(t, db, fmt.Sprintf(`INSERT INTO at_threads (id, project_id, user_id, no, title) VALUES ('%s', 'p1', 'u1', %d, 't')`, id, no))
	}
	run := func(id, thread, parent string) string {
		return fmt.Sprintf(`INSERT INTO at_agent_runs (id, thread_id, project_id, user_id, handle, parent_kind, def_kind, def_name, instruction)
			VALUES ('%s', %s, 'p1', 'u1', '%s', '%s', 'role', 'dev', 'x')`, id, thread, id, parent)
	}
	thread("th1", 1)
	mustExec(t, db, run("r1", "'th1'", "lead"))
	if _, err := p.UpTo(ctx, 1010); err != nil {
		t.Fatal(err)
	}
	for id, want := range map[string]string{"p1": "sell tickets", "p2": ""} {
		var goal string
		var observer, digest, since bool
		if err := db.QueryRow(`SELECT goal, observer, digest, observer_since <= now() FROM at_projects WHERE id = $1`, id).Scan(&goal, &observer, &digest, &since); err != nil ||
			goal != want || observer || !digest || !since {
			t.Fatalf("%s: goal %q observer %v digest %v since %v %v", id, goal, observer, digest, since, err)
		}
	}
	thread("th2", 2) // as the previous image inserts them
	mustExec(t, db, run("r2", "'th2'", "lead"))
	refused := func(what, q string) {
		t.Helper()
		if _, err := db.Exec(q); err == nil {
			t.Fatalf("%s accepted", what)
		}
	}
	refused("a lead's run without a thread", run("r3", "NULL", "lead"))
	refused("an observer in a thread", run("r3", "'th1'", "observer"))
	mustExec(t, db, run("r3", "NULL", "observer"))
	refused("a second live observer", run("r4", "NULL", "observer"))
	mustExec(t, db, `UPDATE at_agent_runs SET status = 'completed' WHERE id = 'r3'`)
	mustExec(t, db, run("r4", "NULL", "observer"))
	mustExec(t, db, `INSERT INTO at_milestones (id, project_id, pos, title) VALUES ('m1', 'p1', 0, 'first')`)
	mustExec(t, db, `UPDATE at_threads SET milestone_id = 'm1' WHERE id = 'th1'`)
	mustExec(t, db, `DELETE FROM at_milestones WHERE id = 'm1'`)
	var kept bool
	if err := db.QueryRow(`SELECT milestone_id IS NULL FROM at_threads WHERE id = 'th1'`).Scan(&kept); err != nil || !kept {
		t.Fatalf("thread of a deleted milestone: %v %v", kept, err)
	}
	if _, err := p.DownTo(ctx, 1000); err != nil {
		t.Fatal(err)
	}
	var runs int
	if err := db.QueryRow(`SELECT count(*) FROM at_agent_runs`).Scan(&runs); err != nil || runs != 2 {
		t.Fatalf("runs after down %d %v", runs, err)
	}
	for _, name := range []string{"at_milestones", "at_feed", "at_observer_checks", "at_observer_findings"} {
		assertNoTable(t, db, name)
	}
	if _, err := p.UpTo(ctx, 1010); err != nil {
		t.Fatalf("up again: %v", err)
	}
}

// TestServerViaMigration: 01020 adds the jump server (not itself, not deletable while used, gone with
// its user) and the forward kind; Down keeps the access log and forgets the host keys of servers that
// were reached through another one.
func TestServerViaMigration(t *testing.T) {
	db := open(t, testdb.URL(t))
	ctx := context.Background()
	p, err := goose.NewProvider(goose.DialectPostgres, db, migrations.FS)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.UpTo(ctx, 1010); err != nil {
		t.Fatal(err)
	}
	mustExec(t, db, `INSERT INTO at_users (id, email, password_hash) VALUES ('u1', 'a@example.com', 'x'), ('u2', 'b@example.com', 'x')`)
	server := func(id, user string) string {
		return fmt.Sprintf(`INSERT INTO at_remote_servers (id, user_id, name, host, username, auth_kind, host_key, host_key_fp)
			VALUES ('%s', '%s', '%s', '10.0.0.1', 'u', 'private_key', 'k', 'fp')`, id, user, id)
	}
	for _, q := range []string{server("jump", "u1"), server("inner", "u1"), server("jump2", "u2"), server("inner2", "u2")} {
		mustExec(t, db, q)
	}
	if _, err := p.UpTo(ctx, 1020); err != nil {
		t.Fatal(err)
	}
	mustExec(t, db, `UPDATE at_remote_servers SET via_server_id = 'jump' WHERE id = 'inner'`)
	mustExec(t, db, `UPDATE at_remote_servers SET via_server_id = 'jump2' WHERE id = 'inner2'`)
	for what, q := range map[string]string{
		"a server through itself":      `UPDATE at_remote_servers SET via_server_id = 'jump' WHERE id = 'jump'`,
		"a jump server that is gone":   `UPDATE at_remote_servers SET via_server_id = 'nope' WHERE id = 'inner'`,
		"deleting a used jump server":  `DELETE FROM at_remote_servers WHERE id = 'jump'`,
		"an unknown kind of audit row": `INSERT INTO at_ssh_audit (user_id, kind) VALUES ('u1', 'nope')`,
	} {
		if _, err := db.Exec(q); err == nil {
			t.Fatalf("%s accepted", what)
		}
	}
	mustExec(t, db, `INSERT INTO at_ssh_audit (user_id, kind, command) VALUES ('u1', 'forward', '10.0.0.1:22')`)
	mustExec(t, db, `DELETE FROM at_users WHERE id = 'u2'`) // both rows cascade together
	if _, err := p.DownTo(ctx, 1010); err != nil {
		t.Fatal(err)
	}
	var servers, pinned, forwards int
	if err := db.QueryRow(`SELECT count(*), count(*) FILTER (WHERE host_key <> ''), (SELECT count(*) FROM at_ssh_audit WHERE kind = 'forward')
		FROM at_remote_servers`).Scan(&servers, &pinned, &forwards); err != nil || servers != 2 || pinned != 1 || forwards != 1 {
		t.Fatalf("after down: %d servers, %d pinned, %d forwards, %v", servers, pinned, forwards, err)
	}
	if _, err := p.UpTo(ctx, 1020); err != nil {
		t.Fatalf("up again: %v", err)
	}
}

// TestFlowDeliveryMigration: 01030 gives a workflow that followed the project the strictest policy of
// its user's unarchived projects (pr without one) and a thread's recorded flows their own project's,
// leaving everything else; what the previous image writes stays valid, and Down keeps the values.
func TestFlowDeliveryMigration(t *testing.T) {
	db := open(t, testdb.URL(t))
	ctx := context.Background()
	p, err := goose.NewProvider(goose.DialectPostgres, db, migrations.FS)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.UpTo(ctx, 1010); err != nil {
		t.Fatal(err)
	}
	projects := 0
	user := func(id string, policies ...string) { // policy[:archived|:session]
		mustExec(t, db, fmt.Sprintf(`INSERT INTO at_users (id, email, password_hash) VALUES ('%s', '%s@example.com', 'x')`, id, id))
		for _, p := range policies {
			projects++
			policy, mark, _ := strings.Cut(p, ":")
			kind := map[bool]string{true: "session", false: "project"}[mark == "session"]
			mustExec(t, db, fmt.Sprintf(`INSERT INTO at_projects (id, user_id, name, delivery, merge_policy, kind, archived)
				VALUES ('p%d', '%s', 'p%d', '{}', '%s', '%s', %v)`, projects, id, projects, policy, kind, mark == "archived"))
		}
		for _, d := range []string{"follow", "auto", "report"} {
			mustExec(t, db, fmt.Sprintf(`INSERT INTO at_workflows (id, user_id, name, steps, edges, delivery) VALUES ('%s_%s', '%s', '%s', '[]', '[]', '%s')`, id, d, id, d, d))
		}
	}
	user("one", "auto")                                     // p1
	user("several", "auto", "manual", "pr")                 // p2 p3 p4
	user("loose", "auto", "pr", "auto")                     // p5 p6 p7
	user("none")                                            //
	user("hidden", "auto", "manual:archived", "pr:session") // p8 p9 p10
	thread := func(id, project, status, flows string) {
		mustExec(t, db, fmt.Sprintf(`INSERT INTO at_conversations (id, user_id, title, project_id, kind) VALUES ('%s', 'several', 't', '%s', 'thread')`, id, project))
		mustExec(t, db, fmt.Sprintf(`INSERT INTO at_threads (id, project_id, user_id, no, title, status, flows, updated_at) VALUES ('%s', '%s', 'several', %s, 't', '%s', '%s', '2026-01-01')`,
			id, project, strings.TrimPrefix(id, "th"), status, flows))
	}
	thread("th1", "p2", "running", `[{"id": "w1", "name": "z", "delivery": "report"}, {"id": "w2", "name": "a", "delivery": "follow", "later": 1}, {"id": "w3", "name": "b", "delivery": "manual"}]`)
	thread("th2", "p3", "done", `[{"id": "w2", "name": "a", "delivery": "follow"}]`)
	thread("th3", "p9", "running", `[{"id": "w2", "name": "a", "delivery": "follow"}]`)
	thread("th4", "p2", "running", `[]`)
	if _, err := p.UpTo(ctx, 1030); err != nil {
		t.Fatal(err)
	}
	check := func(when string) {
		t.Helper()
		for q, want := range map[string]string{
			`SELECT string_agg(id || ':' || delivery, ' ' ORDER BY id) FROM at_workflows WHERE name = 'follow'`:                                                                                  "hidden_follow:auto loose_follow:pr none_follow:pr one_follow:auto several_follow:manual",
			`SELECT string_agg(DISTINCT name || ':' || delivery, ' ') FROM at_workflows WHERE name <> 'follow'`:                                                                                  "auto:auto report:report",
			`SELECT string_agg(f->>'name' || ':' || (f->>'delivery') || COALESCE(f->>'later', ''), ' ' ORDER BY t.id, n) FROM at_threads t, jsonb_array_elements(flows) WITH ORDINALITY x(f, n)`: "z:report a:auto1 b:manual a:manual a:manual",
			`SELECT flows::text FROM at_threads WHERE id = 'th4'`:                                                                                                                                "[]",
			`SELECT count(*)::text FROM at_threads WHERE updated_at <> '2026-01-01'`:                                                                                                             "0",
			`SELECT string_agg(merge_policy, ' ' ORDER BY id) FROM at_projects WHERE id < 'p5' AND id <> 'p10'`:                                                                                  "auto auto manual pr",
		} {
			var got string
			if err := db.QueryRow(q).Scan(&got); err != nil || got != want {
				t.Fatalf("%s: %s = %q %v, want %q", when, q, got, err, want)
			}
		}
	}
	check("up")
	// The previous image writes the rows without the head columns.
	mustExec(t, db, `INSERT INTO at_thread_repos (thread_id, repo, pr_number) VALUES ('th1', 'o/r', 1)`)
	var unseen bool
	if err := db.QueryRow(`SELECT pr_head_sha IS NULL AND pr_head_seen_at IS NULL FROM at_thread_repos`).Scan(&unseen); err != nil || !unseen {
		t.Fatalf("head columns: %v %v", unseen, err)
	}
	add := func(id, cols, vals string) string {
		mustExec(t, db, fmt.Sprintf(`INSERT INTO at_workflows (id, user_id, name, steps, edges%s) VALUES ('%s', 'one', '%s', '[]', '[]'%s)`, cols, id, id, vals))
		var got string
		if err := db.QueryRow(`SELECT delivery FROM at_workflows WHERE id = $1`, id).Scan(&got); err != nil {
			t.Fatal(err)
		}
		mustExec(t, db, fmt.Sprintf(`DELETE FROM at_workflows WHERE id = '%s'`, id))
		return got
	}
	if got := add("new", "", ""); got != "pr" {
		t.Fatalf("default %q", got)
	}
	add("rolled_back", ", delivery", ", 'follow'") // as the previous image writes it
	if _, err := p.DownTo(ctx, 1010); err != nil {
		t.Fatal(err)
	}
	check("down")
	if got := add("old", "", ""); got != "follow" {
		t.Fatalf("default after down %q", got)
	}
	if _, err := p.UpTo(ctx, 1030); err != nil {
		t.Fatalf("up again: %v", err)
	}
}

// TestFlowCIMigration: 01040 gives a workflow the strictest CI mode of its user's unarchived projects (the
// admin default for one without its own, checks without a project or for a mode it does not know) and a
// thread's recorded flows their own project's; the projects keep theirs, and Down takes it all out again.
func TestFlowCIMigration(t *testing.T) {
	db := open(t, testdb.URL(t))
	ctx := context.Background()
	p, err := goose.NewProvider(goose.DialectPostgres, db, migrations.FS)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.UpTo(ctx, 1030); err != nil {
		t.Fatal(err)
	}
	mustExec(t, db, `INSERT INTO at_settings (key, value) VALUES ('delivery_default', '{"ci": {"mode": "background"}}')`)
	projects := 0
	user := func(id string, modes ...string) { // mode[:archived|:session], - = the project has none
		mustExec(t, db, fmt.Sprintf(`INSERT INTO at_users (id, email, password_hash) VALUES ('%s', '%s@example.com', 'x')`, id, id))
		for _, m := range modes {
			projects++
			mode, mark, _ := strings.Cut(m, ":")
			delivery := map[bool]string{true: `{}`, false: fmt.Sprintf(`{"ci": {"mode": %q, "required": ["verify"]}}`, mode)}[mode == "-"]
			kind := map[bool]string{true: "session", false: "project"}[mark == "session"]
			mustExec(t, db, fmt.Sprintf(`INSERT INTO at_projects (id, user_id, name, delivery, kind, archived)
				VALUES ('p%d', '%s', 'p%d', '%s', '%s', %v)`, projects, id, projects, delivery, kind, mark == "archived"))
		}
		mustExec(t, db, fmt.Sprintf(`INSERT INTO at_workflows (id, user_id, name, steps, edges) VALUES ('%s', '%s', 'f', '[]', '[]')`, id, id))
	}
	user("hidden", "off", "checks:archived", "background:session") // p1 p2 p3
	user("loose", "off", "background", "off")                      // p4 p5 p6
	user("none")                                                   //
	user("several", "off", "checks", "-")                          // p7 p8 p9
	user("unknown", "off", "later")                                // p10 p11
	user("unset", "off", "-")                                      // p12 p13
	thread := func(no int, project, status, flows string) {
		id := fmt.Sprintf("th%d", no)
		mustExec(t, db, fmt.Sprintf(`INSERT INTO at_conversations (id, user_id, title, project_id, kind) VALUES ('%s', 'several', 't', '%s', 'thread')`, id, project))
		mustExec(t, db, fmt.Sprintf(`INSERT INTO at_threads (id, project_id, user_id, no, title, status, flows, updated_at) VALUES ('%s', '%s', 'several', %d, 't', '%s', '%s', '2026-01-01')`,
			id, project, no, status, flows))
	}
	thread(1, "p7", "running", `[{"id": "w1", "name": "z", "delivery": "pr"}, {"id": "w2", "name": "a", "delivery": "auto", "ci": "checks"}, {"id": "w3", "name": "b", "delivery": "pr", "later": 1}]`)
	thread(2, "p9", "done", `[{"id": "w1", "name": "z", "delivery": "pr"}]`)
	thread(3, "p2", "running", `[{"id": "w1", "name": "z", "delivery": "pr"}]`)
	thread(4, "p11", "running", `[{"id": "w1", "name": "z", "delivery": "pr"}]`)
	thread(5, "p7", "running", `[]`)
	is := func(when, q, want string) {
		t.Helper()
		var got string
		if err := db.QueryRow(q).Scan(&got); err != nil || got != want {
			t.Fatalf("%s: %s = %q %v, want %q", when, q, got, err, want)
		}
	}
	var before string
	const all = `SELECT string_agg(delivery::text, ' ' ORDER BY id) FROM at_projects`
	if err := db.QueryRow(all).Scan(&before); err != nil {
		t.Fatal(err)
	}
	const flows = `SELECT string_agg(t.no || (f->>'name') || ':' || COALESCE(f->>'ci', '') || COALESCE(f->>'later', ''), ' ' ORDER BY t.no, n) FROM at_threads t, jsonb_array_elements(flows) WITH ORDINALITY x(f, n)`
	up := func(when, a string) {
		t.Helper()
		if _, err := p.UpTo(ctx, 1040); err != nil {
			t.Fatalf("%s: %v", when, err)
		}
		is(when, `SELECT string_agg(id || ':' || ci, ' ' ORDER BY id) FROM at_workflows`, "hidden:off loose:background none:checks several:checks unknown:checks unset:background")
		is(when, flows, "1z:off 1a:"+a+" 1b:off1 2z:background 3z:checks 4z:checks")
		is(when, `SELECT flows::text FROM at_threads WHERE no = 5`, "[]")
		is(when, `SELECT count(*)::text FROM at_threads WHERE updated_at <> '2026-01-01'`, "0")
		is(when, all, before)
		is(when, `SELECT count(*)::text FROM at_workflows WHERE no_delivery`, "0")
	}
	up("up", "checks")
	// The previous image writes a workflow without ci.
	mustExec(t, db, `INSERT INTO at_workflows (id, user_id, name, steps, edges, delivery) VALUES ('old', 'none', 'old', '[]', '[]', 'pr')`)
	is("rolled back", `SELECT ci || no_delivery FROM at_workflows WHERE id = 'old'`, "checksfalse")
	mustExec(t, db, `DELETE FROM at_workflows WHERE id = 'old'`)
	if _, err := db.Exec(`UPDATE at_workflows SET ci = 'later'`); err == nil {
		t.Fatal("an unknown ci is stored")
	}
	mustExec(t, db, `UPDATE at_threads SET flows = jsonb_set(flows, '{0,no_delivery}', 'true') WHERE no = 2`)
	if _, err := p.DownTo(ctx, 1030); err != nil {
		t.Fatal(err)
	}
	is("down", `SELECT flows::text FROM at_threads WHERE no = 2`, `[{"id": "w1", "name": "z", "delivery": "pr"}]`)
	is("down", flows, "1z: 1a: 1b:1 2z: 3z: 4z:")
	is("down", `SELECT count(*)::text FROM information_schema.columns WHERE table_name = 'at_workflows' AND column_name IN ('ci', 'no_delivery')`, "0")
	is("down", all, before)
	up("up again", "off")
}

// TestBrowsersMigration: 01050 adds the browser tables, a project's browser settings and the browser
// skill of every member role with room for it; Down takes them back.
func TestBrowsersMigration(t *testing.T) {
	db := open(t, testdb.URL(t))
	ctx := context.Background()
	p, err := goose.NewProvider(goose.DialectPostgres, db, migrations.FS)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.UpTo(ctx, 1040); err != nil {
		t.Fatal(err)
	}
	mustExec(t, db, `INSERT INTO at_users (id, email, password_hash) VALUES ('u1', 'a@example.com', 'x')`)
	mustExec(t, db, `INSERT INTO at_projects (id, user_id, name) VALUES ('p1', 'u1', 'p')`)
	mustExec(t, db, `INSERT INTO at_conversations (id, user_id, title, project_id, kind) VALUES ('c1', 'u1', 't', 'p1', 'thread')`)
	mustExec(t, db, `INSERT INTO at_roles (id, user_id, tier, role, skills) VALUES
		('coord', 'u1', 'coordinator', 'coordinator', '{}'), ('lead', 'u1', 'lead', 'lead', '{docs}'),
		('none', 'u1', 'member', 'dev', '{}'), ('some', 'u1', 'member', 'designer', '{design,docs}'), ('has', 'u1', 'member', 'qa', '{browser,docs}'),
		('full', 'u1', 'member', 'full', (SELECT array_agg('s' || n) FROM generate_series(1, 16) n))`)
	is := func(when, q, want string) {
		t.Helper()
		var got string
		if err := db.QueryRow(q).Scan(&got); err != nil || got != want {
			t.Fatalf("%s: %s = %q %v, want %q", when, q, got, err, want)
		}
	}
	const skills = `SELECT string_agg(id || ':' || array_to_string(skills, ','), ' ' ORDER BY id) FROM at_roles WHERE id <> 'full'`
	const full = `SELECT cardinality(skills)::text || ('browser' = ANY (skills))::text FROM at_roles WHERE id = 'full'`
	for _, when := range []string{"up", "up again"} {
		if _, err := p.UpTo(ctx, 1050); err != nil {
			t.Fatal(err)
		}
		has := map[string]string{"up": "browser,docs", "up again": "docs,browser"}[when]
		is(when, skills, "coord: has:"+has+" lead:docs none:browser some:design,docs,browser")
		is(when, full, "16false")
		is(when, `SELECT browser_default FROM at_projects`, "project")

		mustExec(t, db, `INSERT INTO at_browsers (id, user_id, project_id, kind) VALUES ('b1', 'u1', 'p1', 'project')`)
		mustExec(t, db, `INSERT INTO at_browsers (id, user_id, project_id, conversation_id, kind) VALUES ('b2', 'u1', 'p1', 'c1', 'session')`)
		mustExec(t, db, `INSERT INTO at_browsers (id, user_id, project_id, conversation_id, kind) VALUES ('b3', 'u1', 'p1', 'c1', 'task'), ('b4', 'u1', 'p1', 'c1', 'task')`)
		for _, q := range []string{
			`INSERT INTO at_browsers (id, user_id, project_id, kind) VALUES ('x', 'u1', 'p1', 'project')`,
			`INSERT INTO at_browsers (id, user_id, project_id, conversation_id, kind) VALUES ('x', 'u1', 'p1', 'c1', 'session')`,
			`INSERT INTO at_browsers (id, user_id, project_id, kind) VALUES ('x', 'u1', 'p1', 'task')`,
			`INSERT INTO at_browsers (id, user_id, project_id, conversation_id, kind) VALUES ('x', 'u1', 'p1', 'c1', 'project')`,
			`UPDATE at_projects SET browser_default = 'session'`,
		} {
			if _, err := db.Exec(q); err == nil {
				t.Fatalf("%s: accepted: %s", when, q)
			}
		}
		// A closed one makes room for the next.
		mustExec(t, db, `UPDATE at_browsers SET closed_at = now() WHERE id IN ('b1', 'b2')`)
		mustExec(t, db, `INSERT INTO at_browsers (id, user_id, project_id, kind) VALUES ('b5', 'u1', 'p1', 'project')`)
		mustExec(t, db, `INSERT INTO at_browsers (id, user_id, project_id, conversation_id, kind) VALUES ('b6', 'u1', 'p1', 'c1', 'session')`)

		if _, err := p.DownTo(ctx, 1040); err != nil {
			t.Fatal(err)
		}
		is("down", skills, "coord: has:docs lead:docs none: some:design,docs")
		is("down", `SELECT count(*)::text FROM information_schema.tables WHERE table_name LIKE 'at_browser%'`, "0")
		is("down", `SELECT count(*)::text FROM information_schema.columns WHERE table_name = 'at_projects' AND column_name LIKE 'browser%'`, "0")
	}
}

func mustExec(t *testing.T, db *sql.DB, q string) {
	t.Helper()
	if _, err := db.Exec(q); err != nil {
		t.Fatalf("%s: %v", q, err)
	}
}
