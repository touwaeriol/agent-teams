package voice

// Doubao (Volcengine) streaming ASR wire format, sauc v3 binary protocol:
//
//	header  [0x11, msgType<<4 | flags, serialization<<4 | compression, 0x00]
//	        msgType 1 full client request (JSON), 2 audio only, 9 server response, 15 server error
//	        flags 0 no sequence, 1 positive sequence, 2 last packet (no sequence), 3 last (negative sequence)
//	        serialization 0 raw, 1 JSON; compression 0 none, 1 gzip
//	then    [4-byte sequence when flags&1] 4-byte big-endian payload size, payload
//	error   header, 4-byte error code, 4-byte size, message
//
// The client sends everything gzip-compressed: one full request, then 16 kHz PCM16 audio packets,
// the last with flags 2. Responses carry the whole transcript so far:
// {"result":{"text":"…","utterances":[{"definite":true,"text":"…","start_time":…,"end_time":…}]}}.

import (
	"bytes"
	"compress/gzip"
	"encoding/binary"
	"encoding/json"
	"errors"
	"io"
	"strconv"
	"strings"
	"unicode"
)

// Message types and flags.
const (
	dbFullRequest byte = 1
	dbAudio       byte = 2
	dbResponse    byte = 9
	dbError       byte = 15

	dbFlagSeq  byte = 1
	dbFlagLast byte = 2

	dbRaw  byte = 0
	dbJSON byte = 1
	dbGzip byte = 1
)

// dbFrame is one decoded server message.
type dbFrame struct {
	Type    byte
	Flags   byte
	Seq     int32
	Code    uint32 // dbError only
	Payload []byte // decompressed
}

func (f dbFrame) last() bool { return f.Flags&dbFlagLast != 0 }

// encodeDoubao builds a client message with a gzip-compressed payload.
func encodeDoubao(typ, flags, ser byte, payload []byte) []byte {
	var z bytes.Buffer
	w := gzip.NewWriter(&z)
	_, _ = w.Write(payload)
	_ = w.Close()
	out := make([]byte, 8, 8+z.Len())
	out[0], out[1], out[2], out[3] = 0x11, typ<<4|flags, ser<<4|dbGzip, 0
	binary.BigEndian.PutUint32(out[4:8], uint32(z.Len()))
	return append(out, z.Bytes()...)
}

var errShortFrame = errors.New("doubao: short frame")

// decodeDoubao parses a server message.
func decodeDoubao(b []byte) (dbFrame, error) {
	if len(b) < 4 {
		return dbFrame{}, errShortFrame
	}
	hl := int(b[0]&0x0f) * 4
	if hl < 4 || len(b) < hl {
		return dbFrame{}, errShortFrame
	}
	f := dbFrame{Type: b[1] >> 4, Flags: b[1] & 0x0f}
	compressed := b[2]&0x0f == dbGzip
	p := b[hl:]
	take := func() (uint32, bool) {
		if len(p) < 4 {
			return 0, false
		}
		v := binary.BigEndian.Uint32(p[:4])
		p = p[4:]
		return v, true
	}
	ok := true
	switch {
	case f.Type == dbError:
		f.Code, ok = take()
	case f.Flags&dbFlagSeq != 0:
		var seq uint32
		seq, ok = take()
		f.Seq = int32(seq)
	}
	size, sizeOK := take()
	if !ok || !sizeOK || uint32(len(p)) < size {
		return dbFrame{}, errShortFrame
	}
	f.Payload = p[:size]
	if compressed && size > 0 {
		r, err := gzip.NewReader(bytes.NewReader(f.Payload))
		if err != nil {
			return dbFrame{}, err
		}
		if f.Payload, err = io.ReadAll(io.LimitReader(r, 4<<20)); err != nil {
			return dbFrame{}, err
		}
	}
	return f, nil
}

// doubaoHello is the full client request that opens a recognition session.
func doubaoHello(uid string) []byte {
	raw, _ := json.Marshal(map[string]any{
		"user":    map[string]any{"uid": uid},
		"audio":   map[string]any{"format": "pcm", "rate": 16000, "bits": 16, "channel": 1, "codec": "raw"},
		"request": map[string]any{"model_name": "bigmodel", "enable_itn": true, "enable_punc": true, "show_utterances": true, "result_type": "full"},
	})
	return encodeDoubao(dbFullRequest, 0, dbJSON, raw)
}

func doubaoAudio(pcm []byte, last bool) []byte {
	flags := byte(0)
	if last {
		flags = dbFlagLast
	}
	return encodeDoubao(dbAudio, flags, dbRaw, pcm)
}

// Doubao error codes.
const (
	dbBadParams   = 45000001
	dbEmptyAudio  = 45000002
	dbWaitTimeout = 45000081
	dbQuota       = 45000292
	dbBusy        = 55000031
)

// doubaoError describes a server error packet.
func doubaoError(code uint32, message, key string) *Error {
	e := &Error{Service: doubaoName, Code: itoa(code), Message: redact(truncate(message, 300), key)}
	switch code {
	case dbBadParams:
		e.Message = "请求参数无效"
	case dbEmptyAudio:
		e.Message = "没有收到音频"
	case dbWaitTimeout:
		e.Message = "等待音频超时"
	case dbQuota:
		e.Kind, e.Message = KindBusy, "调用配额或并发已用完"
	case dbBusy:
		e.Kind = KindBusy
	}
	return e
}

func itoa(n uint32) string { return strconv.FormatUint(uint64(n), 10) }

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return strings.ToValidUTF8(s[:n], "")
}

// resampler turns the browser's 24 kHz PCM16 into Doubao's 16 kHz: every 3 input samples become
// 2, the first sample and the midpoint of the next two (linear interpolation at 0 and 1.5).
// Samples that don't fill a group of 3 wait for the next frame.
type resampler struct{ carry []int16 }

func (r *resampler) push(pcm []byte) []byte {
	in := r.carry
	for i := 0; i+1 < len(pcm); i += 2 {
		in = append(in, int16(binary.LittleEndian.Uint16(pcm[i:])))
	}
	n := len(in) / 3 * 3
	out := make([]byte, 0, n/3*4)
	for i := 0; i < n; i += 3 {
		mid := int16((int32(in[i+1]) + int32(in[i+2])) / 2)
		out = binary.LittleEndian.AppendUint16(out, uint16(in[i]))
		out = binary.LittleEndian.AppendUint16(out, uint16(mid))
	}
	r.carry = append([]int16(nil), in[n:]...)
	return out
}

type dbUtterance struct {
	Text     string `json:"text"`
	Definite bool   `json:"definite"`
}

type dbResult struct {
	Result struct {
		Text       string        `json:"text"`
		Utterances []dbUtterance `json:"utterances"`
	} `json:"result"`
}

// translator turns Doubao's full-transcript responses into the browser's incremental events.
// Each utterance is an item (prefix_<index>). The browser appends deltas to an item and replaces
// it on completed, so: growing text sends the new suffix as a delta; a definite utterance (or
// any at the end of the session) sends completed with Doubao's full text; text Doubao rewrote
// sends completed at once (the browser keeps replacing an item on every completed, so later
// revisions still land). Partial text always ends in punctuation ("Shall." then "Shall I say
// that?"), so it is compared and sent without its trailing punctuation, which only the final
// text brings.
type translator struct {
	prefix string
	sent   []string
	done   []bool // definite: nothing more to send
	acked  []bool // a completed was sent (the browser counted the item as answered)
	// firstAcks counts items whose first completed was sent (Commit compares it).
	firstAcks int
}

func (t *translator) id(i int) string { return t.prefix + "_" + itoa(uint32(i)) }

func (t *translator) grow(n int) {
	for len(t.sent) < n {
		t.sent, t.done, t.acked = append(t.sent, ""), append(t.done, false), append(t.acked, false)
	}
}

// update returns the browser events for a response; last = the session's final response.
func (t *translator) update(r dbResult, last bool) [][]byte {
	utts := r.Result.Utterances
	if len(utts) == 0 && r.Result.Text != "" {
		utts = []dbUtterance{{Text: r.Result.Text}}
	}
	t.grow(len(utts))
	var out [][]byte
	for i, u := range utts {
		if ev := t.item(i, u.Text, u.Definite || last); ev != nil {
			out = append(out, ev)
		}
	}
	if last { // items Doubao merged away: clear what was shown
		for i := len(utts); i < len(t.sent); i++ {
			if ev := t.item(i, "", true); ev != nil {
				out = append(out, ev)
			}
		}
	}
	return out
}

func (t *translator) item(i int, text string, final bool) []byte {
	if !final {
		text = strings.TrimRightFunc(text, func(r rune) bool { return unicode.IsPunct(r) || unicode.IsSpace(r) })
	}
	if t.done[i] || (!final && text == t.sent[i]) {
		return nil
	}
	prev := t.sent[i]
	t.sent[i] = text
	if final || t.acked[i] || !strings.HasPrefix(text, prev) {
		t.done[i] = final
		if !t.acked[i] {
			t.acked[i] = true
			t.firstAcks++
		}
		return completedEvent(t.id(i), text)
	}
	return deltaEvent(t.id(i), text[len(prev):])
}

func deltaEvent(id, delta string) []byte {
	b, _ := json.Marshal(map[string]string{"type": "conversation.item.input_audio_transcription.delta", "item_id": id, "delta": delta})
	return b
}

func completedEvent(id, transcript string) []byte {
	b, _ := json.Marshal(map[string]string{"type": "conversation.item.input_audio_transcription.completed", "item_id": id, "transcript": transcript})
	return b
}
