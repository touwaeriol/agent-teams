// Package doubaotest is a fake Doubao streaming ASR endpoint (sauc v3 binary protocol) for tests.
package doubaotest

import (
	"bytes"
	"compress/gzip"
	"encoding/binary"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/coder/websocket"
)

// Fake answers like wss://openspeech.bytedance.com/api/v3/sauc/bigmodel_async. Each audio
// packet k (from 1) of a session gets a response whose one utterance is Partials[k-1] (the last
// partial once they run out), not definite; the last packet gets Final, definite, as the final
// response. HelloError answers the full request with that error code instead.
type Fake struct {
	Key        string
	Granted    []string // resource ids the key may use
	Partials   []string
	Final      string
	HelloError uint32

	mu       sync.Mutex
	sessions []*Session
}

// Session is what one connection received.
type Session struct {
	Headers http.Header
	Hello   map[string]any
	Audio   []byte // 16 kHz PCM16
	Packets int
	Last    bool
}

// Start serves the fake; its URL is what voice.DoubaoURL should point at.
func (f *Fake) Start(t *testing.T) string {
	srv := httptest.NewServer(http.HandlerFunc(f.serveHTTP))
	t.Cleanup(srv.Close)
	return "ws" + strings.TrimPrefix(srv.URL, "http") + "/api/v3/sauc/bigmodel_async"
}

// Sessions returns copies of the sessions so far.
func (f *Fake) Sessions() []Session {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := make([]Session, len(f.sessions))
	for i, s := range f.sessions {
		out[i] = *s
		out[i].Audio = slices.Clone(s.Audio)
	}
	return out
}

func (f *Fake) serveHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Header.Get("X-Api-Key") != f.Key {
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte(`{"error":"invalid api key"}`))
		return
	}
	if res := r.Header.Get("X-Api-Resource-Id"); !slices.Contains(f.Granted, res) {
		w.WriteHeader(http.StatusForbidden)
		_, _ = w.Write([]byte(`{"error":"[resource_id=` + res + `] requested resource not granted"}`))
		return
	}
	w.Header().Set("X-Tt-Logid", "logid-fake-1")
	c, err := websocket.Accept(w, r, nil)
	if err != nil {
		return
	}
	defer c.CloseNow()
	s := &Session{Headers: r.Header.Clone()}
	f.mu.Lock()
	f.sessions = append(f.sessions, s)
	f.mu.Unlock()
	f.serve(r, c, s)
}

func (f *Fake) serve(r *http.Request, c *websocket.Conn, s *Session) {
	ctx := r.Context()
	_, raw, err := c.Read(ctx)
	if err != nil {
		return
	}
	payload := clientPayload(raw)
	f.mu.Lock()
	_ = json.Unmarshal(payload, &s.Hello)
	f.mu.Unlock()
	if f.HelloError != 0 {
		_ = c.Write(ctx, websocket.MessageBinary, ErrorFrame(f.HelloError, "hello refused"))
		return
	}
	seq := int32(1)
	_ = c.Write(ctx, websocket.MessageBinary, Response(seq, false, nil))
	for {
		_, raw, err := c.Read(ctx)
		if err != nil {
			return
		}
		last := raw[1]&0x02 != 0
		f.mu.Lock()
		s.Audio = append(s.Audio, clientPayload(raw)...)
		s.Packets++
		s.Last = last
		k := s.Packets
		f.mu.Unlock()
		seq++
		if last {
			_ = c.Write(ctx, websocket.MessageBinary, Response(-seq, true, []Utterance{{Text: f.Final, Definite: true}}))
			_ = c.Close(websocket.StatusNormalClosure, "")
			return
		}
		if len(f.Partials) > 0 {
			text := f.Partials[min(k, len(f.Partials))-1]
			_ = c.Write(ctx, websocket.MessageBinary, Response(seq, false, []Utterance{{Text: text}}))
		}
	}
}

// Utterance is one sentence of a response.
type Utterance struct {
	Text     string `json:"text"`
	Definite bool   `json:"definite"`
}

// Response builds a server response (type 9, gzip JSON) with a sequence number; last marks the
// final one (flags 3, negative sequence).
func Response(seq int32, last bool, utts []Utterance) []byte {
	text := ""
	for _, u := range utts {
		text += u.Text
	}
	if utts == nil {
		utts = []Utterance{}
	}
	body, _ := json.Marshal(map[string]any{"audio_info": map[string]any{"duration": 100}, "result": map[string]any{"text": text, "utterances": utts}})
	flags := byte(1)
	if last {
		flags = 3
	}
	z := gz(body)
	out := []byte{0x11, 9<<4 | flags, 1<<4 | 1, 0}
	out = binary.BigEndian.AppendUint32(out, uint32(seq))
	out = binary.BigEndian.AppendUint32(out, uint32(len(z)))
	return append(out, z...)
}

// ErrorFrame builds a server error packet (type 15) with an uncompressed message.
func ErrorFrame(code uint32, message string) []byte {
	out := []byte{0x11, 15 << 4, 1 << 4, 0}
	out = binary.BigEndian.AppendUint32(out, code)
	out = binary.BigEndian.AppendUint32(out, uint32(len(message)))
	return append(out, message...)
}

func gz(b []byte) []byte {
	var z bytes.Buffer
	w := gzip.NewWriter(&z)
	_, _ = w.Write(b)
	_ = w.Close()
	return z.Bytes()
}

// clientPayload decodes a client message: 4-byte header, 4-byte size, gzip payload.
func clientPayload(raw []byte) []byte {
	if len(raw) < 8 {
		return nil
	}
	r, err := gzip.NewReader(bytes.NewReader(raw[8:]))
	if err != nil {
		return nil
	}
	b, _ := io.ReadAll(r)
	return b
}
