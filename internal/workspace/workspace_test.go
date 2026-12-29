package workspace_test

import (
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/aidenpaleczny/navi/internal/domain"
	"github.com/aidenpaleczny/navi/internal/store"
	"github.com/aidenpaleczny/navi/internal/testkit"
	ws "github.com/aidenpaleczny/navi/internal/workspace"
)

func p[T any](v T) *T { return &v }

func invalid(t *testing.T, err error, rule string) {
	t.Helper()
	var ve *domain.ValidationError
	if !errors.As(err, &ve) {
		t.Fatalf("want a validation error, got %v", err)
	}
	if rule != "" && ve.Rule != rule {
		t.Fatalf("want rule %s, got %s (%s)", rule, ve.Rule, ve.Message)
	}
}

func dayOf(k *testkit.Kit, item, date string) string {
	k.T.Helper()
	days, err := k.HabitDays(k.Ctx, date, date)
	k.Ok(err)
	for _, d := range days {
		if d.ItemID == item {
			return d.Status
		}
	}
	return ""
}

func habit(k *testkit.Kit, id string) ws.Habit {
	k.T.Helper()
	hs, err := k.Habits(k.Ctx)
	k.Ok(err)
	i := slices.IndexFunc(hs, func(h ws.Habit) bool { return h.ID == id })
	if i < 0 {
		k.T.Fatalf("habit %s is gone", id)
	}
	return hs[i]
}

func TestTreeMoveUndoRedo(t *testing.T) {
	k := testkit.New(t)
	area, err := k.CreateObject(k.Act(), "area", "Health", nil, ws.Placement{})
	k.Ok(err)
	proj, err := k.CreateObject(k.Act(), "project", "Marathon", nil, ws.Placement{ParentID: &area.ID})
	k.Ok(err)
	task, err := k.CreateTask(k.Act(), ws.TaskInput{Title: p("Buy shoes")}, ws.Placement{ParentID: &proj.ID})
	k.Ok(err)

	_, err = k.PatchObjects(k.Act(), map[string]store.Fields{area.ID: {"parent_id": proj.ID}}, area.ID)
	invalid(t, err, "parent_cycle")
	_, err = k.PatchObjects(k.Act(), map[string]store.Fields{proj.ID: {"parent_id": proj.ID}}, proj.ID)
	invalid(t, err, "parent_cycle")

	o, err := k.PatchObjects(k.Act(), map[string]store.Fields{proj.ID: {"x": 40.0, "y": 50.0}, task.ID: {"title": " New shoes "}}, proj.ID)
	k.Ok(err)
	if o.X != 40 {
		t.Fatalf("not moved: %+v", o)
	}
	k.Ok(k.Undo(k.Act(), ""))
	got, _ := k.St.GetTask(k.Ctx, task.ID)
	o, _ = k.St.GetObject(k.Ctx, proj.ID)
	if got.Title != "Buy shoes" || o.X == 40 {
		t.Fatalf("one action must undo as one: %q %v", got.Title, o.X)
	}
	k.Ok(k.Redo(k.Act()))
	if got, _ = k.St.GetTask(k.Ctx, task.ID); got.Title != "New shoes" {
		t.Fatalf("redo: %q", got.Title)
	}

	// Archiving takes the contents along and undo brings all of it back.
	k.Ok(k.Archive(k.Act(), area.ID))
	if objs, _ := k.St.ListObjects(k.Ctx); len(objs) != 0 {
		t.Fatalf("left behind: %v", objs)
	}
	k.Ok(k.Undo(k.Act(), ""))
	if objs, _ := k.St.ListObjects(k.Ctx); len(objs) != 3 {
		t.Fatalf("want 3 back, got %d", len(objs))
	}

	// A new change closes the redo branch.
	k.Ok(k.Undo(k.Act(), ""))
	_, err = k.PatchObjects(k.Act(), map[string]store.Fields{proj.ID: {"x": 7.0}}, proj.ID)
	k.Ok(err)
	invalid(t, k.Redo(k.Act()), "nothing_to_undo")
}

func TestArchivedHabitStopsAndUndoRevivesIt(t *testing.T) {
	k := testkit.New(t)
	id := k.Habit("Stretch", "23:59", nil)
	if s := dayOf(k, id, k.Date(1)); s != "open" {
		t.Fatalf("tomorrow is %q", s)
	}
	k.Ok(k.Archive(k.Act(), id))
	if s := dayOf(k, id, k.Date(1)); s != "" {
		t.Fatalf("archived but tomorrow is %q", s)
	}
	k.Ok(k.Undo(k.Act(), ""))
	if s := dayOf(k, id, k.Date(1)); s != "open" {
		t.Fatalf("restored but tomorrow is %q", s)
	}
	// A rename reaches the item, which is what reminders read.
	_, err := k.PatchObjects(k.Act(), map[string]store.Fields{id: {"title": "Long stretch"}}, id)
	k.Ok(err)
	if it, _ := k.St.GetItem(k.Ctx, id); it.Title != "Long stretch" {
		t.Fatal("the item kept its old title")
	}
}

func TestHabitDayCorrections(t *testing.T) {
	k := testkit.New(t)
	k.At(0, 12, 0)
	id := k.Habit("Stretch", "08:00", nil)
	for i := 1; i <= 9; i++ {
		k.Ok(k.SetHabitDay(k.Act(), id, k.Date(-i), "completed"))
	}
	k.Ok(k.SetHabitDay(k.Act(), id, k.Date(0), "completed"))
	if h := habit(k, id); h.Stats.Streak != 10 || h.Stats.Best != 10 {
		t.Fatalf("streak %+v", h.Stats)
	}
	// Unticking today breaks nothing until today is over.
	k.Ok(k.SetHabitDay(k.Act(), id, k.Date(0), "open"))
	if h := habit(k, id); h.Stats.Streak != 9 {
		t.Fatalf("streak with today open: %+v", h.Stats)
	}
	// A skip is not a break; a miss is.
	k.Ok(k.SetHabitDay(k.Act(), id, k.Date(-3), "skipped"))
	if h := habit(k, id); h.Stats.Streak != 8 {
		t.Fatalf("streak across a skip: %+v", h.Stats)
	}
	k.Ok(k.SetHabitDay(k.Act(), id, k.Date(-1), "missed"))
	k.Ok(k.SetHabitDay(k.Act(), id, k.Date(-2), "missed"))
	if h := habit(k, id); h.Stats.Streak != 0 || h.Stats.MissRun != 2 || h.Stats.Best != 6 {
		t.Fatalf("after two misses: %+v", h.Stats)
	}
	// And a missed day is not final.
	k.Ok(k.SetHabitDay(k.Act(), id, k.Date(-1), "completed"))
	if s := dayOf(k, id, k.Date(-1)); s != "completed" {
		t.Fatalf("corrected to %q", s)
	}
	invalid(t, k.SetHabitDay(k.Act(), id, k.Date(1), "completed"), "date_future")

	// A day fixed later has no time of day, so it cannot skew the figures that
	// ask when things get done.
	rows, err := k.St.StatsChains(k.Ctx, store.StatsFilter{From: time.Now().AddDate(0, 0, -30), To: time.Now()})
	k.Ok(err)
	for _, c := range rows {
		if c.CompletedAt != nil {
			t.Fatalf("a backfilled day claims a completion time: %+v", c)
		}
	}
}

func TestFlexibleHabitUsesUpADrawnDay(t *testing.T) {
	k := testkit.New(t)
	k.At(0, 12, 0)
	id, err := k.CreateHabit(k.Act(), ws.HabitInput{Title: p("Gym"), Schedule: json.RawMessage(`{"kind":"fuzzy","period":"week","count":3,"window":["17:00","20:00"]}`)}, ws.Placement{})
	k.Ok(err)
	count := func() (open, done int) {
		from := ws.WeekOf(k.Date(0), 1)
		at, _ := time.Parse("2006-01-02", from)
		days, err := k.HabitDays(k.Ctx, from, at.AddDate(0, 0, 6).Format("2006-01-02"))
		k.Ok(err)
		for _, d := range days {
			if d.Status == "open" {
				open++
			} else {
				done++
			}
		}
		return
	}
	before, _ := count()
	k.Ok(k.SetHabitDay(k.Act(), id, k.Date(0), "completed"))
	open, done := count()
	if done != 1 || open != max(before-1, 0) {
		t.Fatalf("had %d open, now %d open %d done", before, open, done)
	}
	if h := habit(k, id); h.Stats.WeekTarget != 3 || h.Stats.WeekDone != 1 || h.Stats.StreakUnit != "week" {
		t.Fatalf("%+v", h.Stats)
	}
	if h := habit(k, id); h.ScheduleText != "3× a week" {
		t.Fatal(h.ScheduleText)
	}
}

func TestRoutineCompletesItself(t *testing.T) {
	k := testkit.New(t)
	k.At(0, 12, 0)
	id := k.Habit("Workout", "08:00", nil)
	k.Ok(k.UpdateHabit(k.Act(), id, ws.HabitInput{Steps: &[]store.Step{{Title: "Squat", Kind: "strength", Sets: 2, Reps: p(5), WeightKg: p(80.0)}, {Title: "Stretch"}}}))
	steps := habit(k, id).Steps
	today := k.Date(0)
	log := func(step, set int, done bool) {
		k.Ok(k.LogStep(k.Act(), id, today, store.StepLog{StepID: steps[step].ID, SetNo: set, Reps: p(5), WeightKg: p(82.5)}, done))
	}
	log(0, 1, true)
	log(1, 1, true)
	if s := dayOf(k, id, today); s == "completed" {
		t.Fatal("complete with a set to go")
	}
	log(0, 2, true)
	if s := dayOf(k, id, today); s != "completed" {
		t.Fatalf("every step done but %q", s)
	}
	log(0, 2, false)
	if s := dayOf(k, id, today); s != "open" {
		t.Fatalf("unticked but %q", s)
	}
	hist, err := k.St.ExerciseHistory(k.Ctx, " squat ")
	k.Ok(err)
	if len(hist) != 1 || *hist[0].WeightKg != 82.5 {
		t.Fatalf("%+v", hist)
	}
	// Editing the routine keeps what was logged against the steps that stay.
	k.Ok(k.UpdateHabit(k.Act(), id, ws.HabitInput{Steps: &[]store.Step{steps[0]}}))
	if hist, _ = k.St.ExerciseHistory(k.Ctx, "squat"); len(hist) != 1 {
		t.Fatal("history lost on edit")
	}
}

func TestTimeNeverOverlaps(t *testing.T) {
	k := testkit.New(t)
	k.At(0, 12, 0)
	day := k.Date(0)
	block := func(id, a, b string) error {
		_, err := k.PutTime(k.Act(), id, ws.TimeInput{StartedAt: p(day + "T" + a), EndedAt: p(day + "T" + b)})
		return err
	}
	k.Ok(block("", "08:00", "09:00"))
	k.Ok(block("", "09:00", "10:00"))
	invalid(t, block("", "09:30", "10:30"), "time_overlap")
	invalid(t, block("", "10:30", "10:30"), "time_order")
	invalid(t, block("", "11:00", "13:00"), "time_future")

	first, err := k.StartTimer(k.Act(), ws.TimeInput{Note: p("one"), StartedAt: p(day + "T10:00")})
	k.Ok(err)
	k.At(0, 12, 30)
	_, err = k.StartTimer(k.Act(), ws.TimeInput{Note: p("two")})
	k.Ok(err)
	got, err := k.St.GetTime(k.Ctx, first.ID)
	k.Ok(err)
	if got.EndedAt == nil {
		t.Fatal("two timers running")
	}
	k.At(0, 14, 0)
	k.Ok(k.StopTimer(k.Act(), p(day+"T13:00")))
	invalid(t, k.StopTimer(k.Act(), nil), "timer_running")
	gap, ok, err := k.OpenGap(k.Ctx)
	k.Ok(err)
	if !ok || gap.To.Sub(gap.From) != time.Hour {
		t.Fatalf("gap %v", gap)
	}
}

func TestLoggedTimeCompletesAHabit(t *testing.T) {
	k := testkit.New(t)
	k.At(0, 12, 0)
	id := k.Habit("Read", "08:00", &ws.HabitAttrs{AutoMinutes: 20})
	day := k.Date(0)
	put := func(a, b string) {
		_, err := k.PutTime(k.Act(), "", ws.TimeInput{ObjectID: &id, StartedAt: p(day + "T" + a), EndedAt: p(day + "T" + b)})
		k.Ok(err)
	}
	put("08:00", "08:10")
	if s := dayOf(k, id, day); s == "completed" {
		t.Fatal("too soon")
	}
	put("10:00", "10:10")
	if s := dayOf(k, id, day); s != "completed" {
		t.Fatalf("20 minutes logged but %q", s)
	}
}

func TestRepeatingGoal(t *testing.T) {
	k := testkit.New(t)
	k.At(0, 12, 0)
	area, err := k.CreateObject(k.Act(), "area", "Health", nil, ws.Placement{})
	k.Ok(err)
	id := k.Habit("Stretch", "08:00", nil)
	_, err = k.PatchObjects(k.Act(), map[string]store.Fields{id: {"parent_id": area.ID}}, id)
	k.Ok(err)
	goal, err := k.CreateGoal(k.Act(), ws.GoalInput{Title: "Stretch daily", Metric: "completions", ScopeID: &area.ID, Target: 1, Repeats: true, PeriodKind: "day"}, ws.Placement{})
	k.Ok(err)
	k.Ok(k.SetHabitDay(k.Act(), id, k.Date(0), "completed"))
	find := func() ws.Goal {
		gs, err := k.Goals(k.Ctx)
		k.Ok(err)
		if len(gs) != 1 || gs[0].ID != goal {
			t.Fatalf("goals %+v", gs)
		}
		return gs[0]
	}
	if g := find(); g.Done != 1 || g.Pace != "met" || !g.Repeats {
		t.Fatalf("%+v", g)
	}

	// Three days on, with the server off in between.
	k.At(3, 12, 0)
	k.Ok(k.UpdateGoal(k.Act(), goal, nil, p(2), nil, nil))
	if g := find(); g.Done != 0 || g.Target != 2 || g.PeriodStart != k.Date(3) {
		t.Fatalf("%+v", g)
	}
	hist, err := k.GoalHistory(k.Ctx, goal, 10)
	k.Ok(err)
	if len(hist) != 4 || hist[0].Status != "met" || hist[1].Status != "missed" || hist[0].PeriodStart != k.Date(0) {
		t.Fatalf("%+v", hist)
	}
	k.Ok(k.Archive(k.Act(), goal))
	if gs, _ := k.Goals(k.Ctx); len(gs) != 0 {
		t.Fatalf("archived goal still open: %+v", gs)
	}
}

func TestBurndownShowsScopeGrowing(t *testing.T) {
	k := testkit.New(t)
	proj, err := k.CreateObject(k.Act(), "project", "Launch", nil, ws.Placement{})
	k.Ok(err)
	add := func(title string) string {
		x, err := k.CreateTask(k.Act(), ws.TaskInput{Title: &title}, ws.Placement{ParentID: &proj.ID})
		k.Ok(err)
		return x.ID
	}
	a := add("one")
	add("two")
	_, err = k.CreateTask(k.Act(), ws.TaskInput{Title: p("elsewhere")}, ws.Placement{})
	k.Ok(err)
	_, err = k.UpdateTask(k.Act(), a, ws.TaskInput{Status: p("done")})
	k.Ok(err)
	b := add("three")
	_, err = k.UpdateTask(k.Act(), b, ws.TaskInput{Status: p("dropped")})
	k.Ok(err)
	days, err := k.Burndown(k.Ctx, proj.ID, k.Date(-1), k.Date(0), "tasks")
	k.Ok(err)
	if days[0].Total != 0 || days[1] != (ws.BurnDay{Date: k.Date(0), Total: 2, Done: 1, Remaining: 1}) {
		t.Fatalf("%+v", days)
	}
	got, _ := k.St.GetTask(k.Ctx, a)
	if got.CompletedAt == nil {
		t.Fatal("done without a completion time")
	}
}

func TestEventsRepeatMoveAndSkip(t *testing.T) {
	k := testkit.NewIn(t, "America/Toronto")
	// Weekly across the March clock change: 09:00 stays 09:00.
	e, err := k.CreateEvent(k.Act(), ws.EventInput{Title: p("Standup"), Start: p("2027-03-01T09:00"), End: p("2027-03-01T09:30"), RRule: p("FREQ=WEEKLY")})
	k.Ok(err)
	list := func(from, to string) []string {
		evs, err := k.Events(k.Ctx, from, to)
		k.Ok(err)
		out := []string{}
		for _, i := range evs {
			at, _ := domain.ParseTime(i.StartsAt)
			out = append(out, i.Title+" "+at.In(k.TZ).Format("01-02 15:04"))
		}
		return out
	}
	want := []string{"Standup 03-01 09:00", "Standup 03-08 09:00", "Standup 03-15 09:00", "Standup 03-22 09:00"}
	if got := list("2027-03-01", "2027-03-28"); !slices.Equal(got, want) {
		t.Fatalf("%v", got)
	}
	_, err = k.UpdateEvent(k.Act(), e.ID, "2027-03-08T14:00:00Z", ws.EventInput{Title: p("Late standup"), Start: p("2027-03-09T11:00")})
	k.Ok(err)
	k.Ok(k.DeleteEvent(k.Act(), e.ID, "2027-03-15T13:00:00Z"))
	want = []string{"Standup 03-01 09:00", "Late standup 03-09 11:00", "Standup 03-22 09:00"}
	if got := list("2027-03-01", "2027-03-28"); !slices.Equal(got, want) {
		t.Fatalf("%v", got)
	}

	_, err = k.CreateEvent(k.Act(), ws.EventInput{Title: p("Trip"), Start: p("2027-05-04"), End: p("2027-05-06"), AllDay: p(true)})
	k.Ok(err)
	for day, n := range map[string]int{"2027-05-02": 0, "2027-05-04": 1, "2027-05-06": 1, "2027-05-07": 0} {
		if got := list(day, day); len(got) != n {
			t.Fatalf("%s: %v", day, got)
		}
	}
	_, err = k.CreateEvent(k.Act(), ws.EventInput{Title: p("Backwards"), Start: p("2027-05-03T10:00"), End: p("2027-05-03T09:00")})
	invalid(t, err, "event_order")
}

func TestImportIsRepeatable(t *testing.T) {
	k := testkit.New(t)
	k.At(0, 12, 0)
	sheet := "Date,Morning stretch,Night stretch,Weight\n" +
		k.Date(-3) + ",x,,181.5\n" + k.Date(-2) + ",1,0,181\n" + k.Date(-1) + ",TRUE,yes,\nnonsense,x,x,1\n" + k.Date(5) + ",x,x,1\n"
	res, err := k.Import(k.Act(), ws.ImportInput{CSV: sheet})
	k.Ok(err)
	if len(res.Columns) != 3 || res.Rows != 3 || len(res.Bad) != 1 || res.Imported {
		t.Fatalf("%+v", res)
	}
	if c := res.Columns[1]; c.Done != 1 || c.Missed != 1 || c.Blank != 1 || c.Kind != "habit" {
		t.Fatalf("%+v", c)
	}
	if res.Columns[2].Kind != "tracker" {
		t.Fatal("a column of weights is not a habit")
	}
	if hs, _ := k.Habits(k.Ctx); len(hs) != 0 {
		t.Fatal("a preview wrote something")
	}
	for i, want := range []int{3, 0} {
		res, err = k.Import(k.Act(), ws.ImportInput{CSV: sheet, Commit: true})
		k.Ok(err)
		if res.Columns[0].Added != want {
			t.Fatalf("run %d added %d", i, res.Columns[0].Added)
		}
	}
	hs, _ := k.Habits(k.Ctx)
	if len(hs) != 2 {
		t.Fatalf("%d habits", len(hs))
	}
	// Sideways, tab separated, as pasted from a sheet with dates across the top.
	wide := "Habit\t" + k.Date(-6) + "\t" + k.Date(-5) + "\t" + k.Date(-4) + "\nMorning stretch\tx\t\tx\n"
	res, err = k.Import(k.Act(), ws.ImportInput{CSV: wide, Commit: true})
	k.Ok(err)
	if res.Columns[0].Added != 2 || res.Columns[0].Matched != "Morning stretch" {
		t.Fatalf("%+v", res.Columns[0])
	}
}

func TestLateNightBelongsToYesterday(t *testing.T) {
	k := testkit.New(t)
	k.At(1, 0, 40)
	if d, _ := k.Today(k.Ctx); d != k.Date(0) {
		t.Fatalf("at 00:40 today is %s", d)
	}
	k.At(1, 4, 1)
	if d, _ := k.Today(k.Ctx); d != k.Date(1) {
		t.Fatalf("at 04:01 today is %s", d)
	}
}

func TestStarterStateSearchReview(t *testing.T) {
	k := testkit.New(t)
	k.At(0, 12, 0)
	k.Ok(k.EnsureHome(k.Ctx))
	k.Ok(k.EnsureHome(k.Ctx))
	k.Ok(k.Starter(k.Act()))
	st, err := k.State(k.Ctx)
	k.Ok(err)
	if len(st.Habits) != 3 || len(st.Goals) != 1 || !st.Settings.Onboarded {
		t.Fatalf("%d habits %d goals", len(st.Habits), len(st.Goals))
	}
	if n := len(slices.DeleteFunc(slices.Clone(st.Objects), func(o store.Object) bool { return o.Title != "Inbox" })); n != 1 {
		t.Fatalf("%d inboxes", n)
	}
	task, err := k.CreateTask(k.Act(), ws.TaskInput{Title: p("Call the bank")}, ws.Placement{})
	k.Ok(err)
	if task.ParentID == nil {
		t.Fatal("a task with no place should land in the Inbox")
	}
	_, err = k.CreateNote(k.Act(), "Ideas", "try a *standing* desk", ws.Placement{})
	k.Ok(err)
	hits, err := k.Search(k.Ctx, "desk standing", 10)
	k.Ok(err)
	if len(hits) != 1 || hits[0].Title != "Ideas" {
		t.Fatalf("%+v", hits)
	}
	_, err = k.AppendJournal(k.Ctx, k.Date(0), "first")
	k.Ok(err)
	n, err := k.AppendJournal(k.Ctx, k.Date(0), "second")
	k.Ok(err)
	if n.Body != "first\nsecond" {
		t.Fatalf("%q", n.Body)
	}
	r, err := k.Review(k.Ctx, k.Date(-6), k.Date(0))
	k.Ok(err)
	if len(r.Habits) != 3 {
		t.Fatalf("%+v", r)
	}
	_, err = k.SaveSettings(k.Ctx, json.RawMessage(`{"evening_at":"9pm"}`))
	invalid(t, err, "settings_time")
	dump, err := k.St.Export(k.Ctx)
	k.Ok(err)
	if len(dump["objects"]) == 0 || strings.Contains(strings.Join(keys(dump), ","), "oauth") {
		t.Fatal("export is wrong")
	}
}

func keys[V any](m map[string]V) (out []string) {
	for k := range m {
		out = append(out, k)
	}
	return
}
