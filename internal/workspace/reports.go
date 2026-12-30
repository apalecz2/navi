package workspace

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"math"
	"slices"
	"time"

	"github.com/aidenpaleczny/navi/internal/domain"
	"github.com/aidenpaleczny/navi/internal/store"
)

// BurnDay is a scope's task count at the end of one day.
type BurnDay struct {
	Date      string `json:"date"`
	Total     int    `json:"total"`
	Done      int    `json:"done"`
	Remaining int    `json:"remaining"`
}

// Burndown replays the history to say how much of a scope was left each day.
// Total moves when work is added or dropped, so the chart can show the scope
// growing instead of hiding it in a line that will not go down. unit is
// "tasks" or "minutes" (estimates).
func (s *Service) Burndown(ctx context.Context, scope, from, to, unit string) ([]BurnDay, error) {
	loc := s.Zone(ctx)
	if _, _, err := dayRange(from, to, loc); err != nil {
		return nil, err
	}
	if to < from || to > addDays(from, 400) {
		return nil, domain.Invalid("range_valid", "to", "a burndown covers at most 400 days")
	}
	events, err := s.st.TaskEvents(ctx)
	if err != nil {
		return nil, err
	}
	var inside map[string]bool
	if scope != "" {
		ids, err := s.st.Descendants(ctx, scope)
		if err != nil {
			return nil, err
		}
		inside = map[string]bool{}
		for _, id := range ids {
			inside[id] = true
		}
	}
	set, err := s.Settings(ctx)
	if err != nil {
		return nil, err
	}
	type state struct {
		live     bool
		status   string
		estimate float64
		parent   string
		repeats  bool
	}
	tasks := map[string]*state{}
	out := []BurnDay{}
	i := 0
	for d := from; d <= to; d = addDays(d, 1) {
		_, end, _ := dayRange(d, d, loc)
		cut := domain.FormatTime(end.Add(time.Duration(set.DayStartHour) * time.Hour))
		for ; i < len(events) && events[i].At < cut; i++ {
			e := events[i]
			t := tasks[e.ObjectID]
			if t == nil {
				t = &state{status: "todo", live: true}
				tasks[e.ObjectID] = t
			}
			f := map[string]any{}
			_ = json.Unmarshal(e.After, &f)
			for k, v := range f {
				switch k {
				case "archived_at":
					t.live = v == nil
				case "status":
					t.status, _ = v.(string)
				case "estimate_minutes":
					t.estimate, _ = v.(float64)
				case "repeat":
					t.repeats = v != "" // chores come back for ever; they are not work to burn down
				case "parent_id":
					t.parent, _ = v.(string)
				}
			}
		}
		b := BurnDay{Date: d}
		for _, t := range tasks {
			if !t.live || t.repeats || t.status == "dropped" || inside != nil && !inside[t.parent] {
				continue
			}
			n := 1
			if unit == "minutes" {
				n = int(t.estimate)
			}
			b.Total += n
			if t.status == "done" {
				b.Done += n
			}
		}
		b.Remaining = b.Total - b.Done
		out = append(out, b)
	}
	return out, nil
}

// TimeSum is minutes under one category, or logged to none.
type TimeSum struct {
	CategoryID string `json:"category_id"`
	Name       string `json:"name"`
	Color      string `json:"color"`
	CountsAs   string `json:"counts_as"`
	Minutes    int    `json:"minutes"`
	Previous   int    `json:"previous"`
}

func (s *Service) timeSums(ctx context.Context, from, to string) (map[string]float64, error) {
	a, b, err := dayRange(from, to, s.Zone(ctx))
	if err != nil {
		return nil, err
	}
	entries, err := s.st.ListTime(ctx, a, b)
	if err != nil {
		return nil, err
	}
	sum := map[string]float64{}
	for _, e := range entries {
		x, y := e.Span(s.Now())
		if x.Before(a) {
			x = a
		}
		if y.After(b) {
			y = b
		}
		e.Split(func(_, category *string, part float64) {
			id := ""
			if category != nil {
				id = *category
			}
			sum[id] += y.Sub(x).Minutes() * part
		})
	}
	return sum, nil
}

// HabitWeek is one habit's line in a review.
type HabitWeek struct {
	ID       string `json:"id"`
	Title    string `json:"title"`
	Done     int    `json:"done"`
	Of       int    `json:"of"`
	PrevDone int    `json:"prev_done"`
	PrevOf   int    `json:"prev_of"`
}

// Review is a period next to the one before it.
type Review struct {
	From      string       `json:"from"`
	To        string       `json:"to"`
	Habits    []HabitWeek  `json:"habits"`
	Time      []TimeSum    `json:"time"`
	TasksDone []store.Task `json:"tasks_done"`
	Goals     []Goal       `json:"goals"`
	Insights  []string     `json:"insights"`
}

// Review summarises local dates from..to against the same length before.
func (s *Service) Review(ctx context.Context, from, to string) (Review, error) {
	loc := s.Zone(ctx)
	a, b, err := dayRange(from, to, loc)
	if err != nil {
		return Review{}, err
	}
	if to < from || to > addDays(from, 370) {
		return Review{}, domain.Invalid("range_valid", "to", "a review covers at most a year")
	}
	n := int(math.Round(b.Sub(a).Hours() / 24))
	r := Review{From: from, To: to, Habits: []HabitWeek{}, Time: []TimeSum{}, TasksDone: []store.Task{}}
	today, _ := s.Today(ctx)

	habits, err := s.Habits(ctx)
	if err != nil {
		return r, err
	}
	days, err := s.HabitDays(ctx, addDays(from, -n), to)
	if err != nil {
		return r, err
	}
	line := map[string]*HabitWeek{}
	for _, h := range habits {
		r.Habits = append(r.Habits, HabitWeek{ID: h.ID, Title: h.Title})
	}
	for i := range r.Habits {
		line[r.Habits[i].ID] = &r.Habits[i]
	}
	for _, d := range days {
		h := line[d.ItemID]
		if h == nil || d.Status == "skipped" || d.Date > today || d.Date == today && d.Status == "open" {
			continue
		}
		of, done := &h.Of, &h.Done
		if d.Date < from {
			of, done = &h.PrevOf, &h.PrevDone
		}
		*of++
		if d.Status == "completed" {
			*done++
		}
	}

	cats, err := s.st.ListCategories(ctx)
	if err != nil {
		return r, err
	}
	cur, err := s.timeSums(ctx, from, to)
	if err != nil {
		return r, err
	}
	// A week that is still running is held against the same days of the one
	// before, or every Monday would look like a collapse.
	prevTo := addDays(from, -1)
	if today >= from && today < to {
		prevTo = addDays(today, -n)
	}
	prev, err := s.timeSums(ctx, addDays(from, -n), prevTo)
	if err != nil {
		return r, err
	}
	cats = append(cats, store.TimeCategory{Name: "Uncategorised", Color: "#94a3b8", CountsAs: "neutral"})
	for _, c := range cats {
		if t := (TimeSum{c.ID, c.Name, c.Color, c.CountsAs, int(cur[c.ID] + .5), int(prev[c.ID] + .5)}); t.Minutes+t.Previous > 0 {
			r.Time = append(r.Time, t)
		}
	}
	slices.SortStableFunc(r.Time, func(x, y TimeSum) int { return cmp.Compare(y.Minutes, x.Minutes) })

	tasks, err := s.st.ListTasks(ctx)
	if err != nil {
		return r, err
	}
	for _, t := range tasks {
		if t.CompletedAt != nil && *t.CompletedAt >= domain.FormatTime(a) && *t.CompletedAt < domain.FormatTime(b) {
			r.TasksDone = append(r.TasksDone, t)
		}
	}
	if r.Goals, err = s.Goals(ctx); err != nil {
		return r, err
	}
	r.Insights, err = s.insights(ctx, habits, r, today)
	return r, err
}

// insights are plain statements of fact with enough data behind them to be
// worth a change of plan. Each names a number the reader can check.
func (s *Service) insights(ctx context.Context, habits []Habit, r Review, today string) ([]string, error) {
	out := []string{}
	days, err := s.HabitDays(ctx, addDays(today, -56), addDays(today, -1))
	if err != nil {
		return nil, err
	}
	type tally struct{ done, of int }
	rate := func(t tally) float64 { return float64(t.done) / float64(max(t.of, 1)) }

	perDay := map[string]*[7]tally{}
	recent, earlier := map[string]*tally{}, map[string]*tally{}
	at := func(m map[string]*tally, id string) *tally {
		if m[id] == nil {
			m[id] = &tally{}
		}
		return m[id]
	}
	for _, d := range days {
		if d.Status == "skipped" {
			continue
		}
		if perDay[d.ItemID] == nil {
			perDay[d.ItemID] = &[7]tally{}
		}
		w, _ := time.Parse(domain.DateLayout, d.Date)
		half := at(recent, d.ItemID)
		if d.Date < addDays(today, -14) {
			half = at(earlier, d.ItemID)
		}
		for _, t := range []*tally{&perDay[d.ItemID][w.Weekday()], half} {
			t.of++
			if d.Status == "completed" {
				t.done++
			}
		}
	}
	for _, h := range habits {
		if h.Stats.Streak >= 7 && h.Stats.Streak == h.Stats.Best && h.Stats.StreakUnit == "day" {
			out = append(out, fmt.Sprintf("%s is on its longest run yet: %d in a row.", h.Title, h.Stats.Streak))
		}
		re, ea := at(recent, h.ID), at(earlier, h.ID)
		if re.of >= 5 && ea.of >= 10 {
			if diff := rate(*re) - rate(*ea); diff <= -0.25 {
				out = append(out, fmt.Sprintf("%s is slipping: %.0f%% over the last two weeks, against %.0f%% before.", h.Title, rate(*re)*100, rate(*ea)*100))
			} else if diff >= 0.25 {
				out = append(out, fmt.Sprintf("%s is picking up: %.0f%% over the last two weeks, against %.0f%% before.", h.Title, rate(*re)*100, rate(*ea)*100))
			}
		}
		if week := perDay[h.ID]; week != nil {
			var all tally
			worst := -1
			for i, t := range week {
				all.done, all.of = all.done+t.done, all.of+t.of
				if t.of >= 4 && (worst < 0 || rate(t) < rate(week[worst])) {
					worst = i
				}
			}
			if worst >= 0 && all.of >= 20 && rate(all)-rate(week[worst]) >= 0.3 {
				out = append(out, fmt.Sprintf("%s mostly breaks on %ss: %d of %d, against %.0f%% overall.", h.Title, time.Weekday(worst), week[worst].done, week[worst].of, rate(all)*100))
			}
		}
	}
	var wasted, wastedPrev, logged int
	for _, t := range r.Time {
		logged += t.Minutes
		if t.CountsAs == "wasted" {
			wasted, wastedPrev = wasted+t.Minutes, wastedPrev+t.Previous
		}
	}
	if wasted >= 60 && wastedPrev >= 60 && math.Abs(float64(wasted-wastedPrev)) >= 0.25*float64(wastedPrev) {
		word := "down"
		if wasted > wastedPrev {
			word = "up"
		}
		out = append(out, fmt.Sprintf("Time you count as wasted is %s: %s, from %s.", word, Minutes(wasted), Minutes(wastedPrev)))
	}
	est, act, count, err := s.estimates(ctx)
	if err != nil {
		return nil, err
	}
	if count >= 5 && est > 0 {
		if ratio := act / est; ratio > 1.25 || ratio < 0.75 {
			out = append(out, fmt.Sprintf("Your tasks take %.1f× their estimate, over %d finished with time logged.", ratio, count))
		}
	}
	return out, nil
}

// estimates totals estimated and logged minutes over finished tasks with both.
func (s *Service) estimates(ctx context.Context) (est, act float64, n int, err error) {
	tasks, err := s.st.ListTasks(ctx)
	if err != nil {
		return
	}
	entries, err := s.st.ListTime(ctx, s.Now().AddDate(0, 0, -90), s.Now())
	if err != nil {
		return
	}
	spent := map[string]float64{}
	for _, e := range entries {
		a, b := e.Span(s.Now())
		e.Split(func(object, _ *string, part float64) {
			if object != nil {
				spent[*object] += b.Sub(a).Minutes() * part
			}
		})
	}
	for _, t := range tasks {
		if t.Status == "done" && t.EstimateMinutes != nil && spent[t.ID] > 0 {
			est, act, n = est+float64(*t.EstimateMinutes), act+spent[t.ID], n+1
		}
	}
	return
}

// Minutes writes a length of time: 45m, 2h, 2h 15m.
func Minutes(m int) string {
	switch {
	case m < 60:
		return fmt.Sprintf("%dm", m)
	case m%60 == 0:
		return fmt.Sprintf("%dh", m/60)
	}
	return fmt.Sprintf("%dh %dm", m/60, m%60)
}
