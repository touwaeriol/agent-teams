package httpapi

import (
	"context"
	"encoding/base64"
	"errors"
	"net/http"

	"github.com/danielgtaylor/huma/v2"

	"github.com/touwaeriol/agent-teams/server/internal/icon"
	"github.com/touwaeriol/agent-teams/server/internal/skills"
)

// SkillsBody is GET /api/skills.
type SkillsBody struct {
	Skills []skills.Skill `json:"skills"`
}

type skillsOutput struct{ Body SkillsBody }

type skillOutput struct{ Body skills.Skill }

type newSkillInput struct {
	Body struct {
		Zip   string        `json:"zip,omitempty" maxLength:"2900000" doc:"Base64 of a zip of the skill folder (SKILL.md at the root or in one top folder)"`
		Files []skills.File `json:"files,omitempty" maxItems:"64" doc:"The skill's text files (a picked folder); used when zip is empty"`
	}
}

type skillIDInput struct {
	ID string `path:"id" maxLength:"64"`
}

type skillIconInput struct {
	ID   string `path:"id" maxLength:"64"`
	Body struct {
		Icon string `json:"icon" maxLength:"360000" doc:"'' (a letter tile) or a data: URL of a PNG, JPEG, WebP or SVG image, at most 256 KB"`
	}
}

type skillFilesInput struct {
	Name string `query:"name" maxLength:"64" required:"true"`
}

// SkillFilesBody is GET /api/skill-files: one skill's files, read-only.
type SkillFilesBody struct {
	Files []skills.File `json:"files"`
}

type skillFilesOutput struct{ Body SkillFilesBody }

func (s *Server) registerSkills(api huma.API) {
	tags := []string{"team"}
	huma.Register(api, huma.Operation{OperationID: "list-skills", Method: "GET", Path: "/api/skills", Tags: tags,
		Summary: "Built-in and uploaded skills"}, s.listSkills)
	huma.Register(api, huma.Operation{OperationID: "create-skill", Method: "POST", Path: "/api/skills", Tags: tags,
		DefaultStatus: http.StatusCreated, MaxBodyBytes: 4 << 20,
		Summary: "Upload a skill (zip or text files; SKILL.md front matter gives name and description)"}, s.createSkill)
	huma.Register(api, huma.Operation{OperationID: "delete-skill", Method: "DELETE", Path: "/api/skills/{id}", Tags: tags,
		DefaultStatus: http.StatusNoContent, Summary: "Delete an uploaded skill and remove it from the roles"}, s.deleteSkill)
	huma.Register(api, huma.Operation{OperationID: "set-skill-icon", Method: "PUT", Path: "/api/skills/{id}/icon", Tags: tags,
		DefaultStatus: http.StatusNoContent, Summary: "Change the icon of an uploaded skill"}, s.setSkillIcon)
	huma.Register(api, huma.Operation{OperationID: "skill-files", Method: "GET", Path: "/api/skill-files", Tags: tags,
		Summary: "One skill's files (to read; skills change only by uploading again)"}, s.skillFiles)

	admin := []string{"admin"}
	huma.Register(api, huma.Operation{OperationID: "admin-create-skill", Method: "POST", Path: "/api/admin/skills", Tags: admin,
		DefaultStatus: http.StatusCreated, MaxBodyBytes: 4 << 20, Summary: "Upload a built-in skill every user may tick"}, s.adminCreateSkill)
	huma.Register(api, huma.Operation{OperationID: "admin-set-skill-icon", Method: "PUT", Path: "/api/admin/skills/{id}/icon", Tags: admin,
		DefaultStatus: http.StatusNoContent, Summary: "Change the icon of an admin-created built-in skill"}, s.adminSetSkillIcon)
	huma.Register(api, huma.Operation{OperationID: "admin-delete-skill", Method: "DELETE", Path: "/api/admin/skills/{id}", Tags: admin,
		DefaultStatus: http.StatusNoContent, Summary: "Delete an admin-created built-in skill and remove it from every role"}, s.adminDeleteSkill)
}

func (s *Server) listSkills(ctx context.Context, _ *struct{}) (*skillsOutput, error) {
	p, err := requireUser(ctx)
	if err != nil {
		return nil, err
	}
	list, err := skills.List(ctx, s.store.Pool, p.User.ID)
	return &skillsOutput{Body: SkillsBody{Skills: list}}, err
}

func (s *Server) createSkill(ctx context.Context, in *newSkillInput) (*skillOutput, error) {
	p, err := requireUser(ctx)
	if err != nil {
		return nil, err
	}
	files, err := uploadedFiles(in.Body.Zip, in.Body.Files)
	if err != nil {
		return nil, skillError(err)
	}
	sk, err := skills.Create(ctx, s.store.Pool, p.User.ID, files)
	if err != nil {
		return nil, skillError(err)
	}
	s.audit(ctx, p.User.ID, "skill_create", "skill", sk.ID, map[string]string{"name": sk.Name})
	return &skillOutput{Body: sk}, nil
}

func uploadedFiles(zipB64 string, files []skills.File) ([]skills.File, error) {
	if zipB64 == "" {
		return skills.StripCommonDir(files), nil
	}
	raw, err := base64.StdEncoding.DecodeString(zipB64)
	if err != nil {
		return nil, fail(http.StatusUnprocessableEntity, "validation", "zip 不是有效的 base64")
	}
	return skills.FromZip(raw)
}

func skillError(err error) error {
	switch {
	case skills.IsProblem(err), errors.Is(err, icon.ErrInvalid):
		return failErr(http.StatusUnprocessableEntity, "validation", err)
	case errors.Is(err, skills.ErrNotFound):
		return fail(http.StatusNotFound, "not_found", "没有这个技能")
	}
	return err
}

func (s *Server) setSkillIcon(ctx context.Context, in *skillIconInput) (*struct{}, error) {
	p, err := requireUser(ctx)
	if err != nil {
		return nil, err
	}
	return nil, skillError(skills.SetIcon(ctx, s.store.Pool, p.User.ID, in.ID, in.Body.Icon))
}

func (s *Server) adminSetSkillIcon(ctx context.Context, in *skillIconInput) (*struct{}, error) {
	if _, err := requireAdmin(ctx); err != nil {
		return nil, err
	}
	return nil, skillError(skills.SetIcon(ctx, s.store.Pool, "", in.ID, in.Body.Icon))
}

func (s *Server) skillFiles(ctx context.Context, in *skillFilesInput) (*skillFilesOutput, error) {
	p, err := requireUser(ctx)
	if err != nil {
		return nil, err
	}
	files, err := skills.Files(ctx, s.store.Pool, p.User.ID, in.Name)
	if err != nil {
		return nil, skillError(err)
	}
	return &skillFilesOutput{Body: SkillFilesBody{Files: files}}, nil
}

func (s *Server) deleteSkill(ctx context.Context, in *skillIDInput) (*struct{}, error) {
	p, err := requireUser(ctx)
	if err != nil {
		return nil, err
	}
	err = skills.Delete(ctx, s.store.Pool, p.User.ID, in.ID)
	if errors.Is(err, skills.ErrNotFound) {
		return nil, fail(http.StatusNotFound, "not_found", "没有这个技能（内置技能不能删除）")
	}
	return nil, err
}

func (s *Server) adminCreateSkill(ctx context.Context, in *newSkillInput) (*skillOutput, error) {
	p, err := requireAdmin(ctx)
	if err != nil {
		return nil, err
	}
	files, err := uploadedFiles(in.Body.Zip, in.Body.Files)
	if err != nil {
		return nil, skillError(err)
	}
	sk, err := skills.Create(ctx, s.store.Pool, "", files)
	if err != nil {
		return nil, skillError(err)
	}
	s.audit(ctx, p.User.ID, "skill_create", "skill", sk.ID, map[string]any{"name": sk.Name, "builtin": true})
	return &skillOutput{Body: sk}, nil
}

func (s *Server) adminDeleteSkill(ctx context.Context, in *skillIDInput) (*struct{}, error) {
	p, err := requireAdmin(ctx)
	if err != nil {
		return nil, err
	}
	if err := skills.Delete(ctx, s.store.Pool, "", in.ID); errors.Is(err, skills.ErrNotFound) {
		return nil, fail(http.StatusNotFound, "not_found", "没有这个内置技能（随平台发布的技能不能删除）")
	} else if err != nil {
		return nil, err
	}
	s.audit(ctx, p.User.ID, "skill_delete", "skill", in.ID, map[string]any{"builtin": true})
	return nil, nil
}
