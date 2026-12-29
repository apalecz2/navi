-- 0011_workspace: the object tree and everything the workspace hangs on it
-- (docs/12-workspace-plan.md).
--
-- Statements are split on a semicolon at the end of a line, so nothing here may
-- be a trigger: keeping objects in step with items and goals is the store's job.

CREATE TABLE objects (
  id           TEXT PRIMARY KEY,           -- shared with the backing row, if any
  type         TEXT NOT NULL CHECK (type IN (
                 'area','project','habit','goal','task','note','tracker',
                 'event','text','shape','view','shortcut')),
  parent_id    TEXT REFERENCES objects(id), -- NULL is the top-level map
  target_id    TEXT,                        -- shortcut: what it points at; view: its scope
  title        TEXT NOT NULL DEFAULT '',
  x            REAL NOT NULL DEFAULT 0,
  y            REAL NOT NULL DEFAULT 0,
  w            REAL NOT NULL DEFAULT 0,     -- 0 is "the type's natural size"
  h            REAL NOT NULL DEFAULT 0,
  z            INTEGER NOT NULL DEFAULT 0,
  color        TEXT,
  props        TEXT NOT NULL DEFAULT '{}',
  created_at   TEXT NOT NULL,
  updated_at   TEXT NOT NULL,
  archived_at  TEXT
);
CREATE INDEX idx_objects_parent ON objects(parent_id) WHERE archived_at IS NULL;

CREATE TABLE links (
  id          TEXT PRIMARY KEY,
  from_id     TEXT NOT NULL,
  to_id       TEXT NOT NULL,
  relation    TEXT NOT NULL DEFAULT 'relates_to'
                CHECK (relation IN ('relates_to','supports','blocks')),
  created_at  TEXT NOT NULL,
  UNIQUE (from_id, to_id, relation)
);
CREATE INDEX idx_links_to ON links(to_id);

-- Append-only. Undo, burndown and history all read it, and none of the three can
-- be reconstructed later, so it starts on day one.
CREATE TABLE object_events (
  seq        INTEGER PRIMARY KEY AUTOINCREMENT,
  batch      TEXT NOT NULL,                -- one user action; undo works in batches
  entity     TEXT NOT NULL CHECK (entity IN ('object','task','link')),
  object_id  TEXT NOT NULL,
  kind       TEXT NOT NULL,
  before     TEXT NOT NULL DEFAULT '{}',
  after      TEXT NOT NULL DEFAULT '{}',
  source     TEXT NOT NULL,
  undone     INTEGER NOT NULL DEFAULT 0,
  at         TEXT NOT NULL
);
CREATE INDEX idx_object_events_object ON object_events(object_id, seq);
CREATE INDEX idx_object_events_batch ON object_events(batch);

CREATE TABLE tasks (
  id                TEXT PRIMARY KEY REFERENCES objects(id),
  status            TEXT NOT NULL DEFAULT 'todo'
                      CHECK (status IN ('backlog','todo','doing','waiting','done','dropped')),
  priority          INTEGER NOT NULL DEFAULT 0 CHECK (priority BETWEEN 0 AND 3),
  estimate_minutes  INTEGER,
  due_on            TEXT,                  -- local date
  due_time          TEXT,                  -- local HH:MM; set means "remind me then"
  focus_on          TEXT,                  -- the local date it was picked for
  notes             TEXT NOT NULL DEFAULT '',
  completed_at      TEXT
);

CREATE TABLE notes (
  id          TEXT PRIMARY KEY REFERENCES objects(id),
  body        TEXT NOT NULL DEFAULT '',    -- markdown
  journal_on  TEXT UNIQUE,                 -- local date, for the day's journal
  updated_at  TEXT NOT NULL
);

CREATE TABLE trackers (
  id         TEXT PRIMARY KEY REFERENCES objects(id),
  unit       TEXT NOT NULL DEFAULT '',
  target     REAL,
  direction  TEXT NOT NULL DEFAULT 'up' CHECK (direction IN ('up','down'))
);
CREATE TABLE tracker_logs (
  id          TEXT PRIMARY KEY,
  tracker_id  TEXT NOT NULL REFERENCES trackers(id),
  on_date     TEXT NOT NULL,
  value       REAL NOT NULL,
  note        TEXT NOT NULL DEFAULT '',
  created_at  TEXT NOT NULL,
  UNIQUE (tracker_id, on_date)
);

-- A stretch routine and a workout are the same thing: a habit with ordered
-- steps. A check step is ticked; the other kinds record sets.
CREATE TABLE steps (
  id           TEXT PRIMARY KEY,
  item_id      TEXT NOT NULL REFERENCES items(id),
  position     INTEGER NOT NULL,
  title        TEXT NOT NULL,              -- also the exercise's identity in history
  kind         TEXT NOT NULL DEFAULT 'check' CHECK (kind IN ('check','strength','timed')),
  sets         INTEGER NOT NULL DEFAULT 1,
  reps         INTEGER,
  weight_kg    REAL,
  seconds      INTEGER,
  note         TEXT NOT NULL DEFAULT '',
  archived_at  TEXT
);
CREATE INDEX idx_steps_item ON steps(item_id, position) WHERE archived_at IS NULL;
CREATE TABLE step_logs (
  occurrence_id  TEXT NOT NULL REFERENCES occurrences(id) ON DELETE CASCADE,
  step_id        TEXT NOT NULL REFERENCES steps(id),
  set_no         INTEGER NOT NULL DEFAULT 1,
  reps           INTEGER,
  weight_kg      REAL,
  seconds        INTEGER,
  at             TEXT NOT NULL,
  PRIMARY KEY (occurrence_id, step_id, set_no)
);
CREATE INDEX idx_step_logs_step ON step_logs(step_id);

CREATE TABLE occurrence_corrections (
  id             TEXT PRIMARY KEY,
  occurrence_id  TEXT NOT NULL REFERENCES occurrences(id) ON DELETE CASCADE,
  from_status    TEXT,                     -- NULL when the row did not exist
  to_status      TEXT NOT NULL,
  source         TEXT NOT NULL,
  at             TEXT NOT NULL
);

CREATE TABLE time_categories (
  id         TEXT PRIMARY KEY,
  name       TEXT NOT NULL UNIQUE,
  color      TEXT NOT NULL,
  counts_as  TEXT NOT NULL DEFAULT 'neutral'
               CHECK (counts_as IN ('productive','neutral','wasted')),
  position   INTEGER NOT NULL DEFAULT 0,
  archived   INTEGER NOT NULL DEFAULT 0
);
CREATE TABLE time_entries (
  id           TEXT PRIMARY KEY,
  object_id    TEXT,
  category_id  TEXT REFERENCES time_categories(id),
  started_at   TEXT NOT NULL,
  ended_at     TEXT,                       -- NULL is the running timer
  note         TEXT NOT NULL DEFAULT '',
  source       TEXT NOT NULL DEFAULT 'web',
  created_at   TEXT NOT NULL
);
CREATE UNIQUE INDEX idx_time_running ON time_entries((1)) WHERE ended_at IS NULL;
CREATE INDEX idx_time_started ON time_entries(started_at);
CREATE INDEX idx_time_object ON time_entries(object_id) WHERE object_id IS NOT NULL;

-- Calendar events are not items: an item materializes thirty days of rows and
-- asks whether they got done, and an event needs an anchor date, a length, a
-- past, and a byte-faithful copy of what the other calendar said.
CREATE TABLE calendars (
  id         TEXT PRIMARY KEY,
  name       TEXT NOT NULL,
  color      TEXT NOT NULL,
  href       TEXT UNIQUE,                  -- NULL is local only
  writable   INTEGER NOT NULL DEFAULT 1,
  visible    INTEGER NOT NULL DEFAULT 1,
  synced_at  TEXT
);
CREATE TABLE events (
  id               TEXT PRIMARY KEY,
  calendar_id      TEXT NOT NULL REFERENCES calendars(id),
  uid              TEXT NOT NULL,
  title            TEXT NOT NULL,
  starts_at        TEXT NOT NULL,          -- all-day events: local midnight in tz
  ends_at          TEXT NOT NULL,
  all_day          INTEGER NOT NULL DEFAULT 0,
  tz               TEXT NOT NULL,
  rrule            TEXT NOT NULL DEFAULT '',
  exdates          TEXT NOT NULL DEFAULT '[]', -- original starts, UTC
  location         TEXT NOT NULL DEFAULT '',
  notes            TEXT NOT NULL DEFAULT '',
  remind_minutes   INTEGER,
  read_only        INTEGER NOT NULL DEFAULT 0,
  task_id          TEXT,                   -- set when this blocks out time for a task
  href             TEXT UNIQUE,
  etag             TEXT,
  raw              TEXT,                   -- the server's copy, for unknown properties
  base             TEXT,                   -- the fields as last agreed, for merging
  dirty            INTEGER NOT NULL DEFAULT 1,
  deleted_at       TEXT,
  created_at       TEXT NOT NULL,
  updated_at       TEXT NOT NULL
);
CREATE INDEX idx_events_range ON events(starts_at, ends_at) WHERE deleted_at IS NULL;
CREATE UNIQUE INDEX idx_events_uid ON events(calendar_id, uid);
CREATE TABLE event_overrides (
  event_id       TEXT NOT NULL REFERENCES events(id) ON DELETE CASCADE,
  original_start TEXT NOT NULL,
  title          TEXT NOT NULL,
  starts_at      TEXT NOT NULL,
  ends_at        TEXT NOT NULL,
  location       TEXT NOT NULL DEFAULT '',
  notes          TEXT NOT NULL DEFAULT '',
  PRIMARY KEY (event_id, original_start)
);
CREATE TABLE sync_conflicts (
  id         TEXT PRIMARY KEY,
  event_id   TEXT NOT NULL,
  title      TEXT NOT NULL,
  field      TEXT NOT NULL,
  kept       TEXT NOT NULL,
  discarded  TEXT NOT NULL,
  at         TEXT NOT NULL,
  seen       INTEGER NOT NULL DEFAULT 0
);

-- A repeating goal closes each period's goal and opens the next, so a past week
-- keeps its own target and its own result.
CREATE TABLE goal_series (
  id           TEXT PRIMARY KEY,
  title        TEXT NOT NULL,
  metric       TEXT NOT NULL CHECK (metric IN ('completions','minutes','tasks')),
  scope_id     TEXT,                       -- habit, category, project or area
  target       INTEGER NOT NULL CHECK (target > 0),
  period_kind  TEXT NOT NULL CHECK (period_kind IN ('day','week','month')),
  active       INTEGER NOT NULL DEFAULT 1,
  created_at   TEXT NOT NULL
);
ALTER TABLE goals ADD COLUMN series_id TEXT REFERENCES goal_series(id);
ALTER TABLE goals ADD COLUMN metric TEXT NOT NULL DEFAULT 'completions';
ALTER TABLE goals ADD COLUMN scope_id TEXT;

-- What the coach has said, so it can count, back off, and never repeat itself.
CREATE TABLE nudges (
  id           TEXT PRIMARY KEY,
  kind         TEXT NOT NULL,
  subject_id   TEXT NOT NULL DEFAULT '',
  key          TEXT NOT NULL UNIQUE,       -- one row per thing it could say
  body         TEXT NOT NULL,
  external_id  TEXT,
  sent_at      TEXT NOT NULL
);
CREATE INDEX idx_nudges_sent ON nudges(sent_at);

-- OAuth clients and tokens for MCP. Tokens are stored hashed.
CREATE TABLE oauth_clients (
  id             TEXT PRIMARY KEY,
  name           TEXT NOT NULL,
  redirect_uris  TEXT NOT NULL,
  created_at     TEXT NOT NULL
);
CREATE TABLE oauth_grants (
  hash          TEXT PRIMARY KEY,
  kind          TEXT NOT NULL CHECK (kind IN ('code','access','refresh')),
  client_id     TEXT NOT NULL,
  redirect_uri  TEXT NOT NULL DEFAULT '',
  challenge     TEXT NOT NULL DEFAULT '',
  resource      TEXT NOT NULL DEFAULT '',
  expires_at    TEXT NOT NULL,
  created_at    TEXT NOT NULL
);

-- Everything that already exists gets a place on the map.
INSERT INTO objects (id, type, title, x, y, created_at, updated_at, archived_at)
SELECT id, 'habit', title,
       (row_number() OVER (ORDER BY created_at, id) - 1) % 4 * 300,
       (row_number() OVER (ORDER BY created_at, id) - 1) / 4 * 160,
       created_at, updated_at, archived_at
FROM items WHERE kind = 'reminder';
INSERT INTO objects (id, type, title, x, y, created_at, updated_at, archived_at)
SELECT id, 'goal', title,
       (row_number() OVER (ORDER BY created_at, id) - 1) % 4 * 300,
       -200 - (row_number() OVER (ORDER BY created_at, id) - 1) / 4 * 160,
       created_at, updated_at,
       CASE WHEN status = 'active' THEN NULL ELSE updated_at END
FROM goals;
UPDATE goals SET scope_id = item_id WHERE item_id IS NOT NULL;
-- A goal tied to nothing was always reported by hand.
UPDATE goals SET metric = 'percent' WHERE item_id IS NULL;

INSERT INTO time_categories (id, name, color, counts_as, position) VALUES
  ('01JWS0CAT00000000000000001', 'Deep work', '#257de0', 'productive', 1),
  ('01JWS0CAT00000000000000002', 'Admin',     '#8a94a6', 'neutral',    2),
  ('01JWS0CAT00000000000000003', 'Learning',  '#6a4ce2', 'productive', 3),
  ('01JWS0CAT00000000000000004', 'Health',    '#008a17', 'productive', 4),
  ('01JWS0CAT00000000000000005', 'People',    '#f2a600', 'neutral',    5),
  ('01JWS0CAT00000000000000006', 'Chores',    '#00b894', 'neutral',    6),
  ('01JWS0CAT00000000000000007', 'Rest',      '#ee7fac', 'neutral',    7),
  ('01JWS0CAT00000000000000008', 'Sleep',     '#6b7684', 'neutral',    8),
  ('01JWS0CAT00000000000000009', 'Drift',     '#ec4647', 'wasted',     9);
INSERT INTO calendars (id, name, color) VALUES
  ('01JWS0CA100000000000000001', 'Navi', '#257de0');
