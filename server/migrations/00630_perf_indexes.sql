-- +goose Up
-- Per-thread lookups of the thread view (core.ThreadViewOf, built for every thread of the list,
-- /waiting, /overview and each thread event) that had no index on thread_id (#75):
--   at_usage         threadCost (sum(cost_usd) WHERE thread_id) and GET /threads/{tid}/usage
--   at_deliverables  ThreadCountsOf (count WHERE thread_id) and the thread's newest deliverable
--                    (Deliverables with ThreadID: ORDER BY id DESC LIMIT n)
--   at_questions     ThreadCountsOf / ThreadQuestionsWaiting / ThreadOpenApprovals and the restart
--                    sweep (WHERE thread_id AND status = 'open')
--   at_agent_sessions ThreadParticipants / ThreadWorkers (EXISTS ... employee_id AND thread_id) and
--                    the restart sweep (JOIN / NOT EXISTS on thread_id); thread_id leads so the
--                    thread-only lookups (and ON DELETE SET NULL) use it too.
CREATE INDEX IF NOT EXISTS at_usage_thread ON at_usage (thread_id) WHERE thread_id IS NOT NULL;
CREATE INDEX IF NOT EXISTS at_deliverables_thread ON at_deliverables (thread_id, id DESC) WHERE thread_id IS NOT NULL;
CREATE INDEX IF NOT EXISTS at_questions_thread_open ON at_questions (thread_id) WHERE status = 'open';
CREATE INDEX IF NOT EXISTS at_agent_sessions_thread ON at_agent_sessions (thread_id, employee_id) WHERE thread_id IS NOT NULL;
-- The message a session.send carried: MessageByMsgID, MarkDelivered, the node gateway's owner
-- lookup and the pending-sends replay all filter meta->>'msg_id' = .... 00040's index of the same
-- name was partial on meta ? 'msg_id', which the planner cannot infer from that filter, so it was
-- never used (a seq scan of at_messages); it is rebuilt partial on IS NOT NULL, which the equality
-- implies.
DROP INDEX IF EXISTS at_messages_msg_id;
CREATE INDEX at_messages_msg_id ON at_messages ((meta->>'msg_id')) WHERE meta->>'msg_id' IS NOT NULL;

-- +goose Down
DROP INDEX IF EXISTS at_messages_msg_id;
CREATE INDEX at_messages_msg_id ON at_messages ((meta->>'msg_id')) WHERE meta ? 'msg_id';
DROP INDEX IF EXISTS at_agent_sessions_thread;
DROP INDEX IF EXISTS at_questions_thread_open;
DROP INDEX IF EXISTS at_deliverables_thread;
DROP INDEX IF EXISTS at_usage_thread;
