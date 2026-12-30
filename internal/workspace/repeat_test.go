package workspace_test

import (
	"slices"
	"testing"
	"time"

	"github.com/aidenpaleczny/navi/internal/domain"
	"github.com/aidenpaleczny/navi/internal/store"
	"github.com/aidenpaleczny/navi/internal/testkit"
	ws "github.com/aidenpaleczny/navi/internal/workspace"
)

func on(k *testkit.Kit, date string, h int) {
	t, err := time.ParseInLocation("2006-01-02", date, k.TZ)
	k.Ok(err)
	at := time.Date(t.Year(), t.Month(), t.Day(), h, 0, 0, 0, k.TZ)
	k.Now = func() time.Time { return at }
}

func openTasks(k *testkit.Kit) []store.Task {
	st, err := k.State(k.Ctx)
	k.Ok(err)
	return slices.DeleteFunc(st.Tasks, func(t store.Task) bool { return !t.Open() })
}

func set(k *testkit.Kit, id, status string) {
	_, err := k.UpdateTask(k.Act(), id, ws.TaskInput{Status: &status})
	k.Ok(err)
}

// Timesheets, due every Friday: any day that week counts, the next one shows on
// Monday, and a missed week is one overdue task, not a pile.
func TestAWeeklyTaskComesBackWhenItsWeekStarts(t *testing.T) {
	k := testkit.New(t)
	on(k, "2026-12-30", 10) // a Wednesday
	first, err := k.CaptureTask(k.Act(), "timesheets every friday", "")
	k.Ok(err)
	if *first.DueOn != "2027-01-01" || first.Repeat != "FREQ=WEEKLY;BYDAY=FR" {
		t.Fatalf("%+v", first)
	}
	set(k, first.ID, "done")
	if got := openTasks(k); len(got) != 0 {
		t.Fatalf("next week's shows already: %+v", got)
	}
	on(k, "2027-01-04", 10)
	got := openTasks(k)
	if len(got) != 1 || *got[0].DueOn != "2027-01-08" {
		t.Fatalf("%+v", got)
	}
	on(k, "2027-01-19", 10) // two Fridays missed
	if got = openTasks(k); len(got) != 1 || *got[0].DueOn != "2027-01-08" {
		t.Fatalf("%+v", got)
	}
	set(k, got[0].ID, "done")
	if got = openTasks(k); len(got) != 1 || *got[0].DueOn != "2027-01-22" {
		t.Fatalf("this week's is still owed: %+v", got)
	}

	// A slip is put right without leaving two.
	set(k, got[0].ID, "done")
	set(k, got[0].ID, "todo")
	on(k, "2027-02-01", 10)
	if again := openTasks(k); len(again) != 1 || again[0].ID != got[0].ID {
		t.Fatalf("%+v", again)
	}
	set(k, got[0].ID, "done")
	k.Ok(k.Undo(k.Ctx, ""))
	if again := openTasks(k); len(again) != 1 || again[0].ID != got[0].ID {
		t.Fatalf("after undo: %+v", again)
	}
	// Archiving it ends the repeat.
	k.Ok(k.Archive(k.Act(), got[0].ID))
	on(k, "2027-06-01", 10)
	if again := openTasks(k); len(again) != 0 {
		t.Fatalf("%+v", again)
	}
}

func TestTheNextTaskCarriesWhatMatters(t *testing.T) {
	k := testkit.New(t)
	on(k, "2027-01-31", 10)
	title, notes, at, due, rule, est := "Pay rent", "Account ends 4", "18:00", "2027-01-31", "FREQ=MONTHLY", 10
	rules := []string{"m:0", "d:0:09:00", "at:2027-01-30T08:00"}
	a, err := k.CreateTask(k.Act(), ws.TaskInput{Title: &title, Notes: &notes, DueOn: &due, DueTime: &at, Repeat: &rule, EstimateMinutes: &est, Reminders: &rules}, ws.Placement{})
	k.Ok(err)
	want := []string{"2027-02-28", "2027-03-31"}
	for _, d := range want {
		set(k, a.ID, "done")
		on(k, d, 9)
		got := openTasks(k)
		if len(got) != 1 {
			t.Fatalf("%s: %+v", d, got)
		}
		a = got[0]
		if *a.DueOn != d || a.Notes != notes || *a.DueTime != at || *a.EstimateMinutes != est || !slices.Equal(a.Reminders, []string{"m:0", "d:0:09:00"}) {
			t.Fatalf("%+v", a)
		}
	}
}

func TestADailyTaskDoneLateIsNotOwedTwice(t *testing.T) {
	k := testkit.New(t)
	on(k, "2027-01-10", 10)
	a, err := k.CaptureTask(k.Act(), "water plants every day", "")
	k.Ok(err)
	on(k, "2027-01-13", 10)
	set(k, a.ID, "done")
	if got := openTasks(k); len(got) != 0 {
		t.Fatalf("%+v", got)
	}
	on(k, "2027-01-14", 10)
	if got := openTasks(k); len(got) != 1 || *got[0].DueOn != "2027-01-14" {
		t.Fatalf("%+v", got)
	}
}

func TestATimeBringsAReminderAndTakesItAway(t *testing.T) {
	k := testkit.New(t)
	title, due, at, none := "Call", k.Date(1), "14:00", ""
	a, err := k.CreateTask(k.Act(), ws.TaskInput{Title: &title, DueOn: &due}, ws.Placement{})
	k.Ok(err)
	if len(a.Reminders) != 0 {
		t.Fatalf("%v", a.Reminders)
	}
	a, err = k.UpdateTask(k.Act(), a.ID, ws.TaskInput{DueTime: &at})
	k.Ok(err)
	if !slices.Equal(a.Reminders, []string{"m:0"}) {
		t.Fatalf("%v", a.Reminders)
	}
	both := []string{"m:0", "d:1:17:00"}
	_, err = k.UpdateTask(k.Act(), a.ID, ws.TaskInput{Reminders: &both})
	k.Ok(err)
	a, err = k.UpdateTask(k.Act(), a.ID, ws.TaskInput{DueTime: &none})
	k.Ok(err)
	if !slices.Equal(a.Reminders, []string{"d:1:17:00"}) {
		t.Fatalf("%v", a.Reminders)
	}
	bad := []string{"tomorrow"}
	if _, err = k.UpdateTask(k.Act(), a.ID, ws.TaskInput{Reminders: &bad}); err == nil {
		t.Fatal("nonsense was accepted")
	}
}

func TestAHabitCanBecomeARepeatingTask(t *testing.T) {
	k := testkit.New(t)
	title := "Complete timesheets"
	id, err := k.CreateHabit(k.Act(), ws.HabitInput{Title: &title, Schedule: []byte(`{"kind":"fixed","rrule":"FREQ=WEEKLY;BYDAY=FR","at":"16:00"}`),
		Steps: &[]store.Step{{Title: "Job A"}, {Title: "Job B"}}}, ws.Placement{})
	k.Ok(err)
	a, err := k.HabitToTask(k.Act(), id)
	k.Ok(err)
	if a.Title != title || a.Repeat != "FREQ=WEEKLY;BYDAY=FR" || a.Notes != "- [ ] Job A\n- [ ] Job B" || !slices.Equal(a.Reminders, []string{"d:0:16:00"}) {
		t.Fatalf("%+v", a)
	}
	st, err := k.State(k.Ctx)
	k.Ok(err)
	if len(st.Habits) != 0 {
		t.Fatalf("the habit is still there: %+v", st.Habits)
	}
	k.Ok(k.Undo(k.Ctx, ""))
	st, err = k.State(k.Ctx)
	k.Ok(err)
	if len(st.Habits) != 1 || len(st.Tasks) != 0 {
		t.Fatalf("undo left %d habits and %d tasks", len(st.Habits), len(st.Tasks))
	}
}

func TestRepeatsAndRemindersInWords(t *testing.T) {
	for rule, want := range map[string]string{
		"FREQ=WEEKLY;BYDAY=FR": "every Friday", "FREQ=WEEKLY;BYDAY=MO,TU,WE,TH,FR": "every weekday", "FREQ=DAILY": "every day",
		"FREQ=WEEKLY;INTERVAL=2;BYDAY=MO": "every 2 weeks on Monday", "FREQ=MONTHLY;BYMONTHDAY=31": "every month on the 31st",
		"FREQ=YEARLY;BYMONTH=1;BYMONTHDAY=5": "every year on Jan 5",
	} {
		if got := domain.DescribeRepeat(rule); got != want {
			t.Errorf("%s: %q, want %q", rule, got, want)
		}
	}
	for rule, want := range map[string]string{"m:0": "at the time", "m:90": "90 minutes before", "m:60": "1 hour before", "d:0:09:00": "that day at 9:00am", "at:2026-01-31T09:00": "Sat, Jan 31 at 9:00am"} {
		if got := domain.DescribeReminder(rule); got != want {
			t.Errorf("%s: %q, want %q", rule, got, want)
		}
	}
}
