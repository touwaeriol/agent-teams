package nodegw

import (
	"context"
	"io"
	"log/slog"
	"testing"

	protocol "github.com/touwaeriol/agent-teams/protocol"
	"github.com/touwaeriol/agent-teams/server/internal/core"
	"github.com/touwaeriol/agent-teams/server/internal/store"
	"github.com/touwaeriol/agent-teams/server/internal/testdb"
)

type rejecter struct {
	failingHandler
	got []Rejection
}

func (r *rejecter) CommandRejected(_ context.Context, _ store.Node, rej Rejection) error {
	r.got = append(r.got, rej)
	return nil
}

// TestCommandRejected: an error frame whose ref_id is the envelope id of one of this node's
// commands marks that command failed and reaches the Rejecter with the command's session and
// generation; a ref_id of another node's command, an unknown one or none is left alone.
func TestCommandRejected(t *testing.T) {
	ctx := context.Background()
	url := testdb.Migrated(t)
	pool, err := store.OpenPool(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	testdb.Exec(t, url, `INSERT INTO at_users (id, email, password_hash) VALUES ('u1', 'a@example.com', 'x');
INSERT INTO at_nodes (id, user_id, name, token_hash) VALUES ('n1', 'u1', 'one', 'h1'), ('n2', 'u1', 'two', 'h2');
INSERT INTO at_node_commands (node_id, seq, type, idem_key, env_id, body, status, session_id, open_gen, expires_at) VALUES
  ('n1', 1, 'session.open', 'session.open:s_1:2', 'c_open', '{}', 'acked', 's_1', 2, now() + interval '1 hour'),
  ('n2', 1, 'session.open', 'session.open:s_2:1', 'c_other', '{}', 'acked', 's_2', 1, now() + interval '1 hour');`)
	h := &rejecter{}
	g := &Gateway{core: core.New(pool, nil), handler: h, log: slog.New(slog.NewTextHandler(io.Discard, nil))}
	node := store.Node{ID: "n1"}
	msg := "node is draining"
	for _, ref := range []*string{nil, ptr("c_nope"), ptr("c_other"), ptr("c_open")} {
		if err := g.commandRejected(ctx, node, &protocol.ProtocolError{Code: protocol.ProtocolErrorCodeBusy, RefID: ref, Message: &msg}); err != nil {
			t.Fatal(err)
		}
	}
	want := Rejection{Type: protocol.TypeSessionOpen, SessionID: "s_1", OpenGen: 2, Code: "busy", Message: msg}
	if len(h.got) != 1 || h.got[0] != want {
		t.Fatalf("rejections %+v", h.got)
	}
	var mine, other string
	_ = pool.Gorm(ctx).Raw(`SELECT status FROM at_node_commands WHERE env_id = 'c_open'`).Scan(&mine).Error
	_ = pool.Gorm(ctx).Raw(`SELECT status FROM at_node_commands WHERE env_id = 'c_other'`).Scan(&other).Error
	if mine != "failed" || other != "acked" {
		t.Fatalf("statuses %q %q", mine, other)
	}
}
