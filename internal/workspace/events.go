package workspace

import (
	"cmp"
	"context"
	"slices"
	"strings"
	"time"

	"github.com/teambition/rrule-go"

	"github.com/aidenpaleczny/navi/internal/domain"
	"github.com/aidenpaleczny/navi/internal/store"
)

// EventInput creates or changes a calendar event. Times are local wall time;
// for an all-day event only the dates are read, and the end is the last day.
type EventInput struct {
	Title      *string   `json:"title"`
	CalendarID *string   `json:"calendar_id"`
	Start      *string   `json:"start"`
	End        *string   `json:"end"`
	AllDay     *bool     `json:"all_day"`
	RRule      *string   `json:"rrule"`
	Location   *string   `json:"location"`
	Notes      *string   `json:"notes"`
	Reminders  *[]string `json:"reminders"`
	TaskID     *string   `json:"task_id"`
}

// Instance is one appearance of an event. Date and EndDate (inclusive) are set
// for all-day events, whose instants mean nothing outside their own zone.
type Instance struct {
	EventID       string   `json:"event_id"`
	CalendarID    string   `json:"calendar_id"`
	Title         string   `json:"title"`
	StartsAt      string   `json:"starts_at"`
	EndsAt        string   `json:"ends_at"`
	AllDay        bool     `json:"all_day"`
	Date          string   `json:"date,omitempty"`
	EndDate       string   `json:"end_date,omitempty"`
	Location      string   `json:"location"`
	Notes         string   `json:"notes"`
	Repeats       bool     `json:"repeats"`
	RRule         string   `json:"rrule"`
	OriginalStart string   `json:"original_start"`
	ReadOnly      bool     `json:"read_only"`
	TaskID        *string  `json:"task_id"`
	Reminders     []string `json:"reminders"`
	// Done is what was linked to this appearance.
	Done []store.EventLink `json:"done"`
}

// key names one appearance; an event that does not repeat needs no name.
func (i Instance) key() string {
	if i.Repeats {
		return i.OriginalStart
	}
	return ""
}

// Expand returns the appearances of events in [from, to), in order.
func Expand(events []store.Event, from, to time.Time) []Instance {
	out := []Instance{}
	for _, e := range events {
		start, err := domain.ParseTime(e.StartsAt)
		if err != nil {
			continue
		}
		end, err := domain.ParseTime(e.EndsAt)
		if err != nil {
			continue
		}
		loc, err := time.LoadLocation(e.TZ)
		if err != nil {
			loc = time.UTC
		}
		add := func(orig, a, b time.Time, title, location, notes string) {
			if !a.Before(to) || !b.After(from) && !(a.Equal(b) && !a.Before(from)) {
				return
			}
			in := Instance{EventID: e.ID, CalendarID: e.CalendarID, Title: title, StartsAt: domain.FormatTime(a), EndsAt: domain.FormatTime(b),
				AllDay: e.AllDay, Location: location, Notes: notes, Repeats: e.RRule != "", RRule: e.RRule, OriginalStart: domain.FormatTime(orig),
				ReadOnly: e.ReadOnly, TaskID: e.TaskID, Reminders: e.Reminders}
			if e.AllDay {
				in.Date = a.In(loc).Format(domain.DateLayout)
				in.EndDate = b.In(loc).Add(-time.Second).Format(domain.DateLayout)
			}
			out = append(out, in)
		}
		if e.RRule == "" {
			add(start, start, end, e.Title, e.Location, e.Notes)
			continue
		}
		moved := map[string]bool{}
		for _, o := range e.Overrides {
			moved[o.OriginalStart] = true
			a, errA := domain.ParseTime(o.StartsAt)
			b, errB := domain.ParseTime(o.EndsAt)
			orig, errO := domain.ParseTime(o.OriginalStart)
			if errA == nil && errB == nil && errO == nil {
				add(orig, a, b, o.Title, o.Location, o.Notes)
			}
		}
		for _, x := range e.Exdates {
			moved[x] = true
		}
		opt, err := rrule.StrToROptionInLocation(e.RRule, loc)
		if err != nil {
			continue
		}
		opt.Dtstart = start.In(loc)
		rule, err := rrule.NewRRule(*opt)
		if err != nil {
			continue
		}
		// Lengths are kept in wall time for all-day events, so a day across a
		// clock change is still a day.
		length := end.Sub(start)
		days := int(end.In(loc).Sub(start.In(loc)).Hours()/24 + 0.5)
		for _, a := range rule.Between(from.Add(-length-26*time.Hour), to, true) {
			if moved[domain.FormatTime(a)] {
				continue
			}
			b := a.Add(length)
			if e.AllDay {
				b = a.AddDate(0, 0, days)
			}
			add(a, a, b, e.Title, e.Location, e.Notes)
		}
	}
	slices.SortFunc(out, func(a, b Instance) int {
		return cmp.Or(cmp.Compare(a.StartsAt, b.StartsAt), cmp.Compare(a.EventID, b.EventID))
	})
	return out
}

// Events returns the appearances on local dates from..to inclusive.
func (s *Service) Events(ctx context.Context, from, to string) ([]Instance, error) {
	a, b, err := dayRange(from, to, s.Zone(ctx))
	if err != nil {
		return nil, err
	}
	// A day either side: an all-day event is stored at its own zone's midnight.
	evs, err := s.st.EventsTouching(ctx, a.AddDate(0, 0, -1), b.AddDate(0, 0, 1))
	if err != nil {
		return nil, err
	}
	out := slices.DeleteFunc(Expand(evs, a.AddDate(0, 0, -1), b.AddDate(0, 0, 1)), func(i Instance) bool {
		if i.AllDay {
			return i.Date > to || i.EndDate < from
		}
		return i.StartsAt >= domain.FormatTime(b) || i.EndsAt <= domain.FormatTime(a) && i.StartsAt < domain.FormatTime(a)
	})
	return out, s.fillDone(ctx, out)
}

// fillDone adds what was linked to each appearance.
func (s *Service) fillDone(ctx context.Context, out []Instance) error {
	links, err := s.st.EventLinks(ctx)
	if err != nil {
		return err
	}
	by := map[[2]string][]store.EventLink{}
	for _, l := range links {
		by[[2]string{l.EventID, l.OriginalStart}] = append(by[[2]string{l.EventID, l.OriginalStart}], l)
	}
	for i := range out {
		if out[i].Done = by[[2]string{out[i].EventID, out[i].key()}]; out[i].Done == nil {
			out[i].Done = []store.EventLink{}
		}
	}
	return nil
}

func (s *Service) applyEvent(ctx context.Context, e *store.Event, in EventInput) error {
	loc := s.Zone(ctx)
	if e.TZ == "" {
		e.TZ = loc.String()
	} else if l, err := time.LoadLocation(e.TZ); err == nil {
		loc = l
	}
	var err error
	if in.Title != nil {
		if e.Title, err = cleanTitle(*in.Title); err != nil {
			return err
		}
	}
	if in.AllDay != nil {
		e.AllDay = *in.AllDay
	}
	if in.Start != nil {
		start, err := eventTime("start", *in.Start, e.AllDay, loc, 0)
		if err != nil {
			return err
		}
		length := time.Hour
		if e.AllDay {
			length = 24 * time.Hour
		}
		if e.StartsAt != "" {
			a, _ := domain.ParseTime(e.StartsAt)
			b, _ := domain.ParseTime(e.EndsAt)
			length = b.Sub(a)
		}
		if e.RRule != "" && domain.FormatTime(start) != e.StartsAt {
			// Moving the anchor moves every repeat, so exceptions named by their
			// old start no longer name anything.
			e.Exdates, e.Overrides = nil, nil
		}
		e.StartsAt, e.EndsAt = domain.FormatTime(start), domain.FormatTime(start.Add(length))
	}
	if in.End != nil {
		end, err := eventTime("end", *in.End, e.AllDay, loc, 1)
		if err != nil {
			return err
		}
		e.EndsAt = domain.FormatTime(end)
	}
	if e.StartsAt == "" {
		return domain.Invalid("start_required", "start", "an event needs a start")
	}
	if e.EndsAt < e.StartsAt || e.AllDay && e.EndsAt == e.StartsAt {
		return domain.Invalid("event_order", "end", "an event cannot end before it starts")
	}
	if in.RRule != nil {
		rule := untilEndOfDay(*in.RRule, e.AllDay, loc)
		in.RRule = &rule
		if *in.RRule != "" {
			if _, err := rrule.StrToROption(*in.RRule); err != nil {
				return domain.Invalid("rrule_valid", "rrule", "that repeat rule is not valid")
			}
		}
		if e.RRule != *in.RRule {
			e.RRule, e.Exdates, e.Overrides = *in.RRule, nil, nil
		}
	}
	if in.Location != nil {
		e.Location = *in.Location
	}
	if in.Notes != nil {
		e.Notes = *in.Notes
	}
	if in.Reminders != nil {
		if e.Reminders, err = domain.CheckReminders(*in.Reminders); err != nil {
			return err
		}
	}
	if in.TaskID != nil {
		if e.TaskID = in.TaskID; *in.TaskID == "" {
			e.TaskID = nil
		}
	}
	return nil
}

// untilEndOfDay turns "until 1 May" on a timed event into the end of that day.
// Written as a bare date it would cut the last repeat off, and calendars refuse
// the mix of a timed start with a dated end.
func untilEndOfDay(rule string, allDay bool, loc *time.Location) string {
	parts := strings.Split(strings.TrimPrefix(rule, "RRULE:"), ";")
	for i, p := range parts {
		if v, ok := strings.CutPrefix(p, "UNTIL="); ok && len(v) == 8 && !allDay {
			if t, err := time.ParseInLocation("20060102", v, loc); err == nil {
				parts[i] = "UNTIL=" + t.AddDate(0, 0, 1).Add(-time.Second).UTC().Format("20060102T150405Z")
			}
		}
	}
	return strings.Join(parts, ";")
}

func eventTime(field, v string, allDay bool, loc *time.Location, endOffset int) (time.Time, error) {
	if allDay {
		if len(v) > 10 {
			v = v[:10]
		}
		t, err := parseDay(field, v, loc)
		return t.AddDate(0, 0, endOffset), err
	}
	if len(v) == 10 {
		return time.Time{}, domain.Invalid("time_required", field, "%s needs a time, or make the event all-day", field)
	}
	return parseInstant(field, v, loc)
}

// CreateEvent adds an event to the writable calendar.
func (s *Service) CreateEvent(ctx context.Context, in EventInput) (store.Event, error) {
	cals, err := s.st.ListCalendars(ctx)
	if err != nil {
		return store.Event{}, err
	}
	e := store.Event{Dirty: true}
	for _, c := range cals {
		if c.Writable && (e.CalendarID == "" || in.CalendarID != nil && *in.CalendarID == c.ID) {
			e.CalendarID = c.ID
		}
	}
	if in.Title == nil {
		in.Title = new(string)
	}
	if err := s.applyEvent(ctx, &e, in); err != nil {
		return e, err
	}
	e, err = s.st.PutEvent(ctx, e)
	s.eventChanged(err)
	return e, err
}

func (s *Service) eventChanged(err error) {
	if err == nil && s.OnEventChange != nil {
		s.OnEventChange()
	}
}

func (s *Service) editable(ctx context.Context, id string) (store.Event, error) {
	e, err := s.st.GetEvent(ctx, id)
	if err == nil && e.ReadOnly {
		err = domain.Invalid("event_read_only", "", "this event can only be changed in the calendar it came from")
	}
	return e, err
}

// UpdateEvent changes an event. With original set, only that repeat changes.
func (s *Service) UpdateEvent(ctx context.Context, id, original string, in EventInput) (store.Event, error) {
	s.EventMu.Lock()
	defer s.EventMu.Unlock()
	e, err := s.editable(ctx, id)
	if err != nil {
		return e, err
	}
	was := e
	if original == "" || e.RRule == "" {
		if err := s.applyEvent(ctx, &e, in); err != nil {
			return e, err
		}
	} else {
		orig, err := parseInstant("original_start", original, time.UTC)
		if err != nil {
			return e, err
		}
		a, _ := domain.ParseTime(e.StartsAt)
		b, _ := domain.ParseTime(e.EndsAt)
		one := e
		one.RRule, one.Exdates, one.Overrides = "", nil, nil
		one.StartsAt, one.EndsAt = domain.FormatTime(orig), domain.FormatTime(orig.Add(b.Sub(a)))
		key := domain.FormatTime(orig)
		if i := slices.IndexFunc(e.Overrides, func(o store.EventOverride) bool { return o.OriginalStart == key }); i >= 0 {
			o := e.Overrides[i]
			one.Title, one.StartsAt, one.EndsAt, one.Location, one.Notes = o.Title, o.StartsAt, o.EndsAt, o.Location, o.Notes
			e.Overrides = slices.Delete(e.Overrides, i, i+1)
		}
		in.RRule, in.AllDay = nil, nil
		if err := s.applyEvent(ctx, &one, in); err != nil {
			return e, err
		}
		e.Overrides = append(e.Overrides, store.EventOverride{OriginalStart: key, Title: one.Title, StartsAt: one.StartsAt, EndsAt: one.EndsAt, Location: one.Location, Notes: one.Notes})
	}
	e.Dirty = true
	if e, err = s.st.PutEvent(ctx, e); err == nil {
		err = s.rekey(ctx, was, e)
	}
	s.eventChanged(err)
	return e, err
}

// LinkEvent records that something was done during one appearance of an event,
// or takes that back. It works on calendars Navi only reads: the link is Navi's.
func (s *Service) LinkEvent(ctx context.Context, id, original, objectID string, on bool) error {
	i, err := s.Appearance(ctx, id, original)
	if err != nil {
		return err
	}
	return s.st.SetEventLink(ctx, id, i.key(), objectID, on)
}

// Appearance returns one appearance of an event. original says which, and only
// an event that repeats needs it.
func (s *Service) Appearance(ctx context.Context, id, original string) (Instance, error) {
	e, err := s.st.GetEvent(ctx, id)
	if err != nil {
		return Instance{}, err
	}
	if e.RRule == "" {
		original = e.StartsAt
	} else if original == "" {
		return Instance{}, domain.Invalid("original_required", "original_start", "this event repeats, so say which day with original_start")
	}
	at, err := parseInstant("original_start", original, s.Zone(ctx))
	if err != nil {
		return Instance{}, err
	}
	all := Expand([]store.Event{e}, at.AddDate(-1, 0, 0), at.AddDate(1, 0, 0))
	i := slices.IndexFunc(all, func(i Instance) bool { return i.OriginalStart == domain.FormatTime(at) })
	if i < 0 {
		return Instance{}, domain.Invalid("original_valid", "original_start", "this event does not happen then")
	}
	err = s.fillDone(ctx, all[i:i+1])
	return all[i], err
}

// rekey keeps links with their appearance when a whole event moves, or starts or
// stops repeating.
func (s *Service) rekey(ctx context.Context, was, is store.Event) error {
	if was.StartsAt == is.StartsAt && (was.RRule == "") == (is.RRule == "") {
		return nil
	}
	loc, err := time.LoadLocation(is.TZ)
	if err != nil {
		loc = time.UTC
	}
	a, _ := domain.ParseTime(was.StartsAt)
	b, _ := domain.ParseTime(is.StartsAt)
	a, b = a.In(loc), b.In(loc)
	day := func(t time.Time) time.Time { return time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, time.UTC) }
	days := int(day(b).Sub(day(a)).Hours() / 24)
	return s.st.MoveEventKeys(ctx, is.ID, func(k string) string {
		if is.RRule == "" {
			return ""
		}
		if k == "" {
			return is.StartsAt
		}
		t, err := domain.ParseTime(k)
		if err != nil {
			return k
		}
		t = t.In(loc)
		return domain.FormatTime(time.Date(t.Year(), t.Month(), t.Day()+days, b.Hour(), b.Minute(), b.Second(), 0, loc))
	})
}

// DeleteEvent removes an event, or one repeat of it. The row stays as a marker
// until the other calendar has heard.
func (s *Service) DeleteEvent(ctx context.Context, id, original string) error {
	s.EventMu.Lock()
	defer s.EventMu.Unlock()
	e, err := s.editable(ctx, id)
	if err != nil {
		return err
	}
	if original != "" && e.RRule != "" {
		orig, err := parseInstant("original_start", original, time.UTC)
		if err != nil {
			return err
		}
		key := domain.FormatTime(orig)
		e.Overrides = slices.DeleteFunc(e.Overrides, func(o store.EventOverride) bool { return o.OriginalStart == key })
		e.Exdates = append(e.Exdates, key)
	} else if e.Href == nil {
		// Never sent anywhere, so there is nobody to tell.
		err := s.st.PurgeEvent(ctx, id)
		s.eventChanged(err)
		return err
	} else {
		now := domain.FormatTime(s.Now())
		e.DeletedAt = &now
	}
	e.Dirty = true
	_, err = s.st.PutEvent(ctx, e)
	s.eventChanged(err)
	return err
}
