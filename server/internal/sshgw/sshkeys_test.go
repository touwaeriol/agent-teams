package sshgw

import (
	"slices"
	"strings"
	"testing"

	"golang.org/x/crypto/ssh"

	"github.com/touwaeriol/agent-teams/server/internal/credvault"
	"github.com/touwaeriol/agent-teams/server/internal/sshdial/sshtest"
	"github.com/touwaeriol/agent-teams/server/internal/store"
)

// addInlineKeyServer stores tg as a server the way servers were kept before the key list: the
// private key (with its passphrase) sealed in the row with ServerAAD.
func (f *fixture) addInlineKeyServer(name string, tg *target, key, passphrase string) store.RemoteServer {
	f.t.Helper()
	id := store.NewID("srv")
	sealed, _, err := f.vault.SealCredential(credvault.ServerAAD(f.user, id, credvault.AuthPrivateKey, "127.0.0.1", tg.port(), "deploy"),
		credvault.AuthPrivateKey, credvault.Credential{PrivateKey: key, Passphrase: passphrase})
	if err != nil {
		f.t.Fatal(err)
	}
	srv, err := f.s.CreateRemoteServer(f.ctx, store.RemoteServer{ID: id, UserID: f.user, Name: name, Host: "127.0.0.1",
		Port: tg.port(), Username: "deploy", AuthKind: credvault.AuthPrivateKey},
		store.ServerCredential{Sealed: sealed})
	if err != nil {
		f.t.Fatal(err)
	}
	f.pinHostKey(srv, tg.hostKeyLine())
	if err := f.s.AddProjectServer(f.ctx, f.user, f.project, srv.ID); err != nil {
		f.t.Fatal(err)
	}
	if _, err := f.s.SetProjectServerGrants(f.ctx, f.user, f.project, srv.ID, []string{"dev"}); err != nil {
		f.t.Fatal(err)
	}
	return srv
}

// TestGatewayKeyListMigration (#163): two servers keeping the same passphrase-protected key inline
// connect before the ssh-key-migration, end up sharing one key of the list after it, still connect
// through the gateway, and a second run changes nothing. Deleting the key leaves them unconnectable
// with a clear reason.
func TestGatewayKeyListMigration(t *testing.T) {
	f := newFixture(t)
	signer, keyPEM := sshtest.NewKey(t, "pp-xyz")
	tg := newTarget(t, "unused-password")
	tg.userKey = signer.PublicKey()
	a := f.addInlineKeyServer("kb-a", tg, keyPEM, "pp-xyz")
	b := f.addInlineKeyServer("kb-b", tg, keyPEM, "pp-xyz")
	sid := f.session("dev-1", "member", "dev", `{}`)
	run := func(name string) (string, error) { return f.g.RunForSession(f.ctx, sid, name, Command{Line: "uptime"}) }
	if out, err := run("kb-a"); err != nil || out != "ran: uptime\n" {
		t.Fatalf("before migration: %q %v", out, err)
	}

	moved, skipped, err := f.s.MigrateServerKeys(f.ctx, f.vault)
	if err != nil || moved != 2 || len(skipped) != 0 {
		t.Fatalf("migrate: %d %v %v", moved, skipped, err)
	}
	keys, err := f.s.SSHKeys(f.ctx, f.user)
	if err != nil || len(keys) != 1 || keys[0].Name != "kb-a-key" || !keys[0].HasPassphrase || keys[0].Fingerprint != ssh256(signer) {
		t.Fatalf("keys %+v %v", keys, err)
	}
	for _, srv := range []store.RemoteServer{a, b} {
		sec, err := f.s.RemoteServerSecret(f.ctx, f.user, srv.ID)
		if err != nil || sec.SSHKeyID == nil || *sec.SSHKeyID != keys[0].ID || sec.CredInline || sec.Sealed.Ciphertext != nil {
			t.Fatalf("%s after migration: %+v %v", srv.Name, sec.RemoteServer, err)
		}
		if out, err := run(srv.Name); err != nil || out != "ran: uptime\n" {
			t.Fatalf("%s after migration: %q %v", srv.Name, out, err)
		}
	}
	if moved, skipped, err := f.s.MigrateServerKeys(f.ctx, f.vault); err != nil || moved != 0 || len(skipped) != 0 {
		t.Fatalf("second run: %d %v %v", moved, skipped, err)
	}

	gone, err := f.s.DeleteSSHKey(f.ctx, f.user, keys[0].ID)
	if err != nil || len(gone.Servers) != 2 || len(gone.Projects) != 1 || gone.Projects[0] != f.project {
		t.Fatalf("delete: %+v %v", gone, err)
	}
	// The session's server list (and so its next certificate) leaves them out now.
	if _, servers, err := f.s.SessionServers(f.ctx, sid); err != nil || slices.ContainsFunc(servers, func(r store.RemoteServer) bool {
		return r.ID == a.ID || r.ID == b.ID
	}) {
		t.Fatalf("session servers after key delete: %+v %v", servers, err)
	}
	srv, err := f.s.RemoteServer(f.ctx, f.user, a.ID)
	if err != nil || srv.SSHKeyID != nil || !srv.KeyMissing() {
		t.Fatalf("server after key delete: %+v %v", srv, err)
	}
	if _, err := run("kb-a"); err == nil || !strings.Contains(err.Error(), "SSH 密钥已删除") {
		t.Fatalf("deleted key: %v", err)
	}
	f.waitAudit(store.SSHAuditDenied, "ssh_key_deleted")
}

// TestKeyMigrationSkipsUnreadable: a credential that no longer opens is skipped, named, and kept.
func TestKeyMigrationSkipsUnreadable(t *testing.T) {
	f := newFixture(t)
	_, keyPEM := sshtest.NewKey(t, "")
	srv := f.addInlineKeyServer("kb-broken", f.tg, keyPEM, "")
	f.exec(`UPDATE at_remote_servers SET username = 'moved' WHERE id = $1`, srv.ID) // AAD no longer matches
	moved, skipped, err := f.s.MigrateServerKeys(f.ctx, f.vault)
	if err != nil || moved != 0 || len(skipped) != 1 || !strings.HasPrefix(skipped[0], "kb-broken") {
		t.Fatalf("migrate: %d %v %v", moved, skipped, err)
	}
	if sec, err := f.s.RemoteServerSecret(f.ctx, f.user, srv.ID); err != nil || !sec.CredInline || sec.SSHKeyID != nil {
		t.Fatalf("kept: %+v %v", sec.RemoteServer, err)
	}
}

func ssh256(s interface{ PublicKey() ssh.PublicKey }) string {
	return ssh.FingerprintSHA256(s.PublicKey())
}
