package nodegw

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/jackc/pgx/v5/pgconn"

	protocol "github.com/touwaeriol/agent-teams/protocol"
	"github.com/touwaeriol/agent-teams/server/internal/core"
	"github.com/touwaeriol/agent-teams/server/internal/store"
	"github.com/touwaeriol/agent-teams/server/internal/testdb"
)

// bodyHandler records the bodies it is given and answers err.
type bodyHandler struct {
	failingHandler
	bodies []any
}

func (h *bodyHandler) Handle(_ context.Context, _ store.Node, _ string, body any) error {
	h.bodies = append(h.bodies, body)
	return h.err
}

// wsPair returns the server end of a websocket connection and its client end.
func wsPair(t *testing.T) (*websocket.Conn, *websocket.Conn) {
	t.Helper()
	accepted := make(chan *websocket.Conn, 1)
	done := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		accepted <- c
		<-done
	}))
	t.Cleanup(srv.Close)
	t.Cleanup(func() { close(done) })
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	client, _, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(srv.URL, "http"), nil)
	if err != nil {
		t.Fatal(err)
	}
	return <-accepted, client
}

// TestReliableMessageErrors: node text is cleaned of NUL before the handler sees it; a reliable
// message whose handler fails with an error replaying cannot fix (bad data, SQLSTATE 22/23/42) is
// acknowledged and skipped instead of closing the link; a transient one still closes it for replay.
func TestReliableMessageErrors(t *testing.T) {
	ctx := context.Background()
	url := testdb.Migrated(t)
	pool, err := store.OpenPool(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	testdb.Exec(t, url, `INSERT INTO at_users (id, email, password_hash) VALUES ('u1', 'a@example.com', 'x');
INSERT INTO at_nodes (id, user_id, name, token_hash) VALUES ('n1', 'u1', 'one', 'h1');`)
	h := &bodyHandler{}
	g := &Gateway{core: core.New(pool, nil), handler: h, log: slog.New(slog.NewTextHandler(io.Discard, nil))}
	server, client := wsPair(t)
	l := newLink(g, server, store.Node{ID: "n1", UserID: "u1"}, nil, 0)
	t.Cleanup(l.stop)
	ackSeq := func() (seq int64) {
		if err := pool.Gorm(ctx).Raw(`SELECT ack_seq FROM at_nodes WHERE id = 'n1'`).Scan(&seq).Error; err != nil {
			t.Fatal(err)
		}
		return seq
	}
	send := func(seq int, handlerErr error) error {
		h.err = handlerErr
		env, err := protocol.NewEnvelope(protocol.TypeNodeUpgradeResult, "n_e", seq, protocol.NodeUpgradeResult{Error: ptr("bad\x00output")})
		if err != nil {
			t.Fatal(err)
		}
		frame, _ := json.Marshal(env)
		return l.handleFrame(ctx, frame)
	}
	readAck := func(want int) {
		rctx, cancel := context.WithTimeout(ctx, 5*time.Second)
		defer cancel()
		_, raw, err := client.Read(rctx)
		if err != nil {
			t.Fatal(err)
		}
		env, body, err := protocol.Decode(raw)
		if err != nil || env.Type != protocol.TypeAck || body.(*protocol.Ack).Seq != want {
			t.Fatalf("want ack %d, got %s %v", want, raw, err)
		}
	}

	if err := send(1, nil); err != nil || ackSeq() != 1 {
		t.Fatalf("clean message: %v, ack_seq %d", err, ackSeq())
	}
	readAck(1)
	if got := *h.bodies[0].(*protocol.NodeUpgradeResult).Error; got != "badoutput" {
		t.Fatalf("handler saw %q", got)
	}
	nul := errors.Join(errors.New("session event"), &pgconn.PgError{Code: "22021", Message: "invalid byte sequence"})
	if err := send(2, nul); err != nil || ackSeq() != 2 {
		t.Fatalf("permanent error: %v, ack_seq %d", err, ackSeq())
	}
	readAck(2)
	if err := send(3, &pgconn.PgError{Code: "23503"}); err != nil || ackSeq() != 3 {
		t.Fatalf("constraint error: %v, ack_seq %d", err, ackSeq())
	}
	readAck(3)
	down := &pgconn.PgError{Code: "08006", Message: "connection failure"}
	if err := send(4, down); !errors.Is(err, down) || ackSeq() != 3 {
		t.Fatalf("transient error: %v, ack_seq %d", err, ackSeq())
	}
	if err := send(4, context.DeadlineExceeded); !errors.Is(err, context.DeadlineExceeded) || ackSeq() != 3 {
		t.Fatalf("timeout: %v, ack_seq %d", err, ackSeq())
	}
}
