// Package testkit builds a real store and service on a temporary database, so
// tests exercise the same SQL the server runs.
package testkit

import (
	"context"
	"database/sql"
	"fmt"
	"io"
	"log/slog"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/aidenpaleczny/navi/internal/config"
	"github.com/aidenpaleczny/navi/internal/defaults"
	"github.com/aidenpaleczny/navi/internal/materializer"
	"github.com/aidenpaleczny/navi/internal/store"
	"github.com/aidenpaleczny/navi/internal/workspace"
)

// Kit is one isolated installation.
type Kit struct {
	*workspace.Service
	St  *store.Store
	Mat *materializer.Materializer
	TZ  *time.Location
	Log *slog.Logger
	Ctx context.Context
	T   testing.TB

	Table *defaults.Table
	path  string
}

// New returns a Kit in a time zone where it is now about midday. The store
// stamps rows with the real clock, so in a fixed zone every test about "today"
// would fail for the few hours before that zone's day turns over.
func New(t testing.TB) *Kit {
	t.Helper()
	return NewIn(t, fmt.Sprintf("Etc/GMT%+d", time.Now().UTC().Hour()-12))
}

// NewIn returns a Kit in a named zone, for tests that need one with a clock change.
func NewIn(t testing.TB, zone string) *Kit {
	t.Helper()
	loc, err := time.LoadLocation(zone)
	if err != nil {
		t.Fatal(err)
	}
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	ctx := context.Background()
	data := config.Data{Dir: t.TempDir()}
	st, err := store.Open(ctx, data, log)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	_, here, _, _ := runtime.Caller(0)
	table, err := defaults.Load(filepath.Join(filepath.Dir(here), "..", "..", "config", "defaults.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	mat := materializer.New(log, st, loc)
	return &Kit{Service: workspace.New(st, mat, table, loc, log), St: st, Mat: mat, TZ: loc, Log: log, Ctx: store.WithActor(ctx, "web"), T: t, Table: table, path: data.DBPath()}
}

// At moves the service's clock to a local time on a day offset from today.
func (k *Kit) At(dayOffset, hour, minute int) time.Time {
	n := time.Now().In(k.TZ).AddDate(0, 0, dayOffset)
	at := time.Date(n.Year(), n.Month(), n.Day(), hour, minute, 0, 0, k.TZ)
	k.Now = func() time.Time { return at }
	return at
}

// Date returns the local date at an offset from the real today.
func (k *Kit) Date(offset int) string {
	return time.Now().In(k.TZ).AddDate(0, 0, offset).Format("2006-01-02")
}

// Ok fails the test on an error.
func (k *Kit) Ok(err error) {
	k.T.Helper()
	if err != nil {
		k.T.Fatal(err)
	}
}

// Act returns a context for one user action: its own undo step.
func (k *Kit) Act() context.Context { return store.WithActor(context.Background(), "web") }

// Habit creates a daily habit at a time.
func (k *Kit) Habit(title, at string, attrs *workspace.HabitAttrs) string {
	k.T.Helper()
	id, err := k.CreateHabit(k.Act(), workspace.HabitInput{Title: &title, Schedule: []byte(`{"kind":"fixed","rrule":"FREQ=DAILY","at":"` + at + `"}`), Attrs: attrs}, workspace.Placement{})
	k.Ok(err)
	return id
}

// Exec runs SQL on the database directly, for states the service has no way to
// reach on purpose, such as a stamp in the past.
func (k *Kit) Exec(query string, args ...any) {
	k.T.Helper()
	db, err := sql.Open("sqlite", "file:"+k.path+"?_pragma=busy_timeout(5000)")
	k.Ok(err)
	defer db.Close()
	_, err = db.Exec(query, args...)
	k.Ok(err)
}

// Touched makes at the only time the owner has done anything.
func (k *Kit) Touched(at time.Time) {
	k.T.Helper()
	v := at.UTC().Format("2006-01-02T15:04:05Z")
	for _, q := range []string{"UPDATE object_events SET at = ?", "UPDATE time_entries SET created_at = ?", "UPDATE occurrence_corrections SET at = ?", "UPDATE occurrences SET resolved_at = ? WHERE resolved_at IS NOT NULL"} {
		k.Exec(q, v)
	}
}
