package voice_test

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/touwaeriol/agent-teams/server/internal/voice"
	"github.com/touwaeriol/agent-teams/server/internal/voice/doubaotest"
)

const fakeKey = "00000000-test-4000-8000-000000000000"

func fakeDoubao(t *testing.T, f *doubaotest.Fake) *doubaotest.Fake {
	f.Key = fakeKey
	if f.Granted == nil {
		f.Granted = []string{"volc.seedasr.sauc.duration"}
	}
	old := voice.DoubaoURL
	voice.DoubaoURL = f.Start(t)
	t.Cleanup(func() { voice.DoubaoURL = old })
	return f
}

func doubaoProvider(t *testing.T) voice.Provider {
	p, ok := voice.Lookup("doubao")
	if !ok {
		t.Fatal("no doubao provider")
	}
	return p
}

func TestDoubaoTest(t *testing.T) {
	f := fakeDoubao(t, &doubaotest.Fake{Final: ""})
	p := doubaoProvider(t)
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	if err := p.Test(ctx, nil, voice.Channel{Type: "doubao"}, fakeKey, "volc.seedasr.sauc.duration"); err != nil {
		t.Fatalf("test: %v", err)
	}
	s := f.Sessions()[0]
	if s.Headers.Get("X-Api-Key") != fakeKey || s.Headers.Get("X-Api-Resource-Id") != "volc.seedasr.sauc.duration" || len(s.Headers.Get("X-Api-Connect-Id")) != 36 {
		t.Fatalf("headers %v", s.Headers)
	}
	req := s.Hello["request"].(map[string]any)
	audio := s.Hello["audio"].(map[string]any)
	if req["model_name"] != "bigmodel" || req["result_type"] != "full" || req["show_utterances"] != true || audio["rate"] != float64(16000) || audio["format"] != "pcm" {
		t.Fatalf("hello %v", s.Hello)
	}
	if !s.Last || s.Packets != 1 || len(s.Audio) != 3200 {
		t.Fatalf("test audio %+v", s)
	}

	cases := []struct {
		key, model string
		code       string
	}{
		{"wrong-key", "volc.seedasr.sauc.duration", "voice_key_rejected"},
		{fakeKey, "volc.bigasr.sauc.concurrent", "voice_model_not_granted"},
	}
	for _, c := range cases {
		err := p.Test(ctx, nil, voice.Channel{Type: "doubao"}, c.key, c.model)
		if code, text := voice.Describe(err); code != c.code || text.String() == "" {
			t.Errorf("%+v → %s %v", c, code, err)
		}
	}
	fakeDoubao(t, &doubaotest.Fake{HelloError: 55000031})
	if code, _ := voice.Describe(p.Test(ctx, nil, voice.Channel{Type: "doubao"}, fakeKey, "volc.seedasr.sauc.duration")); code != "voice_busy" {
		t.Fatalf("busy → %s", code)
	}
	fakeDoubao(t, &doubaotest.Fake{HelloError: 45000001})
	err := p.Test(ctx, nil, voice.Channel{Type: "doubao"}, fakeKey, "volc.seedasr.sauc.duration")
	if code, text := voice.Describe(err); code != "voice_upstream" || text.String() != "豆包 返回错误：请求参数无效" {
		t.Fatalf("bad params → %s %s", code, text)
	}
}

type event struct {
	Type       string `json:"type"`
	ItemID     string `json:"item_id"`
	Delta      string `json:"delta"`
	Transcript string `json:"transcript"`
	Error      struct {
		Code string `json:"code"`
	} `json:"error"`
}

func next(t *testing.T, up voice.Upstream) event {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	raw, err := up.Next(ctx)
	if err != nil {
		t.Fatalf("next: %v", err)
	}
	var ev event
	_ = json.Unmarshal(raw, &ev)
	return ev
}

// One recording: partial text grows as deltas, a commit finishes the session with its final
// transcript, a commit with nothing new is still answered, and more audio opens a new session.
func TestDoubaoUpstream(t *testing.T) {
	f := fakeDoubao(t, &doubaotest.Fake{Partials: []string{"你", "你好"}, Final: "你好。"})
	ctx := t.Context()
	up, err := doubaoProvider(t).Open(ctx, voice.Channel{Type: "doubao"}, fakeKey, voice.Request{Model: "volc.seedasr.sauc.duration", SafetyID: "hash-1"})
	if err != nil {
		t.Fatal(err)
	}
	defer up.Close()
	id, err := up.Start(ctx)
	if err != nil || id != "logid-fake-1" || !up.ClientCommits() {
		t.Fatalf("start %q %v", id, err)
	}
	frame := make([]byte, 4800) // 100 ms at 24 kHz
	for range 2 {
		if err := up.Audio(ctx, frame); err != nil {
			t.Fatal(err)
		}
	}
	want := []event{
		{Type: "conversation.item.input_audio_transcription.delta", ItemID: "doubao1_0", Delta: "你"},
		{Type: "conversation.item.input_audio_transcription.delta", ItemID: "doubao1_0", Delta: "好"},
	}
	for _, w := range want {
		if got := next(t, up); got != w {
			t.Fatalf("got %+v, want %+v", got, w)
		}
	}
	if err := up.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	if got := next(t, up); got != (event{Type: "conversation.item.input_audio_transcription.completed", ItemID: "doubao1_0", Transcript: "你好。"}) {
		t.Fatalf("final %+v", got)
	}
	// Nothing recorded since: answered at once like OpenAI's empty commit.
	if err := up.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	if got := next(t, up); !emptyCommit(got) {
		t.Fatalf("idle commit %+v", got)
	}
	// Talking again: a second session with its own items.
	if err := up.Audio(ctx, frame); err != nil {
		t.Fatal(err)
	}
	if err := up.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	if got := next(t, up); got.ItemID != "doubao2_0" || got.Delta != "你" {
		t.Fatalf("second session %+v", got)
	}
	if got := next(t, up); got.ItemID != "doubao2_0" || got.Transcript != "你好。" {
		t.Fatalf("second session %+v", got)
	}
	sessions := f.Sessions()
	if len(sessions) != 2 || sessions[0].Packets != 3 || len(sessions[0].Audio) != 6400 || !sessions[0].Last || len(sessions[1].Audio) != 3200 {
		t.Fatalf("sessions %+v", sessions)
	}
	if sessions[0].Hello["user"].(map[string]any)["uid"] != "hash-1" {
		t.Fatalf("uid %v", sessions[0].Hello)
	}
}

// A commit whose transcript was already answered (Doubao rewrote it, so it was sent as completed
// early) still gets its own answer.
func TestDoubaoCommitAlwaysAnswered(t *testing.T) {
	fakeDoubao(t, &doubaotest.Fake{Partials: []string{"你号", "你好"}, Final: "你好"})
	ctx := t.Context()
	up, _ := doubaoProvider(t).Open(ctx, voice.Channel{Type: "doubao"}, fakeKey, voice.Request{Model: "volc.seedasr.sauc.duration"})
	defer up.Close()
	if _, err := up.Start(ctx); err != nil {
		t.Fatal(err)
	}
	frame := make([]byte, 4800)
	_ = up.Audio(ctx, frame)
	_ = up.Audio(ctx, frame)
	if got := next(t, up); got.Delta != "你号" {
		t.Fatalf("first %+v", got)
	}
	if got := next(t, up); got.Type != "conversation.item.input_audio_transcription.completed" || got.Transcript != "你好" {
		t.Fatalf("rewrite %+v", got)
	}
	if err := up.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	if got := next(t, up); got.ItemID != "doubao1_0" || got.Transcript != "你好" {
		t.Fatalf("final %+v", got)
	}
	if got := next(t, up); !emptyCommit(got) {
		t.Fatalf("answer %+v", got)
	}
}

func emptyCommit(e event) bool {
	return e.Type == "error" && e.Error.Code == "input_audio_buffer_commit_empty" && e.ItemID == ""
}

// Partials end in punctuation; they stream as grey deltas without it, and the commit's final
// text (the item's first completed) answers the commit: nothing extra follows.
func TestDoubaoPunctuatedPartials(t *testing.T) {
	fakeDoubao(t, &doubaotest.Fake{Partials: []string{"Shall.", "Shall I say that?", "Shall I say that she."}, Final: "Shall I say that she knows?"})
	ctx := t.Context()
	up, _ := doubaoProvider(t).Open(ctx, voice.Channel{Type: "doubao"}, fakeKey, voice.Request{Model: "volc.seedasr.sauc.duration"})
	defer up.Close()
	if _, err := up.Start(ctx); err != nil {
		t.Fatal(err)
	}
	frame := make([]byte, 4800)
	for range 3 {
		_ = up.Audio(ctx, frame)
	}
	for _, d := range []string{"Shall", " I say that", " she"} {
		if got := next(t, up); got.Type != "conversation.item.input_audio_transcription.delta" || got.Delta != d {
			t.Fatalf("delta %+v, want %q", got, d)
		}
	}
	if err := up.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	if got := next(t, up); got.Type != "conversation.item.input_audio_transcription.completed" || got.Transcript != "Shall I say that she knows?" {
		t.Fatalf("final %+v", got)
	}
	// The next event is the following commit's answer, not a leftover of this one.
	if err := up.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	if got := next(t, up); !emptyCommit(got) {
		t.Fatalf("extra event %+v", got)
	}
}

func TestDoubaoUpstreamErrors(t *testing.T) {
	fakeDoubao(t, &doubaotest.Fake{HelloError: 45000292})
	ctx := t.Context()
	p := doubaoProvider(t)
	up, err := p.Open(ctx, voice.Channel{Type: "doubao"}, fakeKey, voice.Request{Model: "volc.seedasr.sauc.duration"})
	if err != nil {
		t.Fatal(err)
	}
	_, err = up.Start(ctx)
	var fatal *voice.Fatal
	if !errors.As(err, &fatal) || fatal.Code != "voice_busy" {
		t.Fatalf("quota at start: %v", err)
	}
	up.Close()
	if _, err := p.Open(ctx, voice.Channel{Type: "doubao"}, fakeKey, voice.Request{Model: "volc.bigasr.sauc.duration"}); err == nil {
		t.Fatal("opened an ungranted model")
	} else if code, _ := voice.Describe(err); code != "voice_model_not_granted" {
		t.Fatalf("not granted → %s", code)
	}
}
