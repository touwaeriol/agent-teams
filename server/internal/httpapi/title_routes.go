package httpapi

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/danielgtaylor/huma/v2"

	"github.com/touwaeriol/agent-teams/server/internal/msg"
	"github.com/touwaeriol/agent-teams/server/internal/store"
	"github.com/touwaeriol/agent-teams/server/internal/titles"
	"github.com/touwaeriol/agent-teams/server/internal/voice"
)

// Session titles (#83): the admin configures an OpenAI-compatible light model (key sealed and
// write-only, like voice input); sessions are then named by it in the background (titles.Generator,
// started by the orchestrator), and the user can ask for a new one from the session's menu.

// TitleModelAdmin is GET /api/admin/title-model: the configuration without the key itself.
type TitleModelAdmin struct {
	Enabled   bool      `json:"enabled"`
	BaseURL   string    `json:"base_url" doc:"OpenAI-compatible API root (POST {base_url}/chat/completions); empty = https://api.openai.com/v1"`
	Model     string    `json:"model"`
	KeySet    bool      `json:"key_set"`
	KeyLast4  string    `json:"key_last4"`
	Usable    bool      `json:"usable" doc:"Enabled with a model and a key the server can unseal: sessions get generated titles"`
	UpdatedAt time.Time `json:"updated_at"`
}

// TitleModelInput is PUT /api/admin/title-model. APIKey is write-only: empty keeps the saved key.
type TitleModelInput struct {
	Enabled  bool   `json:"enabled"`
	BaseURL  string `json:"base_url,omitempty" maxLength:"300"`
	Model    string `json:"model,omitempty" maxLength:"100"`
	APIKey   string `json:"api_key,omitempty" maxLength:"500" doc:"New key; omit to keep the saved one"`
	ClearKey bool   `json:"clear_key,omitempty"`
}

type titleModelOutput struct{ Body TitleModelAdmin }

type titleModelSaveInput struct{ Body TitleModelInput }

type titleModelTestInput struct {
	Body struct {
		APIKey  string `json:"api_key,omitempty" maxLength:"500" doc:"Test this key instead of the saved one"`
		Model   string `json:"model,omitempty" maxLength:"100"`
		BaseURL string `json:"base_url,omitempty" maxLength:"300"`
	}
}

type titleModelTestOutput struct {
	Body struct {
		OK    bool   `json:"ok"`
		Title string `json:"title" doc:"The title the model wrote for a sample conversation"`
	}
}

// TitleModelConfig is GET /api/title-model/config: whether sessions can get generated titles.
type TitleModelConfig struct {
	Enabled bool `json:"enabled" doc:"A title model is set up: 用模型重新生成标题 can be offered"`
}

type titleModelConfigOutput struct{ Body TitleModelConfig }

func (s *Server) registerTitles(api huma.API) {
	admin := []string{"admin"}
	huma.Register(api, huma.Operation{OperationID: "admin-get-title-model", Method: "GET", Path: "/api/admin/title-model", Tags: admin}, s.adminGetTitleModel)
	huma.Register(api, huma.Operation{OperationID: "admin-save-title-model", Method: "PUT", Path: "/api/admin/title-model", Tags: admin}, s.adminSaveTitleModel)
	huma.Register(api, huma.Operation{OperationID: "admin-test-title-model", Method: "POST", Path: "/api/admin/title-model/test", Tags: admin}, s.adminTestTitleModel)
	tags := []string{"projects"}
	huma.Register(api, huma.Operation{OperationID: "title-model-config", Method: "GET", Path: "/api/title-model/config", Tags: tags}, s.titleModelConfig)
	huma.Register(api, huma.Operation{OperationID: "generate-project-title", Method: "POST", Path: "/api/projects/{pid}/title", Tags: tags,
		Summary: "Name a session with the title model, also over a title the user typed: the project comes back with title_state pending; the result follows as a project event"}, s.generateTitle)
}

func (s *Server) titles() *titles.Generator {
	return &titles.Generator{Store: s.store, Box: s.box, Events: s.events, Log: s.log}
}

func (s *Server) titleModelView(ctx context.Context, t titles.Settings) TitleModelAdmin {
	return TitleModelAdmin{Enabled: t.Enabled, BaseURL: t.BaseURL, Model: t.Model, KeySet: t.SealedKey != "", KeyLast4: t.KeyLast4,
		Usable: s.titles().Configured(ctx), UpdatedAt: t.UpdatedAt}
}

func (s *Server) adminGetTitleModel(ctx context.Context, _ *struct{}) (*titleModelOutput, error) {
	if _, err := requireAdmin(ctx); err != nil {
		return nil, err
	}
	t, err := titles.Load(ctx, s.store)
	if err != nil {
		return nil, err
	}
	return &titleModelOutput{Body: s.titleModelView(ctx, t)}, nil
}

func (s *Server) adminSaveTitleModel(ctx context.Context, in *titleModelSaveInput) (*titleModelOutput, error) {
	admin, err := requireAdmin(ctx)
	if err != nil {
		return nil, err
	}
	b := in.Body
	b.BaseURL = strings.TrimSpace(b.BaseURL)
	if err := voice.CheckBaseURL(b.BaseURL); err != nil {
		return nil, invalidField("base_url", msg.Of(err))
	}
	t, err := titles.Load(ctx, s.store)
	if err != nil {
		return nil, err
	}
	if t.SealedKey != "" && strings.TrimSpace(b.APIKey) == "" && !b.ClearKey && !voice.SameAPI(t.BaseURL, b.BaseURL) {
		return nil, voiceKeyMoved()
	}
	keyChanged, err := s.applyKey(&t.SealedKey, &t.KeyLast4, b.APIKey, b.ClearKey)
	if err != nil {
		return nil, err
	}
	t.Enabled, t.BaseURL, t.Model, t.UpdatedAt = b.Enabled, b.BaseURL, strings.TrimSpace(b.Model), time.Now().UTC()
	if t.Enabled && (t.SealedKey == "" || t.Model == "") {
		return nil, invalid([]FieldError{{Path: "api_key", Message: "先填模型和 API Key 再启用"}}, "先填模型和 API Key 再启用")
	}
	if err := s.store.SaveSetting(ctx, titles.SettingKey, t); err != nil {
		return nil, err
	}
	s.audit(ctx, admin.User.ID, "title_model_change", "settings", titles.SettingKey,
		map[string]any{"enabled": t.Enabled, "model": t.Model, "key_changed": keyChanged})
	return &titleModelOutput{Body: s.titleModelView(ctx, t)}, nil
}

// titleSample is the conversation the test names.
const titleSample = "用户：帮我把登录页的表单校验改成提交时统一提示，现在每个输入框单独弹错误太吵了。"

func (s *Server) adminTestTitleModel(ctx context.Context, in *titleModelTestInput) (*titleModelTestOutput, error) {
	admin, err := requireAdmin(ctx)
	if err != nil {
		return nil, err
	}
	if err := s.rateLimit(ctx, "title-test:"+admin.User.ID, 10, time.Minute); err != nil {
		return nil, err
	}
	b := in.Body
	b.BaseURL = strings.TrimSpace(b.BaseURL)
	if err := voice.CheckBaseURL(b.BaseURL); err != nil {
		return nil, invalidField("base_url", msg.Of(err))
	}
	t, err := titles.Load(ctx, s.store)
	if err != nil {
		return nil, err
	}
	key, err := s.titleTestKey(t, b.APIKey, b.BaseURL)
	if err != nil {
		return nil, err
	}
	t.BaseURL = b.BaseURL
	if m := strings.TrimSpace(b.Model); m != "" {
		t.Model = m
	}
	if t.Model == "" { // no default model: the upstream would only answer 502
		return nil, invalidField("model", msg.T("请填写模型"))
	}
	raw, err := titles.Complete(ctx, s.voiceHTTP(), t, key, titleSample)
	s.audit(ctx, admin.User.ID, "title_model_test", "settings", titles.SettingKey, map[string]any{"model": t.Model, "ok": err == nil})
	if err != nil {
		return nil, titleModelErr(err)
	}
	out := &titleModelTestOutput{}
	out.Body.OK, out.Body.Title = true, titles.Tidy(raw)
	return out, nil
}

// titleTestKey is the key typed for the test, else the saved one (only for the address it was saved for).
func (s *Server) titleTestKey(t titles.Settings, typed, baseURL string) (string, error) {
	if key := strings.TrimSpace(typed); key != "" {
		return key, nil
	}
	if !voice.SameAPI(t.BaseURL, baseURL) {
		return "", voiceKeyMoved()
	}
	if t.SealedKey == "" {
		return "", fail(http.StatusBadRequest, "title_no_key", "还没有保存 API Key")
	}
	key, err := s.box.Open(t.SealedKey)
	if err != nil {
		return "", fail(http.StatusServiceUnavailable, "title_unseal", "无法解密已保存的 API Key，请重新填写")
	}
	return key, nil
}

func titleModelErr(err error) error {
	var e *titles.Error
	if !errors.As(err, &e) {
		return err
	}
	if e.Status == 0 {
		return fail(http.StatusBadGateway, "title_unreachable", "连不上标题模型")
	}
	return failf(http.StatusBadGateway, "title_upstream", "标题模型出错（{status}）：{reason}", "status", e.Status, "reason", e.Message)
}

func (s *Server) titleModelConfig(ctx context.Context, _ *struct{}) (*titleModelConfigOutput, error) {
	if _, err := requireUser(ctx); err != nil {
		return nil, err
	}
	return &titleModelConfigOutput{Body: TitleModelConfig{Enabled: s.titles().Configured(ctx)}}, nil
}

func (s *Server) generateTitle(ctx context.Context, in *projectIDInput) (*projectOutput, error) {
	p, err := requireUser(ctx)
	if err != nil {
		return nil, err
	}
	row, err := s.store.ProjectOf(ctx, p.User.ID, in.PID)
	if err != nil {
		return nil, storeErr(err, "没有这个会话")
	}
	row, err = s.titles().Regenerate(ctx, row)
	switch {
	case errors.Is(err, titles.ErrNotSession):
		return nil, failErr(http.StatusBadRequest, "not_session", err)
	case errors.Is(err, titles.ErrNotConfigured):
		return nil, failErr(http.StatusConflict, "title_model_off", err)
	case err != nil:
		return nil, err
	}
	return &projectOutput{Body: s.projectView(row, s.deliveryDefault(ctx))}, nil
}

// sessionName is a new session's title and where it came from: the one the user typed, else the
// first line of the message, else a fallback naming the attachments (the title model may replace
// the last two).
func (s *Server) sessionName(ctx context.Context, userID, typed, message string, attachments []string) (string, string) {
	if t := strings.TrimSpace(typed); t != "" {
		return t, store.TitleManual
	}
	if t := titles.Truncated(message); t != "" {
		return t, store.TitleTruncated
	}
	images, files, err := s.store.AttachmentKinds(ctx, userID, attachments)
	if err != nil {
		s.log.Warn("session title: attachment kinds", "err", err)
	}
	return titles.Fallback(images, files), store.TitleFallback
}
