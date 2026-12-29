package workspace_test

import (
	"errors"
	"testing"
	"time"

	"github.com/aidenpaleczny/navi/internal/domain"
	"github.com/aidenpaleczny/navi/internal/testkit"
	"github.com/aidenpaleczny/navi/internal/workspace"
)

// A tap on a reminder whose day has closed corrects it. Any other caller still
// gets the conflict.
func TestATapStillWorksAfterTheDayClosed(t *testing.T) {
	k := testkit.New(t)
	habit := k.Habit("Stretch", "08:00", nil)
	id, err := k.St.AddOccurrence(k.Act(), habit, time.Now().AddDate(0, 0, -1), domain.StatusMissed, false)
	k.Ok(err)
	r := workspace.Resolver{Store: k.St, WS: k.Service}

	var te *domain.TransitionError
	if _, err := r.ResolveOccurrence(k.Ctx, id, domain.StatusCompleted, nil, domain.ResolvedByWeb, time.Now()); !errors.As(err, &te) {
		t.Fatalf("web: %v", err)
	}
	res, err := r.ResolveOccurrence(k.Ctx, id, domain.StatusCompleted, nil, domain.ResolvedByNotification, time.Now())
	k.Ok(err)
	if res.Occurrence.Status != domain.StatusCompleted || res.Outcome != domain.OutcomeApplied {
		t.Fatalf("%+v", res)
	}
}

// Moving a day must not leave its old slot looking empty, or the next
// materialization fills it and the reminder fires twice.
func TestAMovedDayIsNotFilledAgain(t *testing.T) {
	k := testkit.New(t)
	habit := k.Habit("Stretch", "08:00", nil)
	count := func() int {
		occs, err := k.St.ListOccurrencesForItem(k.Ctx, habit)
		k.Ok(err)
		return len(occs)
	}
	occs, err := k.St.ListOccurrencesForItem(k.Ctx, habit)
	k.Ok(err)
	before, last := len(occs), occs[len(occs)-3]
	for _, h := range []time.Duration{time.Hour, 30 * time.Hour} { // a second move keeps the first slot
		k.Ok(k.St.MoveOccurrence(k.Act(), last.ID, last.StartsAt.Add(h)))
	}
	_, err = k.Mat.All(k.Ctx)
	k.Ok(err)
	if n := count(); n != before {
		t.Fatalf("%d days, had %d", n, before)
	}
}
