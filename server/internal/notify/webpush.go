package notify

import (
	"bytes"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/ecdh"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/hkdf"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"encoding/asn1"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/big"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/touwaeriol/agent-teams/server/internal/credvault"
)

// Web Push (RFC 8030) with VAPID (RFC 8292) and aes128gcm payload encryption (RFC 8291).

// VAPIDKey is the at_settings key of the console's VAPID key pair.
const VAPIDKey = "push_vapid"

// vapidSetting is the stored VAPID key: the public half in clear (base64url, uncompressed point),
// the private half (PKCS#8) sealed with credvault.SettingAAD(VAPIDKey).
type vapidSetting struct {
	PublicKey string           `json:"public_key"`
	Sealed    credvault.Sealed `json:"sealed"`
	CreatedAt time.Time        `json:"created_at"`
}

// vapidKey is the opened key pair, kept once loaded.
type vapidKey struct {
	mu   sync.Mutex
	priv *ecdsa.PrivateKey
	pub  string
}

var b64 = base64.RawURLEncoding

func trimPad(s string) string { return strings.TrimRight(s, "=") }

// VAPIDPublicKey is the key browsers subscribe with (applicationServerKey); "" without a master key.
func (e *Engine) VAPIDPublicKey(ctx context.Context) string {
	_, pub, err := e.vapid(ctx)
	if err != nil {
		if e.vault.Ready() {
			e.log.WarnContext(ctx, "vapid key", "err", err)
		}
		return ""
	}
	return pub
}

// vapid returns the VAPID key pair, generating and storing it the first time (replicas racing on
// the first use all end up with the row inserted first, as credvault.EnsureKey).
func (e *Engine) vapid(ctx context.Context) (*ecdsa.PrivateKey, string, error) {
	e.vapidKey.mu.Lock()
	defer e.vapidKey.mu.Unlock()
	if e.vapidKey.priv != nil {
		return e.vapidKey.priv, e.vapidKey.pub, nil
	}
	if !e.vault.Ready() {
		return nil, "", credvault.ErrNoKey
	}
	var s vapidSetting
	found, err := e.st.Setting(ctx, VAPIDKey, &s)
	if err != nil {
		return nil, "", err
	}
	if !found {
		fresh, err := newVAPID(e.vault)
		if err != nil {
			return nil, "", err
		}
		if _, err := e.st.InsertSettingIfAbsent(ctx, VAPIDKey, fresh); err != nil {
			return nil, "", err
		}
		if _, err := e.st.Setting(ctx, VAPIDKey, &s); err != nil {
			return nil, "", err
		}
	}
	der, err := e.vault.Open(credvault.SettingAAD(VAPIDKey), s.Sealed)
	if err != nil {
		return nil, "", fmt.Errorf("%s: %w", VAPIDKey, err)
	}
	defer clear(der)
	priv, err := parseP256(der)
	if err != nil {
		return nil, "", fmt.Errorf("%s: %w", VAPIDKey, err)
	}
	e.vapidKey.priv, e.vapidKey.pub = priv, s.PublicKey
	return priv, s.PublicKey, nil
}

func newVAPID(v *credvault.Vault) (vapidSetting, error) {
	priv, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return vapidSetting{}, err
	}
	der, err := x509.MarshalPKCS8PrivateKey(priv)
	if err != nil {
		return vapidSetting{}, err
	}
	defer clear(der)
	sealed, err := v.Seal(credvault.SettingAAD(VAPIDKey), der)
	if err != nil {
		return vapidSetting{}, err
	}
	pub, err := publicBytes(priv)
	if err != nil {
		return vapidSetting{}, err
	}
	return vapidSetting{PublicKey: b64.EncodeToString(pub), Sealed: sealed, CreatedAt: time.Now().UTC()}, nil
}

// parseP256 reads a PKCS#8 ECDSA P-256 private key (VAPID, APNs .p8).
func parseP256(der []byte) (*ecdsa.PrivateKey, error) {
	key, err := x509.ParsePKCS8PrivateKey(der)
	if err != nil {
		return nil, err
	}
	priv, ok := key.(*ecdsa.PrivateKey)
	if !ok || priv.Curve != elliptic.P256() {
		return nil, errors.New("not an ECDSA P-256 key")
	}
	return priv, nil
}

// publicBytes is the uncompressed public point of priv.
func publicBytes(priv *ecdsa.PrivateKey) ([]byte, error) {
	k, err := priv.PublicKey.ECDH()
	if err != nil {
		return nil, err
	}
	return k.Bytes(), nil
}

// signJWT returns an ES256 JWT of claims with extra header fields.
func signJWT(priv *ecdsa.PrivateKey, header, claims map[string]any) (string, error) {
	header["alg"] = "ES256"
	h, _ := json.Marshal(header)
	c, _ := json.Marshal(claims)
	input := b64.EncodeToString(h) + "." + b64.EncodeToString(c)
	sum := sha256.Sum256([]byte(input))
	der, err := ecdsa.SignASN1(rand.Reader, priv, sum[:])
	if err != nil {
		return "", err
	}
	var sig struct{ R, S *big.Int }
	if _, err := asn1.Unmarshal(der, &sig); err != nil {
		return "", err
	}
	raw := make([]byte, 64)
	sig.R.FillBytes(raw[:32])
	sig.S.FillBytes(raw[32:])
	return input + "." + b64.EncodeToString(raw), nil
}

// recordSize is the aes128gcm record size the console writes (one record per push).
const recordSize = 4096

// encrypt seals plaintext for a subscription (RFC 8291 §3.4 with RFC 8188 aes128gcm, one record).
func encrypt(plaintext []byte, sub WebPushSubscription) ([]byte, error) {
	uaPub, err := b64.DecodeString(trimPad(sub.P256dh))
	if err != nil {
		return nil, err
	}
	authSecret, err := b64.DecodeString(trimPad(sub.Auth))
	if err != nil {
		return nil, err
	}
	ua, err := ecdh.P256().NewPublicKey(uaPub)
	if err != nil {
		return nil, err
	}
	as, err := ecdh.P256().GenerateKey(rand.Reader)
	if err != nil {
		return nil, err
	}
	secret, err := as.ECDH(ua)
	if err != nil {
		return nil, err
	}
	asPub := as.PublicKey().Bytes()
	salt := make([]byte, 16)
	if _, err := io.ReadFull(rand.Reader, salt); err != nil {
		return nil, err
	}
	cek, nonce, err := contentKeys(secret, authSecret, uaPub, asPub, salt)
	if err != nil {
		return nil, err
	}
	block, err := aes.NewCipher(cek)
	if err != nil {
		return nil, err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	header := make([]byte, 0, 86)
	header = append(header, salt...)
	header = binary.BigEndian.AppendUint32(header, recordSize)
	header = append(header, byte(len(asPub)))
	header = append(header, asPub...)
	record := append(append([]byte{}, plaintext...), 0x02) // last record delimiter, no padding
	return gcm.Seal(header, nonce, record, nil), nil
}

// contentKeys derives the content-encryption key and nonce (RFC 8291 §3.3–3.4, RFC 8188 §2.2).
func contentKeys(ecdhSecret, authSecret, uaPub, asPub, salt []byte) (cek, nonce []byte, err error) {
	info := "WebPush: info\x00" + string(uaPub) + string(asPub)
	ikm, err := hkdf.Key(sha256.New, ecdhSecret, authSecret, info, 32)
	if err != nil {
		return nil, nil, err
	}
	if cek, err = hkdf.Key(sha256.New, ikm, salt, "Content-Encoding: aes128gcm\x00", 16); err != nil {
		return nil, nil, err
	}
	nonce, err = hkdf.Key(sha256.New, ikm, salt, "Content-Encoding: nonce\x00", 12)
	return cek, nonce, err
}

// webPayload is what the service worker receives: the notification, or only the withdrawal.
func webPayload(action string, n Notification) []byte {
	var v any = n
	if action == OpDismiss {
		v = map[string]any{"op": OpDismiss, "tag": n.Tag, "unread_total": n.UnreadTotal}
	}
	b, _ := json.Marshal(v)
	return b
}

// sendWebPush pushes to a browser subscription.
func (e *Engine) sendWebPush(ctx context.Context, d device, action string, n Notification) outcome {
	sub := d.addr.WebPush
	if sub == nil {
		return outcome{Err: errors.New("device has no subscription")}
	}
	priv, pub, err := e.vapid(ctx)
	if err != nil {
		return outcome{Err: err}
	}
	body, err := encrypt(webPayload(action, n), *sub)
	if err != nil {
		return outcome{Err: err}
	}
	u, err := url.Parse(sub.Endpoint)
	if err != nil {
		return outcome{Err: err}
	}
	jwt, err := signJWT(priv, map[string]any{"typ": "JWT"}, map[string]any{"aud": u.Scheme + "://" + u.Host,
		"exp": e.Now().Add(12 * time.Hour).Unix(), "sub": e.Subject})
	if err != nil {
		return outcome{Err: err}
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, sub.Endpoint, bytes.NewReader(body))
	if err != nil {
		return outcome{Err: err}
	}
	topic := sha256.Sum256([]byte(n.Tag))
	urgency := map[bool]string{true: "high", false: "normal"}[action != OpDismiss]
	for k, v := range map[string]string{"Authorization": "vapid t=" + jwt + ", k=" + pub, "Content-Encoding": "aes128gcm",
		"Content-Type": "application/octet-stream", "TTL": "86400", "Urgency": urgency, "Topic": b64.EncodeToString(topic[:24])} {
		req.Header.Set(k, v)
	}
	return e.doPush(req, webPushGone)
}

// webPushGone tells an answer meaning the subscription no longer works: 404 / 410 (expired or
// unsubscribed), 401 / 403 (made for another VAPID key, so it never will).
func webPushGone(code int, _ string) bool {
	switch code {
	case http.StatusNotFound, http.StatusGone, http.StatusUnauthorized, http.StatusForbidden:
		return true
	}
	return false
}

// doPush sends req and classifies the answer: invalid(code, body) tells a token that is gone.
func (e *Engine) doPush(req *http.Request, invalid func(code int, body string) bool) outcome {
	resp, err := e.HTTP.Do(req)
	if err != nil {
		return outcome{Err: err, Retry: true}
	}
	defer resp.Body.Close()
	text, _ := io.ReadAll(io.LimitReader(resp.Body, 2048))
	out := outcome{Code: resp.StatusCode}
	if resp.StatusCode < 300 {
		return out
	}
	out.Body = string(text)
	out.Err = fmt.Errorf("push answered %d %s", resp.StatusCode, strings.TrimSpace(string(text)))
	out.Invalid = invalid(resp.StatusCode, string(text))
	out.Retry = resp.StatusCode == http.StatusTooManyRequests || resp.StatusCode >= 500
	return out
}
