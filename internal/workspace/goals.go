package workspace

import (
	"context"
	"slices"
	"time"

	"github.com/aidenpaleczny/navi/internal/domain"
	"github.com/aidenpaleczny/navi/internal/store"
)

// Goal is a target with where it stands. ID is the map object's id: the series
// for a repeating goal, the goal itself otherwise.
type Goal struct {
	ID          string  `json:"id"`
	Title       string  `json:"title"`
	Metric      string  `json:"metric"` // completions, minutes, tasks or percent
	ScopeID     *string `json:"scope_id"`
	Target      int     `json:"target"`
	Done        int     `json:"done"`
	Percent     int     `json:"percent"`
	PeriodKind  string  `json:"period_kind"`
	PeriodStart string  `json:"period_start"`
	PeriodEnd   string  `json:"period_end"`
	Repeats     bool    `json:"repeats"`
	Status      string  `json:"status"`
	Pace        string  `json:"pace"` // met, ahead, on, behind
	Note        string  `json:"note"`
}

// GoalInput creates a goal. Repeating goals run by calendar day, week or month;
// a single one needs an end date.
type GoalInput struct {
	Title      string  `json:"title"`
	Metric     string  `json:"metric"`
	ScopeID    *string `json:"scope_id"`
	Target     int     `json:"target"`
	Repeats    bool    `json:"repeats"`
	PeriodKind string  `json:"period_kind"`
	Start      string  `json:"start"`
	End        string  `json:"end"`
}

func periodOf(kind, date string, weekStart int) (string, string) {
	d, _ := time.Parse(domain.DateLayout, date)
	switch kind {
	case "week":
		w := WeekOf(date, weekStart)
		return w, addDays(w, 6)
	case "month":
		first := d.AddDate(0, 0, 1-d.Day())
		return first.Format(domain.DateLayout), first.AddDate(0, 1, -1).Format(domain.DateLayout)
	}
	return date, date
}

// CreateGoal adds a goal.
func (s *Service) CreateGoal(ctx context.Context, in GoalInput, p Placement) (string, error) {
	title, err := cleanTitle(in.Title)
	if err != nil {
		return "", err
	}
	if !slices.Contains([]string{"completions", "minutes", "tasks", "percent"}, in.Metric) {
		return "", domain.Invalid("metric_valid", "metric", "metric is completions, minutes, tasks or percent")
	}
	if in.Metric != "percent" && in.Target < 1 {
		return "", domain.Invalid("target_valid", "target", "a goal needs a target of at least 1")
	}
	if in.ScopeID != nil && *in.ScopeID == "" {
		in.ScopeID = nil
	}
	today, _ := s.Today(ctx)
	if in.Repeats {
		if in.Metric == "percent" || !slices.Contains([]string{"day", "week", "month"}, in.PeriodKind) {
			return "", domain.Invalid("period_valid", "period_kind", "a repeating goal counts something each day, week or month")
		}
		g, err := s.st.CreateSeries(ctx, p.object(title), store.GoalSeries{Title: title, Metric: in.Metric, ScopeID: in.ScopeID, Target: in.Target, PeriodKind: in.PeriodKind})
		if err != nil {
			return "", err
		}
		return g.ID, s.openPeriods(ctx, g, today)
	}
	if in.Start == "" {
		in.Start = today
	}
	for f, v := range map[string]string{"start": in.Start, "end": in.End} {
		if _, err := parseDay(f, v, time.UTC); err != nil {
			return "", err
		}
	}
	if in.End < in.Start {
		return "", domain.Invalid("period_order", "end", "the end date is before the start")
	}
	g := domain.Goal{Title: title, PeriodKind: domain.GoalPeriodCustom, PeriodStart: in.Start, PeriodEnd: in.End, Metric: in.Metric, ScopeID: in.ScopeID}
	if in.Metric != "percent" {
		g.TargetCount = &in.Target
	} else {
		g.Metric, g.ScopeID = "completions", nil
	}
	return s.st.CreateMetricGoal(ctx, p.object(title), g)
}

// openPeriods opens every period up to today that a series is missing, so a
// server that was off for a month leaves four settled weeks rather than a hole.
func (s *Service) openPeriods(ctx context.Context, g store.GoalSeries, today string) error {
	set, err := s.Settings(ctx)
	if err != nil {
		return err
	}
	date := today
	past, err := s.st.SeriesHistory(ctx, g.ID)
	if err != nil {
		return err
	}
	if len(past) > 0 {
		date = addDays(past[len(past)-1].PeriodEnd, 1)
	}
	for i := 0; i < 400 && date <= today; i++ {
		start, end := periodOf(g.PeriodKind, date, set.WeekStart)
		if err := s.st.OpenPeriod(ctx, g, start, end); err != nil {
			return err
		}
		date = addDays(end, 1)
	}
	return nil
}

// Roll settles goals whose period is over and opens the next ones. It does its
// work once per local day.
func (s *Service) Roll(ctx context.Context) error {
	s.rollMu.Lock()
	defer s.rollMu.Unlock()
	today, loc := s.Today(ctx)
	if s.rolled == today {
		return nil
	}
	series, err := s.st.ListSeries(ctx)
	if err != nil {
		return err
	}
	for _, g := range series {
		if err := s.openPeriods(ctx, g, today); err != nil {
			return err
		}
	}
	if _, err := s.st.EvaluateDueGoals(ctx, s.Now(), loc); err != nil {
		return err
	}
	s.rolled = today
	return nil
}

// Goals returns every open goal, one per series.
func (s *Service) Goals(ctx context.Context) ([]Goal, error) {
	if err := s.Roll(ctx); err != nil {
		return nil, err
	}
	today, loc := s.Today(ctx)
	prog, err := s.st.ListGoalProgress(ctx, store.GoalFilterActive, loc)
	if err != nil {
		return nil, err
	}
	out := []Goal{}
	for _, p := range prog {
		if p.Goal.SeriesID != nil && (p.Goal.PeriodStart > today || p.Goal.PeriodEnd < today) {
			continue
		}
		out = append(out, goalView(p, today))
	}
	return out, nil
}

func goalView(p store.GoalProgress, today string) Goal {
	g := Goal{ID: p.Goal.ID, Title: p.Goal.Title, Metric: p.Goal.Metric, ScopeID: p.Goal.ScopeID, Target: p.Target, Done: p.Completed,
		PeriodKind: string(p.Goal.PeriodKind), PeriodStart: p.Goal.PeriodStart, PeriodEnd: p.Goal.PeriodEnd, Status: string(p.Goal.Status), Pace: "on"}
	if p.Goal.SeriesID != nil {
		g.ID, g.Repeats = *p.Goal.SeriesID, true
	}
	if !p.ItemLinked {
		g.Metric, g.Target = "percent", 100
		if p.LatestPct != nil {
			g.Done = *p.LatestPct
		}
		if p.LatestNote != nil {
			g.Note = *p.LatestNote
		}
	}
	if g.Target > 0 {
		g.Percent = min(100, g.Done*100/g.Target)
	}
	if p.Met() {
		g.Pace = "met"
		return g
	}
	a, _ := time.Parse(domain.DateLayout, g.PeriodStart)
	b, _ := time.Parse(domain.DateLayout, g.PeriodEnd)
	t, _ := time.Parse(domain.DateLayout, today)
	total := b.Sub(a).Hours()/24 + 1
	// Whole days gone, so a Monday morning is never "behind" for the week.
	gone := t.Sub(a).Hours() / 24
	switch day := float64(g.Target) / total; {
	case float64(g.Done) < day*gone*0.85:
		g.Pace = "behind"
	case float64(g.Done) >= day*(gone+1): // past where the end of today should be
		g.Pace = "ahead"
	}
	return g
}

// GoalHistory returns a goal's periods, oldest first, each with its own target.
func (s *Service) GoalHistory(ctx context.Context, id string, limit int) ([]Goal, error) {
	today, loc := s.Today(ctx)
	goals, err := s.st.SeriesHistory(ctx, id)
	if err != nil {
		return nil, err
	}
	if len(goals) == 0 {
		g, err := s.st.GetGoal(ctx, id)
		if err != nil {
			return nil, err
		}
		goals = []domain.Goal{g}
	}
	if len(goals) > limit {
		goals = goals[len(goals)-limit:]
	}
	out := []Goal{}
	for _, g := range goals {
		p, err := s.st.GoalProgressFor(ctx, g, loc)
		if err != nil {
			return nil, err
		}
		out = append(out, goalView(p, today))
	}
	return out, nil
}

// UpdateGoal changes a goal's title or target, or records a percentage.
func (s *Service) UpdateGoal(ctx context.Context, id string, title *string, target, percent *int, note *string) error {
	// Settle what is over first: a new target is for the open period on.
	if err := s.Roll(ctx); err != nil {
		return err
	}
	if title != nil {
		t, err := cleanTitle(*title)
		if err != nil {
			return err
		}
		if _, err := s.st.PatchObject(ctx, id, store.Fields{"title": t}); err != nil {
			return err
		}
	}
	history, err := s.st.SeriesHistory(ctx, id)
	if err != nil {
		return err
	}
	if target != nil {
		if *target < 1 {
			return domain.Invalid("target_valid", "target", "a goal needs a target of at least 1")
		}
		if len(history) > 0 {
			err = s.st.SetSeriesTarget(ctx, id, *target)
		} else {
			_, err = s.st.UpdateGoal(ctx, id, store.GoalPatch{TargetCount: target}, s.Now())
		}
		if err != nil {
			return err
		}
	}
	if percent != nil || note != nil {
		if len(history) > 0 {
			return domain.Invalid("percent_series", "percent", "this goal counts by itself")
		}
		_, err = s.st.AppendGoalUpdate(ctx, domain.NewGoalUpdate{GoalID: id, ProgressPct: percent, Note: note, Source: domain.GoalUpdateByWeb}, s.Now())
	}
	return err
}
