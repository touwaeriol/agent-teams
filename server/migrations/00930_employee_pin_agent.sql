-- +goose Up
-- The role agent a coordinator or thread lead was switched to (#143), NULL = none (its role's
-- first enabled agent, load-balanced). A snapshot of the agent {id, runtime, model, node_ids} plus
-- the switch's state: session = the logical session running on it ('' = the next session the
-- employee opens takes it; a later session that does not resume that one clears the pin, so a
-- switch lasts one session), from / how for the model_switched card, transcript = the old
-- session's transcript being read on its node (cross-runtime switch in progress).
ALTER TABLE at_employees ADD COLUMN pin_agent JSONB;

-- +goose Down
ALTER TABLE at_employees DROP COLUMN pin_agent;
