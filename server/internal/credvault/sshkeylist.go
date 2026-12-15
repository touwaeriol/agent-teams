package credvault

import (
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/rsa"
	"encoding/pem"
	"strings"

	"github.com/touwaeriol/agent-teams/server/internal/msg"
	"golang.org/x/crypto/ssh"
)

// SSHKeyMeta is what may be shown about a key of the SSH key list (at_ssh_keys).
type SSHKeyMeta struct {
	Kind        string // ed25519 | rsa | ecdsa
	Bits        int
	PublicKey   string // authorized_keys line
	Fingerprint string // SHA256:…
}

// MinRSABits is the smallest RSA key a user may add (the migration keeps older, shorter ones).
const MinRSABits = 2048

// OpenUserSSHKey is NormalizeSSHKey for a key a user gives (uploaded, or inline on a server):
// surrounding blank space dropped, line ends normalized, RSA under MinRSABits refused.
func OpenUserSSHKey(privateKey, passphrase string) (Credential, SSHKeyMeta, error) {
	privateKey = strings.TrimSpace(strings.ReplaceAll(privateKey, "\r\n", "\n")) + "\n"
	c, meta, err := NormalizeSSHKey(privateKey, passphrase)
	if err == nil && meta.Kind == "rsa" && meta.Bits < MinRSABits {
		return Credential{}, meta, msg.Wrap(ErrInvalidCredential, "RSA 密钥至少要 2048 位")
	}
	return c, meta, err
}

// NormalizeSSHKey opens a private key (with its passphrase when it has one) and returns it as
// OpenSSH PEM without a passphrase, ready to seal with SSHKeyAAD: the vault already protects it,
// so the passphrase is not kept. Key types other than Ed25519, RSA and ECDSA are refused.
func NormalizeSSHKey(privateKey, passphrase string) (Credential, SSHKeyMeta, error) {
	var (
		raw any
		err error
	)
	if passphrase != "" {
		raw, err = ssh.ParseRawPrivateKeyWithPassphrase([]byte(privateKey), []byte(passphrase))
	} else {
		raw, err = ssh.ParseRawPrivateKey([]byte(privateKey))
	}
	if err != nil {
		return Credential{}, SSHKeyMeta{}, keyParseErr(err)
	}
	meta := SSHKeyMeta{}
	switch k := raw.(type) {
	case ed25519.PrivateKey, *ed25519.PrivateKey:
		meta.Kind, meta.Bits = "ed25519", 256
	case *rsa.PrivateKey:
		meta.Kind, meta.Bits = "rsa", k.N.BitLen()
	case *ecdsa.PrivateKey:
		meta.Kind, meta.Bits = "ecdsa", k.Curve.Params().BitSize
	default:
		return Credential{}, SSHKeyMeta{}, msg.Wrap(ErrInvalidCredential, "不支持这种私钥（只支持 Ed25519、RSA 和 ECDSA）")
	}
	signer, err := ssh.NewSignerFromKey(raw)
	if err != nil {
		return Credential{}, SSHKeyMeta{}, keyParseErr(err)
	}
	block, err := ssh.MarshalPrivateKey(raw, "")
	if err != nil {
		return Credential{}, SSHKeyMeta{}, keyParseErr(err)
	}
	meta.PublicKey = strings.TrimSpace(string(ssh.MarshalAuthorizedKey(signer.PublicKey())))
	meta.Fingerprint = ssh.FingerprintSHA256(signer.PublicKey())
	return Credential{PrivateKey: string(pem.EncodeToMemory(block))}, meta, nil
}
