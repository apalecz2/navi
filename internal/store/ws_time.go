package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/aidenpaleczny/navi/internal/domain"
)

// TimeCategory says what kind of time a block was. What counts as wasted is the
// owner's setting, never the app's opinion.
type TimeCategory struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Color    string `json:"color"`
	CountsAs string `json:"counts_as"`
	Position int    `json:"position"`
	Archived bool   `json:"archived"`
}

func categoryDest(c *TimeCategory) []any {
	return []any{&c.ID, &c.Name, &c.Color, &c.CountsAs, &c.Position, &c.Archived}
}

// ListCategories returns every category, archived ones included so that old
// entries keep their colour.
func (s *Store) ListCategories(ctx context.Context) ([]TimeCategory, error) {
	return collect(ctx, s.reader, categoryDest, `SELECT id, name, color, counts_as, position, archived FROM time_categories ORDER BY position, name`)
}

// PutCategory creates or replaces a category.
func (s *Store) PutCategory(ctx context.Context, c TimeCategory) (TimeCategory, error) {
	if c.ID == "" {
		c.ID = domain.NewID()
	}
	err := s.wtx(ctx, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `INSERT INTO time_categories (id, name, color, counts_as, position, archived) VALUES (?,?,?,?,?,?)
ON CONFLICT (id) DO UPDATE SET name = excluded.name, color = excluded.color, counts_as = excluded.counts_as, position = excluded.position, archived = excluded.archived`,
			c.ID, c.Name, c.Color, c.CountsAs, c.Position, c.Archived)
		if err != nil {
			return domain.Invalid("category_valid", "name", "that category could not be saved; names must be unique")
		}
		return nil
	})
	return c, err
}

// TimeEntry is a block of time. EndedAt nil is the running timer, of which
// there is at most one.
type TimeEntry struct {
	ID         string  `json:"id"`
	ObjectID   *string `json:"object_id"`
	CategoryID *string `json:"category_id"`
	StartedAt  string  `json:"started_at"`
	EndedAt    *string `json:"ended_at"`
	Note       string  `json:"note"`
	Source     string  `json:"source"`
	Title      *string `json:"title"`
	// Parts, when there are any, share the block out between several things.
	// ObjectID and CategoryID are then empty, and the minutes of each part are
	// an estimate.
	Parts      []TimePart `json:"parts"`
	EventID    *string    `json:"event_id"`    // the event it was logged from
	EventStart *string    `json:"event_start"` // which appearance of it, '' if it does not repeat
}

// TimePart is one of several things a block held. Share is its weight against
// the others.
type TimePart struct {
	ObjectID   *string `json:"object_id"`
	CategoryID *string `json:"category_id"`
	Share      int     `json:"share"`
	Title      *string `json:"title,omitempty"`
}

// Split calls f with each thing the block held and its fraction of it.
func (e TimeEntry) Split(f func(objectID, categoryID *string, fraction float64)) {
	if len(e.Parts) == 0 {
		f(e.ObjectID, e.CategoryID, 1)
		return
	}
	total := 0
	for _, p := range e.Parts {
		total += p.Share
	}
	for _, p := range e.Parts {
		f(p.ObjectID, p.CategoryID, float64(p.Share)/float64(max(total, 1)))
	}
}

type jsonParts []TimePart

func (j *jsonParts) Scan(v any) error {
	var r rawText
	if err := r.Scan(v); err != nil {
		return err
	}
	return json.Unmarshal(r, (*[]TimePart)(j))
}

func partsText(parts []TimePart) string {
	out := make([]TimePart, len(parts))
	for i, p := range parts {
		p.Title = nil // read from the object every time
		out[i] = p
	}
	b, _ := json.Marshal(out) // strings and numbers cannot fail
	return string(b)
}

// Span returns the block's bounds, using now for a running timer.
func (e TimeEntry) Span(now time.Time) (time.Time, time.Time) {
	a, _ := domain.ParseTime(e.StartedAt)
	if e.EndedAt == nil {
		return a, now
	}
	b, _ := domain.ParseTime(*e.EndedAt)
	return a, b
}

const timeSelect = `SELECT t.id, t.object_id, t.category_id, t.started_at, t.ended_at, t.note, t.source, o.title,
  (SELECT json_group_array(json_object('object_id', p.value ->> 'object_id', 'category_id', p.value ->> 'category_id', 'share', p.value ->> 'share', 'title', po.title))
   FROM json_each(t.parts) p LEFT JOIN objects po ON po.id = p.value ->> 'object_id'), t.event_id, t.event_start
FROM time_entries t LEFT JOIN objects o ON o.id = t.object_id `

func timeDest(e *TimeEntry) []any {
	return []any{&e.ID, &e.ObjectID, &e.CategoryID, &e.StartedAt, &e.EndedAt, &e.Note, &e.Source, &e.Title, (*jsonParts)(&e.Parts), &e.EventID, &e.EventStart}
}

// ListTime returns every entry that overlaps [from, to).
func (s *Store) ListTime(ctx context.Context, from, to time.Time) ([]TimeEntry, error) {
	return collect(ctx, s.reader, timeDest, timeSelect+`WHERE t.started_at < ? AND ifnull(t.ended_at, '9999') > ? ORDER BY t.started_at`, domain.FormatTime(to), domain.FormatTime(from))
}

// RunningTimer returns the running entry, or ErrNotFound.
func (s *Store) RunningTimer(ctx context.Context) (TimeEntry, error) {
	return one(ctx, s.reader, timeDest, timeSelect+`WHERE t.ended_at IS NULL`)
}

// LastTimeEnd returns when the most recent logged block ended.
func (s *Store) LastTimeEnd(ctx context.Context) (time.Time, bool, error) {
	var v *string
	if err := s.reader.QueryRowContext(ctx, `SELECT max(ended_at) FROM time_entries`).Scan(&v); err != nil {
		return time.Time{}, false, fmt.Errorf("store: last time: %w", err)
	}
	if v == nil {
		return time.Time{}, false, nil
	}
	t, err := domain.ParseTime(*v)
	return t, err == nil, err
}

// StartTimer stops whatever is running and starts a new entry.
func (s *Store) StartTimer(ctx context.Context, e TimeEntry, at time.Time) (TimeEntry, error) {
	e.ID, e.StartedAt = domain.NewID(), domain.FormatTime(at)
	err := s.wtx(ctx, func(tx *sql.Tx) error {
		if err := stopTx(ctx, tx, at); err != nil && !errors.Is(err, ErrNotFound) {
			return err
		}
		return putTimeTx(ctx, tx, e, false)
	})
	if err != nil {
		return TimeEntry{}, err
	}
	return one(ctx, s.reader, timeDest, timeSelect+`WHERE t.id = ?`, e.ID)
}

// StopTimer ends the running entry, or returns ErrNotFound.
func (s *Store) StopTimer(ctx context.Context, at time.Time) error {
	return s.wtx(ctx, func(tx *sql.Tx) error { return stopTx(ctx, tx, at) })
}

func stopTx(ctx context.Context, tx dbtx, at time.Time) error {
	var id, started string
	if err := tx.QueryRowContext(ctx, `SELECT id, started_at FROM time_entries WHERE ended_at IS NULL`).Scan(&id, &started); err != nil {
		return notFound("store: stop timer", err)
	}
	end := domain.FormatTime(at)
	if end <= started {
		// Started and stopped inside a second: a slip, not a block of time.
		_, err := tx.ExecContext(ctx, `DELETE FROM time_entries WHERE id = ?`, id)
		return err
	}
	_, err := tx.ExecContext(ctx, `UPDATE time_entries SET ended_at = ? WHERE id = ?`, end, id)
	return err
}

// PutTime creates or replaces an entry. Entries never overlap: a day has to add
// up to a day.
func (s *Store) PutTime(ctx context.Context, e TimeEntry) (TimeEntry, error) {
	replace := e.ID != ""
	if !replace {
		e.ID = domain.NewID()
	}
	err := s.wtx(ctx, func(tx *sql.Tx) error { return putTimeTx(ctx, tx, e, replace) })
	if err != nil {
		return TimeEntry{}, err
	}
	return one(ctx, s.reader, timeDest, timeSelect+`WHERE t.id = ?`, e.ID)
}

func putTimeTx(ctx context.Context, tx dbtx, e TimeEntry, replace bool) error {
	if e.EndedAt != nil && *e.EndedAt <= e.StartedAt {
		return domain.Invalid("time_order", "ended_at", "a block has to end after it starts")
	}
	clash, err := one(ctx, tx, timeDest, timeSelect+`WHERE t.id <> ? AND t.started_at < ifnull(?, '9999') AND ifnull(t.ended_at, '9999') > ? LIMIT 1`, e.ID, e.EndedAt, e.StartedAt)
	if err == nil {
		what := clash.Note
		if clash.Title != nil {
			what = *clash.Title
		} else if len(clash.Parts) > 0 {
			what = "a mixed block"
		}
		if what == "" {
			what = "another block"
		}
		return domain.Invalid("time_overlap", "started_at", "this overlaps %s", what)
	} else if !errors.Is(err, ErrNotFound) {
		return err
	}
	if e.Source == "" {
		e.Source = Actor(ctx)
	}
	if replace {
		return affected(tx.ExecContext(ctx, `UPDATE time_entries SET object_id = ?, category_id = ?, started_at = ?, ended_at = ?, note = ?, parts = ?, event_id = ?, event_start = ? WHERE id = ?`,
			e.ObjectID, e.CategoryID, e.StartedAt, e.EndedAt, e.Note, partsText(e.Parts), e.EventID, e.EventStart, e.ID))
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO time_entries (id, object_id, category_id, started_at, ended_at, note, source, parts, event_id, event_start, created_at) VALUES (?,?,?,?,?,?,?,?,?,?,?)`,
		e.ID, e.ObjectID, e.CategoryID, e.StartedAt, e.EndedAt, e.Note, e.Source, partsText(e.Parts), e.EventID, e.EventStart, domain.FormatTime(time.Now()))
	if err != nil {
		return fmt.Errorf("store: log time: %w", err)
	}
	return nil
}

// GetTime returns one entry.
func (s *Store) GetTime(ctx context.Context, id string) (TimeEntry, error) {
	return one(ctx, s.reader, timeDest, timeSelect+`WHERE t.id = ?`, id)
}

// LastEventCategory returns the category an event's time was last filed under.
func (s *Store) LastEventCategory(ctx context.Context, eventID string) (*string, error) {
	var id *string
	err := s.reader.QueryRowContext(ctx, `SELECT category_id FROM time_entries WHERE event_id = ? AND category_id IS NOT NULL ORDER BY started_at DESC LIMIT 1`, eventID).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	return id, err
}

// DeleteTime removes an entry.
func (s *Store) DeleteTime(ctx context.Context, id string) error {
	return s.wtx(ctx, func(tx *sql.Tx) error {
		return affected(tx.ExecContext(ctx, `DELETE FROM time_entries WHERE id = ?`, id))
	})
}

// --- calendars and events ---

// Calendar is a named set of events; Href is its address on a CalDAV server.
type Calendar struct {
	ID       string  `json:"id"`
	Name     string  `json:"name"`
	Color    string  `json:"color"`
	Href     *string `json:"href"`
	Writable bool    `json:"writable"`
	Visible  bool    `json:"visible"`
	SyncedAt *string `json:"synced_at"`
}

const calendarCols = `id, name, color, href, writable, visible, synced_at`

func calendarDest(c *Calendar) []any {
	return []any{&c.ID, &c.Name, &c.Color, &c.Href, &c.Writable, &c.Visible, &c.SyncedAt}
}

// ListCalendars returns every calendar, the writable one first.
func (s *Store) ListCalendars(ctx context.Context) ([]Calendar, error) {
	return collect(ctx, s.reader, calendarDest, `SELECT `+calendarCols+` FROM calendars ORDER BY writable DESC, name`)
}

// PutCalendar creates or replaces a calendar.
func (s *Store) PutCalendar(ctx context.Context, c Calendar) (Calendar, error) {
	if c.ID == "" {
		c.ID = domain.NewID()
	}
	err := s.wtx(ctx, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `INSERT INTO calendars (`+calendarCols+`) VALUES (?,?,?,?,?,?,?)
ON CONFLICT (id) DO UPDATE SET name = excluded.name, color = excluded.color, href = excluded.href, writable = excluded.writable, visible = excluded.visible, synced_at = excluded.synced_at`,
			c.ID, c.Name, c.Color, c.Href, c.Writable, c.Visible, c.SyncedAt)
		return err
	})
	return c, err
}

// DeleteCalendar removes a read-only calendar and its cached events.
func (s *Store) DeleteCalendar(ctx context.Context, id string) error {
	return s.wtx(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, `DELETE FROM events WHERE calendar_id = ? AND (SELECT writable FROM calendars WHERE id = ?) = 0`, id, id); err != nil {
			return err
		}
		return affected(tx.ExecContext(ctx, `DELETE FROM calendars WHERE id = ? AND writable = 0`, id))
	})
}

// Event is a calendar event. For a repeating one StartsAt anchors the rule.
type Event struct {
	ID         string          `json:"id"`
	CalendarID string          `json:"calendar_id"`
	UID        string          `json:"-"`
	Title      string          `json:"title"`
	StartsAt   string          `json:"starts_at"`
	EndsAt     string          `json:"ends_at"`
	AllDay     bool            `json:"all_day"`
	TZ         string          `json:"tz"`
	RRule      string          `json:"rrule"`
	Exdates    []string        `json:"exdates"`
	Location   string          `json:"location"`
	Notes      string          `json:"notes"`
	Reminders  []string        `json:"reminders"`
	ReadOnly   bool            `json:"read_only"`
	TaskID     *string         `json:"task_id"`
	Href       *string         `json:"-"`
	ETag       *string         `json:"-"`
	Raw        *string         `json:"-"`
	Base       json.RawMessage `json:"-"`
	Dirty      bool            `json:"-"`
	DeletedAt  *string         `json:"-"`
	CreatedAt  string          `json:"created_at"`
	UpdatedAt  string          `json:"updated_at"`

	Overrides []EventOverride `json:"overrides,omitempty"`
}

// EventOverride is one repeat of an event that was moved or renamed.
type EventOverride struct {
	EventID       string `json:"event_id"`
	OriginalStart string `json:"original_start"`
	Title         string `json:"title"`
	StartsAt      string `json:"starts_at"`
	EndsAt        string `json:"ends_at"`
	Location      string `json:"location"`
	Notes         string `json:"notes"`
}

const eventRowCols = `id, calendar_id, uid, title, starts_at, ends_at, all_day, tz, rrule, exdates, location, notes, reminders, read_only, task_id, href, etag, raw, base, dirty, deleted_at, created_at, updated_at`

type jsonStrings []string

func (j *jsonStrings) Scan(v any) error {
	var r rawText
	if err := r.Scan(v); err != nil {
		return err
	}
	return json.Unmarshal(r, (*[]string)(j))
}

func eventRowDest(e *Event) []any {
	return []any{&e.ID, &e.CalendarID, &e.UID, &e.Title, &e.StartsAt, &e.EndsAt, &e.AllDay, &e.TZ, &e.RRule, (*jsonStrings)(&e.Exdates),
		&e.Location, &e.Notes, (*jsonStrings)(&e.Reminders), &e.ReadOnly, &e.TaskID, &e.Href, &e.ETag, &e.Raw, (*rawText)(&e.Base), &e.Dirty, &e.DeletedAt, &e.CreatedAt, &e.UpdatedAt}
}

func (s *Store) events(ctx context.Context, where string, args ...any) ([]Event, error) {
	out, err := collect(ctx, s.reader, eventRowDest, `SELECT `+eventRowCols+` FROM events WHERE `+where+` ORDER BY starts_at, id`, args...)
	if err != nil {
		return nil, err
	}
	ovs, err := collect(ctx, s.reader, func(o *EventOverride) []any {
		return []any{&o.EventID, &o.OriginalStart, &o.Title, &o.StartsAt, &o.EndsAt, &o.Location, &o.Notes}
	}, `SELECT event_id, original_start, title, starts_at, ends_at, location, notes FROM event_overrides ORDER BY original_start`)
	if err != nil {
		return nil, err
	}
	at := map[string]int{}
	for i, e := range out {
		at[e.ID] = i
	}
	for _, o := range ovs {
		if i, ok := at[o.EventID]; ok {
			out[i].Overrides = append(out[i].Overrides, o)
		}
	}
	return out, nil
}

// EventsTouching returns the events that could appear in [from, to): singles
// that overlap it and every repeating event that had begun by its end.
func (s *Store) EventsTouching(ctx context.Context, from, to time.Time) ([]Event, error) {
	return s.events(ctx, `deleted_at IS NULL AND starts_at < ? AND (rrule <> '' OR ends_at > ?)`, domain.FormatTime(to), domain.FormatTime(from))
}

// CalendarEvents returns everything stored for a calendar, tombstones included.
func (s *Store) CalendarEvents(ctx context.Context, calendarID string) ([]Event, error) {
	return s.events(ctx, `calendar_id = ?`, calendarID)
}

// GetEvent returns one event that has not been deleted.
func (s *Store) GetEvent(ctx context.Context, id string) (Event, error) {
	out, err := s.events(ctx, `id = ? AND deleted_at IS NULL`, id)
	if err != nil {
		return Event{}, err
	}
	if len(out) == 0 {
		return Event{}, fmt.Errorf("store: event: %w", ErrNotFound)
	}
	return out[0], nil
}

// PutEvent writes an event whole, overrides included. The caller sets Dirty:
// true for a change made here, false for one that came from the server.
func (s *Store) PutEvent(ctx context.Context, e Event) (Event, error) {
	now := domain.FormatTime(time.Now())
	if e.ID == "" {
		e.ID, e.CreatedAt = domain.NewID(), now
	}
	if e.UID == "" {
		e.UID = e.ID + "@navi"
	}
	if e.Exdates == nil {
		e.Exdates = []string{}
	}
	e.UpdatedAt = now
	ex, err := json.Marshal(e.Exdates)
	if err != nil {
		return e, fmt.Errorf("store: put event: %w", err)
	}
	if e.Reminders == nil {
		e.Reminders = []string{}
	}
	rem, err := json.Marshal(e.Reminders)
	if err != nil {
		return e, fmt.Errorf("store: put event: %w", err)
	}
	var base any
	if len(e.Base) > 0 {
		base = string(e.Base)
	}
	err = s.wtx(ctx, func(tx *sql.Tx) error {
		if err := moveKeysTx(ctx, tx, e); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO events (`+eventRowCols+`) VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)
ON CONFLICT (id) DO UPDATE SET title = excluded.title, starts_at = excluded.starts_at, ends_at = excluded.ends_at, all_day = excluded.all_day, tz = excluded.tz,
  rrule = excluded.rrule, exdates = excluded.exdates, location = excluded.location, notes = excluded.notes, reminders = excluded.reminders,
  read_only = excluded.read_only, task_id = excluded.task_id, href = excluded.href, etag = excluded.etag, raw = excluded.raw, base = excluded.base,
  dirty = excluded.dirty, deleted_at = excluded.deleted_at, updated_at = excluded.updated_at`,
			e.ID, e.CalendarID, e.UID, e.Title, e.StartsAt, e.EndsAt, e.AllDay, e.TZ, e.RRule, string(ex), e.Location, e.Notes, string(rem),
			e.ReadOnly, e.TaskID, e.Href, e.ETag, e.Raw, base, e.Dirty, e.DeletedAt, e.CreatedAt, e.UpdatedAt); err != nil {
			return fmt.Errorf("store: put event: %w", err)
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM event_overrides WHERE event_id = ?`, e.ID); err != nil {
			return fmt.Errorf("store: put event: %w", err)
		}
		for _, o := range e.Overrides {
			if _, err := tx.ExecContext(ctx, `INSERT INTO event_overrides (event_id, original_start, title, starts_at, ends_at, location, notes) VALUES (?,?,?,?,?,?,?)`,
				e.ID, o.OriginalStart, o.Title, o.StartsAt, o.EndsAt, o.Location, o.Notes); err != nil {
				return fmt.Errorf("store: put event: %w", err)
			}
		}
		// An event on the map shows the event's own title.
		_, err := tx.ExecContext(ctx, `UPDATE objects SET title = ? WHERE id = ? AND type = 'event'`, e.Title, e.ID)
		return err
	})
	return e, err
}

// PurgeEvent forgets an event entirely: once the server has confirmed a delete,
// or when a read-only calendar no longer lists it.
func (s *Store) PurgeEvent(ctx context.Context, id string) error {
	return s.wtx(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, `UPDATE objects SET archived_at = ? WHERE id = ? AND type = 'event'`, domain.FormatTime(time.Now()), id); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, `DELETE FROM events WHERE id = ?`, id)
		return err
	})
}

// EventLink is a thing done during one appearance of an event. OriginalStart is
// empty for an event that does not repeat.
type EventLink struct {
	EventID       string `json:"-"`
	OriginalStart string `json:"-"`
	ID            string `json:"id"`
	Type          string `json:"type"`
	Title         string `json:"title"`
}

// EventLinks returns every link to something not archived, oldest first.
func (s *Store) EventLinks(ctx context.Context) ([]EventLink, error) {
	return collect(ctx, s.reader, func(l *EventLink) []any {
		return []any{&l.EventID, &l.OriginalStart, &l.ID, &l.Type, &l.Title}
	}, `SELECT l.event_id, l.original_start, o.id, o.type, o.title FROM event_links l JOIN objects o ON o.id = l.object_id AND o.archived_at IS NULL ORDER BY l.created_at, o.id`)
}

// SetEventLink links a thing to one appearance, or takes the link away.
func (s *Store) SetEventLink(ctx context.Context, eventID, original, objectID string, on bool) error {
	return s.wtx(ctx, func(tx *sql.Tx) error {
		if !on {
			_, err := tx.ExecContext(ctx, `DELETE FROM event_links WHERE event_id = ? AND original_start = ? AND object_id = ?`, eventID, original, objectID)
			return err
		}
		return affected(tx.ExecContext(ctx, `INSERT INTO event_links (event_id, original_start, object_id, created_at)
SELECT ?, ?, id, ? FROM objects WHERE id = ? AND archived_at IS NULL ON CONFLICT DO UPDATE SET created_at = created_at`, eventID, original, domain.FormatTime(time.Now()), objectID))
	})
}

// moveKeysTx keeps links and logged time with their appearance when a whole
// event moves, or starts or stops repeating, whichever calendar did it.
func moveKeysTx(ctx context.Context, tx dbtx, is Event) error {
	var start, rule string
	err := tx.QueryRowContext(ctx, `SELECT starts_at, rrule FROM events WHERE id = ?`, is.ID).Scan(&start, &rule)
	if errors.Is(err, sql.ErrNoRows) || err == nil && start == is.StartsAt && (rule == "") == (is.RRule == "") {
		return nil
	}
	if err != nil {
		return fmt.Errorf("store: move event keys: %w", err)
	}
	loc, err := time.LoadLocation(is.TZ)
	if err != nil {
		loc = time.UTC
	}
	a, errA := domain.ParseTime(start)
	b, errB := domain.ParseTime(is.StartsAt)
	if err := errors.Join(errA, errB); err != nil {
		return err
	}
	a, b = a.In(loc), b.In(loc)
	day := func(t time.Time) time.Time { return time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, time.UTC) }
	days := int(day(b).Sub(day(a)).Hours() / 24)
	to := func(k string) string {
		if is.RRule == "" {
			return ""
		}
		if k == "" {
			return is.StartsAt
		}
		t, err := domain.ParseTime(k)
		if err != nil {
			return k
		}
		t = t.In(loc)
		return domain.FormatTime(time.Date(t.Year(), t.Month(), t.Day()+days, b.Hour(), b.Minute(), b.Second(), 0, loc))
	}
	for _, t := range [][2]string{{"event_links", "original_start"}, {"time_entries", "event_start"}} {
		keys, err := collect(ctx, tx, func(k *string) []any { return []any{k} }, `SELECT DISTINCT `+t[1]+` FROM `+t[0]+` WHERE event_id = ? AND `+t[1]+` IS NOT NULL`, is.ID)
		if err != nil {
			return err
		}
		// Through a name nothing else has, so a move by one day does not run one
		// appearance into the next.
		for _, pass := range []string{"out", "in"} {
			for _, k := range keys {
				from, next := k, "~"+k
				if pass == "in" {
					from, next = "~"+k, to(k)
				}
				if _, err := tx.ExecContext(ctx, `UPDATE OR REPLACE `+t[0]+` SET `+t[1]+` = ? WHERE event_id = ? AND `+t[1]+` = ?`, next, is.ID, from); err != nil {
					return fmt.Errorf("store: move event keys: %w", err)
				}
			}
		}
	}
	return nil
}

// SyncConflict is a value that lost a merge, kept so it can be seen.
type SyncConflict struct {
	ID        string `json:"id"`
	EventID   string `json:"event_id"`
	Title     string `json:"title"`
	Field     string `json:"field"`
	Kept      string `json:"kept"`
	Discarded string `json:"discarded"`
	At        string `json:"at"`
}

// AddConflict records one.
func (s *Store) AddConflict(ctx context.Context, c SyncConflict) error {
	return s.wtx(ctx, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `INSERT INTO sync_conflicts (id, event_id, title, field, kept, discarded, at) VALUES (?,?,?,?,?,?,?)`,
			domain.NewID(), c.EventID, c.Title, c.Field, c.Kept, c.Discarded, domain.FormatTime(time.Now()))
		return err
	})
}

// ListConflicts returns unseen conflicts, newest first.
func (s *Store) ListConflicts(ctx context.Context) ([]SyncConflict, error) {
	return collect(ctx, s.reader, func(c *SyncConflict) []any {
		return []any{&c.ID, &c.EventID, &c.Title, &c.Field, &c.Kept, &c.Discarded, &c.At}
	}, `SELECT id, event_id, title, field, kept, discarded, at FROM sync_conflicts WHERE seen = 0 ORDER BY at DESC`)
}

// DismissConflict marks one seen.
func (s *Store) DismissConflict(ctx context.Context, id string) error {
	return s.wtx(ctx, func(tx *sql.Tx) error {
		return affected(tx.ExecContext(ctx, `UPDATE sync_conflicts SET seen = 1 WHERE id = ?`, id))
	})
}

// LastCategoryFor returns the category an object's time was last filed under.
func (s *Store) LastCategoryFor(ctx context.Context, objectID string) (*string, error) {
	var id *string
	err := s.reader.QueryRowContext(ctx, `SELECT category_id FROM time_spans WHERE object_id = ? AND category_id IS NOT NULL ORDER BY started_at DESC LIMIT 1`, objectID).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	return id, err
}
