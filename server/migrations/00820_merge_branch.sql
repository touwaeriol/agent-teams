-- +goose Up
-- merge_branch (#119, docs/v2/subagents.md §6): a lead's merge of a run's branch is recorded in
-- at_merge_queue with the thread-local handle mg<n> (one row per repository, all with the same
-- handle) with the branch it merges into (target_branch, '' = the thread branch). Rows with a
-- handle belong to merge_branch, not to the task merge queue.
ALTER TABLE at_merge_queue ADD COLUMN handle TEXT;
ALTER TABLE at_merge_queue ADD COLUMN target_branch TEXT NOT NULL DEFAULT '';
CREATE INDEX at_merge_queue_handle ON at_merge_queue (thread_id, handle) WHERE handle IS NOT NULL;

-- +goose Down
DROP INDEX IF EXISTS at_merge_queue_handle;
ALTER TABLE at_merge_queue DROP COLUMN IF EXISTS target_branch;
ALTER TABLE at_merge_queue DROP COLUMN IF EXISTS handle;
