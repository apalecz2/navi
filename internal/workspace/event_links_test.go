package workspace_test

import (
	"testing"

	"github.com/aidenpaleczny/navi/internal/testkit"
	ws "github.com/aidenpaleczny/navi/internal/workspace"
)

// done lists what each appearance between two dates has linked to it.
func done(k *testkit.Kit, from, to string) map[string]int {
	evs, err := k.Events(k.Ctx, from, to)
	k.Ok(err)
	out := map[string]int{}
	for _, e := range evs {
		if len(e.Done) > 0 {
			out[e.StartsAt] = len(e.Done)
		}
	}
	return out
}

// What was done at work on Wednesday belongs to that Wednesday, and stays with it
// when the whole event is moved.
func TestLinksBelongToOneDayAndFollowTheEvent(t *testing.T) {
	k := testkit.New(t)
	on(k, "2026-12-30", 10)
	task, err := k.CaptureTask(k.Act(), "Fix the login page", "")
	k.Ok(err)
	job, err := k.CreateEvent(k.Ctx, ws.EventInput{Title: p("Job"), Start: p("2026-12-28T09:00"), End: p("2026-12-28T12:00"), RRule: p("FREQ=DAILY")})
	k.Ok(err)
	if k.LinkEvent(k.Ctx, job.ID, "", task.ID, true) == nil {
		t.Fatal("which day has to be said")
	}
	if k.LinkEvent(k.Ctx, job.ID, "2026-12-30T10:00", task.ID, true) == nil {
		t.Fatal("it does not happen then")
	}
	for range 2 { // twice is still once
		k.Ok(k.LinkEvent(k.Ctx, job.ID, "2026-12-30T09:00", task.ID, true))
	}
	k.Ok(k.LinkEvent(k.Ctx, job.ID, "2026-12-31T09:00", task.ID, true))
	if got := done(k, "2026-12-28", "2027-01-05"); len(got) != 2 || got["2026-12-30T13:00:00Z"] != 1 {
		t.Fatalf("%v", got)
	}
	// A day later and an hour later: Wednesday's becomes Thursday's.
	_, err = k.UpdateEvent(k.Ctx, job.ID, "", ws.EventInput{Start: p("2026-12-29T10:00")})
	k.Ok(err)
	if got := done(k, "2026-12-28", "2027-01-05"); len(got) != 2 || got["2026-12-31T14:00:00Z"] != 1 || got["2027-01-01T14:00:00Z"] != 1 {
		t.Fatalf("%v", got)
	}
	k.Ok(k.LinkEvent(k.Ctx, job.ID, "2027-01-01T10:00", task.ID, false))
	_, err = k.UpdateEvent(k.Ctx, job.ID, "", ws.EventInput{RRule: p("")})
	k.Ok(err)
	if got := done(k, "2026-12-28", "2027-01-05"); len(got) != 1 {
		t.Fatalf("it no longer repeats, but was done: %v", got)
	}
}
