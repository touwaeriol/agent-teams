package httpapi

import (
	"context"
	"errors"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/danielgtaylor/huma/v2"

	"github.com/touwaeriol/agent-teams/server/internal/credvault"
	"github.com/touwaeriol/agent-teams/server/internal/msg"
	"github.com/touwaeriol/agent-teams/server/internal/sshdial"
	"github.com/touwaeriol/agent-teams/server/internal/sshgw"
	"github.com/touwaeriol/agent-teams/server/internal/sshtarget"
	"github.com/touwaeriol/agent-teams/server/internal/store"
)

// Remote servers (任务 #38, api.md §3.9.1, remote-servers.md): the user keeps servers in their
// settings, a project picks some and grants each to roles. No response ever carries a password,
// private key, passphrase or ciphertext; a credential can only be replaced.

// Test connection limits (remote-servers.md §5.6).
const (
	serverTestTimeout   = 20 * time.Second
	serverTestPerServer = 10 // per minute
	serverTestPerUser   = 30 // per minute
)

var (
	serverNameRE = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,62}$`)
	usernameRE   = regexp.MustCompile(`^[A-Za-z0-9._][A-Za-z0-9._@-]{0,63}$`)
)

func mustVault(secrets []string) *credvault.Vault {
	v, err := credvault.New(secrets...)
	if err != nil {
		panic(err)
	}
	return v
}

// ServerView is api.md ServerView: a server without any secret.
type ServerView struct {
	ID                 string             `json:"id"`
	Name               string             `json:"name" doc:"ssh Host alias in sessions: lowercase letters, digits and -"`
	Host               string             `json:"host"`
	Port               int                `json:"port"`
	Username           string             `json:"username"`
	AuthKind           string             `json:"auth_kind" enum:"password,private_key"`
	HasPassphrase      bool               `json:"has_passphrase"`
	KeyFingerprint     string             `json:"key_fingerprint" doc:"private_key: SHA256 fingerprint of its public key; '' for password"`
	HostKeyFP          string             `json:"host_key_fp" doc:"Pinned host key fingerprint; '' until the first successful test connection"`
	HostKeyConfirmedAt *time.Time         `json:"host_key_confirmed_at" nullable:"true"`
	CredUpdatedAt      time.Time          `json:"cred_updated_at"`
	CreatedAt          time.Time          `json:"created_at"`
	UpdatedAt          time.Time          `json:"updated_at"`
	Projects           []store.ProjectRef `json:"projects" doc:"Projects using the server"`
	Roles              []string           `json:"roles" doc:"Role templates whose employees may reach the server (role.servers); projects take them at creation and on POST /api/servers/apply-roles"`
	ViaServerID        *string            `json:"via_server_id" nullable:"true" doc:"The server the console connects through (a jump server); null = directly"`
	SSHKey             *ServerKeyRef      `json:"ssh_key,omitempty" doc:"private_key: the key of the SSH key list it logs in with; absent for password, a deleted key, or an older server not migrated yet"`
	KeyMissing         bool               `json:"key_missing" doc:"private_key whose SSH key was deleted: it cannot connect until another key is picked"`
}

// ServerKeyRef is the SSH key a server uses.
type ServerKeyRef struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Kind        string `json:"kind" enum:"ed25519,rsa,ecdsa"`
	Fingerprint string `json:"fingerprint"`
}

func serverView(r store.RemoteServer, projects []store.ProjectRef, roles []string, key *store.SSHKey) ServerView {
	if projects == nil {
		projects = []store.ProjectRef{}
	}
	if roles == nil {
		roles = []string{}
	}
	v := ServerView{ID: r.ID, Name: r.Name, Host: r.Host, Port: r.Port, Username: r.Username, AuthKind: r.AuthKind,
		HasPassphrase: r.HasPassphrase, KeyFingerprint: r.KeyFingerprint, HostKeyFP: r.HostKeyFP,
		HostKeyConfirmedAt: r.HostKeyConfirmedAt, CredUpdatedAt: r.CredUpdatedAt, CreatedAt: r.CreatedAt, UpdatedAt: r.UpdatedAt,
		Projects: projects, Roles: roles, KeyMissing: r.KeyMissing(), ViaServerID: r.ViaServerID}
	if key != nil {
		v.SSHKey = &ServerKeyRef{ID: key.ID, Name: key.Name, Kind: key.Kind, Fingerprint: key.Fingerprint}
		v.HasPassphrase, v.KeyFingerprint = key.HasPassphrase, key.Fingerprint
	}
	return v
}

// serverViewer returns serverView with each server's projects, template roles and key, loaded once.
func (s *Server) serverViewer(ctx context.Context, userID string) (func(store.RemoteServer) ServerView, error) {
	used, err := s.store.ServerProjects(ctx, userID)
	if err != nil {
		return nil, err
	}
	roles, err := s.store.ServerTemplateRoles(ctx, userID)
	if err != nil {
		return nil, err
	}
	keys, err := s.store.SSHKeys(ctx, userID)
	if err != nil {
		return nil, err
	}
	byID := make(map[string]*store.SSHKey, len(keys))
	for i := range keys {
		byID[keys[i].ID] = &keys[i]
	}
	return func(r store.RemoteServer) ServerView {
		var key *store.SSHKey
		if r.SSHKeyID != nil {
			key = byID[*r.SSHKeyID]
		}
		return serverView(r, used[r.ID], roles[r.Name], key)
	}, nil
}

// serverNames is the set of the user's server names (role validation).
func (s *Server) serverNames(ctx context.Context, userID string) (map[string]bool, error) {
	rows, err := s.store.RemoteServers(ctx, userID)
	out := make(map[string]bool, len(rows))
	for _, r := range rows {
		out[r.Name] = true
	}
	return out, err
}

// ServerAuth is a credential in a request (write only).
type ServerAuth struct {
	Kind       string `json:"kind" enum:"password,private_key"`
	Password   string `json:"password,omitempty" maxLength:"1024"`
	KeyID      string `json:"key_id,omitempty" maxLength:"64" doc:"private_key: a key of GET /api/ssh-keys"`
	PrivateKey string `json:"private_key,omitempty" maxLength:"16384" doc:"private_key, older clients: an OpenSSH or PEM private key, added to the SSH key list (or matched there by fingerprint) and picked"`
	Passphrase string `json:"passphrase,omitempty" maxLength:"1024" doc:"Opens private_key; not stored"`
}

func (a ServerAuth) credential() credvault.Credential {
	key := strings.TrimSpace(a.PrivateKey)
	if key != "" {
		key += "\n"
	}
	return credvault.Credential{Password: a.Password, PrivateKey: key, Passphrase: a.Passphrase}
}

type serversOutput struct{ Body []ServerView }

type serverOutput struct{ Body ServerView }

type serverIDInput struct {
	ID string `path:"id" maxLength:"64"`
}

type createServerInput struct {
	Body struct {
		Name     string     `json:"name" maxLength:"63"`
		Host     string     `json:"host" maxLength:"253"`
		Port     int        `json:"port,omitempty" minimum:"0" maximum:"65535" doc:"Default 22"`
		Username string     `json:"username" maxLength:"64"`
		Via      string     `json:"via_server_id,omitempty" maxLength:"64" doc:"Connect through this server of mine (one hop: it must itself be connected to directly); host is then resolved and reached by it"`
		Auth     ServerAuth `json:"auth"`
	}
}

type updateServerInput struct {
	ID   string `path:"id" maxLength:"64"`
	Body struct {
		Name     *string     `json:"name,omitempty" maxLength:"63"`
		Host     *string     `json:"host,omitempty" maxLength:"253"`
		Port     *int        `json:"port,omitempty" minimum:"1" maximum:"65535"`
		Username *string     `json:"username,omitempty" maxLength:"64"`
		Via      *string     `json:"via_server_id,omitempty" maxLength:"64" doc:"Connect through this server; '' = directly. Changing it is a change of address: the pinned host key is forgotten"`
		Auth     *ServerAuth `json:"auth,omitempty" doc:"Replaces the credential (password) or picks another key (private_key); required when the auth kind changes, and for a password server (or an inline key not migrated yet) when host, port, via_server_id or username changes"`
	}
}

// ServerTestResult is the answer of POST /api/servers/{id}/test.
type ServerTestResult struct {
	OK             bool      `json:"ok" doc:"The host key matched (or was pinned now) and the credential logged in"`
	Error          string    `json:"error,omitempty" enum:"host_key_mismatch,host_key_invalid,auth_failed,address_blocked,resolve_failed,connect_failed,timeout,handshake_failed,credential_unreadable,ssh_key_deleted,jump_failed" doc:"jump_failed: the server it connects through failed (message says how); the target was not reached"`
	Message        string    `json:"message,omitempty"`
	Text           *msg.Text `json:"text,omitempty" doc:"Translatable form of message"`
	HostKeyFP      string    `json:"host_key_fp,omitempty" doc:"Fingerprint the target showed"`
	HostKeyType    string    `json:"host_key_type,omitempty"`
	HostKeyPinned  bool      `json:"host_key_pinned" doc:"This test pinned the host key (first test)"`
	ExpectedHostFP string    `json:"expected_host_key_fp,omitempty" doc:"host_key_mismatch: the pinned fingerprint"`
	LatencyMS      int64     `json:"latency_ms"`
}

type serverTestOutput struct{ Body ServerTestResult }

func (s *Server) registerServers(api huma.API) {
	tags := []string{"servers"}
	huma.Register(api, huma.Operation{OperationID: "list-servers", Method: "GET", Path: "/api/servers", Tags: tags,
		Summary: "My remote servers"}, s.listServers)
	huma.Register(api, huma.Operation{OperationID: "create-server", Method: "POST", Path: "/api/servers", Tags: tags,
		Summary: "Add a remote server (credential sealed, never returned)", DefaultStatus: 201}, s.createServer)
	huma.Register(api, huma.Operation{OperationID: "get-server", Method: "GET", Path: "/api/servers/{id}", Tags: tags}, s.getServer)
	huma.Register(api, huma.Operation{OperationID: "update-server", Method: "PATCH", Path: "/api/servers/{id}", Tags: tags,
		Summary: "Change a server or replace its credential"}, s.updateServer)
	huma.Register(api, huma.Operation{OperationID: "delete-server", Method: "DELETE", Path: "/api/servers/{id}", Tags: tags,
		DefaultStatus: 204}, s.deleteServer)
	huma.Register(api, huma.Operation{OperationID: "test-server", Method: "POST", Path: "/api/servers/{id}/test", Tags: tags,
		Summary: "Log in from the console; the first test pins the host key"}, s.testServer)
	huma.Register(api, huma.Operation{OperationID: "reset-server-host-key", Method: "POST", Path: "/api/servers/{id}/host-key/reset", Tags: tags,
		Summary: "Forget the pinned host key (the next test pins the new one)"}, s.resetServerHostKey)
	huma.Register(api, huma.Operation{OperationID: "server-audit", Method: "GET", Path: "/api/servers/{id}/audit", Tags: tags,
		Summary: "Access log of a server"}, s.serverAudit)
	huma.Register(api, huma.Operation{OperationID: "set-server-roles", Method: "PUT", Path: "/api/servers/{id}/roles", Tags: tags,
		Summary: "Set which role templates may reach the server (projects change on apply-roles)"}, s.setServerRoles)
	huma.Register(api, huma.Operation{OperationID: "apply-role-servers", Method: "POST", Path: "/api/servers/apply-roles", Tags: tags,
		Summary: "Overwrite every project's servers and grants with the role templates' and push them to live sessions"}, s.applyRoleServers)
	huma.Register(api, huma.Operation{OperationID: "get-project-servers", Method: "GET", Path: "/api/projects/{pid}/servers", Tags: tags,
		Summary: "Servers the project uses, their roles, and the roles that can be granted"}, s.getProjectServers)
	huma.Register(api, huma.Operation{OperationID: "set-project-servers", Method: "PUT", Path: "/api/projects/{pid}/servers", Tags: tags,
		Summary: "Replace the project's servers and role grants"}, s.setProjectServers)
	huma.Register(api, huma.Operation{OperationID: "project-server-audit", Method: "GET", Path: "/api/projects/{pid}/server-audit", Tags: tags,
		Summary: "Access log of the project's servers"}, s.projectServerAudit)
}

func (s *Server) requireVault() error {
	if !s.vault.Ready() {
		return failErr(http.StatusServiceUnavailable, "no_secret_key", credvault.ErrNoKey)
	}
	return nil
}

// sshPolicy is the target address policy with the administrator's allowed networks.
func (s *Server) sshPolicy(ctx context.Context) sshdial.Policy {
	var set sshdial.AllowedSetting
	if _, err := s.store.Setting(ctx, sshdial.SettingKey, &set); err != nil {
		s.log.Warn("ssh allowed networks", "err", err)
	}
	allowed, err := sshdial.ParseAllowed(set)
	if err != nil {
		s.log.Warn("ssh allowed networks ignored", "err", err)
		allowed = nil
	}
	return sshdial.Policy{Allowed: allowed}
}

// checkServerTarget is checkTarget for a server: behind a jump server only the form of the host is
// checked, the address is the jump server's to resolve and reach.
func (s *Server) checkServerTarget(ctx context.Context, host string, jumped bool) error {
	if !jumped {
		return s.checkTarget(ctx, host)
	}
	if !sshdial.ValidHost(host) {
		return errInvalidHost()
	}
	return nil
}

func errInvalidHost() error {
	return invalid([]FieldError{{Path: "body.host", Message: "主机名或 IP 地址不合法"}}, "主机名或 IP 地址不合法")
}

// checkTarget validates a host before saving it (and again before every dial).
func (s *Server) checkTarget(ctx context.Context, host string) error {
	_, err := s.sshPolicy(ctx).Resolve(ctx, host)
	switch {
	case err == nil:
		return nil
	case errors.Is(err, sshdial.ErrInvalidHost):
		return errInvalidHost()
	case errors.Is(err, sshdial.ErrResolve):
		return failf(http.StatusUnprocessableEntity, "resolve_failed", "主机名解析不到地址：{host}", "host", host)
	case errors.Is(err, sshdial.ErrBlockedAddress):
		return failErr(http.StatusUnprocessableEntity, "address_blocked", err)
	}
	return err
}

func checkServerFields(name, username *string, port *int) error {
	var fields []FieldError
	if name != nil && !serverNameRE.MatchString(*name) {
		fields = append(fields, FieldError{Path: "body.name", Message: "名字只能用小写字母、数字和 -，以字母或数字开头，最多 63 个字符"})
	}
	if username != nil && !usernameRE.MatchString(*username) {
		fields = append(fields, FieldError{Path: "body.username", Message: "用户名不合法"})
	}
	if port != nil && (*port < 1 || *port > 65535) {
		fields = append(fields, FieldError{Path: "body.port", Message: "端口要在 1–65535 之间"})
	}
	if len(fields) > 0 {
		return invalid(fields, fields[0].Message)
	}
	return nil
}

func credErr(err error) error {
	if errors.Is(err, credvault.ErrInvalidCredential) {
		return invalidField("body.auth", msg.Of(err))
	}
	return err
}

func serverStoreErr(err error) error {
	switch {
	case errors.Is(err, store.ErrConflict):
		return fail(http.StatusConflict, "server_name_taken", "已经有同名的服务器了")
	case errors.Is(err, store.ErrCredentialRequired):
		return failErr(http.StatusUnprocessableEntity, "credential_required", store.ErrCredentialRequired)
	case errors.Is(err, store.ErrJumpServer):
		return failErr(http.StatusUnprocessableEntity, "jump_server_invalid", err)
	case errors.Is(err, store.ErrServerInUse):
		return failErr(http.StatusConflict, "server_in_use", err)
	}
	return storeErr(err, "没有这台服务器")
}

func (s *Server) listServers(ctx context.Context, _ *struct{}) (*serversOutput, error) {
	p, err := requireUser(ctx)
	if err != nil {
		return nil, err
	}
	rows, err := s.store.RemoteServers(ctx, p.User.ID)
	if err != nil {
		return nil, err
	}
	view, err := s.serverViewer(ctx, p.User.ID)
	if err != nil {
		return nil, err
	}
	out := make([]ServerView, len(rows))
	for i, r := range rows {
		out[i] = view(r)
	}
	return &serversOutput{Body: out}, nil
}

func (s *Server) oneServerView(ctx context.Context, userID string, r store.RemoteServer) (ServerView, error) {
	view, err := s.serverViewer(ctx, userID)
	if err != nil {
		return ServerView{}, err
	}
	return view(r), nil
}

func (s *Server) getServer(ctx context.Context, in *serverIDInput) (*serverOutput, error) {
	p, err := requireUser(ctx)
	if err != nil {
		return nil, err
	}
	r, err := s.store.RemoteServer(ctx, p.User.ID, in.ID)
	if err != nil {
		return nil, serverStoreErr(err)
	}
	v, err := s.oneServerView(ctx, p.User.ID, r)
	return &serverOutput{Body: v}, err
}

func (s *Server) createServer(ctx context.Context, in *createServerInput) (*serverOutput, error) {
	p, err := requireUser(ctx)
	if err != nil {
		return nil, err
	}
	if err := s.requireVault(); err != nil {
		return nil, err
	}
	b := in.Body
	b.Name, b.Host, b.Username = strings.TrimSpace(b.Name), strings.TrimSpace(b.Host), strings.TrimSpace(b.Username)
	if b.Port == 0 {
		b.Port = 22
	}
	if err := checkServerFields(&b.Name, &b.Username, &b.Port); err != nil {
		return nil, err
	}
	if err := s.checkServerTarget(ctx, b.Host, b.Via != ""); err != nil {
		return nil, err
	}
	srv := store.RemoteServer{ID: store.NewID("srv"), UserID: p.User.ID, Name: b.Name, Host: b.Host, Port: b.Port,
		Username: b.Username, AuthKind: b.Auth.Kind}
	if b.Via != "" {
		srv.ViaServerID = &b.Via
	}
	seal, err := s.serverSealer(ctx, p.User.ID, srv.Name, b.Auth)
	if err != nil {
		return nil, err
	}
	var row store.RemoteServer
	err = s.store.Tx(ctx, func(tx *store.Store) error {
		cred, err := seal(tx, srv)
		if err != nil {
			return err
		}
		row, err = tx.CreateRemoteServer(ctx, srv, *cred)
		return err
	})
	if err != nil {
		return nil, serverStoreErr(err)
	}
	s.audit(ctx, p.User.ID, "server_create", "server", row.ID, map[string]any{"name": row.Name, "host": row.Host,
		"port": row.Port, "username": row.Username, "auth_kind": row.AuthKind, "ssh_key_id": row.SSHKeyID, "via_server_id": row.ViaServerID})
	v, err := s.oneServerView(ctx, p.User.ID, row)
	return &serverOutput{Body: v}, err
}

// serverSealer checks auth and returns what stores it for a server, inside the server write's
// transaction: a password sealed for the server as it will be stored (AAD = its final values), or
// the key it picks, held there so a concurrent delete cannot take it before the write. A private key
// given inline (older clients) is added to the key list in that transaction, or matched there by
// fingerprint, so a failed write leaves no key behind.
func (s *Server) serverSealer(ctx context.Context, userID, serverName string, auth ServerAuth) (store.SealFunc, error) {
	switch {
	case auth.Kind != credvault.AuthPrivateKey:
		return func(_ *store.Store, srv store.RemoteServer) (*store.ServerCredential, error) {
			c := auth.credential()
			c.PrivateKey = ""
			aad := credvault.ServerAAD(srv.UserID, srv.ID, srv.AuthKind, srv.Host, srv.Port, srv.Username)
			sealed, _, err := s.vault.SealCredential(aad, srv.AuthKind, c)
			if err != nil {
				return nil, credErr(err)
			}
			return &store.ServerCredential{Sealed: sealed}, nil
		}, nil
	case auth.KeyID != "":
		return func(tx *store.Store, _ store.RemoteServer) (*store.ServerCredential, error) {
			k, err := tx.LockSSHKey(ctx, userID, auth.KeyID)
			if errors.Is(err, store.ErrNotFound) {
				return nil, failMsg(http.StatusUnprocessableEntity, "key_not_found", msg.T("没有这把 SSH 密钥"))
			}
			if err != nil {
				return nil, err
			}
			return &store.ServerCredential{KeyID: &k.ID}, nil
		}, nil
	}
	c := auth.credential()
	if c.PrivateKey == "" {
		return nil, invalidField("body.auth.key_id", msg.T("私钥认证要选一把 SSH 密钥"))
	}
	key, meta, err := credvault.OpenUserSSHKey(c.PrivateKey, c.Passphrase)
	if err != nil {
		return nil, credErr(err)
	}
	return func(tx *store.Store, _ store.RemoteServer) (*store.ServerCredential, error) {
		k, err := tx.EnsureSSHKey(ctx, s.vault, userID, serverName+"-key", key, meta, c.Passphrase != "")
		if err != nil {
			return nil, err
		}
		return &store.ServerCredential{KeyID: &k.ID}, nil
	}, nil
}

func (s *Server) updateServer(ctx context.Context, in *updateServerInput) (*serverOutput, error) {
	p, err := requireUser(ctx)
	if err != nil {
		return nil, err
	}
	b := in.Body
	trim := func(v *string) *string {
		if v == nil {
			return nil
		}
		t := strings.TrimSpace(*v)
		return &t
	}
	b.Name, b.Host, b.Username = trim(b.Name), trim(b.Host), trim(b.Username)
	if err := checkServerFields(b.Name, b.Username, b.Port); err != nil {
		return nil, err
	}
	before, err := s.store.RemoteServer(ctx, p.User.ID, in.ID)
	if err != nil {
		return nil, serverStoreErr(err)
	}
	if b.Host != nil || b.Via != nil { // the address as it will be: host and route together
		host, jumped := before.Host, before.ViaServerID != nil
		if b.Host != nil {
			host = *b.Host
		}
		if b.Via != nil {
			jumped = *b.Via != ""
		}
		if err := s.checkServerTarget(ctx, host, jumped); err != nil {
			return nil, err
		}
	}
	patch := store.RemoteServerPatch{Name: b.Name, Host: b.Host, Port: b.Port, Username: b.Username, Via: b.Via}
	var seal store.SealFunc // runs inside the update's transaction, for the row as it will be stored
	if b.Auth != nil {
		if err := s.requireVault(); err != nil {
			return nil, err
		}
		patch.AuthKind = &b.Auth.Kind
		name := before.Name
		if b.Name != nil {
			name = *b.Name
		}
		if seal, err = s.serverSealer(ctx, p.User.ID, name, *b.Auth); err != nil {
			return nil, err
		}
	}
	row, revoked, err := s.store.UpdateRemoteServer(ctx, p.User.ID, in.ID, patch, seal)
	if err != nil {
		return nil, serverStoreErr(err)
	}
	s.certsRevoked(ctx, revoked)
	if row.Name != before.Name || row.KeyMissing() != before.KeyMissing() { // a picked key brings it back
		if ids, err := s.store.ServerProjectIDs(ctx, p.User.ID, row.ID); err == nil && len(ids) > 0 {
			s.ssh.ServersChanged(ctx, p.User.ID, ids)
		}
	}
	detail := map[string]any{"name": row.Name, "host": row.Host, "port": row.Port, "username": row.Username, "auth_kind": row.AuthKind,
		"credential_replaced": b.Auth != nil, "ssh_key_id": row.SSHKeyID, "via_server_id": row.ViaServerID}
	s.audit(ctx, p.User.ID, "server_update", "server", row.ID, detail)
	v, err := s.oneServerView(ctx, p.User.ID, row)
	return &serverOutput{Body: v}, err
}

func (s *Server) certsRevoked(ctx context.Context, serials []int64) {
	if len(serials) > 0 {
		s.ssh.CertsRevoked(ctx, serials)
	}
}

func (s *Server) deleteServer(ctx context.Context, in *serverIDInput) (*struct{}, error) {
	p, err := requireUser(ctx)
	if err != nil {
		return nil, err
	}
	ids, err := s.store.ServerProjectIDs(ctx, p.User.ID, in.ID)
	if err != nil {
		return nil, err
	}
	revoked, err := s.store.DeleteRemoteServer(ctx, p.User.ID, in.ID)
	if err != nil {
		return nil, serverStoreErr(err)
	}
	s.certsRevoked(ctx, revoked)
	if len(ids) > 0 {
		s.ssh.ServersChanged(ctx, p.User.ID, ids)
	}
	s.audit(ctx, p.User.ID, "server_delete", "server", in.ID, nil)
	return nil, nil
}

func (s *Server) resetServerHostKey(ctx context.Context, in *serverIDInput) (*serverOutput, error) {
	p, err := requireUser(ctx)
	if err != nil {
		return nil, err
	}
	before, err := s.store.RemoteServer(ctx, p.User.ID, in.ID)
	if err != nil {
		return nil, serverStoreErr(err)
	}
	row, err := s.store.SetRemoteServerHostKey(ctx, p.User.ID, in.ID, "", "", nil)
	if err != nil {
		return nil, serverStoreErr(err)
	}
	s.audit(ctx, p.User.ID, "server_host_key_reset", "server", in.ID, map[string]string{"old_fingerprint": before.HostKeyFP})
	v, err := s.oneServerView(ctx, p.User.ID, row)
	return &serverOutput{Body: v}, err
}

// testServer logs in to the server from the console with its stored credential. The first test
// (no pinned host key) pins what the target shows; later tests refuse another key before sending
// the credential. The answer is 200 with ok/error for every outcome of the connection itself.
func (s *Server) testServer(ctx context.Context, in *serverIDInput) (*serverTestOutput, error) {
	p, err := requireUser(ctx)
	if err != nil {
		return nil, err
	}
	if err := s.requireVault(); err != nil {
		return nil, err
	}
	sec, err := s.store.RemoteServerSecret(ctx, p.User.ID, in.ID)
	if err != nil {
		return nil, serverStoreErr(err)
	}
	if err := s.rateLimit(ctx, "server-test:"+sec.ID, serverTestPerServer, time.Minute); err != nil {
		return nil, err
	}
	if err := s.rateLimit(ctx, "server-test-user:"+p.User.ID, serverTestPerUser, time.Minute); err != nil {
		return nil, err
	}
	res, err := s.runServerTest(ctx, p.User.ID, sec)
	if err != nil {
		return nil, err
	}
	exit := 0
	if !res.OK {
		exit = 1
	}
	dur := res.LatencyMS
	audit := store.SSHAudit{UserID: p.User.ID, ServerID: sec.ID, ServerName: sec.Name, Kind: store.SSHAuditTest, Employee: "user",
		ExitCode: &exit, DurationMS: &dur, Reason: res.Error, Detail: map[string]any{"host_key_fp": res.HostKeyFP, "pinned": res.HostKeyPinned}}
	if sec.ViaName != "" {
		audit.Detail["jump"] = sec.ViaName
	}
	if _, err := s.store.InsertSSHAudit(ctx, audit); err != nil {
		s.log.Warn("ssh audit", "err", err)
	}
	return &serverTestOutput{Body: res}, nil
}

// runServerTest is one test connection; an error means the console could not even try (its database).
func (s *Server) runServerTest(ctx context.Context, userID string, sec store.RemoteServerSecret) (ServerTestResult, error) {
	failed := func(code string, m msg.Text) (ServerTestResult, error) {
		return ServerTestResult{Error: code, Message: m.String(), Text: &m}, nil
	}
	jumpFailed := func(je *sshdial.JumpError) (ServerTestResult, error) {
		_, text := sshtarget.JumpProblem(je)
		return failed("jump_failed", text)
	}
	var je *sshdial.JumpError
	target, secrets, err := sshtarget.Of(ctx, s.store, s.vault, sec)
	switch {
	case err == nil:
	case errors.As(err, &je):
		return jumpFailed(je)
	case errors.Is(err, store.ErrSSHKeyMissing):
		return failed("ssh_key_deleted", msg.Of(err))
	case errors.Is(err, sshtarget.ErrHostKeyMAC), errors.Is(err, sshtarget.ErrHostKeyUnparsable):
		return failed("host_key_invalid", msg.T("已固定的主机密钥校验不通过（可能被直接改过数据库），请重置主机密钥后重新测试"))
	case !errors.Is(err, sshtarget.ErrCredentialUnreadable):
		return ServerTestResult{}, err
	default:
		return failed("credential_unreadable", msg.T("保存的凭证解不开（主密钥变过，或数据被改动过），请重新填写凭证"))
	}
	start := time.Now()
	dial, err := s.sshPolicy(ctx).Dial(ctx, target, serverTestTimeout)
	res := ServerTestResult{LatencyMS: time.Since(start).Milliseconds()}
	if dial.Seen != nil {
		res.HostKeyFP, res.HostKeyType = dial.Seen.Fingerprint, dial.Seen.Type
		if sec.HostKey == "" {
			mac, merr := s.vault.MAC(credvault.HostKeyMACData(sec.ID, sec.Host, sec.Port, dial.Seen.Line))
			if merr == nil {
				pinned, perr := s.store.PinRemoteServerHostKey(ctx, sec.RemoteServer, dial.Seen.Line, dial.Seen.Fingerprint, mac)
				if perr != nil {
					s.log.Warn("pin host key", "server_id", sec.ID, "err", perr)
				}
				res.HostKeyPinned = pinned
				if pinned {
					s.audit(ctx, userID, "server_host_key_pin", "server", sec.ID, map[string]string{"fingerprint": dial.Seen.Fingerprint})
				}
			}
		}
	}
	if dial.Client != nil {
		_ = dial.Client.Close()
	}
	if err == nil {
		res.OK = true
		return res, nil
	}
	if errors.As(err, &je) {
		out, err := jumpFailed(je)
		out.LatencyMS = res.LatencyMS
		return out, err
	}
	code, m := serverTestError(err, sec, secrets)
	res.Error, res.Message, res.Text = code, m.String(), &m
	if code == "host_key_mismatch" {
		res.ExpectedHostFP = sec.HostKeyFP
	}
	return res, nil
}

func serverTestError(err error, sec store.RemoteServerSecret, secrets []string) (string, msg.Text) {
	host := sec.Host
	switch {
	case errors.Is(err, sshdial.ErrHostKeyMismatch):
		return "host_key_mismatch", msg.T("目标服务器的主机密钥和已固定的不一样，没有发送凭证。请核实服务器是否重装或被冒充；确认无误后重置主机密钥再测试")
	case errors.Is(err, sshdial.ErrAuth):
		return "auth_failed", msg.T("认证失败：密码或私钥不对，或用户不存在")
	case errors.Is(err, sshdial.ErrBlockedAddress):
		return "address_blocked", msg.Of(err)
	case errors.Is(err, sshdial.ErrResolve), errors.Is(err, sshdial.ErrInvalidHost):
		return "resolve_failed", msg.T("主机名解析不到地址：{host}", "host", host)
	case errors.Is(err, sshdial.ErrTimeout):
		return "timeout", msg.T("连接超时")
	case errors.Is(err, sshdial.ErrConnect) && sec.ViaName != "":
		return "connect_failed", msg.T("经跳板 {jump} 连不上 {host}：请检查主机和端口，以及跳板能不能访问它", "jump", sec.ViaName, "host", host)
	case errors.Is(err, sshdial.ErrConnect):
		return "connect_failed", msg.T("连不上 {host}，请检查主机、端口和防火墙", "host", host)
	case errors.Is(err, credvault.ErrInvalidCredential):
		return "credential_unreadable", msg.Of(err)
	}
	return "handshake_failed", msg.T("SSH 握手失败：{reason}", "reason", sshgw.Redact(err.Error(), secrets...))
}

// ---- role templates ------------------------------------------------------------------------

type setServerRolesInput struct {
	ID   string `path:"id" maxLength:"64"`
	Body struct {
		Roles []string `json:"roles" maxItems:"100" doc:"Role template keys (any role)"`
	}
}

func roleGrantErr(err error) error {
	if errors.Is(err, store.ErrRoleNotGrantable) {
		return failErr(http.StatusUnprocessableEntity, "role_not_grantable", err)
	}
	return serverStoreErr(err)
}

func (s *Server) setServerRoles(ctx context.Context, in *setServerRolesInput) (*serverOutput, error) {
	p, err := requireUser(ctx)
	if err != nil {
		return nil, err
	}
	if err := s.store.SetServerTemplateRoles(ctx, p.User.ID, in.ID, in.Body.Roles); err != nil {
		return nil, roleGrantErr(err)
	}
	row, err := s.store.RemoteServer(ctx, p.User.ID, in.ID)
	if err != nil {
		return nil, serverStoreErr(err)
	}
	v, err := s.oneServerView(ctx, p.User.ID, row)
	if err != nil {
		return nil, err
	}
	s.audit(ctx, p.User.ID, "server_roles_set", "server", in.ID, map[string]any{"roles": v.Roles})
	return &serverOutput{Body: v}, nil
}

// ApplyRoleServersResult is the answer of POST /api/servers/apply-roles.
type ApplyRoleServersResult struct {
	Projects int `json:"projects" doc:"Projects whose servers and grants were rewritten"`
}

type applyRoleServersOutput struct{ Body ApplyRoleServersResult }

func (s *Server) applyRoleServers(ctx context.Context, _ *struct{}) (*applyRoleServersOutput, error) {
	p, err := requireUser(ctx)
	if err != nil {
		return nil, err
	}
	ids, revoked, err := s.store.ApplyRoleServersAll(ctx, p.User.ID)
	if err != nil {
		return nil, roleGrantErr(err)
	}
	s.certsRevoked(ctx, revoked)
	if len(ids) > 0 {
		s.ssh.ServersChanged(ctx, p.User.ID, ids)
	}
	s.audit(ctx, p.User.ID, "servers_apply_roles", "user", p.User.ID, map[string]any{"projects": len(ids)})
	return &applyRoleServersOutput{Body: ApplyRoleServersResult{Projects: len(ids)}}, nil
}

// ---- project servers ---------------------------------------------------------------------

// ProjectServerView is one server of a project with the roles granted to it.
type ProjectServerView struct {
	Server ServerView `json:"server"`
	Roles  []string   `json:"roles"`
}

// GrantableRoleView is a role of the user that may be granted servers (every role may, #125).
type GrantableRoleView struct {
	Role      string `json:"role"`
	Title     string `json:"title"`
	Tier      string `json:"tier" enum:"coordinator,lead,member"`
	Grantable bool   `json:"grantable" doc:"Always true (kept for older clients: every role may be granted servers)"`
	Reason    string `json:"reason,omitempty" enum:"coordinator,lead,read_only" doc:"Never set (kept for older clients)"`
}

// ProjectServersView is GET/PUT /api/projects/{pid}/servers.
type ProjectServersView struct {
	Servers   []ProjectServerView `json:"servers" doc:"Servers the project uses, by name"`
	Available []ServerView        `json:"available" doc:"All of the user's servers (to pick from)"`
	Roles     []GrantableRoleView `json:"roles"`
}

type projectServersOutput struct{ Body ProjectServersView }

type setProjectServersInput struct {
	PID  string `path:"pid" maxLength:"64"`
	Body struct {
		Servers []struct {
			ServerID string   `json:"server_id" maxLength:"64"`
			Roles    []string `json:"roles" maxItems:"100"`
		} `json:"servers" maxItems:"200"`
	}
}

func (s *Server) projectServersView(ctx context.Context, userID, projectID string) (ProjectServersView, error) {
	var v ProjectServersView
	list, err := s.store.ProjectServers(ctx, userID, projectID)
	if err != nil {
		return v, err
	}
	all, err := s.store.RemoteServers(ctx, userID)
	if err != nil {
		return v, err
	}
	view, err := s.serverViewer(ctx, userID)
	if err != nil {
		return v, err
	}
	roles, err := s.store.ProjectServerRoles(ctx, userID, projectID)
	if err != nil {
		return v, err
	}
	v.Servers = make([]ProjectServerView, len(list))
	for i, ps := range list {
		v.Servers[i] = ProjectServerView{Server: view(ps.Server), Roles: ps.Roles}
	}
	v.Available = make([]ServerView, len(all))
	for i, r := range all {
		v.Available[i] = view(r)
	}
	v.Roles = make([]GrantableRoleView, len(roles))
	for i, r := range roles {
		v.Roles[i] = GrantableRoleView{Role: r.Role, Title: r.Title, Tier: r.Tier, Grantable: true}
	}
	return v, nil
}

func (s *Server) getProjectServers(ctx context.Context, in *projectIDInput) (*projectServersOutput, error) {
	p, err := requireUser(ctx)
	if err != nil {
		return nil, err
	}
	if _, err := s.store.ProjectOf(ctx, p.User.ID, in.PID); err != nil {
		return nil, storeErr(err, "没有这个项目")
	}
	v, err := s.projectServersView(ctx, p.User.ID, in.PID)
	return &projectServersOutput{Body: v}, err
}

func (s *Server) setProjectServers(ctx context.Context, in *setProjectServersInput) (*projectServersOutput, error) {
	p, err := requireUser(ctx)
	if err != nil {
		return nil, err
	}
	if _, err := s.store.ProjectOf(ctx, p.User.ID, in.PID); err != nil {
		return nil, storeErr(err, "没有这个项目")
	}
	list := make([]store.ProjectServerSetting, 0, len(in.Body.Servers))
	seen := map[string]bool{}
	for _, ps := range in.Body.Servers {
		if seen[ps.ServerID] {
			return nil, invalid([]FieldError{{Path: "body.servers", Message: "同一台服务器出现了两次"}}, "同一台服务器出现了两次")
		}
		seen[ps.ServerID] = true
		list = append(list, store.ProjectServerSetting{ServerID: ps.ServerID, Roles: ps.Roles})
	}
	before, err := s.store.ProjectServers(ctx, p.User.ID, in.PID)
	if err != nil {
		return nil, err
	}
	revoked, err := s.store.SetProjectServers(ctx, p.User.ID, in.PID, list)
	switch {
	case errors.Is(err, store.ErrRoleNotGrantable):
		return nil, failErr(http.StatusUnprocessableEntity, "role_not_grantable", err)
	case errors.Is(err, store.ErrNotFound):
		return nil, fail(http.StatusNotFound, "not_found", "没有这台服务器")
	case err != nil:
		return nil, err
	}
	s.certsRevoked(ctx, revoked)
	v, err := s.projectServersView(ctx, p.User.ID, in.PID)
	if err != nil {
		return nil, err
	}
	if !sameProjectServers(before, v.Servers) {
		s.ssh.ServersChanged(ctx, p.User.ID, []string{in.PID})
		grants := map[string][]string{}
		for _, ps := range v.Servers {
			grants[ps.Server.Name] = ps.Roles
		}
		s.audit(ctx, p.User.ID, "project_servers_set", "project", in.PID, map[string]any{"grants": grants})
	}
	return &projectServersOutput{Body: v}, nil
}

func sameProjectServers(a []store.ProjectServer, b []ProjectServerView) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i].Server.ID != b[i].Server.ID || a[i].Server.Name != b[i].Server.Name || !slices.Equal(a[i].Roles, b[i].Roles) {
			return false
		}
	}
	return true
}

// ---- audit -------------------------------------------------------------------------------

// SshAuditPage is a page of api.md SshAuditView rows, newest first.
type SshAuditPage struct {
	Items      []store.SSHAudit `json:"items"`
	NextCursor *string          `json:"next_cursor" nullable:"true"`
}

type sshAuditOutput struct{ Body SshAuditPage }

type serverAuditInput struct {
	ID       string `path:"id" maxLength:"64"`
	Kind     string `query:"kind" maxLength:"32" doc:"connect, disconnect, exec, shell, subsystem, forward, denied, auth_fail, host_key_mismatch or test"`
	Employee string `query:"employee" maxLength:"100" doc:"Employee name (dev-1); user for the user's test connections"`
	Cursor   string `query:"cursor" maxLength:"100"`
	Limit    int    `query:"limit" minimum:"0" maximum:"200"`
}

type projectAuditInput struct {
	PID      string `path:"pid" maxLength:"64"`
	ServerID string `query:"server_id" maxLength:"64"`
	ThreadID string `query:"thread_id" maxLength:"64"`
	Kind     string `query:"kind" maxLength:"32" doc:"connect, disconnect, exec, shell, subsystem, forward, denied, auth_fail, host_key_mismatch or test"`
	Employee string `query:"employee" maxLength:"100" doc:"Employee name (dev-1); user for the user's test connections"`
	Cursor   string `query:"cursor" maxLength:"100"`
	Limit    int    `query:"limit" minimum:"0" maximum:"200"`
}

func (s *Server) auditPage(ctx context.Context, f store.SSHAuditFilter) (*sshAuditOutput, error) {
	rows, next, err := s.store.SSHAuditPage(ctx, f)
	if errors.Is(err, store.ErrBadCursor) {
		return nil, fail(http.StatusBadRequest, "bad_cursor", "cursor 不正确")
	}
	if err != nil {
		return nil, err
	}
	page := SshAuditPage{Items: rows}
	if next != "" {
		page.NextCursor = &next
	}
	return &sshAuditOutput{Body: page}, nil
}

func (s *Server) serverAudit(ctx context.Context, in *serverAuditInput) (*sshAuditOutput, error) {
	p, err := requireUser(ctx)
	if err != nil {
		return nil, err
	}
	if _, err := s.store.RemoteServer(ctx, p.User.ID, in.ID); err != nil {
		return nil, serverStoreErr(err)
	}
	return s.auditPage(ctx, store.SSHAuditFilter{UserID: p.User.ID, ServerID: in.ID, Kind: in.Kind, Employee: in.Employee,
		Cursor: in.Cursor, Limit: in.Limit})
}

func (s *Server) projectServerAudit(ctx context.Context, in *projectAuditInput) (*sshAuditOutput, error) {
	p, err := requireUser(ctx)
	if err != nil {
		return nil, err
	}
	if _, err := s.store.ProjectOf(ctx, p.User.ID, in.PID); err != nil {
		return nil, storeErr(err, "没有这个项目")
	}
	return s.auditPage(ctx, store.SSHAuditFilter{UserID: p.User.ID, ProjectID: in.PID, ServerID: in.ServerID, ThreadID: in.ThreadID,
		Kind: in.Kind, Employee: in.Employee, Cursor: in.Cursor, Limit: in.Limit})
}
