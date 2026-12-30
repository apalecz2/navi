// Package coach decides what to say, when, and when to stop. It works on two
// rules. Nothing it sends needs a typed answer: every message can be settled
// with a tap, or ignored. And being ignored makes it quieter, never louder.
//
// There is no model in here. Everything it says is computed.
package coach

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"time"

	"github.com/aidenpaleczny/navi/internal/domain"
	"github.com/aidenpaleczny/navi/internal/store"
	"github.com/aidenpaleczny/navi/internal/supervisor"
	"github.com/aidenpaleczny/navi/internal/transport"
	"github.com/aidenpaleczny/navi/internal/workspace"
)

// Name is the loop's name in /healthz.
const Name = "coach"

// Notifier delivers a message.
type Notifier interface {
	Name() string
	Capabilities() transport.Capabilities
	Send(ctx context.Context, msg transport.Outbound) (string, error)
}

// Coach is the loop. It also answers its own buttons and typed commands, which
// is in console.go.
type Coach struct {
	ws     *workspace.Service
	st     *store.Store
	out    Notifier
	log    *slog.Logger
	url    string // public address, "" when unknown
	legacy bool   // the AI companion owns mornings, evenings and day close
	chat   bool   // a chat model takes free text
}

// Options are the choices main makes.
type Options struct {
	PublicURL string
	Companion bool
	Chat      bool
}

// New returns a Coach.
func New(ws *workspace.Service, out Notifier, log *slog.Logger, o Options) *Coach {
	return &Coach{ws: ws, st: ws.Store(), out: out, log: log, url: strings.TrimRight(o.PublicURL, "/"), legacy: o.Companion, chat: o.Chat}
}

// Loop is the coach as a supervised loop.
func (c *Coach) Loop() supervisor.Loop {
	return supervisor.Loop{Name: Name, Interval: 30 * time.Second, Tick: c.Tick}
}

// day is what one tick knows.
type day struct {
	set   workspace.Settings
	now   time.Time
	local time.Time
	today string
	loc   *time.Location
	sent  []store.Nudge // last 15 days
	away  int           // whole days since the owner last touched anything
}

const spoken = domain.SpokenClock

func (d day) hm() string { return d.local.Format("15:04") }

// quiet reports whether this is no time to volunteer anything.
func (d day) quiet() bool {
	hm := d.hm()
	if d.set.QuietFrom <= d.set.QuietTo {
		return hm >= d.set.QuietFrom && hm < d.set.QuietTo
	}
	return hm >= d.set.QuietFrom || hm < d.set.QuietTo
}

// within reports whether a daily moment arrived in the last few hours. The
// window is what keeps a restart at noon from sending the morning's plan late
// at night, while still sending it after a short outage.
func (d day) within(at string, window time.Duration) bool {
	t, err := time.Parse("15:04", at)
	if err != nil {
		return false
	}
	base, _ := time.ParseInLocation(domain.DateLayout, d.today, d.loc)
	when := time.Date(base.Year(), base.Month(), base.Day(), t.Hour(), t.Minute(), 0, 0, d.loc)
	return !d.now.Before(when) && d.now.Before(when.Add(window))
}

// extras are the kinds that count against the daily cap: things nobody asked
// for by setting a time.
var extras = []string{"follow", "time", "comeback", "timer"}

func (d day) capLeft() bool {
	n := 0
	for _, s := range d.sent {
		at, _ := domain.ParseTime(s.SentAt)
		if slices.Contains(extras, s.Kind) && at.In(d.loc).Format(domain.DateLayout) == d.local.Format(domain.DateLayout) {
			n++
		}
	}
	return n < d.set.MaxNudges
}

// Tick looks once at everything there might be to say.
func (c *Coach) Tick(ctx context.Context) error {
	ctx = store.WithActor(ctx, "coach")
	d := day{now: c.ws.Now()}
	var err error
	if d.set, err = c.ws.Settings(ctx); err != nil {
		return err
	}
	d.today, d.loc = c.ws.Today(ctx)
	d.local = d.now.In(d.loc)
	if err := c.ws.Roll(ctx); err != nil {
		return err
	}
	if !c.legacy {
		if err := c.closeDays(ctx, d); err != nil {
			return err
		}
	}
	if until, ok, err := c.st.GlobalPauseUntil(ctx); err != nil {
		return err
	} else if ok && until.After(d.now) {
		return nil
	}
	if d.sent, err = c.st.NudgesSince(ctx, d.now.AddDate(0, 0, -15)); err != nil {
		return err
	}
	if last, ok, err := c.st.LastActivity(ctx); err != nil {
		return err
	} else if ok {
		d.away = int(d.now.Sub(last).Hours() / 24)
	}

	var errs []error
	for _, step := range []func(context.Context, *day) error{c.taskReminders, c.eventReminders, c.morning, c.evening, c.weekly, c.checkBack, c.followUps, c.forgottenTimer, c.timeCheckin, c.comebacks} {
		errs = append(errs, step(ctx, &d))
	}
	return errors.Join(errs...)
}

// say sends one message under a key that can only ever be used once.
func (c *Coach) say(ctx context.Context, d *day, kind, subject, key string, msg transport.Outbound) error {
	if slices.ContainsFunc(d.sent, func(n store.Nudge) bool { return n.Key == key }) {
		return nil
	}
	n := store.Nudge{Kind: kind, SubjectID: subject, Key: key, Body: msg.Body, SentAt: domain.FormatTime(d.now)}
	first, err := c.st.RecordNudge(ctx, n, d.now)
	if err != nil || !first {
		return err
	}
	sendCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	msg.Body = transport.Truncate(msg.Body, c.out.Capabilities().MaxBodyLength)
	if _, err := c.out.Send(sendCtx, msg); err != nil {
		return errors.Join(fmt.Errorf("coach: send %s: %w", kind, err), c.st.ForgetNudge(ctx, key))
	}
	d.sent = append(d.sent, n)
	return nil
}

// closeDays settles habits left open on a day that is over. Silence means
// whatever the habit says it means; either way the day can still be changed.
func (c *Coach) closeDays(ctx context.Context, d day) error {
	start, _ := time.ParseInLocation(domain.DateLayout, d.today, d.loc)
	open, err := c.st.OpenOccurrences(ctx, time.Time{}, start)
	if err != nil {
		return err
	}
	for _, o := range open {
		status := "missed"
		if workspace.ParseAttrs(o.Attrs).Assume == "done" {
			status = "completed"
		}
		if err := c.ws.SetOccurrence(ctx, o.ID, status); err != nil {
			return err
		}
	}
	return nil
}

func (c *Coach) taskReminders(ctx context.Context, d *day) error {
	tasks, err := c.st.ListTasks(ctx)
	if err != nil {
		return err
	}
	for _, t := range tasks {
		if !t.Open() {
			continue
		}
		due, hm := "", ""
		if t.DueOn != nil {
			due = *t.DueOn
		}
		if t.DueTime != nil {
			hm = *t.DueTime
		}
		at, ok := domain.LatestReminder(t.Reminders, due, hm, d.local)
		if !ok || d.now.After(at.Add(6*time.Hour)) {
			continue
		}
		stamp := at.In(d.loc).Format("2006-01-02T15:04")
		body := t.Title
		if due != "" && stamp != due+"T"+hm {
			body += "\n" + dueWords(due, hm, d)
		}
		if err := c.say(ctx, d, "task", t.ID, "task:"+t.ID+":"+stamp, transport.Outbound{Body: body, Buttons: taskButtons(t.ID)}); err != nil {
			return err
		}
	}
	return nil
}

// dueWords is when a task is due, for a reminder that comes at another time.
func dueWords(due, hm string, d *day) string {
	out := "Due " + dayWord(due, d.local.Format(domain.DateLayout))
	if hm != "" {
		out += " at " + domain.Spoken(hm)
	}
	return out
}

func dayWord(date, today string) string {
	a, err1 := time.Parse(domain.DateLayout, date)
	b, err2 := time.Parse(domain.DateLayout, today)
	if err1 != nil || err2 != nil {
		return date
	}
	switch int(a.Sub(b).Hours() / 24) {
	case -1:
		return "yesterday"
	case 0:
		return "today"
	case 1:
		return "tomorrow"
	}
	return a.Format("Mon, Jan 2")
}

func (c *Coach) eventReminders(ctx context.Context, d *day) error {
	from := d.local.Format(domain.DateLayout)
	evs, err := c.ws.Events(ctx, from, d.local.AddDate(0, 0, domain.MaxRemindDays+1).Format(domain.DateLayout))
	if err != nil {
		return err
	}
	for _, e := range evs {
		if len(e.Reminders) == 0 {
			continue
		}
		start, _ := domain.ParseTime(e.StartsAt)
		on, hm := e.Date, ""
		if !e.AllDay {
			on, hm = start.In(d.loc).Format(domain.DateLayout), start.In(d.loc).Format("15:04")
		}
		at, ok := domain.LatestReminder(e.Reminders, on, hm, d.local)
		// A late reminder is still useful until the thing has begun.
		until := start.Add(5 * time.Minute)
		if e.AllDay || !at.Before(start) {
			until = at.Add(6 * time.Hour)
		}
		if !ok || !d.now.Before(until) {
			continue
		}
		body := e.Title + ", " + clock(start, d)
		if e.AllDay {
			body = e.Title + ", " + dayWord(e.Date, from)
		}
		if e.Location != "" {
			body += "\n" + e.Location
		}
		if err := c.say(ctx, d, "event", e.EventID, "event:"+e.EventID+":"+e.StartsAt+":"+at.In(d.loc).Format("2006-01-02T15:04"), transport.Outbound{Body: body}); err != nil {
			return err
		}
	}
	return nil
}

func clock(at time.Time, d *day) string {
	l := at.In(d.loc)
	if l.Format(domain.DateLayout) != d.local.Format(domain.DateLayout) {
		return l.Format("Mon " + spoken)
	}
	return l.Format(spoken)
}

func (c *Coach) morning(ctx context.Context, d *day) error {
	if c.legacy || !d.set.MorningPlan || !d.within(d.set.MorningAt, 3*time.Hour) || d.away >= 7 {
		return nil
	}
	body, err := c.plan(ctx, d)
	if err != nil || body == "" {
		return err
	}
	return c.say(ctx, d, "morning", "", "morning:"+d.today, transport.Outbound{Body: body, Buttons: [][]transport.Button{{{Label: "Tick things off", Data: "w1:l:" + short(d.today)}}}})
}

// plan is the day on one screen: what is fixed, what was picked, what repeats.
func (c *Coach) plan(ctx context.Context, d *day) (string, error) {
	var b strings.Builder
	evs, err := c.ws.Events(ctx, d.today, d.today)
	if err != nil {
		return "", err
	}
	for _, e := range evs {
		at, _ := domain.ParseTime(e.StartsAt)
		when := at.In(d.loc).Format(spoken)
		if e.AllDay {
			when = "all day"
		}
		fmt.Fprintf(&b, "%s  %s\n", when, e.Title)
	}
	tasks, err := c.dayTasks(ctx, d.today)
	if err != nil {
		return "", err
	}
	if len(tasks) > 0 {
		section(&b, "Tasks")
	}
	for _, t := range tasks {
		late := ""
		if t.DueOn != nil && *t.DueOn < d.today {
			late = " (overdue)"
		} else if t.DueOn != nil && *t.DueOn == d.today && t.DueTime != nil {
			late = " (by " + domain.Spoken(*t.DueTime) + ")"
		}
		fmt.Fprintf(&b, "• %s%s\n", t.Title, late)
	}
	days, habits, err := c.dayHabits(ctx, d.today)
	if err != nil {
		return "", err
	}
	if len(days) > 0 {
		section(&b, "Habits")
	}
	for _, h := range days {
		hb := habits[h.ItemID]
		note := ""
		switch {
		case hb.Stats.MissRun >= 1 && hb.Attrs.Tiny != "":
			// Missing once is an accident. The day after is the one that counts.
			note = " (missed last time; " + hb.Attrs.Tiny + " still counts)"
		case hb.Stats.MissRun >= 1:
			note = " (missed last time)"
		case hb.Stats.Streak >= 3:
			note = fmt.Sprintf(" (%d %ss running)", hb.Stats.Streak, hb.Stats.StreakUnit)
		}
		fmt.Fprintf(&b, "• %s%s\n", hb.Title, note)
	}
	if b.Len() == 0 {
		return "", nil
	}
	return d.local.Format("Monday, Jan 2") + "\n\n" + strings.TrimSpace(b.String()), nil
}

func section(b *strings.Builder, name string) {
	if b.Len() > 0 {
		b.WriteString("\n")
	}
	b.WriteString(name + "\n")
}

// dayTasks are the open tasks picked for a date, or due by it.
func (c *Coach) dayTasks(ctx context.Context, date string) ([]store.Task, error) {
	tasks, err := c.st.ListTasks(ctx)
	return slices.DeleteFunc(tasks, func(t store.Task) bool {
		picked := t.FocusOn != nil && *t.FocusOn <= date || t.DueOn != nil && *t.DueOn <= date || t.Status == "doing"
		doneToday := t.Status == "done" && t.CompletedAt != nil && t.FocusOn != nil && *t.FocusOn == date
		return !(t.Open() && picked || doneToday)
	}), err
}

func (c *Coach) dayHabits(ctx context.Context, date string) ([]workspace.HabitDay, map[string]workspace.Habit, error) {
	habits, err := c.ws.Habits(ctx)
	if err != nil {
		return nil, nil, err
	}
	by := map[string]workspace.Habit{}
	for _, h := range habits {
		by[h.ID] = h
	}
	days, err := c.ws.HabitDays(ctx, date, date)
	days = slices.DeleteFunc(days, func(h workspace.HabitDay) bool { _, live := by[h.ItemID]; return !live })
	return days, by, err
}

func (c *Coach) evening(ctx context.Context, d *day) error {
	if c.legacy || !d.set.Evening || !d.within(d.set.EveningAt, 5*time.Hour) || d.away >= 7 {
		return nil
	}
	r, open, total, err := c.checklist(ctx, d.today)
	if err != nil || total == 0 {
		return err
	}
	if open == 0 {
		return c.say(ctx, d, "evening", "", "evening:"+d.today, transport.Outbound{Body: c.allDone(ctx, d.today)})
	}
	return c.say(ctx, d, "evening", "", "evening:"+d.today, transport.Outbound{Body: r.Body, Buttons: r.Buttons})
}

func (c *Coach) allDone(ctx context.Context, date string) string {
	_, habits, err := c.dayHabits(ctx, date)
	best := workspace.Habit{}
	if err == nil {
		for _, h := range habits {
			if h.Stats.Streak > best.Stats.Streak {
				best = h
			}
		}
	}
	if best.Stats.Streak >= 3 {
		return fmt.Sprintf("Everything is done for today. %s: %d %ss running.", best.Title, best.Stats.Streak, best.Stats.StreakUnit)
	}
	return "Everything is done for today."
}

func (c *Coach) weekly(ctx context.Context, d *day) error {
	start := workspace.WeekOf(d.today, d.set.WeekStart)
	end, _ := time.Parse(domain.DateLayout, start)
	if c.legacy || !d.set.WeeklyReview || end.AddDate(0, 0, 6).Format(domain.DateLayout) != d.today || !d.within("18:00", 5*time.Hour) || d.away >= 7 {
		return nil
	}
	body, err := c.review(ctx, start, d.today)
	if err != nil || body == "" {
		return err
	}
	return c.say(ctx, d, "week", "", "week:"+start, transport.Outbound{Body: body})
}

func (c *Coach) review(ctx context.Context, from, to string) (string, error) {
	r, err := c.ws.Review(ctx, from, to)
	if err != nil {
		return "", err
	}
	var b strings.Builder
	for _, h := range r.Habits {
		if h.Of > 0 {
			fmt.Fprintf(&b, "%s: %d of %d%s\n", h.Title, h.Done, h.Of, change(h))
		}
	}
	if len(r.TasksDone) > 0 {
		fmt.Fprintf(&b, "Tasks finished: %d\n", len(r.TasksDone))
	}
	if len(r.Time) > 0 {
		section(&b, "Time")
		for _, t := range r.Time[:min(5, len(r.Time))] {
			if t.Minutes > 0 {
				fmt.Fprintf(&b, "%s: %s\n", t.Name, workspace.Minutes(t.Minutes))
			}
		}
	}
	if len(r.Insights) > 0 {
		section(&b, "Worth noticing")
		for _, i := range r.Insights[:min(3, len(r.Insights))] {
			b.WriteString(i + "\n")
		}
	}
	if b.Len() == 0 {
		return "", nil
	}
	if c.url != "" {
		b.WriteString("\n" + c.url + "/app/review")
	}
	return "Your week\n\n" + strings.TrimSpace(b.String()), nil
}

func change(h workspace.HabitWeek) string {
	if h.PrevOf == 0 || h.PrevDone == h.Done {
		return ""
	}
	return fmt.Sprintf(" (%d last week)", h.PrevDone)
}

// checkBack speaks after a silence, at three days and then at seven and
// fourteen. In between it says nothing: someone who has stopped does not need
// the same message daily.
func (c *Coach) checkBack(ctx context.Context, d *day) error {
	if d.quiet() || !slices.Contains([]int{3, 7, 14}, d.away) || !d.within("12:00", 8*time.Hour) {
		return nil
	}
	last, _, err := c.st.LastActivity(ctx)
	if err != nil {
		return err
	}
	return c.say(ctx, d, "away", "", fmt.Sprintf("away:%s:%d", last.Format(domain.DateLayout), d.away), transport.Outbound{
		Body: "Nothing marked since " + last.In(d.loc).Format("Monday") + ". No catching up needed. Today can stand on its own.",
		Buttons: [][]transport.Button{
			{{Label: "Show me today", Data: "w1:l:" + short(d.today)}},
			{{Label: "Pause everything for a week", Data: "w1:q:week"}},
		},
	})
}

// followUps chase a reminder that was not answered, as hard as that habit asked
// for, and stop for a week when the last three chases led nowhere.
func (c *Coach) followUps(ctx context.Context, d *day) error {
	if d.quiet() || d.away >= 3 {
		return nil
	}
	start, _ := time.ParseInLocation(domain.DateLayout, d.today, d.loc)
	open, err := c.st.OpenOccurrences(ctx, start, d.now)
	if err != nil {
		return err
	}
	for _, o := range open {
		if o.NotifiedAt == nil || !d.capLeft() {
			continue
		}
		asked := *o.NotifiedAt
		if o.StartsAt.After(asked) {
			asked = o.StartsAt
		}
		a := workspace.ParseAttrs(o.Attrs)
		waits := map[string][]time.Duration{"gentle": {90 * time.Minute}, "firm": {45 * time.Minute, 2 * time.Hour, 4 * time.Hour}}[a.Nag]
		n := -1
		for i, w := range waits {
			if d.now.Sub(asked) >= w {
				n = i
			}
		}
		if n < 0 {
			continue
		}
		if ignored, err := c.ignored(ctx, d, o.ItemID); err != nil || ignored {
			if err != nil {
				return err
			}
			continue
		}
		body := o.Title + " is still open."
		if a.Tiny != "" {
			body += " " + upper(a.Tiny) + " counts."
		}
		if n > 0 && a.Why != "" {
			body += "\nWhy: " + a.Why
		}
		if err := c.say(ctx, d, "follow", o.ItemID, fmt.Sprintf("follow:%s:%d", o.ID, n), transport.Outbound{Body: body, SubjectID: o.ID, Actions: []transport.Action{
			{ID: transport.ActionComplete, Label: "Done"}, {ID: transport.ActionSnooze, Label: "Later"}, {ID: transport.ActionSkip, Label: "Not today"}}}); err != nil {
			return err
		}
	}
	return nil
}

func upper(s string) string { return strings.ToUpper(s[:1]) + s[1:] }

func (c *Coach) ignored(ctx context.Context, d *day, itemID string) (bool, error) {
	var dates []string
	var last time.Time
	for _, n := range d.sent {
		if n.Kind == "follow" && n.SubjectID == itemID {
			at, _ := domain.ParseTime(n.SentAt)
			if date := at.In(d.loc).Format(domain.DateLayout); date != d.today && !slices.Contains(dates, date) {
				dates, last = append(dates, date), at
			}
		}
	}
	if len(dates) < 3 || d.now.Sub(last) > 7*24*time.Hour {
		return false, nil
	}
	for _, date := range dates[len(dates)-3:] {
		days, err := c.ws.HabitDays(ctx, date, date)
		if err != nil {
			return false, err
		}
		if slices.ContainsFunc(days, func(h workspace.HabitDay) bool { return h.ItemID == itemID && h.Status == "completed" }) {
			return false, nil
		}
	}
	return true, nil
}

// forgottenTimer asks about a timer that has run past four hours, then eight.
func (c *Coach) forgottenTimer(ctx context.Context, d *day) error {
	t, err := c.st.RunningTimer(ctx)
	if errors.Is(err, store.ErrNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	from, _ := t.Span(d.now)
	ran := d.now.Sub(from)
	n := int(ran.Hours() / 4)
	if n < 1 || n > 2 || d.quiet() {
		return nil
	}
	return c.say(ctx, d, "timer", t.ID, fmt.Sprintf("timer:%s:%d", t.ID, n), transport.Outbound{
		Body: fmt.Sprintf("The timer for %s has run %s.", c.timerName(ctx, t), workspace.Minutes(int(ran.Minutes()))),
		Buttons: [][]transport.Button{
			{{Label: "Still going", Data: "w1:s:" + t.ID + ":-1"}, {Label: "Stop now", Data: "w1:s:" + t.ID + ":0"}},
			{{Label: "Stopped 1h ago", Data: "w1:s:" + t.ID + ":60"}, {Label: "2h ago", Data: "w1:s:" + t.ID + ":120"}, {Label: "3h ago", Data: "w1:s:" + t.ID + ":180"}},
		},
	})
}

func (c *Coach) timerName(ctx context.Context, t store.TimeEntry) string {
	if t.Title != nil {
		return *t.Title
	}
	if t.Note != "" {
		return t.Note
	}
	if t.CategoryID != nil {
		cats, err := c.st.ListCategories(ctx)
		if err == nil {
			for _, k := range cats {
				if k.ID == *t.CategoryID {
					return k.Name
				}
			}
		}
	}
	return "your current block"
}

// timeCheckin offers to fill a hole in the day with one tap. It only speaks to
// someone who has logged time this week, so it never nags about a feature that
// is not being used.
func (c *Coach) timeCheckin(ctx context.Context, d *day) error {
	if !d.set.TimeCheckins || d.quiet() || d.away >= 3 || !d.capLeft() || d.hm() >= d.set.EveningAt {
		return nil
	}
	last, ok, err := c.st.LastTimeEnd(ctx)
	if err != nil || !ok || d.now.Sub(last) > 7*24*time.Hour {
		return err
	}
	gap, ok, err := c.ws.OpenGap(ctx)
	if err != nil || !ok || gap.To.Sub(gap.From) < time.Duration(d.set.CheckinHours)*time.Hour {
		return err
	}
	cats, err := c.st.ListCategories(ctx)
	if err != nil {
		return err
	}
	var rows [][]transport.Button
	for _, k := range cats {
		if k.Archived {
			continue
		}
		b := transport.Button{Label: k.Name, Data: fmt.Sprintf("w1:g:%d:%d:%s", gap.From.Unix(), gap.To.Unix(), k.ID)}
		if n := len(rows); n > 0 && len(rows[n-1]) < 3 {
			rows[n-1] = append(rows[n-1], b)
		} else {
			rows = append(rows, []transport.Button{b})
		}
	}
	body := fmt.Sprintf("%s since %s has nothing logged. What was it, mostly?", workspace.Minutes(int(gap.To.Sub(gap.From).Minutes())), clock(gap.From, d))
	plan, err := c.ws.Planned(ctx, d.today)
	if err != nil {
		return err
	}
	if len(plan) > 0 {
		names := make([]string, len(plan))
		for i, e := range plan {
			names[i] = e.Title
		}
		body += "\nYour calendar had " + strings.Join(names, ", ") + "."
		rows = append([][]transport.Button{{{Label: "Went as planned", Data: "w1:p1:" + d.today}}}, rows...)
	}
	return c.say(ctx, d, "time", "", fmt.Sprintf("time:%s:%d", domain.FormatTime(gap.From), int(gap.To.Sub(gap.From).Hours())/d.set.CheckinHours),
		transport.Outbound{Body: body, Buttons: rows})
}

// comebacks speak about a habit that has slipped three times running, at most
// once a week each, and offer to shrink it rather than ask for more effort.
func (c *Coach) comebacks(ctx context.Context, d *day) error {
	if !d.set.Comebacks || d.quiet() || d.away >= 3 || !d.within("12:30", 6*time.Hour) || !d.capLeft() {
		return nil
	}
	habits, err := c.ws.Habits(ctx)
	if err != nil {
		return err
	}
	for _, h := range habits {
		recent := slices.ContainsFunc(d.sent, func(n store.Nudge) bool {
			at, _ := domain.ParseTime(n.SentAt)
			return n.Kind == "comeback" && (n.SubjectID == h.ID && d.now.Sub(at) < 7*24*time.Hour || d.now.Sub(at) < 20*time.Hour)
		})
		if h.Stats.MissRun < 3 || h.PausedUntil != nil || h.Attrs.Nag == "off" || recent {
			continue
		}
		body := fmt.Sprintf("%s has slipped %d times in a row.", h.Title, h.Stats.MissRun)
		if h.Attrs.Tiny != "" {
			body += " " + upper(h.Attrs.Tiny) + " would restart it."
		} else {
			body += " Two minutes would restart it."
		}
		row := []transport.Button{{Label: "Pause it a week", Data: "w1:p:" + h.ID}}
		if h.Schedule.Kind == "fixed" {
			row = append([]transport.Button{{Label: "Make it 3× a week", Data: "w1:e:" + h.ID}}, row...)
		}
		return c.say(ctx, d, "comeback", h.ID, "comeback:"+h.ID+":"+d.today, transport.Outbound{Body: body,
			Buttons: [][]transport.Button{{{Label: "Just did it", Data: "w1:n:" + h.ID}}, row}})
	}
	return nil
}
