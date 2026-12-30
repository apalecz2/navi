package workspace_test

import (
	"testing"

	"github.com/aidenpaleczny/navi/internal/store"
	"github.com/aidenpaleczny/navi/internal/testkit"
	ws "github.com/aidenpaleczny/navi/internal/workspace"
)

// One word turns the plan into the record: a meeting inside a shift is its own
// block, the shift is what is left, and nothing logged by hand is touched.
func TestADayThatWentAsPlanned(t *testing.T) {
	k := testkit.New(t)
	on(k, "2026-12-30", 15)
	at := func(h string) *string { return p("2026-12-30T" + h) }
	login, err := k.CaptureTask(k.Act(), "Fix the login page", "")
	k.Ok(err)
	docs, err := k.CaptureTask(k.Act(), "Write the docs", "")
	k.Ok(err)
	job, err := k.CreateEvent(k.Ctx, ws.EventInput{Title: p("Job"), Start: p("2026-12-28T09:00"), End: p("2026-12-28T12:00"), RRule: p("FREQ=DAILY")})
	k.Ok(err)
	_, err = k.CreateEvent(k.Ctx, ws.EventInput{Title: p("Standup"), Start: at("10:00"), End: at("10:15")})
	k.Ok(err)
	_, err = k.CreateEvent(k.Ctx, ws.EventInput{Title: p("Gym"), Start: at("17:00"), End: at("18:00")})
	k.Ok(err)
	k.Ok(k.LinkEvent(k.Ctx, job.ID, *at("09:00"), login.ID, true))
	k.Ok(k.LinkEvent(k.Ctx, job.ID, *at("09:00"), docs.ID, true))
	_, err = k.PutTime(k.Act(), "", ws.TimeInput{Note: p("Late start"), StartedAt: at("08:30"), EndedAt: at("09:30")})
	k.Ok(err)

	got, err := k.LogDay(k.Ctx, "2026-12-30")
	k.Ok(err)
	if len(got) != 3 || *got[0].EventStart != "" || got[0].Note != "Standup" || len(got[1].Parts) != 2 || *got[1].Parts[0].Title != "Fix the login page" {
		t.Fatalf("%+v", got)
	}
	// 9:30 to 10:00 and 10:15 to 12:00, halved.
	mins, err := k.St.Measure(k.Ctx, "minutes", &login.ID, k.Now().AddDate(0, 0, -1), k.Now())
	k.Ok(err)
	if mins != 68 {
		t.Fatalf("%d minutes", mins)
	}
	if got, err = k.LogDay(k.Ctx, "2026-12-30"); err != nil || len(got) != 0 {
		t.Fatalf("once is enough: %+v %v", got, err)
	}
	_, err = k.LogEvent(k.Ctx, job.ID, *at("09:00"))
	invalid(t, err, "time_overlap")
	_, err = k.LogEvent(k.Ctx, job.ID, "2026-12-31T09:00")
	invalid(t, err, "time_overlap")
}

func TestABlockOfSeveralThings(t *testing.T) {
	k := testkit.New(t)
	on(k, "2026-12-30", 15)
	at := func(h string) *string { return p("2026-12-30T" + h) }
	cats, err := k.St.ListCategories(k.Ctx)
	k.Ok(err)
	a, b := &cats[0].ID, &cats[1].ID
	task, err := k.CaptureTask(k.Act(), "Write the docs", "")
	k.Ok(err)
	mix := func(parts ...store.TimePart) ws.TimeInput {
		return ws.TimeInput{StartedAt: at("09:00"), EndedAt: at("12:00"), Parts: &parts}
	}
	e, err := k.PutTime(k.Act(), "", mix(store.TimePart{ObjectID: &task.ID, CategoryID: a, Share: 4}, store.TimePart{CategoryID: b, Share: 2}, store.TimePart{}))
	k.Ok(err)
	if len(e.Parts) != 2 || e.ObjectID != nil {
		t.Fatalf("%+v", e)
	}
	rev, err := k.Review(k.Ctx, "2026-12-30", "2026-12-30")
	k.Ok(err)
	if rev.Time[0].Minutes != 120 || rev.Time[1].Minutes != 60 {
		t.Fatalf("%+v", rev.Time)
	}
	// One thing after all, filed where it was filed last.
	e, err = k.PutTime(k.Act(), e.ID, ws.TimeInput{Parts: &[]store.TimePart{{ObjectID: &task.ID}}})
	k.Ok(err)
	if len(e.Parts) != 0 || *e.ObjectID != task.ID || *e.CategoryID != *a {
		t.Fatalf("%+v", e)
	}
	_, err = k.PutTime(k.Act(), e.ID, mix(store.TimePart{ObjectID: p("nothing"), Share: 1}))
	if err == nil {
		t.Fatal("no such thing")
	}
}

// Typed minutes meet a timer that stopped partway through one.
func TestBlocksMeetWithinAMinute(t *testing.T) {
	k := testkit.New(t)
	on(k, "2026-12-30", 15)
	put := func(a, b string) store.TimeEntry {
		e, err := k.PutTime(k.Act(), "", ws.TimeInput{StartedAt: p("2026-12-30T" + a), EndedAt: p("2026-12-30T" + b)})
		k.Ok(err)
		return e
	}
	was, next := put("09:00:00", "10:15:37"), put("12:00:20", "13:00:00")
	if e := put("10:15", "12:01"); e.StartedAt != *was.EndedAt || *e.EndedAt != next.StartedAt {
		t.Fatalf("%+v", e)
	}
}
