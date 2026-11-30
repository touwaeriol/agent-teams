package titles

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/touwaeriol/agent-teams/server/internal/voice"
)

// SettingKey is where the admin's title model configuration is kept (at_settings).
const SettingKey = "title_model"

// Timeout bounds one generation (the model call and the write-back).
const Timeout = 15 * time.Second

// Settings is the title model the admin configured: any OpenAI-compatible chat completions API.
// The key is sealed with the server's secret box (like the voice key).
type Settings struct {
	Enabled   bool      `json:"enabled"`
	BaseURL   string    `json:"base_url,omitempty"`
	Model     string    `json:"model"`
	SealedKey string    `json:"sealed_key,omitempty"`
	KeyLast4  string    `json:"key_last4,omitempty"`
	UpdatedAt time.Time `json:"updated_at"`
}

// Configured reports whether titles can be generated (the key still has to unseal).
func (s Settings) Configured() bool {
	return s.Enabled && s.Model != "" && s.SealedKey != ""
}

// API is the base URL requests go to (OpenAI's unless set), without a trailing slash.
func (s Settings) API() string {
	return voice.Settings{BaseURL: s.BaseURL}.API()
}

const prompt = `你给一段对话起标题。读用户和员工的对话，用对话所用的语言写一个简短的标题（中文不超过 20 个字，英文不超过 8 个词），概括要做的事。只输出标题本身，不要引号、标点结尾或解释。`

// Error is a failed call: Status is the API's HTTP status (0 = no response).
type Error struct {
	Status  int
	Message string
}

func (e *Error) Error() string { return fmt.Sprintf("title model %d: %s", e.Status, e.Message) }

// Complete asks the model for a title of the transcript (the raw answer; see Tidy).
func Complete(ctx context.Context, hc *http.Client, s Settings, key, transcript string) (string, error) {
	raw, err := json.Marshal(map[string]any{
		// No temperature or max_tokens: reasoning models (gpt-5, o-series) refuse them; Tidy keeps the first line.
		"model":    s.Model,
		"messages": []map[string]string{{"role": "system", "content": prompt}, {"role": "user", "content": transcript}},
	})
	if err != nil {
		return "", err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, s.API()+"/chat/completions", bytes.NewReader(raw))
	if err != nil {
		return "", err
	}
	req.Header.Set("Authorization", "Bearer "+key)
	req.Header.Set("Content-Type", "application/json")
	res, err := hc.Do(req)
	if err != nil {
		return "", &Error{Message: redact(err.Error(), key)}
	}
	defer res.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(res.Body, 1<<20))
	if res.StatusCode/100 != 2 {
		return "", &Error{Status: res.StatusCode, Message: redact(clip(string(body), 300), key)}
	}
	var out struct {
		Choices []struct {
			Message struct {
				Content string `json:"content"`
			} `json:"message"`
		} `json:"choices"`
	}
	if err := json.Unmarshal(body, &out); err != nil || len(out.Choices) == 0 {
		return "", &Error{Status: res.StatusCode, Message: "response has no choices"}
	}
	return out.Choices[0].Message.Content, nil
}

// redact removes the key from an upstream message before it is logged or shown.
func redact(msg, key string) string {
	if len(key) < 8 {
		return msg
	}
	return strings.ReplaceAll(msg, key, "***")
}
