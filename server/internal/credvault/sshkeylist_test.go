package credvault

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/rsa"
	"encoding/pem"
	"errors"
	"strings"
	"testing"

	"golang.org/x/crypto/ssh"
)

func TestNormalizeSSHKey(t *testing.T) {
	withPass := testKey(t, "pp")
	if _, _, err := NormalizeSSHKey(withPass, ""); !errors.Is(err, ErrInvalidCredential) {
		t.Fatalf("missing passphrase: %v", err)
	}
	if _, _, err := NormalizeSSHKey(withPass, "wrong"); !errors.Is(err, ErrInvalidCredential) {
		t.Fatalf("wrong passphrase: %v", err)
	}
	c, meta, err := NormalizeSSHKey(withPass, "pp")
	if err != nil || meta.Kind != "ed25519" || meta.Bits != 256 || !strings.HasPrefix(meta.Fingerprint, "SHA256:") ||
		!strings.HasPrefix(meta.PublicKey, "ssh-ed25519 ") || c.Passphrase != "" {
		t.Fatalf("ed25519: %+v %v", meta, err)
	}
	// The stored form opens without a passphrase and is the same key.
	_, meta2, err := NormalizeSSHKey(c.PrivateKey, "")
	if err != nil || meta2.Fingerprint != meta.Fingerprint {
		t.Fatalf("re-open: %+v %v", meta2, err)
	}
	if _, err := c.Signer(); err != nil {
		t.Fatal(err)
	}

	rk, _ := rsa.GenerateKey(rand.Reader, 2048)
	block, _ := ssh.MarshalPrivateKey(rk, "")
	if _, meta, err := NormalizeSSHKey(string(pem.EncodeToMemory(block)), ""); err != nil || meta.Kind != "rsa" || meta.Bits != 2048 {
		t.Fatalf("rsa: %+v %v", meta, err)
	}
	ek, _ := ecdsa.GenerateKey(elliptic.P384(), rand.Reader)
	block, _ = ssh.MarshalPrivateKey(ek, "")
	if _, meta, err := NormalizeSSHKey(string(pem.EncodeToMemory(block)), ""); err != nil || meta.Kind != "ecdsa" || meta.Bits != 384 {
		t.Fatalf("ecdsa: %+v %v", meta, err)
	}
}

func TestSSHKeyAAD(t *testing.T) {
	v := vault(t, "k")
	s, err := v.Seal(SSHKeyAAD("u1", "sk_1"), []byte("x"))
	if err != nil {
		t.Fatal(err)
	}
	for name, aad := range map[string][]byte{"other key": SSHKeyAAD("u1", "sk_2"), "other user": SSHKeyAAD("u2", "sk_1"),
		"server aad": ServerAAD("u1", "sk_1", AuthPrivateKey, "h", 22, "u")} {
		if _, err := v.Open(aad, s); !errors.Is(err, ErrOpen) {
			t.Fatalf("%s opened: %v", name, err)
		}
	}
}

func TestOpenUserSSHKey(t *testing.T) {
	// Blank space around the key and CRLF line ends (pasted from Windows) are accepted.
	pasted := "  \r\n" + strings.ReplaceAll(testKey(t, ""), "\n", "\r\n") + "\r\n\n"
	if _, meta, err := OpenUserSSHKey(pasted, ""); err != nil || meta.Kind != "ed25519" {
		t.Fatalf("pasted: %+v %v", meta, err)
	}
	short, err := rsa.GenerateKey(rand.Reader, 1024)
	if err != nil {
		t.Fatal(err)
	}
	block, _ := ssh.MarshalPrivateKey(short, "")
	key := string(pem.EncodeToMemory(block))
	if _, _, err := OpenUserSSHKey(key, ""); !errors.Is(err, ErrInvalidCredential) || !strings.Contains(err.Error(), "2048") {
		t.Fatalf("rsa 1024: %v", err)
	}
	// The migration still opens it (NormalizeSSHKey has no minimum).
	if _, meta, err := NormalizeSSHKey(key, ""); err != nil || meta.Bits != 1024 {
		t.Fatalf("normalize rsa 1024: %+v %v", meta, err)
	}
}
