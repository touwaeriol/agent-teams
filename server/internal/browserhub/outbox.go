package browserhub

import (
	"errors"
	"sync"

	"github.com/coder/websocket"

	"github.com/touwaeriol/agent-teams/server/internal/browsers"
)

// maxWaiting is how many bytes may wait for a client: one message of the largest size.
const maxWaiting = browsers.MaxMessage

var (
	errOutboxOver = errors.New("the connection takes no more")
	errOutboxFull = errors.New("the client does not take its data")
)

// outbox writes to a client at the client's pace while nobody waits for it: the reader of Chrome has
// to go on, or other sessions' new tabs would stay paused.
type outbox struct {
	ws   *websocket.Conn
	done chan struct{} // closed when run is over

	mu    sync.Mutex
	more  sync.Cond
	queue [][]byte
	size  int // bytes of queue and of what is being written
	over  bool
}

func newOutbox(ws *websocket.Conn) *outbox {
	o := &outbox{ws: ws, done: make(chan struct{})}
	o.more.L = &o.mu
	go o.run()
	return o
}

// put queues a message. A client that lets more than maxWaiting pile up is cut off.
func (o *outbox) put(raw []byte) error {
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.over {
		return errOutboxOver
	}
	if o.size > 0 && o.size+len(raw) > maxWaiting {
		o.end()
		o.queue = nil
		go func() { _ = o.ws.CloseNow() }()
		return errOutboxFull
	}
	o.queue = append(o.queue, raw)
	o.size += len(raw)
	o.more.Signal()
	return nil
}

// end is called under mu.
func (o *outbox) end() {
	o.over = true
	o.more.Signal()
}

// finish takes nothing more and waits until what is queued was written.
func (o *outbox) finish() {
	o.mu.Lock()
	o.end()
	o.mu.Unlock()
	<-o.done
}

func (o *outbox) run() {
	defer close(o.done)
	for {
		raw, ok := o.next()
		if !ok {
			return
		}
		if writeRaw(o.ws, raw) != nil {
			o.mu.Lock()
			o.end()
			o.queue = nil
			o.mu.Unlock()
			_ = o.ws.CloseNow()
			return
		}
		o.mu.Lock()
		o.size -= len(raw)
		o.mu.Unlock()
	}
}

func (o *outbox) next() ([]byte, bool) {
	o.mu.Lock()
	defer o.mu.Unlock()
	for len(o.queue) == 0 && !o.over {
		o.more.Wait()
	}
	if len(o.queue) == 0 {
		return nil, false
	}
	raw := o.queue[0]
	o.queue[0] = nil
	o.queue = o.queue[1:]
	return raw, true
}
