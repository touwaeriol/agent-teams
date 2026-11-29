package toolsvc

import (
	"context"
	"fmt"
	"strings"
	"time"

	protocol "github.com/touwaeriol/agent-teams/protocol"
	"github.com/touwaeriol/agent-teams/server/internal/core"
	"github.com/touwaeriol/agent-teams/server/internal/servergit"
)

// ServerGit installs repository credentials on remote servers (server_git_access; servergit.Service).
type ServerGit interface {
	Plan(ctx context.Context, r servergit.Request) (servergit.Plan, error)
	Grant(ctx context.Context, r servergit.Request) (servergit.Grant, error)
}

// The options of the card that asks the user before a standalone repository's own credential goes
// to a server; only the user's "allow" installs it.
const (
	serverGitAllow = "允许"
	serverGitDeny  = "拒绝"
	serverGitKey   = "server_git" // question detail: the request waiting for the user's answer
)

// serverGitAccess: a GitHub App repository is installed after the call is recorded (network work,
// in Later); a standalone repository first asks the user with a blocking card (answered in
// serverGitAnswered).
func (s *Service) serverGitAccess(ctx context.Context, tx *core.Tx, c *call) (Result, error) {
	var in protocol.ServerGitAccessInput
	if err := c.decode(&in); err != nil {
		return Result{}, err
	}
	if s.ServerGit == nil {
		return failText("installing repository credentials on servers is not available on this platform"), nil
	}
	req := servergit.Request{SessionID: c.sc.Session.ID, Server: in.Server, Repo: deref(in.Repo), Write: in.Write != nil && *in.Write}
	if in.Minutes != nil {
		req.TTL = time.Duration(*in.Minutes) * time.Minute
	}
	plan, err := s.ServerGit.Plan(ctx, req)
	if err != nil {
		return failure(err), nil
	}
	if !plan.Confirm {
		return Result{Later: s.grantLater(req)}, nil
	}
	minutes := int(req.TTL / time.Minute)
	if minutes == 0 {
		minutes = int(servergit.MaxTTL / time.Minute)
	}
	kind := map[bool]string{true: "SSH 私钥", false: "访问凭据（用户名和令牌/密码）"}[plan.Repo.Transport == "ssh"]
	text := fmt.Sprintf("%s 想把私有仓库 %s 的%s装到服务器 %s 上，用 %d 分钟。这个凭据长期有效：装上后服务器上的 root 和同一用户的进程都能读到，到期只会删除文件，没法撤销已经被读走的凭据。允许吗？",
		c.emp().Name, plan.Repo.Slug, kind, plan.Server, minutes)
	detail := map[string]any{serverGitKey: map[string]any{"server": req.Server, "repo": plan.Repo.Slug, "write": req.Write, "minutes": minutes}}
	q, err := s.ask(ctx, tx, c, "user", askSpec{text: text, options: []string{serverGitAllow, serverGitDeny}, detail: detail, blocking: true})
	if err != nil {
		return Result{}, err
	}
	if err := s.refreshThread(ctx, tx, q.ThreadID); err != nil {
		return Result{}, err
	}
	return Result{Wait: true}, s.notice(ctx, tx, c, q)
}

func (s *Service) grantLater(req servergit.Request) func(ctx context.Context) Result {
	return func(ctx context.Context) Result {
		g, err := s.ServerGit.Grant(ctx, req)
		if err != nil {
			return failure(err)
		}
		mode := "read-only"
		switch {
		case g.Standalone:
			mode = "the repository's own credential (with whatever rights the user gave it)"
		case g.Write:
			mode = "read and push"
		}
		out := protocol.ServerGitAccessResult{Server: g.Server, Repo: g.Repo, Write: g.Write, ExpiresAt: g.ExpiresAt, CloneURL: g.CloneURL}
		return okJSON(fmt.Sprintf("git on %s now has access to %s (%s) until %s UTC; use %s there (no credential needed).",
			g.Server, g.Repo, mode, g.ExpiresAt.Format("15:04"), g.CloneURL), out)
	}
}

// serverGitRequest is the request a server_git card waits on (nil for any other card).
func serverGitRequest(q core.Question) *servergit.Request {
	d, ok := q.Detail[serverGitKey].(map[string]any)
	if !ok || q.SessionID == nil {
		return nil
	}
	r := &servergit.Request{SessionID: *q.SessionID, Confirmed: true}
	r.Server, _ = d["server"].(string)
	r.Repo, _ = d["repo"].(string)
	r.Write, _ = d["write"].(bool)
	if m, ok := d["minutes"].(float64); ok {
		r.TTL = time.Duration(m) * time.Minute
	}
	return r
}

// serverGitAllowed: only the user picking "allow" installs a standalone credential.
func serverGitAllowed(answer, by string) bool {
	return strings.TrimSpace(answer) == serverGitAllow && strings.HasPrefix(by, "user:")
}

// serverGitAnswered settles a server_git card's waiting call inside the answer's transaction: a
// refusal fails it now; a yes leaves it waiting for afterServerGit (the install is network work).
func (s *Service) serverGitAnswered(ctx context.Context, tx *core.Tx, q core.Question, answer, by string) error {
	if serverGitAllowed(answer, by) {
		return nil
	}
	return s.Complete(ctx, tx, *q.SessionID, *q.CallID, failText("the user did not allow installing the credential of this repository on the server (answer: %s)", answer))
}

// afterServerGit installs the credential once the user's yes is committed.
func (s *Service) afterServerGit(ctx context.Context, q core.Question, by string) {
	r := serverGitRequest(q)
	if r == nil || q.CallID == nil || q.Answer == nil || !serverGitAllowed(*q.Answer, by) {
		return
	}
	var call struct{ Status string }
	if err := toolCall(ctx, s.core.Pool, r.SessionID, *q.CallID).Select("status").Take(&call).Error; err != nil || call.Status != "waiting" {
		return // the asking call is gone (session reopened): install nothing nobody waits for
	}
	go s.runLater(context.WithoutCancel(ctx), r.SessionID, *q.CallID, s.grantLater(*r))
}
