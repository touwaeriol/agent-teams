package httpapi

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"encoding/pem"
	"slices"
	"strings"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"

	"github.com/touwaeriol/agent-teams/server/internal/sshdial"
	"github.com/touwaeriol/agent-teams/server/internal/sshdial/sshtest"
	"github.com/touwaeriol/agent-teams/server/internal/store"
)

// TestSSHKeysCRUD (#163): upload (passphrase opened, not kept), duplicate fingerprint, generate (the
// private key is returned once), rename, another user's keys, delete.
func TestSSHKeysCRUD(t *testing.T) {
	h := newHarness(t)
	c, _ := h.signUp("a@example.com")
	other, _ := h.signUp("b@example.com")
	signer, keyPEM := sshtest.NewKey(t, "pp-secret")

	rk, _ := rsa.GenerateKey(rand.Reader, 1024)
	block, _ := ssh.MarshalPrivateKey(rk, "")
	for name, body := range map[string]map[string]any{
		"no name":            {"name": " ", "private_key": keyPEM, "passphrase": "pp-secret"},
		"no key":             {"name": "k"},
		"missing passphrase": {"name": "k", "private_key": keyPEM},
		"wrong passphrase":   {"name": "k", "private_key": keyPEM, "passphrase": "nope"},
		"garbage":            {"name": "k", "private_key": "not a key"},
		"rsa 1024":           {"name": "k", "private_key": string(pem.EncodeToMemory(block))},
		"both":               {"name": "k", "private_key": keyPEM, "generate": true},
	} {
		if r := c.do("POST", "/api/ssh-keys", body); r.Status != 422 {
			t.Errorf("%s = %d %s", name, r.Status, r.Body)
		}
	}

	var up SSHKeyCreated
	r := c.must(201, "POST", "/api/ssh-keys", map[string]any{"name": "laptop", "private_key": keyPEM, "passphrase": "pp-secret"}, &up)
	noSecrets(t, r, "pp-secret")
	if up.Kind != "ed25519" || up.Bits != 256 || !up.HasPassphrase || up.Generated || up.Fingerprint != ssh.FingerprintSHA256(signer.PublicKey()) ||
		!strings.HasPrefix(up.PublicKey, "ssh-ed25519 ") || len(up.UsedBy) != 0 || !strings.HasPrefix(up.ID, "sk_") {
		t.Fatalf("uploaded %+v", up)
	}
	r = c.do("POST", "/api/ssh-keys", map[string]any{"name": "again", "private_key": keyPEM, "passphrase": "pp-secret"})
	if e := r.apiError(t); r.Status != 409 || e.Code != "key_exists" || e.Message.Params["id"] != up.ID || e.Message.Params["name"] != "laptop" {
		t.Fatalf("duplicate = %d %s", r.Status, r.Body)
	}

	var gen SSHKeyCreated
	r = c.must(201, "POST", "/api/ssh-keys", map[string]any{"name": "generated", "generate": true}, &gen)
	if !gen.Generated || gen.Kind != "ed25519" || gen.HasPassphrase || !strings.Contains(gen.PrivateKey, "OPENSSH PRIVATE KEY") {
		t.Fatalf("generated %+v", gen.SSHKeyView)
	}
	gs, err := ssh.ParsePrivateKey([]byte(gen.PrivateKey))
	if err != nil || ssh.FingerprintSHA256(gs.PublicKey()) != gen.Fingerprint {
		t.Fatalf("generated private key %v", err)
	}
	if r := c.do("POST", "/api/ssh-keys", map[string]any{"name": "laptop", "generate": true}); r.Status != 409 || r.apiError(t).Code != "key_name_taken" {
		t.Fatalf("taken name = %d %s", r.Status, r.Body)
	}

	var list []SSHKeyView
	r = c.must(200, "GET", "/api/ssh-keys", nil, &list)
	noSecrets(t, r, "pp-secret")
	if len(list) != 2 || list[0].Name != "generated" || list[1].Name != "laptop" {
		t.Fatalf("list %+v", list)
	}
	other.must(200, "GET", "/api/ssh-keys", nil, &list)
	if len(list) != 0 {
		t.Fatalf("other sees %+v", list)
	}
	if r := other.do("PATCH", "/api/ssh-keys/"+up.ID, map[string]any{"name": "mine"}); r.Status != 404 {
		t.Fatalf("other rename = %d", r.Status)
	}
	if r := other.do("DELETE", "/api/ssh-keys/"+up.ID, nil); r.Status != 404 {
		t.Fatalf("other delete = %d", r.Status)
	}
	// Another user may hold the same key.
	other.must(201, "POST", "/api/ssh-keys", map[string]any{"name": "laptop", "private_key": keyPEM, "passphrase": "pp-secret"}, nil)

	var renamed SSHKeyView
	r = c.must(200, "PATCH", "/api/ssh-keys/"+up.ID, map[string]any{"name": " work laptop "}, &renamed)
	noSecrets(t, r)
	if renamed.Name != "work laptop" {
		t.Fatalf("renamed %+v", renamed)
	}
	if r := c.do("PATCH", "/api/ssh-keys/"+up.ID, map[string]any{"name": "generated"}); r.Status != 409 || r.apiError(t).Code != "key_name_taken" {
		t.Fatalf("rename to taken = %d %s", r.Status, r.Body)
	}
	c.must(204, "DELETE", "/api/ssh-keys/"+gen.ID, nil, nil)
	if r := c.do("DELETE", "/api/ssh-keys/"+gen.ID, nil); r.Status != 404 {
		t.Fatalf("delete again = %d", r.Status)
	}
}

// keyPassphrase is long enough that random ids and keys in a response never contain it by chance.
const keyPassphrase = "key-passphrase-7Qz"

// TestServersWithSSHKeys (#163): servers pick a key by key_id, older clients' inline private keys
// land in the list (shared by fingerprint), a key server moves without re-entering a credential,
// and deleting a key in use leaves its servers marked key_missing with a clear test error.
func TestServersWithSSHKeys(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	c, _ := h.signUp("a@example.com")
	other, _ := h.signUp("b@example.com")
	userKey, keyPEM := sshtest.NewKey(t, keyPassphrase)
	target := sshtest.Start(t, "deploy", "right-pw", userKey.PublicKey())
	if err := h.db.SaveSetting(ctx, sshdial.SettingKey, sshdial.AllowedSetting{CIDRs: []string{"127.0.0.1/32"}}); err != nil {
		t.Fatal(err)
	}
	var key, foreign SSHKeyCreated
	c.must(201, "POST", "/api/ssh-keys", map[string]any{"name": "deploy", "private_key": keyPEM, "passphrase": keyPassphrase}, &key)
	other.must(201, "POST", "/api/ssh-keys", map[string]any{"name": "x", "generate": true}, &foreign)

	keyServer := func(name, keyID string) map[string]any {
		return map[string]any{"name": name, "host": target.Host, "port": target.Port, "username": "deploy",
			"auth": map[string]any{"kind": "private_key", "key_id": keyID}}
	}
	for _, id := range []string{"sk_nope", foreign.ID} {
		if r := c.do("POST", "/api/servers", keyServer("bad", id)); r.Status != 422 || r.apiError(t).Code != "key_not_found" {
			t.Fatalf("key %s = %d %s", id, r.Status, r.Body)
		}
	}
	if r := c.do("POST", "/api/servers", keyServer("bad", "")); r.Status != 422 {
		t.Fatalf("no key = %d %s", r.Status, r.Body)
	}
	var box ServerView
	r := c.must(201, "POST", "/api/servers", keyServer("box", key.ID), &box)
	noSecrets(t, r, keyPassphrase)
	if box.SSHKey == nil || box.SSHKey.ID != key.ID || box.SSHKey.Name != "deploy" || box.SSHKey.Fingerprint != key.Fingerprint ||
		box.KeyMissing || box.KeyFingerprint != key.Fingerprint || !box.HasPassphrase {
		t.Fatalf("key server %+v", box)
	}
	test := func(id string) ServerTestResult {
		t.Helper()
		var res ServerTestResult
		r := c.must(200, "POST", "/api/servers/"+id+"/test", nil, &res)
		noSecrets(t, r, keyPassphrase)
		return res
	}
	if res := test(box.ID); !res.OK {
		t.Fatalf("test with key %+v", res)
	}

	// An older client sends the same private key inline: the list keeps one row; a new key is added.
	var legacy, legacyNew, pw ServerView
	c.must(201, "POST", "/api/servers", map[string]any{"name": "old-client", "host": target.Host, "port": target.Port, "username": "deploy",
		"auth": map[string]any{"kind": "private_key", "private_key": keyPEM, "passphrase": keyPassphrase}}, &legacy)
	if legacy.SSHKey == nil || legacy.SSHKey.ID != key.ID {
		t.Fatalf("inline key not shared %+v", legacy)
	}
	_, newPEM := sshtest.NewKey(t, "")
	c.must(201, "POST", "/api/servers", map[string]any{"name": "old-client2", "host": "203.0.113.30", "username": "deploy",
		"auth": map[string]any{"kind": "private_key", "private_key": newPEM}}, &legacyNew)
	if legacyNew.SSHKey == nil || legacyNew.SSHKey.Name != "old-client2-key" {
		t.Fatalf("inline key not added %+v", legacyNew)
	}
	if res := test(legacy.ID); !res.OK {
		t.Fatalf("test inline-key server %+v", res)
	}

	// A key server moves without a new credential; a password server switches to a key.
	var upd ServerView
	c.must(200, "PATCH", "/api/servers/"+legacyNew.ID, map[string]any{"host": "203.0.113.31", "username": "root"}, &upd)
	if upd.Host != "203.0.113.31" || upd.SSHKey == nil {
		t.Fatalf("moved key server %+v", upd)
	}
	c.must(201, "POST", "/api/servers", passwordServer("pw", target.Host, target.Port, "right-pw"), &pw)
	r = c.must(200, "PATCH", "/api/servers/"+pw.ID, map[string]any{"auth": map[string]any{"kind": "private_key", "key_id": key.ID}}, &upd)
	noSecrets(t, r, "right-pw")
	if upd.AuthKind != "private_key" || upd.SSHKey == nil || upd.SSHKey.ID != key.ID {
		t.Fatalf("switched %+v", upd)
	}
	if res := test(pw.ID); !res.OK {
		t.Fatalf("test switched server %+v", res)
	}
	if r := c.do("PATCH", "/api/servers/"+pw.ID, map[string]any{"auth": map[string]any{"kind": "private_key", "key_id": foreign.ID}}); r.Status != 422 {
		t.Fatalf("pick another user's key = %d", r.Status)
	}

	var list []SSHKeyView
	r = c.must(200, "GET", "/api/ssh-keys", nil, &list)
	noSecrets(t, r, keyPassphrase)
	if len(list) != 2 || list[0].Name != "deploy" || len(list[0].UsedBy) != 3 || list[0].UsedBy[0].Name != "box" {
		t.Fatalf("keys %+v", list)
	}

	// Deleting a key in use is allowed; its servers keep no key and say so.
	c.must(204, "DELETE", "/api/ssh-keys/"+key.ID, nil, nil)
	var got ServerView
	r = c.must(200, "GET", "/api/servers/"+box.ID, nil, &got)
	noSecrets(t, r, keyPassphrase)
	if got.SSHKey != nil || !got.KeyMissing || got.AuthKind != "private_key" {
		t.Fatalf("after key delete %+v", got)
	}
	if res := test(box.ID); res.OK || res.Error != "ssh_key_deleted" {
		t.Fatalf("test without key %+v", res)
	}
	var servers []ServerView
	r = c.must(200, "GET", "/api/servers", nil, &servers)
	noSecrets(t, r, keyPassphrase, "right-pw")
	missing := 0
	for _, s := range servers {
		if s.KeyMissing {
			missing++
		}
	}
	if missing != 3 {
		t.Fatalf("key_missing on %d servers: %+v", missing, servers)
	}
	// Picking another key makes it usable again; renaming needs nothing.
	var again SSHKeyCreated
	c.must(201, "POST", "/api/ssh-keys", map[string]any{"name": "deploy2", "private_key": keyPEM, "passphrase": keyPassphrase}, &again)
	c.must(200, "PATCH", "/api/servers/"+box.ID, map[string]any{"name": "box2"}, nil)
	c.must(200, "PATCH", "/api/servers/"+box.ID, map[string]any{"auth": map[string]any{"kind": "private_key", "key_id": again.ID}}, &got)
	if got.KeyMissing || got.SSHKey == nil {
		t.Fatalf("re-picked %+v", got)
	}
	if res := test(box.ID); !res.OK {
		t.Fatalf("test after re-pick %+v", res)
	}
}

// TestInlineKeyServerFailureLeavesNoKey (#163): an older client's inline private key is added to the
// list in the server write's transaction, so a write that fails (name taken, unknown server) leaves
// no key behind; the inline key follows the upload rules (RSA ≥ 2048, blank space and CRLF).
func TestInlineKeyServerFailureLeavesNoKey(t *testing.T) {
	h := newHarness(t)
	c, _ := h.signUp("a@example.com")
	inline := func(name, key string) map[string]any {
		return map[string]any{"name": name, "host": "203.0.113.40", "username": "deploy",
			"auth": map[string]any{"kind": "private_key", "private_key": key}}
	}
	keyCount := func() int {
		t.Helper()
		var list []SSHKeyView
		c.must(200, "GET", "/api/ssh-keys", nil, &list)
		return len(list)
	}
	c.must(201, "POST", "/api/servers", passwordServer("taken", "203.0.113.41", 22, "x"), nil)
	_, keyPEM := sshtest.NewKey(t, "")
	if r := c.do("POST", "/api/servers", inline("taken", keyPEM)); r.Status != 409 || r.apiError(t).Code != "server_name_taken" {
		t.Fatalf("taken name = %d %s", r.Status, r.Body)
	}
	if r := c.do("PATCH", "/api/servers/srv_nope", map[string]any{"auth": inline("", keyPEM)["auth"]}); r.Status != 404 {
		t.Fatalf("unknown server = %d %s", r.Status, r.Body)
	}
	rk, _ := rsa.GenerateKey(rand.Reader, 1024)
	block, _ := ssh.MarshalPrivateKey(rk, "")
	if r := c.do("POST", "/api/servers", inline("weak", string(pem.EncodeToMemory(block)))); r.Status != 422 {
		t.Fatalf("rsa 1024 inline = %d %s", r.Status, r.Body)
	}
	if n := keyCount(); n != 0 {
		t.Fatalf("failed writes left %d keys", n)
	}
	var srv ServerView
	c.must(201, "POST", "/api/servers", inline("ok", " \r\n"+strings.ReplaceAll(keyPEM, "\n", "\r\n")+"\n "), &srv)
	if srv.SSHKey == nil || srv.SSHKey.Name != "ok-key" || keyCount() != 1 {
		t.Fatalf("pasted inline key %+v", srv)
	}
}

// TestSSHKeyDeleteCutsServers (#163): deleting a key revokes the certificates naming the servers that
// used it and tells their projects' sessions (ssh.servers_update); picking a key again tells them too.
func TestSSHKeyDeleteCutsServers(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	c, me := h.signUp("a@example.com")
	c.must(200, "GET", "/api/roles", nil, nil) // seeds the default templates
	execSQL(t, h, `INSERT INTO at_roles (id, user_id, tier, role, read_only) VALUES ('ro_k1', $1, 'member', 'sk-dev', false)`, me.ID)
	var prj ProjectView
	c.must(201, "POST", "/api/projects", map[string]any{"name": "P"}, &prj)
	var key, spare SSHKeyCreated
	c.must(201, "POST", "/api/ssh-keys", map[string]any{"name": "k", "generate": true}, &key)
	c.must(201, "POST", "/api/ssh-keys", map[string]any{"name": "spare", "generate": true}, &spare)
	var box, pw ServerView
	c.must(201, "POST", "/api/servers", map[string]any{"name": "box", "host": "203.0.113.50", "username": "deploy",
		"auth": map[string]any{"kind": "private_key", "key_id": key.ID}}, &box)
	c.must(201, "POST", "/api/servers", passwordServer("pw", "203.0.113.51", 22, "x"), &pw)
	c.must(200, "PUT", "/api/projects/"+prj.ID+"/servers", map[string]any{"servers": []map[string]any{
		{"server_id": box.ID, "roles": []string{"sk-dev"}}, {"server_id": pw.ID, "roles": []string{"sk-dev"}}}}, nil)
	cert := func(name string) int64 {
		t.Helper()
		x, err := h.db.InsertSSHCert(ctx, store.SSHCert{SessionID: "s_k", OpenGen: 1, NodeID: "n", ProjectID: prj.ID, Role: "sk-dev",
			PubkeyFP: "SHA256:k", Principals: []string{name}, ValidAfter: time.Now(), ValidBefore: time.Now().Add(10 * time.Minute)})
		if err != nil {
			t.Fatal(err)
		}
		return x.Serial
	}
	boxCert := cert("box")
	cert("pw")
	h.ssh.take()

	c.must(204, "DELETE", "/api/ssh-keys/"+key.ID, nil, nil)
	if revoked, changed := h.ssh.take(); !slices.Equal(revoked, []int64{boxCert}) || !slices.Equal(changed, []string{prj.ID}) {
		t.Fatalf("delete: revoked %v changed %v", revoked, changed)
	}
	c.must(204, "DELETE", "/api/ssh-keys/"+spare.ID, nil, nil) // used by nothing: nobody to tell
	if revoked, changed := h.ssh.take(); len(revoked) != 0 || len(changed) != 0 {
		t.Fatalf("unused delete: revoked %v changed %v", revoked, changed)
	}
	var again SSHKeyCreated
	c.must(201, "POST", "/api/ssh-keys", map[string]any{"name": "k2", "generate": true}, &again)
	c.must(200, "PATCH", "/api/servers/"+box.ID, map[string]any{"auth": map[string]any{"kind": "private_key", "key_id": again.ID}}, nil)
	if _, changed := h.ssh.take(); !slices.Equal(changed, []string{prj.ID}) {
		t.Fatalf("re-pick changed %v", changed)
	}
}
