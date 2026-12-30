package browsers_test

import (
	"bytes"
	"encoding/hex"
	"errors"
	"testing"

	"github.com/touwaeriol/agent-teams/server/internal/browsers"
)

// TestFrameLayout pins the bytes docs/v2/browser.md §7 promises the web app.
func TestFrameLayout(t *testing.T) {
	f := browsers.Frame{Width: 1280, Height: 720, DeviceWidth: 1280, DeviceHeight: 657, OffsetTop: 1.5, PageScale: 1, JPEG: []byte{0xff, 0xd8}}
	b := f.Encode()
	const want = "01010000" + "050002d0" + "44a00000" + "44244000" + "3fc00000" + "3f800000" + "ffd8"
	if got := hex.EncodeToString(b); got != want {
		t.Fatalf("frame\n%s, want\n%s", got, want)
	}
	back, err := browsers.DecodeFrame(b)
	if err != nil || !bytes.Equal(back.JPEG, f.JPEG) || back.DeviceHeight != 657 || back.OffsetTop != 1.5 || back.Width != 1280 {
		t.Fatalf("decoded %+v %v", back, err)
	}
	for _, bad := range [][]byte{nil, b[:20], append([]byte{2}, b[1:]...)} {
		if _, err := browsers.DecodeFrame(bad); !errors.Is(err, browsers.ErrFrame) {
			t.Fatalf("%x: %v", bad, err)
		}
	}
}

func TestParseInput(t *testing.T) {
	in, err := browsers.ParseInput([]byte(`{"type":"mouse","action":"down","x":10.5,"y":20,"button":"left","clicks":1,"later":true}`))
	if err != nil || in.X != 10.5 || in.Button != "left" || in.Clicks != 1 {
		t.Fatalf("%+v %v", in, err)
	}
	if in, err = browsers.ParseInput([]byte(`{"type":"back"}`)); err != nil || in.Type != browsers.InputBack {
		t.Fatalf("%+v %v", in, err)
	}
	for _, bad := range []string{``, `[]`, `{}`, `{"type":"eval"}`, `{"type":"mouse"}`, `{"type":"key","action":"move"}`} {
		if _, err := browsers.ParseInput([]byte(bad)); !errors.Is(err, browsers.ErrInput) {
			t.Fatalf("%s: %v", bad, err)
		}
	}
}
