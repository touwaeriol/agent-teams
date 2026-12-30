package browserview

import (
	"strings"
	"unicode/utf8"

	"github.com/touwaeriol/agent-teams/server/internal/browsers"
)

// keyEvent is Input.dispatchKeyEvent. A keyDown with text also makes the page's keypress and types
// it; rawKeyDown is a key that types nothing.
type keyEvent struct {
	Type           string `json:"type"`
	Modifiers      int    `json:"modifiers"`
	Key            string `json:"key"`
	Code           string `json:"code"`
	VirtualKey     int    `json:"windowsVirtualKeyCode"`
	Text           string `json:"text,omitempty"`
	UnmodifiedText string `json:"unmodifiedText,omitempty"`
	Location       int    `json:"location,omitempty"`
	Keypad         bool   `json:"isKeypad,omitempty"`
}

const (
	composingKey   = 229 // KeyboardEvent.keyCode while an input method has the key: its text comes as InputText
	numpadLocation = 3
	maxKeyName     = 32
	shortcutMods   = browsers.ModAlt | browsers.ModCtrl | browsers.ModMeta
	allMods        = shortcutMods | browsers.ModShift
)

// keyOf turns a KeyboardEvent of the user into CDP's; false = nothing to send.
func keyOf(in browsers.ViewInput) (keyEvent, bool) {
	if in.KeyCode == composingKey || in.Key == "" || in.Key == "Unidentified" || in.Key == "Dead" || len(in.Key) > maxKeyName || len(in.Code) > maxKeyName {
		return keyEvent{}, false
	}
	in = fromMac(in)
	e := keyEvent{Type: "keyUp", Modifiers: in.Modifiers & allMods, Key: in.Key, Code: in.Code, VirtualKey: in.KeyCode}
	if strings.HasPrefix(in.Code, "Numpad") {
		e.Location, e.Keypad = numpadLocation, true
	}
	if in.Action != "down" {
		return e, true
	}
	e.Type = "rawKeyDown"
	if text := typedText(in.Key, e.Modifiers); text != "" {
		e.Type, e.Text, e.UnmodifiedText = "keyDown", text, text
		if text == in.Key {
			e.Modifiers &^= shortcutMods // AltGr held for the character is no shortcut
		}
	}
	return e, true
}

// fromMac makes a Mac's Command the Ctrl it is in the browser, which runs on Linux.
func fromMac(in browsers.ViewInput) browsers.ViewInput {
	if in.Modifiers&browsers.ModMeta != 0 {
		in.Modifiers = in.Modifiers&^browsers.ModMeta | browsers.ModCtrl
	}
	if in.Key == "Meta" {
		in.Key, in.Code, in.KeyCode = "Control", strings.Replace(in.Code, "Meta", "Control", 1), 17
	}
	return in
}

// typedText is what the key types (” = nothing: a named key or a shortcut).
func typedText(key string, modifiers int) string {
	if key == "Enter" {
		return "\r"
	}
	r, size := utf8.DecodeRuneInString(key)
	if size != len(key) {
		return ""
	}
	switch modifiers & shortcutMods {
	case 0, browsers.ModAlt | browsers.ModCtrl: // both = AltGr on Windows
		return key
	case browsers.ModAlt: // a Mac's Option types characters such as å; elsewhere Alt+letter is a shortcut
		if r >= utf8.RuneSelf {
			return key
		}
	}
	return ""
}
