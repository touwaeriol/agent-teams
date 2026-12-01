-- +goose Up
-- Projects keep a fixed order that only the user's drag changes (#88): sort_order ascending,
-- pinned ones first. Existing projects start newest-created first; activity no longer reorders.
ALTER TABLE at_projects ADD COLUMN IF NOT EXISTS sort_order BIGINT NOT NULL DEFAULT 0;
UPDATE at_projects p SET sort_order = o.n
FROM (SELECT id, row_number() OVER (PARTITION BY user_id ORDER BY created_at DESC, id) - 1 AS n
      FROM at_projects) o
WHERE p.id = o.id;

-- +goose Down
ALTER TABLE at_projects DROP COLUMN IF EXISTS sort_order;
