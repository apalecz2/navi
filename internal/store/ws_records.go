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

// --- tasks ---

// Task is work to be done once. A repeating one makes its successor when it is
// finished. Title, parent and place are its object's.
type Task struct {
	ID              string  `json:"id"`
	ParentID        *string `json:"parent_id"`
	Title           string  `json:"title"`
	Status          string  `json:"status"`
	Priority        int     `json:"priority"`
	EstimateMinutes *int    `json:"estimate_minutes"`
	DueOn           *string `json:"due_on"`
	DueTime         *string `json:"due_time"`
	FocusOn         *string `json:"focus_on"`
	Notes           string  `json:"notes"`
	CompletedAt     *string `json:"completed_at"`
	CreatedAt       string  `json:"created_at"`
	UpdatedAt       string  `json:"updated_at"`

	Repeat    string   `json:"repeat"`     // a repeat rule, or empty
	SeriesID  *string  `json:"series_id"`  // shared by every task of one repeat
	AppearsOn *string  `json:"appears_on"` // local date before which it is not shown
	Reminders []string `json:"reminders"`
}

// Hidden reports whether this is a repeat whose turn has not come yet.
func (t Task) Hidden(today string) bool {
	return t.Open() && t.AppearsOn != nil && *t.AppearsOn > today
}

// Open reports whether the task still needs doing.
func (t Task) Open() bool { return t.Status != "done" && t.Status != "dropped" }

const taskSelect = `SELECT t.id, o.parent_id, o.title, t.status, t.priority, t.estimate_minutes, t.due_on, t.due_time,
  t.focus_on, t.notes, t.completed_at, o.created_at, o.updated_at, t.repeat, t.series_id, t.appears_on, t.reminders FROM tasks t JOIN objects o ON o.id = t.id `

func taskDest(t *Task) []any {
	return []any{&t.ID, &t.ParentID, &t.Title, &t.Status, &t.Priority, &t.EstimateMinutes, &t.DueOn, &t.DueTime,
		&t.FocusOn, &t.Notes, &t.CompletedAt, &t.CreatedAt, &t.UpdatedAt,
		&t.Repeat, &t.SeriesID, &t.AppearsOn, (*jsonStrings)(&t.Reminders)}
}

// ListTasks returns every live task.
func (s *Store) ListTasks(ctx context.Context) ([]Task, error) {
	return collect(ctx, s.reader, taskDest, taskSelect+`WHERE o.archived_at IS NULL ORDER BY t.priority DESC, ifnull(t.due_on, '9999'), o.created_at, o.id`)
}

// GetTask returns one task.
func (s *Store) GetTask(ctx context.Context, id string) (Task, error) {
	return one(ctx, s.reader, taskDest, taskSelect+`WHERE t.id = ?`, id)
}

// CreateTask writes a task and its object.
func (s *Store) CreateTask(ctx context.Context, n NewObject, f Fields) (Task, error) {
	n.Type = "task"
	var id string
	err := s.wtx(ctx, func(tx *sql.Tx) error {
		if n.ParentID == nil && n.X == nil {
			var err error
			if n.ParentID, err = inboxTx(ctx, tx); err != nil {
				return err
			}
		}
		o, err := insertObjectTx(ctx, tx, n)
		if err != nil {
			return err
		}
		id = o.ID
		if _, err := tx.ExecContext(ctx, `INSERT INTO tasks (id) VALUES (?)`, id); err != nil {
			return fmt.Errorf("store: create task: %w", err)
		}
		return patchTx(ctx, tx, "task", id, "planned", f)
	})
	if err != nil {
		return Task{}, err
	}
	return s.GetTask(ctx, id)
}

// Follow is what else changes when a repeating task is closed or reopened.
type Follow struct {
	Next   Fields // the next task's own fields; nil makes none
	Reopen bool   // the task is open again, so the one made after it goes
}

// PatchTask changes a task's own fields. completed_at follows status.
func (s *Store) PatchTask(ctx context.Context, id string, f Fields, and Follow) (Task, error) {
	if st, ok := f["status"].(string); ok {
		f["completed_at"] = nil
		if st == "done" {
			cur, err := s.GetTask(ctx, id)
			if err != nil {
				return Task{}, err
			}
			if f["completed_at"] = domain.FormatTime(time.Now()); cur.CompletedAt != nil {
				f["completed_at"] = *cur.CompletedAt
			}
		}
	}
	err := s.wtx(ctx, func(tx *sql.Tx) error {
		if err := patchTx(ctx, tx, "task", id, "", f); err != nil {
			return err
		}
		return followTx(ctx, tx, id, and)
	})
	if err != nil {
		return Task{}, err
	}
	return s.GetTask(ctx, id)
}

func followTx(ctx context.Context, tx dbtx, id string, and Follow) error {
	if and.Next == nil && !and.Reopen {
		return nil
	}
	t, err := one(ctx, tx, taskDest, taskSelect+`WHERE t.id = ?`, id)
	if err != nil || t.SeriesID == nil {
		return err
	}
	open, err := collect(ctx, tx, taskDest, taskSelect+`WHERE t.series_id = ? AND t.id <> ? AND t.status NOT IN ('done','dropped') AND o.archived_at IS NULL`, *t.SeriesID, id)
	if err != nil {
		return err
	}
	if and.Reopen {
		for _, x := range open {
			if x.CreatedAt >= t.CreatedAt {
				if err := patchTx(ctx, tx, "object", x.ID, "archived", Fields{"archived_at": domain.FormatTime(time.Now())}); err != nil {
					return err
				}
			}
		}
		return nil
	}
	if len(open) > 0 {
		return nil // its successor is already there
	}
	o, err := one(ctx, tx, objectDest, `SELECT `+objectCols+` FROM objects WHERE id = ?`, id)
	if err != nil {
		return err
	}
	// It takes the finished one's place on the map.
	n, err := insertObjectTx(ctx, tx, NewObject{Type: "task", Title: o.Title, ParentID: o.ParentID, X: &o.X, Y: &o.Y, W: o.W, H: o.H, Color: o.Color, Props: o.Props})
	if err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO tasks (id) VALUES (?)`, n.ID); err != nil {
		return fmt.Errorf("store: repeat task: %w", err)
	}
	and.Next["series_id"] = *t.SeriesID
	return patchTx(ctx, tx, "task", n.ID, "planned", and.Next)
}

// TaskEvents returns the whole history of every task, oldest first, for
// rebuilding what a board looked like on a past day.
func (s *Store) TaskEvents(ctx context.Context) ([]ObjectEvent, error) {
	return collect(ctx, s.reader, eventDest, `SELECT e.seq, e.batch, e.entity, e.object_id, e.kind, e.before, e.after, e.source, e.undone, e.at
FROM object_events e JOIN tasks t ON t.id = e.object_id WHERE e.undone = 0 AND e.entity IN ('object','task') ORDER BY e.seq`)
}

// --- notes ---

// Note is markdown. JournalOn is set on a day's journal page.
type Note struct {
	ID        string  `json:"id"`
	Title     string  `json:"title"`
	Body      string  `json:"body"`
	JournalOn *string `json:"journal_on"`
	UpdatedAt string  `json:"updated_at"`
}

const noteSelect = `SELECT n.id, o.title, n.body, n.journal_on, n.updated_at FROM notes n JOIN objects o ON o.id = n.id `

func noteDest(n *Note) []any { return []any{&n.ID, &n.Title, &n.Body, &n.JournalOn, &n.UpdatedAt} }

// GetNote returns one note.
func (s *Store) GetNote(ctx context.Context, id string) (Note, error) {
	return one(ctx, s.reader, noteDest, noteSelect+`WHERE n.id = ?`, id)
}

// ListNotes returns every live note, without assuming the caller wants bodies
// trimmed: search reads them.
func (s *Store) ListNotes(ctx context.Context) ([]Note, error) {
	return collect(ctx, s.reader, noteDest, noteSelect+`WHERE o.archived_at IS NULL ORDER BY n.updated_at DESC`)
}

// CreateNote writes a note and its object.
func (s *Store) CreateNote(ctx context.Context, n NewObject, body string) (Note, error) {
	n.Type = "note"
	var id string
	err := s.wtx(ctx, func(tx *sql.Tx) error {
		o, err := insertObjectTx(ctx, tx, n)
		if err != nil {
			return err
		}
		id = o.ID
		_, err = tx.ExecContext(ctx, `INSERT INTO notes (id, body, updated_at) VALUES (?,?,?)`, id, body, o.CreatedAt)
		return err
	})
	if err != nil {
		return Note{}, err
	}
	return s.GetNote(ctx, id)
}

// SetNoteBody replaces a note's text.
func (s *Store) SetNoteBody(ctx context.Context, id, body string) (Note, error) {
	err := s.wtx(ctx, func(tx *sql.Tx) error {
		res, err := tx.ExecContext(ctx, `UPDATE notes SET body = ?, updated_at = ? WHERE id = ?`, body, domain.FormatTime(time.Now()), id)
		return affected(res, err)
	})
	if err != nil {
		return Note{}, err
	}
	return s.GetNote(ctx, id)
}

func affected(res sql.Result, err error) error {
	if err != nil {
		return fmt.Errorf("store: %w", err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// Journal returns the page for a local date, creating it when create is set.
// Without create a missing page is ErrNotFound.
func (s *Store) Journal(ctx context.Context, date, title string, create bool) (Note, error) {
	n, err := one(ctx, s.reader, noteDest, noteSelect+`WHERE n.journal_on = ?`, date)
	if !errors.Is(err, ErrNotFound) || !create {
		return n, err
	}
	err = s.wtx(ctx, func(tx *sql.Tx) error {
		var exists int
		if err := tx.QueryRowContext(ctx, `SELECT count(*) FROM notes WHERE journal_on = ?`, date).Scan(&exists); err != nil || exists > 0 {
			return err
		}
		var parent *string
		var id string
		err := tx.QueryRowContext(ctx, `SELECT id FROM objects WHERE type = 'area' AND archived_at IS NULL AND json_extract(props, '$.journal') = 1 LIMIT 1`).Scan(&id)
		if err == nil {
			parent = &id
		} else if !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		o, err := insertObjectTx(ctx, tx, NewObject{Type: "note", ParentID: parent, Title: title})
		if err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, `INSERT INTO notes (id, body, journal_on, updated_at) VALUES (?,'',?,?)`, o.ID, date, o.CreatedAt)
		return err
	})
	if err != nil {
		return Note{}, err
	}
	return one(ctx, s.reader, noteDest, noteSelect+`WHERE n.journal_on = ?`, date)
}

// AppendNote adds a line in one statement, so two surfaces writing at once both
// land.
func (s *Store) AppendNote(ctx context.Context, id, line string) error {
	return s.wtx(ctx, func(tx *sql.Tx) error {
		res, err := tx.ExecContext(ctx, `UPDATE notes SET body = body || CASE WHEN body = '' OR substr(body, -1) = char(10) THEN '' ELSE char(10) END || ?, updated_at = ? WHERE id = ?`,
			line, domain.FormatTime(time.Now()), id)
		return affected(res, err)
	})
}

// --- trackers ---

// Tracker is a number recorded at most once a day: weight, sleep, mood.
type Tracker struct {
	ID        string       `json:"id"`
	Title     string       `json:"title"`
	Unit      string       `json:"unit"`
	Target    *float64     `json:"target"`
	Direction string       `json:"direction"`
	Logs      []TrackerLog `json:"logs,omitempty"`
}

// TrackerLog is one day's value.
type TrackerLog struct {
	TrackerID string  `json:"tracker_id"`
	OnDate    string  `json:"on_date"`
	Value     float64 `json:"value"`
	Note      string  `json:"note"`
}

const trackerSelect = `SELECT t.id, o.title, t.unit, t.target, t.direction FROM trackers t JOIN objects o ON o.id = t.id `

func trackerDest(t *Tracker) []any {
	return []any{&t.ID, &t.Title, &t.Unit, &t.Target, &t.Direction}
}

// ListTrackers returns every live tracker, without logs.
func (s *Store) ListTrackers(ctx context.Context) ([]Tracker, error) {
	return collect(ctx, s.reader, trackerDest, trackerSelect+`WHERE o.archived_at IS NULL ORDER BY o.title`)
}

// CreateTracker writes a tracker and its object.
func (s *Store) CreateTracker(ctx context.Context, n NewObject, t Tracker) (Tracker, error) {
	n.Type = "tracker"
	if t.Direction == "" {
		t.Direction = "up"
	}
	err := s.wtx(ctx, func(tx *sql.Tx) error {
		o, err := insertObjectTx(ctx, tx, n)
		if err != nil {
			return err
		}
		t.ID, t.Title = o.ID, o.Title
		_, err = tx.ExecContext(ctx, `INSERT INTO trackers (id, unit, target, direction) VALUES (?,?,?,?)`, t.ID, t.Unit, t.Target, t.Direction)
		return err
	})
	return t, err
}

// UpdateTracker changes a tracker's settings.
func (s *Store) UpdateTracker(ctx context.Context, t Tracker) error {
	return s.wtx(ctx, func(tx *sql.Tx) error {
		res, err := tx.ExecContext(ctx, `UPDATE trackers SET unit = ?, target = ?, direction = ? WHERE id = ?`, t.Unit, t.Target, t.Direction, t.ID)
		return affected(res, err)
	})
}

// LogTracker records a day's value, replacing an earlier one. A nil value
// clears the day.
func (s *Store) LogTracker(ctx context.Context, id, date string, value *float64, note string) error {
	return s.wtx(ctx, func(tx *sql.Tx) error {
		if value == nil {
			_, err := tx.ExecContext(ctx, `DELETE FROM tracker_logs WHERE tracker_id = ? AND on_date = ?`, id, date)
			return err
		}
		var n int
		if err := tx.QueryRowContext(ctx, `SELECT count(*) FROM trackers WHERE id = ?`, id).Scan(&n); err != nil || n == 0 {
			return errors.Join(err, ErrNotFound)
		}
		_, err := tx.ExecContext(ctx, `INSERT INTO tracker_logs (id, tracker_id, on_date, value, note, created_at) VALUES (?,?,?,?,?,?)
ON CONFLICT (tracker_id, on_date) DO UPDATE SET value = excluded.value, note = excluded.note`,
			domain.NewID(), id, date, *value, note, domain.FormatTime(time.Now()))
		return err
	})
}

// TrackerLogs returns values in a date range, oldest first. An empty id means
// every tracker.
func (s *Store) TrackerLogs(ctx context.Context, id, from, to string) ([]TrackerLog, error) {
	return collect(ctx, s.reader, func(l *TrackerLog) []any { return []any{&l.TrackerID, &l.OnDate, &l.Value, &l.Note} },
		`SELECT tracker_id, on_date, value, note FROM tracker_logs WHERE (?1 = '' OR tracker_id = ?1) AND on_date BETWEEN ?2 AND ?3 ORDER BY on_date`, id, from, to)
}

// --- steps ---

// Step is one line of a routine.
type Step struct {
	ID       string   `json:"id"`
	ItemID   string   `json:"item_id"`
	Position int      `json:"position"`
	Title    string   `json:"title"`
	Kind     string   `json:"kind"`
	Sets     int      `json:"sets"`
	Reps     *int     `json:"reps"`
	WeightKg *float64 `json:"weight_kg"`
	Seconds  *int     `json:"seconds"`
	Note     string   `json:"note"`
}

// StepLog is one performed set, or a tick.
type StepLog struct {
	OccurrenceID string   `json:"occurrence_id"`
	StepID       string   `json:"step_id"`
	SetNo        int      `json:"set_no"`
	Reps         *int     `json:"reps"`
	WeightKg     *float64 `json:"weight_kg"`
	Seconds      *int     `json:"seconds"`
	At           string   `json:"at"`
}

const stepCols = `id, item_id, position, title, kind, sets, reps, weight_kg, seconds, note`

func stepDest(v *Step) []any {
	return []any{&v.ID, &v.ItemID, &v.Position, &v.Title, &v.Kind, &v.Sets, &v.Reps, &v.WeightKg, &v.Seconds, &v.Note}
}

const stepLogCols = `occurrence_id, step_id, set_no, reps, weight_kg, seconds, at`

func stepLogDest(v *StepLog) []any {
	return []any{&v.OccurrenceID, &v.StepID, &v.SetNo, &v.Reps, &v.WeightKg, &v.Seconds, &v.At}
}

// ListSteps returns every live step of every habit, in order.
func (s *Store) ListSteps(ctx context.Context) ([]Step, error) {
	return collect(ctx, s.reader, stepDest, `SELECT `+stepCols+` FROM steps WHERE archived_at IS NULL ORDER BY item_id, position`)
}

// SetSteps replaces a habit's routine. A step sent with its id keeps its
// history; one left out is archived, not deleted, because old sessions name it.
func (s *Store) SetSteps(ctx context.Context, itemID string, steps []Step) error {
	return s.wtx(ctx, func(tx *sql.Tx) error {
		now := domain.FormatTime(time.Now())
		if _, err := tx.ExecContext(ctx, `UPDATE steps SET archived_at = ? WHERE item_id = ? AND archived_at IS NULL`, now, itemID); err != nil {
			return fmt.Errorf("store: set steps: %w", err)
		}
		for i, st := range steps {
			if st.ID == "" {
				st.ID = domain.NewID()
			}
			if _, err := tx.ExecContext(ctx, `INSERT INTO steps (`+stepCols+`) VALUES (?,?,?,?,?,?,?,?,?,?)
ON CONFLICT (id) DO UPDATE SET position = excluded.position, title = excluded.title, kind = excluded.kind, sets = excluded.sets,
  reps = excluded.reps, weight_kg = excluded.weight_kg, seconds = excluded.seconds, note = excluded.note, archived_at = NULL
WHERE item_id = excluded.item_id`,
				st.ID, itemID, i+1, st.Title, st.Kind, st.Sets, st.Reps, st.WeightKg, st.Seconds, st.Note); err != nil {
				return fmt.Errorf("store: set steps: %w", err)
			}
		}
		return nil
	})
}

// LogStep records or clears one set and reports whether every live step of the
// routine is now complete.
func (s *Store) LogStep(ctx context.Context, l StepLog, done bool) (bool, error) {
	all := false
	err := s.wtx(ctx, func(tx *sql.Tx) error {
		if done {
			if _, err := tx.ExecContext(ctx, `INSERT INTO step_logs (`+stepLogCols+`) VALUES (?,?,?,?,?,?,?)
ON CONFLICT (occurrence_id, step_id, set_no) DO UPDATE SET reps = excluded.reps, weight_kg = excluded.weight_kg, seconds = excluded.seconds`,
				l.OccurrenceID, l.StepID, l.SetNo, l.Reps, l.WeightKg, l.Seconds, domain.FormatTime(time.Now())); err != nil {
				return fmt.Errorf("store: log step: %w", err)
			}
		} else if _, err := tx.ExecContext(ctx, `DELETE FROM step_logs WHERE occurrence_id = ? AND step_id = ? AND set_no = ?`, l.OccurrenceID, l.StepID, l.SetNo); err != nil {
			return fmt.Errorf("store: log step: %w", err)
		}
		return tx.QueryRowContext(ctx, `
SELECT NOT EXISTS (
  SELECT 1 FROM steps st WHERE st.item_id = (SELECT item_id FROM occurrences WHERE id = ?1) AND st.archived_at IS NULL
    AND (SELECT count(*) FROM step_logs l WHERE l.occurrence_id = ?1 AND l.step_id = st.id) < st.sets)`, l.OccurrenceID).Scan(&all)
	})
	return all, err
}

// StepLogsFor returns what was logged against a set of occurrences.
func (s *Store) StepLogsFor(ctx context.Context, from, to time.Time) ([]StepLog, error) {
	return collect(ctx, s.reader, stepLogDest, `SELECT l.occurrence_id, l.step_id, l.set_no, l.reps, l.weight_kg, l.seconds, l.at
FROM step_logs l JOIN occurrences o ON o.id = l.occurrence_id WHERE o.starts_at >= ? AND o.starts_at < ? ORDER BY l.step_id, l.set_no`, domain.FormatTime(from), domain.FormatTime(to))
}

// ExerciseSet is a performed set with the day it belongs to.
type ExerciseSet struct {
	StartsAt string   `json:"starts_at"`
	Title    string   `json:"title"`
	SetNo    int      `json:"set_no"`
	Reps     *int     `json:"reps"`
	WeightKg *float64 `json:"weight_kg"`
	Seconds  *int     `json:"seconds"`
}

// ExerciseHistory returns every set of the exercise with this name, across all
// routines. The name is the identity: the same lift in two routines is one line.
func (s *Store) ExerciseHistory(ctx context.Context, title string) ([]ExerciseSet, error) {
	return collect(ctx, s.reader, func(e *ExerciseSet) []any {
		return []any{&e.StartsAt, &e.Title, &e.SetNo, &e.Reps, &e.WeightKg, &e.Seconds}
	}, `SELECT o.starts_at, st.title, l.set_no, l.reps, l.weight_kg, l.seconds FROM step_logs l
JOIN steps st ON st.id = l.step_id JOIN occurrences o ON o.id = l.occurrence_id
WHERE lower(trim(st.title)) = lower(trim(?)) AND st.kind <> 'check' ORDER BY o.starts_at, l.set_no`, title)
}

// --- habit days ---

// HabitDay is one occurrence as the grid and the day page see it: a snooze
// chain is one row, carrying the outcome of its last link.
type HabitDay struct {
	OccurrenceID string `json:"occurrence_id"`
	ItemID       string `json:"item_id"`
	StartsAt     string `json:"starts_at"`
	Status       string `json:"status"`
	Notified     bool   `json:"-"`
}

// HabitDays returns every habit occurrence whose chain began in [from, to).
func (s *Store) HabitDays(ctx context.Context, from, to time.Time) ([]HabitDay, error) {
	return collect(ctx, s.reader, func(h *HabitDay) []any {
		return []any{&h.OccurrenceID, &h.ItemID, &h.StartsAt, &h.Status, &h.Notified}
	}, `
WITH RECURSIVE chain(root, id, root_start) AS (
  SELECT id, id, starts_at FROM occurrences WHERE parent_occurrence_id IS NULL AND starts_at >= ? AND starts_at < ?
  UNION ALL
  SELECT chain.root, o.id, chain.root_start FROM occurrences o JOIN chain ON o.parent_occurrence_id = chain.id)
SELECT o.id, o.item_id, chain.root_start, o.status, o.notified_at IS NOT NULL
FROM chain JOIN occurrences o ON o.id = chain.id JOIN items i ON i.id = o.item_id
WHERE o.status <> 'snoozed' AND i.kind = 'reminder' ORDER BY chain.root_start, o.id`, domain.FormatTime(from), domain.FormatTime(to))
}

// CorrectOccurrence sets a habit occurrence to any outcome, whatever it was
// before, and keeps the old value. It is the one deliberate way around the
// state machine: a forgotten tick must not be a permanent miss.
//
// stamp says whether "now" is when it happened. A day fixed later has no
// completion time, and leaving resolved_at empty is what keeps it out of the
// time-of-day and response-time figures.
func (s *Store) CorrectOccurrence(ctx context.Context, id string, to domain.Status, stamp bool, source domain.ResolutionSource) (domain.Status, error) {
	var from, starts string
	err := s.wtx(ctx, func(tx *sql.Tx) error {
		if err := tx.QueryRowContext(ctx, `SELECT status, starts_at FROM occurrences WHERE id = ?`, id).Scan(&from, &starts); err != nil {
			return notFound("store: correct occurrence", err)
		}
		to := reopened(to, starts)
		if from == string(to) {
			return nil
		}
		var resolvedAt, src any
		if to != domain.StatusPending && to != domain.StatusNotified {
			if src = string(source); stamp {
				resolvedAt = domain.FormatTime(time.Now())
			}
		}
		// Reopening clears reconciled_at so tonight's checklist lists it again.
		if _, err := tx.ExecContext(ctx, `UPDATE occurrences SET status = ?1, resolved_at = ?2, resolution_source = ?3, resolution_note = NULL,
  reconciled_at = CASE WHEN ?1 IN ('pending','notified') THEN NULL ELSE reconciled_at END WHERE id = ?4`, string(to), resolvedAt, src, id); err != nil {
			return fmt.Errorf("store: correct occurrence: %w", err)
		}
		return logCorrection(ctx, tx, id, &from, string(to))
	})
	return domain.Status(from), err
}

// reopened keeps the scheduler from sending a reminder a second time: to it, a
// pending row whose time has passed is one it has yet to send.
func reopened(to domain.Status, starts string) domain.Status {
	if to == domain.StatusPending && starts <= domain.FormatTime(time.Now()) {
		return domain.StatusNotified
	}
	return to
}

func logCorrection(ctx context.Context, tx dbtx, id string, from *string, to string) error {
	_, err := tx.ExecContext(ctx, `INSERT INTO occurrence_corrections (id, occurrence_id, from_status, to_status, source, at) VALUES (?,?,?,?,?,?)`,
		domain.NewID(), id, from, to, Actor(ctx), domain.FormatTime(time.Now()))
	if err != nil {
		return fmt.Errorf("store: correction: %w", err)
	}
	return nil
}

// AddOccurrence creates a day the schedule never produced. resolved_at is
// stamped only when the caller says it just happened.
func (s *Store) AddOccurrence(ctx context.Context, itemID string, at time.Time, status domain.Status, stamp bool) (string, error) {
	id := domain.NewID()
	err := s.wtx(ctx, func(tx *sql.Tx) error { return addOccurrenceTx(ctx, tx, id, itemID, at, status, stamp) })
	return id, err
}

func addOccurrenceTx(ctx context.Context, tx dbtx, id, itemID string, at time.Time, status domain.Status, stamp bool) error {
	now := domain.FormatTime(time.Now())
	status = reopened(status, domain.FormatTime(at))
	var resolvedAt, src any
	if status != domain.StatusPending && status != domain.StatusNotified {
		src = string(domain.ResolvedByWeb)
		if stamp {
			resolvedAt = now
		}
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO occurrences (id, item_id, starts_at, status, is_override, resolved_at, resolution_source, created_at)
VALUES (?,?,?,?,1,?,?,?)`, id, itemID, domain.FormatTime(at), string(status), resolvedAt, src, now); err != nil {
		return fmt.Errorf("store: add occurrence: %w", err)
	}
	return logCorrection(ctx, tx, id, nil, string(status))
}

// ImportDay is one cell of a spreadsheet.
type ImportDay struct {
	At     time.Time
	Status domain.Status
}

// ImportDays backfills a habit's past in one transaction, skipping any day the
// habit already has a row for.
func (s *Store) ImportDays(ctx context.Context, itemID string, days []ImportDay, dayOf func(time.Time) string) (int, error) {
	added := 0
	err := s.wtx(ctx, func(tx *sql.Tx) error {
		have, err := collect(ctx, tx, func(v *string) []any { return []any{v} }, `SELECT starts_at FROM occurrences WHERE item_id = ?`, itemID)
		if err != nil {
			return err
		}
		seen := map[string]bool{}
		for _, h := range have {
			t, err := domain.ParseTime(h)
			if err != nil {
				return err
			}
			seen[dayOf(t)] = true
		}
		for _, d := range days {
			if k := dayOf(d.At); !seen[k] {
				seen[k] = true
				if err := addOccurrenceTx(ctx, tx, domain.NewID(), itemID, d.At, d.Status, false); err != nil {
					return err
				}
				added++
			}
		}
		return nil
	})
	return added, err
}

// MoveOccurrence re-dates a pending occurrence, for a flexible habit done on a
// different day than the one it was drawn for. The time it was drawn for stays
// on the row, or the materializer would find that slot empty and fill it again.
func (s *Store) MoveOccurrence(ctx context.Context, id string, at time.Time) error {
	return s.wtx(ctx, func(tx *sql.Tx) error {
		res, err := tx.ExecContext(ctx, `UPDATE occurrences SET original_starts_at = COALESCE(original_starts_at, starts_at), starts_at = ?, is_override = 1 WHERE id = ? AND status = 'pending'`, domain.FormatTime(at), id)
		return affected(res, err)
	})
}

// OpenOccurrence is an unresolved habit occurrence with what the coach needs to
// decide about it.
type OpenOccurrence struct {
	ID         string
	ItemID     string
	Title      string
	StartsAt   time.Time
	NotifiedAt *time.Time
	Status     string
	Policy     string
	Attrs      json.RawMessage
}

// OpenOccurrences returns unresolved habit occurrences starting in [from, to).
func (s *Store) OpenOccurrences(ctx context.Context, from, to time.Time) ([]OpenOccurrence, error) {
	rows, err := s.reader.QueryContext(ctx, `SELECT o.id, o.item_id, i.title, o.starts_at, o.notified_at, o.status, i.notify_policy, i.attrs
FROM occurrences o JOIN items i ON i.id = o.item_id
WHERE o.status IN ('pending','notified') AND i.kind = 'reminder' AND i.archived_at IS NULL AND i.active = 1
  AND o.starts_at >= ? AND o.starts_at < ? ORDER BY o.starts_at, o.id`, domain.FormatTime(from), domain.FormatTime(to))
	if err != nil {
		return nil, fmt.Errorf("store: open occurrences: %w", err)
	}
	defer rows.Close()
	var out []OpenOccurrence
	for rows.Next() {
		var o OpenOccurrence
		var starts string
		var notified *string
		if err := rows.Scan(&o.ID, &o.ItemID, &o.Title, &starts, &notified, &o.Status, &o.Policy, (*rawText)(&o.Attrs)); err != nil {
			return nil, fmt.Errorf("store: open occurrences: %w", err)
		}
		if o.StartsAt, err = domain.ParseTime(starts); err != nil {
			return nil, err
		}
		if o.NotifiedAt, err = parseTimePtr(notified); err != nil {
			return nil, err
		}
		out = append(out, o)
	}
	return out, rows.Err()
}
