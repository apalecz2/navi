-- Tasks that come back. One row is one time it has to be done: finishing it
-- makes the next row, so a missed one stays a single overdue task.
ALTER TABLE tasks ADD COLUMN repeat TEXT NOT NULL DEFAULT '';    -- a repeat rule
ALTER TABLE tasks ADD COLUMN series_id TEXT;                     -- the first task of the run
ALTER TABLE tasks ADD COLUMN appears_on TEXT;                    -- local date it starts to show
-- A reminder is "m:30" (minutes before), "d:1:09:00" (days before, at a time)
-- or "at:2026-01-31T09:00". All local.
ALTER TABLE tasks ADD COLUMN reminders TEXT NOT NULL DEFAULT '[]';
CREATE INDEX idx_tasks_series ON tasks(series_id) WHERE series_id IS NOT NULL;
UPDATE tasks SET reminders = '["m:0"]' WHERE due_time IS NOT NULL;

ALTER TABLE events ADD COLUMN reminders TEXT NOT NULL DEFAULT '[]';
UPDATE events SET reminders = CASE WHEN all_day THEN '["d:' || (remind_minutes / 1440) || ':09:00"]'
                                   ELSE '["m:' || remind_minutes || '"]' END
WHERE remind_minutes IS NOT NULL;
ALTER TABLE events DROP COLUMN remind_minutes;

-- What was done during one appearance of an event. original_start is '' for an
-- event that does not repeat.
CREATE TABLE event_links (
  event_id        TEXT NOT NULL REFERENCES events(id) ON DELETE CASCADE,
  original_start  TEXT NOT NULL DEFAULT '',
  object_id       TEXT NOT NULL,
  created_at      TEXT NOT NULL,
  PRIMARY KEY (event_id, original_start, object_id)
);
CREATE INDEX idx_event_links_object ON event_links(object_id);

-- A block can hold several things, each with a share: which was a little, some
-- or most of it. The minutes are then an estimate, and shown as one.
ALTER TABLE time_entries ADD COLUMN parts TEXT NOT NULL DEFAULT '[]';
ALTER TABLE time_entries ADD COLUMN event_id TEXT;               -- the event it was logged from
ALTER TABLE time_entries ADD COLUMN event_start TEXT;
CREATE VIEW time_spans AS
  SELECT object_id, category_id, started_at, ended_at, 1.0 AS weight FROM time_entries WHERE parts = '[]'
  UNION ALL
  SELECT json_extract(p.value, '$.object_id'), json_extract(p.value, '$.category_id'), t.started_at, t.ended_at,
         json_extract(p.value, '$.share') * 1.0 / (SELECT sum(json_extract(q.value, '$.share')) FROM json_each(t.parts) q)
  FROM time_entries t, json_each(t.parts) p WHERE t.parts <> '[]';
