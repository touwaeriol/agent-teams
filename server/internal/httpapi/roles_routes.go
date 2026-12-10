package httpapi

import (
	"context"
	"errors"
	"math/rand/v2"
	"net/http"
	"reflect"
	"slices"

	"github.com/danielgtaylor/huma/v2"

	"github.com/touwaeriol/agent-teams/server/internal/roles"
	"github.com/touwaeriol/agent-teams/server/internal/runtimes"
	"github.com/touwaeriol/agent-teams/server/internal/skills"
	"github.com/touwaeriol/agent-teams/server/internal/store"
)

// RolesBody is GET/PUT /api/roles.
type RolesBody struct {
	Roles          []store.Role           `json:"roles"`
	Defaults       store.RoleDefaults     `json:"defaults" doc:"The user's settings for every role whose own is null"`
	ContextWindows map[string]int         `json:"context_windows" doc:"Context window (tokens) the user's latest session of each model reported, by model id; models never run are absent (the Team page warns when a threshold exceeds a known one)"`
	Warnings       []roles.Warning        `json:"warnings"`
	Report         []string               `json:"report,omitempty" doc:"Conversion notes (dropped v1 settings, unknown nodes)"`
	Runtimes       []runtimes.RuntimeInfo `json:"runtimes" doc:"What each runtime supports (builtin_tools reach, native skills), for the Team page's badges"`
}

type rolesOutput struct{ Body RolesBody }

type rolesInput struct {
	Body struct {
		Roles    []store.Role        `json:"roles" maxItems:"40"`
		Defaults *store.RoleDefaults `json:"defaults,omitempty" doc:"Omitted: the saved defaults stay"`
	}
}

type randomLookInput struct {
	Body struct {
		Role string `json:"role,omitempty" maxLength:"24"`
	}
}

type lookOutput struct{ Body store.Look }

type yamlOutput struct {
	Body struct {
		YAML string `json:"yaml"`
	}
}

type yamlInput struct {
	Body struct {
		YAML string `json:"yaml" maxLength:"200000"`
	}
}

func (s *Server) registerRoles(api huma.API) {
	tags := []string{"team"}
	huma.Register(api, huma.Operation{OperationID: "get-roles", Method: "GET", Path: "/api/roles", Tags: tags,
		Summary: "Role templates (the defaults on first use)"}, s.getRoles)
	huma.Register(api, huma.Operation{OperationID: "save-roles", Method: "PUT", Path: "/api/roles", Tags: tags,
		Summary: "Save the whole set (matched by id; missing ones are deleted)"}, s.saveRoles)
	huma.Register(api, huma.Operation{OperationID: "random-look", Method: "POST", Path: "/api/roles/look/random", Tags: tags}, s.randomLook)
	huma.Register(api, huma.Operation{OperationID: "get-roles-yaml", Method: "GET", Path: "/api/roles/yaml", Tags: tags}, s.getRolesYAML)
	huma.Register(api, huma.Operation{OperationID: "save-roles-yaml", Method: "PUT", Path: "/api/roles/yaml", Tags: tags}, s.saveRolesYAML)
	huma.Register(api, huma.Operation{OperationID: "role-presets", Method: "GET", Path: "/api/roles/presets", Tags: tags,
		Summary: "Ready-made member roles (designer …) the Team page offers"}, s.rolePresets)
	s.registerSkills(api)
	s.registerWorkflows(api)
	s.registerMcpServers(api)
}

func (s *Server) currentLooks(_ context.Context) roles.Looks {
	return roles.DefaultLooks()
}

func (s *Server) nodeMaps(ctx context.Context, userID string) (map[string]store.Node, map[string]string, error) {
	nodes, err := s.store.ListNodes(ctx, userID)
	if err != nil {
		return nil, nil, err
	}
	byID := map[string]store.Node{}
	byName := map[string]string{}
	for _, n := range nodes {
		byID[n.ID] = n
		byName[n.Name] = n.ID
	}
	return byID, byName, nil
}

// ensureRoles returns the user's templates, creating the defaults on first use.
func (s *Server) ensureRoles(ctx context.Context, userID string) ([]store.Role, error) {
	existing, err := s.store.Roles(ctx, userID)
	if err != nil || len(existing) > 0 {
		return existing, err
	}
	seed := roles.Defaults(s.currentLooks(ctx))
	err = s.store.Tx(ctx, func(tx *store.Store) error { return tx.ReplaceRoles(ctx, userID, seed) })
	if err != nil && !errors.Is(err, store.ErrConflict) {
		return nil, err
	}
	return s.store.Roles(ctx, userID)
}

func (s *Server) rolesBody(ctx context.Context, userID string, list []store.Role, report []string) (RolesBody, error) {
	byID, _, err := s.nodeMaps(ctx, userID)
	if err != nil {
		return RolesBody{}, err
	}
	defaults, err := s.store.UserRoleDefaults(ctx, userID)
	if err != nil {
		return RolesBody{}, err
	}
	windows, err := s.store.ModelContextWindows(ctx, userID)
	return RolesBody{Roles: list, Defaults: defaults, ContextWindows: windows, Warnings: roles.Warnings(list, byID), Report: report,
		Runtimes: runtimes.Infos()}, err
}

func (s *Server) getRoles(ctx context.Context, _ *struct{}) (*rolesOutput, error) {
	p, err := requireUser(ctx)
	if err != nil {
		return nil, err
	}
	list, err := s.ensureRoles(ctx, p.User.ID)
	if err != nil {
		return nil, err
	}
	body, err := s.rolesBody(ctx, p.User.ID, list, nil)
	return &rolesOutput{Body: body}, err
}

func (s *Server) saveRoles(ctx context.Context, in *rolesInput) (*rolesOutput, error) {
	p, err := requireUser(ctx)
	if err != nil {
		return nil, err
	}
	if err := s.replaceRoles(ctx, p.User.ID, in.Body.Roles, in.Body.Defaults); err != nil {
		return nil, err
	}
	return s.getRoles(ctx, nil)
}

// replaceRoles validates and saves a full set and, when given, the user's role defaults; unknown
// ids are treated as new rows.
func (s *Server) replaceRoles(ctx context.Context, userID string, list []store.Role, defaults *store.RoleDefaults) error {
	current, err := s.store.Roles(ctx, userID)
	if err != nil {
		return err
	}
	byID, _, err := s.nodeMaps(ctx, userID)
	if err != nil {
		return err
	}
	known := map[string]store.Role{}
	for _, r := range current {
		known[r.ID] = r
	}
	for i := range list {
		if saved, ok := known[list[i].ID]; ok {
			list[i] = roles.LegacyEdit(list[i], saved)
		} else {
			list[i].ID = ""
		}
		list[i].Sort = i // display order is the order of the saved list
	}
	looks := s.currentLooks(ctx)
	roles.Normalize(list, looks)
	skillNames, err := skills.Names(ctx, s.store.Pool, userID)
	if err != nil {
		return err
	}
	mcpChoices, err := s.mcpChoices(ctx, userID)
	if err != nil {
		return err
	}
	serverNames, err := s.serverNames(ctx, userID)
	if err != nil {
		return err
	}
	canRun, err := s.canRun(ctx, byID)
	if err != nil {
		return err
	}
	vc := roles.Context{Nodes: byID, Looks: looks, Skills: skillNames, McpServers: mcpChoices, Servers: serverNames, CanRun: canRun, Saved: known}
	problems := roles.Validate(list, vc)
	if defaults != nil {
		problems = append(problems, roles.ValidateDefaults(*defaults)...)
	}
	if len(problems) > 0 {
		return rolesInvalid(problems)
	}
	err = s.store.Tx(ctx, func(tx *store.Store) error {
		if defaults != nil {
			if err := tx.SaveUserRoleDefaults(ctx, userID, *defaults); err != nil {
				return err
			}
		}
		return tx.ReplaceRoles(ctx, userID, list)
	})
	if err != nil {
		return err
	}
	s.auditBypass(ctx, userID, known, list)
	s.auditCommands(ctx, userID, known, list)
	if err := s.hooks.RolesSaved(ctx, userID); err != nil {
		// The roles are saved: the next save syncs the coordinator and lead models again.
		s.log.Warn("sync role models after saving roles", "user_id", userID, "err", err)
	}
	return nil
}

// auditCommands records every saved role whose custom or hidden platform commands changed.
func (s *Server) auditCommands(ctx context.Context, userID string, before map[string]store.Role, after []store.Role) {
	for _, r := range after {
		old := before[r.ID]
		if reflect.DeepEqual(nonNil(old.Commands), nonNil(r.Commands)) && slices.Equal(old.HiddenCommands, r.HiddenCommands) {
			continue
		}
		names := make([]string, len(r.Commands))
		for i, c := range r.Commands {
			names[i] = c.Name
		}
		s.audit(ctx, userID, "role_commands_change", "role", r.ID, map[string]any{"role": r.Role, "commands": names, "hidden": r.HiddenCommands})
	}
}

func nonNil(list []store.CustomCommand) []store.CustomCommand {
	if list == nil {
		return []store.CustomCommand{}
	}
	return list
}

func rolesInvalid(problems []roles.Problem) error {
	fields := make([]FieldError, len(problems))
	for i, p := range problems {
		fields[i] = FieldError{Path: p.Path, Message: p.Message, Text: p.Text}
	}
	if t := problems[0].Text; t != nil {
		return failMsg(http.StatusUnprocessableEntity, "validation", *t).(*APIError).withFields(fields)
	}
	return invalid(fields, problems[0].Message)
}

// auditBypass records every saved role switched from ask to bypass (skip_permissions_on, the
// action name of v2.0). bypass is the default, so new roles are not recorded.
func (s *Server) auditBypass(ctx context.Context, userID string, before map[string]store.Role, after []store.Role) {
	for _, r := range after {
		if r.PermissionMode == store.PermBypass && before[r.ID].PermissionMode == store.PermAsk {
			s.audit(ctx, userID, "skip_permissions_on", "role", r.ID, map[string]string{"role": r.Role})
		}
	}
}

type presetsOutput struct {
	Body struct {
		Roles []store.Role `json:"roles"`
	}
}

func (s *Server) rolePresets(ctx context.Context, _ *struct{}) (*presetsOutput, error) {
	if _, err := requireUser(ctx); err != nil {
		return nil, err
	}
	out := &presetsOutput{}
	out.Body.Roles = roles.Presets(s.currentLooks(ctx))
	return out, nil
}

func (s *Server) randomLook(ctx context.Context, _ *randomLookInput) (*lookOutput, error) {
	if _, err := requireUser(ctx); err != nil {
		return nil, err
	}
	return &lookOutput{Body: roles.RandomLook(s.currentLooks(ctx), rand.New(rand.NewPCG(rand.Uint64(), rand.Uint64())))}, nil
}

func (s *Server) rolesYAML(ctx context.Context, userID string) (string, error) {
	list, err := s.ensureRoles(ctx, userID)
	if err != nil {
		return "", err
	}
	byID, _, err := s.nodeMaps(ctx, userID)
	if err != nil {
		return "", err
	}
	names := map[string]string{}
	for id, n := range byID {
		names[id] = n.Name
	}
	defaults, err := s.store.UserRoleDefaults(ctx, userID)
	if err != nil {
		return "", err
	}
	return roles.ToYAML(list, defaults, names)
}

func (s *Server) getRolesYAML(ctx context.Context, _ *struct{}) (*yamlOutput, error) {
	p, err := requireUser(ctx)
	if err != nil {
		return nil, err
	}
	text, err := s.rolesYAML(ctx, p.User.ID)
	out := &yamlOutput{}
	out.Body.YAML = text
	return out, err
}

func (s *Server) saveYAML(ctx context.Context, userID, text string) ([]string, error) {
	_, byName, err := s.nodeMaps(ctx, userID)
	if err != nil {
		return nil, err
	}
	parsed, err := roles.FromYAML(text, byName)
	if err != nil {
		return nil, failErr(http.StatusUnprocessableEntity, "validation", err)
	}
	current, err := s.store.Roles(ctx, userID)
	if err != nil {
		return nil, err
	}
	keepIDs(parsed.Roles, current)
	return parsed.Report, s.replaceRoles(ctx, userID, parsed.Roles, parsed.Defaults)
}

// keepIDs matches YAML roles to saved ones by role key so links survive a YAML save.
func keepIDs(next, current []store.Role) {
	byKey := map[string]string{}
	for _, r := range current {
		byKey[r.Role] = r.ID
	}
	for i := range next {
		next[i].ID = byKey[next[i].Role]
	}
}

func (s *Server) saveRolesYAML(ctx context.Context, in *yamlInput) (*rolesOutput, error) {
	p, err := requireUser(ctx)
	if err != nil {
		return nil, err
	}
	report, err := s.saveYAML(ctx, p.User.ID, in.Body.YAML)
	if err != nil {
		return nil, err
	}
	out, err := s.getRoles(ctx, nil)
	if out != nil {
		out.Body.Report = report
	}
	return out, err
}
