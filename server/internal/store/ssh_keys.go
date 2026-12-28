package store

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"github.com/touwaeriol/agent-teams/server/internal/credvault"
	"github.com/touwaeriol/agent-teams/server/internal/msg"
)

// The SSH key list (#163, remote-servers.md §11.1, data-model.md §2.14): the user's private keys
// (at_ssh_keys), sealed with credvault.SSHKeyAAD and picked by private_key servers (ssh_key_id).
// Nothing here returns a private key except SealedSSHKeys, and only sealed.

var (
	// ErrSSHKeyMissing: a private_key server whose key was deleted.
	ErrSSHKeyMissing = msg.Err("这台服务器用的 SSH 密钥已删除，请给它选另一把密钥")
	// ErrSSHKeyExists: the user already has a key with that fingerprint.
	ErrSSHKeyExists = errors.New("ssh key already in the list")
)

// sshKeyNameMax is the longest key name (at_ssh_keys.name).
const sshKeyNameMax = 80

// SSHKey is a row of at_ssh_keys without its sealed private key.
type SSHKey struct {
	ID            string    `json:"id"`
	UserID        string    `json:"-"`
	Name          string    `json:"name"`
	Kind          string    `json:"kind"`
	Bits          int       `json:"bits"`
	Fingerprint   string    `json:"fingerprint"`
	PublicKey     string    `json:"public_key"`
	HasPassphrase bool      `json:"has_passphrase"`
	Generated     bool      `json:"generated"`
	CreatedAt     time.Time `json:"created_at"`
	UpdatedAt     time.Time `json:"updated_at"`
}

// TableName maps SSHKey to at_ssh_keys.
func (SSHKey) TableName() string { return "at_ssh_keys" }

const sshKeyCols = `id, user_id, name, kind, bits, fingerprint, public_key, has_passphrase, generated, created_at, updated_at`

// ServerRef names a server (the servers using a key).
type ServerRef struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

func (s *Store) sshKeys(ctx context.Context) *gorm.DB {
	return s.g(ctx).Model(&SSHKey{}).Select(sshKeyCols)
}

func sshKeyErr(err error) error {
	err = mapErr(err)
	if errors.Is(err, ErrConflict) && strings.Contains(err.Error(), "at_ssh_keys_fingerprint") {
		return ErrSSHKeyExists
	}
	return err
}

// AddSSHKey seals c (a private key without passphrase, credvault.NormalizeSSHKey) and stores it as
// k (ID set here when empty). A taken name is ErrConflict; a key the user already has ErrSSHKeyExists.
func (s *Store) AddSSHKey(ctx context.Context, v *credvault.Vault, k SSHKey, c credvault.Credential) (SSHKey, error) {
	if _, err := s.insertSSHKey(ctx, v, &k, c, false); err != nil {
		return SSHKey{}, sshKeyErr(err)
	}
	return s.SSHKey(ctx, k.UserID, k.ID)
}

// insertSSHKey stores k sealed. With orSkip a unique conflict (name or fingerprint) inserts
// nothing (inserted false) instead of failing, which leaves an enclosing transaction usable.
func (s *Store) insertSSHKey(ctx context.Context, v *credvault.Vault, k *SSHKey, c credvault.Credential, orSkip bool) (bool, error) {
	if k.UserID == "" {
		return false, errors.New("ssh key: user_id is required")
	}
	if k.ID == "" {
		k.ID = NewID("sk")
	}
	sealed, _, err := v.SealCredential(credvault.SSHKeyAAD(k.UserID, k.ID), credvault.AuthPrivateKey, c)
	if err != nil {
		return false, err
	}
	row := map[string]any{"id": k.ID, "user_id": k.UserID, "name": k.Name, "kind": k.Kind, "bits": k.Bits,
		"fingerprint": k.Fingerprint, "public_key": k.PublicKey, "has_passphrase": k.HasPassphrase, "generated": k.Generated,
		"cred_ciphertext": sealed.Ciphertext, "cred_nonce": sealed.Nonce, "wrapped_dek": sealed.WrappedDEK,
		"dek_nonce": sealed.DEKNonce, "kek_id": sealed.KEKID}
	q := s.g(ctx).Table("at_ssh_keys")
	if orSkip {
		q = q.Clauses(clause.OnConflict{DoNothing: true})
	}
	res := q.Create(row)
	return res.RowsAffected == 1, res.Error
}

// ensureSSHKeyTries bounds EnsureSSHKey's retries when its free name is taken concurrently.
const ensureSSHKeyTries = 10

// EnsureSSHKey returns the user's key with c's fingerprint, or adds c under a free variant of name
// (name, name-2, …): servers given a private key inline (older clients, the migration) share one
// row. Safe under concurrency: an insert that loses to the same key reuses it, one that loses its
// name to another key takes the next free name.
func (s *Store) EnsureSSHKey(ctx context.Context, v *credvault.Vault, userID, name string, c credvault.Credential,
	meta credvault.SSHKeyMeta, hasPassphrase bool) (SSHKey, error) {
	for range ensureSSHKeyTries {
		k, err := s.SSHKeyByFingerprint(ctx, userID, meta.Fingerprint)
		if !errors.Is(err, ErrNotFound) {
			return k, err
		}
		free, err := s.freeSSHKeyName(ctx, userID, name)
		if err != nil {
			return SSHKey{}, err
		}
		k = SSHKey{UserID: userID, Name: free, Kind: meta.Kind, Bits: meta.Bits, Fingerprint: meta.Fingerprint,
			PublicKey: meta.PublicKey, HasPassphrase: hasPassphrase}
		inserted, err := s.insertSSHKey(ctx, v, &k, c, true)
		if err != nil {
			return SSHKey{}, err
		}
		if inserted {
			return s.SSHKey(ctx, userID, k.ID)
		}
	}
	return SSHKey{}, fmt.Errorf("ssh key: no free name for %q after %d tries", name, ensureSSHKeyTries)
}

func (s *Store) freeSSHKeyName(ctx context.Context, userID, base string) (string, error) {
	if len(base) > sshKeyNameMax-4 {
		base = base[:sshKeyNameMax-4]
	}
	for i := 1; ; i++ {
		name := base
		if i > 1 {
			name = fmt.Sprintf("%s-%d", base, i)
		}
		var n int64
		if err := s.g(ctx).Table("at_ssh_keys").Where("user_id = ? AND name = ?", userID, name).Count(&n).Error; err != nil || n == 0 {
			return name, err
		}
	}
}

// LockSSHKey loads one of the user's keys and holds it (FOR KEY SHARE) until the transaction ends,
// so a server pointed at it cannot lose it to a concurrent delete before the write.
func (s *Store) LockSSHKey(ctx context.Context, userID, id string) (SSHKey, error) {
	var out SSHKey
	err := s.sshKeys(ctx).Clauses(clause.Locking{Strength: "KEY SHARE"}).Where("id = ? AND user_id = ?", id, userID).Take(&out).Error
	return out, mapErr(err)
}

// SSHKeys lists the user's keys by name.
func (s *Store) SSHKeys(ctx context.Context, userID string) ([]SSHKey, error) {
	out := []SSHKey{}
	err := s.sshKeys(ctx).Where("user_id = ?", userID).Order("name").Find(&out).Error
	return out, err
}

// SSHKey loads one of the user's keys.
func (s *Store) SSHKey(ctx context.Context, userID, id string) (SSHKey, error) {
	var out SSHKey
	err := s.sshKeys(ctx).Where("id = ? AND user_id = ?", id, userID).Take(&out).Error
	return out, mapErr(err)
}

// SSHKeyByFingerprint loads the user's key with that fingerprint.
func (s *Store) SSHKeyByFingerprint(ctx context.Context, userID, fingerprint string) (SSHKey, error) {
	var out SSHKey
	err := s.sshKeys(ctx).Where("user_id = ? AND fingerprint = ?", userID, fingerprint).Take(&out).Error
	return out, mapErr(err)
}

// RenameSSHKey renames one of the user's keys (ErrConflict when the name is taken).
func (s *Store) RenameSSHKey(ctx context.Context, userID, id, name string) (SSHKey, error) {
	err := Changed(s.g(ctx).Table("at_ssh_keys").Where("id = ? AND user_id = ?", id, userID).
		Updates(map[string]any{"name": name, "updated_at": gorm.Expr("now()")}))
	if err != nil {
		return SSHKey{}, err
	}
	return s.SSHKey(ctx, userID, id)
}

// DeletedSSHKey is what deleting a key removed and cut: the servers that used it, the projects
// using those servers (or servers reached through them) and the certificates naming either that
// were revoked.
type DeletedSSHKey struct {
	Name, Fingerprint string
	Servers           []ServerRef
	Projects          []string
	Revoked           []int64
}

// DeleteSSHKey removes one of the user's keys. The servers that used it keep no key and cannot
// connect until another is picked (ON DELETE SET NULL); the live certificates naming them, or a server
// reached through them, are revoked so their open connections end now.
func (s *Store) DeleteSSHKey(ctx context.Context, userID, id string) (DeletedSSHKey, error) {
	var out DeletedSSHKey
	err := s.Tx(ctx, func(tx *Store) error {
		if err := tx.g(ctx).Table("at_remote_servers").Select("id, name").Where("ssh_key_id = ? AND user_id = ?", id, userID).
			Clauses(clause.Locking{Strength: "UPDATE"}).Order("name").Find(&out.Servers).Error; err != nil {
			return err
		}
		var gone struct{ Name, Fingerprint string }
		if err := Changed(tx.g(ctx).Raw(`DELETE FROM at_ssh_keys WHERE id = ? AND user_id = ? RETURNING name, fingerprint`,
			id, userID).Scan(&gone)); err != nil {
			return err
		}
		out.Name, out.Fingerprint = gone.Name, gone.Fingerprint
		if len(out.Servers) == 0 {
			return nil
		}
		ids := make([]string, len(out.Servers))
		for i, srv := range out.Servers {
			ids[i] = srv.ID
		}
		cut := slices.Clone(out.Servers)
		var reached []ServerRef
		if err := tx.g(ctx).Table("at_remote_servers").Select("id, name").Where("user_id = ? AND via_server_id IN ?", userID, ids).
			Order("name").Find(&reached).Error; err != nil {
			return err
		}
		for _, srv := range reached {
			cut, ids = append(cut, srv), append(ids, srv.ID)
		}
		if err := tx.g(ctx).Table("at_project_servers").Distinct("project_id").Where("user_id = ? AND server_id IN ?", userID, ids).
			Order("project_id").Pluck("project_id", &out.Projects).Error; err != nil {
			return err
		}
		for _, srv := range cut {
			revoked, err := tx.RevokeServerCerts(ctx, userID, "", srv.Name, "key_deleted")
			if err != nil {
				return err
			}
			out.Revoked = append(out.Revoked, revoked...)
		}
		return nil
	})
	return out, err
}

// SSHKeyUse maps each of the user's keys to the servers using it (by server name).
func (s *Store) SSHKeyUse(ctx context.Context, userID string) (map[string][]ServerRef, error) {
	var rows []struct{ SSHKeyID, ID, Name string }
	err := s.g(ctx).Table("at_remote_servers").Select("ssh_key_id, id, name").
		Where("user_id = ? AND ssh_key_id IS NOT NULL", userID).Order("name").Find(&rows).Error
	out := map[string][]ServerRef{}
	for _, r := range rows {
		out[r.SSHKeyID] = append(out[r.SSHKeyID], ServerRef{ID: r.ID, Name: r.Name})
	}
	return out, err
}

// SSHKeySecret is a key with its sealed private key (reseal). Never send it to a client.
type SSHKeySecret struct {
	SSHKey
	Sealed credvault.Sealed
}

// SealedSSHKeys lists every key of every user, sealed (atctl admin reseal).
func (s *Store) SealedSSHKeys(ctx context.Context) ([]SSHKeySecret, error) {
	var rows []struct {
		SSHKey
		SealedCols
	}
	if err := s.g(ctx).Table("at_ssh_keys").Select(sshKeyCols + `, cred_ciphertext, cred_nonce, wrapped_dek, dek_nonce, kek_id`).
		Order("id").Find(&rows).Error; err != nil {
		return nil, err
	}
	out := make([]SSHKeySecret, len(rows))
	for i, r := range rows {
		out[i] = SSHKeySecret{SSHKey: r.SSHKey, Sealed: r.sealed()}
	}
	return out, nil
}

// ResealSSHKey replaces a key's wrapped DEK (reseal; the ciphertext stays).
func (s *Store) ResealSSHKey(ctx context.Context, id string, sealed credvault.Sealed) error {
	return Changed(s.g(ctx).Table("at_ssh_keys").Where("id = ?", id).Updates(map[string]any{
		"wrapped_dek": sealed.WrappedDEK, "dek_nonce": sealed.DEKNonce, "kek_id": sealed.KEKID}))
}

// MigrateServerKeys moves the private keys older servers keep inline into the key list (the
// ssh-key-migration job): opened with ServerAAD, re-encoded without passphrase, shared by
// fingerprint, sealed with SSHKeyAAD; the server then points at the key and its inline credential
// is cleared, in one transaction per server, so it can always connect. A server whose credential
// does not open or parse is skipped (named in skipped) and keeps it. Running it again is a no-op.
func (s *Store) MigrateServerKeys(ctx context.Context, v *credvault.Vault) (moved int, skipped []string, err error) {
	if !v.Ready() {
		return 0, nil, nil
	}
	var ids []string
	if err := s.g(ctx).Table("at_remote_servers").Where("auth_kind = ? AND ssh_key_id IS NULL AND cred_ciphertext IS NOT NULL",
		credvault.AuthPrivateKey).Order("id").Pluck("id", &ids).Error; err != nil {
		return 0, nil, err
	}
	for _, id := range ids {
		skip, done, err := s.migrateServerKey(ctx, v, id)
		if err != nil {
			return moved, skipped, err
		}
		if skip != "" {
			skipped = append(skipped, skip)
		}
		if done {
			moved++
		}
	}
	return moved, skipped, nil
}

func (s *Store) migrateServerKey(ctx context.Context, v *credvault.Vault, id string) (skip string, done bool, err error) {
	err = s.Tx(ctx, func(tx *Store) error {
		var row secretRow
		err := tx.secrets(ctx).Clauses(clause.Locking{Strength: "UPDATE", Table: clause.Table{Name: "r"}}).
			Where("r.id = ? AND r.auth_kind = ? AND r.ssh_key_id IS NULL AND r.cred_ciphertext IS NOT NULL", id, credvault.AuthPrivateKey).
			Take(&row).Error
		if IsNoRows(err) {
			return nil // changed meanwhile
		}
		if err != nil {
			return err
		}
		sec := row.secret()
		c, err := sec.Credential(v)
		if err != nil {
			skip = sec.Name + "（凭证解不开）"
			return nil
		}
		key, meta, err := credvault.NormalizeSSHKey(c.PrivateKey, c.Passphrase)
		if err != nil {
			skip = sec.Name + "（" + msg.Of(err).String() + "）"
			return nil
		}
		k, err := tx.EnsureSSHKey(ctx, v, sec.UserID, sec.Name+"-key", key, meta, c.Passphrase != "")
		if err != nil {
			return err
		}
		cols := credColumns(ServerCredential{KeyID: &k.ID})
		delete(cols, "cred_updated_at") // the key itself did not change
		done = true
		return tx.g(ctx).Table("at_remote_servers").Where("id = ?", id).Updates(cols).Error
	})
	return skip, done, err
}
