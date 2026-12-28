package sshgw

import (
	"context"
	"errors"
	"io"
	"net"
	"strconv"

	"golang.org/x/crypto/ssh"
)

// TCP forwards (remote-servers.md §5.10): a session's direct-tcpip channel (ssh -J, -W, -L) is opened
// again on the target as it came, so the target's sshd resolves and connects to the destination under
// its own rules (AllowTcpForwarding, PermitOpen). The gateway never dials the destination itself: a
// forward reaches what the target reaches, not the console's network.

// forwardDest is the host:port a direct-tcpip request asks for (RFC 4254 §7.2).
func forwardDest(extra []byte) (string, error) {
	var m struct {
		Host       string
		Port       uint32
		OriginHost string
		OriginPort uint32
	}
	if err := ssh.Unmarshal(extra, &m); err != nil {
		return "", err
	}
	if m.Host == "" || m.Port == 0 || m.Port > 65535 {
		return "", errors.New("no destination")
	}
	return net.JoinHostPort(m.Host, strconv.Itoa(int(m.Port))), nil
}

// openForward opens the forward on the target and bridges it until it ends; what the target answers
// when it refuses goes back to the client.
func (c *conn) openForward(ctx context.Context, ch *channel, nch ssh.NewChannel, b *ssh.Client) {
	c.auditStart(ctx, ch)
	bch, breqs, err := b.OpenChannel("direct-tcpip", nch.ExtraData())
	if err != nil {
		reason, text := ssh.ConnectionFailed, "the connection to the target was lost"
		var refused *ssh.OpenChannelError
		if errors.As(err, &refused) {
			reason, text = refused.Reason, refused.Message
		}
		c.forwardFailed(ctx, ch, text)
		_ = nch.Reject(reason, "agent-teams: "+c.server.Name+": "+text)
		return
	}
	fch, freqs, err := nch.Accept()
	if err != nil {
		_ = bch.Close()
		c.forwardFailed(ctx, ch, "the client went away")
		return
	}
	ch.f = fch
	c.bridgeForward(ch, freqs, bch, breqs)
	c.channelDone(ctx, ch)
}

// forwardFailed records a forward that never opened.
func (c *conn) forwardFailed(ctx context.Context, ch *channel, why string) {
	ch.mu.Lock()
	ch.failure = Redact(why, c.secretsCopy()...)
	ch.mu.Unlock()
	c.channelDone(ctx, ch)
}

// bridgeForward copies both ways. The end of one direction is passed on alone (half close), and the
// forward ends when both ended or either side closed the channel; what the closing side had sent
// before is still delivered. A peer that stops reading holds it until the connection is cut (idle).
func (c *conn) bridgeForward(ch *channel, freqs <-chan *ssh.Request, b ssh.Channel, breqs <-chan *ssh.Request) {
	f := ch.f
	c.addChan(ch)
	defer c.removeChan(ch)
	background := func(run func()) <-chan struct{} {
		done := make(chan struct{})
		go func() {
			defer close(done)
			run()
		}()
		return done
	}
	in := background(func() {
		_, _ = io.Copy(b, counter{f, &ch.in, &c.in, &c.last})
		_ = b.CloseWrite()
	})
	out := background(func() {
		_, _ = io.Copy(f, counter{b, &ch.out, &c.out, &c.last})
		_ = f.CloseWrite()
	})
	nodeClosed := background(func() { ssh.DiscardRequests(freqs) })
	targetClosed := background(func() { ssh.DiscardRequests(breqs) })
	select {
	case <-in:
		waitAny(out, nodeClosed)
	case <-out:
		waitAny(in, targetClosed)
	case <-nodeClosed:
		waitAny(in, targetClosed)
	case <-targetClosed:
		waitAny(out, nodeClosed)
	}
	_ = f.Close()
	_ = b.Close()
	<-in
	<-out
}

func waitAny(a, b <-chan struct{}) {
	select {
	case <-a:
	case <-b:
	}
}
