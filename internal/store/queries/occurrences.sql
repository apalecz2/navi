-- name: CreateOccurrence :one
INSERT INTO occurrences (
  id, item_id, starts_at, ends_at, status, is_override,
  parent_occurrence_id, snooze_depth, message_text, created_at
) VALUES (
  ?, ?, ?, ?, ?, ?, ?, ?, ?, ?
)
RETURNING *;

-- name: GetOccurrence :one
SELECT * FROM occurrences
WHERE id = ?;

-- name: ListOccurrencesForItem :many
SELECT * FROM occurrences
WHERE item_id = ?
ORDER BY starts_at, id;

-- ListOccurrencesToPlan is what the materializer plans against: an item's future
-- rows plus the recent past, because a reminder that already fired this week
-- still counts towards "three times a week". original_starts_at is there for a
-- row moved earlier than that, whose slot is still ahead.
--
-- name: ListOccurrencesToPlan :many
SELECT * FROM occurrences
WHERE item_id = ?
  AND (starts_at >= ? OR original_starts_at >= ?)
ORDER BY starts_at, id;

-- name: DeleteFuturePendingOccurrence :execrows
DELETE FROM occurrences
WHERE id = ?
  AND item_id = ?
  AND status = 'pending'
  AND is_override = 0
  AND starts_at > ?;

-- OverrideFuturePendingOccurrence is update_item's scope=single mechanism
-- (05-schedule-spec.md#edit-scope): retime exactly one occurrence and mark it
-- is_override, so the materializer's plan/delete cycle leaves it alone from
-- then on. The guard mirrors DeleteFuturePendingOccurrence's exactly - only a
-- pending, non-override, still-future row can be touched this way.
--
-- RETURNING spells out its column list rather than using *, and this comment
-- is plain ASCII, matching items.sql's UpdateItem/ArchiveItem - see the
-- comment there for the sqlc bug this avoids.
--
-- name: OverrideFuturePendingOccurrence :one
UPDATE occurrences
SET original_starts_at = starts_at, starts_at = ?, is_override = 1
WHERE id = ?
  AND item_id = ?
  AND status = 'pending'
  AND is_override = 0
  AND starts_at > ?
RETURNING id, item_id, starts_at, ends_at, status, is_override, parent_occurrence_id,
    snooze_depth, notified_at, reconciled_at, resolved_at, resolution_note,
    resolution_source, message_text, message_model, message_generated_at,
    generation_attempts, generation_pass, created_at, message_basis, original_starts_at;

-- name: CountPendingOverdue :one
SELECT count(*) FROM occurrences o
JOIN items i ON i.id = o.item_id
WHERE o.status = 'pending'
  AND o.starts_at <= ?
  AND o.starts_at >= ?
  AND i.kind = 'reminder'
  AND i.notify_policy = 'at_time'
  AND i.active = 1
  AND i.archived_at IS NULL
  AND ifnull(i.paused_until, '0000-01-01T00:00:00Z') <= ?;

-- name: ListDueOccurrences :many
SELECT o.id, o.item_id, o.starts_at, o.message_text, o.generation_attempts,
       i.title, i.kind, i.priority
FROM occurrences o
JOIN items i ON i.id = o.item_id
WHERE o.status = 'pending'
  AND o.starts_at <= ?
  AND o.starts_at >= ?
  AND i.kind = 'reminder'
  AND i.notify_policy = 'at_time'
  AND i.active = 1
  AND i.archived_at IS NULL
  AND ifnull(i.paused_until, '0000-01-01T00:00:00Z') <= ?
ORDER BY o.starts_at, o.id
LIMIT ?;

-- name: ClaimOccurrence :execrows
UPDATE occurrences
SET status = 'notified', notified_at = ?
WHERE id = ?
  AND status = 'pending';

-- name: ReleaseClaimedOccurrence :execrows
UPDATE occurrences
SET status = 'pending', notified_at = NULL
WHERE id = ?
  AND status = 'notified'
  AND notified_at = ?;

-- ResolveOccurrence is POST /api/occurrences/{id}/resolve's write half, run
-- only after domain.Transition has already answered OutcomeApplied. It writes
-- all four resolution columns together because they are one fact - a row
-- carrying a status but no resolved_at is not a resolution anyone can read.
--
-- The trailing status = ? guard mirrors ClaimOccurrence's and
-- ReleaseClaimedOccurrence's. The single BEGIN IMMEDIATE writer already makes
-- the read above it and this write atomic, so the guard is redundant defence
-- rather than the mechanism, and it is kept for the same reason every other
-- guarded write in this file keeps one: a planner bug cannot reach a row the
-- statement itself refuses.
--
-- name: ResolveOccurrence :execrows
UPDATE occurrences
SET status = ?, resolved_at = ?, resolution_note = ?, resolution_source = ?
WHERE id = ?
  AND status = ?;

-- ChildOccurrence is the row a snooze wrote for its parent - the live link of
-- a chain, one step down.
--
-- It is :one because a snoozed row has exactly one child by construction: the
-- second snooze of the same row is "already in the requested terminal state",
-- which domain.Transition answers OutcomeNoop and which writes nothing. So a
-- double-tapped Snooze button reads the child that already exists rather than
-- minting a second one. idx_occ_parent covers the lookup.
--
-- The column list is spelled out rather than *, and this comment is plain
-- ASCII, matching OverrideFuturePendingOccurrence above - see items.sql's
-- UpdateItem for the sqlc truncation bug both avoid.
--
-- name: ChildOccurrence :one
SELECT id, item_id, starts_at, ends_at, status, is_override, parent_occurrence_id,
    snooze_depth, notified_at, reconciled_at, resolved_at, resolution_note,
    resolution_source, message_text, message_model, message_generated_at,
    generation_attempts, generation_pass, created_at, message_basis, original_starts_at
FROM occurrences
WHERE parent_occurrence_id = ?;

-- ListOccurrencesInRange is the agent's "today's occurrences" context block
-- (docs/06-agent-spec.md#context-injection): every occurrence, across every
-- item, starting inside [?, ?). Callers pass the device timezone's local-day
-- bounds converted to instants, so "today" here always means the same day
-- the rest of the injected context does. archived_at IS NULL excludes stale
-- history left behind by a deleted item.
--
-- name: ListOccurrencesInRange :many
SELECT o.id, o.item_id, o.starts_at, o.status, o.resolved_at, o.resolution_source,
       o.snooze_depth, i.title, i.notify_policy, i.priority
FROM occurrences o
JOIN items i ON i.id = o.item_id
WHERE o.starts_at >= ?
  AND o.starts_at < ?
  AND i.archived_at IS NULL
ORDER BY o.starts_at, o.id;

-- ListUnreconciled is what the daily check-in asks about (K5): everything
-- still unresolved since yesterday and never yet asked about, across every
-- item. The bounds are yesterday's local midnight and now, resolved in the
-- device zone. Yesterday is in it for what fired after yesterday's pass,
-- and an occurrence later today is future rather than outstanding.
--
-- Deliberately no notify_policy filter, which is the one difference from
-- ListDueOccurrences above. K5 wants silent items - which never pushed and
-- would otherwise be invisible - and at_time items that were notified and
-- ignored, in the same message; naming the policies here would be a list to
-- forget to update when Q-5 decides digest's fate.
--
-- reconciled_at IS NULL is what makes a row asked about at most once. It is a
-- per-row fact rather than a per-pass one, so the 21:00 pass does not re-ask
-- about an item whose own 14:00 override already covered it, and next
-- session's grace window has the instant it measures from (K6, D-008).
--
-- The last predicate is K8: ifnull(reconcile_at, <global>) <= <this pass>.
-- Both binds are zero-padded local HH:MM, so the string comparison is the
-- chronological one. A pass therefore covers every item due to be asked at or
-- before it, which is what lets the evening pass sweep an afternoon item's
-- later occurrence. The cast is there for sqlc rather than for SQLite: without
-- it the analyzer cannot infer a type for a bare placeholder inside ifnull and
-- emits an interface{} parameter, which is a hole in exactly the typing this
-- whole arrangement exists to get.
--
-- name: ListUnreconciled :many
SELECT o.id, o.item_id, o.starts_at, o.status, i.title
FROM occurrences o
JOIN items i ON i.id = o.item_id
WHERE o.status IN ('pending', 'notified')
  AND o.reconciled_at IS NULL
  AND o.starts_at >= ?
  AND o.starts_at <= ?
  AND i.kind = 'reminder'
  AND i.active = 1
  AND i.archived_at IS NULL
  AND ifnull(i.paused_until, '0000-01-01T00:00:00Z') <= ?
  AND ifnull(i.reconcile_at, cast(? as text)) <= ?
ORDER BY o.starts_at, o.id;

-- MarkReconciled records that the check-in asked about this row. It is not a
-- status transition and must never be one: the occurrence is still pending or
-- notified, and what it is waiting for is an answer. The reconciled_at IS NULL
-- guard makes a re-run write nothing rather than move the instant grace is
-- measured from, the same defence every other guarded write in this file
-- carries.
--
-- name: MarkReconciled :execrows
UPDATE occurrences
SET reconciled_at = ?
WHERE id = ?
  AND reconciled_at IS NULL;

-- ListAwaitingReconciliation returns every occurrence a check-in has asked
-- about and that still has no answer. It is the exact inverse of
-- ListUnreconciled's second predicate: that one finds what to ask, this one
-- finds what was asked.
--
-- One query, two readers, and that is the point. The reconciler's grace pass
-- keeps the rows whose deadline has passed and marks them missed; the agent's
-- context injection keeps the rows whose deadline has not, and renders them as
-- the Context ref block so a reply can still resolve them. "Awaiting an answer"
-- and "inside the grace window" are the same set seen from two sides, and
-- deriving it twice is how they would come to disagree.
--
-- The deadline itself is not computed here. It is reconciled_at plus
-- grace_period_minutes, or the end of the local day when that is NULL (K7), and
-- neither SQLite nor this query knows which timezone that day belongs to. The
-- column comes back raw and domain.GraceDeadline resolves it during row
-- mapping, once, for both readers.
--
-- kind = 'reminder' is not defensive padding. The event transition table has no
-- pending -> missed edge at all, and BulkResolve is all or nothing, so a single
-- event row carrying a reconciled_at would abort every grace batch from then
-- on - and unlike a concurrent resolution it would never leave the candidate
-- set, because nothing would ever move it out of pending. ListUnreconciled
-- already filters the same way, so no such row can exist today, which is
-- exactly what would make this expensive to find later.
--
-- archived_at IS NULL keeps a miss off a reminder the user deleted after being
-- asked about it: re-materializing an archived item clears its future pending
-- rows, but today's already-past ones survive, and recording misses against a
-- deleted reminder is a statistic about nothing.
--
-- Pause is deliberately absent, and it is the one filter here that is a
-- decision rather than a mechanic. A pause set after the check-in went out does
-- not spare that day's rows: the user was asked and did not say those items
-- were done, and a pause covers the future rather than resolving the past
-- (D-008, and "pausing is not resolving" cuts both ways). A global pause still
-- suppresses the grace pass while it is active, which the reconciler enforces
-- rather than this query, so those rows wait and are missed when it lifts.
--
-- name: ListAwaitingReconciliation :many
SELECT o.id, o.item_id, o.starts_at, o.status, o.reconciled_at,
       i.title, i.grace_period_minutes
FROM occurrences o
JOIN items i ON i.id = o.item_id
WHERE o.reconciled_at IS NOT NULL
  AND o.status IN ('pending', 'notified')
  AND i.kind = 'reminder'
  AND i.archived_at IS NULL
ORDER BY o.starts_at, o.id;

-- The calendar's date-range read (V4): three statements for one question,
-- because SQLite will not use an index through an optional-filter predicate.
-- Measured: with (? = '' OR o.status = ?) written into a single statement the
-- plan is a full table scan, and with the filters left out it is a full walk of
-- idx_occ_item_starts. Each statement below is the one whose WHERE clause lets
-- a specific index do a range seek - idx_occ_starts, idx_occ_item_starts and
-- idx_occ_status_starts respectively - and store.ListCalendar picks between
-- them by which filters the caller supplied.
--
-- Unlike ListOccurrencesInRange these do NOT exclude archived items. Past days
-- show history, and an archived item's rows are history whose titles are kept
-- for exactly this. Bounds are [from, to) instants.
--
-- name: ListCalendarAll :many
SELECT o.id, o.item_id, o.starts_at, o.status, o.resolved_at, o.resolution_source,
       o.snooze_depth, o.is_override, o.parent_occurrence_id,
       i.title, i.notify_policy, i.priority, i.archived_at
FROM occurrences o
JOIN items i ON i.id = o.item_id
WHERE o.starts_at >= ?
  AND o.starts_at < ?
ORDER BY o.starts_at, o.id;

-- name: ListCalendarByItem :many
SELECT o.id, o.item_id, o.starts_at, o.status, o.resolved_at, o.resolution_source,
       o.snooze_depth, o.is_override, o.parent_occurrence_id,
       i.title, i.notify_policy, i.priority, i.archived_at
FROM occurrences o
JOIN items i ON i.id = o.item_id
WHERE o.item_id = ?
  AND o.starts_at >= ?
  AND o.starts_at < ?
  AND (? = '' OR o.status = ?)
ORDER BY o.starts_at, o.id;

-- name: ListCalendarByStatus :many
SELECT o.id, o.item_id, o.starts_at, o.status, o.resolved_at, o.resolution_source,
       o.snooze_depth, o.is_override, o.parent_occurrence_id,
       i.title, i.notify_policy, i.priority, i.archived_at
FROM occurrences o
JOIN items i ON i.id = o.item_id
WHERE o.status = ?
  AND o.starts_at >= ?
  AND o.starts_at < ?
ORDER BY o.starts_at, o.id;
