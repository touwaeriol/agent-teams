package main

import (
	"context"
	"log/slog"
	"testing"

	"github.com/touwaeriol/agent-teams/server/internal/core"
	"github.com/touwaeriol/agent-teams/server/internal/credvault"
	"github.com/touwaeriol/agent-teams/server/internal/jobs"
	"github.com/touwaeriol/agent-teams/server/internal/notify"
	"github.com/touwaeriol/agent-teams/server/internal/store"
	"github.com/touwaeriol/agent-teams/server/internal/testdb"
)

// TestResealRemote: after AGENT_TEAMS_SECRET_KEYS=new,old and reseal, remote server credentials,
// host key MACs and the SSH keys open with the new key alone; a second reseal writes nothing.
func TestResealRemote(t *testing.T) {
	ctx := context.Background()
	db, err := store.Open(ctx, testdb.Migrated(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(db.Close)
	mustVault := func(keys ...string) *credvault.Vault {
		v, err := credvault.New(keys...)
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
	old := mustVault("old")
	u, err := db.CreateUser(ctx, "reseal@example.com", "h")
	if err != nil {
		t.Fatal(err)
	}
	id := store.NewID("srv")
	aad := credvault.ServerAAD(u.ID, id, credvault.AuthPassword, "h.example", 22, "deploy")
	sealed, _, err := old.SealCredential(aad, credvault.AuthPassword, credvault.Credential{Password: "pw"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.CreateRemoteServer(ctx, store.RemoteServer{ID: id, UserID: u.ID, Name: "prod", Host: "h.example", Port: 22,
		Username: "deploy", AuthKind: credvault.AuthPassword}, store.ServerCredential{Sealed: sealed}); err != nil {
		t.Fatal(err)
	}
	hostKey := "ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIExample"
	mac, _ := old.MAC(credvault.HostKeyMACData(id, "h.example", 22, hostKey))
	if _, err := db.SetRemoteServerHostKey(ctx, u.ID, id, hostKey, "SHA256:x", mac); err != nil {
		t.Fatal(err)
	}
	_, ca, err := credvault.EnsureKey(ctx, db, old, credvault.SessionCAKey)
	if err != nil {
		t.Fatal(err)
	}

	both := mustVault("new", "old")
	err = db.Tx(ctx, func(tx *store.Store) error {
		servers, keys, err := resealRemote(ctx, tx, both)
		if servers != 1 || keys != 1 {
			t.Errorf("resealed %d servers, %d keys", servers, keys)
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	if servers, keys, err := resealRemote(ctx, db, both); err != nil || servers != 0 || keys != 0 {
		t.Fatalf("second reseal %d %d %v", servers, keys, err)
	}

	newOnly := mustVault("new")
	sec, err := db.RemoteServerSecret(ctx, u.ID, id)
	if err != nil {
		t.Fatal(err)
	}
	if c, err := newOnly.OpenCredential(aad, sec.Sealed); err != nil || c.Password != "pw" {
		t.Fatalf("credential after reseal: %v", err)
	}
	if ok, current := newOnly.VerifyMAC(credvault.HostKeyMACData(id, "h.example", 22, hostKey), sec.HostKeyMAC); !ok || !current {
		t.Fatal("host key MAC after reseal")
	}
	if _, got, err := credvault.EnsureKey(ctx, db, newOnly, credvault.SessionCAKey); err != nil || got.Fingerprint != ca.Fingerprint {
		t.Fatalf("CA after reseal: %v", err)
	}
	// A credential no configured key opens stops the reseal (nothing half-done is hidden).
	if _, _, err := resealRemote(ctx, db, mustVault("unrelated")); err == nil {
		t.Fatal("reseal with an unrelated key succeeded")
	}
}

// TestResealGit: Git credentials and repository host key MACs open with the new key alone after
// reseal; a second reseal writes nothing.
func TestResealGit(t *testing.T) {
	ctx := context.Background()
	db, err := store.Open(ctx, testdb.Migrated(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(db.Close)
	old, _ := credvault.New("old")
	both, _ := credvault.New("new", "old")
	newOnly, _ := credvault.New("new")
	u, err := db.CreateUser(ctx, "reseal-git@example.com", "h")
	if err != nil {
		t.Fatal(err)
	}
	id := store.NewID("gc")
	aad := credvault.GitCredAAD(u.ID, id, credvault.GitHTTPSToken, "gitlab.com", "oauth2")
	sealed, _, err := old.SealCredential(aad, credvault.AuthPassword, credvault.Credential{Password: "tok"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.CreateGitCredential(ctx, store.GitCredential{ID: id, UserID: u.ID, Name: "t", Host: "gitlab.com",
		Kind: credvault.GitHTTPSToken, Username: "oauth2"}, store.GitSealed{Sealed: sealed}); err != nil {
		t.Fatal(err)
	}
	repo := store.GitRepo{ID: store.NewID("gr"), UserID: u.ID, Slug: "gitlab.com/a/b", URL: "ssh://git@gitlab.com/a/b.git",
		Transport: "ssh", Host: "gitlab.com", Provider: "gitlab"}
	if _, err := db.CreateGitRepo(ctx, repo); err != nil {
		t.Fatal(err)
	}
	hostKey := "ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIExample"
	mac, _ := old.MAC(credvault.GitHostKeyMACData(repo.ID, "gitlab.com", hostKey))
	if _, err := db.PinGitRepoHostKey(ctx, u.ID, repo.ID, hostKey, "SHA256:x", mac); err != nil {
		t.Fatal(err)
	}
	if creds, keys, err := resealGit(ctx, db, both); err != nil || creds != 1 || keys != 1 {
		t.Fatalf("reseal %d %d %v", creds, keys, err)
	}
	if creds, keys, err := resealGit(ctx, db, both); err != nil || creds != 0 || keys != 0 {
		t.Fatalf("second reseal %d %d %v", creds, keys, err)
	}
	sec, _ := db.GitCredentialSecret(ctx, u.ID, id)
	if c, err := newOnly.OpenCredential(aad, sec.Sealed); err != nil || c.Password != "tok" {
		t.Fatalf("credential after reseal: %v", err)
	}
	r, _ := db.GitRepo(ctx, u.ID, repo.ID)
	if ok, current := newOnly.VerifyMAC(credvault.GitHostKeyMACData(repo.ID, "gitlab.com", hostKey), r.HostKeyMAC); !ok || !current {
		t.Fatal("host key MAC after reseal")
	}
}

// TestResealCommandPush: atctl admin reseal re-wraps the push keys (VAPID) and devices too.
func TestResealCommandPush(t *testing.T) {
	ctx := context.Background()
	db, err := store.Open(ctx, testdb.Migrated(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(db.Close)
	old, _ := credvault.New("old")
	u, err := db.CreateUser(ctx, "reseal-push@example.com", "h")
	if err != nil {
		t.Fatal(err)
	}
	n := notify.New(core.New(db.Pool, nil), db, jobs.New(db.Pool, slog.Default()), old, slog.Default())
	pub := n.VAPIDPublicKey(ctx)
	if _, err := n.RegisterDevice(ctx, u.ID, "", notify.DeviceInput{Platform: notify.PlatformDesktop, DesktopID: "mac-1"}); err != nil {
		t.Fatal(err)
	}
	t.Setenv("DATABASE_URL", "postgres://unused")
	t.Setenv("AGENT_TEAMS_PUBLIC_URL", "https://console.test")
	t.Setenv("AGENT_TEAMS_SECRET_KEYS", "new,old")
	if err := reseal(ctx, db); err != nil {
		t.Fatal(err)
	}
	newOnly, _ := credvault.New("new")
	if n, err := notify.ResealKeys(ctx, db, newOnly); err != nil || n != 0 {
		t.Fatalf("left for a second reseal: %d %v", n, err)
	}
	fresh := notify.New(core.New(db.Pool, nil), db, jobs.New(db.Pool, slog.Default()), newOnly, slog.Default())
	if fresh.VAPIDPublicKey(ctx) != pub {
		t.Fatal("VAPID key does not open with the new key")
	}
}

// TestResealSSHKeys (#163): keys of the SSH key list open with the new key alone after reseal, and a
// server that uses one (no inline credential) still has its host key MAC recomputed.
func TestResealSSHKeys(t *testing.T) {
	ctx := context.Background()
	db, err := store.Open(ctx, testdb.Migrated(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(db.Close)
	old, _ := credvault.New("old")
	both, _ := credvault.New("new", "old")
	newOnly, _ := credvault.New("new")
	u, err := db.CreateUser(ctx, "reseal-keys@example.com", "h")
	if err != nil {
		t.Fatal(err)
	}
	gen, _, err := credvault.GenerateSSHKey("")
	if err != nil {
		t.Fatal(err)
	}
	c, meta, err := credvault.NormalizeSSHKey(gen.PrivateKey, "")
	if err != nil {
		t.Fatal(err)
	}
	k, err := db.AddSSHKey(ctx, old, store.SSHKey{UserID: u.ID, Name: "k", Kind: meta.Kind, Bits: meta.Bits,
		Fingerprint: meta.Fingerprint, PublicKey: meta.PublicKey}, c)
	if err != nil {
		t.Fatal(err)
	}
	id := store.NewID("srv")
	if _, err := db.CreateRemoteServer(ctx, store.RemoteServer{ID: id, UserID: u.ID, Name: "prod", Host: "h.example", Port: 22,
		Username: "deploy", AuthKind: credvault.AuthPrivateKey}, store.ServerCredential{KeyID: &k.ID}); err != nil {
		t.Fatal(err)
	}
	hostKey := "ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIExample"
	mac, _ := old.MAC(credvault.HostKeyMACData(id, "h.example", 22, hostKey))
	if _, err := db.SetRemoteServerHostKey(ctx, u.ID, id, hostKey, "SHA256:x", mac); err != nil {
		t.Fatal(err)
	}
	if n, err := resealSSHKeys(ctx, db, both); err != nil || n != 1 {
		t.Fatalf("reseal keys %d %v", n, err)
	}
	if servers, _, err := resealRemote(ctx, db, both); err != nil || servers != 1 {
		t.Fatalf("reseal servers %d %v", servers, err)
	}
	if n, err := resealSSHKeys(ctx, db, both); err != nil || n != 0 {
		t.Fatalf("second reseal %d %v", n, err)
	}
	sec, err := db.RemoteServerSecret(ctx, u.ID, id)
	if err != nil {
		t.Fatal(err)
	}
	if got, err := sec.Credential(newOnly); err != nil || got.PrivateKey != c.PrivateKey {
		t.Fatalf("key after reseal: %v", err)
	}
	if ok, current := newOnly.VerifyMAC(credvault.HostKeyMACData(id, "h.example", 22, hostKey), sec.HostKeyMAC); !ok || !current {
		t.Fatal("host key MAC after reseal")
	}
}
