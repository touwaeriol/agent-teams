package browsers

import (
	"encoding/binary"
	"encoding/json"
	"errors"
	"math"

	"github.com/touwaeriol/agent-teams/server/internal/msg"
)

// The live view, GET /api/browsers/{id}/tabs/{tab}/view (docs/v2/browser.md §7, which the web app
// implements): the server sends pictures as binary messages (Frame) and everything else as JSON text
// (ViewMessage); the page sends JSON text (ViewInput).

// ViewProtocol is the view's WebSocket subprotocol; a page offers csrf.<token> next to it, like
// /api/voice/stream.
const ViewProtocol = "agent-teams-browser"

// FrameHeaderSize is the length of a picture's fixed header, big endian; the JPEG follows it.
//
//	offset size type    field
//	0      1    uint8   version, 1
//	1      1    uint8   format, 1 = JPEG
//	2      2    uint16  reserved, 0
//	4      2    uint16  Width
//	6      2    uint16  Height
//	8      4    float32 DeviceWidth
//	12     4    float32 DeviceHeight
//	16     4    float32 OffsetTop
//	20     4    float32 PageScale
const FrameHeaderSize = 24

const (
	frameVersion = 1
	frameJPEG    = 1
)

// ErrFrame is a binary message that is no frame of this version.
var ErrFrame = errors.New("browser view: not a frame")

// Frame is one picture. The page turns a point (px, py) of the picture it shows into the page's
// coordinates, which every ViewInput carries:
//
//	x = px * DeviceWidth / Width
//	y = py * DeviceWidth / Width - OffsetTop
type Frame struct {
	Width, Height             uint16  // of the picture, pixels
	DeviceWidth, DeviceHeight float32 // of the visible page, CSS pixels
	OffsetTop                 float32 // of the page inside the picture, CSS pixels
	PageScale                 float32 // pinch zoom, for information: the formula does not need it
	JPEG                      []byte
}

// Encode is the binary message of the frame.
func (f Frame) Encode() []byte {
	b := make([]byte, FrameHeaderSize, FrameHeaderSize+len(f.JPEG))
	b[0], b[1] = frameVersion, frameJPEG
	binary.BigEndian.PutUint16(b[4:], f.Width)
	binary.BigEndian.PutUint16(b[6:], f.Height)
	for i, v := range []float32{f.DeviceWidth, f.DeviceHeight, f.OffsetTop, f.PageScale} {
		binary.BigEndian.PutUint32(b[8+4*i:], math.Float32bits(v))
	}
	return append(b, f.JPEG...)
}

// DecodeFrame reads a binary message back (tests and Go clients).
func DecodeFrame(b []byte) (Frame, error) {
	if len(b) < FrameHeaderSize || b[0] != frameVersion || b[1] != frameJPEG {
		return Frame{}, ErrFrame
	}
	f32 := func(at int) float32 { return math.Float32frombits(binary.BigEndian.Uint32(b[at:])) }
	return Frame{Width: binary.BigEndian.Uint16(b[4:]), Height: binary.BigEndian.Uint16(b[6:]), DeviceWidth: f32(8),
		DeviceHeight: f32(12), OffsetTop: f32(16), PageScale: f32(20), JPEG: b[FrameHeaderSize:]}, nil
}

// Types of a ViewMessage.
const (
	ViewState  = "state"  // the tab's address, title and history: first, then on every change
	ViewError  = "error"  // the last input was refused (Code, Message); the view goes on
	ViewClosed = "closed" // the last message before the server closes: Code says why
)

// Codes of a ViewClosed.
const (
	ClosedTab     = "tab_closed"
	ClosedBrowser = "browser_closed" // stopped, idle or lost: POST /api/browsers/{id}/open starts it again
)

// ViewMessage is a JSON message of the server.
type ViewMessage struct {
	Type       string `json:"type"`
	URL        string `json:"url,omitempty"`
	Title      string `json:"title,omitempty"`
	Loading    bool   `json:"loading,omitempty"`
	CanBack    bool   `json:"can_back,omitempty"`
	CanForward bool   `json:"can_forward,omitempty"`
	Code       string `json:"code,omitempty"`
	Message    string `json:"message,omitempty"` // in Chinese
	// Text is the message for the page to translate.
	Text *msg.Text `json:"text,omitempty"`
}

// Types of a ViewInput and the fields each reads.
const (
	InputMouse    = "mouse"    // Action move | down | up, X, Y, Button, Clicks, Modifiers
	InputWheel    = "wheel"    // X, Y, DX, DY, Modifiers
	InputKey      = "key"      // Action down | up, Key, Code, KeyCode, Modifiers
	InputText     = "text"     // Text: what an input method or a paste enters, at the focus
	InputNavigate = "navigate" // URL: http, https or about:blank
	InputBack     = "back"
	InputForward  = "forward"
	InputReload   = "reload"
	InputSize     = "size" // Width, Height: how large the picture is shown, in device pixels
)

// Modifier bits, CDP's.
const (
	ModAlt   = 1
	ModCtrl  = 2
	ModMeta  = 4
	ModShift = 8
)

// ViewInput is a JSON message of the page. What the user types is never logged.
type ViewInput struct {
	Type      string  `json:"type"`
	Action    string  `json:"action,omitempty"`
	X         float64 `json:"x,omitempty"`
	Y         float64 `json:"y,omitempty"`
	Button    string  `json:"button,omitempty"` // left | middle | right; '' while moving with none held
	Clicks    int     `json:"clicks,omitempty"` // MouseEvent.detail
	DX        float64 `json:"dx,omitempty"`     // CSS pixels, WheelEvent's sign
	DY        float64 `json:"dy,omitempty"`
	Key       string  `json:"key,omitempty"`      // KeyboardEvent.key
	Code      string  `json:"code,omitempty"`     // KeyboardEvent.code
	KeyCode   int     `json:"key_code,omitempty"` // KeyboardEvent.keyCode
	Modifiers int     `json:"modifiers,omitempty"`
	Text      string  `json:"text,omitempty"`
	URL       string  `json:"url,omitempty"`
	Width     int     `json:"width,omitempty"`
	Height    int     `json:"height,omitempty"`
}

// MaxInput is the largest message a page may send (a long paste).
const MaxInput = 1 << 20

// inputActions are the known types and the actions of those that have one.
var inputActions = map[string]map[string]bool{
	InputMouse: {"move": true, "down": true, "up": true}, InputKey: {"down": true, "up": true},
	InputWheel: nil, InputText: nil, InputNavigate: nil, InputBack: nil, InputForward: nil, InputReload: nil, InputSize: nil,
}

// ErrInput is a message no version of the page sends; it never quotes the message.
var ErrInput = errors.New("browser view: unknown input")

// ParseInput reads a message of the page.
func ParseInput(b []byte) (ViewInput, error) {
	var in ViewInput
	if json.Unmarshal(b, &in) != nil {
		return ViewInput{}, ErrInput
	}
	actions, known := inputActions[in.Type]
	if !known || (actions != nil && !actions[in.Action]) {
		return ViewInput{}, ErrInput
	}
	return in, nil
}
