-- +goose Up
-- Which runtime built-in tools a role's writing sessions get (#96): all (the default, every
-- built-in tool), allow (only tools) or deny (all but tools). Sent to the node in AgentSpec.
ALTER TABLE at_roles ADD COLUMN IF NOT EXISTS builtin_tools JSONB NOT NULL DEFAULT '{"mode":"all","tools":[]}'::jsonb;

-- +goose Down
ALTER TABLE at_roles DROP COLUMN IF EXISTS builtin_tools;
