package core

import "github.com/touwaeriol/agent-teams/server/internal/msg"

// Words are a title and detail the platform words, for the page to translate; the plain title and
// detail beside them say the same in Chinese. One left nil is somebody's own words.
type Words struct {
	TitleText  *msg.Text `json:"title_text,omitempty" gorm:"->;serializer:jsonb" doc:"title as a translatable message (absent: title is somebody's own words)"`
	DetailText *msg.Text `json:"detail_text,omitempty" gorm:"->;serializer:jsonb" doc:"detail as a translatable message (absent: detail is somebody's own words)"`
}

func titled(title msg.Text) Words { return Words{TitleText: &title} }

// wordsOf selects the Words kept in the data column of f.
const wordsOf = `f.data->'title_text' AS title_text, f.data->'detail_text' AS detail_text`

// or is the title and detail in Chinese: w's, else the ones given.
func (w Words) or(title, detail string) (string, string) {
	if w.TitleText != nil {
		title = w.TitleText.String()
	}
	if w.DetailText != nil {
		detail = w.DetailText.String()
	}
	return title, detail
}
