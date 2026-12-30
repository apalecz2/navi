package workspace

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/aidenpaleczny/navi/internal/domain"
	"github.com/aidenpaleczny/navi/internal/schedule"
	"github.com/aidenpaleczny/navi/internal/store"
)

// HabitAttrs is how one habit wants to be treated. It lives in items.attrs.
type HabitAttrs struct {
	// Assume is what silence means when the day closes: "missed", or "done" for
	// the things that nearly always happen and are not worth a tap.
	Assume string `json:"assume,omitempty"`
	// Nag is how hard to chase: "off", "gentle" (one follow-up) or "firm" (up
	// to three, until it is done or skipped).
	Nag string `json:"nag,omitempty"`
	// AutoMinutes completes the day once that much time is logged against it.
	AutoMinutes int `json:"auto_minutes,omitempty"`
	// Tiny is the version that still counts on a bad day.
	Tiny string `json:"tiny,omitempty"`
	Why  string `json:"why,omitempty"`
}

// ParseAttrs reads a habit's attrs, filling defaults.
func ParseAttrs(raw json.RawMessage) HabitAttrs {
	var a HabitAttrs
	_ = json.Unmarshal(raw, &a)
	a.Assume, a.Nag = cmp.Or(a.Assume, "missed"), cmp.Or(a.Nag, "gentle")
	return a
}

// Habit is a repeating commitment with its standing.
type Habit struct {
	ID           string            `json:"id"`
	Title        string            `json:"title"`
	Schedule     schedule.Schedule `json:"schedule"`
	ScheduleText string            `json:"schedule_text"`
	Notify       bool              `json:"notify"`
	Notes        string            `json:"notes"`
	PausedUntil  *string           `json:"paused_until"`
	Attrs        HabitAttrs        `json:"attrs"`
	Steps        []store.Step      `json:"steps"`
	Stats        HabitStats        `json:"stats"`
}

// HabitStats summarises the last half year.
type HabitStats struct {
	Streak     int     `json:"streak"`
	Best       int     `json:"best"`
	StreakUnit string  `json:"streak_unit"` // day or week
	Rate30     float64 `json:"rate30"`      // 0..1, skips excluded
	WeekDone   int     `json:"week_done"`
	WeekTarget int     `json:"week_target"`
	Total      int     `json:"total"`
	MissRun    int     `json:"miss_run"` // misses in a row, most recent first
}

// HabitInput creates or changes a habit; nil fields are left alone.
type HabitInput struct {
	Title    *string         `json:"title"`
	Schedule json.RawMessage `json:"schedule"`
	Notify   *bool           `json:"notify"`
	Notes    *string         `json:"notes"`
	Attrs    *HabitAttrs     `json:"attrs"`
	Steps    *[]store.Step   `json:"steps"`
}

func (in HabitInput) attrs() (json.RawMessage, error) {
	a := *in.Attrs
	if a.Assume != "" && a.Assume != "missed" && a.Assume != "done" {
		return nil, domain.Invalid("assume_valid", "attrs.assume", "assume is missed or done")
	}
	if a.Nag != "" && !slices.Contains([]string{"off", "gentle", "firm"}, a.Nag) {
		return nil, domain.Invalid("nag_valid", "attrs.nag", "nag is off, gentle or firm")
	}
	if a.AutoMinutes < 0 {
		return nil, domain.Invalid("auto_minutes_valid", "attrs.auto_minutes", "auto_minutes cannot be negative")
	}
	b, err := json.Marshal(a)
	return b, err
}

func checkSteps(steps []store.Step) error {
	for i := range steps {
		st := &steps[i]
		st.Title = domain.Tidy(st.Title)
		st.Kind = cmp.Or(st.Kind, "check")
		st.Sets = max(st.Sets, 1)
		if st.Title == "" {
			return domain.Invalid("step_title", "steps", "every step needs a name")
		}
		if !slices.Contains([]string{"check", "strength", "timed"}, st.Kind) {
			return domain.Invalid("step_kind", "steps", "a step is check, strength or timed")
		}
		if st.Kind == "check" {
			st.Sets = 1
		}
		if st.Sets > 50 {
			return domain.Invalid("step_sets", "steps", "%s has too many sets", st.Title)
		}
	}
	return nil
}

func policy(notify bool) *domain.NotifyPolicy {
	p := domain.NotifySilent
	if notify {
		p = domain.NotifyAtTime
	}
	return &p
}

// CreateHabit adds a habit and draws its first month.
func (s *Service) CreateHabit(ctx context.Context, in HabitInput, p Placement) (string, error) {
	title := ""
	if in.Title != nil {
		title = *in.Title
	}
	title, err := cleanTitle(title)
	if err != nil {
		return "", err
	}
	if len(in.Schedule) == 0 {
		return "", domain.Invalid("schedule_required", "schedule", "a habit needs a schedule")
	}
	if in.Steps != nil {
		if err := checkSteps(*in.Steps); err != nil {
			return "", err
		}
	}
	loc := s.Zone(ctx)
	r, err := s.mat.Begin(ctx)
	if err != nil {
		return "", err
	}
	sched, _, err := schedule.Prepare(in.Schedule, s.table, r.Now(), loc)
	if err != nil {
		return "", err
	}
	raw, err := sched.Marshal()
	if err != nil {
		return "", err
	}
	n := domain.NewItem{Title: title, Schedule: raw, TZ: loc.String(), Notes: in.Notes, NotifyPolicy: policy(in.Notify == nil || *in.Notify)}
	if in.Attrs != nil {
		if n.Attrs, err = in.attrs(); err != nil {
			return "", err
		}
	}
	item, _, err := s.st.CreateItemAndMaterialize(store.WithPlacement(ctx, p.object(title)), n, r.Now(),
		func(item domain.Item, existing []domain.Occurrence) (store.Plan, error) {
			return s.mat.PlanFor(item, sched, r, existing)
		})
	if err != nil {
		return "", err
	}
	if in.Steps != nil {
		if err := s.st.SetSteps(ctx, item.ID, *in.Steps); err != nil {
			return "", err
		}
	}
	return item.ID, nil
}

// UpdateHabit changes a habit. A new schedule redraws what is ahead and leaves
// the past alone.
func (s *Service) UpdateHabit(ctx context.Context, id string, in HabitInput) error {
	item, err := s.st.GetItem(ctx, id)
	if err != nil {
		return err
	}
	patch := store.ItemPatch{Notes: in.Notes}
	if in.Title != nil {
		title, err := cleanTitle(*in.Title)
		if err != nil {
			return err
		}
		patch.Title = &title
	}
	if in.Notify != nil {
		patch.NotifyPolicy = policy(*in.Notify)
	}
	if in.Attrs != nil {
		a, err := in.attrs()
		if err != nil {
			return err
		}
		patch.Attrs = &a
	}
	if in.Steps != nil {
		if err := checkSteps(*in.Steps); err != nil {
			return err
		}
		if err := s.st.SetSteps(ctx, id, *in.Steps); err != nil {
			return err
		}
	}

	r, err := s.mat.Begin(ctx)
	if err != nil {
		return err
	}
	var plan func(domain.Item, []domain.Occurrence) (store.Plan, error)
	if len(in.Schedule) > 0 {
		sched, _, err := schedule.Prepare(in.Schedule, s.table, r.Now(), s.Zone(ctx))
		if err != nil {
			return err
		}
		raw, err := sched.Marshal()
		if err != nil {
			return err
		}
		if string(raw) != string(item.Schedule) {
			patch.Schedule = &raw
			plan = func(it domain.Item, existing []domain.Occurrence) (store.Plan, error) {
				return s.mat.PlanFor(it, sched, r, existing)
			}
		}
	}
	_, _, err = s.st.UpdateItemAndMaterialize(ctx, id, patch, r.Now(), plan)
	return err
}

// PauseHabit stops a habit until an instant; nil resumes it.
func (s *Service) PauseHabit(ctx context.Context, id string, until *time.Time) error {
	_, _, err := s.mat.Pause(ctx, id, until)
	return err
}

// PauseAll is vacation mode.
func (s *Service) PauseAll(ctx context.Context, until *time.Time) error {
	_, err := s.mat.PauseAll(ctx, until)
	return err
}

// dayRange turns two local dates into instants, the second exclusive.
func dayRange(from, to string, loc *time.Location) (time.Time, time.Time, error) {
	a, err := parseDay("from", from, loc)
	if err != nil {
		return a, a, err
	}
	b, err := parseDay("to", to, loc)
	return a, b.AddDate(0, 0, 1), err
}

// HabitDays returns every habit row on local dates from..to inclusive.
func (s *Service) HabitDays(ctx context.Context, from, to string) ([]HabitDay, error) {
	loc := s.Zone(ctx)
	a, b, err := dayRange(from, to, loc)
	if err != nil {
		return nil, err
	}
	rows, err := s.st.HabitDays(ctx, a, b)
	if err != nil {
		return nil, err
	}
	out := make([]HabitDay, len(rows))
	for i, r := range rows {
		at, _ := domain.ParseTime(r.StartsAt)
		out[i] = HabitDay{HabitDay: r, Date: at.In(loc).Format(domain.DateLayout)}
		if out[i].Status == string(domain.StatusNotified) || out[i].Status == string(domain.StatusPending) {
			out[i].Status = "open"
		}
	}
	return out, nil
}

// HabitDay is a row with its local date, and pending or notified as "open".
type HabitDay struct {
	store.HabitDay
	Date string `json:"date"`
}

var dayStatus = map[string]domain.Status{
	"completed": domain.StatusCompleted, "skipped": domain.StatusSkipped, "missed": domain.StatusMissed, "open": domain.StatusPending,
}

// SetHabitDay records how a habit went on a local date, past or present. It is
// what every tick anywhere ends in. The day need not have been scheduled.
func (s *Service) SetHabitDay(ctx context.Context, itemID, date, status string) error {
	to, ok := dayStatus[status]
	if !ok {
		return domain.Invalid("status_valid", "status", "status must be completed, skipped, missed or open")
	}
	today, loc := s.Today(ctx)
	day, err := parseDay("date", date, loc)
	if err != nil {
		return err
	}
	if date > today && to != domain.StatusPending {
		return domain.Invalid("date_future", "date", "that day has not happened yet")
	}
	item, err := s.st.GetItem(ctx, itemID)
	if err != nil {
		return err
	}
	days, err := s.HabitDays(ctx, date, date)
	if err != nil {
		return err
	}
	days = slices.DeleteFunc(days, func(d HabitDay) bool { return d.ItemID != itemID })

	if len(days) > 0 {
		// With several rows on one day, a tick takes the first open one and an
		// un-tick gives back the last closed one.
		pick := days[len(days)-1]
		for _, d := range days {
			if d.Status == "open" {
				if to != domain.StatusPending {
					pick = d
					break
				}
			} else if to == domain.StatusPending {
				pick = d
			}
		}
		return s.correct(ctx, pick.OccurrenceID, to, date == today)
	}
	if to == domain.StatusPending {
		return nil
	}

	at := timeOfDay(item.Schedule, day)
	if date == today {
		at = s.Now()
	}
	// "Three times a week" has already drawn three days. Doing it on another
	// day uses one of those up rather than adding a fourth.
	if sched, err := schedule.Parse(item.Schedule); err == nil && sched.Kind == schedule.KindFuzzy && to == domain.StatusCompleted {
		if id, err := s.spare(ctx, itemID, date, sched); err != nil {
			return err
		} else if id != "" {
			if err := s.st.MoveOccurrence(ctx, id, at); err != nil && !errors.Is(err, store.ErrNotFound) {
				return err
			}
			return s.correct(ctx, id, to, date == today)
		}
	}
	_, err = s.st.AddOccurrence(ctx, itemID, at, to, date == today)
	return err
}

func (s *Service) spare(ctx context.Context, itemID, date string, sched schedule.Schedule) (string, error) {
	from, to := date, date
	d, _ := time.Parse(domain.DateLayout, date)
	switch {
	case sched.Period != nil && *sched.Period == "week":
		from = WeekOf(date, 1)
		to = addDays(from, 6)
	case sched.Period != nil && *sched.Period == "month":
		first := d.AddDate(0, 0, 1-d.Day())
		from, to = first.Format(domain.DateLayout), first.AddDate(0, 1, -1).Format(domain.DateLayout)
	}
	days, err := s.HabitDays(ctx, from, to)
	if err != nil {
		return "", err
	}
	for _, h := range days {
		if h.ItemID == itemID && h.Status == "open" && !h.Notified {
			return h.OccurrenceID, nil
		}
	}
	return "", nil
}

func timeOfDay(raw json.RawMessage, day time.Time) time.Time {
	h, m := 12, 0
	if sched, err := schedule.Parse(raw); err == nil {
		if sched.Kind == schedule.KindFixed {
			if t, err := sched.TimeOfDay(); err == nil {
				h, m = t.Hour, t.Minute
			}
		} else if w, err := sched.WindowTimes(); err == nil {
			h, m = w.Start.Hour, w.Start.Minute
		}
	}
	return time.Date(day.Year(), day.Month(), day.Day(), h, m, 0, 0, day.Location())
}

// SetOccurrence is SetHabitDay for a caller that already holds the row.
func (s *Service) SetOccurrence(ctx context.Context, id, status string) error {
	to, ok := dayStatus[status]
	if !ok {
		return domain.Invalid("status_valid", "status", "status must be completed, skipped, missed or open")
	}
	occ, err := s.st.GetOccurrence(ctx, id)
	if err != nil {
		return err
	}
	today, loc := s.Today(ctx)
	date := occ.StartsAt.In(loc).Format(domain.DateLayout)
	if date > today && to != domain.StatusPending {
		return s.SetHabitDay(ctx, occ.ItemID, today, status) // done early
	}
	return s.correct(ctx, id, to, date == today)
}

func (s *Service) correct(ctx context.Context, id string, to domain.Status, stamp bool) error {
	src := domain.ResolvedByWeb
	switch store.Actor(ctx) {
	case "telegram":
		src = domain.ResolvedByNotification
	case "claude":
		src = domain.ResolvedByAgent
	case "coach":
		src = domain.ResolvedByReconciler
	}
	_, err := s.st.CorrectOccurrence(ctx, id, to, stamp, src)
	return err
}

// --- routines ---

// OpenDay returns the row a routine's steps are logged against, making one when
// the date was not scheduled.
func (s *Service) OpenDay(ctx context.Context, itemID, date string) (string, error) {
	today, loc := s.Today(ctx)
	day, err := parseDay("date", date, loc)
	if err != nil {
		return "", err
	}
	if date > today {
		return "", domain.Invalid("date_future", "date", "that day has not happened yet")
	}
	item, err := s.st.GetItem(ctx, itemID)
	if err != nil {
		return "", err
	}
	days, err := s.HabitDays(ctx, date, date)
	if err != nil {
		return "", err
	}
	for _, d := range days {
		if d.ItemID == itemID {
			return d.OccurrenceID, nil
		}
	}
	return s.st.AddOccurrence(ctx, itemID, timeOfDay(item.Schedule, day), domain.StatusPending, false)
}

// LogStep ticks or unticks one set of a routine step. The last one completes
// the habit, and unticking any reopens it: nobody should have to say twice that
// they did the thing they just logged.
func (s *Service) LogStep(ctx context.Context, itemID, date string, l store.StepLog, done bool) error {
	occ, err := s.OpenDay(ctx, itemID, date)
	if err != nil {
		return err
	}
	if l.Reps != nil && *l.Reps < 0 || l.WeightKg != nil && *l.WeightKg < 0 || l.Seconds != nil && *l.Seconds < 0 {
		return domain.Invalid("set_valid", "", "a set cannot be negative")
	}
	l.OccurrenceID, l.SetNo = occ, max(l.SetNo, 1)
	all, err := s.st.LogStep(ctx, l, done)
	if err != nil {
		return err
	}
	row, err := s.st.GetOccurrence(ctx, occ)
	if err != nil {
		return err
	}
	today, _ := s.Today(ctx)
	switch {
	case all && row.Status != domain.StatusCompleted:
		return s.correct(ctx, occ, domain.StatusCompleted, date == today)
	case !all && row.Status == domain.StatusCompleted && !done:
		return s.correct(ctx, occ, domain.StatusPending, false)
	}
	return nil
}

// --- reading ---

// Habits returns every live habit with its standing.
func (s *Service) Habits(ctx context.Context) ([]Habit, error) {
	items, err := s.st.ListItems(ctx, store.FilterAll, s.Now())
	if err != nil {
		return nil, err
	}
	steps, err := s.st.ListSteps(ctx)
	if err != nil {
		return nil, err
	}
	stepsOf := map[string][]store.Step{}
	for _, st := range steps {
		stepsOf[st.ItemID] = append(stepsOf[st.ItemID], st)
	}
	set, err := s.Settings(ctx)
	if err != nil {
		return nil, err
	}
	today, _ := s.Today(ctx)
	week := WeekOf(today, set.WeekStart)
	days, err := s.HabitDays(ctx, addDays(week, -182), addDays(week, 6))
	if err != nil {
		return nil, err
	}
	daysOf := map[string][]HabitDay{}
	for _, d := range days {
		daysOf[d.ItemID] = append(daysOf[d.ItemID], d)
	}

	out := []Habit{}
	for _, it := range items {
		if it.Kind != domain.KindReminder || it.ArchivedAt != nil {
			continue
		}
		sched, err := schedule.Parse(it.Schedule)
		if err != nil {
			return nil, fmt.Errorf("workspace: habit %s: %w", it.ID, err)
		}
		h := Habit{ID: it.ID, Title: it.Title, Schedule: sched, ScheduleText: DescribeSchedule(sched), Notify: it.NotifyPolicy == domain.NotifyAtTime,
			Attrs: ParseAttrs(it.Attrs), Steps: stepsOf[it.ID], Stats: standing(sched, daysOf[it.ID], today, set.WeekStart)}
		if h.Steps == nil {
			h.Steps = []store.Step{}
		}
		if it.Notes != nil {
			h.Notes = *it.Notes
		}
		if it.PausedUntil != nil && it.PausedUntil.After(s.Now()) {
			v := domain.FormatTime(*it.PausedUntil)
			h.PausedUntil = &v
		}
		out = append(out, h)
	}
	return out, nil
}

// standing works out streaks. A skip is neither a success nor a break, and
// today only counts once it is settled.
func standing(sched schedule.Schedule, days []HabitDay, today string, weekStart int) HabitStats {
	st := HabitStats{StreakUnit: "day"}
	week := WeekOf(today, weekStart)
	flexible := sched.Kind == schedule.KindFuzzy && sched.Period != nil && *sched.Period == "week" && sched.Count != nil

	var done30, all30 int
	perWeek := map[string]int{}
	run := 0
	missing := true
	for i := len(days) - 1; i >= 0; i-- { // newest first, for the miss run
		d := days[i]
		if d.Date > today || d.Date == today && d.Status == "open" || d.Status == "skipped" {
			continue
		}
		if d.Status == "completed" {
			missing = false
		} else if missing {
			st.MissRun++
		}
	}
	for _, d := range days {
		if d.Status == "completed" {
			st.Total++
			perWeek[WeekOf(d.Date, weekStart)]++
		}
		if d.Date >= week && d.Status != "skipped" {
			st.WeekTarget++
		}
		if d.Date > today || d.Date == today && d.Status != "completed" || d.Status == "skipped" {
			continue
		}
		if d.Date > addDays(today, -30) {
			all30++
			if d.Status == "completed" {
				done30++
			}
		}
		if d.Status == "completed" {
			run++
			st.Best = max(st.Best, run)
		} else {
			run = 0
		}
	}
	st.Streak, st.WeekDone = run, perWeek[week]
	if all30 > 0 {
		st.Rate30 = float64(done30) / float64(all30)
	}
	if flexible {
		st.StreakUnit, st.WeekTarget = "week", *sched.Count
		st.Streak, st.Best, run = 0, 0, 0
		if len(days) > 0 {
			for w := WeekOf(days[0].Date, weekStart); w <= week; w = addDays(w, 7) {
				if perWeek[w] >= *sched.Count {
					run++
				} else if w != week {
					run = 0
				}
				st.Best = max(st.Best, run)
			}
			st.Streak = run
		}
	}
	return st
}

var dayNames = map[string]string{"MO": "Mon", "TU": "Tue", "WE": "Wed", "TH": "Thu", "FR": "Fri", "SA": "Sat", "SU": "Sun"}

// DescribeSchedule says a schedule in words.
func DescribeSchedule(s schedule.Schedule) string {
	at := ""
	if s.Kind == schedule.KindFixed && s.At != nil {
		at = " at " + domain.Spoken(*s.At)
	} else if len(s.Window) == 2 {
		at = " between " + domain.Spoken(s.Window[0]) + " and " + domain.Spoken(s.Window[1])
	}
	switch s.Kind {
	case schedule.KindOneOff:
		if s.At == nil {
			return "Once"
		}
		day, hm, _ := strings.Cut(*s.At, "T")
		return "Once, " + day + " at " + domain.Spoken(hm)
	case schedule.KindFuzzy:
		if s.Count == nil || s.Period == nil {
			return "Now and then"
		}
		return fmt.Sprintf("%d× a %s", *s.Count, *s.Period)
	}
	if s.RRule == nil {
		return "Repeats" + at
	}
	rule := map[string]string{}
	for _, part := range strings.Split(*s.RRule, ";") {
		if k, v, ok := strings.Cut(part, "="); ok {
			rule[k] = v
		}
	}
	by := []string{}
	for _, d := range strings.Split(rule["BYDAY"], ",") {
		if n, ok := dayNames[d]; ok {
			by = append(by, n)
		}
	}
	every := rule["INTERVAL"]
	switch {
	case rule["FREQ"] == "DAILY" && (every == "" || every == "1"), len(by) == 7:
		return "Every day" + at
	case len(by) == 5 && !slices.Contains(by, "Sat") && !slices.Contains(by, "Sun"):
		return "Weekdays" + at
	case len(by) > 0:
		return strings.Join(by, ", ") + at
	case every != "" && every != "1":
		unit := map[string]string{"DAILY": "days", "WEEKLY": "weeks", "MONTHLY": "months"}[rule["FREQ"]]
		return "Every " + every + " " + unit + at
	}
	return map[string]string{"WEEKLY": "Weekly", "MONTHLY": "Monthly", "YEARLY": "Yearly"}[rule["FREQ"]] + at
}

// HabitToTask turns a habit into a repeating task with the same words, place and
// days, and archives the habit. Its history stays where it was.
func (s *Service) HabitToTask(ctx context.Context, id string) (store.Task, error) {
	o, err := s.st.GetObject(ctx, id)
	if err != nil {
		return store.Task{}, err
	}
	item, err := s.st.GetItem(ctx, id)
	if err != nil {
		return store.Task{}, err
	}
	sched, err := schedule.Parse(item.Schedule)
	if err != nil {
		return store.Task{}, err
	}
	set, err := s.Settings(ctx)
	if err != nil {
		return store.Task{}, err
	}
	rule, at := "FREQ=DAILY", ""
	last := []string{"SA", "SU"}[set.WeekStart] // the last day of the week
	switch {
	case sched.RRule != nil:
		rule = *sched.RRule
	case len(sched.DaysAllowed) == 1:
		rule = "FREQ=WEEKLY;BYDAY=" + sched.DaysAllowed[0]
	case sched.Period != nil && *sched.Period == schedule.PeriodWeek:
		rule = "FREQ=WEEKLY;BYDAY=" + last
	case sched.Period != nil && *sched.Period == schedule.PeriodMonth:
		rule = "FREQ=MONTHLY;BYMONTHDAY=31"
	}
	if sched.Kind == schedule.KindFixed && sched.At != nil {
		at = *sched.At
	} else if len(sched.Window) == 2 {
		at = sched.Window[0]
	}
	notes := ""
	if item.Notes != nil {
		notes = *item.Notes
	}
	steps, err := s.st.ListSteps(ctx)
	if err != nil {
		return store.Task{}, err
	}
	for _, x := range steps {
		if x.ItemID == id {
			notes += "\n- [ ] " + x.Title
		}
	}
	notes = strings.TrimSpace(notes)
	in := TaskInput{Title: &o.Title, Repeat: &rule, Notes: &notes, Reminders: &[]string{}}
	if at != "" && item.NotifyPolicy != domain.NotifySilent {
		in.Reminders = &[]string{"d:0:" + at}
	}
	t, err := s.CreateTask(ctx, in, Placement{ParentID: o.ParentID, X: &o.X, Y: &o.Y, Color: o.Color})
	if err != nil {
		return t, err
	}
	return t, s.Archive(ctx, id)
}
