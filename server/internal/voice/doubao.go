package voice

// Doubao (Volcengine) streaming speech recognition, the realtime dictation endpoint
// (bigmodel_async, doubao_proto.go for the wire format). The new console's API key goes in
// X-Api-Key; the model is the resource id (X-Api-Resource-Id). Audio is 16 kHz only, so the relay
// resamples the browser's 24 kHz.
//
// Doubao has its own VAD (definite utterances) but nothing like OpenAI's commit: a session only
// finalizes when it gets the last audio packet. So the browser's commit (sent after a pause and
// when recording stops) finishes the current session, waits for its final transcript, and the
// next audio opens a new session. That keeps the browser protocol unchanged: client_commits is
// true and every commit is answered (by a first completed of some item).

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/coder/websocket"
	"github.com/touwaeriol/agent-teams/server/internal/msg"
)

// DoubaoURL is the realtime dictation endpoint (tests point it at a fake).
var DoubaoURL = "wss://openspeech.bytedance.com/api/v3/sauc/bigmodel_async"

const (
	doubaoName = "豆包"
	// doubaoChunk is 100 ms of 16 kHz PCM16: audio is sent in packets of at least this.
	doubaoChunk = 3200
	// doubaoFinish bounds waiting for a session's final transcript after its last packet.
	doubaoFinish = 8 * time.Second
)

type doubao struct{}

func (doubao) Info() TypeInfo {
	return TypeInfo{Type: "doubao", Name: "豆包（火山引擎）", DefaultModel: "volc.seedasr.sauc.duration",
		Models: []Model{
			{ID: "volc.seedasr.sauc.duration", Name: "Seed-ASR 2.0 小时版"}, {ID: "volc.seedasr.sauc.concurrent", Name: "Seed-ASR 2.0 并发版"},
			{ID: "volc.bigasr.sauc.duration", Name: "大模型 1.0 小时版"}, {ID: "volc.bigasr.sauc.concurrent", Name: "大模型 1.0 并发版"},
		},
		Transports: []string{TransportRelay},
	}
}

func (doubao) Normalize(ch *Channel) error {
	ch.BaseURL, ch.NoiseReduction, ch.Delay, ch.Transport = "", "", "", TransportRelay
	return nil
}

// Test opens a session and finishes it with 100 ms of silence: a final response passes.
func (doubao) Test(ctx context.Context, _ *http.Client, _ Channel, key, model string) error {
	conn, _, err := dialDoubao(ctx, key, model)
	if err != nil {
		return err
	}
	defer conn.CloseNow()
	if err := helloDoubao(ctx, conn, "agent-teams-test", key); err != nil {
		return err
	}
	if err := conn.Write(ctx, websocket.MessageBinary, doubaoAudio(make([]byte, doubaoChunk), true)); err != nil {
		return &Error{Service: doubaoName, Message: err.Error()}
	}
	for {
		f, err := readDoubao(ctx, conn, key)
		if err != nil {
			return err
		}
		if f.last() {
			return nil
		}
	}
}

func (doubao) Open(ctx context.Context, _ Channel, key string, r Request) (Upstream, error) {
	conn, logid, err := dialDoubao(ctx, key, r.Model)
	if err != nil {
		return nil, err
	}
	uid := r.SafetyID
	if uid == "" {
		uid = "agent-teams"
	}
	return &doubaoUpstream{key: key, model: r.Model, uid: uid, first: conn, logid: logid,
		events: make(chan dbEvent, 64), closed: make(chan struct{})}, nil
}

func newUUID() string {
	var b [16]byte
	_, _ = rand.Read(b[:])
	b[6], b[8] = b[6]&0x0f|0x40, b[8]&0x3f|0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:])
}

// dialDoubao opens the WebSocket; it returns Doubao's log id (X-Tt-Logid) for the logs.
func dialDoubao(ctx context.Context, key, model string) (*websocket.Conn, string, error) {
	h := http.Header{"X-Api-Key": {key}, "X-Api-Resource-Id": {model}, "X-Api-Connect-Id": {newUUID()}}
	conn, res, err := websocket.Dial(ctx, DoubaoURL, &websocket.DialOptions{HTTPHeader: h})
	if err == nil {
		conn.SetReadLimit(1 << 20)
		return conn, res.Header.Get("X-Tt-Logid"), nil
	}
	if res == nil || res.StatusCode == http.StatusSwitchingProtocols {
		return nil, "", &Error{Service: doubaoName, Message: redact(err.Error(), key)}
	}
	var body struct {
		Error string `json:"error"`
	}
	_ = json.Unmarshal(readBody(res), &body)
	e := &Error{Service: doubaoName, Status: res.StatusCode, Message: redact(truncate(body.Error, 300), key)}
	if res.StatusCode == http.StatusForbidden && strings.Contains(body.Error, "not granted") {
		e.Kind = KindNotGranted
	}
	return nil, "", e
}

// helloDoubao sends the full client request and waits for the first response.
func helloDoubao(ctx context.Context, conn *websocket.Conn, uid, key string) error {
	if err := conn.Write(ctx, websocket.MessageBinary, doubaoHello(uid)); err != nil {
		return &Error{Service: doubaoName, Message: err.Error()}
	}
	_, err := readDoubao(ctx, conn, key)
	return err
}

// readDoubao reads the next response; error packets come back as *Error.
func readDoubao(ctx context.Context, conn *websocket.Conn, key string) (dbFrame, error) {
	for {
		typ, raw, err := conn.Read(ctx)
		if err != nil {
			return dbFrame{}, err
		}
		if typ != websocket.MessageBinary {
			continue
		}
		f, err := decodeDoubao(raw)
		if err != nil {
			return dbFrame{}, &Error{Service: doubaoName, Code: "bad_frame", Message: err.Error()}
		}
		switch f.Type {
		case dbError:
			return f, doubaoError(f.Code, string(f.Payload), key)
		case dbResponse:
			return f, nil
		}
	}
}

type dbEvent struct {
	raw []byte
	err error
}

// doubaoUpstream relays one recording as a series of Doubao sessions (one per commit).
type doubaoUpstream struct {
	key, model, uid string
	first           *websocket.Conn // dialed by Open, started by Start
	logid           string
	events          chan dbEvent
	closed          chan struct{}
	closeOnce       sync.Once

	// Audio and Commit run on one goroutine; mu guards cur against Close.
	mu       sync.Mutex
	cur      *dbSession
	sessions int
	rs       resampler
	buf      []byte // 16 kHz audio not sent yet
}

type dbSession struct {
	conn *websocket.Conn
	tr   translator
	acks atomic.Int32 // tr.firstAcks, readable while the session runs
	done chan struct{}
}

func (u *doubaoUpstream) Start(ctx context.Context) (string, error) {
	u.mu.Lock()
	conn := u.first
	u.first = nil
	u.mu.Unlock()
	if conn == nil {
		return u.logid, errUpstreamClosed
	}
	if err := u.begin(ctx, conn); err != nil {
		return u.logid, err
	}
	return u.logid, nil
}

func (u *doubaoUpstream) ClientCommits() bool { return true }

// begin starts a session on a dialed connection and reads its responses in the background.
func (u *doubaoUpstream) begin(ctx context.Context, conn *websocket.Conn) error {
	if err := helloDoubao(ctx, conn, u.uid, u.key); err != nil {
		conn.CloseNow()
		return fatalOf(err)
	}
	u.mu.Lock()
	defer u.mu.Unlock()
	select {
	case <-u.closed:
		conn.CloseNow()
		return &Fatal{Code: "voice_closed", Text: msg.T("录音已结束")}
	default:
	}
	u.sessions++
	s := &dbSession{conn: conn, tr: translator{prefix: "doubao" + itoa(uint32(u.sessions))}, done: make(chan struct{})}
	u.cur = s
	go u.read(s)
	return nil
}

// session is the running session, or a new one.
func (u *doubaoUpstream) session(ctx context.Context) (*dbSession, error) {
	u.mu.Lock()
	s := u.cur
	u.mu.Unlock()
	if s != nil {
		return s, nil
	}
	conn, _, err := dialDoubao(ctx, u.key, u.model)
	if err != nil {
		return nil, fatalOf(err)
	}
	if err := u.begin(ctx, conn); err != nil {
		return nil, err
	}
	u.mu.Lock()
	defer u.mu.Unlock()
	return u.cur, nil
}

func (u *doubaoUpstream) Audio(ctx context.Context, pcm []byte) error {
	u.buf = append(u.buf, u.rs.push(pcm)...)
	if len(u.buf) < doubaoChunk {
		return nil
	}
	s, err := u.session(ctx)
	if err != nil {
		return err
	}
	err = s.conn.Write(ctx, websocket.MessageBinary, doubaoAudio(u.buf, false))
	u.buf = u.buf[:0]
	return err
}

// Commit finishes the current session: the last packet, then its final transcript. The browser
// counts each commit as answered by the first completed of some item; a commit that brings none
// (nothing recorded since, or every item was already completed) is answered like OpenAI's empty
// commit, an input_audio_buffer_commit_empty error the composer takes silently — otherwise
// stopping would wait out its 4 s for an answer that never comes.
func (u *doubaoUpstream) Commit(ctx context.Context) error {
	u.mu.Lock()
	idle := u.cur == nil && len(u.buf) == 0
	u.mu.Unlock()
	if idle {
		return u.emit(emptyCommitEvent())
	}
	s, err := u.session(ctx)
	if err != nil {
		return err
	}
	defer func() { // the next audio opens a new session; until then Close still reaches this one
		u.mu.Lock()
		u.cur = nil
		u.mu.Unlock()
	}()
	before := s.acks.Load()
	err = s.conn.Write(ctx, websocket.MessageBinary, doubaoAudio(u.buf, true))
	u.buf = u.buf[:0]
	if err != nil {
		return err
	}
	wait := time.NewTimer(doubaoFinish)
	defer wait.Stop()
	select {
	case <-s.done:
	case <-ctx.Done():
		return ctx.Err()
	case <-u.closed:
		return errUpstreamClosed
	case <-wait.C:
		s.conn.CloseNow()
		return &Fatal{Code: "voice_timeout", Text: msg.T("豆包 {n} 秒内没有返回识别结果", "n", int(doubaoFinish.Seconds()))}
	}
	if s.acks.Load() == before {
		return u.emit(emptyCommitEvent())
	}
	return nil
}

// read turns one session's responses into browser events until its final response.
func (u *doubaoUpstream) read(s *dbSession) {
	defer close(s.done)
	defer s.conn.CloseNow()
	for {
		f, err := readDoubao(context.Background(), s.conn, u.key)
		if e, ok := err.(*Error); ok && e.Code == itoa(dbEmptyAudio) {
			f, err = dbFrame{Flags: dbFlagLast}, nil // finished without audio
		}
		if err != nil {
			_ = u.emitErr(fatalOf(err))
			return
		}
		var res dbResult
		_ = json.Unmarshal(f.Payload, &res)
		for _, ev := range s.tr.update(res, f.last()) {
			s.acks.Store(int32(s.tr.firstAcks))
			if u.emit(ev) != nil {
				return
			}
		}
		if f.last() {
			return
		}
	}
}

func emptyCommitEvent() []byte {
	b, _ := json.Marshal(map[string]any{"type": "error", "error": map[string]string{"code": "input_audio_buffer_commit_empty", "message": "nothing new since the last commit"}})
	return b
}

var errUpstreamClosed = &Fatal{Code: "voice_upstream_closed", Text: msg.T("和语音服务的连接断开了")}

func (u *doubaoUpstream) emit(raw []byte) error { return u.push(dbEvent{raw: raw}) }

func (u *doubaoUpstream) emitErr(err error) error { return u.push(dbEvent{err: err}) }

func (u *doubaoUpstream) push(ev dbEvent) error {
	select {
	case u.events <- ev:
		return nil
	case <-u.closed:
		return errUpstreamClosed
	}
}

func (u *doubaoUpstream) Next(ctx context.Context) ([]byte, error) {
	select {
	case ev := <-u.events:
		return ev.raw, ev.err
	case <-u.closed:
		return nil, errUpstreamClosed
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

func (u *doubaoUpstream) Close() {
	u.closeOnce.Do(func() { close(u.closed) })
	u.mu.Lock()
	defer u.mu.Unlock()
	if u.first != nil {
		u.first.CloseNow()
	}
	if u.cur != nil {
		u.cur.conn.CloseNow()
	}
}

// fatalOf turns a provider error into what the browser is told; other errors (a dropped
// connection, a deadline) stay as they are.
func fatalOf(err error) error {
	switch e := err.(type) {
	case *Error:
		return e.Fatal()
	case *Fatal:
		return e
	}
	return err
}
