package sshgw

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	osexec "os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"
	"golang.org/x/crypto/ssh/agent"

	"github.com/touwaeriol/agent-teams/server/internal/credvault"
	"github.com/touwaeriol/agent-teams/server/internal/sshdial"
	"github.com/touwaeriol/agent-teams/server/internal/sshdial/sshtest"
	"github.com/touwaeriol/agent-teams/server/internal/store"
)

// echoServer answers every byte and, once the client ends its side, says "bye" and closes.
func echoServer(t *testing.T) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go func() {
				defer c.Close()
				_, _ = io.Copy(c, c)
				_, _ = io.WriteString(c, "bye")
			}()
		}
	}()
	return ln.Addr().String()
}

// waitForward waits for a finished forward row to dest.
func (f *fixture) waitForward(dest string) store.SSHAudit {
	f.t.Helper()
	for range 250 {
		for _, a := range f.audit(store.SSHAuditForward) {
			if a.Command == dest && a.DurationMS != nil {
				return a
			}
		}
		time.Sleep(20 * time.Millisecond)
	}
	f.t.Fatalf("no finished forward to %s: %+v", dest, f.audit(store.SSHAuditForward))
	return store.SSHAudit{}
}

func (f *fixture) mustConnect(sid, server string) *ssh.Client {
	f.t.Helper()
	client, _, err := f.connect(sid, server, server, f.identity(sid))
	if err != nil {
		f.t.Fatal(err)
	}
	f.t.Cleanup(func() { _ = client.Close() })
	return client
}

// TestGatewayForward: direct-tcpip works by default, through the target and with half close; it is
// audited with destination, bytes and duration, also when the target refuses.
func TestGatewayForward(t *testing.T) {
	f := newFixture(t)
	f.tg.forwards.Store(true)
	client := f.mustConnect(f.session("dev-1", "member", "dev", `{}`), "prod")
	dest := echoServer(t)
	conn, err := client.Dial("tcp", dest)
	if err != nil {
		t.Fatal(err)
	}
	payload := strings.Repeat("0123456789abcdef", 1<<16) // 1 MB: more than a channel window at once
	go func() {
		_, _ = io.WriteString(conn, payload)
		_ = conn.(interface{ CloseWrite() error }).CloseWrite()
	}()
	got, err := io.ReadAll(conn)
	if err != nil || string(got) != payload+"bye" {
		t.Fatalf("read %d bytes, %v", len(got), err)
	}
	_ = conn.Close()
	a := f.waitForward(dest)
	if a.BytesIn != int64(len(payload)) || a.BytesOut != int64(len(payload)+3) || a.Reason != "" || a.Employee != "dev-1" ||
		a.ServerName != "prod" || a.ConnID == "" || a.Detail["state"] != nil {
		t.Fatalf("audit %+v", a)
	}

	// The target cannot connect: its answer reaches the client and the audit.
	_, err = client.Dial("tcp", "127.0.0.1:1")
	var refused *ssh.OpenChannelError
	if !errors.As(err, &refused) || refused.Reason != ssh.ConnectionFailed || !strings.Contains(refused.Message, "Connection refused") {
		t.Fatalf("closed port: %v", err)
	}
	if a := f.waitForward("127.0.0.1:1"); a.Reason != "Connection refused" {
		t.Fatalf("failed forward audit %+v", a)
	}
	// The target forbids forwarding: the gateway does not connect in its place.
	f.tg.forwards.Store(false)
	if _, err = client.Dial("tcp", dest); !errors.As(err, &refused) || refused.Reason != ssh.Prohibited {
		t.Fatalf("forbidden by the target: %v", err)
	}
	// Malformed requests are refused.
	for _, extra := range [][]byte{nil, []byte("junk"), ssh.Marshal(struct {
		Host string
		Port uint32
		From string
		FP   uint32
	}{"h", 70000, "", 0})} {
		if _, _, err := client.OpenChannel("direct-tcpip", extra); err == nil {
			t.Fatalf("malformed request %q accepted", extra)
		}
	}
	f.waitAudit(store.SSHAuditDenied, "bad_direct_tcpip")
	_ = client.Close()
	f.waitAudit(store.SSHAuditDisconnect, "closed")
}

// TestGatewayStillRefuses: remote forwarding, unix sockets, agent and X11 channels stay closed.
func TestGatewayStillRefuses(t *testing.T) {
	f := newFixture(t)
	f.tg.forwards.Store(true)
	client := f.mustConnect(f.session("dev-1", "member", "dev", `{}`), "prod")
	for _, typ := range []string{"tcpip-forward", "streamlocal-forward@openssh.com"} {
		if ok, _, err := client.SendRequest(typ, true, ssh.Marshal(struct {
			Addr string
			Port uint32
		}{"127.0.0.1", 0})); ok || err != nil {
			t.Fatalf("%s: %v %v", typ, ok, err)
		}
		f.waitAudit(store.SSHAuditDenied, "global_request:"+typ)
	}
	for _, typ := range []string{"direct-streamlocal@openssh.com", "forwarded-tcpip", "auth-agent@openssh.com", "x11", "tun@openssh.com"} {
		var refused *ssh.OpenChannelError
		if _, _, err := client.OpenChannel(typ, nil); !errors.As(err, &refused) || refused.Reason != ssh.Prohibited {
			t.Fatalf("%s: %v", typ, err)
		}
		f.waitAudit(store.SSHAuditDenied, "channel:"+typ)
	}
}

// TestGatewayForwardCutOnRevocation: withdrawing the grant ends an open forward at once.
func TestGatewayForwardCutOnRevocation(t *testing.T) {
	f := newFixture(t)
	f.tg.forwards.Store(true)
	client := f.mustConnect(f.session("dev-1", "member", "dev", `{}`), "prod")
	dest := echoServer(t)
	conn, err := client.Dial("tcp", dest)
	if err != nil {
		t.Fatal(err)
	}
	buf := make([]byte, 4)
	if _, err := io.WriteString(conn, "ping"); err != nil {
		t.Fatal(err)
	}
	if _, err := io.ReadFull(conn, buf); err != nil || string(buf) != "ping" {
		t.Fatalf("echo %q %v", buf, err)
	}
	if _, err := f.s.SetProjectServerGrants(f.ctx, f.user, f.project, f.server.ID, nil); err != nil {
		t.Fatal(err)
	}
	started := time.Now()
	f.g.RecheckAll(f.ctx)
	if _, err := io.ReadFull(conn, buf); err == nil {
		t.Fatal("forward still open")
	}
	waitClosed(t, client)
	if took := time.Since(started); took > noticeTimeout {
		t.Fatalf("cut after %s", took)
	}
	if a := f.waitForward(dest); a.BytesIn != 4 || a.BytesOut != 4 {
		t.Fatalf("audit %+v", a)
	}
}

// waitNoLive waits until the gateway holds no connection.
func (f *fixture) waitNoLive() {
	f.t.Helper()
	for i := 0; len(f.g.live()) != 0; i++ {
		if i == 250 {
			f.t.Fatalf("%d gateway connections left", len(f.g.live()))
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// TestGatewayRefusedForwardAudit: a forward refused before it reached the target still says where to.
func TestGatewayRefusedForwardAudit(t *testing.T) {
	f := newFixture(t)
	f.tg.forwards.Store(true)
	client := f.mustConnect(f.session("dev-1", "member", "dev", `{}`), "prod")
	dest := echoServer(t)
	for i := range f.g.cfg.PerConnChans {
		if _, err := client.Dial("tcp", dest); err != nil {
			t.Fatalf("forward %d: %v", i, err)
		}
	}
	var refused *ssh.OpenChannelError
	if _, err := client.Dial("tcp", targetPassword+".example:5432"); !errors.As(err, &refused) || refused.Reason != ssh.ResourceShortage {
		t.Fatalf("over the cap: %v", err)
	}
	if a := f.waitAudit(store.SSHAuditDenied, "too_many_channels"); a.Command != "***.example:5432" {
		t.Fatalf("cap audit %+v", a)
	}
	_ = client.Close()
	f.waitNoLive()

	client = f.mustConnect(f.session("dev-2", "member", "dev", `{}`), "prod")
	if _, err := f.s.SetProjectServerGrants(f.ctx, f.user, f.project, f.server.ID, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := client.Dial("tcp", "db.internal:5432"); err == nil {
		t.Fatal("forward after revocation")
	}
	if a := f.waitAudit(store.SSHAuditDenied, "吊销"); a.Command != "db.internal:5432" {
		t.Fatalf("revoked audit %+v", a)
	}
	waitClosed(t, client)
}

// TestGatewayForwardStuckPeer: a forward whose reader stopped (every window full, either way) is still
// cut at once by a revocation and leaves nothing behind.
func TestGatewayForwardStuckPeer(t *testing.T) {
	for name, clientSends := range map[string]bool{"client does not read": false, "destination does not read": true} {
		t.Run(name, func(t *testing.T) {
			f := newFixture(t)
			f.tg.forwards.Store(true)
			ln, err := net.Listen("tcp", "127.0.0.1:0")
			if err != nil {
				t.Fatal(err)
			}
			defer ln.Close()
			flood := func(w io.Writer) {
				chunk := make([]byte, 32<<10)
				for {
					if _, err := w.Write(chunk); err != nil {
						return
					}
				}
			}
			go func() {
				c, err := ln.Accept()
				if err != nil {
					return
				}
				t.Cleanup(func() { _ = c.Close() })
				if !clientSends {
					flood(c)
				}
			}()
			client := f.mustConnect(f.session("dev-1", "member", "dev", `{}`), "prod")
			conn, err := client.Dial("tcp", ln.Addr().String())
			if err != nil {
				t.Fatal(err)
			}
			if clientSends {
				go flood(conn)
			}
			moved := func() int64 {
				var n int64
				for _, c := range f.g.live() {
					n += c.in.Load() + c.out.Load()
				}
				return n
			}
			for last := int64(-1); ; { // until nothing moves any more: the windows are full
				time.Sleep(300 * time.Millisecond)
				n := moved()
				if n > 0 && n == last {
					break
				}
				last = n
			}
			if _, err := f.s.SetProjectServerGrants(f.ctx, f.user, f.project, f.server.ID, nil); err != nil {
				t.Fatal(err)
			}
			started := time.Now()
			f.g.RecheckAll(f.ctx)
			waitClosed(t, client)
			if took := time.Since(started); took > noticeTimeout+time.Second {
				t.Fatalf("cut after %s", took)
			}
			f.waitForward(ln.Addr().String())
			f.waitNoLive()
			waitNoConns(t, f.tg)
		})
	}
}

// TestGatewayForwardJumpLost: when the jump server goes away in the middle, the forward ends and
// neither half of the connection stays.
func TestGatewayForwardJumpLost(t *testing.T) {
	f, hop, inner, _ := viaFixture(t)
	inner.forwards.Store(true)
	client := f.mustConnect(f.session("dev-1", "member", "dev", `{}`), "inner")
	dest := echoServer(t)
	conn, err := client.Dial("tcp", dest)
	if err != nil {
		t.Fatal(err)
	}
	buf := make([]byte, 4)
	_, _ = io.WriteString(conn, "ping")
	if _, err := io.ReadFull(conn, buf); err != nil {
		t.Fatal(err)
	}
	ended := make(chan error, 1)
	go func() {
		_, err := io.ReadFull(conn, buf)
		ended <- err
	}()
	hop.drop()
	select {
	case err := <-ended:
		if err == nil {
			t.Fatal("data after the jump server went away")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("forward still open")
	}
	if a := f.waitForward(dest); a.BytesIn != 4 || a.BytesOut != 4 {
		t.Fatalf("audit %+v", a)
	}
	waitClosed(t, client) // the next keepalive finds the target gone
	f.waitNoLive()
	waitNoConns(t, hop, inner)
}

// viaFixture: "inner" is granted to dev and reached through "hop", which is not.
func viaFixture(t *testing.T) (f *fixture, hop, inner *target, innerSrv store.RemoteServer) {
	f = newFixture(t)
	hop, inner = newTarget(t, "hop-password-1"), newTarget(t, "inner-password-2")
	hop.forwards.Store(true)
	hopSrv := f.addServer("hop", hop)
	innerSrv = f.addServer("inner", inner)
	f.exec(`UPDATE at_remote_servers SET via_server_id = $1 WHERE id = $2`, hopSrv.ID, innerSrv.ID)
	if err := f.s.AddProjectServer(f.ctx, f.user, f.project, innerSrv.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := f.s.SetProjectServerGrants(f.ctx, f.user, f.project, innerSrv.ID, []string{"dev"}); err != nil {
		t.Fatal(err)
	}
	return f, hop, inner, innerSrv
}

func waitNoConns(t *testing.T, targets ...*target) {
	t.Helper()
	for _, tg := range targets {
		for i := 0; tg.conns.Load() != 0; i++ {
			if i == 250 {
				t.Fatalf("%d connections left", tg.conns.Load())
			}
			time.Sleep(20 * time.Millisecond)
		}
	}
}

// TestGatewayThroughJump: `ssh inner` works for a role that has inner only; exec and sftp go through
// the hop, the audit names it, and both connections end with the session's.
func TestGatewayThroughJump(t *testing.T) {
	f, hop, inner, innerSrv := viaFixture(t)
	dev := f.session("dev-1", "member", "dev", `{}`)
	if _, _, err := f.connect(dev, "hop", "hop", f.identity(dev)); err == nil {
		t.Fatal("the hop itself is not granted")
	}
	client := f.mustConnect(dev, "inner")
	sess, err := client.NewSession()
	if err != nil {
		t.Fatal(err)
	}
	if out, err := sess.Output("uptime"); err != nil || string(out) != "ran: uptime\n" {
		t.Fatalf("exec %q %v", out, err)
	}
	sess, _ = client.NewSession()
	w, _ := sess.StdinPipe()
	r, _ := sess.StdoutPipe()
	if err := sess.RequestSubsystem("sftp"); err != nil {
		t.Fatal(err)
	}
	_, _ = io.WriteString(w, "packet")
	buf := make([]byte, 6)
	if _, err := io.ReadFull(r, buf); err != nil || string(buf) != "packet" {
		t.Fatalf("sftp %q %v", buf, err)
	}
	if got := inner.ran(); len(got) != 1 || len(hop.ran()) != 0 {
		t.Fatalf("ran %v on inner, %v on hop", got, hop.ran())
	}
	if a := f.audit(store.SSHAuditConnect); len(a) != 1 || a[0].Detail["jump"] != "hop" || a[0].ServerName != "inner" {
		t.Fatalf("connect audit %+v", a)
	}
	_ = client.Close()
	waitNoConns(t, inner, hop)

	// The platform's own commands take the same way.
	if out, err := f.g.RunOnServer(f.ctx, f.user, innerSrv.ID, Command{Line: "date"}); err != nil || out != "ran: date\n" {
		t.Fatalf("run %q %v", out, err)
	}
	waitNoConns(t, inner, hop)
}

// TestGatewayJumpFailures: each problem of the hop is told apart from the target's, recorded with the
// hop's name, never sends a credential past it and leaves nothing connected.
func TestGatewayJumpFailures(t *testing.T) {
	f, hop, inner, innerSrv := viaFixture(t)
	hopSrv, err := f.s.RemoteServerByName(f.ctx, f.user, "hop")
	if err != nil {
		t.Fatal(err)
	}
	run := func(want, kind, reason string) store.SSHAudit {
		t.Helper()
		_, err := f.g.RunOnServer(f.ctx, f.user, innerSrv.ID, Command{Line: "x"})
		if err == nil || !strings.Contains(err.Error(), want) || strings.Contains(err.Error(), "password") {
			t.Fatalf("%s: %v %+v", reason, err, f.audit(kind))
		}
		a := f.audit(kind)[0] // newest; written before run returns
		if a.Reason != reason || a.Detail["jump"] != "hop" || a.ServerName != "inner" {
			t.Fatalf("%s audit %+v", reason, a)
		}
		waitNoConns(t, hop, inner)
		return a
	}
	impostor := newTarget(t, "x")
	f.pinHostKey(hopSrv, impostor.hostKeyLine())
	a := run("跳板 hop 的主机密钥和已固定的不一样", store.SSHAuditHostKeyMismatch, "jump_host_key_mismatch")
	if a.Detail["got"] != ssh.FingerprintSHA256(hop.hostKey.PublicKey()) {
		t.Fatalf("mismatch detail %+v", a.Detail)
	}
	f.exec(`UPDATE at_remote_servers SET host_key_mac = '\x00' WHERE id = $1`, hopSrv.ID)
	run("跳板 hop 已固定的主机密钥校验不通过", store.SSHAuditDenied, "jump_host_key_mac_invalid")
	if _, err := f.s.SetRemoteServerHostKey(f.ctx, f.user, hopSrv.ID, "", "", nil); err != nil {
		t.Fatal(err)
	}
	run("跳板 hop 的主机密钥还没有确认", store.SSHAuditDenied, "jump_host_key_unconfirmed")
	if n := hop.logins.Load(); n != 0 {
		t.Fatalf("%d logins to an unverified hop", n)
	}
	f.pinHostKey(hopSrv, hop.hostKeyLine())
	hop.password = "changed"
	run("登录跳板 hop 失败", store.SSHAuditDenied, "jump_login_failed")
	hop.password = "hop-password-1"
	hop.forwards.Store(false)
	run("跳板 hop 不允许转发", store.SSHAuditDenied, "jump_forward_refused")
	hop.forwards.Store(true)
	if n := inner.logins.Load(); n != 0 {
		t.Fatalf("%d logins to the target", n)
	}

	// The target's own host key is checked behind the hop as well.
	f.pinHostKey(innerSrv, impostor.hostKeyLine())
	if a := run("目标服务器 inner 的主机密钥变了", store.SSHAuditHostKeyMismatch, "host_key_mismatch"); a.Detail["got"] != ssh.FingerprintSHA256(inner.hostKey.PublicKey()) {
		t.Fatalf("audit %+v", a)
	}
	if n := inner.logins.Load(); n != 0 {
		t.Fatalf("credential sent to a target with the wrong key (%d)", n)
	}
	f.pinHostKey(innerSrv, inner.hostKeyLine())

	// An address the console itself may not dial is fine behind the hop, and only there.
	if err := f.s.SaveSetting(f.ctx, sshdial.SettingKey, sshdial.AllowedSetting{CIDRs: []string{"127.0.0.1/32"}}); err != nil {
		t.Fatal(err)
	}
	f.moveTo(innerSrv, "127.0.0.2", "inner-password-2", inner)
	f.exec(`UPDATE at_remote_servers SET via_server_id = NULL WHERE id = $1`, innerSrv.ID)
	if _, err := f.g.RunOnServer(f.ctx, f.user, innerSrv.ID, Command{Line: "x"}); err == nil || !strings.Contains(err.Error(), "地址不允许连接") {
		t.Fatalf("direct: %v", err)
	}
	f.exec(`UPDATE at_remote_servers SET via_server_id = $1 WHERE id = $2`, hopSrv.ID, innerSrv.ID)
	// Nothing listens on 127.0.0.2 here: the hop is the one that tried.
	run("连不上服务器 inner（经跳板 hop）", store.SSHAuditDenied, "dial_failed")
}

// moveTo points a password server at another host, credential and host key resealed for it.
func (f *fixture) moveTo(srv store.RemoteServer, host, password string, tg *target) {
	f.t.Helper()
	sealed, _, err := f.vault.SealCredential(credvault.ServerAAD(f.user, srv.ID, credvault.AuthPassword, host, srv.Port, srv.Username),
		credvault.AuthPassword, credvault.Credential{Password: password})
	if err != nil {
		f.t.Fatal(err)
	}
	moved, _, err := f.s.UpdateRemoteServer(f.ctx, f.user, srv.ID, store.RemoteServerPatch{Host: &host},
		func(*store.Store, store.RemoteServer) (*store.ServerCredential, error) {
			return &store.ServerCredential{Sealed: sealed}, nil
		})
	if err != nil {
		f.t.Fatal(err)
	}
	f.pinHostKey(moved, tg.hostKeyLine())
}

// TestOpenSSHJump: a real OpenSSH client with the ssh_config the daemon writes (node/src/ssh/config.ts)
// reaches a machine behind prod with `ssh -J prod`, using a key of its own there.
func TestOpenSSHJump(t *testing.T) {
	sshBin, err := osexec.LookPath("/usr/bin/ssh")
	if err != nil {
		t.Skip("no OpenSSH client")
	}
	nc, err := osexec.LookPath("nc")
	if err != nil {
		t.Skip("no nc for ProxyCommand")
	}
	f := newFixture(t)
	f.tg.forwards.Store(true)
	sid := f.session("dev-1", "member", "dev", `{}`)
	key, pub := sessionKey(t)
	resp := f.certify(sid, 1, pub)
	if !resp.Ok {
		t.Fatalf("certificate refused: %v", *resp.Error)
	}
	dir := t.TempDir()
	write := func(name, body string) string {
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
		return p
	}
	// The session's agent holds the certificate; ProxyCommand reaches /nodes/ssh over a local port.
	agentSock := filepath.Join(dir, "a.sock")
	f.serveAgent(agentSock, f.identityFrom(key, resp).signer)
	bridge, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = bridge.Close() })
	go func() {
		for {
			c, err := bridge.Accept()
			if err != nil {
				return
			}
			go func() {
				defer c.Close()
				ws, _, err := f.dialWS(sid, 1, "prod", f.token)
				if err != nil {
					return
				}
				defer ws.Close()
				go func() { _, _ = io.Copy(ws, c) }()
				_, _ = io.Copy(c, ws)
			}()
		}
	}()
	innerKey, innerPEM := sshtest.NewKey(t, "")
	inner := newTarget(t, "unused")
	inner.userKey = innerKey.PublicKey()
	known := write("known", resp.KnownHosts[0]+"\n")
	innerKnown := write("inner_known", fmt.Sprintf("[127.0.0.1]:%d %s\n", inner.port(), inner.hostKeyLine()))
	cfg := write("config", fmt.Sprintf(`Host prod
  User prod
  HostKeyAlias %s
  ProxyCommand %s 127.0.0.1 %d
Host prod
  IdentityAgent %s
  UserKnownHostsFile %s
  GlobalKnownHostsFile /dev/null
  StrictHostKeyChecking yes
  UpdateHostKeys no
  CheckHostIP no
  PasswordAuthentication no
  KbdInteractiveAuthentication no
  ForwardAgent no
  ForwardX11 no
  ControlMaster no
  ControlPath none
  ServerAliveInterval 30
`, KnownHostsAlias, nc, bridge.Addr().(*net.TCPAddr).Port, agentSock, known))
	ctx, cancel := context.WithTimeout(f.ctx, 20*time.Second)
	defer cancel()
	cmd := osexec.CommandContext(ctx, sshBin, "-F", cfg, "-J", "prod", "-i", write("inner_key", innerPEM), "-o", "IdentityAgent=none",
		"-o", "UserKnownHostsFile="+innerKnown, "-o", "BatchMode=yes", "-p", fmt.Sprint(inner.port()), "deploy@127.0.0.1", "hostname")
	out, err := cmd.CombinedOutput()
	if err != nil || !strings.Contains(string(out), "ran: hostname") {
		t.Fatalf("ssh -J: %v\n%s", err, out)
	}
	if a := f.waitForward(fmt.Sprintf("127.0.0.1:%d", inner.port())); a.BytesIn == 0 || a.BytesOut == 0 {
		t.Fatalf("audit %+v", a)
	}
}

// serveAgent runs an ssh-agent at sock that signs with a certificate signer.
func (f *fixture) serveAgent(sock string, signer ssh.Signer) {
	f.t.Helper()
	ln, err := net.Listen("unix", sock)
	if err != nil {
		f.t.Fatal(err)
	}
	f.t.Cleanup(func() { _ = ln.Close() })
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go func() {
				defer c.Close()
				_ = agent.ServeAgent(certAgent{Agent: agent.NewKeyring(), signer: signer}, c)
			}()
		}
	}()
}

type certAgent struct {
	agent.Agent
	signer ssh.Signer
}

func (a certAgent) List() ([]*agent.Key, error) {
	pk := a.signer.PublicKey()
	return []*agent.Key{{Format: pk.Type(), Blob: pk.Marshal(), Comment: "session"}}, nil
}

func (a certAgent) Sign(_ ssh.PublicKey, data []byte) (*ssh.Signature, error) {
	return a.signer.Sign(rand.Reader, data)
}
