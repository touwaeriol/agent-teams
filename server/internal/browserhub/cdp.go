package browserhub

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"strconv"
	"sync"

	"github.com/coder/websocket"
)

// message is a CDP message in either direction.
type message struct {
	ID        int64           `json:"id,omitempty"`
	Method    string          `json:"method,omitempty"`
	Params    json.RawMessage `json:"params,omitempty"`
	Result    json.RawMessage `json:"result,omitempty"`
	Error     *cdpError       `json:"error,omitempty"`
	SessionID string          `json:"sessionId,omitempty"`
}

// cdpError is Chrome's refusal of a command.
type cdpError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

func (e *cdpError) Error() string { return "browser: " + e.Message }

// errGone: the CDP connection ended before the answer came.
var errGone = errors.New("the browser's connection ended")

// cdpClient is one CDP connection of the platform's own.
type cdpClient struct {
	ws   *websocket.Conn
	done chan struct{} // closed when the connection is over

	mu    sync.Mutex
	next  int64
	waits map[int64]chan message
}

func newCDPClient(ws *websocket.Conn) *cdpClient {
	return &cdpClient{ws: ws, done: make(chan struct{}), waits: map[int64]chan message{}}
}

// read hands every event to on, in order, until the connection ends. on must not wait for a command:
// its answer would come through here.
func (c *cdpClient) read(on func(message)) {
	defer close(c.done)
	defer c.ws.CloseNow()
	for {
		_, raw, err := c.ws.Read(context.Background())
		if err != nil {
			return
		}
		var m message
		if json.Unmarshal(raw, &m) != nil {
			continue
		}
		if m.Method != "" {
			on(m)
			continue
		}
		c.mu.Lock()
		w := c.waits[m.ID]
		delete(c.waits, m.ID)
		c.mu.Unlock()
		if w != nil {
			w <- m
		}
	}
}

func (c *cdpClient) close() { _ = c.ws.CloseNow() }

// post sends a command without waiting for its answer.
func (c *cdpClient) post(sessionID, method string, params any) {
	_, _ = c.send(sessionID, method, params, nil)
}

func (c *cdpClient) send(sessionID, method string, params any, wait chan message) (int64, error) {
	raw, err := json.Marshal(params)
	if err != nil {
		return 0, err
	}
	c.mu.Lock()
	c.next++
	id := c.next
	if wait != nil {
		c.waits[id] = wait
	}
	c.mu.Unlock()
	return id, writeMessage(c.ws, message{ID: id, Method: method, Params: raw, SessionID: sessionID})
}

// call sends a command and decodes its result into out (nil = ignored).
func (c *cdpClient) call(ctx context.Context, sessionID, method string, params, out any) error {
	wait := make(chan message, 1)
	id, err := c.send(sessionID, method, params, wait)
	defer func() {
		c.mu.Lock()
		delete(c.waits, id)
		c.mu.Unlock()
	}()
	if err != nil {
		return errGone
	}
	select {
	case m := <-wait:
		if m.Error != nil {
			return m.Error
		}
		if out == nil {
			return nil
		}
		return json.Unmarshal(m.Result, out)
	case <-c.done:
		return errGone
	case <-ctx.Done():
		return ctx.Err()
	}
}

func writeMessage(ws *websocket.Conn, m message) error {
	if m.Method != "" && (len(m.Params) == 0 || string(m.Params) == "null") {
		m.Params = json.RawMessage(`{}`)
	}
	raw, err := json.Marshal(m)
	if err != nil {
		return err
	}
	return writeRaw(ws, raw)
}

func writeRaw(ws *websocket.Conn, raw []byte) error {
	ctx, cancel := context.WithTimeout(context.Background(), writeTimeout)
	defer cancel()
	return ws.Write(ctx, websocket.MessageText, raw)
}

// answerID is the id of an answer read off its first bytes, so that megabytes of result need no
// parsing; ok is false for events and anything unusual, which are parsed as a whole.
func answerID(raw []byte) (int64, bool) {
	rest, ok := bytes.CutPrefix(raw, []byte(`{"id":`))
	if !ok {
		return 0, false
	}
	end := bytes.IndexByte(rest, ',')
	if end < 0 {
		return 0, false
	}
	id, err := strconv.ParseInt(string(rest[:end]), 10, 64)
	return id, err == nil
}
