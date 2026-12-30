package workspace

import (
	"cmp"
	"context"
	"errors"
	"slices"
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
	// Parts shares the block between several things; one part is the same as
	// giving object_id and category_id, and none makes it one thing again.
	Parts      *[]store.TimePart `json:"parts"`
	EventID    *string           `json:"event_id"`
	EventStart *string           `json:"event_start"` // original_start, for an event that repeats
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
	if in.Parts != nil {
		if err := s.applyParts(ctx, e, *in.Parts); err != nil {
			return err
		}
	} else if blank(in.ObjectID) != nil || blank(in.CategoryID) != nil {
		e.Parts = nil
	}
	if in.Note != nil {
		e.Note = *in.Note
	}
	if id := blank(in.EventID); id != nil {
		which := ""
		if in.EventStart != nil {
			which = *in.EventStart
		}
		i, err := s.Appearance(ctx, *id, which)
		if err != nil {
			return err
		}
		key := i.key()
		e.EventID, e.EventStart = id, &key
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

func (s *Service) applyParts(ctx context.Context, e *store.TimeEntry, parts []store.TimePart) error {
	keep := []store.TimePart{}
	for _, p := range parts {
		for _, v := range []**string{&p.ObjectID, &p.CategoryID} {
			if *v != nil && **v == "" {
				*v = nil
			}
		}
		if p.ObjectID == nil && p.CategoryID == nil {
			continue
		}
		if p.Share < 0 || p.Share > 100 {
			return domain.Invalid("share_valid", "parts", "a share is 1 for a little, 2 for some or 4 for most of it")
		}
		p.Share = max(p.Share, 1)
		if p.ObjectID != nil {
			if _, err := s.st.GetObject(ctx, *p.ObjectID); err != nil {
				return err
			}
			if p.CategoryID == nil {
				id, err := s.st.LastCategoryFor(ctx, *p.ObjectID)
				if err != nil {
					return err
				}
				p.CategoryID = id
			}
		}
		keep = append(keep, p)
	}
	if len(keep) > 20 {
		return domain.Invalid("parts_valid", "parts", "a block can hold at most 20 things")
	}
	e.Parts = nil
	if len(keep) == 1 {
		e.ObjectID, e.CategoryID = keep[0].ObjectID, keep[0].CategoryID
	} else if len(keep) > 1 {
		e.ObjectID, e.CategoryID, e.Parts = nil, nil, keep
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
	if err := s.snap(ctx, &e); err != nil {
		return e, err
	}
	e, err := s.st.PutTime(ctx, e)
	if err != nil {
		return e, err
	}
	_, end := e.Span(s.Now())
	e.Split(func(object, _ *string, _ float64) { err = errors.Join(err, s.evidence(ctx, object, end)) })
	return e, err
}

// snap closes an overlap of under a minute with a neighbour. Timers stop on the
// second and people type minutes, so "since 10:15" would otherwise be refused by
// the block that ended at 10:15:37.
func (s *Service) snap(ctx context.Context, e *store.TimeEntry) error {
	a, b := e.Span(s.Now())
	near, err := s.st.ListTime(ctx, a, b)
	if err != nil {
		return err
	}
	for _, n := range near {
		if n.ID == e.ID {
			continue
		}
		x, y := n.Span(s.Now())
		if !x.After(a) && y.Sub(a) < time.Minute && y.Before(b) {
			e.StartedAt = domain.FormatTime(y)
		} else if e.EndedAt != nil && !y.Before(b) && b.Sub(x) < time.Minute && x.After(a) {
			v := domain.FormatTime(x)
			e.EndedAt = &v
		}
	}
	return nil
}

// LogEvent records that an event went as planned: its time, up to now, less
// what is already accounted for. What was linked to it is what the time went on.
func (s *Service) LogEvent(ctx context.Context, id, original string) ([]store.TimeEntry, error) {
	i, err := s.Appearance(ctx, id, original)
	if err != nil {
		return nil, err
	}
	return s.logPlanned(ctx, i)
}

// LogDay records that every event of a day that has ended went as planned.
func (s *Service) LogDay(ctx context.Context, date string) ([]store.TimeEntry, error) {
	evs, err := s.Planned(ctx, date)
	if err != nil {
		return nil, err
	}
	out := []store.TimeEntry{}
	for _, e := range evs {
		got, err := s.logPlanned(ctx, e)
		if err != nil {
			return out, err
		}
		out = append(out, got...)
	}
	return out, nil
}

// Planned returns the events of a day that are over and have time nothing
// accounts for, shortest first: a meeting inside a shift is its own block, and
// the shift is what is left around it.
func (s *Service) Planned(ctx context.Context, date string) ([]Instance, error) {
	evs, err := s.Events(ctx, date, date)
	if err != nil {
		return nil, err
	}
	cals, err := s.st.ListCalendars(ctx)
	if err != nil {
		return nil, err
	}
	now, out := domain.FormatTime(s.Now()), []Instance{}
	for _, e := range evs {
		hidden := slices.ContainsFunc(cals, func(c store.Calendar) bool { return c.ID == e.CalendarID && !c.Visible })
		if e.AllDay || hidden || e.EndsAt > now {
			continue
		}
		free, logged, err := s.unlogged(ctx, e)
		if err != nil {
			return nil, err
		}
		if !logged && len(free) > 0 {
			out = append(out, e)
		}
	}
	long := func(i Instance) time.Duration {
		a, _ := domain.ParseTime(i.StartsAt)
		b, _ := domain.ParseTime(i.EndsAt)
		return b.Sub(a)
	}
	slices.SortStableFunc(out, func(a, b Instance) int { return cmp.Compare(long(a), long(b)) })
	return out, nil
}

// unlogged returns the stretches of an event, up to now, that nothing accounts
// for, leaving out slivers. logged is true once time was logged from it.
func (s *Service) unlogged(ctx context.Context, i Instance) (free []Gap, logged bool, err error) {
	a, _ := domain.ParseTime(i.StartsAt)
	b, _ := domain.ParseTime(i.EndsAt)
	if now := s.Now(); b.After(now) {
		b = now
	}
	if !b.After(a) {
		return nil, false, nil
	}
	entries, err := s.st.ListTime(ctx, a, b)
	if err != nil {
		return nil, false, err
	}
	add := func(x, y time.Time) {
		if y.Sub(x) >= 5*time.Minute || x.Equal(a) && y.Equal(b) {
			free = append(free, Gap{x, y})
		}
	}
	at := a
	for _, e := range entries {
		x, y := e.Span(b)
		add(at, x)
		if y.After(at) {
			at = y
		}
		logged = logged || e.EventID != nil && *e.EventID == i.EventID && e.EventStart != nil && *e.EventStart == i.key()
	}
	add(at, b)
	return free, logged, nil
}

func (s *Service) logPlanned(ctx context.Context, i Instance) ([]store.TimeEntry, error) {
	if i.AllDay {
		return nil, domain.Invalid("event_timed", "", "an all-day event has no hours to log")
	}
	free, _, err := s.unlogged(ctx, i)
	if err != nil {
		return nil, err
	}
	if len(free) == 0 {
		return nil, domain.Invalid("time_overlap", "", "that time is already logged, or has not come yet")
	}
	category, err := s.st.LastEventCategory(ctx, i.EventID)
	if err != nil {
		return nil, err
	}
	parts := []store.TimePart{}
	for _, d := range i.Done {
		parts = append(parts, store.TimePart{ObjectID: &d.ID, Share: 1})
	}
	if len(parts) == 0 && i.TaskID != nil {
		if _, err := s.st.GetObject(ctx, *i.TaskID); err == nil {
			parts = append(parts, store.TimePart{ObjectID: i.TaskID, Share: 1})
		}
	}
	for k := range parts {
		if parts[k].CategoryID, err = s.st.LastCategoryFor(ctx, *parts[k].ObjectID); err != nil {
			return nil, err
		}
		if parts[k].CategoryID == nil {
			parts[k].CategoryID = category
		}
	}
	out := []store.TimeEntry{}
	for _, g := range free {
		from, to := domain.FormatTime(g.From), domain.FormatTime(g.To)
		in := TimeInput{StartedAt: &from, EndedAt: &to, Note: &i.Title, EventID: &i.EventID, EventStart: &i.OriginalStart, Parts: &parts}
		if len(parts) == 0 {
			in.CategoryID = category
		}
		e, err := s.PutTime(ctx, "", in)
		if err != nil {
			return out, err
		}
		out = append(out, e)
	}
	return out, nil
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
