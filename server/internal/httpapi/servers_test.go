package httpapi

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"

	"github.com/touwaeriol/agent-teams/server/internal/credvault"
	"github.com/touwaeriol/agent-teams/server/internal/sshdial"
	"github.com/touwaeriol/agent-teams/server/internal/sshdial/sshtest"
	"github.com/touwaeriol/agent-teams/server/internal/store"
)

func passwordServer(name, host string, port int, pw string) map[string]any {
	return map[string]any{"name": name, "host": host, "port": port, "username": "deploy",
		"auth": map[string]any{"kind": "password", "password": pw}}
}

// noSecrets fails when a response body carries a credential or any sealed column.
func noSecrets(t *testing.T, r response, secrets ...string) {
	t.Helper()
	body := string(r.Body)
	for _, s := range append(secrets, "ciphertext", "wrapped_dek", "dek_nonce", "kek_id", "host_key_mac", "PRIVATE KEY", `"password":`, `"passphrase":`, `"private_key":`) {
		if strings.Contains(body, s) {
			t.Fatalf("response leaks %q: %s", s, body)
		}
	}
}

func (h *harness) vault() *credvault.Vault {
	v, err := credvault.New(testSecret)
	if err != nil {
		h.t.Fatal(err)
	}
	return v
}

func TestServersCRUD(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	c, me := h.signUp("a@example.com")
	other, _ := h.signUp("b@example.com")

	for body, code := range map[string]string{
		`{"name":"Bad Name","host":"203.0.113.10","username":"deploy","auth":{"kind":"password","password":"x"}}`:      "validation",
		`{"name":"prod","host":"-oProxyCommand=x","username":"deploy","auth":{"kind":"password","password":"x"}}`:      "validation",
		`{"name":"prod","host":"127.0.0.1","username":"deploy","auth":{"kind":"password","password":"x"}}`:             "address_blocked",
		`{"name":"prod","host":"169.254.169.254","username":"deploy","auth":{"kind":"password","password":"x"}}`:       "address_blocked",
		`{"name":"prod","host":"203.0.113.10","username":"-x","auth":{"kind":"password","password":"x"}}`:              "validation",
		`{"name":"prod","host":"203.0.113.10","username":"deploy","auth":{"kind":"password","password":""}}`:           "validation",
		`{"name":"prod","host":"203.0.113.10","username":"deploy","auth":{"kind":"private_key","private_key":"nope"}}`: "validation",
	} {
		r := c.do("POST", "/api/servers", json.RawMessage(body))
		if r.Status != 422 || r.apiError(t).Code != code {
			t.Errorf("%s = %d %s", body, r.Status, r.Body)
		}
	}
	_, keyPEM := sshtest.NewKey(t, "pp")
	if r := c.do("POST", "/api/servers", map[string]any{"name": "k", "host": "203.0.113.11", "username": "deploy",
		"auth": map[string]any{"kind": "private_key", "private_key": keyPEM}}); r.Status != 422 {
		t.Fatalf("key without passphrase = %d %s", r.Status, r.Body)
	}

	var prod ServerView
	r := c.must(201, "POST", "/api/servers", passwordServer("prod", "203.0.113.10", 0, "hunter2-secret"), &prod)
	noSecrets(t, r, "hunter2-secret")
	if prod.Port != 22 || prod.AuthKind != "password" || prod.HostKeyFP != "" || len(prod.Projects) != 0 || !strings.HasPrefix(prod.ID, "srv_") {
		t.Fatalf("created %+v", prod)
	}
	var key ServerView
	_, key2PEM := sshtest.NewKey(t, "pp-secret-x")
	r = c.must(201, "POST", "/api/servers", map[string]any{"name": "key-box", "host": "203.0.113.11", "port": 2222, "username": "ops",
		"auth": map[string]any{"kind": "private_key", "private_key": key2PEM, "passphrase": "pp-secret-x"}}, nil)
	r.json(t, &key)
	noSecrets(t, r, "pp-secret-x")
	if !key.HasPassphrase || !strings.HasPrefix(key.KeyFingerprint, "SHA256:") {
		t.Fatalf("key server %+v", key)
	}
	if r := c.do("POST", "/api/servers", passwordServer("prod", "203.0.113.12", 22, "x")); r.Status != 409 {
		t.Fatalf("duplicate = %d", r.Status)
	}
	var list []ServerView
	r = c.must(200, "GET", "/api/servers", nil, &list)
	noSecrets(t, r, "hunter2-secret", "pp-secret-x")
	if len(list) != 2 || list[0].Name != "key-box" {
		t.Fatalf("list %+v", list)
	}
	// Another user sees nothing of it.
	other.must(200, "GET", "/api/servers", nil, &list)
	if len(list) != 0 {
		t.Fatalf("other list %+v", list)
	}
	for _, m := range []string{"GET", "DELETE"} {
		if r := other.do(m, "/api/servers/"+prod.ID, nil); r.Status != 404 {
			t.Fatalf("other %s = %d", m, r.Status)
		}
	}
	if r := other.do("PATCH", "/api/servers/"+prod.ID, map[string]any{"name": "mine"}); r.Status != 404 {
		t.Fatalf("other patch = %d", r.Status)
	}

	// Host, port, username or kind changes need a new credential.
	for _, body := range []map[string]any{{"host": "203.0.113.20"}, {"port": 2200}, {"username": "root"}} {
		if r := c.do("PATCH", "/api/servers/"+prod.ID, body); r.Status != 422 || r.apiError(t).Code != "credential_required" {
			t.Fatalf("patch %v = %d %s", body, r.Status, r.Body)
		}
	}
	if r := c.do("PATCH", "/api/servers/"+prod.ID, map[string]any{"host": "127.0.0.1",
		"auth": map[string]any{"kind": "password", "password": "x"}}); r.Status != 422 || r.apiError(t).Code != "address_blocked" {
		t.Fatalf("patch to loopback = %d %s", r.Status, r.Body)
	}
	var upd ServerView
	r = c.must(200, "PATCH", "/api/servers/"+prod.ID, map[string]any{"host": "203.0.113.20", "port": 2200,
		"auth": map[string]any{"kind": "password", "password": "new-pass-zz"}}, &upd)
	noSecrets(t, r, "new-pass-zz")
	if upd.Host != "203.0.113.20" || upd.Port != 2200 || !upd.CredUpdatedAt.After(prod.CredUpdatedAt) {
		t.Fatalf("updated %+v", upd)
	}
	// The stored credential opens with the row's new values.
	sec, err := h.db.RemoteServerSecret(ctx, me.ID, prod.ID)
	if err != nil {
		t.Fatal(err)
	}
	cred, err := h.vault().OpenCredential(credvault.ServerAAD(me.ID, prod.ID, sec.AuthKind, sec.Host, sec.Port, sec.Username), sec.Sealed)
	if err != nil || cred.Password != "new-pass-zz" {
		t.Fatalf("stored credential %v", err)
	}
	// Switching to a private key; a name change alone needs no credential.
	c.must(200, "PATCH", "/api/servers/"+prod.ID, map[string]any{"auth": map[string]any{"kind": "private_key", "private_key": keyPEM, "passphrase": "pp"}}, &upd)
	if upd.AuthKind != "private_key" || !upd.HasPassphrase {
		t.Fatalf("switched %+v", upd)
	}
	c.must(200, "PATCH", "/api/servers/"+prod.ID, map[string]any{"name": "prod2"}, &upd)
	if r := c.do("PATCH", "/api/servers/"+prod.ID, map[string]any{"name": "key-box"}); r.Status != 409 {
		t.Fatalf("rename to taken = %d", r.Status)
	}

	c.must(204, "DELETE", "/api/servers/"+prod.ID, nil, nil)
	if r := c.do("GET", "/api/servers/"+prod.ID, nil); r.Status != 404 {
		t.Fatalf("after delete = %d", r.Status)
	}
	if n := countAudit(t, h, me.ID, "server_create"); n != 2 {
		t.Fatalf("audit server_create = %d", n)
	}
}

func countAudit(t *testing.T, h *harness, userID, action string) int {
	t.Helper()
	var n int64
	if err := h.db.Pool.Gorm(context.Background()).Table("at_audit_log").Where("user_id = ? AND action = ?", userID, action).Count(&n).Error; err != nil {
		t.Fatal(err)
	}
	return int(n)
}

func execSQL(t *testing.T, h *harness, sql string, args ...any) {
	t.Helper()
	if _, err := store.Exec(context.Background(), h.db.Pool, sql, args...); err != nil {
		t.Fatal(err)
	}
}

func TestProjectServers(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	c, me := h.signUp("a@example.com")
	other, otherUser := h.signUp("b@example.com")
	c.must(200, "GET", "/api/roles", nil, nil) // seeds the default templates
	execSQL(t, h, `INSERT INTO at_roles (id, user_id, tier, role, read_only) VALUES
		('ro_t3a', $1, 'member', 'sx-dev', false), ('ro_t3b', $1, 'member', 'sx-ops', false),
		('ro_t3c', $1, 'member', 'sx-review', true), ('ro_t3d', $1, 'member', 'sx-ro', true)`, me.ID)
	var prj ProjectView
	c.must(201, "POST", "/api/projects", map[string]any{"name": "P"}, &prj)
	var prod, staging, foreign ServerView
	c.must(201, "POST", "/api/servers", passwordServer("prod", "203.0.113.10", 22, "x"), &prod)
	c.must(201, "POST", "/api/servers", passwordServer("staging", "203.0.113.11", 22, "x"), &staging)
	other.must(201, "POST", "/api/servers", passwordServer("foreign", "203.0.113.12", 22, "x"), &foreign)

	var v ProjectServersView
	c.must(200, "GET", "/api/projects/"+prj.ID+"/servers", nil, &v)
	if len(v.Servers) != 0 || len(v.Available) != 2 {
		t.Fatalf("empty view %+v", v)
	}
	// Every role may be granted servers (#125): grantable is always true, reason never set.
	tiers := map[string]bool{}
	for _, r := range v.Roles {
		tiers[r.Tier] = true
		if !r.Grantable || r.Reason != "" {
			t.Errorf("role %+v", r)
		}
	}
	if !tiers["coordinator"] || !tiers["lead"] || !tiers["member"] {
		t.Fatalf("roles %+v", v.Roles)
	}
	put := func(cl *client, status int, servers ...map[string]any) response {
		return cl.must(status, "PUT", "/api/projects/"+prj.ID+"/servers", map[string]any{"servers": servers}, nil)
	}
	grant := func(id string, roles ...string) map[string]any {
		return map[string]any{"server_id": id, "roles": roles}
	}
	if r := put(c, 422, grant(prod.ID, "sx-dev", "nobody")); r.apiError(t).Code != "role_not_grantable" {
		t.Errorf("grant nobody: %s", r.Body)
	}
	put(c, 404, grant(foreign.ID, "sx-dev"))
	put(other, 404, grant(prod.ID, "sx-dev"))
	put(c, 422, grant(prod.ID, "sx-dev"), grant(prod.ID, "sx-ops"))
	if _, changed := h.ssh.take(); len(changed) != 0 {
		t.Fatalf("failed puts notified %v", changed)
	}
	// The coordinator, the lead and read-only roles are granted like any other.
	put(c, 200, grant(prod.ID, "coordinator", "lead", "sx-review", "sx-ro"))
	c.must(200, "GET", "/api/projects/"+prj.ID+"/servers", nil, &v)
	if len(v.Servers) != 1 || !slices.Equal(v.Servers[0].Roles, []string{"coordinator", "lead", "sx-review", "sx-ro"}) {
		t.Fatalf("tier grants %+v", v.Servers)
	}
	h.ssh.take()
	put(c, 200, grant(prod.ID, "sx-ops", "sx-dev"), grant(staging.ID))
	c.must(200, "GET", "/api/projects/"+prj.ID+"/servers", nil, &v)
	if len(v.Servers) != 2 || v.Servers[0].Server.Name != "prod" || !slices.Equal(v.Servers[0].Roles, []string{"sx-dev", "sx-ops"}) ||
		len(v.Servers[1].Roles) != 0 || len(v.Available[0].Projects) != 1 {
		t.Fatalf("view %+v", v)
	}
	if _, changed := h.ssh.take(); !slices.Equal(changed, []string{prj.ID}) {
		t.Fatalf("changed %v", changed)
	}
	put(c, 200, grant(prod.ID, "sx-dev", "sx-ops"), grant(staging.ID)) // same: no notification
	if _, changed := h.ssh.take(); len(changed) != 0 {
		t.Fatalf("unchanged put notified %v", changed)
	}
	if r := other.do("GET", "/api/projects/"+prj.ID+"/servers", nil); r.Status != 404 {
		t.Fatalf("other get = %d", r.Status)
	}
	_ = otherUser

	// Taking sx-ops off prod revokes its certificates naming prod.
	cert, err := h.db.InsertSSHCert(ctx, store.SSHCert{SessionID: "s_x", OpenGen: 1, NodeID: "n", ProjectID: prj.ID, Role: "sx-ops",
		PubkeyFP: "SHA256:k", Principals: []string{"prod"}, ValidAfter: time.Now(), ValidBefore: time.Now().Add(10 * time.Minute)})
	if err != nil {
		t.Fatal(err)
	}
	put(c, 200, grant(prod.ID, "sx-dev"), grant(staging.ID))
	if revoked, changed := h.ssh.take(); !slices.Equal(revoked, []int64{cert.Serial}) || !slices.Equal(changed, []string{prj.ID}) {
		t.Fatalf("revoked %v changed %v", revoked, changed)
	}
	// Renaming and deleting a used server notify its projects.
	c.must(200, "PATCH", "/api/servers/"+staging.ID, map[string]any{"name": "stage"}, nil)
	if _, changed := h.ssh.take(); !slices.Equal(changed, []string{prj.ID}) {
		t.Fatalf("rename changed %v", changed)
	}
	c.must(204, "DELETE", "/api/servers/"+prod.ID, nil, nil)
	if _, changed := h.ssh.take(); !slices.Equal(changed, []string{prj.ID}) {
		t.Fatalf("delete changed %v", changed)
	}
	put(c, 200)
	c.must(200, "GET", "/api/projects/"+prj.ID+"/servers", nil, &v)
	if len(v.Servers) != 0 {
		t.Fatalf("after clearing %+v", v)
	}
}

func TestServerTestConnection(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	c, me := h.signUp("a@example.com")
	userKey, keyPEM := sshtest.NewKey(t, "pp")
	target := sshtest.Start(t, "deploy", "right-pw", userKey.PublicKey())

	// Loopback is blocked until an administrator allows it.
	if r := c.do("POST", "/api/servers", passwordServer("box", target.Host, target.Port, "right-pw")); r.Status != 422 {
		t.Fatalf("loopback = %d", r.Status)
	}
	if err := h.db.SaveSetting(ctx, sshdial.SettingKey, sshdial.AllowedSetting{CIDRs: []string{"127.0.0.1/32"}}); err != nil {
		t.Fatal(err)
	}
	var box, wrong, key ServerView
	c.must(201, "POST", "/api/servers", passwordServer("box", target.Host, target.Port, "right-pw"), &box)
	c.must(201, "POST", "/api/servers", passwordServer("wrong", target.Host, target.Port, "bad-pw"), &wrong)
	c.must(201, "POST", "/api/servers", map[string]any{"name": "key", "host": target.Host, "port": target.Port, "username": "deploy",
		"auth": map[string]any{"kind": "private_key", "private_key": keyPEM, "passphrase": "pp"}}, &key)

	test := func(id string) ServerTestResult {
		t.Helper()
		var res ServerTestResult
		r := c.must(200, "POST", "/api/servers/"+id+"/test", nil, &res)
		noSecrets(t, r, "right-pw", "bad-pw")
		return res
	}
	fp := ssh.FingerprintSHA256(target.HostKey())
	if res := test(box.ID); !res.OK || !res.HostKeyPinned || res.HostKeyFP != fp || res.HostKeyType != "ssh-ed25519" {
		t.Fatalf("first test %+v", res)
	}
	var got ServerView
	c.must(200, "GET", "/api/servers/"+box.ID, nil, &got)
	if got.HostKeyFP != fp || got.HostKeyConfirmedAt == nil {
		t.Fatalf("pinned %+v", got)
	}
	if res := test(box.ID); !res.OK || res.HostKeyPinned {
		t.Fatalf("second test %+v", res)
	}
	if res := test(key.ID); !res.OK {
		t.Fatalf("private key test %+v", res)
	}
	if res := test(wrong.ID); res.OK || res.Error != "auth_failed" || !res.HostKeyPinned {
		t.Fatalf("wrong password %+v", res)
	}

	// The target's host key changes: refused, no login, until the user resets the pin.
	logins := target.Logins.Load()
	target.RotateHostKey(t)
	res := test(box.ID)
	if res.OK || res.Error != "host_key_mismatch" || res.ExpectedHostFP != fp || res.HostKeyFP == fp {
		t.Fatalf("mismatch %+v", res)
	}
	if target.Logins.Load() != logins {
		t.Fatal("credential sent despite host key mismatch")
	}
	c.must(200, "POST", "/api/servers/"+box.ID+"/host-key/reset", nil, &got)
	if got.HostKeyFP != "" {
		t.Fatalf("after reset %+v", got)
	}
	newFP := ssh.FingerprintSHA256(target.HostKey())
	if res := test(box.ID); !res.OK || !res.HostKeyPinned || res.HostKeyFP != newFP {
		t.Fatalf("after reset test %+v", res)
	}

	// A host key written straight into the database (no valid MAC) is not trusted.
	execSQL(t, h, `UPDATE at_remote_servers SET host_key = $1 WHERE id = $2`, strings.TrimSpace(string(ssh.MarshalAuthorizedKey(target.HostKey()))), key.ID)
	if res := test(key.ID); res.OK || res.Error != "host_key_invalid" {
		t.Fatalf("forged host key %+v", res)
	}
	// A credential that no longer matches the row (host changed behind the API) does not open.
	execSQL(t, h, `UPDATE at_remote_servers SET username = 'root' WHERE id = $1`, wrong.ID)
	if res := test(wrong.ID); res.OK || res.Error != "credential_unreadable" {
		t.Fatalf("moved credential %+v", res)
	}
	// Nothing listening.
	var closed ServerView
	c.must(201, "POST", "/api/servers", passwordServer("closed", "127.0.0.1", 1, "x"), &closed)
	if res := test(closed.ID); res.OK || (res.Error != "connect_failed" && res.Error != "timeout") {
		t.Fatalf("closed port %+v", res)
	}

	// Every test is in the server's access log.
	var page SshAuditPage
	c.must(200, "GET", "/api/servers/"+box.ID+"/audit?kind=test", nil, &page)
	if len(page.Items) != 4 || page.Items[0].Kind != "test" || page.Items[0].Employee != "user" {
		t.Fatalf("audit %d %+v", len(page.Items), page.Items)
	}
	if countAudit(t, h, me.ID, "server_host_key_pin") != 4 {
		t.Fatalf("pin audit = %d", countAudit(t, h, me.ID, "server_host_key_pin"))
	}

	// Rate limit: 10 tests per server per minute.
	var last response
	for i := 0; i < 10; i++ {
		last = c.do("POST", "/api/servers/"+closed.ID+"/test", nil)
	}
	if last.Status != 429 {
		t.Fatalf("rate limit = %d", last.Status)
	}
}

func TestServerAudit(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	c, me := h.signUp("a@example.com")
	other, otherUser := h.signUp("b@example.com")
	var prj, otherPrj ProjectView
	c.must(201, "POST", "/api/projects", map[string]any{"name": "P"}, &prj)
	other.must(201, "POST", "/api/projects", map[string]any{"name": "O"}, &otherPrj)
	var prod ServerView
	c.must(201, "POST", "/api/servers", passwordServer("prod", "203.0.113.10", 22, "x"), &prod)
	for i := 0; i < 5; i++ {
		kind, emp := store.SSHAuditExec, "dev-1"
		if i%2 == 1 {
			kind, emp = store.SSHAuditDenied, "dev-2"
		}
		if _, err := h.db.InsertSSHAudit(ctx, store.SSHAudit{UserID: me.ID, ProjectID: prj.ID, ServerID: prod.ID, ServerName: "prod",
			Employee: emp, Kind: kind, Command: fmt.Sprintf("echo %d", i)}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := h.db.InsertSSHAudit(ctx, store.SSHAudit{UserID: otherUser.ID, ProjectID: otherPrj.ID, ServerID: prod.ID, Kind: "exec"}); err != nil {
		t.Fatal(err)
	}
	var page SshAuditPage
	var seen []string
	url := "/api/projects/" + prj.ID + "/server-audit?limit=2"
	for i := 0; i < 5; i++ {
		c.must(200, "GET", url, nil, &page)
		for _, it := range page.Items {
			seen = append(seen, it.Command)
		}
		if page.NextCursor == nil {
			break
		}
		url = "/api/projects/" + prj.ID + "/server-audit?limit=2&cursor=" + *page.NextCursor
	}
	if !slices.Equal(seen, []string{"echo 4", "echo 3", "echo 2", "echo 1", "echo 0"}) {
		t.Fatalf("paged %v", seen)
	}
	c.must(200, "GET", "/api/projects/"+prj.ID+"/server-audit?kind=denied&employee=dev-2", nil, &page)
	if len(page.Items) != 2 {
		t.Fatalf("filtered %d", len(page.Items))
	}
	c.must(200, "GET", "/api/servers/"+prod.ID+"/audit?employee=dev-1", nil, &page)
	if len(page.Items) != 3 {
		t.Fatalf("server audit %d", len(page.Items))
	}
	if r := c.do("GET", "/api/servers/"+prod.ID+"/audit?cursor=junk", nil); r.Status != 400 {
		t.Fatalf("bad cursor = %d", r.Status)
	}
	if r := other.do("GET", "/api/projects/"+prj.ID+"/server-audit", nil); r.Status != 404 {
		t.Fatalf("other project audit = %d", r.Status)
	}
	if r := other.do("GET", "/api/servers/"+prod.ID+"/audit", nil); r.Status != 404 {
		t.Fatalf("other server audit = %d", r.Status)
	}
}

// TestServerRoles: role templates tick servers (from the servers page or the roles save), and
// apply-roles overwrites every project's servers and grants with them and notifies the gateway.
func TestServerRoles(t *testing.T) {
	h := newHarness(t)
	c, me := h.signUp("a@example.com")
	other, _ := h.signUp("b@example.com")
	var body RolesBody
	c.must(200, "GET", "/api/roles", nil, &body) // seeds the default templates
	execSQL(t, h, `INSERT INTO at_roles (id, user_id, tier, role, read_only) VALUES
		('ro_t4a', $1, 'member', 'sx-dev', false), ('ro_t4b', $1, 'member', 'sx-review', true)`, me.ID)
	var prj ProjectView
	c.must(201, "POST", "/api/projects", map[string]any{"name": "P"}, &prj)
	var prod, staging ServerView
	c.must(201, "POST", "/api/servers", passwordServer("prod", "203.0.113.10", 22, "x"), &prod)
	c.must(201, "POST", "/api/servers", passwordServer("staging", "203.0.113.11", 22, "x"), &staging)
	if len(prod.Roles) != 0 {
		t.Fatalf("new server roles %v", prod.Roles)
	}

	setRoles := func(cl *client, status int, id string, roles ...string) ServerView {
		var v ServerView
		r := cl.do("PUT", "/api/servers/"+id+"/roles", map[string]any{"roles": roles})
		if r.Status != status {
			t.Fatalf("set roles %v = %d %s", roles, r.Status, r.Body)
		}
		if status == 200 {
			r.json(t, &v)
		}
		return v
	}
	setRoles(c, 422, prod.ID, "nobody")
	// Any role may tick a server (#125): the lead and a read-only role too.
	if v := setRoles(c, 200, staging.ID, "lead", "sx-review"); !slices.Equal(v.Roles, []string{"lead", "sx-review"}) {
		t.Fatalf("tier roles view %+v", v)
	}
	setRoles(c, 200, staging.ID)
	setRoles(other, 404, prod.ID, "sx-dev")
	if v := setRoles(c, 200, prod.ID, "sx-dev"); !slices.Equal(v.Roles, []string{"sx-dev"}) {
		t.Fatalf("set roles view %+v", v)
	}
	var list []ServerView
	c.must(200, "GET", "/api/servers", nil, &list)
	if !slices.Equal(list[0].Roles, []string{"sx-dev"}) || len(list[1].Roles) != 0 {
		t.Fatalf("list roles %+v", list)
	}
	// Ticking changes the templates only: projects wait for apply-roles.
	var v ProjectServersView
	c.must(200, "GET", "/api/projects/"+prj.ID+"/servers", nil, &v)
	if len(v.Servers) != 0 {
		t.Fatalf("project changed before apply %+v", v.Servers)
	}
	if _, changed := h.ssh.take(); len(changed) != 0 {
		t.Fatalf("ticking notified %v", changed)
	}

	// The roles save sees the same ticks and refuses unknown servers.
	c.must(200, "GET", "/api/roles", nil, &body)
	for i := range body.Roles {
		if body.Roles[i].Role == "sx-dev" && !slices.Equal(body.Roles[i].Servers, []string{"prod"}) {
			t.Fatalf("role servers %v", body.Roles[i].Servers)
		}
		if body.Roles[i].Role == "sx-dev" {
			body.Roles[i].Servers = []string{"ghost"}
		}
	}
	if r := c.do("PUT", "/api/roles", map[string]any{"roles": body.Roles}); r.Status != 422 {
		t.Fatalf("unknown server in role = %d %s", r.Status, r.Body)
	}

	// A project-only grant is replaced by the templates' on apply.
	c.must(200, "PUT", "/api/projects/"+prj.ID+"/servers", map[string]any{"servers": []map[string]any{
		{"server_id": staging.ID, "roles": []string{"sx-dev"}}}}, nil)
	h.ssh.take()
	var res ApplyRoleServersResult
	c.must(200, "POST", "/api/servers/apply-roles", nil, &res)
	if res.Projects != 1 {
		t.Fatalf("apply %+v", res)
	}
	c.must(200, "GET", "/api/projects/"+prj.ID+"/servers", nil, &v)
	if len(v.Servers) != 1 || v.Servers[0].Server.Name != "prod" || !slices.Equal(v.Servers[0].Roles, []string{"sx-dev"}) {
		t.Fatalf("after apply %+v", v.Servers)
	}
	if _, changed := h.ssh.take(); !slices.Equal(changed, []string{prj.ID}) {
		t.Fatalf("apply changed %v", changed)
	}
	if n := countAudit(t, h, me.ID, "servers_apply_roles"); n != 1 {
		t.Fatalf("apply audit %d", n)
	}
	other.must(200, "POST", "/api/servers/apply-roles", nil, &res)
	if res.Projects != 0 {
		t.Fatalf("other apply %+v", res)
	}
}

// TestServerThroughJump: the API of via_server_id, and a test connection that goes through the jump
// server, pins only the target's key and tells the jump server's problems apart.
func TestServerThroughJump(t *testing.T) {
	h := newHarness(t)
	c, me := h.signUp("a@example.com")
	other, _ := h.signUp("b@example.com")
	if err := h.db.SaveSetting(context.Background(), sshdial.SettingKey, sshdial.AllowedSetting{CIDRs: []string{"127.0.0.1/32"}}); err != nil {
		t.Fatal(err)
	}
	hop := sshtest.Start(t, "deploy", "hop-pw-1", nil)
	hop.Forwards.Store(true)
	inner := sshtest.Start(t, "deploy", "inner-pw-2", nil)
	var jump, srv, foreign ServerView
	c.must(201, "POST", "/api/servers", passwordServer("hop", hop.Host, hop.Port, "hop-pw-1"), &jump)
	other.must(201, "POST", "/api/servers", passwordServer("foreign", "203.0.113.12", 22, "x"), &foreign)
	if jump.ViaServerID != nil {
		t.Fatalf("direct by default: %+v", jump)
	}
	// "localhost" is blocked for the console itself; behind the hop it is the hop's.
	body := passwordServer("inner", "localhost", inner.Port, "inner-pw-2")
	if r := c.do("POST", "/api/servers", body); r.Status != 422 || r.apiError(t).Code != "address_blocked" {
		t.Fatalf("direct localhost = %d %s", r.Status, r.Body)
	}
	body["via_server_id"] = foreign.ID
	if r := c.do("POST", "/api/servers", body); r.Status != 422 || r.apiError(t).Code != "jump_server_invalid" {
		t.Fatalf("another user's jump server = %d %s", r.Status, r.Body)
	}
	body["via_server_id"], body["host"] = jump.ID, "-oProxyCommand=x"
	if r := c.do("POST", "/api/servers", body); r.Status != 422 || r.apiError(t).Code != "validation" {
		t.Fatalf("bad host behind a jump server = %d %s", r.Status, r.Body)
	}
	body["host"] = "localhost"
	c.must(201, "POST", "/api/servers", body, &srv)
	if srv.ViaServerID == nil || *srv.ViaServerID != jump.ID {
		t.Fatalf("created %+v", srv)
	}

	test := func(id string) ServerTestResult {
		t.Helper()
		var res ServerTestResult
		r := c.must(200, "POST", "/api/servers/"+id+"/test", nil, &res)
		noSecrets(t, r, "hop-pw-1", "inner-pw-2")
		return res
	}
	// The hop is never trusted on first use here.
	if res := test(srv.ID); res.Error != "jump_failed" || !strings.Contains(res.Message, "hop") || res.HostKeyFP != "" || hop.Logins.Load() != 0 {
		t.Fatalf("unconfirmed hop %+v", res)
	}
	if res := test(jump.ID); !res.OK {
		t.Fatalf("hop %+v", res)
	}
	if res := test(srv.ID); !res.OK || !res.HostKeyPinned || res.HostKeyFP != ssh.FingerprintSHA256(inner.HostKey()) {
		t.Fatalf("through the hop %+v", res)
	}
	// A database failure while loading the hop is an internal error, not a problem of the credential.
	sec, err := h.db.RemoteServerSecret(context.Background(), me.ID, srv.ID)
	if err != nil {
		t.Fatal(err)
	}
	gone, cancel := context.WithCancel(context.Background())
	cancel()
	if res, err := h.server.runServerTest(gone, me.ID, sec); err == nil || res.Error != "" {
		t.Fatalf("database failure: %+v %v", res, err)
	}
	hop.RotateHostKey(t)
	if res := test(srv.ID); res.Error != "jump_failed" || res.HostKeyFP != "" || res.ExpectedHostFP != "" {
		t.Fatalf("changed hop %+v", res)
	}
	var page SshAuditPage
	c.must(200, "GET", "/api/servers/"+srv.ID+"/audit?kind=test", nil, &page)
	if len(page.Items) != 3 || page.Items[0].Reason != "jump_failed" || page.Items[0].Detail["jump"] != "hop" {
		t.Fatalf("audit %+v", page.Items)
	}

	if r := c.do("DELETE", "/api/servers/"+jump.ID, nil); r.Status != 409 || r.apiError(t).Code != "server_in_use" || !strings.Contains(string(r.Body), "inner") {
		t.Fatalf("delete a used jump server = %d %s", r.Status, r.Body)
	}
	// Directly again: the address policy applies to the unchanged host, and the password is needed.
	path := "/api/servers/" + srv.ID
	if r := c.do("PATCH", path, map[string]any{"via_server_id": ""}); r.Status != 422 || r.apiError(t).Code != "address_blocked" {
		t.Fatalf("direct to localhost = %d %s", r.Status, r.Body)
	}
	if r := c.do("PATCH", path, map[string]any{"via_server_id": "", "host": "203.0.113.9"}); r.Status != 422 || r.apiError(t).Code != "credential_required" {
		t.Fatalf("without the password = %d %s", r.Status, r.Body)
	}
	c.must(200, "PATCH", path, map[string]any{"via_server_id": "", "host": "203.0.113.9",
		"auth": map[string]any{"kind": "password", "password": "z"}}, &srv)
	if srv.ViaServerID != nil || srv.HostKeyFP != "" {
		t.Fatalf("direct %+v", srv)
	}
	c.must(204, "DELETE", "/api/servers/"+jump.ID, nil, nil)
}
