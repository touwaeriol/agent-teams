-- +goose Up
-- Commits whose CI runs in the background (delivery ci.mode = background, #104): the merge loop
-- reads their checks until they conclude and tells the lead (or, once the thread ended or for a
-- merged pull request's merge commit, the coordinator) about a failure, once per commit.
-- sha '' is a merged pull request whose merge commit is not known yet (pr_number).
CREATE TABLE IF NOT EXISTS at_ci_watch (
    id         BIGSERIAL PRIMARY KEY,
    project_id TEXT NOT NULL REFERENCES at_projects(id) ON DELETE CASCADE,
    thread_id  TEXT NOT NULL REFERENCES at_threads(id) ON DELETE CASCADE,
    repo       TEXT NOT NULL,
    sha        TEXT NOT NULL DEFAULT '',
    pr_number  INT,
    kind       TEXT NOT NULL CHECK (kind IN ('branch','merged')),
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    settled_at TIMESTAMPTZ,
    UNIQUE (thread_id, repo, sha)
);
CREATE INDEX IF NOT EXISTS at_ci_watch_open ON at_ci_watch (id) WHERE settled_at IS NULL;

-- +goose Down
DROP TABLE IF EXISTS at_ci_watch;
