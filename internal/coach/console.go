package coach

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/aidenpaleczny/navi/internal/domain"
	"github.com/aidenpaleczny/navi/internal/store"
	"github.com/aidenpaleczny/navi/internal/transport"
	"github.com/aidenpaleczny/navi/internal/workspace"
)

// short packs a date into a button, which has 64 bytes for everything.
func short(date string) string { return strings.ReplaceAll(date, "-", "")[2:] }

func long(v string) string {
	t, err := time.Parse("060102", v)
	if err != nil {
		return ""
	}
	return t.Format(domain.DateLayout)
}

func taskButtons(id string) [][]transport.Button {
	return [][]transport.Button{{{Label: "Done", Data: "w1:d:" + id + ":done"}, {Label: "In an hour", Data: "w1:d:" + id + ":1h"}, {Label: "Tomorrow", Data: "w1:d:" + id + ":tmrw"}}}
}

// checklist is the one message that replaces every question about the day: all
// of it, on buttons that toggle in place.
func (c *Coach) checklist(ctx context.Context, date string) (r transport.Reply, open, total int, err error) {
	days, habits, err := c.dayHabits(ctx, date)
	if err != nil {
		return r, 0, 0, err
	}
	box := map[string]string{"completed": "✅ ", "skipped": "➖ ", "missed": "▫️ ", "open": "▫️ "}
	for _, h := range days {
		total++
		if h.Status == "open" {
			open++
		}
		r.Buttons = append(r.Buttons, []transport.Button{{Label: box[h.Status] + habits[h.ItemID].Title, Data: "w1:t:" + h.OccurrenceID + ":" + short(date)}})
	}
	tasks, err := c.dayTasks(ctx, date)
	if err != nil {
		return r, 0, 0, err
	}
	for _, t := range tasks[:min(len(tasks), 12)] {
		total++
		mark := "▫️ "
		if t.Status == "done" {
			mark = "✅ "
		} else {
			open++
		}
		r.Buttons = append(r.Buttons, []transport.Button{{Label: mark + t.Title, Data: "w1:k:" + t.ID + ":" + short(date)}})
	}
	if total == 0 {
		r.Body = "Nothing is planned for " + pretty(date) + "."
		return r, 0, 0, nil
	}
	r.Body = "Tap what you did. No reply needed: anything left closes on its own, and you can change it later."
	if open > 1 {
		r.Buttons = append(r.Buttons, []transport.Button{{Label: "All of it", Data: "w1:a:" + short(date)}, {Label: "Nothing else", Data: "w1:z:" + short(date)}})
	} else if open == 1 {
		r.Buttons = append(r.Buttons, []transport.Button{{Label: "Nothing else", Data: "w1:z:" + short(date)}})
	} else {
		r.Body = c.allDone(ctx, date)
	}
	return r, open, total, nil
}

func pretty(date string) string {
	t, _ := time.Parse(domain.DateLayout, date)
	return t.Format("Mon, Jan 2")
}

// Button answers a tap.
func (c *Coach) Button(ctx context.Context, data string) transport.Reply {
	ctx = store.WithActor(ctx, "telegram")
	r, err := c.button(ctx, strings.Split(data, ":"))
	return c.explain(r, err)
}

func (c *Coach) explain(r transport.Reply, err error) transport.Reply {
	var ve *domain.ValidationError
	switch {
	case err == nil:
		return r
	case errors.As(err, &ve):
		return transport.Reply{Toast: upper(ve.Message) + "."}
	case errors.Is(err, store.ErrNotFound):
		return transport.Reply{Toast: "That is no longer there."}
	}
	c.log.Error("coach: button", "err", err)
	return transport.Reply{Toast: "That did not work. Try again."}
}

func (c *Coach) button(ctx context.Context, p []string) (transport.Reply, error) {
	bad := transport.Reply{Toast: "This button is no longer valid."}
	if len(p) < 3 || p[0] != "w1" {
		return bad, nil
	}
	arg := func(i int) string {
		if i < len(p) {
			return p[i]
		}
		return ""
	}
	id := p[2]
	list := func(date, toast string) (transport.Reply, error) {
		if date == "" {
			return bad, nil
		}
		r, _, _, err := c.checklist(ctx, date)
		r.Toast = toast
		return r, err
	}

	switch p[1] {
	case "l":
		return list(long(id), "")
	case "t":
		occ, err := c.st.GetOccurrence(ctx, id)
		if err != nil {
			return bad, err
		}
		to, toast := "completed", "Done"
		if occ.Status == domain.StatusCompleted {
			to, toast = "open", "Undone"
		}
		if err := c.ws.SetOccurrence(ctx, id, to); err != nil {
			return bad, err
		}
		return list(long(arg(3)), toast)
	case "k":
		t, err := c.st.GetTask(ctx, id)
		if err != nil {
			return bad, err
		}
		status, toast := "done", "Done"
		if t.Status == "done" {
			status, toast = "todo", "Undone"
		}
		date := long(arg(3))
		// The focus date is what keeps a finished task on the list, so a slip
		// can be tapped back.
		if _, err := c.ws.UpdateTask(ctx, id, workspace.TaskInput{Status: &status, FocusOn: &date}); err != nil {
			return bad, err
		}
		return list(date, toast)
	case "a", "z":
		date := long(id)
		days, _, err := c.dayHabits(ctx, date)
		if err != nil {
			return bad, err
		}
		to := map[string]string{"a": "completed", "z": "missed"}[p[1]]
		done := 0
		for _, h := range days {
			if h.Status == "open" {
				if err := c.ws.SetOccurrence(ctx, h.OccurrenceID, to); err != nil {
					return bad, err
				}
				h.Status = to
			}
			if h.Status == "completed" {
				done++
			}
		}
		if p[1] == "z" {
			return transport.Reply{Toast: "Closed", Body: fmt.Sprintf("%s is closed: %d of %d habits done. Tomorrow is a new list.", pretty(date), done, len(days)),
				Buttons: [][]transport.Button{{{Label: "Change something", Data: "w1:l:" + id}}}}, nil
		}
		tasks, err := c.dayTasks(ctx, date)
		if err != nil {
			return bad, err
		}
		status := "done"
		for _, t := range tasks {
			if t.Open() {
				if _, err := c.ws.UpdateTask(ctx, t.ID, workspace.TaskInput{Status: &status, FocusOn: &date}); err != nil {
					return bad, err
				}
			}
		}
		return list(date, "All done")
	case "p1": // the day went as planned
		got, err := c.ws.LogDay(ctx, id)
		if err != nil {
			return bad, err
		}
		total := time.Duration(0)
		for _, e := range got {
			a, b := e.Span(time.Now())
			total += b.Sub(a)
		}
		if len(got) == 0 {
			return transport.Reply{Toast: "Already logged", Body: "That is all logged already."}, nil
		}
		return transport.Reply{Toast: "Logged", Body: "Logged " + workspace.Minutes(int(total.Minutes())) + " from your calendar."}, nil
	case "g":
		from, err1 := strconv.ParseInt(id, 10, 64)
		to, err2 := strconv.ParseInt(arg(3), 10, 64)
		if err1 != nil || err2 != nil {
			return bad, nil
		}
		a, b, cat := domain.FormatTime(time.Unix(from, 0)), domain.FormatTime(time.Unix(to, 0)), arg(4)
		if _, err := c.ws.PutTime(ctx, "", workspace.TimeInput{StartedAt: &a, EndedAt: &b, CategoryID: &cat}); err != nil {
			return bad, err
		}
		return transport.Reply{Toast: "Logged", Body: fmt.Sprintf("Logged %s as %s.", workspace.Minutes(int(to-from)/60), c.timerName(ctx, store.TimeEntry{CategoryID: &cat}))}, nil
	case "s":
		ago, err := strconv.Atoi(arg(3))
		if err != nil {
			return bad, nil
		}
		if ago < 0 {
			return transport.Reply{Toast: "Still going", Body: "Still going."}, nil
		}
		run, err := c.st.RunningTimer(ctx)
		if err != nil || run.ID != id {
			return transport.Reply{Toast: "That timer already stopped", Body: "That timer already stopped."}, nil
		}
		at := domain.FormatTime(c.ws.Now().Add(-time.Duration(ago) * time.Minute))
		if err := c.ws.StopTimer(ctx, &at); err != nil {
			return bad, err
		}
		return transport.Reply{Toast: "Stopped", Body: "Stopped " + c.timerName(ctx, run) + "."}, nil
	case "p":
		until := c.ws.Now().AddDate(0, 0, 7)
		if err := c.ws.PauseHabit(ctx, id, &until); err != nil {
			return bad, err
		}
		return transport.Reply{Toast: "Paused", Body: "Paused until " + until.Format("Mon, Jan 2") + "."}, nil
	case "e":
		item, err := c.st.GetItem(ctx, id)
		if err != nil {
			return bad, err
		}
		if err := c.ws.UpdateHabit(ctx, id, workspace.HabitInput{Schedule: json.RawMessage(`{"kind":"fuzzy","period":"week","count":3,"window":["09:00","21:00"]}`)}); err != nil {
			return bad, err
		}
		return transport.Reply{Toast: "Changed", Body: item.Title + " is now 3× a week, on whichever days suit."}, nil
	case "n":
		date, _ := c.ws.Today(ctx)
		if err := c.ws.SetHabitDay(ctx, id, date, "completed"); err != nil {
			return bad, err
		}
		return transport.Reply{Toast: "Done", Body: "Marked done. That is the run restarted."}, nil
	case "q":
		until := c.ws.Now().AddDate(0, 0, 7)
		if err := c.ws.PauseAll(ctx, &until); err != nil {
			return bad, err
		}
		return transport.Reply{Toast: "Paused", Body: "Everything is paused until " + until.Format("Mon, Jan 2") + ". Nothing will count as missed. Send /resume to start sooner."}, nil
	case "d", "c":
		return c.taskButton(ctx, id, arg(3))
	}
	return bad, nil
}

func (c *Coach) taskButton(ctx context.Context, id, what string) (transport.Reply, error) {
	bad := transport.Reply{Toast: "This button is no longer valid."}
	t, err := c.st.GetTask(ctx, id)
	if err != nil {
		return bad, err
	}
	today, loc := c.ws.Today(ctx)
	in := workspace.TaskInput{}
	toast := ""
	switch what {
	case "done":
		s := "done"
		in.Status, toast = &s, "Done"
	case "1h":
		at := c.ws.Now().In(loc).Add(time.Hour)
		// The task is due when it was; only the reminder moves.
		rules := slices.DeleteFunc(slices.Clone(t.Reminders), func(r string) bool { return strings.HasPrefix(r, "at:") })
		rules = append(rules, "at:"+at.Format("2006-01-02T15:04"))
		in.Reminders, toast = &rules, "Again at "+at.Format(spoken)
	case "today":
		in.FocusOn, toast = &today, "On today's list"
	case "tmrw":
		d, _ := time.Parse(domain.DateLayout, today)
		on := d.AddDate(0, 0, 1).Format(domain.DateLayout)
		in.FocusOn, toast = &on, "Moved to tomorrow"
		if t.DueTime != nil {
			in.DueOn = &on
		}
	case "nodate":
		none := ""
		in.DueOn, in.FocusOn, toast = &none, &none, "In your Inbox with no date"
	case "journal":
		if _, err := c.ws.AppendJournal(ctx, today, t.Title); err != nil {
			return bad, err
		}
		return transport.Reply{Toast: "In the journal", Body: t.Title + "\n\nIn today's journal."}, c.ws.Archive(ctx, id)
	case "del":
		return transport.Reply{Toast: "Removed", Body: "Removed."}, c.ws.Archive(ctx, id)
	default:
		return bad, nil
	}
	if _, err := c.ws.UpdateTask(ctx, id, in); err != nil {
		return bad, err
	}
	return transport.Reply{Toast: toast, Body: t.Title + "\n\n" + toast + "."}, nil
}

const help = `Send anything and it lands in your Inbox as a task. Say when and I will remind you: call the bank tomorrow 2pm, or timesheets every friday

/today  tick off the day
/plan  what today holds
/did stretch  mark a habit or task done
/start reading  start a timer
/stop  stop the timer
/note text  add a line to today's journal
/week  the week so far
/pause 3  pause everything for some days
/resume  start again`

// Text answers a typed message. Without a chat model it takes everything: a
// message that is no command is something worth remembering.
func (c *Coach) Text(ctx context.Context, text string) (transport.Outbound, bool) {
	text = strings.TrimSpace(text)
	if c.chat && !strings.HasPrefix(text, "/") {
		return transport.Outbound{}, false
	}
	ctx = store.WithActor(ctx, "telegram")
	msg, err := c.text(ctx, text)
	if err != nil {
		return transport.Outbound{Body: c.explain(transport.Reply{}, err).Toast}, true
	}
	return msg, true
}

func (c *Coach) text(ctx context.Context, text string) (transport.Outbound, error) {
	say := func(format string, a ...any) (transport.Outbound, error) {
		return transport.Outbound{Body: fmt.Sprintf(format, a...)}, nil
	}
	if text == "" {
		return say("Only text messages work here.")
	}
	today, loc := c.ws.Today(ctx)
	cmd, rest, _ := strings.Cut(text, " ")
	rest = strings.TrimSpace(rest)
	switch strings.ToLower(cmd) {
	case "/help":
		return say("%s", help)
	case "/today":
		r, _, _, err := c.checklist(ctx, today)
		return transport.Outbound{Body: r.Body, Buttons: r.Buttons}, err
	case "/plan":
		set, err := c.ws.Settings(ctx)
		if err != nil {
			return transport.Outbound{}, err
		}
		now := c.ws.Now()
		body, err := c.plan(ctx, &day{set: set, now: now, local: now.In(loc), today: today, loc: loc})
		if body == "" {
			body = "Nothing is planned for today."
		}
		return transport.Outbound{Body: body}, err
	case "/week":
		set, err := c.ws.Settings(ctx)
		if err != nil {
			return transport.Outbound{}, err
		}
		body, err := c.review(ctx, workspace.WeekOf(today, set.WeekStart), today)
		if body == "" {
			body = "Nothing recorded this week yet."
		}
		return transport.Outbound{Body: body}, err
	case "/note":
		if rest == "" {
			return say("Put the note after the command: /note slept badly")
		}
		if _, err := c.ws.AppendJournal(ctx, today, rest); err != nil {
			return transport.Outbound{}, err
		}
		return say("In today's journal.")
	case "/start":
		if rest == "" { // also what Telegram sends when a chat is first opened
			return say("This is Navi.\n\n%s", help)
		}
		return c.startTimer(ctx, rest)
	case "/stop":
		run, err := c.st.RunningTimer(ctx)
		if errors.Is(err, store.ErrNotFound) {
			return say("No timer is running.")
		}
		if err != nil {
			return transport.Outbound{}, err
		}
		if err := c.ws.StopTimer(ctx, nil); err != nil {
			return transport.Outbound{}, err
		}
		from, _ := run.Span(c.ws.Now())
		return say("Stopped %s after %s.", c.timerName(ctx, run), workspace.Minutes(int(c.ws.Now().Sub(from).Minutes())))
	case "/pause":
		n, err := strconv.Atoi(rest)
		if err != nil || n < 1 || n > 365 {
			return say("Say how many days: /pause 3")
		}
		until := c.ws.Now().AddDate(0, 0, n)
		if err := c.ws.PauseAll(ctx, &until); err != nil {
			return transport.Outbound{}, err
		}
		return say("Paused until %s. Nothing will count as missed.", until.In(loc).Format("Mon, Jan 2"))
	case "/resume":
		if err := c.ws.PauseAll(ctx, nil); err != nil {
			return transport.Outbound{}, err
		}
		return say("Back on.")
	case "/did", "did", "done":
		title, id, typ, err := c.find(ctx, rest, "habit", "task")
		if err != nil {
			return transport.Outbound{}, err
		}
		if id != "" {
			if typ == "habit" {
				err = c.ws.SetHabitDay(ctx, id, today, "completed")
			} else {
				done := "done"
				_, err = c.ws.UpdateTask(ctx, id, workspace.TaskInput{Status: &done})
			}
			if err != nil {
				return transport.Outbound{}, err
			}
			return say("%s: done.", title)
		}
		if cmd == "/did" {
			return say("Nothing called %q was found.", rest)
		}
	}
	if strings.HasPrefix(cmd, "/") {
		return say("That is not a command.\n\n%s", help)
	}
	first, notes, _ := strings.Cut(text, "\n")
	notes = strings.TrimSpace(notes)
	t, err := c.ws.CaptureTask(ctx, first, notes)
	if err != nil {
		return transport.Outbound{}, err
	}
	b := func(label, what string) transport.Button {
		return transport.Button{Label: label, Data: "w1:c:" + t.ID + ":" + what}
	}
	place := "your Inbox"
	if o, err := c.st.GetObject(ctx, t.ID); err == nil && o.ParentID != nil {
		if in, err := c.st.GetObject(ctx, *o.ParentID); err == nil && in.Title != "Inbox" {
			place = in.Title
		}
	}
	body := "In " + place + ": " + t.Title
	if t.DueOn == nil {
		return transport.Outbound{Body: body, Buttons: [][]transport.Button{
			{b("Today", "today"), b("Tomorrow", "tmrw"), b("Journal", "journal"), b("Remove", "del")}}}, nil
	}
	return transport.Outbound{Body: body + "\n" + c.when(ctx, t), Buttons: [][]transport.Button{{b("No date", "nodate"), b("Remove", "del")}}}, nil
}

// when says what a task's date means: "Due tomorrow." or "I will remind you
// tomorrow at 2:00pm."
func (c *Coach) when(ctx context.Context, t store.Task) string {
	day := dayWord(*t.DueOn, c.ws.Now().In(c.ws.Zone(ctx)).Format(domain.DateLayout))
	out := "Due " + day
	if t.DueTime != nil {
		out = "I will remind you " + day + " at " + domain.Spoken(*t.DueTime)
	}
	if t.Repeat != "" {
		out += ", then " + domain.DescribeRepeat(t.Repeat)
	}
	return out + "."
}

func (c *Coach) startTimer(ctx context.Context, what string) (transport.Outbound, error) {
	in := workspace.TimeInput{}
	cats, err := c.st.ListCategories(ctx)
	if err != nil {
		return transport.Outbound{}, err
	}
	name := what
	if i := slices.IndexFunc(cats, func(k store.TimeCategory) bool { return !k.Archived && strings.EqualFold(k.Name, what) }); i >= 0 {
		in.CategoryID, name = &cats[i].ID, cats[i].Name
	} else if title, id, _, err := c.find(ctx, what, "habit", "task", "project"); err != nil {
		return transport.Outbound{}, err
	} else if id != "" {
		in.ObjectID, name = &id, title
	} else {
		in.Note = &what
	}
	if _, err := c.ws.StartTimer(ctx, in); err != nil {
		return transport.Outbound{}, err
	}
	return transport.Outbound{Body: "Timing " + name + ". Send /stop when you finish."}, nil
}

// find returns the best title match among some types, skipping finished tasks.
func (c *Coach) find(ctx context.Context, q string, types ...string) (title, id, typ string, err error) {
	hits, err := c.ws.Search(ctx, q, 50)
	if err != nil {
		return "", "", "", err
	}
	for _, h := range hits {
		if !slices.Contains(types, h.Type) || h.Text != "" {
			continue
		}
		if h.Type == "task" {
			if t, err := c.st.GetTask(ctx, h.ID); err != nil || !t.Open() {
				continue
			}
		}
		return h.Title, h.ID, h.Type, nil
	}
	return "", "", "", nil
}
