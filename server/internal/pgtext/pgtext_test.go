package pgtext

import (
	"encoding/json"
	"testing"
)

func TestClean(t *testing.T) {
	cases := map[string]string{
		"plain 中文":         "plain 中文",
		"a\x00b\x00\x00c":  "abc",
		"bad \xff\xfe end": "bad � end",
		"cut \xe4\xb8":     "cut �",
		"":                 "",
	}
	for in, want := range cases {
		if got := Clean(in); got != want {
			t.Errorf("Clean(%q) = %q, want %q", in, got, want)
		}
	}
}

type inner struct {
	Text *string
	Tags []string
}

type outer struct {
	Name    string
	Kind    namedString
	In      inner
	Ptrs    []*inner
	Meta    map[string]any
	Raw     json.RawMessage
	Raws    []json.RawMessage
	Bytes   []byte
	private string
}

type namedString string

// TestCleanValue: strings anywhere in a decoded body are cleaned, including named string types,
// map keys and values, nested interfaces and strings inside json.RawMessage (escaped \u0000 too).
func TestCleanValue(t *testing.T) {
	text := "out\x00put"
	v := &outer{
		Name: "n\x00", Kind: "k\xff", In: inner{Text: &text, Tags: []string{"t\x00"}},
		Ptrs:  []*inner{{Tags: []string{"\x00x"}}, nil},
		Meta:  map[string]any{"k\x00": "v\x00", "list": []any{"a\x00", 1.5, map[string]any{"deep": "d\x00"}}},
		Raw:   json.RawMessage(`{"cmd":"ls\u0000","n":12345678901234567890}`),
		Raws:  []json.RawMessage{json.RawMessage(`"x\u0000y"`), json.RawMessage(`{"ok":true}`)},
		Bytes: []byte{0, 1}, private: "p\x00",
	}
	CleanValue(v)
	if v.Name != "n" || v.Kind != "k�" || *v.In.Text != "output" || v.In.Tags[0] != "t" || v.Ptrs[0].Tags[0] != "x" {
		t.Fatalf("struct strings: %+v", v)
	}
	if v.Meta["k"] != "v" || len(v.Meta) != 2 {
		t.Fatalf("map: %#v", v.Meta)
	}
	list := v.Meta["list"].([]any)
	if list[0] != "a" || list[1] != 1.5 || list[2].(map[string]any)["deep"] != "d" {
		t.Fatalf("nested: %#v", list)
	}
	if string(v.Raw) != `{"cmd":"ls","n":12345678901234567890}` {
		t.Fatalf("raw: %s", v.Raw)
	}
	if string(v.Raws[0]) != `"xy"` || string(v.Raws[1]) != `{"ok":true}` {
		t.Fatalf("raws: %s %s", v.Raws[0], v.Raws[1])
	}
	if v.Bytes[0] != 0 || v.private != "p\x00" {
		t.Fatal("bytes and unexported fields are left alone")
	}
}
