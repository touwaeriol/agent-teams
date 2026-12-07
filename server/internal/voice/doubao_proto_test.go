package voice

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"strings"
	"testing"

	"github.com/touwaeriol/agent-teams/server/internal/voice/doubaotest"
)

func TestDoubaoEncodeDecode(t *testing.T) {
	audio := doubaoAudio([]byte{1, 2, 3, 4}, true)
	if audio[0] != 0x11 || audio[1] != 0x22 || audio[2] != 0x01 || audio[3] != 0 {
		t.Fatalf("audio header % x", audio[:4])
	}
	f, err := decodeDoubao(audio)
	if err != nil || f.Type != dbAudio || !f.last() || !bytes.Equal(f.Payload, []byte{1, 2, 3, 4}) {
		t.Fatalf("audio %+v %v", f, err)
	}
	if h := doubaoAudio(nil, false); h[1] != 0x20 {
		t.Fatalf("middle packet flags % x", h[:4])
	}
	hello := doubaoHello("uid-1")
	if hello[1] != 0x10 || hello[2] != 0x11 {
		t.Fatalf("hello header % x", hello[:4])
	}
	f, _ = decodeDoubao(hello)
	var req map[string]map[string]any
	if json.Unmarshal(f.Payload, &req) != nil || req["user"]["uid"] != "uid-1" || req["audio"]["codec"] != "raw" || req["request"]["enable_punc"] != true {
		t.Fatalf("hello %s", f.Payload)
	}

	res, err := decodeDoubao(doubaotest.Response(-4, true, []doubaotest.Utterance{{Text: "好", Definite: true}}))
	if err != nil || res.Type != dbResponse || res.Seq != -4 || !res.last() || !strings.Contains(string(res.Payload), `"definite":true`) {
		t.Fatalf("response %+v %v", res, err)
	}
	mid, _ := decodeDoubao(doubaotest.Response(2, false, nil))
	if mid.Seq != 2 || mid.last() {
		t.Fatalf("middle response %+v", mid)
	}
	e, err := decodeDoubao(doubaotest.ErrorFrame(45000081, "wait timeout"))
	if err != nil || e.Type != dbError || e.Code != 45000081 || string(e.Payload) != "wait timeout" {
		t.Fatalf("error %+v %v", e, err)
	}
	for _, bad := range [][]byte{nil, {0x11, 0x90}, {0x11, 0x91, 0x11, 0, 0, 0, 0, 1, 0, 0, 0, 9, 1}} {
		if _, err := decodeDoubao(bad); err == nil {
			t.Errorf("decoded % x", bad)
		}
	}
}

func TestDoubaoErrors(t *testing.T) {
	cases := map[uint32]string{
		dbBadParams: "voice_upstream", dbEmptyAudio: "voice_upstream", dbWaitTimeout: "voice_upstream",
		dbBusy: "voice_busy", dbQuota: "voice_busy", 45000999: "voice_upstream",
	}
	for code, want := range cases {
		e := doubaoError(code, "key sk-secret-12345678 refused", "sk-secret-12345678")
		if got, text := Describe(e); got != want || strings.Contains(text.String(), "secret") {
			t.Errorf("%d → %s %s", code, got, text)
		}
	}
}

func samples(b []byte) []int16 {
	out := make([]int16, len(b)/2)
	for i := range out {
		out[i] = int16(binary.LittleEndian.Uint16(b[2*i:]))
	}
	return out
}

func le(s ...int16) []byte {
	out := make([]byte, 0, 2*len(s))
	for _, v := range s {
		out = binary.LittleEndian.AppendUint16(out, uint16(v))
	}
	return out
}

func TestResample(t *testing.T) {
	var r resampler
	got := samples(r.push(le(0, 100, 200, -300, -100, 32767, 5)))
	want := []int16{0, 150, -300, 16333}
	if len(got) != len(want) {
		t.Fatalf("got %v", got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("got %v, want %v", got, want)
		}
	}
	// The leftover sample waits for the next frame.
	if got := samples(r.push(le(7, 9))); len(got) != 2 || got[0] != 5 || got[1] != 8 {
		t.Fatalf("carry %v", got)
	}
	// A browser frame (100 ms at 24 kHz) is 100 ms at 16 kHz.
	if n := len(r.push(make([]byte, 4800))); n != 3200 {
		t.Fatalf("frame → %d bytes", n)
	}
	// Extremes don't overflow.
	if got := samples(r.push(le(32767, 32767, 32767, -32768, -32768, -32768))); got[1] != 32767 || got[3] != -32768 {
		t.Fatalf("extremes %v", got)
	}
}

func result(utts ...dbUtterance) dbResult {
	var r dbResult
	r.Result.Utterances = utts
	return r
}

func events(t *testing.T, evs [][]byte) []string {
	t.Helper()
	var out []string
	for _, raw := range evs {
		var e map[string]string
		_ = json.Unmarshal(raw, &e)
		kind := strings.TrimPrefix(e["type"], "conversation.item.input_audio_transcription.")
		out = append(out, kind+" "+e["item_id"]+" "+e["delta"]+e["transcript"])
	}
	return out
}

func TestTranslator(t *testing.T) {
	tr := translator{prefix: "s1"}
	steps := []struct {
		res  dbResult
		last bool
		want []string
	}{
		{result(dbUtterance{Text: "今天"}), false, []string{"delta s1_0 今天"}},
		{result(dbUtterance{Text: "今天"}), false, nil},
		{result(dbUtterance{Text: "今天天气"}), false, []string{"delta s1_0 天气"}},
		{result(dbUtterance{Text: "今天天气好。", Definite: true}, dbUtterance{Text: "我们"}), false,
			[]string{"completed s1_0 今天天气好。", "delta s1_1 我们"}},
		// Rewritten: replaced at once with completed, and so are later revisions.
		{result(dbUtterance{Text: "今天天气好。", Definite: true}, dbUtterance{Text: "我门出"}), false, []string{"completed s1_1 我门出"}},
		{result(dbUtterance{Text: "今天天气好。", Definite: true}, dbUtterance{Text: "我门出去"}), false, []string{"completed s1_1 我门出去"}},
		// The final response settles everything; an utterance merged away is cleared.
		{result(dbUtterance{Text: "今天天气好。", Definite: true}, dbUtterance{Text: "我们出去"}, dbUtterance{Text: "吧"}), false,
			[]string{"completed s1_1 我们出去", "delta s1_2 吧"}},
		{result(dbUtterance{Text: "今天天气好。", Definite: true}, dbUtterance{Text: "我们出去吧。", Definite: true}), true,
			[]string{"completed s1_1 我们出去吧。", "completed s1_2 "}},
	}
	for i, s := range steps {
		got := events(t, tr.update(s.res, s.last))
		if strings.Join(got, "|") != strings.Join(s.want, "|") {
			t.Fatalf("step %d: %q, want %q", i, got, s.want)
		}
	}
	if tr.firstAcks != 3 {
		t.Fatalf("first acks %d", tr.firstAcks)
	}
	// Partials end in punctuation (Chinese and English): compared and sent without it.
	tr = translator{prefix: "p"}
	steps = []struct {
		res  dbResult
		last bool
		want []string
	}{
		{result(dbUtterance{Text: "Shall."}), false, []string{"delta p_0 Shall"}},
		{result(dbUtterance{Text: "Shall I say that?"}), false, []string{"delta p_0  I say that"}},
		{result(dbUtterance{Text: "Shall I say that! "}), false, nil},
		{result(dbUtterance{Text: "Shall I say that she."}), false, []string{"delta p_0  she"}},
		{result(dbUtterance{Text: "Shall I say that she knows?", Definite: true}, dbUtterance{Text: "你好，"}), false,
			[]string{"completed p_0 Shall I say that she knows?", "delta p_1 你好"}},
		{result(dbUtterance{Text: "Shall I say that she knows?", Definite: true}, dbUtterance{Text: "你好，世界…"}), false, []string{"delta p_1 ，世界"}},
		{result(dbUtterance{Text: "Shall I say that she knows?", Definite: true}, dbUtterance{Text: "您好，世界；"}), false, []string{"completed p_1 您好，世界"}},
		{result(dbUtterance{Text: "Shall I say that she knows?", Definite: true}, dbUtterance{Text: "您好，世界。"}), true, []string{"completed p_1 您好，世界。"}},
	}
	for i, s := range steps {
		got := events(t, tr.update(s.res, s.last))
		if strings.Join(got, "|") != strings.Join(s.want, "|") {
			t.Fatalf("punctuated step %d: %q, want %q", i, got, s.want)
		}
	}
	if tr.firstAcks != 2 {
		t.Fatalf("punctuated first acks %d", tr.firstAcks)
	}
	// A response with only the full text (no utterances).
	tr = translator{prefix: "s2"}
	var r dbResult
	r.Result.Text = "好"
	if got := events(t, tr.update(r, true)); len(got) != 1 || got[0] != "completed s2_0 好" {
		t.Fatalf("text only %q", got)
	}
}
