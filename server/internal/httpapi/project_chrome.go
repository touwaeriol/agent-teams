package httpapi

import (
	"regexp"
	"strings"
	"unicode"

	"github.com/touwaeriol/agent-teams/server/internal/store"
)

var iconColor = regexp.MustCompile(`^color:#[0-9A-Fa-f]{6}$`)

// ValidIcon accepts ” (initial), color:#RRGGBB, or a short emoji/symbol without letters, digits or spaces.
func ValidIcon(icon string) bool {
	if icon == "" || iconColor.MatchString(icon) {
		return true
	}
	if strings.HasPrefix(icon, "color:") || len(icon) > 32 {
		return false
	}
	for _, r := range icon {
		if r < 128 && !unicode.IsPunct(r) && !unicode.IsSymbol(r) {
			return false
		}
	}
	return true
}

// chromeChanges validates and collects the icon of a project update (agent picks: projectPicks).
func chromeChanges(b ProjectUpdate) ([]store.Change, error) {
	if b.Icon == nil {
		return nil, nil
	}
	icon := strings.TrimSpace(*b.Icon)
	if !ValidIcon(icon) {
		const m = "图标只能是一个表情，或 color:#RRGGBB"
		return nil, invalid([]FieldError{{Path: "icon", Message: m}}, m)
	}
	return []store.Change{{Col: "icon", Val: icon}}, nil
}
