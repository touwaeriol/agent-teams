package notify

import (
	"bytes"
	"crypto/aes"
	"crypto/cipher"
	"crypto/ecdh"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"encoding/binary"
	"encoding/json"
	"math/big"
	"strings"
	"testing"
	"time"
)

// TestContentKeysRFC8291 derives the key and nonce of RFC 8291 Appendix A from its keys and salt.
func TestContentKeysRFC8291(t *testing.T) {
	dec := func(s string) []byte {
		b, err := b64.DecodeString(s)
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
	asPriv, err := ecdh.P256().NewPrivateKey(dec("yfWPiYE-n46HLnH0KqZOF1fJJU3MYrct3AELtAQ-oRw"))
	if err != nil {
		t.Fatal(err)
	}
	uaPub := dec("BCVxsr7N_eNgVRqvHtD0zTZsEc6-VV-JvLexhqUzORcxaOzi6-AYWXvTBHm4bjyPjs7Vd8pZGH6SRpkNtoIAiw4")
	ua, err := ecdh.P256().NewPublicKey(uaPub)
	if err != nil {
		t.Fatal(err)
	}
	secret, err := asPriv.ECDH(ua)
	if err != nil {
		t.Fatal(err)
	}
	cek, nonce, err := contentKeys(secret, dec("BTBZMqHH6r4Tts7J_aSIgg"), uaPub, asPriv.PublicKey().Bytes(), dec("DGv6ra1nlYgDCS1FRnbzlw"))
	if err != nil {
		t.Fatal(err)
	}
	if got := b64.EncodeToString(cek); got != "oIhVW04MRdy2XN9CiKLxTg" {
		t.Fatalf("cek %s", got)
	}
	if got := b64.EncodeToString(nonce); got != "4h_95klXJ5E_qnoN" {
		t.Fatalf("nonce %s", got)
	}
}

// TestEncryptDecrypts: what encrypt writes, the subscriber opens (RFC 8291 §3.4 / RFC 8188).
func TestEncryptDecrypts(t *testing.T) {
	ua, err := ecdh.P256().GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	auth := make([]byte, 16)
	_, _ = rand.Read(auth)
	sub := WebPushSubscription{Endpoint: "https://push.example/x", P256dh: b64.EncodeToString(ua.PublicKey().Bytes()), Auth: b64.EncodeToString(auth) + "=="}
	body, err := encrypt([]byte(`{"op":"send"}`), sub)
	if err != nil {
		t.Fatal(err)
	}
	if got := decryptWebPush(t, body, ua, auth); got != `{"op":"send"}` {
		t.Fatalf("plaintext %q", got)
	}
}

// decryptWebPush opens an aes128gcm body as the subscriber does.
func decryptWebPush(t *testing.T, body []byte, ua *ecdh.PrivateKey, auth []byte) string {
	t.Helper()
	if len(body) < 86 || binary.BigEndian.Uint32(body[16:20]) != recordSize || body[20] != 65 {
		t.Fatalf("header %x", body[:min(len(body), 86)])
	}
	salt, asPub := body[:16], body[21:86]
	as, err := ecdh.P256().NewPublicKey(asPub)
	if err != nil {
		t.Fatal(err)
	}
	secret, err := ua.ECDH(as)
	if err != nil {
		t.Fatal(err)
	}
	cek, nonce, err := contentKeys(secret, auth, ua.PublicKey().Bytes(), asPub, salt)
	if err != nil {
		t.Fatal(err)
	}
	block, _ := aes.NewCipher(cek)
	gcm, _ := cipher.NewGCM(block)
	plain, err := gcm.Open(nil, nonce, body[86:], nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(plain) == 0 || plain[len(plain)-1] != 0x02 {
		t.Fatalf("record delimiter %x", plain)
	}
	return string(plain[:len(plain)-1])
}

// verifyJWT checks an ES256 JWT against pub and returns its header and claims.
func verifyJWT(t *testing.T, token string, pub *ecdsa.PublicKey) (header, claims map[string]any) {
	t.Helper()
	parts := strings.Split(token, ".")
	if len(parts) != 3 {
		t.Fatalf("jwt %q", token)
	}
	sig, _ := b64.DecodeString(parts[2])
	sum := sha256.Sum256([]byte(parts[0] + "." + parts[1]))
	if len(sig) != 64 || !ecdsa.Verify(pub, sum[:], new(big.Int).SetBytes(sig[:32]), new(big.Int).SetBytes(sig[32:])) {
		t.Fatal("jwt signature does not verify")
	}
	h, _ := b64.DecodeString(parts[0])
	c, _ := b64.DecodeString(parts[1])
	_ = json.Unmarshal(h, &header)
	_ = json.Unmarshal(c, &claims)
	return header, claims
}

func TestSignJWT(t *testing.T) {
	priv, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	token, err := signJWT(priv, map[string]any{"kid": "ABC"}, map[string]any{"iss": "T"})
	if err != nil {
		t.Fatal(err)
	}
	h, c := verifyJWT(t, token, &priv.PublicKey)
	if h["alg"] != "ES256" || h["kid"] != "ABC" || c["iss"] != "T" {
		t.Fatalf("header %v claims %v", h, c)
	}
}

func TestQuietHours(t *testing.T) {
	sh, _ := time.LoadLocation("Asia/Shanghai")
	at := func(h, m int) time.Time { return time.Date(2026, 12, 6, h, m, 0, 0, sh).UTC() }
	night := DND{Enabled: true, Start: "23:00", End: "08:00", Timezone: "Asia/Shanghai"}
	day := DND{Enabled: true, Start: "12:00", End: "13:30", Timezone: "Asia/Shanghai"}
	for _, c := range []struct {
		d    DND
		t    time.Time
		want bool
	}{
		{night, at(23, 30), true}, {night, at(7, 59), true}, {night, at(8, 0), false}, {night, at(22, 59), false},
		{day, at(12, 0), true}, {day, at(13, 29), true}, {day, at(13, 30), false},
		{DND{Start: "23:00", End: "08:00", Timezone: "Asia/Shanghai"}, at(23, 30), false},
	} {
		if got := c.d.quiet(c.t); got != c.want {
			t.Errorf("%+v at %v: %v", c.d, c.t, got)
		}
	}
	p := DefaultPrefs()
	p.MutedProjects = []string{"p2"}
	p.Types.Acceptance = false
	if !p.Allows(KindQuestion, "p1", at(12, 0)) || p.Allows(KindQuestion, "p2", at(12, 0)) || p.Allows(KindAcceptance, "p1", at(12, 0)) {
		t.Fatal("types or muted projects not applied")
	}
	for _, bad := range []DND{{Start: "24:00", End: "08:00", Timezone: "UTC"}, {Start: "23:00", End: "8:00", Timezone: "UTC"},
		{Start: "23:00", End: "08:00", Timezone: "Mars/Base"}} {
		p.DND = bad
		if p.Check() == nil {
			t.Errorf("%+v accepted", bad)
		}
	}
}

func TestTexts(t *testing.T) {
	if got := clip("  a\n\tb   c ", 140); got != "a b c" {
		t.Fatalf("clip %q", got)
	}
	if got := clip(strings.Repeat("长", 200), 140); len([]rune(got)) != 140 || !strings.HasSuffix(got, "…") {
		t.Fatalf("clip long %q", got)
	}
	if got := cardSummary(KindQuestion, "lead-1", "", []byte(`{"questions":[{"question":"A 还是 B？"}]}`)); got != "lead-1 提问：A 还是 B？" {
		t.Fatalf("question %q", got)
	}
	if got := cardSummary(KindApproval, "a1", "run rm", nil); got != "a1 请求确认：run rm" {
		t.Fatalf("approval %q", got)
	}
	merr := "conflict"
	if acceptanceSummary(nil) != "PR 已就绪，等你验收合并" || acceptanceSummary(&merr) != "合并未完成，等你处理：conflict" {
		t.Fatal("acceptance summary")
	}
	no := 3
	for _, c := range []struct {
		p    place
		want string
	}{
		{place{ProjectID: "p"}, "/projects/p"}, {place{ProjectID: "p", ThreadNo: &no}, "/projects/p/threads/3"},
		{place{ProjectID: "p", Session: true, ThreadNo: &no}, "/sessions/p"},
	} {
		if got := c.p.path(); got != c.want {
			t.Errorf("path %q, want %q", got, c.want)
		}
	}
	if !bytes.Contains(apnsPayload(OpDismiss, Notification{Tag: "conv:c", UnreadTotal: 2}), []byte(`"content-available":1`)) {
		t.Fatal("dismiss payload")
	}
}
