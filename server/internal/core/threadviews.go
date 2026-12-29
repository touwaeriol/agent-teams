package core

import (
	"cmp"
	"context"
	"path"
	"slices"
	"strings"
	"time"

	"github.com/touwaeriol/agent-teams/server/internal/store"
	"gorm.io/gorm"
)

// ThreadViewsOf builds the ThreadViews of threads (same order) with a fixed number of queries:
// each kind of data is read for every thread at once, whatever the number of threads.
func (s *Store) ThreadViewsOf(ctx context.Context, q DB, ts []Thread) ([]ThreadView, error) {
	vs := make([]ThreadView, len(ts))
	if len(ts) == 0 {
		return vs, nil
	}
	for i, t := range ts {
		vs[i] = baseView(t)
	}
	b := viewBatch{s: s, ctx: ctx, q: q, ts: ts, vs: vs, ids: threadIDs(ts)}
	for _, fill := range []func() error{b.parents, b.members, b.mainTasks, b.counts, b.repos, b.leadLasts,
		b.costs, b.activity, b.dispatches, b.sessions, b.leadBackground, b.queuePositions, b.phases} {
		if err := fill(); err != nil {
			return nil, err
		}
	}
	return vs, nil
}

// ThreadViewOf builds the full ThreadView of one thread.
func (s *Store) ThreadViewOf(ctx context.Context, q DB, t Thread) (ThreadView, error) {
	vs, err := s.ThreadViewsOf(ctx, q, []Thread{t})
	if err != nil {
		return ThreadView{}, err
	}
	return vs[0], nil
}

// baseView is the part of a ThreadView the thread row holds.
func baseView(t Thread) ThreadView {
	return ThreadView{ID: t.ID, ProjectID: t.ProjectID, No: t.No, Title: t.Title, Brief: t.Brief, Status: t.Status,
		PauseReason: t.PauseReason, Branch: t.Branch, BaseBranch: t.BaseBranch, PRNumber: t.PRNumber, PRURL: t.PRURL,
		PRState: t.PRState, MergeError: t.MergeError, Summary: t.Summary, AutoApprove: t.AutoApprove, OpenedBy: t.OpenedBy,
		CreatedAt: t.CreatedAt, UpdatedAt: t.UpdatedAt, StartedAt: t.StartedAt, FinishedAt: t.FinishedAt,
		PinnedAt: t.PinnedAt, RemindAt: t.RemindAt, RemindedAt: t.RemindedAt, FinishReadyAt: t.FinishNudgedAt,
		StallNudgedAt: t.StallNudgedAt, StalledAt: t.StalledAt, LastActivityAt: t.UpdatedAt, Solo: t.Solo(),
		Goal: t.GoalOrTitle(), MilestoneID: t.MilestoneID, Flows: flowsView(t.Flows), StatusSince: *cmp.Or(t.StatusSince, t.FinishedAt, &t.UpdatedAt)}
}

// viewBatch fills vs[i] (the view of ts[i]) one kind of data at a time.
type viewBatch struct {
	s   *Store
	ctx context.Context
	q   DB
	ts  []Thread
	vs  []ThreadView
	ids []string
}

func threadIDs(ts []Thread) []string {
	ids := make([]string, len(ts))
	for i, t := range ts {
		ids[i] = t.ID
	}
	return ids
}

// orEmpty keeps lists rendered as [] rather than null.
func orEmpty[T any](l []T) []T {
	if l == nil {
		return []T{}
	}
	return l
}

func (b viewBatch) parents() error {
	var ids []string
	for _, t := range b.ts {
		if t.ParentID != nil {
			ids = append(ids, *t.ParentID)
		}
	}
	nos, err := ThreadNos(b.ctx, b.q, ids)
	for i, t := range b.ts {
		if no, ok := nos[deref(t.ParentID)]; ok {
			b.vs[i].ParentNo = &no
		}
	}
	return err
}

func (b viewBatch) members() error {
	m, err := b.s.threadBriefs(b.ctx, b.q, b.ids)
	for i, t := range b.ts {
		b.vs[i].Members = orEmpty(m[t.ID])
	}
	return err
}

func (b viewBatch) mainTasks() error {
	m, err := mainTaskViews(b.ctx, b.q, b.ids)
	for i, t := range b.ts {
		b.vs[i].MainTasks = orEmpty(m[t.ID])
	}
	return err
}

func (b viewBatch) counts() error {
	m, err := ThreadCountsByID(b.ctx, b.q, b.ts)
	for i, t := range b.ts {
		b.vs[i].Counts = m[t.ID]
		b.vs[i].Delivery = DeliveryOfThread(t)
		b.vs[i].MergePolicy = legacyPolicy(b.vs[i].Delivery)
	}
	return err
}

// flowsView is the recorded flows for a client; one recorded by 2.2.4 has no ci (checks) and has a delivery step.
func flowsView(flows []ThreadFlow) []ThreadFlow {
	out := orEmpty(slices.Clone(flows))
	for i := range out {
		out[i].CI = ciModes.known(out[i].CI)
	}
	return out
}

// legacyPolicy is ThreadView.merge_policy: clients from before delivery judge by it whether the
// thread waits for the user's acceptance, and do not know report.
func legacyPolicy(d ThreadDelivery) string {
	if d.Value == DeliverReport {
		return DeliverPR
	}
	return d.Value
}

// phases runs last: PhaseOf reads the rest of the view.
func (b viewBatch) phases() error {
	for i := range b.vs {
		b.vs[i].Phase = PhaseOf(b.vs[i])
	}
	return nil
}

func (b viewBatch) repos() error {
	rows, err := find[ThreadRepo](threadRepos(b.ctx, b.q).Where("thread_id IN ?", b.ids).Order("thread_id, created_at, repo"))
	m := map[string][]ThreadRepoView{}
	for _, r := range rows {
		m[r.ThreadID] = append(m[r.ThreadID], r.View())
	}
	for i, t := range b.ts {
		b.vs[i].Repos = orEmpty(m[t.ID])
	}
	return err
}

func (b viewBatch) leadLasts() error {
	m, err := leadLasts(b.ctx, b.q, b.ids)
	for i, t := range b.ts {
		b.vs[i].LeadLast = m[t.ID]
	}
	return err
}

func (b viewBatch) costs() error {
	var rows []struct {
		ThreadID string
		Cost     *float64
	}
	err := b.q.Gorm(b.ctx).Table("at_usage").Select("thread_id, sum(cost_usd)::float8 AS cost").
		Where("thread_id IN ?", b.ids).Group("thread_id").Find(&rows).Error
	m := map[string]*float64{}
	for _, r := range rows {
		m[r.ThreadID] = r.Cost
	}
	for i, t := range b.ts {
		b.vs[i].CostUSDEst = m[t.ID]
	}
	return err
}

// activity fills each thread's newest deliverable (hosted images are not deliverables any more)
// and when anything last happened in it (state change, message, deliverable).
func (b viewBatch) activity() error {
	ds, err := find[Deliverable](deliverables(b.ctx, b.q).Select("DISTINCT ON (d.thread_id) d.*").
		Where("d.thread_id IN ?", b.ids).Where(notImageDeliverable).Order("d.thread_id, d.id DESC"))
	if err != nil {
		return err
	}
	var msgs []struct {
		ID        string
		CreatedAt time.Time
	}
	if err := newestMessages(b.ctx, b.q, b.ids, "created_at", "").Scan(&msgs).Error; err != nil {
		return err
	}
	last := map[string]time.Time{}
	for _, m := range msgs {
		last[m.ID] = m.CreatedAt
	}
	latest := map[string]Deliverable{}
	for _, d := range ds {
		latest[deref(d.ThreadID)] = d
	}
	for i, t := range b.ts {
		v := &b.vs[i]
		if d, ok := latest[t.ID]; ok {
			no := t.No
			dv := DeliverableViewWith(d, &no)
			v.LatestDeliverable = &dv
			v.LastActivityAt = later(v.LastActivityAt, d.UpdatedAt)
		}
		v.LastActivityAt = later(v.LastActivityAt, last[t.ID])
	}
	return nil
}

func later(a, b time.Time) time.Time {
	if b.After(a) {
		return b
	}
	return a
}

// dispatches fills each thread's hand-over (DispatchOf) with its source message's attachments
// marked expired.
func (b viewBatch) dispatches() error {
	var srcIDs []int64
	for i, t := range b.ts {
		if b.vs[i].Dispatch = dispatchBase(t); b.vs[i].Dispatch != nil && t.SourceMessageID != nil {
			srcIDs = append(srcIDs, *t.SourceMessageID)
		}
	}
	if len(srcIDs) == 0 {
		return nil
	}
	msgs, err := find[Message](b.q.Gorm(b.ctx).Where("id IN ?", srcIDs))
	if err != nil {
		return err
	}
	byID := map[int64]Message{}
	for _, m := range msgs {
		byID[m.ID] = m
	}
	var lists [][]AttachmentRef
	for i, t := range b.ts {
		d := b.vs[i].Dispatch
		if d == nil || t.SourceMessageID == nil {
			continue
		}
		if m, ok := byID[*t.SourceMessageID]; ok {
			d.Source = &DispatchSource{MessageID: m.ID, Content: m.Content, Attachments: orEmpty(AttachmentsOf(m)), CreatedAt: m.CreatedAt}
			lists = append(lists, d.Source.Attachments)
		}
	}
	// The page shows expired ones without probing each card (#58).
	return MarkExpiredRefs(b.ctx, b.q, lists...)
}

// dispatchBase is the thread's hand-over without its source message. Nil when the brief is
// empty or is the user's forwarded messages (their copies are already in the conversation) or
// the first message of a session (recorded as the user's message).
func dispatchBase(t Thread) *ThreadDispatch {
	if strings.TrimSpace(t.Brief) == "" || t.ForwardedBrief || t.Solo() {
		return nil
	}
	return &ThreadDispatch{OpenedBy: t.OpenedBy, At: t.CreatedAt}
}

// sessions fills a session's (solo) thread with its lead's latest agent session.
func (b viewBatch) sessions() error {
	leads := map[string]int{}     // lead employee id → view index
	agents := map[string]string{} // lead employee id → its agent (EmployeeBrief.AgentID)
	var empIDs []string
	for i := range b.vs {
		if l := soloLead(b.vs[i]); l.ID != "" {
			leads[l.ID], agents[l.ID] = i, l.AgentID
			empIDs = append(empIDs, l.ID)
		}
	}
	if len(empIDs) == 0 {
		return nil
	}
	ss, err := find[AgentSession](sessions(b.ctx, b.q).Select("DISTINCT ON (employee_id) *").
		Where("employee_id IN ?", empIDs).Order("employee_id, opened_at DESC"))
	if err != nil {
		return err
	}
	roots, err := nodeRoots(b.ctx, b.q, ss)
	for _, s := range ss {
		b.vs[leads[s.EmployeeID]].Session = &ThreadSession{NodeID: s.NodeID, Runtime: s.Runtime, AgentID: agents[s.EmployeeID], State: s.State,
			Cwd: nodePath(roots, s.NodeID, s.Cwd), ContextUsed: s.ContextUsed, ContextMax: s.ContextMax}
	}
	return err
}

// leadBackground fills the background tasks of each lead's live sessions (members are filled).
func (b viewBatch) leadBackground() error {
	leads := map[string]int{} // lead employee id → view index
	var empIDs []string
	for i := range b.vs {
		if ThreadEnded(b.vs[i].Status) {
			continue
		}
		if l := leadOf(b.vs[i]); l != nil {
			leads[l.ID] = i
			empIDs = append(empIDs, l.ID)
		}
	}
	if len(empIDs) == 0 {
		return nil
	}
	var rows []struct {
		EmployeeID string
		N          int
	}
	err := sessions(b.ctx, b.q).Select("employee_id, sum(background_tasks) AS n").
		Where("employee_id IN ? AND state IN ('active','turn_running') AND background_tasks > 0", empIDs).Group("employee_id").Scan(&rows).Error
	for _, r := range rows {
		b.vs[leads[r.EmployeeID]].LeadBackgroundTasks = r.N
	}
	return err
}

// soloLead is the lead of a session's thread (zero for other threads or none).
func soloLead(v ThreadView) EmployeeBrief {
	if !v.Solo {
		return EmployeeBrief{}
	}
	for _, m := range v.Members {
		if m.Tier == "lead" {
			return m
		}
	}
	return EmployeeBrief{}
}

// nodeRoots maps the nodes of the sessions to the root they reported (hello.root).
func nodeRoots(ctx context.Context, q DB, ss []AgentSession) (map[string]string, error) {
	roots := map[string]string{}
	var ids []string
	for _, s := range ss {
		if s.NodeID != nil {
			ids = append(ids, *s.NodeID)
		}
	}
	if len(ids) == 0 {
		return roots, nil
	}
	var rows []struct{ ID, Root string }
	err := q.Gorm(ctx).Table("at_nodes").Select("id, COALESCE(last_hello->>'root', '') AS root").Where("id IN ?", ids).Find(&rows).Error
	for _, r := range rows {
		roots[r.ID] = r.Root
	}
	return roots, err
}

// nodePath is rel (relative to the daemon root) as an absolute path on the node, when the node
// reported its root (hello.root); rel as is otherwise.
func nodePath(roots map[string]string, nodeID *string, rel string) string {
	root := roots[deref(nodeID)]
	if nodeID == nil || rel == "" || strings.HasPrefix(rel, "/") || !strings.HasPrefix(root, "/") {
		return rel
	}
	return path.Join(root, rel)
}

// queuePositions fills each queued thread's place in its user's queue.
func (b viewBatch) queuePositions() error {
	var ids, users []string
	var created []time.Time
	var nos []int
	for _, t := range b.ts {
		if t.Status == "queued" {
			ids, users, created, nos = append(ids, t.ID), append(users, t.UserID), append(created, t.CreatedAt), append(nos, t.No)
		}
	}
	if len(ids) == 0 {
		return nil
	}
	rows, err := store.Query(b.ctx, b.q, `SELECT q.id, (SELECT count(*) FROM at_threads x WHERE x.user_id = q.user_id
		AND x.status = 'queued' AND (x.created_at, x.no) < (q.created_at, q.no))
		FROM unnest($1::text[], $2::text[], $3::timestamptz[], $4::int[]) AS q(id, user_id, created_at, no)`, ids, users, created, nos)
	pos, err := collect(rows, err, scanIDCount)
	m := map[string]int{}
	for _, p := range pos {
		m[p.id] = p.n
	}
	for i, t := range b.ts {
		if n, ok := m[t.ID]; ok {
			b.vs[i].QueuePosition = &n
		}
	}
	return err
}

type idCount struct {
	id string
	n  int
}

func scanIDCount(r Scanner) (idCount, error) {
	var c idCount
	return c, r.Scan(&c.id, &c.n)
}

// ThreadNos maps thread ids to their numbers (unknown ids are left out).
func ThreadNos(ctx context.Context, q DB, ids []string) (map[string]int, error) {
	out := map[string]int{}
	if len(ids) == 0 {
		return out, nil
	}
	var rows []struct {
		ID string
		No int
	}
	err := threads(ctx, q).Select("id, no").Where("id IN ?", ids).Find(&rows).Error
	for _, r := range rows {
		out[r.ID] = r.No
	}
	return out, err
}

// ThreadNosOf reads the numbers of the threads items point to (threadOf: the item's thread id,
// nil for none) in one query and returns the lookup (nil: no thread, or an unknown one).
func ThreadNosOf[T any](ctx context.Context, q DB, items []T, threadOf func(T) *string) (func(T) *int, error) {
	var ids []string
	for _, it := range items {
		if id := threadOf(it); id != nil {
			ids = append(ids, *id)
		}
	}
	nos, err := ThreadNos(ctx, q, ids)
	return func(it T) *int {
		if no, ok := nos[deref(threadOf(it))]; ok {
			return &no
		}
		return nil
	}, err
}

func leadLasts(ctx context.Context, q DB, threadIDs []string) (map[string]*LeadLast, error) {
	var rows []struct {
		ID       string
		LeadLast `gorm:"embedded"`
	}
	err := newestMessages(ctx, q, threadIDs, "content AS text, created_at AS at", " AND role = 'leader'").Scan(&rows).Error
	out := map[string]*LeadLast{}
	for i := range rows {
		out[rows[i].ID] = &rows[i].LeadLast
	}
	return out, err
}

// newestMessages selects cols (and the conversation as id) of each conversation's newest message
// matching cond: a backward scan of at_messages_conversation (conversation_id, id) that stops at
// the first match, instead of reading every message of the conversations (ids grow with time).
func newestMessages(ctx context.Context, q DB, conversationIDs []string, cols, cond string) *gorm.DB {
	return store.Raw(ctx, q, `SELECT c.id, m.* FROM unnest($1::text[]) AS c(id)
		CROSS JOIN LATERAL (SELECT `+cols+` FROM at_messages WHERE conversation_id = c.id`+cond+`
		ORDER BY id DESC LIMIT 1) m`, conversationIDs)
}
