package browsers_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/touwaeriol/agent-teams/server/internal/browsers"
	"github.com/touwaeriol/agent-teams/server/internal/credvault"
	"github.com/touwaeriol/agent-teams/server/internal/store"
	"github.com/touwaeriol/agent-teams/server/internal/testdb"
)

// fixture is a database with user u1 (project p1: threads c1, c2) and user u2 (project p2: thread d1).
func fixture(t *testing.T) (context.Context, *store.Pool, *credvault.Vault) {
	t.Helper()
	url := testdb.Migrated(t)
	testdb.Exec(t, url, `
		INSERT INTO at_users (id, email, password_hash) VALUES ('u1', 'a@example.com', 'x'), ('u2', 'b@example.com', 'x');
		INSERT INTO at_projects (id, user_id, name) VALUES ('p1', 'u1', 'p'), ('p2', 'u2', 'p');
		INSERT INTO at_conversations (id, user_id, title, project_id, kind) VALUES
			('c1', 'u1', 't', 'p1', 'thread'), ('c2', 'u1', 't', 'p1', 'thread'), ('d1', 'u2', 't', 'p2', 'thread');`)
	ctx := context.Background()
	pool, err := store.OpenPool(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	v, err := credvault.New("key-one")
	if err != nil {
		t.Fatal(err)
	}
	return ctx, pool, v
}

func ok(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func is(t *testing.T, err, want error) {
	t.Helper()
	if !errors.Is(err, want) {
		t.Fatalf("got %v, want %v", err, want)
	}
}

func ids(bs []browsers.Browser) string {
	out := []string{}
	for _, b := range bs {
		out = append(out, string(b.Kind))
	}
	return strings.Join(out, " ")
}

func of(user, project, conversation string, k browsers.Kind) browsers.Browser {
	b := browsers.Browser{UserID: user, ProjectID: project, Kind: k}
	if conversation != "" {
		b.ConversationID = &conversation
	}
	return b
}

func TestBrowserRows(t *testing.T) {
	ctx, db, v := fixture(t)
	add := func(b browsers.Browser) browsers.Browser {
		t.Helper()
		b, err := browsers.Create(ctx, db, v, b)
		ok(t, err)
		return b
	}
	_, err := browsers.OfProject(ctx, db, "u1", "p1")
	is(t, err, browsers.ErrNotFound)
	shared := add(of("u1", "p1", "", browsers.KindProject))
	task := add(of("u1", "p1", "c1", browsers.KindTask))
	add(of("u1", "p1", "c2", browsers.KindIncognito))
	add(of("u2", "p2", "", browsers.KindProject))
	if shared.Phase != browsers.PhaseStarting || shared.ConversationID != nil || *task.ConversationID != "c1" {
		t.Fatalf("created %+v %+v", shared, task)
	}
	_, err = browsers.Create(ctx, db, v, of("u1", "p1", "", browsers.KindProject))
	is(t, err, browsers.ErrExists)

	list := func(user, conversation string) string {
		t.Helper()
		bs, err := browsers.OfConversation(ctx, db, user, conversation)
		ok(t, err)
		return ids(bs)
	}
	if got := list("u1", "c1"); got != "project task" {
		t.Fatalf("c1 sees %q", got)
	}
	if got := list("u2", "c1"); got != "" {
		t.Fatalf("another user sees %q", got)
	}
	all, err := browsers.Open(ctx, db)
	ok(t, err)
	if ids(all) != "project task incognito project" {
		t.Fatalf("open: %s", ids(all))
	}

	_, err = browsers.Get(ctx, db, "u2", task.ID)
	is(t, err, browsers.ErrNotFound)
	ok(t, browsers.SetPhase(ctx, db, task.ID, browsers.PhaseFailed, "no memory"))
	ok(t, browsers.Touch(ctx, db, task.ID))
	got, err := browsers.Get(ctx, db, "u1", task.ID)
	ok(t, err)
	if got.Phase != browsers.PhaseFailed || got.Error != "no memory" || !got.LastUsedAt.After(task.LastUsedAt) {
		t.Fatalf("after failing: %+v", got)
	}

	is(t, browsers.Close(ctx, db, "u2", shared.ID), browsers.ErrNotFound)
	ok(t, browsers.AddTab(ctx, db, browsers.Tab{BrowserID: shared.ID, TargetID: "T", ConversationID: "c1"}))
	ok(t, browsers.Close(ctx, db, "u1", shared.ID))
	is(t, browsers.Close(ctx, db, "u1", shared.ID), browsers.ErrNotFound)
	is(t, browsers.SetPhase(ctx, db, shared.ID, browsers.PhaseLive, ""), browsers.ErrNotFound)
	if tabs, err := browsers.Tabs(ctx, db, shared.ID); err != nil || len(tabs) != 0 {
		t.Fatalf("tabs of a closed browser: %v %v", tabs, err)
	}
	if again := add(of("u1", "p1", "", browsers.KindProject)); again.ID == shared.ID {
		t.Fatal("the closed browser came back")
	}
}

func TestTabs(t *testing.T) {
	ctx, db, v := fixture(t)
	b, err := browsers.Create(ctx, db, v, of("u1", "p1", "", browsers.KindProject))
	ok(t, err)
	session := "s_1"
	for _, tab := range []browsers.Tab{
		{BrowserID: b.ID, TargetID: "A", SessionID: &session, ConversationID: "c1", OwnerLabel: "a2"},
		{BrowserID: b.ID, TargetID: "B", ConversationID: "c1"},
		{BrowserID: b.ID, TargetID: "C", ConversationID: "c2"},
		{BrowserID: b.ID, TargetID: "A", ConversationID: "c2", OwnerLabel: "thief"}, // known: the first owner stays
	} {
		ok(t, browsers.AddTab(ctx, db, tab))
	}
	targets := func(ts []browsers.Tab, err error) string {
		t.Helper()
		ok(t, err)
		out := ""
		for _, tab := range ts {
			out += tab.TargetID
		}
		return out
	}
	if got := targets(browsers.Tabs(ctx, db, b.ID)); got != "ABC" {
		t.Fatalf("browser: %s", got)
	}
	if got := targets(browsers.TabsOfConversation(ctx, db, "u1", "c1")); got != "AB" {
		t.Fatalf("conversation: %s", got)
	}
	if got := targets(browsers.TabsOfConversation(ctx, db, "u2", "c1")); got != "" {
		t.Fatalf("another user: %s", got)
	}
	if got := targets(browsers.TabsOfSession(ctx, db, session)); got != "A" {
		t.Fatalf("session: %s", got)
	}
	a, err := browsers.GetTab(ctx, db, "u1", b.ID, "A")
	ok(t, err)
	if a.OwnerLabel != "a2" || a.SessionID == nil || a.ConversationID != "c1" {
		t.Fatalf("A is %+v", a)
	}
	_, err = browsers.GetTab(ctx, db, "u2", b.ID, "A")
	is(t, err, browsers.ErrNotFound)
	ok(t, browsers.DropTab(ctx, db, b.ID, "A"))
	if got := targets(browsers.Tabs(ctx, db, b.ID)); got != "BC" {
		t.Fatalf("after dropping A: %s", got)
	}
	ok(t, browsers.DropTabs(ctx, db, b.ID))
	if got := targets(browsers.Tabs(ctx, db, b.ID)); got != "" {
		t.Fatalf("after dropping all: %s", got)
	}
}

func TestSites(t *testing.T) {
	ctx, db, _ := fixture(t)
	for _, site := range []string{"b.example", "a.example", "b.example"} {
		ok(t, browsers.SignedIn(ctx, db, "p1", site))
	}
	names := func(user string) string {
		t.Helper()
		sites, err := browsers.Sites(ctx, db, user, "p1")
		ok(t, err)
		out := []string{}
		for _, s := range sites {
			out = append(out, s.Site)
		}
		return strings.Join(out, " ")
	}
	if names("u1") != "a.example b.example" || names("u2") != "" {
		t.Fatalf("sites %q, another user's %q", names("u1"), names("u2"))
	}
	is(t, browsers.ForgetSite(ctx, db, "u2", "p1", "a.example"), browsers.ErrNotFound)
	ok(t, browsers.ForgetSites(ctx, db, "u2", "p1"))
	ok(t, browsers.ForgetSite(ctx, db, "u1", "p1", "a.example"))
	if names("u1") != "b.example" {
		t.Fatalf("sites %q", names("u1"))
	}
	ok(t, browsers.ForgetSites(ctx, db, "u1", "p1"))
	if names("u1") != "" {
		t.Fatalf("sites %q", names("u1"))
	}
}

func TestSettings(t *testing.T) {
	ctx, db, v := fixture(t)
	const address = "wss://cdp.example/?token=hunter2"
	s, err := browsers.SettingsOf(ctx, db, "u1", "p1")
	ok(t, err)
	if s.Default != browsers.KindProject || s.ExternalAt != nil {
		t.Fatalf("new project: %+v", s)
	}
	is(t, browsers.SetDefault(ctx, db, "u2", "p1", browsers.KindTask), browsers.ErrNotFound)
	ok(t, browsers.SetDefault(ctx, db, "u1", "p1", browsers.KindTask))
	is(t, browsers.SetExternal(ctx, db, v, "u2", "p1", address), browsers.ErrNotFound)
	ok(t, browsers.SetExternal(ctx, db, v, "u1", "p1", address))
	if s, err = browsers.SettingsOf(ctx, db, "u1", "p1"); err != nil || s.Default != browsers.KindTask || s.ExternalAt == nil {
		t.Fatalf("saved: %+v %v", s, err)
	}
	if got, err := browsers.External(ctx, db, v, "u1", "p1"); err != nil || got != address {
		t.Fatalf("opened %q %v", got, err)
	}
	_, err = browsers.External(ctx, db, v, "u2", "p1")
	is(t, err, browsers.ErrNotFound)
	ok(t, browsers.SetExternal(ctx, db, v, "u1", "p1", ""))
	if s, _ = browsers.SettingsOf(ctx, db, "u1", "p1"); s.ExternalAt != nil {
		t.Fatal("the removed address still counts as saved")
	}
	if got, err := browsers.External(ctx, db, v, "u1", "p1"); err != nil || got != "" {
		t.Fatalf("removed: %q %v", got, err)
	}
}

// TestSecretsSealed: a proxy password and the external address are never stored or shown in clear,
// and survive a change of the master key.
func TestSecretsSealed(t *testing.T) {
	ctx, db, v := fixture(t)
	const proxy = "socks5://me:hunter2@proxy.example:1080"
	b := of("u1", "p1", "c1", browsers.KindTask)
	b.Setup = browsers.BrowserSetup{Language: "ja-JP", Device: "phone", Width: 390, Height: 844, Proxy: proxy}
	b, err := browsers.Create(ctx, db, v, b)
	ok(t, err)
	if b.Setup.Proxy != "socks5://me@proxy.example:1080" || b.Setup.Language != "ja-JP" || b.Setup.Width != 390 {
		t.Fatalf("setup %+v", b.Setup)
	}
	ok(t, browsers.SetExternal(ctx, db, v, "u1", "p1", "wss://x.example/?t=hunter2"))
	var leaks int
	ok(t, store.QueryRow(ctx, db, `SELECT (SELECT count(*) FROM at_browsers b WHERE b::text LIKE '%hunter2%')
		+ (SELECT count(*) FROM at_projects p WHERE p::text LIKE '%hunter2%')`).Scan(&leaks))
	if leaks != 0 {
		t.Fatal("a secret is stored in clear")
	}

	both, _ := credvault.New("key-two", "key-one")
	if n, err := browsers.Reseal(ctx, db, both); err != nil || n != 2 {
		t.Fatalf("reseal %d %v", n, err)
	}
	if n, err := browsers.Reseal(ctx, db, both); err != nil || n != 0 {
		t.Fatalf("second reseal %d %v", n, err)
	}
	b, err = browsers.Get(ctx, db, "u1", b.ID)
	ok(t, err)
	next, _ := credvault.New("key-two")
	if got, err := b.ProxyURL(next); err != nil || got != proxy {
		t.Fatalf("proxy %q %v", got, err)
	}

	open := of("u1", "p1", "c1", browsers.KindTask)
	open.Setup.Proxy = "socks5h://proxy.example:1080"
	open, err = browsers.Create(ctx, db, nil, open) // no password: no vault needed
	ok(t, err)
	if got, err := open.ProxyURL(nil); err != nil || got != "socks5h://proxy.example:1080" {
		t.Fatalf("proxy %q %v", got, err)
	}
	for _, bad := range []string{"proxy.example:1080", "ftp://proxy.example", "http://me:hunter2@proxy.example:port"} {
		open.Setup.Proxy = bad
		_, err := browsers.Create(ctx, db, v, open)
		is(t, err, browsers.ErrBadProxy)
	}
}
