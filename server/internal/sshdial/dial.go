package sshdial

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"strconv"
	"strings"
	"time"

	"golang.org/x/crypto/ssh"

	"github.com/touwaeriol/agent-teams/server/internal/credvault"
)

var (
	// ErrHostKeyMismatch: the target showed a host key other than the pinned one. No credential
	// was sent.
	ErrHostKeyMismatch = errors.New("host key mismatch")
	// ErrAuth: the target refused the credential.
	ErrAuth = errors.New("authentication failed")
	// ErrConnect: no TCP connection to any address.
	ErrConnect = errors.New("connect failed")
	// ErrTimeout: connecting or the SSH handshake took too long.
	ErrTimeout = errors.New("timeout")
	// ErrHandshake: the SSH handshake failed for another reason (not an SSH server, no common
	// algorithm…).
	ErrHandshake = errors.New("ssh handshake failed")
	// ErrHostKeyUnconfirmed: a jump server without a pinned host key is never used (only the target's
	// own first test connection may accept an unknown key).
	ErrHostKeyUnconfirmed = errors.New("host key not confirmed")
	// ErrForwardRefused: the jump server logged in but does not let this login open connections.
	ErrForwardRefused = errors.New("forwarding refused")
)

// JumpError is a failure on the jump server's side of a dial (Target.Via): the target was not reached
// and no credential of it was sent. It does not unwrap, so a check for the target's own errors
// (errors.Is(err, ErrAuth)) never matches the jump server's.
type JumpError struct {
	Name string   // the jump server
	Err  error    // what went wrong there: the errors above, or why it could not be used at all
	Seen *HostKey // the host key it showed, if it got that far
}

func (e *JumpError) Error() string { return "jump server " + e.Name + ": " + e.Err.Error() }

// Target is a server to log in to.
type Target struct {
	Name     string // shown when it is the jump server that failed
	Host     string
	Port     int
	Username string
	AuthKind string // credvault.AuthPassword | credvault.AuthPrivateKey
	Cred     credvault.Credential
	// HostKey is the pinned host key (authorized_keys line); "" accepts whatever the target shows
	// (the first test connection, which then pins it).
	HostKey string
	// Via is the jump server: logged in to first (its host key must be pinned), then asked to connect to
	// Host:Port itself, which this side neither resolves nor checks against the address policy (the
	// address is the jump server's to reach). nil dials directly. One hop: Via.Via must be nil.
	Via *Target
}

// HostKey describes a host key a target showed.
type HostKey struct {
	Line        string // authorized_keys line (type + base64)
	Type        string
	Fingerprint string // SHA256:…
}

func describe(k ssh.PublicKey) HostKey {
	return HostKey{Line: strings.TrimSpace(string(ssh.MarshalAuthorizedKey(k))), Type: k.Type(), Fingerprint: ssh.FingerprintSHA256(k)}
}

// Result is what a dial learned, also on failure: Seen is set once the target showed its host key.
type Result struct {
	Client *ssh.Client // nil on failure; the caller closes it
	Seen   *HostKey
	Addr   netip.AddrPort // the address dialled (not set through a jump server)
}

// HostKeyAlgorithms are the algorithms that make a target present a key of the pinned type.
func HostKeyAlgorithms(pinned ssh.PublicKey) []string {
	switch pinned.Type() {
	case ssh.KeyAlgoRSA:
		return []string{ssh.KeyAlgoRSASHA512, ssh.KeyAlgoRSASHA256, ssh.KeyAlgoRSA}
	default:
		return []string{pinned.Type()}
	}
}

// ParseHostKey parses a pinned host key line.
func ParseHostKey(line string) (ssh.PublicKey, error) {
	k, _, _, _, err := ssh.ParseAuthorizedKey([]byte(line))
	return k, err
}

// AuthMethods are the login methods for a credential: a private key, or a password offered both as
// "password" and as a keyboard-interactive answer to one hidden prompt (§5.5; real 2FA is not
// supported).
func AuthMethods(kind string, c credvault.Credential) ([]ssh.AuthMethod, error) {
	switch kind {
	case credvault.AuthPrivateKey:
		signer, err := c.Signer()
		if err != nil {
			return nil, err
		}
		return []ssh.AuthMethod{ssh.PublicKeys(signer)}, nil
	case credvault.AuthPassword:
		pw := c.Password
		return []ssh.AuthMethod{
			ssh.Password(pw),
			ssh.KeyboardInteractive(func(_, _ string, questions []string, echos []bool) ([]string, error) {
				if len(questions) == 0 {
					return nil, nil
				}
				if len(questions) != 1 || echos[0] {
					return nil, errors.New("unsupported keyboard-interactive prompt")
				}
				return []string{pw}, nil
			}),
		}, nil
	}
	return nil, fmt.Errorf("%w：未知认证方式 %q", credvault.ErrInvalidCredential, kind)
}

// Dial connects to the target (Policy.connect: directly, or through its jump server), verifies the host
// key against the pin (before any credential is sent) and logs in. timeout bounds the whole dial and
// handshake, the jump server's included. Closing the client closes the jump server's connection too.
func (p Policy) Dial(ctx context.Context, t Target, timeout time.Duration) (Result, error) {
	var res Result
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	var pinned ssh.PublicKey
	var err error
	if t.HostKey != "" {
		if pinned, err = ParseHostKey(t.HostKey); err != nil {
			return res, fmt.Errorf("pinned host key: %w", err)
		}
	}
	auth, err := AuthMethods(t.AuthKind, t.Cred)
	if err != nil {
		return res, err
	}
	var conn net.Conn
	if t.Via != nil {
		conn, err = p.connectVia(ctx, t, timeout)
	} else {
		conn, res.Addr, err = p.connect(ctx, t)
	}
	if err != nil {
		return res, err
	}
	deadline, _ := ctx.Deadline()
	_ = conn.SetDeadline(deadline) // a forwarded connection has none: closing it below bounds it
	stop := context.AfterFunc(ctx, func() { _ = conn.Close() })
	defer stop()

	cfg := &ssh.ClientConfig{
		User: t.Username,
		Auth: auth,
		HostKeyCallback: func(_ string, _ net.Addr, key ssh.PublicKey) error {
			seen := describe(key)
			res.Seen = &seen
			if pinned != nil && !bytes.Equal(key.Marshal(), pinned.Marshal()) {
				return ErrHostKeyMismatch
			}
			return nil
		},
		Timeout: timeout,
	}
	if pinned != nil {
		cfg.HostKeyAlgorithms = HostKeyAlgorithms(pinned)
	}
	c, chans, reqs, err := ssh.NewClientConn(conn, net.JoinHostPort(t.Host, strconv.Itoa(t.Port)), cfg)
	if err != nil {
		_ = conn.Close()
		switch {
		case errors.Is(err, ErrHostKeyMismatch):
			return res, ErrHostKeyMismatch
		case strings.Contains(err.Error(), "unable to authenticate"):
			return res, fmt.Errorf("%w：%v", ErrAuth, err)
		case ctx.Err() != nil || isTimeout(err):
			return res, fmt.Errorf("%w：SSH 握手超时", ErrTimeout)
		}
		return res, fmt.Errorf("%w：%v", ErrHandshake, err)
	}
	_ = conn.SetDeadline(time.Time{})
	res.Client = ssh.NewClient(c, chans, reqs)
	return res, nil
}

// connect resolves and checks the target's address (Policy.Resolve) and connects to the resolved one.
func (p Policy) connect(ctx context.Context, t Target) (net.Conn, netip.AddrPort, error) {
	var addr netip.AddrPort
	addrs, err := p.Resolve(ctx, t.Host)
	if err != nil {
		return nil, addr, err
	}
	var d net.Dialer
	for _, a := range addrs {
		addr = netip.AddrPortFrom(a.Unmap(), uint16(t.Port))
		var conn net.Conn
		if conn, err = d.DialContext(ctx, "tcp", addr.String()); err == nil {
			return conn, addr, nil
		}
	}
	if ctx.Err() != nil {
		return nil, addr, fmt.Errorf("%w：连接 %s:%d 超时", ErrTimeout, t.Host, t.Port)
	}
	return nil, addr, fmt.Errorf("%w：%v", ErrConnect, err)
}

// connectVia logs in to the target's jump server and has it connect to the target. Everything that
// goes wrong before the jump server tried is a *JumpError.
func (p Policy) connectVia(ctx context.Context, t Target, timeout time.Duration) (net.Conn, error) {
	if !ValidHost(t.Host) {
		return nil, invalidHost(t.Host)
	}
	jump := *t.Via
	failed := func(err error, seen *HostKey) error { return &JumpError{Name: jump.Name, Err: err, Seen: seen} }
	if jump.Via != nil {
		return nil, failed(errors.New("only one jump server is supported"), nil)
	}
	if jump.HostKey == "" {
		return nil, failed(ErrHostKeyUnconfirmed, nil)
	}
	res, err := p.Dial(ctx, jump, timeout)
	if err != nil {
		return nil, failed(err, res.Seen)
	}
	conn, err := res.Client.DialContext(ctx, "tcp", net.JoinHostPort(t.Host, strconv.Itoa(t.Port)))
	if err == nil {
		return jumpedConn{conn, res.Client}, nil
	}
	_ = res.Client.Close()
	var refused *ssh.OpenChannelError
	switch {
	case errors.As(err, &refused) && refused.Reason == ssh.ConnectionFailed:
		return nil, fmt.Errorf("%w：%s", ErrConnect, refused.Message)
	case errors.As(err, &refused):
		return nil, failed(fmt.Errorf("%w：%s", ErrForwardRefused, refused.Message), res.Seen)
	case ctx.Err() != nil:
		return nil, fmt.Errorf("%w：经 %s 连接 %s:%d 超时", ErrTimeout, jump.Name, t.Host, t.Port)
	}
	return nil, failed(fmt.Errorf("%w：%v", ErrConnect, err), res.Seen)
}

// jumpedConn is a connection the jump server forwards; closing it logs out of the jump server, which
// also ends reads a silent jump server would leave hanging.
type jumpedConn struct {
	net.Conn
	jump *ssh.Client
}

func (c jumpedConn) Close() error { return c.jump.Close() }

func isTimeout(err error) bool {
	var ne net.Error
	return errors.As(err, &ne) && ne.Timeout()
}
