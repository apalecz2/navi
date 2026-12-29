package workspace

import (
	"context"
	"encoding/json"

	"github.com/aidenpaleczny/navi/internal/store"
)

// Starter lays out a small working map: enough to use today, and nothing that
// takes longer to delete than it would have taken to make.
func (s *Service) Starter(ctx context.Context) error {
	f := func(v float64) *float64 { return &v }
	str := func(v string) *string { return &v }
	area := func(title, color string, x, y float64) (*string, error) {
		o, err := s.CreateObject(ctx, "area", title, nil, Placement{X: f(x), Y: f(y), Color: &color})
		return &o.ID, err
	}
	health, err := area("Health", "#008a17", 0, 130)
	if err != nil {
		return err
	}
	work, err := area("Work", "#257de0", 300, 130)
	if err != nil {
		return err
	}
	if _, err = area("Life", "#f2a600", 600, 130); err != nil {
		return err
	}

	steps := func(names ...string) *[]store.Step {
		out := []store.Step{}
		for _, n := range names {
			sec := 60
			out = append(out, store.Step{Title: n, Kind: "check", Seconds: &sec})
		}
		return &out
	}
	stretch := []string{"Neck and shoulders", "Cat-cow", "Hip flexors", "Hamstrings"}
	morning, err := s.CreateHabit(ctx, HabitInput{Title: str("Morning stretch"), Schedule: json.RawMessage(`{"kind":"fixed","rrule":"FREQ=DAILY","at":"08:15"}`),
		Attrs: &HabitAttrs{Nag: "gentle", Tiny: "one minute of cat-cow"}, Steps: steps(stretch...)}, Placement{ParentID: health, X: f(0), Y: f(0)})
	if err != nil {
		return err
	}
	if _, err = s.CreateHabit(ctx, HabitInput{Title: str("Night stretch"), Schedule: json.RawMessage(`{"kind":"fixed","rrule":"FREQ=DAILY","at":"21:30"}`),
		Attrs: &HabitAttrs{Nag: "gentle", Tiny: "hamstrings only"}, Steps: steps(stretch...)}, Placement{ParentID: health, X: f(300), Y: f(0)}); err != nil {
		return err
	}
	reps, sec := 8, 45
	workout, err := s.CreateHabit(ctx, HabitInput{Title: str("Workout"), Schedule: json.RawMessage(`{"kind":"fuzzy","period":"week","count":3,"window":["17:00","20:00"]}`),
		Attrs: &HabitAttrs{Nag: "gentle", Tiny: "one set of anything"},
		Steps: &[]store.Step{{Title: "Squat", Kind: "strength", Sets: 3, Reps: &reps}, {Title: "Bench press", Kind: "strength", Sets: 3, Reps: &reps},
			{Title: "Row", Kind: "strength", Sets: 3, Reps: &reps}, {Title: "Plank", Kind: "timed", Sets: 2, Seconds: &sec}}}, Placement{ParentID: health, X: f(600), Y: f(0)})
	if err != nil {
		return err
	}
	goal, err := s.CreateGoal(ctx, GoalInput{Title: "10 health habits a week", Metric: "completions", ScopeID: health, Target: 10, Repeats: true, PeriodKind: "week"}, Placement{ParentID: health, X: f(0), Y: f(180)})
	if err != nil {
		return err
	}
	for _, id := range []string{morning, workout} {
		if _, err := s.st.CreateLink(ctx, id, goal, "supports"); err != nil {
			return err
		}
	}
	if _, err := s.CreateObject(ctx, "view", "Last few months", health, Placement{ParentID: health, X: f(0), Y: f(310), W: 560, H: 230, Props: json.RawMessage(`{"view":"heatmap"}`)}); err != nil {
		return err
	}
	if _, err := s.CreateObject(ctx, "view", "Board", work, Placement{ParentID: work, X: f(0), Y: f(0), W: 620, H: 320, Props: json.RawMessage(`{"view":"kanban"}`)}); err != nil {
		return err
	}
	if _, err := s.CreateObject(ctx, "view", "This week", nil, Placement{X: f(0), Y: f(330), W: 560, H: 290, Props: json.RawMessage(`{"view":"week"}`)}); err != nil {
		return err
	}
	if _, err := s.CreateObject(ctx, "view", "Where time went", nil, Placement{X: f(900), Y: f(460), W: 440, H: 270, Props: json.RawMessage(`{"view":"time"}`)}); err != nil {
		return err
	}
	if _, err := s.CreateObject(ctx, "view", "Today", nil, Placement{X: f(900), Y: f(0), W: 440, H: 440, Props: json.RawMessage(`{"view":"today"}`)}); err != nil {
		return err
	}
	if _, err := s.CreateObject(ctx, "view", "Goals", nil, Placement{X: f(580), Y: f(330), W: 290, H: 290, Props: json.RawMessage(`{"view":"goals"}`)}); err != nil {
		return err
	}
	_, err = s.SaveSettings(ctx, json.RawMessage(`{"onboarded":true}`))
	return err
}
