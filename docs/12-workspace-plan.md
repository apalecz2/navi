# Workspace Plan

**Status: built.** What changed on the way:

- It was built in one go, without the two-week pause, at the owner's request.
- There is no separate server-rendered Today page. The whole app is one React
  program, so habits, the map and the phone page share their parts (D-026).
- There is a test suite (D-027).
- Claude can also connect from claude.ai: the MCP server speaks OAuth (D-029).
- Messages were redesigned so that silence is an answer (D-028).
- Not in the plan, added: working offline with a queue, typing tasks in plain
  words, one "next up" button on Today, a journal, tracked numbers, flexible and
  small-version habits, pausing, and a weekly review with plain observations.

The rest of this document is the plan as agreed. This is the plan for turning navi
from a reminder companion with a chat front end into a personal workspace: one
map holding habits, tasks, workouts, time, calendar, goals and dashboards.

Times in this document are agent working time (writing, running and testing the
code). They exclude the owner's time trying each step and changes asked for
afterwards.

## What it is

One zoomable map that is the app, not a picture of it. Everything lives somewhere
on it, and is used there: a checklist on the map is ticked on the map.

It has to answer four questions without a spreadsheet:

1. What should I do today, and what have I done?
2. How consistent have I been, against the goals I set?
3. Where did my time go, and how much of it is unaccounted for?
4. What is the state of each project, and what is it connected to?

**Out of scope:** multiple users, a native phone app, file storage, a
Notion-class document editor, real-time collaboration, and any feature that
needs an AI model to work.

## The model

### Three kinds of thing

"Everything is an object" is right for what you place and link, and wrong for
what accumulates. Four thousand check-offs a year should not be map nodes.

| Kind | What | Where it lives |
|---|---|---|
| **Object** | Something you place, name, open and link | On the map |
| **Record** | Something that accumulates: a check-off, a set, a block of time, a status change | Belongs to an object; seen by opening it or through a view |
| **View** | A way of looking at objects and records: kanban, week grid, calendar, chart | Also an object, so it can be placed; holds a filter and a layout, never a copy of data |

### Object types

| Type | Purpose | Backed by |
|---|---|---|
| `area` | Container: "Health", "Work", "2027 goals" | `objects` only |
| `project` | Container with a task workflow | `objects` only |
| `habit` | Recurring thing you check off | existing `items`, kind `reminder` |
| `event` | Something at a time, with a duration | existing `items`, kind `event` |
| `goal` | Target over a period, optionally repeating | existing `goals` |
| `task` | One-off work with a status | new `tasks` |
| `note` | Rich text, including a daily journal note | new `notes` |
| `text`, `shape` | Labels, boxes, arrows for arranging the map | `objects` only |
| `view` | Any of the views below | `objects` only |
| `shortcut` | The same object shown in a second place | `objects` only |

Schedules and notifications are properties of a habit, event or task. Calendars,
kanban boards and dashboards are views.

### Tree, links and position

- **Tree:** each object has exactly one parent. The root is the top-level map.
  A move that would put an object inside itself is refused.
- **Links:** any number, between any two objects, with a relation
  (`relates_to`, `supports`, `blocks`). Every object's panel lists what it links
  to and what links to it.
- **Position:** x, y, width and height *within the parent*. Moving a project
  moves its contents, and nothing inside it needs rewriting.
- **Deleting** archives the object and everything inside it, and can be undone.
  History is never deleted, as today.

### Schema

New tables. Existing ones stay where they are, so the scheduler, statistics and
calendar feed keep working.

```sql
objects(id, type, parent_id, target_id, title,
        x, y, w, h, z, props JSON,
        created_at, updated_at, archived_at)
links(id, from_id, to_id, relation, created_at)       -- unique on the triple
object_events(seq, object_id, kind, before JSON, after JSON, source, at)

tasks(id, status, priority, estimate_minutes, due_on, item_id, completed_at)
notes(id, body JSON, body_text)

goal_series(id, title, item_id, metric, target, period_kind, active)
-- goals gains series_id and metric

steps(id, item_id, exercise_id, position, title, target JSON, archived_at)
step_logs(id, occurrence_id, step_id, set_no, reps, weight_kg, seconds, done, at)
exercises(id, name, muscle_group, notes)

time_entries(id, object_id, category_id, started_at, ended_at, note, source)
time_categories(id, name, color, counts_as)            -- productive | neutral | wasted

occurrence_corrections(id, occurrence_id, from_status, to_status, note, at)
calendar_sync(item_id, href, etag, base_ics, synced_at)
sync_conflicts(id, item_id, field, kept, discarded, at)
```

Rules that go with it:

- **Shared id.** An object and its backing row (`items`, `goals`, `tasks`,
  `notes`) use the same ULID.
- **Created together.** The store writes both in one transaction, so a habit
  created by Telegram or an agent also appears on the map, in an "Inbox" area.
  This belongs in the store and not in SQL triggers: the migration runner splits
  statements at line-ending semicolons, so it cannot apply a trigger body.
- **One owner per title.** The backing table owns it; `objects.title` is written
  by the same store method, never separately.
- **`object_events` is append-only and starts on day one.** It powers undo,
  burndown charts and "what changed since I last looked". It cannot be
  reconstructed later.

### Why not a graph database

The graph is one table, `links`, and the tree is one column. Finding everything
inside a project is a recursive query, which navi already uses for snooze chains.
Most screens are totals by day or week, which SQL is better at. SQLite also keeps
one process, one file and the existing backup (D-002).

## The map

**Navigation.** The root shows your areas. A container shows a live preview of
what is directly inside it; zooming in past a threshold, or double-clicking,
enters it, and breadcrumbs lead back out. This animates like one continuous
zoom, but only two levels are ever drawn. A truly bottomless canvas would load
everything at once and is much harder to keep fast.

**Working on it.**

- Drag to move, drag onto a container to nest, resize, multi-select
- Draw a link by dragging between objects
- `n` for a new object, `/` for search, undo and redo for every change
- A side panel for the opened object: details, links, history
- A tree sidebar showing the same hierarchy as a file list, for keyboard use and
  for finding things without panning

**Widgets, not icons.** Habits, checklists, boards, timers and charts work in
place. Zoomed out, each collapses to a title and one figure ("5/7").

**Performance target:** smooth panning with 300 objects in one container and
2,000 overall. Measured in step 2, not assumed.

**Phone.** Opens to the Today list, which gets steps, timers and quick add. The
map opens and can be tapped through; arranging it is a desktop job.

## Views

| View | Shows |
|---|---|
| Today | Everything due, check-off, current timer |
| Week grid | Habits by day, the spreadsheet replacement; past days are editable |
| Kanban | Tasks in a project or any filter, by status |
| Burndown | Remaining estimate or task count over a date range, with scope changes marked |
| Calendar | Events, tasks due, habits, logged time |
| Time | Day timeline and weekly totals, with unlogged time shown as its own block |
| Workout history | Volume, best set and progression per exercise |
| Chart, progress bar, single figure | Any metric below, for any object or area |

Dashboards are an area with views in it. There is no separate dashboard feature.

**Metrics** come from one place, `internal/stats`, as today (V6): completion rate,
streak, count, minutes by category, tasks completed, exercise volume, goal progress.

## Behaviour that needs deciding once

### Unchecked days and corrections

Today a missed habit is final, so a forgotten tick permanently damages the
record. That is worse than the spreadsheet.

- An unticked day becomes `missed`, as now.
- The week grid can change any past day to done, skipped or missed. The old value
  goes to `occurrence_corrections`. This amends "history is immutable" to
  "history is never lost".
- A corrected day counts for completion rate, streaks and goals, but not for
  time-of-day or response-time statistics, because the tick time is not when it
  was done.
- Ticking a day the schedule never produced creates that day's occurrence, marked
  as an override. The spreadsheet import uses the same path.

With notifications off, the evening check-in only goes to the log, and items are
still marked missed afterwards. Corrections are what make that harmless.

### Repeating goals

Each goal currently covers one period. A `goal_series` creates the next period's
goal when the last one closes, so past weeks keep their own result and changing a
target does not rewrite them. Metrics: completions, minutes, or tasks completed.

### Routines

A stretch routine and a workout are the same thing: a habit with ordered steps.
A plain checklist step is ticked. An exercise step has targets and records sets.
Finishing every step completes the habit; it can also be completed early, keeping
what was logged. Last session's numbers are shown beside today's.

### Time tracking

- One running timer at a time, started from any object, or a block added by hand
- Entries cannot overlap
- Calendar events and finished workouts are *suggested* as entries, and accepted
  with one tap
- Unlogged time is displayed plainly and never nagged about (G8)

Begin with about six categories. Whether something was "wasted" is set on the
category, not judged by the app.

### AI off

`COMPANION=off` becomes the default. The materializer, scheduler, reconciler and
sweeper run; the copywriter, briefing, proactive and digest loops do not. The
code stays, and turning it back on is one setting.

Telegram remains optional for phone notifications. Its Done button currently
requires chat mode, which requires a model key, so step 3 separates them: buttons
work with no AI configured.

## Apple Calendar

Navi talks to iCloud directly over CalDAV, using an app-specific password from
the environment. This settles Q-10 and Q-12.

| What | Direction |
|---|---|
| Events in one dedicated iCloud calendar, "Navi" | Both ways |
| Your other iCloud calendars | Read only, shown on the map |
| Habits | Navi to phone, through the subscription feed that already exists |

- **Timing.** Navi sends its own edits immediately and checks iCloud every two
  minutes. Apple does not push changes, so edits made on the phone take up to
  that long, plus the phone's own sync delay.
- **Conflicts.** Navi keeps the last synced copy and compares field by field.
  Edits to different fields merge. For the same field the newest wins, and the
  other value is kept in `sync_conflicts`, visible on the event.
- **Safety.** Writes are conditional on the version last seen. If more than ten
  events, or a fifth of the calendar, disappear at once, sync stops and asks.
- **Unsupported events.** Navi needs all-day and multi-day events added. A
  repeat pattern it cannot represent is shown read-only and never written back.

Unverified until it runs against the real account: whether iCloud supports
incremental sync well enough to use, or needs a full version comparison each time.

## Agents (MCP)

An MCP endpoint at `/mcp`, using the official Go SDK, calling the same store and
validation as the web app. Tools: search, read an object and its links, create,
update, move, link, log time, check off, read statistics. There is no permanent
delete, and agent changes are labelled in history and can be undone.

It uses its own bearer token, generated on first run like the calendar token,
because an agent cannot complete Cloudflare's emailed PIN. This works for
clients that can send a header, such as Claude Code. Connecting claude.ai itself
would need OAuth and is not included.

## Architecture changes

- **Front end.** The map is React, TypeScript and React Flow (MIT), in `web/`,
  built by Vite and embedded in the binary. This supersedes D-022 for the map.
  Deployment is still one binary; the Docker build gains a Node stage.
- **Existing pages.** Today stays server-rendered and is the phone's home page.
  The current Calendar and Stats pages are removed once their map views replace
  them, so there are never two for long.
- **Notes** use TipTap (MIT) for rich text, with links to other objects.
- **API.** The item and goal endpoints specified in 07-api-spec.md but never
  built, plus objects, links, tasks, time, and
  `GET /api/changes?since=` so an open map notices edits made elsewhere.
- **Validation** for habits and goals moves out of `internal/agent` where it is
  chat-specific, so the web app, chat and MCP share it.
- **Security.** Cloudflare Access stays the login. The new write endpoints also
  reject cross-site requests in process, using Go's `CrossOriginProtection`.

## Build order

| Step | Delivers | Agent time |
|---|---|---|
| 1. Object core | Schema, tree, links, history, API; AI off by default | 20–30 min |
| 2. Map | Canvas, nesting, links, search, undo, text and shapes, notes | 35–50 min |
| 3. Habits | Forms, week grid, corrections, steps, repeating goals, import, Telegram buttons without AI | 30–40 min |
| **Use it for two weeks** | | |
| 4. Tasks | Tasks, kanban, burndown, map calendar | 20–30 min |
| 5. Workouts and time | Exercises, sets, history, timer, time view | 20–30 min |
| 6. Dashboards | Chart, progress and figure widgets | 15–20 min |
| 7. Apple Calendar | Two-way sync | 40–60 min |
| 8. MCP | Agent access | 10–15 min |

**About 3 to 4.5 hours in total, 1.5 to 2 hours to the first pause.** Steps 4 to
8 are independent enough to reorder after the two weeks.

### Done means

1. Existing habits and goals appear as objects. A habit created by any route gets
   exactly one object. A move into its own descendant is refused. The current
   Today and Stats pages show the same numbers as before.
2. Build a three-level map, reload, and everything is where it was. Undo reverses
   a move, a nest and a delete. The performance target is measured.
3. **The spreadsheet can be retired.** Add morning and night stretches with steps,
   fix last Tuesday, and see "5 of 7" move, all with no AI key set. Imported
   totals match the spreadsheet's.
4. Dragging a card updates the board, the project and the burndown. Adding work
   mid-sprint shows as added scope rather than lost progress.
5. Log a workout from a phone. A day's entries and unlogged time total exactly 24
   hours (23 or 25 on clock-change days).
6. Every figure on a dashboard equals the same figure from the statistics API.
7. Create, edit and delete from each side and see it on the other. Edit both
   sides at once and lose nothing. Existing personal calendars are never written.
8. An agent creates a linked task, the open map shows it, and undo removes it.

### Checking the work

Navi has no test suite by decision (D-020), and uses the `naviseed` program
instead. Each step adds a `naviseed` section for its data rules, and the map gets
one short browser script covering create, move, nest, check off and undo.
Calendar sync gets more, against a local CalDAV server before any real account.

## Risks

| Risk | Response |
|---|---|
| The map is fun to arrange and then abandoned | The two-week pause. If you mostly use Today, build steps 4 to 6 list-first and stop investing in the map |
| Logging every hour becomes a chore | Rough blocks, suggested entries, one-tap start |
| Sync damages real calendar data | Dedicated calendar, conditional writes, stop on mass deletion |
| The map feels poor on a phone | Phone use never depends on it |
| Building outpaces use, again | Nothing after step 3 starts until step 3 is in daily use |

## Needed from the owner

**Before step 3:** the spreadsheet as CSV, and whether to use Telegram for phone
notifications.

**Before step 5:** your time categories, and pounds or kilograms.

**Before step 7:** an iCloud app-specific password, set on the server and never
committed, and a new iCloud calendar called "Navi".

**To use it away from this machine:** navi deployed on the home server with
Cloudflare Access, following [the ingress guide](../ops/cloudflared-ingress.md).

## What this changes in the existing documents

Applied as each step lands, not before:

| Document | Change |
|---|---|
| Principle 2, history is immutable | Corrections allowed, with the old value kept |
| S3, scope | Widened from reminders, events and goals to the workspace |
| D-008, how `missed` is assigned | Can be corrected afterwards |
| D-022, no single-page app | Superseded for the map only |
| D-024, goals | Gains repeating series and more metrics |
| Q-10, Q-11, Q-12 | Settled by the Apple Calendar section |
| P7 events | Replaced by steps 4 and 7; Google sync is dropped |
