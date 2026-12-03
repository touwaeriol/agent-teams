-- +goose Up
-- System events (#105): the platform's messages become role system, kind event with meta.event
-- {type, title, status?, quote?, ref?} (core.SystemEvent), so the chat draws them as compact
-- lines and no longer as the user's bubbles. This backfills the rows written before: scheduled
-- posts (role user with system_post or schedule_id), deliverable comments (role user,
-- meta.deliverable_id) and the platform notes (role system) with a fixed head. The rules mirror
-- core.EventFromText (keep the two in step). The original role, kind and author go into
-- meta.event.legacy_* for Down; rows already events are left alone, so running it again
-- changes nothing. Relays ([Message from thread …], subthread reports) keep their cards.
-- +goose StatementBegin
-- A role=user row is picked by its meta only (a scheduled post: system_post / schedule_id; a
-- deliverable comment: deliverable_id), never by its text, so the user's own words (even one
-- starting "[Task ") and forwarded copies stay; the fixed heads only pick role=system notes.
WITH picked AS (
  SELECT id, role, kind, author, content, meta,
    role = 'user' AND (jsonb_exists(meta, 'system_post') OR jsonb_exists(meta, 'schedule_id')) AS post,
    role = 'user' AND jsonb_exists(meta, 'deliverable_id') AND NOT jsonb_exists(meta, 'system_post')
      AND NOT jsonb_exists(meta, 'schedule_id') AS cmt
  FROM at_messages
  WHERE kind IN ('chat', 'note') AND (
    (role = 'user' AND (jsonb_exists(meta, 'system_post') OR jsonb_exists(meta, 'schedule_id') OR jsonb_exists(meta, 'deliverable_id')))
    OR (role = 'system' AND author = 'platform' AND kind = 'note'
      AND content ~ '^(【定时唤醒：|【定时任务：|\[Thread #|\[Task t|\[Meeting m|\[Answer to q|\[Question q|\[Permission request q|（平台）|\[交付物批注\] )'
      -- meeting talk ("[Meeting mN · dev-1]\n…", the transcript "[Meeting mN · 目前的记录]\n…") is the
      -- attendees' words and stays a note, as new talk does; the platform's meeting notes (a space
      -- after the bracket) become events
      AND content !~ '^\[Meeting m\d+[^\]\n]*\]\n'))
),
src AS (
  SELECT id, role, kind, author, content, meta, post, cmt,
    regexp_match(content, '^【定时(唤醒|任务)：([^】]*)】([^\n]*)') AS sch,
    CASE WHEN role = 'system' THEN regexp_match(content, '^(（平台）)?\[Thread #(\d+) · ([^\]\n]*)\](.?)') END AS th,
    CASE WHEN role = 'system' THEN regexp_match(content, '^\[Task (t\d+)([^\]\n]*)\]') END AS tk,
    CASE WHEN role = 'system' THEN regexp_match(content, '^\[Meeting (m\d+)([^\]\n]*)\]') END AS mt,
    CASE WHEN role = 'system' THEN regexp_match(content, '^\[Answer to (q\d+)\](.*)$') END AS an,
    CASE WHEN role = 'system' THEN regexp_match(content, '^\[(Question|Permission request) (q\d+) from ([^\]\n]*)\]') END AS qu,
    CASE WHEN NOT post THEN regexp_match(content, '^\[交付物批注\] 对「([^」]*)」( 第 \d+ 版)?的批注：(.*)$') END AS cm,
    btrim(regexp_replace(btrim(content), '^(（平台）|\[平台\])\s*', '')) AS plain
  FROM picked
),
task AS (
  SELECT id, rest, last, (last IN ('done', 'failed', 'cancelled', 'blocked')) AS final
  FROM (SELECT id, regexp_replace(tk[2], '^ · ', '') AS rest, regexp_replace(regexp_replace(tk[2], '^ · ', ''), '^.* · ', '') AS last
    FROM src WHERE tk IS NOT NULL) x
),
ev AS (
  SELECT s.id, s.role, s.kind, s.author, s.meta,
    CASE
      WHEN s.post THEN CASE WHEN s.sch[1] = '唤醒' THEN 'wake' ELSE 'schedule' END
      WHEN s.cmt THEN 'comment'
      WHEN s.sch IS NOT NULL THEN CASE s.sch[1] WHEN '唤醒' THEN 'wake' ELSE 'schedule' END
      WHEN s.th IS NOT NULL AND s.th[1] IS NULL AND s.th[4] IN ('', E'\n') THEN 'brief'
      WHEN s.th IS NOT NULL AND s.th[1] IS NULL AND s.th[4] = ' ' AND s.th[3] LIKE '% · %' THEN 'thread_status'
      WHEN s.th IS NOT NULL THEN 'check'
      WHEN s.tk IS NOT NULL AND jsonb_exists(s.meta, 'task_id') THEN 'brief'
      WHEN s.tk IS NOT NULL THEN 'task'
      WHEN s.mt IS NOT NULL THEN 'meeting'
      WHEN s.an IS NOT NULL THEN 'answer'
      WHEN s.qu IS NOT NULL THEN CASE s.qu[1] WHEN 'Question' THEN 'question' ELSE 'permission' END
      WHEN s.cm IS NOT NULL THEN 'comment'
      WHEN jsonb_exists(s.meta, 'stalled') THEN 'check'
      ELSE 'notice'
    END AS type,
    CASE
      WHEN s.post THEN COALESCE(s.meta->>'schedule_name', s.sch[2], split_part(s.content, E'\n', 1))
      WHEN s.cmt THEN COALESCE('「' || s.cm[1] || '」' || COALESCE(s.cm[2], ''), split_part(s.content, E'\n', 1))
      WHEN s.sch IS NOT NULL THEN s.sch[2]
      WHEN s.th IS NOT NULL AND s.th[1] IS NULL AND s.th[4] = ' ' AND s.th[3] LIKE '% · %'
        THEN '#' || s.th[2] || ' ' || regexp_replace(s.th[3], ' · [^·]*$', '')
      WHEN s.th IS NOT NULL THEN '#' || s.th[2] || ' ' || s.th[3]
      WHEN s.tk IS NOT NULL THEN s.tk[1] || CASE
        WHEN t.final AND t.rest = t.last THEN ''
        WHEN t.final THEN ' · ' || left(t.rest, char_length(t.rest) - char_length(t.last) - 3)
        WHEN t.rest = '' THEN ''
        ELSE ' · ' || t.rest END
      WHEN s.mt IS NOT NULL THEN s.mt[1] || s.mt[2]
      WHEN s.an IS NOT NULL THEN s.an[1]
      WHEN s.qu IS NOT NULL THEN s.qu[2] || ' · ' || s.qu[3]
      WHEN s.cm IS NOT NULL THEN '「' || s.cm[1] || '」' || COALESCE(s.cm[2], '')
      WHEN jsonb_exists(s.meta, 'stalled') THEN '守护进程重启后检查：没有成员在工作'
      WHEN jsonb_exists(s.meta, 'resume_cut') THEN '会话中断，继续未完成的工作'
      ELSE COALESCE(substring(s.plain from '^\[([^\]\n]+)\]'), split_part(s.plain, E'\n', 1))
    END AS title,
    CASE
      WHEN s.sch IS NOT NULL AND s.sch[3] LIKE '%（原定 %' THEN 'late'
      WHEN s.th IS NOT NULL AND s.th[1] IS NULL AND s.th[4] = ' ' AND s.th[3] LIKE '% · %' THEN regexp_replace(s.th[3], '^.* · ', '')
      WHEN s.tk IS NOT NULL AND NOT jsonb_exists(s.meta, 'task_id') AND t.final THEN t.last
    END AS status,
    CASE
      WHEN s.an IS NOT NULL THEN btrim(s.an[2], E' \n')
      WHEN s.cm IS NOT NULL THEN btrim(regexp_replace(s.cm[3], '\n(（这一版由 |改稿：).*$', ''), E' \n')
      WHEN s.cmt THEN s.content
    END AS quote,
    jsonb_strip_nulls(jsonb_build_object(
      'thread_no', CASE WHEN s.th IS NOT NULL THEN s.th[2]::int END,
      'schedule_id', s.meta->>'schedule_id',
      'task_id', COALESCE(s.tk[1], s.meta->>'result_task'),
      'meeting_id', COALESCE(s.mt[1], s.meta->>'meeting_id'),
      'question_id', COALESCE(s.an[1], s.qu[2]),
      'deliverable_id', CASE WHEN s.cmt OR s.cm IS NOT NULL THEN s.meta->>'deliverable_id' END)) AS ref
  FROM src s LEFT JOIN task t ON t.id = s.id
)
UPDATE at_messages m SET role = 'system', kind = 'event',
  author = CASE ev.type WHEN 'comment' THEN m.author ELSE 'platform' END,
  meta = m.meta || jsonb_build_object('event', jsonb_strip_nulls(jsonb_build_object(
    'type', ev.type,
    'title', CASE WHEN char_length(btrim(split_part(ev.title, E'\n', 1))) > 80
      THEN left(btrim(split_part(ev.title, E'\n', 1)), 79) || '…' ELSE btrim(split_part(ev.title, E'\n', 1)) END,
    'status', NULLIF(ev.status, ''),
    'quote', NULLIF(ev.quote, ''),
    'ref', NULLIF(ev.ref, '{}'::jsonb),
    'legacy_role', ev.role, 'legacy_kind', ev.kind, 'legacy_author', ev.author)))
FROM ev WHERE m.id = ev.id;
-- +goose StatementEnd

-- +goose Down
-- Backfilled rows get their role, kind and author back; events written since keep theirs.
UPDATE at_messages SET role = meta->'event'->>'legacy_role', kind = meta->'event'->>'legacy_kind',
  author = meta->'event'->>'legacy_author', meta = meta - 'event'
WHERE kind = 'event' AND jsonb_exists(meta->'event', 'legacy_role');
