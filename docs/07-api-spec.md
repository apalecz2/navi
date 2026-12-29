# API Specification

All JSON, all timestamps ISO-8601 UTC with a `Z` suffix. Base path `/api` unless
otherwise noted.

Routed with stdlib `net/http.ServeMux`. Since Go 1.22 it handles method matching
and path wildcards — `mux.HandleFunc("POST /api/occurrences/{id}/resolve", h)` —
which covers every route in this document. A third-party router would buy nothing
here; middleware is ordinary `func(http.Handler) http.Handler`.

## Authentication

Three separate mechanisms, because three callers with genuinely different
constraints hit this service.

| Surface | Paths | Mechanism | Why |
|---|---|---|---|
| Web app | `/`, `/api/*` | Cloudflare Access, one-time PIN | Browser sessions, so a real identity layer is free |
| Calendar subscription | `/calendar/{token}.ics` | Long random path token | Google and Apple calendar clients cannot authenticate interactively |
| Claude | `/mcp` | The access key as a bearer token, or an OAuth token obtained with it | Cannot pass an emailed PIN |
| Transport webhooks | `/webhook/telegram`, on telegram-service | Telegram's shared secret, plus the sender allowlist | Provider-defined |
| Forwarded messages and taps | `/internal/messages`, `/internal/buttons` | Bearer token shared with telegram-service; not exposed through the tunnel | One caller, on the container network |
| Health | `/healthz` | Open | Needs to work when everything else does not |
| Metrics | `/metrics` | Not exposed through the tunnel | Scraped by Prometheus on the container network only |

Notification action buttons do not get their own row. A tap on an inline keyboard
button arrives as a callback query on telegram-service's `/webhook/telegram`
(D-031), so it is authenticated by the webhook secret and filtered by the allowlist before anything else looks at
it. There is no session-less public action path in this service.

The calendar path token is generated into the data directory on first run when
absent (D10) and has no default.

### Action tokens: not present, and what would bring them back

An earlier draft signed a token into every notification, because the push client
issued action requests directly and with no session:

```
token   = base64url(payload) + "." + base64url(hmac_sha256(secret, payload))
payload = {"o": occurrence_id, "a": action, "e": expiry_unix}
```

Scoped to one occurrence and one action, stateless, 24-hour expiry. It is recorded
here because the scheme is correct and should be reused rather than redesigned if
T10 lands — a transport that can only carry a URL has no other way to authorize a
tap, and Q6 exists for exactly that case.

It is not built now because Telegram does not need it. `callback_data` carries the
occurrence id and action over a channel this service already authenticates, and a
64-byte budget holds a 26-character ULID and an action name comfortably. Building
the token scheme anyway would mean maintaining a signing key, a fourth
authentication mechanism, and a public unauthenticated route in order to serve no
caller.


## The workspace API

Everything the app does goes through `/api/ws`, defined in
`internal/wsapi/wsapi.go`. Bodies are JSON, an unknown field is an error, and a
failure is `{"error", "message"}` with a sentence fit to show. Every write is
recorded with who made it.

| Read | |
|---|---|
| `GET state`, `rev` | The whole map and its lists; a number that changes when anything does |
| `GET range?from&to` | Habit days, step logs, events, time and tracked values between two dates |
| `GET search?q`, `review?from&to`, `burndown?scope&from&to&unit`, `exercise?title` | |
| `GET notes/{id}`, `journal/{date}`, `events/{id}`, `history/{id}`, `goals/{id}/history`, `nudges`, `sync`, `connect`, `export` | |

| Write | |
|---|---|
| `POST objects`, `PATCH objects`, `DELETE objects/{id}` | Make anything; move, colour or rename many at once; archive |
| `PATCH tasks/{id}`, `habits/{id}`, `goals/{id}`, `PUT trackers/{id}`, `notes/{id}` | A note save names the text it started from and gets 409 if that changed |
| `POST habits/{id}/day`, `step`, `pause`, `POST pause` | Any past day, any status |
| `POST timer`, `timer/stop`, `time`, `PATCH`/`DELETE time/{id}` | |
| `POST events`, `PATCH`/`DELETE events/{id}?original=` | With `original`, one repeat; without, all of them |
| `POST links`, `DELETE links/{id}`, `POST undo`, `redo`, `import`, `starter`, `sync`, `revoke`, `PATCH settings`, `PUT categories` | |

## Idempotency

Not a separate mechanism. It falls out of the status state machine in
[04-data-model.md](04-data-model.md#status-state-machines).

| Situation | Response |
|---|---|
| Transition is legal | `200`, new state |
| Occurrence already in the requested terminal state | `200`, current state, nothing written |
| Occurrence in a different terminal state | `409`, current state |
| Transition is illegal from the current state | `409`, current state |

A double-tapped notification button and a mobile retry both land in row two. No
idempotency keys, no request deduplication table.

---

## Occurrences

### `GET /api/today`

Everything due today, in local time, with current status. Backs the day view.

```json
{
  "date": "2026-08-05",
  "timezone": "America/Toronto",
  "occurrences": [
    {
      "id": "occ_01H...",
      "item_id": "itm_01H...",
      "title": "vitamins",
      "starts_at": "2026-08-05T13:00:00Z",
      "starts_at_local": "09:00",
      "status": "completed",
      "resolved_at": "2026-08-05T13:12:04Z",
      "resolution_source": "web",
      "notify_policy": "at_time",
      "priority": 3,
      "snooze_depth": 0
    }
  ],
  "counts": { "total": 6, "resolved": 3, "outstanding": 3 }
}
```

### `GET /api/occurrences?from=&to=&status=&item_id=`

Date-range query backing the calendar view. `from` and `to` are required ISO
dates, inclusive, read in the device zone (`schedule.Zones.Local()`, the clock
`/api/today` uses). Capped at 400 days, counting both ends. `status` is any of the
eight statuses and `item_id` an item id; both optional. Every rejection is a 400
`validation_failed` naming the rule and the values.

```json
{
  "from": "2026-10-01", "to": "2026-10-31", "timezone": "Europe/Lisbon",
  "materialized_through": "2026-11-02T14:00:00Z",
  "occurrences": [
    { "id": "...", "item_id": "...", "title": "vitamins",
      "starts_at": "2026-10-05T08:10:00Z", "starts_at_local": "09:10",
      "date_local": "2026-10-05", "status": "pending",
      "is_override": false, "parent_occurrence_id": null,
      "item_archived": false, "snooze_depth": 0 }
  ]
}
```

It is a row listing: snoozed parents are included, archived items' rows are
included (history keeps its titles), and `materialized_through` is
`kv.last_materialized_through` so a client can tell "not generated yet" from
"nothing scheduled". `null` means nothing has ever been materialized. The
calendar *view* draws a chain once; this endpoint does not.

### `POST /api/occurrences/{id}/resolve`

The single resolution endpoint. Used by the web app, by telegram-service for a
button tap, and, internally, by the agent's `bulk_resolve`.

```json
{ "status": "completed", "note": null, "source": "web" }
```

`status` is one of `completed`, `skipped`, `missed`.

Side effects on success:

- Writes `status`, `resolved_at`, `resolution_note`, `resolution_source`
- Cancels a pending notification if the occurrence had not yet fired
- Rolls the snooze chain up if the occurrence has a parent

`applied` on the response is `false` when the occurrence was already in the
requested state and nothing was written.

The roll-up is a **read** over the `chains` view, taken inside the same
transaction as the write and returned as a `chain` object on the response. It
never writes to ancestors: they are `snoozed`, which is terminal, and history is
immutable. It is present on every response and not only on a child's, because an
occurrence that was never snoozed is a chain of one — reporting it that way is
what keeps "a chain counts once" a single rule rather than two.

### `POST /api/occurrences/{id}/snooze`

```json
{ "delta": "1h", "source": "web" }
```

`delta` is one of `10m`, `1h`, `tonight`, `tomorrow` (R9). `source` is required
and takes the same four values `resolve` does: the parent's `resolution_source`
column and the `source` label on
`navi_occurrence_transitions_total{from,to,source}` both need it, and neither can
guess. There is no `note` — a snooze is not a resolution anyone attaches a reason
to.

Returns `200` with the child, the parent, and the chain roll-up:

```json
{
  "occurrence": {
    "id": "occ_01H...", "item_id": "itm_01H...",
    "starts_at": "2026-08-05T19:00:00Z", "status": "pending",
    "is_override": true, "parent_occurrence_id": "occ_01G...", "snooze_depth": 1
  },
  "parent": {
    "id": "occ_01G...", "starts_at": "2026-08-05T13:00:00Z",
    "status": "snoozed", "resolved_at": "2026-08-05T18:02:11Z",
    "resolution_source": "web"
  },
  "chain": {
    "root_id": "occ_01G...", "scheduled_at": "2026-08-05T13:00:00Z",
    "snooze_count": 1, "was_completed": false, "completed_at": null
  }
}
```

The parent is in the response because R6's whole point is that its `starts_at`
did not move, and a body carrying only the child cannot show that. The chain is
D-011 made reportable, so no surface has to walk `parent_occurrence_id` for
itself.

Re-snoozing an already-`snoozed` occurrence is the idempotency table's second
row: `200`, nothing written, and the **same** child returned rather than a
second one minted. Snoozing a `pending` occurrence is a `409` — `notified →
snoozed` is the only edge the transition table has, so a reminder that has not
fired has nothing to be pushed back from.

Returns `409` if `snooze_depth` has reached the item's cap, and resolves the
chain as `missed` in that case — the write happens, and `current_state` reports
it:

```json
{
  "error": "snooze_cap_reached",
  "message": "domain: snooze cap reached: depth 3 of 3",
  "current_state": "missed"
}
```

This is the only path in the service that assigns `missed` before P3's
reconciler exists, and it is the one [04-data-model.md](04-data-model.md#streaks-and-snooze-chains)
blesses by name: "a chain is `missed` if the terminal link is `missed`,
including snooze-cap exhaustion."

### `POST /api/occurrences/bulk-resolve`

Atomic. All or nothing. Backs the agent's `bulk_resolve` tool.

```json
{
  "resolutions": [
    { "occurrence_id": "occ_01H...", "status": "completed" },
    { "occurrence_id": "occ_01H...", "status": "completed" },
    { "occurrence_id": "occ_01H...", "status": "skipped", "note": "on vacation" }
  ]
}
```

Response includes per-item outcomes and a summary. If any occurrence id is
invalid, nothing is written and the response identifies which one.

### Notification button taps

Not an HTTP route on this service. A tap on Done, Snooze, or Skip arrives as a
Telegram callback query on telegram-service (D-031), which calls
`POST /api/occurrences/{id}/resolve` or `/snooze` with `source: "notification"`.
The rest of this section describes what that service does. Same endpoint, same state machine, same
transition rules — D-014 is satisfied by one surface fewer, not by a special case.

The adapter's obligations on a tap, in order:

1. Verify the webhook secret and the sender allowlist, as with any inbound update
2. Decode `callback_data` into an occurrence id and an action
3. Resolve, taking whatever the state machine returns
4. `answerCallbackQuery` to clear the client's spinner, with the outcome as the
   toast text — including on a `409`, where the toast reports the current state
5. `editMessageText` to fold the outcome into the original message and drop the
   keyboard

Step five is why N6 changed. The original message is edited rather than followed by
a confirmation push, so a resolved reminder leaves one message in the chat instead
of two. A transport that cannot edit a message it has already sent falls back to
sending the short confirmation, which is what N6 now says.

Double-tapping is handled by the state machine exactly as it is everywhere else,
so no deduplication lives in the adapter. The keyboard is usually gone by the
second tap; when it is not, the second tap is a `200` no-op or a `409` and the
toast says so.

#### `callback_data` framing

Version-prefixed and colon-separated:

```
n1:<action>:<occurrence-id>[:<arg>]
```

`action` is one of `complete`, `skip`, `snooze`, `menu`, `back`. `arg` is present
only on `snooze` and is one of the four deltas. The worst case is
`n1:snooze:01ARZ3NDEKTSV4RRFFQ69G5FAV:tomorrow` — 45 bytes against Telegram's 64,
which is the budget the action-tokens note above relies on.

Colon separates unambiguously: a ULID is Crockford base32, the action names are
lowercase ASCII, and none of the four deltas contains one. The `n1` prefix makes
a later change of format *distinguishable* rather than ambiguous — a button
rendered before a redeploy and tapped after it decodes as an unknown version and
is refused, instead of being parsed under the new rules into some other
occurrence's id.

A payload that fails to decode — unknown version, wrong field count, an action
outside the set, an id that is not a ULID, an `arg` on an action that takes none —
takes one path: no store call, no edit, an `answerCallbackQuery` saying the button
is no longer valid, a `callback_decode` drop counted, and **`200` to Telegram**.
The keyboard is left in place because nothing was resolved, and the `200` is
deliberate: a non-2xx makes Telegram redeliver a payload that will fail to decode
every time. A well-formed id for a row that no longer exists is a different case —
it reaches the store, comes back not-found, and says so.

#### Snooze: one button, four presets

N4 describes one Snooze button and R9 defines four presets. The button opens them
rather than picking one, because a default delta would put the other three out of
reach on the only transport there is.

So `Snooze` renders with `action = menu`, and a tap swaps the keyboard for the
four presets plus a way back, via `editMessageReplyMarkup`. `menu` and `back`
resolve nothing and never reach the state machine at all — that separation is what
makes a non-resolving button safe to sit beside three resolving ones. Two taps,
still no typing and no navigating.

Two-stage rendering is the adapter's decision and nothing above it knows: the
scheduler still describes three actions, and `Action.Arg` carries the chosen delta
back.

---

## Items

### `GET /api/items?filter=active|all|paused`

### `POST /api/items`

```json
{
  "title": "evening walk",
  "kind": "reminder",
  "schedule": {
    "kind": "windowed",
    "rrule": "FREQ=WEEKLY;BYDAY=MO,TU,WE,TH,FR",
    "window": ["17:00", "21:00"]
  },
  "tz": "America/Toronto",
  "tz_mode": "floating",
  "notify_policy": "at_time",
  "priority": 3
}
```

Materializes synchronously and returns `next_occurrences`, the first three
concrete timestamps. This is what the agent's confirmation is built from.

`400` on validation failure, with the specific rule that failed named in the body,
because that text is fed back into the escalation ladder.

### `PATCH /api/items/{id}`

```json
{
  "scope": "future_all",
  "changes": { "schedule": { "kind": "fixed", "rrule": "FREQ=DAILY", "at": "20:00" } }
}
```

`scope` is `future_all`, `from_date` (with `from_date`), or `single` (with
`occurrence_id`). Re-materializes only if a schedule-affecting field changed.
Returns `next_occurrences`.

### `DELETE /api/items/{id}`

Sets `archived_at`, deletes `pending` occurrences, retains resolved history.

### `POST /api/items/{id}/pause` and `POST /api/pause`

```json
{ "until": "2026-08-12" }
```

Item-scoped and global respectively. `until` is a date, not an instant, and it
resolves to local midnight in the **device** timezone — "until Monday" means
through Sunday night and back to normal at Monday 00:00 local. The item's own
zone is not consulted: a pause is a statement about where the user will be.

`{ "until": null }` lifts the pause. The spec originally showed only the setting
half; a suspension with no way out would make "I'm away until Monday" a worse
deal than the eighteen individual skips [I6](01-requirements.md) exists to
replace, and the same statement writes both, so it is one field rather than a
second endpoint. Item-scoped clears `items.paused_until`; global deletes
`kv.global_pause_until` outright, so "absent" stays the only representation of
"not paused".

Both re-materialize before returning, which is what actually empties the
calendar: a paused item is not skipped by the materializer, it is materialized
to an *empty set*, so the same pass that stops generating new rows deletes the
pending ones already sitting inside the window
([05-schedule-spec.md](05-schedule-spec.md#pause)). History and `is_override`
rows are untouched, enforced by the delete guard in SQL rather than by this
endpoint.

```json
{
  "paused_until": "2026-08-12T04:00:00Z",
  "item": { "id": "itm_01H...", "title": "stretching", "active": true,
            "paused_until": "2026-08-12T04:00:00Z" },
  "occurrences_deleted": 18
}
```

The global route returns `items` (how many were re-planned) in place of `item`.
`occurrences_deleted` is the count the request has no way to predict and every
caller wants: it is the eighteen skips that did not happen, made visible.

Neither route consults the status state machine, and neither can return a 409.
A pause is not a resolution — the occurrences inside the window are *deleted*,
not completed, skipped, or missed, and keeping those two mechanisms apart is the
whole of what I6 buys.

---

## Goals

**Status:** only `GET /api/goals/{id}/progress` is an HTTP route (session 23); the rest of this section is reached through the agent's four goal tools, see [11-goals-spec.md](11-goals-spec.md).

### `GET /api/goals?filter=active|all`

### `POST /api/goals`

```json
{
  "title": "gym four times this week",
  "period_kind": "week",
  "item_id": "itm_01H...",
  "target_count": 4
}
```

`item_id` and `target_count` are set together for an item-linked goal, and both
omitted for a freestanding one. `400` on validation failure, same shape as
`POST /api/items` — the specific rule that failed, named in the body, because
that text is what the escalation ladder reads.

### `PATCH /api/goals/{id}`

Title, period bounds, or status (`abandoned` only — `met`/`missed` are set only
by evaluation, never by direct write).

### `POST /api/goals/{id}/progress`

Freestanding goals only. `409` on an item-linked goal — its progress has no
write path, it is a read over `chains`.

```json
{ "progress_pct": 60, "note": "first draft done" }
```

Appends a `goal_updates` row. At least one of `progress_pct` or `note` is
required.

### `GET /api/goals/{id}/progress`

The full `goal_updates` history for a freestanding goal, or the `chains`-derived
progress series for an item-linked one — same response shape either way, so a
chart component does not need to know which kind of goal it is rendering. Built
session 23 as `stats.Service.GoalProgress`. `400` for a malformed id, `404` for
an unknown goal, `Cache-Control: no-store`.

```json
{
  "goal_id": "01…", "title": "gym", "status": "active",
  "kind": "item_linked", "unit": "completions",
  "period_kind": "week", "period_start": "2026-09-28", "period_end": "2026-10-04",
  "timezone": "America/Toronto", "item_id": "01…",
  "target": 3, "current": 4, "velocity_per_week": 4, "met": true,
  "points": [{"date": "2026-09-28", "at": "2026-09-29T03:59:59Z", "value": 1,
              "velocity_per_week": 1, "note": null}]
}
```

`kind` is `item_linked` or `freestanding`; `unit` is `completions` or `percent`.
Item-linked: one point per local day from `period_start` to today (or `period_end`),
`value` = `CountCompletedChains` at the end of that day, the closing point being the
goal's own progress as of now, so the last point equals `current` and the summary's
`completed`. `velocity_per_week` on a point is `GoalProgress.Velocity` at that
instant. Freestanding: one point per `goal_updates` row as written; `target` is 100,
`value` is null on a note-only update, and every velocity is null — no rate is
invented for it (11-goals-spec, Velocity).

---

## Statistics

All three routes take `range=week|month|quarter|all` (default `month`) and an
optional `item_id`. Ranges are trailing windows in the device zone, and the
definition of every figure is in
[04-data-model.md](04-data-model.md#statistics-definitions). A bad parameter is a
`400 validation_failed` naming the field. An `item_id` that does not exist is also a
`400`; an archived item is accepted.

### `GET /api/stats/summary?range=week|month|quarter|all&item_id=`

```json
{
  "range": "month", "timezone": "America/Toronto",
  "from": "2026-09-04", "to": "2026-10-03", "item_id": null,
  "totals": {"chains": 12, "completed": 8, "skipped": 1, "missed": 2,
             "awaiting": 1, "open": 0, "settled": 10},
  "completion_rate": 0.8, "median_lag_minutes": 40, "lag_samples": 7,
  "items": [{
    "item_id": "01…", "title": "evening walk", "archived": false,
    "totals": {"…": "same shape"}, "completion_rate": 0.8,
    "current_streak": 2, "longest_streak": 4,
    "median_lag_minutes": 40, "lag_samples": 7,
    "recent_skip_notes": ["on vacation"]
  }],
  "goals": [{
    "goal_id": "01…", "title": "gym", "status": "active",
    "period_kind": "week", "period_start": "2026-09-28", "period_end": "2026-10-04",
    "item_id": "01…", "completed": 2, "target": 3, "velocity_per_week": 2, "met": false,
    "progress_pct": null, "note": null
  }]
}
```

`completion_rate` and `median_lag_minutes` are `null` when there is nothing to
compute them from, never `0`. Streaks are lifetime and do not change with `range`.
`goals` lists goals that are active or whose period overlaps the window (with
`item_id`, only goals linked to it); an item-linked goal carries `completed`,
`target` and `velocity_per_week`, a freestanding one `progress_pct` and `note`, and
the other kind's fields are `null`. They come from the same reads the agent's
context block uses.

### `GET /api/stats/timeseries?range=&bucket=day|week&item_id=`

`buckets` is a zero-filled list of `{start, totals, completion_rate}` from the start
of the window to today. `start` is the local date, or the local Monday for
`bucket=week`; the first bucket of a trailing window can be partial. For
`range=all` the first bucket is the earliest chain's.

### `GET /api/stats/heatmap?range=&item_id=`

`cells` is a 7×24 grid of completed-chain counts, `cells[d][h]` for local weekday `d`
(0 = Monday) and hour `h`, with `total`, `max` and `weekdays` labels. It buckets by
when the chain was *completed*, which for a completion reported at a 21:00 check-in
is the report, not the deed.

All three read the `chains` view through `internal/stats`, the same service the
agent's `get_stats` tool calls, so a snooze chain counts once and the tool's numbers
are byte-identical to the dashboard's. The handlers serialise the service's typed
result and compute nothing.

---

## Calendar

### `GET /calendar/{token}.ics?from=&to=`

iCalendar feed of materialized occurrences. `from` and `to` are inclusive ISO
dates in the device zone, defaulting to 30 days back and 90 days forward, capped
at 400 days. A wrong token is a plain 404, byte-identical to an unknown path, so
the route does not confirm it exists; a bad range after a good token is a 400.
The token is `calendar_token` in the data directory (D10); rotate it by deleting
the file and restarting.

**What a kind exports as** (corrected in session 24: the first draft sent
`windowed` as a recurring event, which has one start time where every windowed
occurrence has its own drawn one):

- `fixed` — one recurring `VEVENT` with its `RRULE`. A rule with `COUNT` or
  `UNTIL` is re-expressed as the `UNTIL` it implies, since `DTSTART` slides with
  the requested range.
- `windowed`, `fuzzy` — one standalone `VEVENT` per occurrence, at the drawn time.
- `one_off` — one standalone `VEVENT`; if it has not materialized yet it is
  written from its schedule, under the same UID it will keep.
- Reminders are zero-duration events (no `DTEND`) and `TRANSPARENT`.

**Exceptions to a `fixed` series.** Inside the materialization horizon the rows
are the truth and the rule is checked against them; past it the rule speaks.

| Case | Representation |
|---|---|
| Skipped instance | `RECURRENCE-ID` override on the series UID with `STATUS:CANCELLED` |
| Snoozed parent | `EXDATE`; the chain is drawn once, as its live link, a standalone event |
| Snooze child | standalone `VEVENT`, UID from the occurrence id |
| Single edit (`is_override`) | `EXDATE` on the slot it left, standalone event for the moved row |
| Pause window / deleted pending rows | `EXDATE` for every slot with no row inside the horizon, and for slots before a known pause end beyond it |
| Slot in a DST gap or fold | `EXDATE` plus a standalone event at the instant `schedule.Instant` chose |

An edit is not a `RECURRENCE-ID` override because the row keeps no record of the
slot it moved from; pairing it would be a guess.

**Past the horizon.** `fixed` and `one_off` items continue for the whole range.
`windowed` and `fuzzy` stop at `kv.last_materialized_through` (about 30 days),
because their times do not exist yet; the feed grows as the nightly run extends
the horizon. The feed carries `X-NAVI-MATERIALIZED-THROUGH` so an empty stretch
can be told from a quiet one.

**Time zones.** Every item resolves through `schedule.Zones.For`, exactly as the
materializer does. A series carries `TZID` and a generated `VTIMEZONE`; standalone
events are UTC. iCal floating times are not used for `tz_mode = floating`: Google
reads them in the account's zone and Apple in the device's, but Navi fires at an
absolute instant resolved in the device zone, and the feed must show that
instant. A device-zone change therefore rewrites the series' `TZID` at the next
refresh.

**Identity.** UIDs are `{item_id}@navi` for a series and a one-off, and
`{occurrence_id}@navi` for a standalone row. `DTSTAMP` and `LAST-MODIFIED` are the
last modification the feed can read (the item's `updated_at`, the occurrence's
`resolved_at`), `SEQUENCE` is that instant in minutes since 2020-01-01, so an edit
raises it with no stored counter. A device-zone change and a global pause alter a
series without touching either timestamp; the UID still makes the client update
in place.

Includes `X-PUBLISHED-TTL:PT1H` and `REFRESH-INTERVAL`, which Google and Apple
treat as a hint rather than an instruction. Refresh timing is not under this
service's control.

---

## Webhooks and health

### `POST /internal/messages`

A chat message forwarded by telegram-service, registered when `NOTIFY_TRANSPORT`
or `CHAT_TRANSPORT` is `telegram`. Requires `Authorization: Bearer
$TELEGRAM_SERVICE_TOKEN`. The service has already verified Telegram's webhook
secret and dropped anything not from the allowlisted sender.

```json
{ "sender_id": "111", "text": "remind me to stretch", "transport": "telegram",
  "external_id": "<telegram update id>", "received_at": "2026-12-21T15:04:05Z" }
```

Recorded to `conversations`, deduplicated on `external_id`, where it waits for the
conversation loop: commands go to the coach, and other text to the chat model when
there is one. `200` once it is stored, including for a duplicate. `400` without an
`external_id`, `401` for a wrong token, `500` when the write failed; any non-2xx
makes Telegram redeliver the update.

### `POST /internal/buttons`

A tap on a button that only navi understands (`data` starting `w1:`), with the same
bearer token: `{ "data": "w1:t:..." }`. The answer says what to show:

```json
{ "toast": "Done", "body": "Tap what you did.", "buttons": [[{ "label": "✅ Read", "data": "w1:t:..." }]] }
```

An empty `body` leaves the message as it is. Failures the owner can act on are a
`200` with a toast. Taps on Done, Snooze and Skip use the routes above instead.

### `GET /healthz`

```json
{
  "status": "ok",
  "db": "ok",
  "loops": {
    "scheduler":   { "last_tick": "2026-08-05T18:42:03Z", "healthy": true },
    "copywriter":  { "last_tick": "2026-08-05T18:42:00Z", "healthy": true },
    "reconciler":  { "last_tick": "2026-08-05T18:42:00Z", "healthy": true },
    "materializer":{ "last_run":  "2026-08-05T04:00:00Z", "healthy": true }
  },
  "horizon_days": 30,
  "pending_overdue": 0
}
```

`pending_overdue` above zero means the scheduler has stalled, which is the one
failure worth alerting on. Everything else in this service degrades visibly on its
own.

### `GET /metrics`

Prometheus exposition format, the series listed in
[03-architecture.md](03-architecture.md#observability). Bound to the container
network and deliberately absent from the Cloudflare Tunnel ingress table: it
carries no secrets but it does describe usage patterns in detail, and there is no
reason for it to leave the host.

`/healthz` and `/metrics` answer different questions. `/healthz` is a liveness
check for a human or a restart policy. `/metrics` is the time series that shows a
loop slowing down before it stops, which is the failure this system is otherwise
silent about.

---

## Error format

```json
{
  "error": "validation_failed",
  "message": "min_gap_hours 8 cannot be satisfied with count 5 over period 'day'",
  "field": "schedule.min_gap_hours"
}
```

The `message` field is written to be fed back to a model verbatim during
escalation, so it names the rule and the offending values rather than saying
"invalid schedule".
