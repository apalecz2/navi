package workspace

import (
	"cmp"
	"context"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/aidenpaleczny/navi/internal/domain"
	"github.com/aidenpaleczny/navi/internal/store"
)

// State is everything the app holds in memory: the whole tree and the standing
// of each thing in it, without note bodies or history.
type State struct {
	Rev         int64                `json:"rev"`
	Today       string               `json:"today"`
	Now         string               `json:"now"`
	TZ          string               `json:"tz"`
	Settings    Settings             `json:"settings"`
	Objects     []store.Object       `json:"objects"`
	Links       []store.Link         `json:"links"`
	Habits      []Habit              `json:"habits"`
	Goals       []Goal               `json:"goals"`
	Tasks       []store.Task         `json:"tasks"`
	Notes       []NoteBrief          `json:"notes"`
	Trackers    []store.Tracker      `json:"trackers"`
	Categories  []store.TimeCategory `json:"categories"`
	Calendars   []store.Calendar     `json:"calendars"`
	Conflicts   []store.SyncConflict `json:"conflicts"`
	Timer       *store.TimeEntry     `json:"timer"`
	PausedUntil *string              `json:"paused_until"`
}

// NoteBrief is a note without its body.
type NoteBrief struct {
	ID        string  `json:"id"`
	Excerpt   string  `json:"excerpt"`
	JournalOn *string `json:"journal_on"`
	UpdatedAt string  `json:"updated_at"`
}

// State reads it all.
func (s *Service) State(ctx context.Context) (State, error) {
	st := State{Rev: s.st.Rev(), Now: domain.FormatTime(s.Now())}
	var loc *time.Location
	st.Today, loc = s.Today(ctx)
	st.TZ = loc.String()
	var err error
	get := func(fn func() error) {
		if err == nil {
			err = fn()
		}
	}
	get(func() (e error) { st.Settings, e = s.Settings(ctx); return })
	get(func() (e error) { st.Objects, e = s.st.ListObjects(ctx); return })
	get(func() (e error) { st.Links, e = s.st.ListLinks(ctx); return })
	get(func() (e error) { st.Habits, e = s.Habits(ctx); return })
	get(func() (e error) { st.Goals, e = s.Goals(ctx); return })
	get(func() (e error) {
		if st.Tasks, e = s.st.ListTasks(ctx); e != nil {
			return e
		}
		// A repeat whose turn has not come is on no page and not on the map.
		later := map[string]bool{}
		st.Tasks = slices.DeleteFunc(st.Tasks, func(t store.Task) bool { later[t.ID] = t.Hidden(st.Today); return later[t.ID] })
		st.Objects = slices.DeleteFunc(st.Objects, func(o store.Object) bool { return later[o.ID] })
		return nil
	})
	get(func() (e error) { st.Categories, e = s.st.ListCategories(ctx); return })
	get(func() (e error) { st.Calendars, e = s.st.ListCalendars(ctx); return })
	get(func() (e error) { st.Conflicts, e = s.st.ListConflicts(ctx); return })
	get(func() error {
		notes, e := s.st.ListNotes(ctx)
		st.Notes = make([]NoteBrief, 0, len(notes))
		for _, n := range notes {
			st.Notes = append(st.Notes, NoteBrief{ID: n.ID, Excerpt: excerpt(n.Body, 280), JournalOn: n.JournalOn, UpdatedAt: n.UpdatedAt})
		}
		return e
	})
	get(func() (e error) {
		if st.Trackers, e = s.st.ListTrackers(ctx); e != nil {
			return e
		}
		logs, e := s.st.TrackerLogs(ctx, "", addDays(st.Today, -60), st.Today)
		for i := range st.Trackers {
			for _, l := range logs {
				if l.TrackerID == st.Trackers[i].ID {
					st.Trackers[i].Logs = append(st.Trackers[i].Logs, l)
				}
			}
		}
		return e
	})
	get(func() error {
		t, e := s.st.RunningTimer(ctx)
		if errors.Is(e, store.ErrNotFound) {
			return nil
		}
		st.Timer = &t
		return e
	})
	get(func() error {
		until, ok, e := s.st.GlobalPauseUntil(ctx)
		if ok && until.After(s.Now()) {
			v := domain.FormatTime(until)
			st.PausedUntil = &v
		}
		return e
	})
	return st, err
}

func excerpt(body string, n int) string {
	r := []rune(strings.TrimSpace(body))
	if len(r) > n {
		return string(r[:n]) + "…"
	}
	return string(r)
}

// Range is what happened, and what is planned, on a run of local dates.
type Range struct {
	From        string             `json:"from"`
	To          string             `json:"to"`
	HabitDays   []HabitDay         `json:"habit_days"`
	Events      []Instance         `json:"events"`
	Time        []store.TimeEntry  `json:"time"`
	StepLogs    []store.StepLog    `json:"step_logs"`
	TrackerLogs []store.TrackerLog `json:"tracker_logs"`
}

// Range reads local dates from..to inclusive.
func (s *Service) Range(ctx context.Context, from, to string) (Range, error) {
	r := Range{From: from, To: to}
	a, b, err := dayRange(from, to, s.Zone(ctx))
	if err != nil {
		return r, err
	}
	if to < from || to > addDays(from, 400) {
		return r, domain.Invalid("range_valid", "to", "a range covers at most 400 days")
	}
	if r.HabitDays, err = s.HabitDays(ctx, from, to); err != nil {
		return r, err
	}
	if r.Events, err = s.Events(ctx, from, to); err != nil {
		return r, err
	}
	// The night after the last day belongs to it until the day turns over.
	if r.Time, err = s.st.ListTime(ctx, a, b); err != nil {
		return r, err
	}
	if r.StepLogs, err = s.st.StepLogsFor(ctx, a, b); err != nil {
		return r, err
	}
	r.TrackerLogs, err = s.st.TrackerLogs(ctx, "", from, to)
	return r, err
}

// Hit is a search result.
type Hit struct {
	ID    string `json:"id"`
	Type  string `json:"type"`
	Title string `json:"title"`
	Path  string `json:"path"`
	Text  string `json:"text,omitempty"`
}

// Search finds objects by title, and notes and tasks by their text too. Every
// word has to appear; a title match ranks first.
func (s *Service) Search(ctx context.Context, q string, limit int) ([]Hit, error) {
	words := strings.Fields(strings.ToLower(q))
	if len(words) == 0 {
		return []Hit{}, nil
	}
	objs, err := s.st.ListObjects(ctx)
	if err != nil {
		return nil, err
	}
	body := map[string]string{}
	notes, err := s.st.ListNotes(ctx)
	if err != nil {
		return nil, err
	}
	for _, n := range notes {
		body[n.ID] = n.Body
	}
	tasks, err := s.st.ListTasks(ctx)
	if err != nil {
		return nil, err
	}
	for _, t := range tasks {
		body[t.ID] = t.Notes
	}
	by := map[string]store.Object{}
	for _, o := range objs {
		by[o.ID] = o
	}
	all := func(text string) bool {
		text = strings.ToLower(text)
		return !slices.ContainsFunc(words, func(w string) bool { return !strings.Contains(text, w) })
	}
	type scored struct {
		Hit
		rank int
	}
	var hits []scored
	for _, o := range objs {
		h := scored{Hit: Hit{ID: o.ID, Type: o.Type, Title: o.Title, Path: Path(by, o)}}
		switch {
		case o.Title == "":
			continue
		case strings.HasPrefix(strings.ToLower(o.Title), words[0]) && all(o.Title):
		case all(o.Title):
			h.rank = 1
		case all(o.Title + " " + body[o.ID]):
			h.rank = 2
			h.Text = around(body[o.ID], words[0])
		default:
			continue
		}
		hits = append(hits, h)
	}
	slices.SortStableFunc(hits, func(a, b scored) int { return cmp.Compare(a.rank, b.rank) })
	out := []Hit{}
	for i := 0; i < len(hits) && i < limit; i++ {
		out = append(out, hits[i].Hit)
	}
	return out, nil
}

func around(text, word string) string {
	r := []rune(text)
	i := strings.Index(strings.ToLower(text), word)
	if i < 0 || i > len(text) {
		return excerpt(text, 120)
	}
	at := len([]rune(text[:min(i, len(text))]))
	return strings.TrimSpace(string(r[max(0, at-40):min(len(r), at+80)]))
}

// Path names the containers an object is in, outermost first.
func Path(by map[string]store.Object, o store.Object) string {
	var parts []string
	for i := 0; o.ParentID != nil && i < 50; i++ {
		p, ok := by[*o.ParentID]
		if !ok {
			break
		}
		parts = append([]string{p.Title}, parts...)
		o = p
	}
	return strings.Join(parts, " / ")
}
