// Package testkit builds a real store and service on a temporary database, so
// tests exercise the same SQL the server runs.
package testkit

import (
	"context"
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
}

// New returns a Kit in Toronto time.
func New(t testing.TB) *Kit {
	t.Helper()
	loc, err := time.LoadLocation("America/Toronto")
	if err != nil {
		t.Fatal(err)
	}
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	ctx := context.Background()
	st, err := store.Open(ctx, config.Data{Dir: t.TempDir()}, log)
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
	return &Kit{Service: workspace.New(st, mat, table, loc, log), St: st, Mat: mat, TZ: loc, Log: log, Ctx: store.WithActor(ctx, "web"), T: t, Table: table}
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
