package sshgw

import (
	"context"
	"errors"

	"golang.org/x/crypto/ssh"

	"github.com/touwaeriol/agent-teams/server/internal/credvault"
	"github.com/touwaeriol/agent-teams/server/internal/sshdial"
	"github.com/touwaeriol/agent-teams/server/internal/store"
)

// dialFailure is why the gateway did not log in to a target: the audit kind and reason, the text
// shown to the session, and audit detail.
type dialFailure struct {
	kind, reason, msg string
	detail            map[string]any
}

func refused(kind, reason, msg string, detail map[string]any) *dialFailure {
	return &dialFailure{kind: kind, reason: reason, msg: msg, detail: detail}
}

// dial logs in to srv with the credential only the console can open. The host key must equal the
// one the user confirmed (with a valid MAC); there is no way around it. secrets are the values to
// redact from anything the target says.
func (g *Gateway) dial(ctx context.Context, srv store.RemoteServerSecret) (*ssh.Client, []string, *dialFailure) {
	unconfirmed := "目标服务器 " + srv.Name + " 的主机密钥还没有确认：请用户先在设置里对它点“测试连接”并确认主机密钥"
	if srv.HostKey == "" {
		return nil, nil, refused(store.SSHAuditDenied, "host_key_unconfirmed", unconfirmed, nil)
	}
	if ok, _ := g.vault.VerifyMAC(credvault.HostKeyMACData(srv.ID, srv.Host, srv.Port, srv.HostKey), srv.HostKeyMAC); !ok {
		return nil, nil, refused(store.SSHAuditDenied, "host_key_mac_invalid", unconfirmed, nil)
	}
	if _, err := sshdial.ParseHostKey(srv.HostKey); err != nil {
		return nil, nil, refused(store.SSHAuditDenied, "host_key_unparsable", unconfirmed, nil)
	}
	cred, err := srv.Credential(g.vault)
	if errors.Is(err, store.ErrSSHKeyMissing) {
		return nil, nil, refused(store.SSHAuditDenied, "ssh_key_deleted", "服务器 "+srv.Name+" 用的 SSH 密钥已删除，请用户在设置里给它选另一把密钥", nil)
	}
	if err != nil {
		return nil, nil, refused(store.SSHAuditDenied, "credential_unreadable", "服务器 "+srv.Name+" 的凭证无法解开，请用户在设置里重新填写", nil)
	}
	secrets := []string{}
	for _, v := range []string{cred.Password, cred.Passphrase} {
		if v != "" {
			secrets = append(secrets, v)
		}
	}
	// sshdial resolves the host again and checks every address (DNS rebinding, internal networks),
	// dials the checked address and verifies the pinned host key before any credential is sent.
	res, err := g.policy(ctx).Dial(ctx, sshdial.Target{Host: srv.Host, Port: srv.Port, Username: srv.Username,
		AuthKind: srv.AuthKind, Cred: cred, HostKey: srv.HostKey}, g.cfg.BackHandshake)
	if err == nil {
		return res.Client, secrets, nil
	}
	return nil, secrets, dialRefusal(srv, res, err, secrets)
}

// dialRefusal maps a failed sshdial.Dial to what is audited and shown.
func dialRefusal(srv store.RemoteServerSecret, res sshdial.Result, err error, secrets []string) *dialFailure {
	switch {
	case errors.Is(err, sshdial.ErrHostKeyMismatch):
		detail := map[string]any{"expected": srv.HostKeyFP}
		if res.Seen != nil {
			detail["got"], detail["got_type"] = res.Seen.Fingerprint, res.Seen.Type
		}
		return refused(store.SSHAuditHostKeyMismatch, "host_key_mismatch",
			"目标服务器 "+srv.Name+" 的主机密钥变了，已拒绝连接（没有发送凭证），请用户在设置里核实", detail)
	case errors.Is(err, sshdial.ErrBlockedAddress), errors.Is(err, sshdial.ErrInvalidHost), errors.Is(err, sshdial.ErrResolve):
		return refused(store.SSHAuditDenied, "address_refused", "服务器 "+srv.Name+" 的地址不允许连接："+err.Error(), nil)
	case errors.Is(err, sshdial.ErrAuth):
		return refused(store.SSHAuditDenied, "target_login_failed", "登录服务器 "+srv.Name+" 失败",
			map[string]any{"error": Redact(err.Error(), secrets...)})
	case errors.Is(err, credvault.ErrInvalidCredential):
		return refused(store.SSHAuditDenied, "credential_invalid", "服务器 "+srv.Name+" 的凭证无效，请用户在设置里重新填写", nil)
	default:
		return refused(store.SSHAuditDenied, "dial_failed", "连不上服务器 "+srv.Name,
			map[string]any{"error": Redact(err.Error(), secrets...)})
	}
}
