// Package icon checks the small pictures users give their skills and MCP servers: an empty string
// (the web draws a letter tile) or a base64 data URL of a PNG, JPEG, WebP or SVG image.
package icon

import (
	"encoding/base64"
	"strings"

	"github.com/touwaeriol/agent-teams/server/internal/msg"
)

// MaxBytes caps the decoded image.
const MaxBytes = 256 << 10

var types = []string{"image/png", "image/jpeg", "image/webp", "image/svg+xml"}

// ErrInvalid is an icon that is not one of the accepted images.
var ErrInvalid = msg.Err("图标要是 PNG、JPEG、WebP 或 SVG 图片，最大 256 KB")

// Check accepts "" or data:<type>;base64,<data> of an accepted type within MaxBytes.
func Check(s string) error {
	if s == "" {
		return nil
	}
	head, data, ok := strings.Cut(s, ",")
	if !ok || !accepted(head) || base64.StdEncoding.DecodedLen(len(data)) > MaxBytes+2 {
		return ErrInvalid
	}
	if _, err := base64.StdEncoding.DecodeString(data); err != nil {
		return ErrInvalid
	}
	return nil
}

func accepted(head string) bool {
	for _, t := range types {
		if head == "data:"+t+";base64" {
			return true
		}
	}
	return false
}
