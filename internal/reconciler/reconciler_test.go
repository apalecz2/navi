package reconciler

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"testing"
	"time"

	"github.com/aidenpaleczny/navi/internal/config"
	"github.com/aidenpaleczny/navi/internal/domain"
	"github.com/aidenpaleczny/navi/internal/metrics"
	"github.com/aidenpaleczny/navi/internal/store"
	"github.com/aidenpaleczny/navi/internal/transport/logging"
)

// A 22:00 reminder comes after the 21:00 check-in. The next evening asks about
// it, once, and it is missed when that goes unanswered.
func TestReminderAfterTheCheckInIsAskedAboutNextDay(t *testing.T) {
	ctx := context.Background()
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	st, err := store.Open(ctx, config.Data{Dir: t.TempDir()}, log)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = st.Close() }()
	toronto, err := time.LoadLocation("America/Toronto")
	if err != nil {
		t.Fatal(err)
	}
	item, err := st.CreateItem(ctx, domain.NewItem{
		Title: "pill", TZ: "America/Toronto",
		Schedule: json.RawMessage(`{"kind":"fixed","rrule":"FREQ=DAILY","at":"22:00"}`),
	})
	if err != nil {
		t.Fatal(err)
	}
	// The night the clocks go forward: yesterday is 23 hours long.
	at := func(day, hour int) time.Time { return time.Date(2026, 3, day, hour, 0, 0, 0, toronto) }
	occ, err := st.CreateOccurrence(ctx, domain.NewOccurrence{ItemID: item.ID, StartsAt: at(8, 22)})
	if err != nil {
		t.Fatal(err)
	}

	r := New(log, st, logging.New(log), metrics.New(), nil, "21:00", toronto)
	for _, step := range []struct {
		now  time.Time
		want int
	}{{at(8, 21), 0}, {at(9, 20), 0}, {at(9, 21), 1}, {at(9, 22), 0}} {
		res, err := r.Reconcile(ctx, step.now)
		if err != nil {
			t.Fatal(err)
		}
		if res.Occurrences != step.want {
			t.Errorf("at %s asked about %d, want %d", step.now, res.Occurrences, step.want)
		}
	}

	if _, err := r.ExpireGrace(ctx, at(10, 1)); err != nil {
		t.Fatal(err)
	}
	if occ, err = st.GetOccurrence(ctx, occ.ID); err != nil || occ.Status != domain.StatusMissed {
		t.Errorf("status %s err %v, want missed", occ.Status, err)
	}
}
