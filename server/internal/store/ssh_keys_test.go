package store_test

import (
	"context"
	"slices"
	"strconv"
	"sync"
	"testing"

	"github.com/touwaeriol/agent-teams/server/internal/credvault"
	"github.com/touwaeriol/agent-teams/server/internal/store"
)

func newSSHKeyMaterial(t *testing.T) (credvault.Credential, credvault.SSHKeyMeta) {
	t.Helper()
	gen, _, err := credvault.GenerateSSHKey("")
	if err != nil {
		t.Fatal(err)
	}
	c, meta, err := credvault.NormalizeSSHKey(gen.PrivateKey, "")
	if err != nil {
		t.Fatal(err)
	}
	return c, meta
}

// TestEnsureSSHKeyConcurrent (#163): concurrent calls with one key share one row; concurrent calls
// with different keys under one name each get a free name; inside a transaction a taken name does
// not break it.
func TestEnsureSSHKeyConcurrent(t *testing.T) {
	f := newSSHFixture(t)
	ctx := context.Background()
	const n = 6
	run := func(keys []credvault.Credential, metas []credvault.SSHKeyMeta) []store.SSHKey {
		t.Helper()
		out := make([]store.SSHKey, n)
		errs := make([]error, n)
		var wg sync.WaitGroup
		for i := range n {
			wg.Go(func() {
				out[i], errs[i] = f.s.EnsureSSHKey(ctx, f.vault, f.user, "web-key", keys[i], metas[i], false)
			})
		}
		wg.Wait()
		for i, err := range errs {
			if err != nil {
				t.Fatalf("ensure %d: %v", i, err)
			}
		}
		return out
	}

	c, meta := newSSHKeyMaterial(t)
	same := run(slices.Repeat([]credvault.Credential{c}, n), slices.Repeat([]credvault.SSHKeyMeta{meta}, n))
	for _, k := range same {
		if k.ID != same[0].ID || k.Name != "web-key" {
			t.Fatalf("same key: %+v vs %+v", k, same[0])
		}
	}

	keys, metas := make([]credvault.Credential, n), make([]credvault.SSHKeyMeta, n)
	for i := range n {
		keys[i], metas[i] = newSSHKeyMaterial(t)
	}
	names := map[string]bool{}
	for _, k := range run(keys, metas) {
		names[k.Name] = true
	}
	if len(names) != n || names["web-key"] {
		t.Fatalf("different keys got names %v", names)
	}

	other, otherMeta := newSSHKeyMaterial(t)
	var got store.SSHKey
	if err := f.s.Tx(ctx, func(tx *store.Store) error {
		var err error
		got, err = tx.EnsureSSHKey(ctx, f.vault, f.user, "web-key", other, otherMeta, false)
		if err != nil {
			return err
		}
		_, err = tx.SSHKeys(ctx, f.user) // the transaction is still usable
		return err
	}); err != nil || got.Name != "web-key-"+strconv.Itoa(n+2) {
		t.Fatalf("in tx: %+v %v", got, err)
	}
	all, err := f.s.SSHKeys(ctx, f.user)
	if err != nil || len(all) != n+2 {
		t.Fatalf("keys %d %v", len(all), err)
	}
}
