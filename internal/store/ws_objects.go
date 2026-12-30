package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"reflect"
	"slices"
	"strings"
	"time"

	"github.com/aidenpaleczny/navi/internal/domain"
)

// The workspace files (ws_*.go) are written against database/sql rather than
// sqlc: most of their statements are assembled from the set of fields a caller
// changed, which is the one shape generated queries cannot express.

// Object is one thing on the map. Habits, goals, tasks, notes and trackers keep
// their own data in a table that shares this id.
type Object struct {
	ID         string          `json:"id"`
	Type       string          `json:"type"`
	ParentID   *string         `json:"parent_id"`
	TargetID   *string         `json:"target_id,omitempty"`
	Title      string          `json:"title"`
	X          float64         `json:"x"`
	Y          float64         `json:"y"`
	W          float64         `json:"w"`
	H          float64         `json:"h"`
	Z          int             `json:"z"`
	Color      *string         `json:"color"`
	Props      json.RawMessage `json:"props"`
	CreatedAt  string          `json:"created_at"`
	UpdatedAt  string          `json:"updated_at"`
	ArchivedAt *string         `json:"archived_at,omitempty"`
}

// Fields is a partial update: column name to new value, nil meaning NULL.
type Fields map[string]any

// ObjectEvent is one row of the history.
type ObjectEvent struct {
	Seq      int64           `json:"seq"`
	Batch    string          `json:"batch"`
	Entity   string          `json:"entity"`
	ObjectID string          `json:"object_id"`
	Kind     string          `json:"kind"`
	Before   json.RawMessage `json:"before"`
	After    json.RawMessage `json:"after"`
	Source   string          `json:"source"`
	Undone   bool            `json:"undone"`
	At       string          `json:"at"`
}

type ctxKey int

const (
	ctxSource ctxKey = iota
	ctxBatch
	ctxQuiet // set around bookkeeping writes no page shows
)

// WithActor labels every history row written under ctx with who did it, and
// groups them into one undoable batch.
func WithActor(ctx context.Context, source string) context.Context {
	ctx = context.WithValue(ctx, ctxSource, source)
	return context.WithValue(ctx, ctxBatch, domain.NewID())
}

// Actor returns the label WithActor set, or "web".
func Actor(ctx context.Context) string {
	if v, ok := ctx.Value(ctxSource).(string); ok {
		return v
	}
	return "web"
}

func batchOf(ctx context.Context) string {
	if v, ok := ctx.Value(ctxBatch).(string); ok {
		return v
	}
	return domain.NewID()
}

type dbtx interface {
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
}

// collect runs a query and scans every row through dest, which returns the
// destinations for a fresh T.
func collect[T any](ctx context.Context, q dbtx, dest func(*T) []any, query string, args ...any) ([]T, error) {
	rows, err := q.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("store: %w", err)
	}
	defer rows.Close()
	out := []T{}
	for rows.Next() {
		var v T
		if err := rows.Scan(dest(&v)...); err != nil {
			return nil, fmt.Errorf("store: scan: %w", err)
		}
		out = append(out, v)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("store: %w", err)
	}
	return out, nil
}

func one[T any](ctx context.Context, q dbtx, dest func(*T) []any, query string, args ...any) (T, error) {
	var v T
	if err := q.QueryRowContext(ctx, query, args...).Scan(dest(&v)...); err != nil {
		return v, notFound("store", err)
	}
	return v, nil
}

// wtx runs fn in one write transaction without the sqlc handle.
func (s *Store) wtx(ctx context.Context, fn func(*sql.Tx) error) error {
	tx, err := s.writer.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("store: begin transaction: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	if err := fn(tx); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("store: commit transaction: %w", err)
	}
	s.rev.Add(1)
	return nil
}

// Rev counts committed writes in this process. A page holding an older number
// knows something changed; it says nothing about what.
func (s *Store) Rev() int64 { return s.rev.Load() }

const objectCols = `id, type, parent_id, target_id, title, x, y, w, h, z, color, props, created_at, updated_at, archived_at`

func objectDest(o *Object) []any {
	return []any{&o.ID, &o.Type, &o.ParentID, &o.TargetID, &o.Title, &o.X, &o.Y, &o.W, &o.H, &o.Z,
		&o.Color, (*rawText)(&o.Props), &o.CreatedAt, &o.UpdatedAt, &o.ArchivedAt}
}

// rawText scans a TEXT column into a json.RawMessage. database/sql will not do
// it alone: a driver string does not convert to a named byte slice type.
type rawText json.RawMessage

func (r *rawText) Scan(v any) error {
	switch t := v.(type) {
	case string:
		*r = rawText(t)
	case []byte:
		*r = rawText(slices.Clone(t))
	case nil:
		*r = nil
	default:
		return fmt.Errorf("store: cannot scan %T as json", v)
	}
	return nil
}

// ListObjects returns every live object. One person's map is a few thousand
// rows at most, so the client holds the whole tree and nothing pages.
func (s *Store) ListObjects(ctx context.Context) ([]Object, error) {
	return collect(ctx, s.reader, objectDest, `SELECT `+objectCols+` FROM objects WHERE archived_at IS NULL ORDER BY z, created_at, id`)
}

// GetObject returns one object, archived or not.
func (s *Store) GetObject(ctx context.Context, id string) (Object, error) {
	return one(ctx, s.reader, objectDest, `SELECT `+objectCols+` FROM objects WHERE id = ?`, id)
}

// Descendants returns id and the ids of everything inside it, live or not.
func (s *Store) Descendants(ctx context.Context, id string) ([]string, error) {
	return descendants(ctx, s.reader, id, true)
}

func descendants(ctx context.Context, q dbtx, id string, archivedToo bool) ([]string, error) {
	live := ` WHERE o.archived_at IS NULL`
	if archivedToo {
		live = ``
	}
	return collect(ctx, q, func(s *string) []any { return []any{s} }, `
WITH RECURSIVE sub(id) AS (
  SELECT ?
  UNION
  SELECT o.id FROM objects o JOIN sub ON o.parent_id = sub.id`+live+`)
SELECT id FROM sub`, id)
}

// NewObject is what a caller supplies. With Place unset the object goes to the
// first free spot in its parent.
type NewObject struct {
	ID       string // normally empty; set when a backing row chose the id
	Type     string
	ParentID *string
	TargetID *string
	Title    string
	X, Y     *float64
	W, H     float64
	Color    *string
	Props    json.RawMessage
}

func insertObjectTx(ctx context.Context, tx dbtx, n NewObject) (Object, error) {
	if n.ID == "" {
		n.ID = domain.NewID()
	}
	if len(n.Props) == 0 {
		n.Props = json.RawMessage(`{}`)
	}
	if n.ParentID != nil {
		p, err := one(ctx, tx, objectDest, `SELECT `+objectCols+` FROM objects WHERE id = ?`, *n.ParentID)
		if err != nil || p.ArchivedAt != nil {
			return Object{}, domain.Invalid("parent_exists", "parent_id", "parent %q does not exist", *n.ParentID)
		}
	}
	if n.X == nil || n.Y == nil {
		x, y, err := freeSpot(ctx, tx, n.ParentID)
		if err != nil {
			return Object{}, err
		}
		n.X, n.Y = &x, &y
	}
	now := domain.FormatTime(time.Now())
	if _, err := tx.ExecContext(ctx, `
INSERT INTO objects (id, type, parent_id, target_id, title, x, y, w, h, color, props, created_at, updated_at)
VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?)`,
		n.ID, n.Type, n.ParentID, n.TargetID, n.Title, *n.X, *n.Y, n.W, n.H, n.Color, string(n.Props), now, now); err != nil {
		return Object{}, fmt.Errorf("store: create object: %w", err)
	}
	o, err := one(ctx, tx, objectDest, `SELECT `+objectCols+` FROM objects WHERE id = ?`, n.ID)
	if err != nil {
		return o, err
	}
	// Creation is undone by archiving, which is why its "before" is an archive
	// time rather than the absence of a row.
	return o, logEvent(ctx, tx, "object", o.ID, "created",
		Fields{"archived_at": now}, Fields{"archived_at": nil, "type": o.Type, "title": o.Title, "parent_id": o.ParentID})
}

// freeSpot scans a grid for the first cell no sibling covers.
func freeSpot(ctx context.Context, tx dbtx, parent *string) (float64, float64, error) {
	type box struct{ x, y, w, h float64 }
	taken, err := collect(ctx, tx, func(b *box) []any { return []any{&b.x, &b.y, &b.w, &b.h} },
		`SELECT x, y, w, h FROM objects WHERE parent_id IS ? AND archived_at IS NULL`, parent)
	if err != nil {
		return 0, 0, err
	}
	const cw, ch = 300.0, 150.0
	for row := 0; row < 500; row++ {
		for col := 0; col < 4; col++ {
			x, y := float64(col)*cw, float64(row)*ch
			free := true
			for _, b := range taken {
				w, h := max(b.w, 260), max(b.h, 110)
				if x < b.x+w && b.x < x+260 && y < b.y+h && b.y < y+110 {
					free = false
					break
				}
			}
			if free {
				return x, y, nil
			}
		}
	}
	return 0, 0, nil
}

func logEvent(ctx context.Context, tx dbtx, entity, id, kind string, before, after Fields) error {
	b, err := json.Marshal(before)
	if err != nil {
		return fmt.Errorf("store: history: %w", err)
	}
	a, err := json.Marshal(after)
	if err != nil {
		return fmt.Errorf("store: history: %w", err)
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO object_events (batch, entity, object_id, kind, before, after, source, at)
VALUES (?,?,?,?,?,?,?,?)`, batchOf(ctx), entity, id, kind, string(b), string(a), Actor(ctx), domain.FormatTime(time.Now())); err != nil {
		return fmt.Errorf("store: history: %w", err)
	}
	return nil
}

// CreateObject creates an object that has no backing row: a container, a label,
// a shape, a view or a shortcut.
func (s *Store) CreateObject(ctx context.Context, n NewObject) (Object, error) {
	var o Object
	err := s.wtx(ctx, func(tx *sql.Tx) (err error) {
		o, err = insertObjectTx(ctx, tx, n)
		return err
	})
	return o, err
}

var entityCols = map[string]map[string]bool{
	"object": set("parent_id", "target_id", "title", "x", "y", "w", "h", "z", "color", "props", "archived_at"),
	"task":   set("status", "priority", "estimate_minutes", "due_on", "due_time", "focus_on", "notes", "completed_at", "repeat", "series_id", "appears_on", "reminders"),
}

var entityTable = map[string]string{"object": "objects", "task": "tasks"}

func set(names ...string) map[string]bool {
	m := make(map[string]bool, len(names))
	for _, n := range names {
		m[n] = true
	}
	return m
}

// PatchObject applies fields to an object and, for title and archiving, to the
// row behind it.
func (s *Store) PatchObject(ctx context.Context, id string, f Fields) (Object, error) {
	return s.PatchObjects(ctx, map[string]Fields{id: f}, id)
}

// PatchObjects applies several patches as one undoable step and returns the
// object named by ret.
func (s *Store) PatchObjects(ctx context.Context, patches map[string]Fields, ret string) (Object, error) {
	var o Object
	err := s.wtx(ctx, func(tx *sql.Tx) error {
		for _, id := range slices.Sorted(maps.Keys(patches)) {
			if err := patchTx(ctx, tx, "object", id, "", patches[id]); err != nil {
				return err
			}
		}
		var err error
		o, err = one(ctx, tx, objectDest, `SELECT `+objectCols+` FROM objects WHERE id = ?`, ret)
		return err
	})
	return o, err
}

// patchTx writes the fields that actually differ and records exactly those. An
// empty kind is worked out from what changed.
func patchTx(ctx context.Context, tx dbtx, entity, id, kind string, f Fields) error {
	cols := slices.Sorted(maps.Keys(f))
	if len(cols) == 0 {
		return nil
	}
	for _, c := range cols {
		if !entityCols[entity][c] {
			return domain.Invalid("unknown_field", c, "%q is not a field that can be changed", c)
		}
		if raw, ok := f[c].(json.RawMessage); ok {
			f[c] = string(raw)
		}
	}
	current := make([]any, len(cols))
	dest := make([]any, len(cols))
	for i := range current {
		dest[i] = &current[i]
	}
	table := entityTable[entity]
	if err := tx.QueryRowContext(ctx, `SELECT `+strings.Join(cols, ", ")+` FROM `+table+` WHERE id = ?`, id).Scan(dest...); err != nil {
		return notFound("store: "+entity+" "+id, err)
	}

	before, after := Fields{}, Fields{}
	var sets []string
	var args []any
	for i, c := range cols {
		if sameValue(current[i], f[c]) {
			continue
		}
		before[c], after[c] = plain(current[i]), plain(f[c])
		sets, args = append(sets, c+" = ?"), append(args, f[c])
	}
	if len(sets) == 0 {
		return nil
	}
	if p, ok := after["parent_id"].(string); ok && entity == "object" {
		if err := checkParent(ctx, tx, id, p); err != nil {
			return err
		}
	}

	now := domain.FormatTime(time.Now())
	if entity == "object" {
		sets, args = append(sets, "updated_at = ?"), append(args, now)
	}
	if _, err := tx.ExecContext(ctx, `UPDATE `+table+` SET `+strings.Join(sets, ", ")+` WHERE id = ?`, append(args, id)...); err != nil {
		return fmt.Errorf("store: update %s: %w", entity, err)
	}
	if entity == "object" {
		if err := syncBackingTx(ctx, tx, id, after, now); err != nil {
			return err
		}
	}
	if kind == "" {
		kind = eventKind(entity, after)
	}
	return logEvent(ctx, tx, entity, id, kind, before, after)
}

func checkParent(ctx context.Context, tx dbtx, id, parent string) error {
	inside, err := descendants(ctx, tx, id, true)
	if err != nil {
		return err
	}
	if slices.Contains(inside, parent) {
		return domain.Invalid("parent_cycle", "parent_id", "an object cannot be moved inside itself")
	}
	p, err := one(ctx, tx, objectDest, `SELECT `+objectCols+` FROM objects WHERE id = ?`, parent)
	if err != nil || p.ArchivedAt != nil {
		return domain.Invalid("parent_exists", "parent_id", "parent %q does not exist", parent)
	}
	return nil
}

// syncBackingTx carries a title or an archive to the table that owns them, so
// there is no path that renames one copy and not the other.
func syncBackingTx(ctx context.Context, tx dbtx, id string, after Fields, now string) error {
	var stmts []string
	var args [][]any
	add := func(q string, a ...any) { stmts, args = append(stmts, q), append(args, a) }
	if t, ok := after["title"]; ok {
		add(`UPDATE items SET title = ?, updated_at = ? WHERE id = ?`, t, now, id)
		add(`UPDATE goals SET title = ?, updated_at = ? WHERE id = ? OR (series_id = ? AND status = 'active')`, t, now, id, id)
		add(`UPDATE goal_series SET title = ? WHERE id = ?`, t, id)
	}
	if a, ok := after["archived_at"]; ok {
		status, from := "abandoned", "active"
		if a == nil {
			status, from = from, status
		}
		add(`UPDATE items SET archived_at = ?, updated_at = ? WHERE id = ?`, a, now, id)
		add(`UPDATE goals SET status = ?, updated_at = ? WHERE status = ? AND (id = ? OR (series_id = ? AND period_end >= date('now', '-1 day')))`, status, now, from, id, id)
		add(`UPDATE goal_series SET active = ? WHERE id = ?`, a == nil, id)
	}
	for i, q := range stmts {
		if _, err := tx.ExecContext(ctx, q, args[i]...); err != nil {
			return fmt.Errorf("store: sync backing row: %w", err)
		}
	}
	return nil
}

func eventKind(entity string, after Fields) string {
	if a, ok := after["archived_at"]; ok {
		if a == nil {
			return "restored"
		}
		return "archived"
	}
	if entity == "task" {
		if s, ok := after["status"].(string); ok {
			return "status:" + s
		}
		return "updated"
	}
	if _, ok := after["title"]; ok {
		return "renamed"
	}
	if _, ok := after["parent_id"]; ok {
		return "nested"
	}
	for _, c := range []string{"x", "y", "w", "h", "z"} {
		if _, ok := after[c]; ok {
			return "moved"
		}
	}
	return "updated"
}

// plain normalises a driver or Go value to what JSON would carry.
func plain(v any) any {
	switch t := v.(type) {
	case []byte:
		return string(t)
	case *string:
		if t == nil {
			return nil
		}
		return *t
	case *int:
		if t == nil {
			return nil
		}
		return float64(*t)
	case int:
		return float64(t)
	case int64:
		return float64(t)
	}
	return v
}

func sameValue(a, b any) bool { return reflect.DeepEqual(plain(a), plain(b)) }

// ArchiveObject archives an object and everything inside it as one step, and
// returns every id that went.
func (s *Store) ArchiveObject(ctx context.Context, id string) ([]string, error) {
	var ids []string
	err := s.wtx(ctx, func(tx *sql.Tx) error {
		if _, err := one(ctx, tx, objectDest, `SELECT `+objectCols+` FROM objects WHERE id = ?`, id); err != nil {
			return err
		}
		var err error
		if ids, err = descendants(ctx, tx, id, false); err != nil {
			return err
		}
		now := domain.FormatTime(time.Now())
		for _, d := range ids {
			if err := patchTx(ctx, tx, "object", d, "archived", Fields{"archived_at": now}); err != nil {
				return err
			}
		}
		return nil
	})
	return ids, err
}

// syncItemObjectTx keeps the map in step with an item written by a path that
// starts at the item: the chat agent, or a seed.
func syncItemObjectTx(ctx context.Context, tx dbtx, id, title string, archivedAt *string) error {
	var kind string
	if err := tx.QueryRowContext(ctx, `SELECT kind FROM items WHERE id = ?`, id).Scan(&kind); err != nil {
		return notFound("store: sync object", err)
	}
	if kind != string(domain.KindReminder) {
		return nil
	}
	o, err := one(ctx, tx, objectDest, `SELECT `+objectCols+` FROM objects WHERE id = ?`, id)
	if errors.Is(err, ErrNotFound) {
		n := NewObject{ID: id, Type: "habit", Title: title}
		if p, ok := ctx.Value(ctxPlace).(NewObject); ok {
			n.ParentID, n.X, n.Y, n.W, n.H, n.Color, n.Props = p.ParentID, p.X, p.Y, p.W, p.H, p.Color, p.Props
		} else if n.ParentID, err = inboxTx(ctx, tx); err != nil {
			return err
		}
		_, err = insertObjectTx(ctx, tx, n)
		return err
	}
	if err != nil {
		return err
	}
	f := Fields{"title": title}
	if (archivedAt == nil) != (o.ArchivedAt == nil) {
		f["archived_at"] = archivedAt
	}
	return patchTx(ctx, tx, "object", id, "", f)
}

const ctxPlace ctxKey = 100

// WithPlacement says where the object for the next created row should go.
func WithPlacement(ctx context.Context, n NewObject) context.Context {
	return context.WithValue(ctx, ctxPlace, n)
}

// inboxTx finds the Inbox area, where things that arrive without a place go.
func inboxTx(ctx context.Context, tx dbtx) (*string, error) {
	var id string
	err := tx.QueryRowContext(ctx, `SELECT id FROM objects WHERE type = 'area' AND archived_at IS NULL AND json_extract(props, '$.inbox') = 1 LIMIT 1`).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("store: inbox: %w", err)
	}
	return &id, nil
}

// Inbox returns the Inbox area's id, or nil when the map has none.
func (s *Store) Inbox(ctx context.Context) (*string, error) { return inboxTx(ctx, s.reader) }

// --- links ---

// Link is a directed, typed connection between any two things.
type Link struct {
	ID        string `json:"id"`
	FromID    string `json:"from_id"`
	ToID      string `json:"to_id"`
	Relation  string `json:"relation"`
	CreatedAt string `json:"created_at"`
}

func linkDest(l *Link) []any {
	return []any{&l.ID, &l.FromID, &l.ToID, &l.Relation, &l.CreatedAt}
}

const linkCols = `id, from_id, to_id, relation, created_at`

// ListLinks returns every link.
func (s *Store) ListLinks(ctx context.Context) ([]Link, error) {
	return collect(ctx, s.reader, linkDest, `SELECT `+linkCols+` FROM links ORDER BY created_at, id`)
}

// CreateLink connects two things. Linking the same pair again returns the
// existing link.
func (s *Store) CreateLink(ctx context.Context, from, to, relation string) (Link, error) {
	if from == to {
		return Link{}, domain.Invalid("link_self", "to_id", "an object cannot be linked to itself")
	}
	if relation == "" {
		relation = "relates_to"
	}
	if !slices.Contains([]string{"relates_to", "supports", "blocks"}, relation) {
		return Link{}, domain.Invalid("link_relation", "relation", "relation %q is not one of relates_to, supports, blocks", relation)
	}
	var l Link
	err := s.wtx(ctx, func(tx *sql.Tx) error {
		for _, id := range []string{from, to} {
			var n int
			if err := tx.QueryRowContext(ctx, `SELECT (SELECT count(*) FROM objects WHERE id = ?1) + (SELECT count(*) FROM events WHERE id = ?1)`, id).Scan(&n); err != nil {
				return fmt.Errorf("store: link: %w", err)
			}
			if n == 0 {
				return domain.Invalid("link_exists", "to_id", "%q does not exist", id)
			}
		}
		l = Link{ID: domain.NewID(), FromID: from, ToID: to, Relation: relation, CreatedAt: domain.FormatTime(time.Now())}
		res, err := tx.ExecContext(ctx, `INSERT OR IGNORE INTO links (`+linkCols+`) VALUES (?,?,?,?,?)`, l.ID, l.FromID, l.ToID, l.Relation, l.CreatedAt)
		if err != nil {
			return fmt.Errorf("store: link: %w", err)
		}
		if n, _ := res.RowsAffected(); n == 0 {
			l, err = one(ctx, tx, linkDest, `SELECT `+linkCols+` FROM links WHERE from_id = ? AND to_id = ? AND relation = ?`, from, to, relation)
			return err
		}
		return logEvent(ctx, tx, "link", l.ID, "linked", nil, Fields{"id": l.ID, "from_id": from, "to_id": to, "relation": relation, "created_at": l.CreatedAt})
	})
	return l, err
}

// DeleteLink removes a link.
func (s *Store) DeleteLink(ctx context.Context, id string) error {
	return s.wtx(ctx, func(tx *sql.Tx) error {
		l, err := one(ctx, tx, linkDest, `SELECT `+linkCols+` FROM links WHERE id = ?`, id)
		if err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM links WHERE id = ?`, id); err != nil {
			return fmt.Errorf("store: unlink: %w", err)
		}
		return logEvent(ctx, tx, "link", id, "unlinked", Fields{"id": l.ID, "from_id": l.FromID, "to_id": l.ToID, "relation": l.Relation, "created_at": l.CreatedAt}, nil)
	})
}

// --- history and undo ---

const eventCols = `seq, batch, entity, object_id, kind, before, after, source, undone, at`

func eventDest(e *ObjectEvent) []any {
	return []any{&e.Seq, &e.Batch, &e.Entity, &e.ObjectID, &e.Kind, (*rawText)(&e.Before), (*rawText)(&e.After), &e.Source, &e.Undone, &e.At}
}

// History returns an object's most recent events, newest first.
func (s *Store) History(ctx context.Context, id string, limit int) ([]ObjectEvent, error) {
	return collect(ctx, s.reader, eventDest, `SELECT `+eventCols+` FROM object_events WHERE object_id = ? AND undone = 0 ORDER BY seq DESC LIMIT ?`, id, limit)
}

// ErrNothingToUndo is returned when the history has nothing left in the asked
// direction.
var ErrNothingToUndo = errors.New("store: nothing to undo")

// Undo reverses the newest batch still in effect; Redo reapplies the oldest
// batch undone since the last new change. Both return the ids they touched, so
// the caller can re-plan any habit among them.
func (s *Store) Undo(ctx context.Context) ([]string, error) { return s.replay(ctx, true, "") }

// UndoBatch reverses one named batch, wherever it is in the history.
func (s *Store) UndoBatch(ctx context.Context, batch string) ([]string, error) {
	return s.replay(ctx, true, batch)
}

// Redo is Undo's other direction.
func (s *Store) Redo(ctx context.Context) ([]string, error) { return s.replay(ctx, false, "") }

func (s *Store) replay(ctx context.Context, undo bool, batch string) ([]string, error) {
	var ids []string
	err := s.wtx(ctx, func(tx *sql.Tx) error {
		if batch == "" {
			q := `SELECT batch FROM object_events WHERE undone = 0 ORDER BY seq DESC LIMIT 1`
			if !undo {
				// Only what was undone after the last live change: editing
				// something new closes the redo branch, as everywhere else.
				q = `SELECT batch FROM object_events WHERE undone = 1
				     AND seq > (SELECT ifnull(max(seq), 0) FROM object_events WHERE undone = 0) ORDER BY seq LIMIT 1`
			}
			if err := tx.QueryRowContext(ctx, q).Scan(&batch); err != nil {
				if errors.Is(err, sql.ErrNoRows) {
					return ErrNothingToUndo
				}
				return fmt.Errorf("store: undo: %w", err)
			}
		}
		order, was := "DESC", 0
		if !undo {
			order, was = "ASC", 1
		}
		events, err := collect(ctx, tx, eventDest, `SELECT `+eventCols+` FROM object_events WHERE batch = ? AND undone = ? ORDER BY seq `+order, batch, was)
		if err != nil {
			return err
		}
		if len(events) == 0 {
			return ErrNothingToUndo
		}
		for _, e := range events {
			state := e.Before
			if !undo {
				state = e.After
			}
			if err := applyState(ctx, tx, e, state); err != nil {
				return err
			}
			ids = append(ids, e.ObjectID)
		}
		if _, err := tx.ExecContext(ctx, `UPDATE object_events SET undone = ? WHERE batch = ?`, undo, batch); err != nil {
			return fmt.Errorf("store: undo: %w", err)
		}
		return nil
	})
	return ids, err
}

func applyState(ctx context.Context, tx dbtx, e ObjectEvent, state json.RawMessage) error {
	f := Fields{}
	if err := json.Unmarshal(state, &f); err != nil {
		return fmt.Errorf("store: undo: %w", err)
	}
	if e.Entity == "link" {
		if len(f) == 0 {
			_, err := tx.ExecContext(ctx, `DELETE FROM links WHERE id = ?`, e.ObjectID)
			return err
		}
		_, err := tx.ExecContext(ctx, `INSERT OR IGNORE INTO links (`+linkCols+`) VALUES (?,?,?,?,?)`, f["id"], f["from_id"], f["to_id"], f["relation"], f["created_at"])
		return err
	}
	if e.Kind == "created" {
		// type, title and parent travel in the event for readers of history;
		// only the archive flag is state to restore.
		f = Fields{"archived_at": f["archived_at"]}
	}
	var sets []string
	var args []any
	for _, c := range slices.Sorted(maps.Keys(f)) {
		if !entityCols[e.Entity][c] {
			continue
		}
		sets, args = append(sets, c+" = ?"), append(args, f[c])
	}
	if len(sets) == 0 {
		return nil
	}
	if _, err := tx.ExecContext(ctx, `UPDATE `+entityTable[e.Entity]+` SET `+strings.Join(sets, ", ")+` WHERE id = ?`, append(args, e.ObjectID)...); err != nil {
		return fmt.Errorf("store: undo: %w", err)
	}
	if e.Entity == "object" {
		return syncBackingTx(ctx, tx, e.ObjectID, f, domain.FormatTime(time.Now()))
	}
	return nil
}
