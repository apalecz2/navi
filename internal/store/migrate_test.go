package store

import (
	"context"
	"database/sql"
	"io"
	"log/slog"
	"maps"
	"path/filepath"
	"strings"
	"testing"

	"github.com/aidenpaleczny/navi/internal/config"
)

// Both numberings the workspace schema has had must end in the same place.
func TestAnEarlyWorkspaceDatabaseComesAcross(t *testing.T) {
	ctx := context.Background()
	all, err := loadMigrations()
	if err != nil {
		t.Fatal(err)
	}
	early := config.Data{Dir: t.TempDir()}
	db, err := sql.Open("sqlite", "file:"+filepath.Join(early.Dir, "navi.db"))
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range all {
		if m.version == 9 || m.version == 10 || m.version > 11 {
			continue
		}
		if m.version == 11 {
			m.version = 9
		}
		if err := applyMigration(ctx, db, m); err != nil {
			t.Fatal(m.name, err)
		}
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}

	want := schemaAfterOpen(t, config.Data{Dir: t.TempDir()})
	for range 2 { // the second start must find nothing left to do
		if got := schemaAfterOpen(t, early); !maps.Equal(got, want) {
			t.Fatalf("schema %v\nwant %v", got, want)
		}
	}
}

// schemaAfterOpen returns every column and index, and the version.
func schemaAfterOpen(t *testing.T, data config.Data) map[string]string {
	t.Helper()
	ctx := context.Background()
	s, err := Open(ctx, data, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	rows, err := s.reader.QueryContext(ctx, `SELECT m.name || '.' || c.name, c.type || ' ' || c."notnull" || ' ' || COALESCE(c.dflt_value, '')
FROM sqlite_master m JOIN pragma_table_info(m.name) c WHERE m.type = 'table'
UNION ALL SELECT name, tbl_name FROM sqlite_master WHERE type = 'index'
UNION ALL SELECT key, value FROM kv WHERE key = 'schema_version'`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	got := map[string]string{}
	for rows.Next() {
		var k, v string
		if err := rows.Scan(&k, &v); err != nil {
			t.Fatal(err)
		}
		got[k] = v
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return got
}

// The installation this ships to has months of history in the old schema. All
// of it must come through, and turn up on the map.
func TestAnOldDatabaseComesAcross(t *testing.T) {
	ctx, log := context.Background(), slog.New(slog.NewTextHandler(io.Discard, nil))
	data := config.Data{Dir: t.TempDir()}
	db, err := sql.Open("sqlite", "file:"+filepath.Join(data.Dir, "navi.db"))
	if err != nil {
		t.Fatal(err)
	}
	all, err := loadMigrations()
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range all {
		if m.version < 11 {
			if err := applyMigration(ctx, db, m); err != nil {
				t.Fatal(m.name, err)
			}
		}
	}
	const at = "2026-08-01T12:00:00Z"
	for _, q := range []string{
		`INSERT INTO items (id, title, schedule, tz, created_at, updated_at) VALUES ('h1','stretch','{"kind":"fixed","rrule":"FREQ=DAILY","at":"08:00"}','America/Toronto','` + at + `','` + at + `')`,
		`INSERT INTO items (id, title, schedule, tz, archived_at, created_at, updated_at) VALUES ('h2','Old','{"kind":"fixed","rrule":"FREQ=DAILY","at":"08:00"}','America/Toronto','` + at + `','` + at + `','` + at + `')`,
		`INSERT INTO occurrences (id, item_id, starts_at, status, resolved_at, created_at) VALUES ('o1','h1','2026-08-02T12:00:00Z','completed','` + at + `','` + at + `')`,
		`INSERT INTO goals (id, title, period_kind, period_start, period_end, item_id, target_count, created_at, updated_at) VALUES ('g1','Stretch 20 times','month','2026-08-01','2026-08-31','h1',20,'` + at + `','` + at + `')`,
		`INSERT INTO goals (id, title, period_kind, period_start, period_end, created_at, updated_at) VALUES ('g2','Finish the draft','month','2026-08-01','2026-08-31','` + at + `','` + at + `')`,
		`INSERT INTO goal_updates (id, goal_id, progress_pct, source, created_at) VALUES ('u1','g2',40,'web','` + at + `')`,
	} {
		if _, err := db.ExecContext(ctx, q); err != nil {
			t.Fatal(err, q)
		}
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}

	s, err := Open(ctx, data, log)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if err := s.TidyTitles(ctx); err != nil {
		t.Fatal(err)
	}
	objs, err := s.ListObjects(ctx)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]string{}
	for _, o := range objs {
		got[o.ID] = o.Type + " " + o.Title
	}
	want := map[string]string{"h1": "habit Stretch", "g1": "goal Stretch 20 times", "g2": "goal Finish the draft"}
	if len(got) != len(want) {
		t.Fatalf("on the map: %v", got)
	}
	for id, w := range want {
		if got[id] != w {
			t.Errorf("%s = %q, want %q", id, got[id], w)
		}
	}
	var status, metric1, metric2 string
	var scope sql.NullString
	if err := s.reader.QueryRowContext(ctx, `SELECT (SELECT status FROM occurrences WHERE id='o1'), (SELECT metric FROM goals WHERE id='g1'), (SELECT metric FROM goals WHERE id='g2'), (SELECT scope_id FROM goals WHERE id='g1')`).Scan(&status, &metric1, &metric2, &scope); err != nil {
		t.Fatal(err)
	}
	if status != "completed" || metric1 != "completions" || scope.String != "h1" || metric2 != "percent" {
		t.Fatalf("status %s, metrics %s and %s, scope %v", status, metric1, metric2, scope)
	}
}

// Reminders set before there could be several must still go off when they did.
func TestSingleRemindersBecomeLists(t *testing.T) {
	ctx, log := context.Background(), slog.New(slog.NewTextHandler(io.Discard, nil))
	data := config.Data{Dir: t.TempDir()}
	db, err := sql.Open("sqlite", "file:"+filepath.Join(data.Dir, "navi.db"))
	if err != nil {
		t.Fatal(err)
	}
	all, err := loadMigrations()
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range all {
		if m.version < 12 {
			if err := applyMigration(ctx, db, m); err != nil {
				t.Fatal(m.name, err)
			}
		}
	}
	const at = "2026-08-01T12:00:00Z"
	event := func(id, allDay, remind string) string {
		return `INSERT INTO events (id, calendar_id, uid, title, starts_at, ends_at, all_day, tz, remind_minutes, created_at, updated_at) SELECT '` + id + `', id, '` + id + `', 'x', '` + at + `', '` + at + `', ` + allDay + `, 'UTC', ` + remind + `, '` + at + `', '` + at + `' FROM calendars LIMIT 1`
	}
	for _, q := range []string{
		`INSERT INTO objects (id, type, title, created_at, updated_at) VALUES ('t1','task','a','` + at + `','` + at + `'), ('t2','task','b','` + at + `','` + at + `')`,
		`INSERT INTO tasks (id, due_on, due_time) VALUES ('t1','2026-08-02','14:00'), ('t2','2026-08-02',NULL)`,
		event("e1", "0", "30"), event("e2", "1", "1440"), event("e3", "0", "NULL"),
	} {
		if _, err := db.ExecContext(ctx, q); err != nil {
			t.Fatal(err, q)
		}
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	s, err := Open(ctx, data, log)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	got := map[string]string{}
	tasks, err := s.ListTasks(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, x := range tasks {
		got[x.ID] = strings.Join(x.Reminders, " ")
	}
	for _, id := range []string{"e1", "e2", "e3"} {
		e, err := s.GetEvent(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		got[id] = strings.Join(e.Reminders, " ")
	}
	if want := map[string]string{"t1": "m:0", "t2": "", "e1": "m:30", "e2": "d:1:09:00", "e3": ""}; !maps.Equal(got, want) {
		t.Fatalf("%v, want %v", got, want)
	}
}
