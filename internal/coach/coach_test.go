package coach_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/aidenpaleczny/navi/internal/coach"
	"github.com/aidenpaleczny/navi/internal/domain"
	"github.com/aidenpaleczny/navi/internal/store"
	"github.com/aidenpaleczny/navi/internal/testkit"
	"github.com/aidenpaleczny/navi/internal/transport"
	ws "github.com/aidenpaleczny/navi/internal/workspace"
)

type phone struct {
	got  []transport.Outbound
	fail bool
}

func (p *phone) Name() string { return "fake" }
func (p *phone) Capabilities() transport.Capabilities {
	return transport.Capabilities{SupportsActions: true, MaxBodyLength: 4096}
}
func (p *phone) Send(_ context.Context, m transport.Outbound) (string, error) {
	if p.fail {
		return "", errors.New("no signal")
	}
	for _, row := range m.Buttons {
		for _, b := range row {
			if len(b.Data) > 64 {
				return "", fmt.Errorf("button %q is over Telegram's limit", b.Data)
			}
		}
	}
	p.got = append(p.got, m)
	return "1", nil
}

// take returns what arrived since the last look.
func (p *phone) take() string {
	var out []string
	for _, m := range p.got {
		out = append(out, m.Body)
	}
	p.got = nil
	return strings.Join(out, "\n---\n")
}

func setup(t *testing.T) (*testkit.Kit, *coach.Coach, *phone) {
	k := testkit.New(t)
	ph := &phone{}
	return k, coach.New(k.Service, ph, k.Log, coach.Options{}), ph
}

func button(rows [][]transport.Button, label string) string {
	for _, r := range rows {
		for _, b := range r {
			if strings.Contains(b.Label, label) {
				return b.Data
			}
		}
	}
	return "missing:" + label
}

func status(k *testkit.Kit, id string, offset int) string {
	days, err := k.HabitDays(k.Ctx, k.Date(offset), k.Date(offset))
	k.Ok(err)
	for _, d := range days {
		if d.ItemID == id {
			return d.Status
		}
	}
	return ""
}

func TestEveningIsOneListOfTaps(t *testing.T) {
	k, c, ph := setup(t)
	stretch, read := k.Habit("Stretch", "08:00", nil), k.Habit("Read", "09:00", nil)
	for _, id := range []string{stretch, read} { // the times may already be past today
		if _, err := k.OpenDay(k.Ctx, id, k.Date(1)); err == nil {
			t.Fatal("a future day was opened")
		}
	}
	k.At(1, 21, 5)
	k.Ok(c.Tick(k.Ctx))
	if len(ph.got) != 1 || !strings.Contains(ph.got[0].Body, "No reply needed") {
		t.Fatalf("%q", ph.take())
	}
	msg := ph.got[0]
	k.Ok(c.Tick(k.Ctx))
	if len(ph.got) != 1 {
		t.Fatal("sent twice")
	}

	r := c.Button(k.Ctx, button(msg.Buttons, "Stretch"))
	if status(k, stretch, 1) != "completed" || button(r.Buttons, "✅ Stretch") == "missing:✅ Stretch" {
		t.Fatalf("%+v", r)
	}
	r = c.Button(k.Ctx, button(r.Buttons, "Stretch"))
	if status(k, stretch, 1) != "open" {
		t.Fatal("a second tap should take it back")
	}
	c.Button(k.Ctx, button(r.Buttons, "Stretch"))

	// Never answered. The day closes by itself and nobody is asked again.
	k.At(2, 4, 5)
	ph.got = nil
	k.Ok(c.Tick(k.Ctx))
	if status(k, stretch, 1) != "completed" || status(k, read, 1) != "missed" || len(ph.got) != 0 {
		t.Fatalf("%s %s %q", status(k, stretch, 1), status(k, read, 1), ph.take())
	}
	// The old message still works the next day.
	c.Button(k.Ctx, button(msg.Buttons, "Read"))
	if status(k, read, 1) != "completed" {
		t.Fatal("yesterday could not be corrected from the old list")
	}
}

func TestSilenceCanMeanDone(t *testing.T) {
	k, c, _ := setup(t)
	id := k.Habit("Brush teeth", "08:00", &ws.HabitAttrs{Assume: "done"})
	k.At(2, 5, 0)
	k.Ok(c.Tick(k.Ctx))
	if status(k, id, 1) != "completed" {
		t.Fatal(status(k, id, 1))
	}
}

func TestAllAndNothingElse(t *testing.T) {
	k, c, ph := setup(t)
	a, b := k.Habit("A", "08:00", nil), k.Habit("B", "09:00", nil)
	k.At(1, 21, 5)
	k.Ok(c.Tick(k.Ctx))
	msg := ph.got[0]
	c.Button(k.Ctx, button(msg.Buttons, "A"))
	r := c.Button(k.Ctx, button(msg.Buttons, "Nothing else"))
	if !strings.Contains(r.Body, "1 of 2") || status(k, b, 1) != "missed" {
		t.Fatalf("%+v", r)
	}
	r = c.Button(k.Ctx, button(r.Buttons, "Change"))
	c.Button(k.Ctx, button(r.Buttons, "B"))
	if status(k, a, 1) != "completed" || status(k, b, 1) != "completed" {
		t.Fatal("not both")
	}
	// Tomorrow, one tap for the lot.
	k.At(2, 21, 5)
	ph.got = nil
	k.Ok(c.Tick(k.Ctx))
	c.Button(k.Ctx, button(ph.got[0].Buttons, "All of it"))
	if status(k, a, 2) != "completed" || status(k, b, 2) != "completed" {
		t.Fatal("all of it was not all of it")
	}
}

func TestMorningPlanAndTaskReminder(t *testing.T) {
	k, c, ph := setup(t)
	k.Habit("Stretch", "08:15", nil)
	title, due, at, start := "Pay rent", k.Date(1), "14:00", k.Date(1)+"T10:00"
	_, err := k.CreateTask(k.Act(), ws.TaskInput{Title: &title, DueOn: &due, DueTime: &at}, ws.Placement{})
	k.Ok(err)
	dentist, thirty := "Dentist", []string{"m:30"}
	_, err = k.CreateEvent(k.Act(), ws.EventInput{Title: &dentist, Start: &start, Reminders: &thirty})
	k.Ok(err)

	k.At(1, 8, 1)
	k.Ok(c.Tick(k.Ctx))
	if got := ph.take(); !strings.Contains(got, "10:00am  Dentist") || !strings.Contains(got, "Pay rent") || !strings.Contains(got, "Stretch") {
		t.Fatalf("%q", got)
	}
	k.At(1, 9, 31)
	k.Ok(c.Tick(k.Ctx))
	if got := ph.take(); got != "Dentist, 10:00am" {
		t.Fatalf("%q", got)
	}
	k.At(1, 14, 0)
	k.Ok(c.Tick(k.Ctx))
	if len(ph.got) != 1 || ph.got[0].Body != "Pay rent" {
		t.Fatalf("%q", ph.take())
	}
	c.Button(k.Ctx, button(ph.got[0].Buttons, "In an hour"))
	ph.got = nil
	k.At(1, 15, 1)
	k.Ok(c.Tick(k.Ctx))
	if got := ph.take(); got != "Pay rent\nDue today at 2:00pm" {
		t.Fatalf("the reminder did not come back: %q", got)
	}
}

func TestAFailedSendIsTriedAgain(t *testing.T) {
	k, c, ph := setup(t)
	k.Habit("Stretch", "08:15", nil)
	k.At(1, 8, 1)
	ph.fail = true
	if c.Tick(k.Ctx) == nil {
		t.Fatal("the failure was swallowed")
	}
	ph.fail = false
	k.Ok(c.Tick(k.Ctx))
	if len(ph.got) != 1 {
		t.Fatalf("%d messages", len(ph.got))
	}
}

// notify stands in for the scheduler having sent the reminder.
func notify(k *testkit.Kit, id string, offset int, at time.Time) {
	days, err := k.HabitDays(k.Ctx, k.Date(offset), k.Date(offset))
	k.Ok(err)
	for _, d := range days {
		if d.ItemID == id {
			_, _, err := k.St.ClaimDue(k.Ctx, at.Add(time.Second), at.Add(-time.Minute), 10)
			k.Ok(err)
			return
		}
	}
	k.T.Fatal("nothing to notify")
}

func TestFollowUpsBackOffWhenIgnored(t *testing.T) {
	k, c, ph := setup(t)
	id := k.Habit("Stretch", "10:00", &ws.HabitAttrs{Nag: "firm", Tiny: "one minute", Why: "my back"})
	_, err := k.SaveSettings(k.Ctx, json.RawMessage(`{"morning_plan":false,"evening":false,"weekly_review":false,"comebacks":false}`))
	k.Ok(err)
	run := func(day int) string {
		k.Touched(k.At(day, 10, 0))
		notify(k, id, day, k.Now())
		for _, m := range []int{10, 50, 125, 250} {
			k.At(day, 10+m/60, m%60)
			k.Ok(c.Tick(k.Ctx))
		}
		return ph.take()
	}
	first := run(1)
	if strings.Count(first, "still open") != 3 || !strings.Contains(first, "One minute counts") || !strings.Contains(first, "my back") {
		t.Fatalf("%q", first)
	}
	run(2)
	run(3)
	if got := run(4); got != "" {
		t.Fatalf("ignored three days running and still chasing: %q", got)
	}
}

func TestComebackShrinksTheAsk(t *testing.T) {
	k, c, ph := setup(t)
	id := k.Habit("Stretch", "08:00", &ws.HabitAttrs{Tiny: "one minute"})
	_, err := k.SaveSettings(k.Ctx, json.RawMessage(`{"morning_plan":false}`))
	k.Ok(err)
	k.At(0, 12, 45)
	for i := 1; i <= 3; i++ {
		k.Ok(k.SetHabitDay(k.Act(), id, k.Date(-i), "missed"))
	}
	k.Ok(c.Tick(k.Ctx))
	if len(ph.got) != 1 || !strings.Contains(ph.got[0].Body, "slipped 3 times") {
		t.Fatalf("%q", ph.take())
	}
	msg := ph.got[0]
	k.Ok(c.Tick(k.Ctx))
	if len(ph.got) != 1 {
		t.Fatal("said twice")
	}
	c.Button(k.Ctx, button(msg.Buttons, "3× a week"))
	hs, _ := k.Habits(k.Ctx)
	if hs[0].ScheduleText != "3× a week" {
		t.Fatal(hs[0].ScheduleText)
	}
	c.Button(k.Ctx, button(msg.Buttons, "Just did it"))
	if status(k, id, 0) != "completed" {
		t.Fatal("not done")
	}
}

func TestTimeCheckinFillsTheGap(t *testing.T) {
	k, c, ph := setup(t)
	_, err := k.SaveSettings(k.Ctx, json.RawMessage(`{"morning_plan":false,"weekly_review":false}`))
	k.Ok(err)
	k.At(0, 14, 0)
	k.Ok(c.Tick(k.Ctx))
	if got := ph.take(); got != "" {
		t.Fatalf("asked someone who has never logged time: %q", got)
	}
	a, b, note := k.Date(0)+"T09:00", k.Date(0)+"T10:00", "mail"
	_, err = k.PutTime(k.Act(), "", ws.TimeInput{StartedAt: &a, EndedAt: &b, Note: &note})
	k.Ok(err)
	k.Ok(c.Tick(k.Ctx))
	if len(ph.got) != 1 || !strings.HasPrefix(ph.got[0].Body, "4h since 10:00am") {
		t.Fatalf("%q", ph.take())
	}
	r := c.Button(k.Ctx, button(ph.got[0].Buttons, "Deep work"))
	if r.Body != "Logged 4h as Deep work." {
		t.Fatalf("%+v", r)
	}

	// With something in the calendar, the plan is one tap away.
	ph.take()
	title, x, y := "Job", k.Date(0)+"T14:00", k.Date(0)+"T17:00"
	_, err = k.CreateEvent(k.Ctx, ws.EventInput{Title: &title, Start: &x, End: &y})
	k.Ok(err)
	k.At(0, 18, 0)
	k.Ok(c.Tick(k.Ctx))
	if len(ph.got) != 1 || !strings.Contains(ph.got[0].Body, "Your calendar had Job.") {
		t.Fatalf("%q", ph.take())
	}
	if r = c.Button(k.Ctx, button(ph.got[0].Buttons, "Went as planned")); r.Body != "Logged 3h from your calendar." {
		t.Fatalf("%+v", r)
	}
}

func TestForgottenTimer(t *testing.T) {
	k, c, ph := setup(t)
	k.At(0, 9, 0)
	note := "Writing"
	_, err := k.StartTimer(k.Act(), ws.TimeInput{Note: &note})
	k.Ok(err)
	_, err = k.SaveSettings(k.Ctx, json.RawMessage(`{"morning_plan":false,"weekly_review":false}`))
	k.Ok(err)
	k.At(0, 13, 30)
	k.Ok(c.Tick(k.Ctx))
	if len(ph.got) != 1 || !strings.Contains(ph.got[0].Body, "Writing has run 4h 30m") {
		t.Fatalf("%q", ph.take())
	}
	c.Button(k.Ctx, button(ph.got[0].Buttons, "2h ago"))
	last, _, err := k.St.LastTimeEnd(k.Ctx)
	k.Ok(err)
	if last.In(k.TZ).Format("15:04") != "11:30" {
		t.Fatal(last)
	}
}

func TestQuietAfterSilence(t *testing.T) {
	k, c, ph := setup(t)
	k.Habit("Stretch", "08:00", nil)
	k.At(4, 13, 0)
	k.Touched(k.Now().AddDate(0, 0, -3))
	k.Ok(c.Tick(k.Ctx))
	got := ph.take()
	if !strings.Contains(got, "No catching up needed") || strings.Contains(got, "slipped") {
		t.Fatalf("%q", got)
	}
	// Vacation says nothing at all, and nothing is missed.
	r := c.Button(k.Ctx, "w1:q:week")
	if !strings.Contains(r.Body, "paused") {
		t.Fatalf("%+v", r)
	}
}

func TestTypedMessages(t *testing.T) {
	k, c, _ := setup(t)
	k.At(0, 12, 0)
	k.Ok(k.EnsureHome(k.Ctx))
	id := k.Habit("Morning stretch", "08:00", nil)
	ask := func(text string) transport.Outbound {
		m, ok := c.Text(k.Ctx, text)
		if !ok {
			t.Fatalf("%q was not taken", text)
		}
		return m
	}
	if m := ask("did stretch"); m.Body != "Morning stretch: done." || status(k, id, 0) != "completed" {
		t.Fatalf("%+v", m)
	}
	m := ask("Email the landlord\nabout the boiler")
	if m.Body != "In your Inbox: Email the landlord" {
		t.Fatalf("%+v", m)
	}
	c.Button(k.Ctx, button(m.Buttons, "Tomorrow"))
	tasks, _ := k.St.ListTasks(k.Ctx)
	if len(tasks) != 1 || *tasks[0].FocusOn != k.Date(1) || tasks[0].Notes != "about the boiler" {
		t.Fatalf("%+v", tasks)
	}
	m = ask("call the bank tomorrow 2pm")
	if m.Body != "In your Inbox: Call the bank\nI will remind you tomorrow at 2:00pm." {
		t.Fatalf("%+v", m)
	}
	if m = ask("Renew passport in 2 weeks #nowhere"); !strings.HasPrefix(m.Body, "In your Inbox: Renew passport #nowhere\nDue ") {
		t.Fatalf("%+v", m)
	}
	c.Button(k.Ctx, button(m.Buttons, "No date"))
	tasks, _ = k.St.ListTasks(k.Ctx)
	if i := slices.IndexFunc(tasks, func(t store.Task) bool { return t.Title == "Call the bank" }); i < 0 || *tasks[i].DueOn != k.Date(1) || *tasks[i].DueTime != "14:00" {
		t.Fatalf("%+v", tasks)
	}
	if i := slices.IndexFunc(tasks, func(t store.Task) bool { return strings.HasPrefix(t.Title, "Renew") }); i < 0 || tasks[i].DueOn != nil {
		t.Fatalf("%+v", tasks)
	}
	ask("/start deep work")
	if run, err := k.St.RunningTimer(k.Ctx); err != nil || run.CategoryID == nil {
		t.Fatal(err)
	}
	ask("/stop")
	ask("/note slept badly")
	n, err := k.Journal(k.Ctx, k.Date(0), false)
	k.Ok(err)
	if n.Body != "slept badly" {
		t.Fatal(n.Body)
	}
	for _, q := range []string{"/today", "/plan", "/week", "/help", "/start", "/nonsense", "/did nothing like this", "/pause 2", "/resume"} {
		if m := ask(q); m.Body == "" {
			t.Fatalf("%s said nothing", q)
		}
	}
	if r := c.Button(k.Ctx, "w1:t:"+domain.NewID()+":260101"); r.Toast != "That is no longer there." {
		t.Fatalf("%+v", r)
	}
	for _, junk := range []string{"", "x", "w1:t", "w1:g:a:b:c", "w1:l:zz", "w1:?:?"} {
		if r := c.Button(k.Ctx, junk); r.Toast == "" {
			t.Fatalf("%q: %+v", junk, r)
		}
	}
	withChat := coach.New(k.Service, &phone{}, k.Log, coach.Options{Chat: true})
	if _, ok := withChat.Text(k.Ctx, "hello"); ok {
		t.Fatal("free text belongs to the chat model when there is one")
	}
}

func TestSeveralRemindersEachComeOnce(t *testing.T) {
	k, c, ph := setup(t)
	title, due := "Submit form", k.Date(1)
	rules := []string{"d:1:17:00", "d:0:09:30"}
	_, err := k.CreateTask(k.Act(), ws.TaskInput{Title: &title, DueOn: &due, Reminders: &rules}, ws.Placement{})
	k.Ok(err)
	flight, start, both := "Flight", k.Date(1)+"T15:00", []string{"m:180", "m:60"}
	_, err = k.CreateEvent(k.Act(), ws.EventInput{Title: &flight, Start: &start, Reminders: &both})
	k.Ok(err)
	for _, step := range []struct {
		day, h, m int
		want      string
	}{
		{0, 17, 1, "Submit form\nDue tomorrow"}, {0, 17, 2, ""},
		{1, 9, 31, "Submit form\nDue today"}, {1, 9, 32, ""},
		{1, 12, 1, "Flight, 3:00pm"}, {1, 13, 0, ""}, {1, 14, 1, "Flight, 3:00pm"}, {1, 15, 1, ""},
	} {
		k.At(step.day, step.h, step.m)
		ph.got = nil
		k.Ok(c.Tick(k.Ctx))
		got := ""
		for _, m := range ph.got {
			if strings.HasPrefix(m.Body, "Submit form") || strings.HasPrefix(m.Body, "Flight") {
				got = m.Body
			}
		}
		if got != step.want {
			t.Fatalf("day %d %02d:%02d said %q, want %q", step.day, step.h, step.m, got, step.want)
		}
	}
}
