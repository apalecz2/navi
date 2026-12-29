package workspace

import (
	"context"
	"errors"
	"time"

	"github.com/aidenpaleczny/navi/internal/domain"
	"github.com/aidenpaleczny/navi/internal/store"
)

// TimeInput creates or changes a block of time.
type TimeInput struct {
	ObjectID   *string `json:"object_id"`
	CategoryID *string `json:"category_id"`
	StartedAt  *string `json:"started_at"`
	EndedAt    *string `json:"ended_at"`
	Note       *string `json:"note"`
}

// parseInstant takes a UTC stamp, any RFC 3339 time, or a naive local one.
func parseInstant(field, v string, loc *time.Location) (time.Time, error) {
	for _, layout := range []string{time.RFC3339, "2006-01-02T15:04:05.999Z07:00"} {
		if t, err := time.Parse(layout, v); err == nil {
			return t, nil
		}
	}
	for _, layout := range []string{"2006-01-02T15:04:05", "2006-01-02T15:04", "2006-01-02 15:04"} {
		if t, err := time.ParseInLocation(layout, v, loc); err == nil {
			return t, nil
		}
	}
	return time.Time{}, domain.Invalid("time_valid", field, "%s must be a time like 2026-01-31T14:30", field)
}

func (s *Service) applyTime(ctx context.Context, e *store.TimeEntry, in TimeInput) error {
	loc := s.Zone(ctx)
	blank := func(v *string) *string {
		if v == nil || *v == "" {
			return nil
		}
		return v
	}
	if in.ObjectID != nil {
		e.ObjectID = blank(in.ObjectID)
	}
	if in.CategoryID != nil {
		e.CategoryID = blank(in.CategoryID)
	}
	if in.Note != nil {
		e.Note = *in.Note
	}
	if in.StartedAt != nil {
		t, err := parseInstant("started_at", *in.StartedAt, loc)
		if err != nil {
			return err
		}
		e.StartedAt = domain.FormatTime(t)
	}
	if in.EndedAt != nil && *in.EndedAt != "" {
		t, err := parseInstant("ended_at", *in.EndedAt, loc)
		if err != nil {
			return err
		}
		if t.After(s.Now().Add(time.Minute)) {
			return domain.Invalid("time_future", "ended_at", "time can only be logged once it has passed")
		}
		v := domain.FormatTime(t)
		e.EndedAt = &v
	}
	if e.CategoryID == nil && e.ObjectID != nil {
		// Whatever this was filed under last time is the best guess going.
		id, err := s.st.LastCategoryFor(ctx, *e.ObjectID)
		if err != nil {
			return err
		}
		e.CategoryID = id
	}
	return nil
}

// StartTimer starts timing, ending whatever was running.
func (s *Service) StartTimer(ctx context.Context, in TimeInput) (store.TimeEntry, error) {
	at := s.Now()
	e := store.TimeEntry{}
	if err := s.applyTime(ctx, &e, in); err != nil {
		return e, err
	}
	if e.StartedAt != "" {
		at, _ = domain.ParseTime(e.StartedAt)
		if at.After(s.Now()) {
			return e, domain.Invalid("time_future", "started_at", "a timer cannot start in the future")
		}
	}
	prev, prevErr := s.st.RunningTimer(ctx)
	e, err := s.st.StartTimer(ctx, e, at)
	if err != nil {
		return e, err
	}
	if prevErr == nil {
		err = s.evidence(ctx, prev.ObjectID, at)
	}
	return e, err
}

// StopTimer ends the running timer, now or at an earlier moment: "I stopped an
// hour ago" is the usual way a forgotten timer gets fixed.
func (s *Service) StopTimer(ctx context.Context, at *string) error {
	when := s.Now()
	if at != nil && *at != "" {
		t, err := parseInstant("at", *at, s.Zone(ctx))
		if err != nil {
			return err
		}
		if t.After(when) {
			return domain.Invalid("time_future", "at", "a timer cannot stop in the future")
		}
		when = t
	}
	run, err := s.st.RunningTimer(ctx)
	if errors.Is(err, store.ErrNotFound) {
		return domain.Invalid("timer_running", "", "no timer is running")
	}
	if err != nil {
		return err
	}
	if err := s.st.StopTimer(ctx, when); err != nil {
		return err
	}
	return s.evidence(ctx, run.ObjectID, when)
}

// PutTime logs a finished block, or changes one.
func (s *Service) PutTime(ctx context.Context, id string, in TimeInput) (store.TimeEntry, error) {
	e := store.TimeEntry{}
	if id != "" {
		var err error
		if e, err = s.st.GetTime(ctx, id); err != nil {
			return e, err
		}
	}
	if err := s.applyTime(ctx, &e, in); err != nil {
		return e, err
	}
	if e.StartedAt == "" || (e.EndedAt == nil && id == "") {
		return e, domain.Invalid("time_bounds", "started_at", "a block needs a start and an end")
	}
	e, err := s.st.PutTime(ctx, e)
	if err != nil {
		return e, err
	}
	_, end := e.Span(s.Now())
	return e, s.evidence(ctx, e.ObjectID, end)
}

// evidence completes a habit whose day now has enough time logged against it.
func (s *Service) evidence(ctx context.Context, objectID *string, at time.Time) error {
	if objectID == nil {
		return nil
	}
	item, err := s.st.GetItem(ctx, *objectID)
	if errors.Is(err, store.ErrNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	need := ParseAttrs(item.Attrs).AutoMinutes
	if need == 0 {
		return nil
	}
	set, err := s.Settings(ctx)
	if err != nil {
		return err
	}
	loc := s.Zone(ctx)
	date := dayAt(at.Add(-time.Second), set, loc)
	from, to, err := dayRange(date, date, loc)
	if err != nil {
		return err
	}
	shift := time.Duration(set.DayStartHour) * time.Hour
	got, err := s.st.Measure(ctx, "minutes", objectID, from.Add(shift), to.Add(shift))
	if err != nil || got < need {
		return err
	}
	days, err := s.HabitDays(ctx, date, date)
	if err != nil {
		return err
	}
	for _, d := range days {
		if d.ItemID == *objectID && d.Status == "completed" {
			return nil
		}
	}
	return s.SetHabitDay(ctx, *objectID, date, "completed")
}

// Gap is time today that nothing accounts for, up to now.
type Gap struct {
	From time.Time
	To   time.Time
}

// OpenGap returns the stretch since the last logged block, not reaching back
// before the morning. ok is false while a timer runs.
func (s *Service) OpenGap(ctx context.Context) (Gap, bool, error) {
	now := s.Now()
	if _, err := s.st.RunningTimer(ctx); err == nil {
		return Gap{}, false, nil
	} else if !errors.Is(err, store.ErrNotFound) {
		return Gap{}, false, err
	}
	set, err := s.Settings(ctx)
	if err != nil {
		return Gap{}, false, err
	}
	local := now.In(s.Zone(ctx))
	wake, _ := time.Parse("15:04", set.MorningAt)
	from := time.Date(local.Year(), local.Month(), local.Day(), wake.Hour(), wake.Minute(), 0, 0, local.Location())
	last, ok, err := s.st.LastTimeEnd(ctx)
	if err != nil {
		return Gap{}, false, err
	}
	if ok && last.After(from) {
		from = last
	}
	return Gap{From: from, To: now}, now.After(from), nil
}
