-- +goose Up
-- The last node.upgrade asked of the node and its progress (platform.NodeUpgradeState, #118 G6):
-- kept across control-plane restarts so a wait_idle update still shows its outcome. NULL when none.
ALTER TABLE at_nodes ADD COLUMN IF NOT EXISTS upgrade JSONB;

-- +goose Down
ALTER TABLE at_nodes DROP COLUMN IF EXISTS upgrade;
