// Package sshtarget turns a stored server into what sshdial.Policy.Dial logs in to: its credential
// opened, its pinned host key checked against the console's MAC, and the same for the jump server it
// connects through (remote-servers.md §5.9). The SSH gateway and the "test connection" API share it.
package sshtarget

import (
	"context"
	"errors"

	"github.com/touwaeriol/agent-teams/server/internal/credvault"
	"github.com/touwaeriol/agent-teams/server/internal/msg"
	"github.com/touwaeriol/agent-teams/server/internal/sshdial"
	"github.com/touwaeriol/agent-teams/server/internal/store"
)

var (
	// ErrHostKeyMAC: the pinned host key was not written by the console (its MAC does not verify).
	ErrHostKeyMAC = errors.New("host key mac invalid")
	// ErrHostKeyUnparsable: the pinned host key is not a key.
	ErrHostKeyUnparsable = errors.New("host key unparsable")
	// ErrCredentialUnreadable: the stored credential does not open.
	ErrCredentialUnreadable = errors.New("credential unreadable")
	errChained              = errors.New("the jump server has a jump server")
)

// Of builds the dial target of srv, with its jump server when it has one. secrets are the passwords
// and passphrases of both, to redact from anything the far side says. A problem of srv itself is one
// of the errors above or store.ErrSSHKeyMissing; one of its jump server is a *sshdial.JumpError. The
// jump server's host key must be confirmed; srv's own may still be "" (its first test pins it).
func Of(ctx context.Context, st *store.Store, v *credvault.Vault, srv store.RemoteServerSecret) (t sshdial.Target, secrets []string, err error) {
	if t, secrets, err = one(v, srv); err != nil || srv.ViaServerID == nil {
		return t, secrets, err
	}
	jump, err := st.RemoteServerSecret(ctx, srv.UserID, *srv.ViaServerID)
	if err != nil {
		return t, secrets, err
	}
	via, more, err := one(v, jump)
	switch {
	case err != nil:
	case via.HostKey == "":
		err = sshdial.ErrHostKeyUnconfirmed
	case jump.ViaServerID != nil:
		err = errChained
	}
	if err != nil {
		return t, secrets, &sshdial.JumpError{Name: jump.Name, Err: err}
	}
	t.Via = &via
	return t, append(secrets, more...), nil
}

func one(v *credvault.Vault, srv store.RemoteServerSecret) (sshdial.Target, []string, error) {
	if srv.HostKey != "" {
		if ok, _ := v.VerifyMAC(credvault.HostKeyMACData(srv.ID, srv.Host, srv.Port, srv.HostKey), srv.HostKeyMAC); !ok {
			return sshdial.Target{}, nil, ErrHostKeyMAC
		}
		if _, err := sshdial.ParseHostKey(srv.HostKey); err != nil {
			return sshdial.Target{}, nil, ErrHostKeyUnparsable
		}
	}
	cred, err := srv.Credential(v)
	if errors.Is(err, store.ErrSSHKeyMissing) {
		return sshdial.Target{}, nil, err
	}
	if err != nil {
		return sshdial.Target{}, nil, ErrCredentialUnreadable
	}
	var secrets []string
	for _, s := range []string{cred.Password, cred.Passphrase} {
		if s != "" {
			secrets = append(secrets, s)
		}
	}
	return sshdial.Target{Name: srv.Name, Host: srv.Host, Port: srv.Port, Username: srv.Username, AuthKind: srv.AuthKind,
		Cred: cred, HostKey: srv.HostKey}, secrets, nil
}

// jumpProblems names each failure of a jump server: the audit reason and what the user is told.
var jumpProblems = []struct {
	err       error
	code, key string
}{
	{sshdial.ErrHostKeyUnconfirmed, "jump_host_key_unconfirmed", msg.K("跳板 {jump} 的主机密钥还没有确认：请先在设置里对它点“测试连接”")},
	{ErrHostKeyMAC, "jump_host_key_mac_invalid", msg.K("跳板 {jump} 已固定的主机密钥校验不通过：请在设置里重置它的主机密钥，再测试连接")},
	{ErrHostKeyUnparsable, "jump_host_key_unparsable", msg.K("跳板 {jump} 已固定的主机密钥校验不通过：请在设置里重置它的主机密钥，再测试连接")},
	{sshdial.ErrHostKeyMismatch, "jump_host_key_mismatch", msg.K("跳板 {jump} 的主机密钥和已固定的不一样，已拒绝连接（没有发送凭证）：请在设置里核实")},
	{store.ErrSSHKeyMissing, "jump_ssh_key_deleted", msg.K("跳板 {jump} 用的 SSH 密钥已删除：请在设置里给它选另一把密钥")},
	{ErrCredentialUnreadable, "jump_credential_unreadable", msg.K("跳板 {jump} 的凭证解不开：请在设置里重新填写")},
	{credvault.ErrInvalidCredential, "jump_credential_unreadable", msg.K("跳板 {jump} 的凭证解不开：请在设置里重新填写")},
	{sshdial.ErrAuth, "jump_login_failed", msg.K("登录跳板 {jump} 失败：密码或私钥不对，或用户不存在")},
	{sshdial.ErrForwardRefused, "jump_forward_refused", msg.K("跳板 {jump} 不允许转发：请检查它的 sshd 配置（AllowTcpForwarding、PermitOpen）和这个用户的权限")},
	{sshdial.ErrBlockedAddress, "jump_address_refused", msg.K("跳板 {jump} 的地址不允许连接")},
	{sshdial.ErrInvalidHost, "jump_address_refused", msg.K("跳板 {jump} 的主机名解析不到地址")},
	{sshdial.ErrResolve, "jump_address_refused", msg.K("跳板 {jump} 的主机名解析不到地址")},
	{sshdial.ErrTimeout, "jump_timeout", msg.K("连接跳板 {jump} 超时")},
	{sshdial.ErrConnect, "jump_connect_failed", msg.K("连不上跳板 {jump}：请检查它的主机、端口和防火墙")},
	{errChained, "jump_chained", msg.K("跳板 {jump} 自己也要经由别的服务器连接，不能当跳板（只支持一跳）")},
}

// JumpProblem is the audit reason and the text for a jump server's failure.
func JumpProblem(e *sshdial.JumpError) (string, msg.Text) {
	for _, p := range jumpProblems {
		if errors.Is(e.Err, p.err) {
			return p.code, msg.T(p.key, "jump", e.Name)
		}
	}
	return "jump_handshake_failed", msg.T("和跳板 {jump} 的 SSH 握手失败", "jump", e.Name)
}
