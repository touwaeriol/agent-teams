-- +goose Up
-- Role templates tick the remote servers their employees may reach (by name); projects take them
-- at creation and on "更新所有项目的服务器权限". Existing templates start from what
-- their projects grant (grantable roles only: member, not read-only).
ALTER TABLE at_roles ADD COLUMN IF NOT EXISTS servers TEXT[] NOT NULL DEFAULT '{}';
UPDATE at_roles t SET servers = g.names
  FROM (SELECT ps.user_id, gr.role, array_agg(DISTINCT r.name ORDER BY r.name) AS names
          FROM at_project_server_grants gr
          JOIN at_project_servers ps ON ps.project_id = gr.project_id AND ps.server_id = gr.server_id
          JOIN at_remote_servers r ON r.id = ps.server_id
         GROUP BY ps.user_id, gr.role) g
 WHERE t.project_id IS NULL AND t.user_id = g.user_id AND t.role = g.role
   AND t.tier = 'member' AND NOT COALESCE(t.read_only, false) AND t.gate NOT IN ('review', 'decision');

-- +goose Down
ALTER TABLE at_roles DROP COLUMN IF EXISTS servers;
