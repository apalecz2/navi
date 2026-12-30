// Package workspace is the one set of rules behind every surface: the web app,
// the Telegram buttons, the coach and the MCP server all call this Service, so
// a habit ticked in any of them means the same thing.
package workspace

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/aidenpaleczny/navi/internal/defaults"
	"github.com/aidenpaleczny/navi/internal/domain"
	"github.com/aidenpaleczny/navi/internal/materializer"
	"github.com/aidenpaleczny/navi/internal/schedule"
	"github.com/aidenpaleczny/navi/internal/store"
)

// Service is safe for concurrent use.
type Service struct {
	st        *store.Store
	mat       *materializer.Materializer
	table     *defaults.Table
	defaultTZ *time.Location
	log       *slog.Logger

	// Now is the clock. Tests move it.
	Now func() time.Time

	// OnEventChange, when set, is called after a calendar change made here, so
	// a sync can run at once instead of on its next poll.
	OnEventChange func()

	// EventMu is held while an event is read, changed and written, here and in
	// the calendar sync, so neither can write back a copy the other has made
	// stale.
	EventMu sync.Mutex

	rollMu sync.Mutex
	rolled string
}

// New returns a Service.
func New(st *store.Store, mat *materializer.Materializer, table *defaults.Table, defaultTZ *time.Location, log *slog.Logger) *Service {
	return &Service{st: st, mat: mat, table: table, defaultTZ: defaultTZ, log: log, Now: time.Now}
}

// Store exposes the store for reads that need no rules.
func (s *Service) Store() *store.Store { return s.st }

// Settings are the owner's preferences. Every field has a working default.
type Settings struct {
	MorningAt string `json:"morning_at"`
	EveningAt string `json:"evening_at"`
	QuietFrom string `json:"quiet_from"`
	QuietTo   string `json:"quiet_to"`
	// DayStartHour is when "today" turns over. Before it, 00:30 is still last
	// night, which is where a late stretch belongs.
	DayStartHour int `json:"day_start_hour"`
	WeekStart    int `json:"week_start"` // 0 Sunday, 1 Monday
	// MaxNudges caps the extra messages a day: follow-ups, check-ins about
	// time, comebacks. Reminders set for a time are not counted.
	MaxNudges     int    `json:"max_nudges"`
	MorningPlan   bool   `json:"morning_plan"`
	Evening       bool   `json:"evening"`
	WeeklyReview  bool   `json:"weekly_review"`
	TimeCheckins  bool   `json:"time_checkins"`
	CheckinHours  int    `json:"checkin_hours"`
	Comebacks     bool   `json:"comebacks"`
	OfferTime     bool   `json:"offer_time"` // after a tick, offer to log the time before it
	Units         string `json:"units"`      // kg or lb
	WakingMinutes int    `json:"waking_minutes"`
	Onboarded     bool   `json:"onboarded"`
	TZ            string `json:"tz"` // empty follows DEFAULT_TZ
}

// DefaultSettings is what a new install runs on.
func DefaultSettings() Settings {
	return Settings{
		MorningAt: "08:00", EveningAt: "21:00", QuietFrom: "22:30", QuietTo: "07:00",
		DayStartHour: 4, WeekStart: 1, MaxNudges: 5,
		MorningPlan: true, Evening: true, WeeklyReview: true, TimeCheckins: true, CheckinHours: 3, Comebacks: true, OfferTime: true,
		Units: "lb", WakingMinutes: 16 * 60,
	}
}

// Settings returns the stored preferences over the defaults.
func (s *Service) Settings(ctx context.Context) (Settings, error) {
	set := DefaultSettings()
	if err := s.st.LoadJSON(ctx, store.SettingsKey, &set); err != nil {
		return set, err
	}
	name, ok, err := s.st.CurrentTZ(ctx)
	if ok {
		set.TZ = name
	}
	return set, err
}

var hhmm = regexp.MustCompile(`^([01]\d|2[0-3]):[0-5]\d$`)

// SaveSettings merges a partial JSON document into the preferences.
func (s *Service) SaveSettings(ctx context.Context, patch json.RawMessage) (Settings, error) {
	set, err := s.Settings(ctx)
	if err != nil {
		return set, err
	}
	oldTZ := set.TZ
	if err := json.Unmarshal(patch, &set); err != nil {
		return set, domain.Invalid("settings_valid", "", "settings are not valid JSON")
	}
	for name, v := range map[string]string{"morning_at": set.MorningAt, "evening_at": set.EveningAt, "quiet_from": set.QuietFrom, "quiet_to": set.QuietTo} {
		if !hhmm.MatchString(v) {
			return set, domain.Invalid("settings_time", name, "%s must be a time like 21:00", name)
		}
	}
	if set.DayStartHour < 0 || set.DayStartHour > 11 || set.WeekStart < 0 || set.WeekStart > 1 || set.MaxNudges < 0 || set.CheckinHours < 1 || (set.Units != "kg" && set.Units != "lb") {
		return set, domain.Invalid("settings_range", "", "a setting is out of range")
	}
	if set.TZ != oldTZ && set.TZ != "" {
		if _, err := schedule.LoadLocation(set.TZ); err != nil {
			return set, err
		}
		if err := s.st.SetCurrentTZ(ctx, set.TZ); err != nil {
			return set, err
		}
		// Floating habits move with the clock.
		if _, err := s.mat.All(ctx); err != nil {
			return set, err
		}
	}
	return set, s.st.SaveJSON(ctx, store.SettingsKey, set)
}

// Zone returns the owner's current time zone.
func (s *Service) Zone(ctx context.Context) *time.Location {
	z, err := schedule.LoadZones(ctx, s.st, s.defaultTZ)
	if err != nil {
		return s.defaultTZ
	}
	return z.Local()
}

// Today returns the date the owner would say it is, and the zone it is in.
func (s *Service) Today(ctx context.Context) (string, *time.Location) {
	loc := s.Zone(ctx)
	set, err := s.Settings(ctx)
	if err != nil {
		set = DefaultSettings()
	}
	return dayAt(s.Now(), set, loc), loc
}

func dayAt(t time.Time, set Settings, loc *time.Location) string {
	return t.In(loc).Add(-time.Duration(set.DayStartHour) * time.Hour).Format(domain.DateLayout)
}

// parseDay reads a local date.
func parseDay(field, v string, loc *time.Location) (time.Time, error) {
	t, err := time.ParseInLocation(domain.DateLayout, v, loc)
	if err != nil {
		return t, domain.Invalid("date_valid", field, "%s must be a date like 2026-01-31", field)
	}
	return t, nil
}

func addDays(date string, n int) string {
	t, _ := time.Parse(domain.DateLayout, date)
	return t.AddDate(0, 0, n).Format(domain.DateLayout)
}

// WeekOf returns the first day of the week a date is in.
func WeekOf(date string, weekStart int) string {
	t, _ := time.Parse(domain.DateLayout, date)
	return t.AddDate(0, 0, -((int(t.Weekday()) - weekStart + 7) % 7)).Format(domain.DateLayout)
}

// EnsureHome makes sure the map has the two places the app itself files things.
func (s *Service) EnsureHome(ctx context.Context) error {
	ctx = store.WithActor(ctx, "system")
	objs, err := s.st.ListObjects(ctx)
	if err != nil {
		return err
	}
	for _, home := range []struct{ key, title, color string }{{"inbox", "Inbox", "#8a94a6"}, {"journal", "Journal", "#00b894"}} {
		if slices.ContainsFunc(objs, func(o store.Object) bool { return o.Type == "area" && propTrue(o.Props, home.key) }) {
			continue
		}
		color := home.color
		if _, err := s.st.CreateObject(ctx, store.NewObject{Type: "area", Title: home.title, Color: &color, Props: json.RawMessage(`{"` + home.key + `":true}`)}); err != nil {
			return err
		}
	}
	return nil
}

func propTrue(raw json.RawMessage, key string) bool {
	m := map[string]any{}
	_ = json.Unmarshal(raw, &m)
	v, _ := m[key].(bool)
	return v
}

// --- objects ---

// Placement is where a new thing goes. Everything is optional: with no parent
// it lands in the Inbox or on the top map, and with no x and y in a free spot.
type Placement struct {
	ParentID *string         `json:"parent_id"`
	X        *float64        `json:"x"`
	Y        *float64        `json:"y"`
	W        float64         `json:"w"`
	H        float64         `json:"h"`
	Color    *string         `json:"color"`
	Props    json.RawMessage `json:"props"`
}

func (p Placement) object(title string) store.NewObject {
	if p.ParentID != nil && *p.ParentID == "" {
		p.ParentID = nil
	}
	return store.NewObject{Title: title, ParentID: p.ParentID, X: p.X, Y: p.Y, W: p.W, H: p.H, Color: p.Color, Props: p.Props}
}

func cleanTitle(v string) (string, error) {
	v = domain.Tidy(v)
	if v == "" {
		return "", domain.Invalid("title_required", "title", "a title is required")
	}
	if len(v) > 500 {
		return "", domain.Invalid("title_length", "title", "a title can be at most 500 characters")
	}
	return v, nil
}

// PlainTypes are the objects with no data of their own.
var PlainTypes = []string{"area", "project", "text", "shape", "view", "shortcut"}

// CreateObject makes a container, a label, a shape, a view or a shortcut.
func (s *Service) CreateObject(ctx context.Context, typ, title string, target *string, p Placement) (store.Object, error) {
	if !slices.Contains(PlainTypes, typ) {
		return store.Object{}, domain.Invalid("type_valid", "type", "type %q is not one of %s", typ, strings.Join(PlainTypes, ", "))
	}
	switch typ {
	case "area", "project":
		var err error
		if title, err = cleanTitle(title); err != nil {
			return store.Object{}, err
		}
	case "view", "shortcut":
		title = domain.Tidy(title)
	}
	n := p.object(title)
	n.Type, n.TargetID = typ, target
	return s.st.CreateObject(ctx, n)
}

// PatchObjects changes place, title, nesting or look, as one undoable step.
func (s *Service) PatchObjects(ctx context.Context, patches map[string]store.Fields, ret string) (store.Object, error) {
	for id, f := range patches {
		if t, ok := f["title"].(string); ok {
			f["title"] = strings.TrimSpace(t)
			// Labels are drawn as typed. Anything else is named.
			if o, err := s.st.GetObject(ctx, id); err == nil && o.Type != "text" && o.Type != "shape" {
				f["title"] = domain.Tidy(t)
			}
		}
		if p, ok := f["props"]; ok {
			b, err := json.Marshal(p)
			if err != nil {
				return store.Object{}, domain.Invalid("props_valid", "props", "props must be JSON")
			}
			f["props"] = string(b)
		}
		if p, ok := f["parent_id"].(string); ok && p == "" {
			f["parent_id"] = nil
		}
		delete(f, "archived_at") // Archive and Undo own this
	}
	return s.st.PatchObjects(ctx, patches, ret)
}

// Archive hides an object and everything in it. Habits among them stop.
func (s *Service) Archive(ctx context.Context, id string) error {
	ids, err := s.st.ArchiveObject(ctx, id)
	if err != nil {
		return err
	}
	return s.replan(ctx, ids)
}

// Undo reverses the last map or task change, Redo reapplies it, and an explicit
// batch reverses that one.
func (s *Service) Undo(ctx context.Context, batch string) error {
	ids, err := func() ([]string, error) {
		if batch != "" {
			return s.st.UndoBatch(ctx, batch)
		}
		return s.st.Undo(ctx)
	}()
	return s.afterReplay(ctx, ids, err)
}

// Redo is Undo's other direction.
func (s *Service) Redo(ctx context.Context) error {
	ids, err := s.st.Redo(ctx)
	return s.afterReplay(ctx, ids, err)
}

func (s *Service) afterReplay(ctx context.Context, ids []string, err error) error {
	if errors.Is(err, store.ErrNothingToUndo) {
		return domain.Invalid("nothing_to_undo", "", "there is nothing left to undo")
	}
	if err != nil {
		return err
	}
	return s.replan(ctx, ids)
}

// replan rebuilds the upcoming rows of any habit among ids, after an archive or
// an undo changed whether it should have any.
func (s *Service) replan(ctx context.Context, ids []string) error {
	for _, id := range ids {
		if _, err := s.mat.Item(ctx, id); err != nil && !errors.Is(err, store.ErrNotFound) {
			return fmt.Errorf("workspace: re-plan %s: %w", id, err)
		}
	}
	return nil
}

// --- tasks ---

// TaskInput creates or changes a task; nil fields are left alone.
type TaskInput struct {
	Title           *string   `json:"title"`
	Status          *string   `json:"status"`
	Priority        *int      `json:"priority"`
	EstimateMinutes *int      `json:"estimate_minutes"`
	DueOn           *string   `json:"due_on"`
	DueTime         *string   `json:"due_time"`
	FocusOn         *string   `json:"focus_on"`
	Notes           *string   `json:"notes"`
	Repeat          *string   `json:"repeat"`    // a repeat rule; empty stops it
	Reminders       *[]string `json:"reminders"` // see domain.CheckReminders
}

// TaskStatuses in board order.
var TaskStatuses = []string{"backlog", "todo", "doing", "waiting", "done", "dropped"}

func (in TaskInput) fields() (store.Fields, error) {
	f := store.Fields{}
	if in.Status != nil {
		if !slices.Contains(TaskStatuses, *in.Status) {
			return nil, domain.Invalid("status_valid", "status", "status must be one of %s", strings.Join(TaskStatuses, ", "))
		}
		f["status"] = *in.Status
	}
	if in.Priority != nil {
		if *in.Priority < 0 || *in.Priority > 3 {
			return nil, domain.Invalid("priority_valid", "priority", "priority is 0 (none) to 3 (high)")
		}
		f["priority"] = *in.Priority
	}
	if in.EstimateMinutes != nil {
		f["estimate_minutes"] = *in.EstimateMinutes
		if *in.EstimateMinutes <= 0 {
			f["estimate_minutes"] = nil
		}
	}
	for name, v := range map[string]*string{"due_on": in.DueOn, "focus_on": in.FocusOn} {
		if v == nil {
			continue
		}
		if f[name] = nil; *v != "" {
			if _, err := parseDay(name, *v, time.UTC); err != nil {
				return nil, err
			}
			f[name] = *v
		}
	}
	if in.DueTime != nil {
		if f["due_time"] = nil; *in.DueTime != "" {
			if !hhmm.MatchString(*in.DueTime) {
				return nil, domain.Invalid("time_valid", "due_time", "due_time must be a time like 14:30")
			}
			f["due_time"] = *in.DueTime
		}
	}
	if in.DueOn != nil && *in.DueOn == "" {
		f["due_time"] = nil
	}
	if in.Notes != nil {
		f["notes"] = *in.Notes
	}
	if in.Reminders != nil {
		rules, err := domain.CheckReminders(*in.Reminders)
		if err != nil {
			return nil, err
		}
		f["reminders"] = jsonText(rules)
	}
	return f, nil
}

func jsonText(v []string) string {
	b, _ := json.Marshal(v)
	return string(b)
}

// timing settles what a change to a task's date means for its repeat and its
// reminders. cur is the task as it stands; the zero Task for a new one.
func (s *Service) timing(ctx context.Context, cur store.Task, in TaskInput, f store.Fields) error {
	after := func(name string, was *string) string {
		if v, ok := f[name]; ok {
			str, _ := v.(string)
			return str
		}
		if was == nil {
			return ""
		}
		return *was
	}
	today, _ := s.Today(ctx)
	due := after("due_on", cur.DueOn)
	if in.Repeat != nil {
		rule, err := domain.CleanRepeat(*in.Repeat, due, today)
		if err != nil {
			return err
		}
		if f["repeat"] = rule; rule != "" && due == "" {
			due, _ = domain.NextRepeat(rule, today, today)
			f["due_on"] = due
		}
	} else if cur.Repeat != "" && due == "" {
		f["repeat"] = "" // nothing left to count from
	}
	if due != "" && after("due_time", cur.DueTime) != "" && cur.DueTime == nil && in.Reminders == nil && len(cur.Reminders) == 0 {
		// A time with no reminder of its own is still a time to be told about.
		f["reminders"] = jsonText([]string{"m:0"})
	}
	if cur.DueTime != nil && after("due_time", cur.DueTime) == "" && in.Reminders == nil {
		f["reminders"] = jsonText(domain.WithoutTime(cur.Reminders))
	}
	return nil
}

// next is the fields of the task that follows a finished repeating one.
func (s *Service) next(ctx context.Context, t store.Task) (store.Fields, error) {
	if t.DueOn == nil {
		return nil, nil
	}
	set, err := s.Settings(ctx)
	if err != nil {
		return nil, err
	}
	today, _ := s.Today(ctx)
	from := addDays(*t.DueOn, 1)
	if from < today {
		// Late. A weekly one is owed again this week; a daily one, tomorrow.
		if from = today; domain.Appears(t.Repeat, *t.DueOn, set.WeekStart) == *t.DueOn {
			from = addDays(today, 1)
		}
	}
	due, ok := domain.NextRepeat(t.Repeat, *t.DueOn, from)
	if !ok {
		return nil, nil
	}
	rules := slices.DeleteFunc(slices.Clone(t.Reminders), func(r string) bool { return strings.HasPrefix(r, "at:") })
	f := store.Fields{"repeat": t.Repeat, "due_on": due, "appears_on": domain.Appears(t.Repeat, due, set.WeekStart), "priority": t.Priority, "notes": t.Notes, "reminders": jsonText(rules)}
	if t.DueTime != nil {
		f["due_time"] = *t.DueTime
	}
	if t.EstimateMinutes != nil {
		f["estimate_minutes"] = *t.EstimateMinutes
	}
	return f, nil
}

// CreateTask adds a task.
func (s *Service) CreateTask(ctx context.Context, in TaskInput, p Placement) (store.Task, error) {
	title := ""
	if in.Title != nil {
		title = *in.Title
	}
	title, err := cleanTitle(title)
	if err != nil {
		return store.Task{}, err
	}
	f, err := in.fields()
	if err != nil {
		return store.Task{}, err
	}
	if err := s.timing(ctx, store.Task{}, in, f); err != nil {
		return store.Task{}, err
	}
	if f["status"] == "done" {
		f["completed_at"] = domain.FormatTime(s.Now())
	}
	o := p.object(title)
	if f["repeat"] != nil && f["repeat"] != "" {
		o.ID = domain.NewID()
		f["series_id"] = o.ID
	}
	return s.st.CreateTask(ctx, o, f)
}

// CaptureTask adds a task from a line typed the way a person would say it:
// "call the bank tomorrow 2pm #work". A place that does not exist stays in the
// title, so nothing typed is lost.
func (s *Service) CaptureTask(ctx context.Context, line, notes string) (store.Task, error) {
	now := s.Now().In(s.Zone(ctx))
	c := domain.Capture(line, now.Format(domain.DateLayout), now.Format("15:04"))
	in := TaskInput{Title: &c.Title, Notes: &notes}
	set := func(to **string, v string) {
		if v != "" {
			*to = &v
		}
	}
	set(&in.DueOn, c.DueOn)
	set(&in.DueTime, c.DueTime)
	set(&in.FocusOn, c.FocusOn)
	set(&in.Repeat, c.Repeat)
	if c.Priority > 0 {
		in.Priority = &c.Priority
	}
	if c.EstimateMinutes > 0 {
		in.EstimateMinutes = &c.EstimateMinutes
	}
	p := Placement{}
	if c.Within != "" {
		objs, err := s.st.ListObjects(ctx)
		if err != nil {
			return store.Task{}, err
		}
		i := slices.IndexFunc(objs, func(o store.Object) bool {
			return (o.Type == "area" || o.Type == "project") && strings.HasPrefix(strings.ToLower(o.Title), c.Within)
		})
		if i >= 0 {
			p.ParentID = &objs[i].ID
		} else {
			c.Title += " #" + strings.ReplaceAll(c.Within, " ", "_")
		}
	}
	if c.Title == "" { // only a date was typed; the words are the title after all
		c.Title = line
	}
	return s.CreateTask(ctx, in, p)
}

// UpdateTask changes a task.
func (s *Service) UpdateTask(ctx context.Context, id string, in TaskInput) (store.Task, error) {
	cur, err := s.st.GetTask(ctx, id)
	if err != nil {
		return store.Task{}, err
	}
	f, err := in.fields()
	if err != nil {
		return store.Task{}, err
	}
	if err := s.timing(ctx, cur, in, f); err != nil {
		return store.Task{}, err
	}
	if f["repeat"] != nil && f["repeat"] != "" && cur.SeriesID == nil {
		f["series_id"] = id
	}
	if in.Title != nil {
		title, err := cleanTitle(*in.Title)
		if err != nil {
			return store.Task{}, err
		}
		if _, err := s.st.PatchObject(ctx, id, store.Fields{"title": title}); err != nil {
			return store.Task{}, err
		}
	}
	and := store.Follow{}
	if in.Status != nil && cur.Repeat != "" {
		closed := *in.Status == "done" || *in.Status == "dropped"
		if closed && cur.Open() {
			if and.Next, err = s.next(ctx, cur); err != nil {
				return store.Task{}, err
			}
		}
		and.Reopen = !closed && !cur.Open()
	}
	return s.st.PatchTask(ctx, id, f, and)
}

// --- notes and trackers ---

// CreateNote adds a page.
func (s *Service) CreateNote(ctx context.Context, title, body string, p Placement) (store.Note, error) {
	title, err := cleanTitle(title)
	if err != nil {
		return store.Note{}, err
	}
	return s.st.CreateNote(ctx, p.object(title), body)
}

// Journal returns a day's page. Without create, a day never written about is
// ErrNotFound rather than a new empty page.
func (s *Service) Journal(ctx context.Context, date string, create bool) (store.Note, error) {
	d, err := parseDay("date", date, time.UTC)
	if err != nil {
		return store.Note{}, err
	}
	return s.st.Journal(ctx, date, d.Format("Mon, Jan 2 2006"), create)
}

// AppendJournal adds a line to a day's page.
func (s *Service) AppendJournal(ctx context.Context, date, line string) (store.Note, error) {
	n, err := s.Journal(ctx, date, true)
	if err != nil {
		return n, err
	}
	if err := s.st.AppendNote(ctx, n.ID, line); err != nil {
		return n, err
	}
	return s.st.GetNote(ctx, n.ID)
}

// CreateTracker adds a number to record daily.
func (s *Service) CreateTracker(ctx context.Context, title string, t store.Tracker, p Placement) (store.Tracker, error) {
	title, err := cleanTitle(title)
	if err != nil {
		return t, err
	}
	if t.Direction != "" && t.Direction != "up" && t.Direction != "down" {
		return t, domain.Invalid("direction_valid", "direction", "direction is up or down")
	}
	return s.st.CreateTracker(ctx, p.object(title), t)
}

// LogTracker records a day's number.
func (s *Service) LogTracker(ctx context.Context, id, date string, value *float64, note string) error {
	if _, err := parseDay("date", date, time.UTC); err != nil {
		return err
	}
	if today, _ := s.Today(ctx); date > today {
		return domain.Invalid("date_future", "date", "that day has not happened yet")
	}
	return s.st.LogTracker(ctx, id, date, value, note)
}
