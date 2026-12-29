package materializer

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"math/rand/v2"
	"testing"
	"time"

	"github.com/aidenpaleczny/navi/internal/config"
	"github.com/aidenpaleczny/navi/internal/domain"
	"github.com/aidenpaleczny/navi/internal/schedule"
	"github.com/aidenpaleczny/navi/internal/store"
)

// These run the planner the way production does - again and again, against rows
// that have since fired - because planning once and looking at the result is
// exactly what hid every bug they cover.

const (
	weekly1 = `{"kind":"fuzzy","period":"week","count":1,"days_allowed":["MO","TU","WE","TH","FR","SA","SU"],"window":["09:00","21:00"],"min_gap_hours":20}`
	weekly3 = `{"kind":"fuzzy","period":"week","count":3,"days_allowed":["MO","TU","WE","TH","FR","SA","SU"],"window":["09:00","21:00"],"min_gap_hours":20}`
	daily3  = `{"kind":"fuzzy","period":"day","count":3,"days_allowed":["MO","TU","WE","TH","FR","SA","SU"],"window":["09:00","21:00"],"min_gap_hours":3}`
	window  = `{"kind":"windowed","rrule":"FREQ=DAILY","window":["09:00","20:00"]}`
)

// monday is a Monday, so a simulation from it covers whole weeks.
var monday = time.Date(2026, 1, 5, 0, 0, 0, 0, time.UTC)

func newTest(st *store.Store) *Materializer {
	m := New(slog.New(slog.NewTextHandler(io.Discard, nil)), st, time.UTC)
	rnd := rand.New(rand.NewPCG(1, 2))
	m.newRand = func() *rand.Rand { return rnd }
	return m
}

func parse(t *testing.T, raw string) schedule.Schedule {
	t.Helper()
	s, err := schedule.Parse(json.RawMessage(raw))
	if err != nil {
		t.Fatal(err)
	}
	return s
}

// replan plans at now and applies the result to rows, as the store would.
func replan(t *testing.T, m *Materializer, item domain.Item, s schedule.Schedule, now, pause time.Time, rows []domain.Occurrence) []domain.Occurrence {
	t.Helper()
	r := run{now: now, to: now.AddDate(0, 0, HorizonDays), zones: schedule.Zones{Fallback: time.UTC}, pause: pause}
	p, err := m.PlanFor(item, s, r, rows)
	if err != nil {
		t.Fatal(err)
	}
	gone := map[string]bool{}
	for _, id := range p.Delete {
		gone[id] = true
	}
	var out []domain.Occurrence
	for _, o := range rows {
		if !gone[o.ID] {
			out = append(out, o)
		} else if !o.StartsAt.After(now) {
			t.Fatalf("planned to delete %s, which is already history", o.StartsAt)
		}
	}
	for _, n := range p.Insert {
		out = append(out, domain.Occurrence{ID: domain.NewID(), StartsAt: n.StartsAt, Status: domain.StatusPending})
	}
	return out
}

func newItem(created time.Time) domain.Item {
	return domain.Item{ID: "x", Active: true, TZ: "UTC", CreatedAt: created}
}

func between(rows []domain.Occurrence, from, to time.Time) int {
	n := 0
	for _, o := range rows {
		if !o.StartsAt.Before(from) && o.StartsAt.Before(to) {
			n++
		}
	}
	return n
}

func TestReplanningAddsNothingExtra(t *testing.T) {
	cases := []struct {
		name, schedule string
		days           int
		every          time.Duration
		want           int
	}{
		{"once a week, nightly", weekly1, 70, 24 * time.Hour, 10},
		{"three a week, nightly", weekly3, 70, 24 * time.Hour, 30},
		{"three a day, every 3h", daily3, 14, 3 * time.Hour, 42},
		{"daily in a window, every 6h", window, 30, 6 * time.Hour, 30},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			m, item, s := newTest(nil), newItem(monday), parse(t, c.schedule)
			end := monday.AddDate(0, 0, c.days)
			var rows []domain.Occurrence
			for now := monday; now.Before(end); now = now.Add(c.every) {
				rows = replan(t, m, item, s, now, time.Time{}, rows)
			}
			if got := between(rows, monday, end); got != c.want {
				t.Errorf("fired %d times, want %d", got, c.want)
			}
		})
	}
}

// Created on a Thursday, three a week is one for the rest of that week
// (docs/05-schedule-spec.md#partial-periods), and stays one as the week passes.
func TestPartialFirstWeekStaysPartial(t *testing.T) {
	thursday := monday.AddDate(0, 0, 3)
	m, item, s := newTest(nil), newItem(thursday), parse(t, weekly3)
	var rows []domain.Occurrence
	for d := range 4 {
		rows = replan(t, m, item, s, thursday.AddDate(0, 0, d), time.Time{}, rows)
	}
	if got := between(rows, monday, monday.AddDate(0, 0, 7)); got != 1 {
		t.Errorf("got %d in the first week, want 1", got)
	}
}

// A reminder that fired before a pause began still counts after it.
func TestPauseDoesNotForgetWhatFired(t *testing.T) {
	m, item, s := newTest(nil), newItem(monday.AddDate(0, 0, -7)), parse(t, weekly1)
	rows := []domain.Occurrence{{ID: "fired", StartsAt: monday.Add(10 * time.Hour), Status: domain.StatusNotified}}
	rows = replan(t, m, item, s, monday.AddDate(0, 0, 1), monday.AddDate(0, 0, 3), rows)
	if got := between(rows, monday, monday.AddDate(0, 0, 7)); got != 1 {
		t.Errorf("got %d this week, want only the one that fired", got)
	}
}

func TestSnoozeLeavesTomorrowAlone(t *testing.T) {
	now := monday.Add(12 * time.Hour)
	parent := "parent"
	for _, raw := range []string{window, weekly1} {
		m, item, s := newTest(nil), newItem(monday.AddDate(0, 0, -7)), parse(t, raw)
		rows := replan(t, m, item, s, now, time.Time{}, []domain.Occurrence{
			{ID: "child", StartsAt: now.Add(21 * time.Hour), Status: domain.StatusPending, IsOverride: true, ParentOccurrenceID: &parent},
			{ID: "own", StartsAt: now.Add(26 * time.Hour), Status: domain.StatusPending},
		})
		found := map[string]bool{}
		for _, o := range rows {
			found[o.ID] = true
		}
		if !found["child"] || !found["own"] {
			t.Errorf("%s: kept %v, want both the snooze and the reminder it is not", raw, found)
		}
	}
}

// Through the real store, because the bug was a column nobody wrote.
func TestMovedOccurrenceIsNotReplaced(t *testing.T) {
	ctx := context.Background()
	st, err := store.Open(ctx, config.Data{Dir: t.TempDir()}, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = st.Close() }()
	m := newTest(st)

	fixed := `{"kind":"fixed","rrule":"FREQ=DAILY","at":"09:00"}`
	for _, raw := range []string{fixed, window, weekly3} {
		item, err := st.CreateItem(ctx, domain.NewItem{Title: "t", Schedule: json.RawMessage(raw), TZ: "UTC"})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := m.Item(ctx, item.ID); err != nil {
			t.Fatal(err)
		}
		before, err := st.ListOccurrencesForItem(ctx, item.ID)
		if err != nil {
			t.Fatal(err)
		}
		// Moved a day on and outside the window: only its original slot says
		// which day or week it belongs to.
		row := before[3]
		to := row.StartsAt.Truncate(24*time.Hour).AddDate(0, 0, 1).Add(23 * time.Hour)
		if _, err := st.UpdateOccurrenceOverride(ctx, row.ID, item.ID, to, time.Now()); err != nil {
			t.Fatal(err)
		}
		if res, err := m.Item(ctx, item.ID); err != nil || res.Applied.Changed() {
			t.Errorf("%s: re-plan after a move changed %+v (err %v), want nothing", raw, res.Applied, err)
		}
	}
}
