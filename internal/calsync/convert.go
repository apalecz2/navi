package calsync

import (
	"cmp"
	"encoding/json"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/teambition/rrule-go"

	"github.com/aidenpaleczny/navi/internal/domain"
	"github.com/aidenpaleczny/navi/internal/feed"
	"github.com/aidenpaleczny/navi/internal/ical"
	"github.com/aidenpaleczny/navi/internal/store"
)

// fields are what both sides can change, grouped the way a person would: when
// an event happens is one thing, so a moved start and a new repeat rule from
// two devices never combine into a time nobody chose.
type fields struct {
	Title    string `json:"title"`
	Location string `json:"location"`
	Notes    string `json:"notes"`
	When     when   `json:"when"`
}

type when struct {
	StartsAt  string                `json:"starts_at"`
	EndsAt    string                `json:"ends_at"`
	AllDay    bool                  `json:"all_day"`
	TZ        string                `json:"tz"`
	RRule     string                `json:"rrule"`
	Exdates   []string              `json:"exdates"`
	Overrides []store.EventOverride `json:"overrides"`
}

func fieldsOf(e store.Event) fields {
	w := when{StartsAt: e.StartsAt, EndsAt: e.EndsAt, AllDay: e.AllDay, TZ: e.TZ, RRule: e.RRule, Exdates: slices.Clone(e.Exdates), Overrides: slices.Clone(e.Overrides)}
	slices.Sort(w.Exdates)
	w.Exdates = slices.Compact(w.Exdates)
	for i := range w.Overrides {
		w.Overrides[i].EventID = ""
	}
	slices.SortFunc(w.Overrides, func(a, b store.EventOverride) int { return cmp.Compare(a.OriginalStart, b.OriginalStart) })
	if len(w.Exdates) == 0 {
		w.Exdates = nil
	}
	if len(w.Overrides) == 0 {
		w.Overrides = nil
	}
	return fields{Title: e.Title, Location: e.Location, Notes: e.Notes, When: w}
}

func (f fields) apply(e *store.Event) {
	e.Title, e.Location, e.Notes = f.Title, f.Location, f.Notes
	e.StartsAt, e.EndsAt, e.AllDay, e.TZ = f.When.StartsAt, f.When.EndsAt, f.When.AllDay, f.When.TZ
	e.RRule, e.Exdates, e.Overrides = f.When.RRule, f.When.Exdates, f.When.Overrides
}

func (f fields) json() json.RawMessage {
	b, _ := json.Marshal(f)
	return b
}

func (w when) String() string {
	return strings.TrimSpace(w.StartsAt + " to " + w.EndsAt + " " + w.RRule)
}

func same(a, b any) bool {
	x, _ := json.Marshal(a)
	y, _ := json.Marshal(b)
	return string(x) == string(y)
}

type clash struct{ field, kept, discarded string }

// merge combines two edits of one event. A field only one side touched takes
// that side; one both touched takes the newer, and the loser is reported.
func merge(base, mine, theirs fields, mineNewer bool) (fields, []clash) {
	out := base
	var lost []clash
	pick := func(name string, b, m, t any, text func(any) string, set func(any)) {
		switch {
		case same(m, t), same(t, b):
			set(m)
		case same(m, b):
			set(t)
		case mineNewer:
			set(m)
			lost = append(lost, clash{name, text(m), text(t)})
		default:
			set(t)
			lost = append(lost, clash{name, text(t), text(m)})
		}
	}
	str := func(v any) string { return fmt.Sprint(v) }
	pick("title", base.Title, mine.Title, theirs.Title, str, func(v any) { out.Title = v.(string) })
	pick("location", base.Location, mine.Location, theirs.Location, str, func(v any) { out.Location = v.(string) })
	pick("notes", base.Notes, mine.Notes, theirs.Notes, str, func(v any) { out.Notes = v.(string) })
	pick("time", base.When, mine.When, theirs.When, str, func(v any) { out.When = v.(when) })
	return out, lost
}

// --- iCalendar to event ---

// dateProp reads a DATE or DATE-TIME property in its own zone.
func dateProp(p ical.Prop, local *time.Location) (t time.Time, allDay bool, err error) {
	v := strings.TrimSpace(p.Value)
	if strings.EqualFold(p.Param("VALUE"), "DATE") || len(v) == 8 {
		t, err = time.ParseInLocation("20060102", v, local)
		return t, true, err
	}
	if strings.HasSuffix(v, "Z") {
		t, err = time.Parse("20060102T150405Z", v)
		return t, false, err
	}
	loc := local
	if name := p.Param("TZID"); name != "" {
		l, zerr := time.LoadLocation(strings.TrimPrefix(name, "/"))
		if zerr != nil {
			return t, false, fmt.Errorf("unknown time zone %q", name)
		}
		loc = l
	}
	t, err = time.ParseInLocation("20060102T150405", v, loc)
	return t, false, err
}

func duration(v string) (time.Duration, error) {
	s, neg := strings.CutPrefix(strings.TrimPrefix(v, "+"), "-")
	s, ok := strings.CutPrefix(s, "P")
	if !ok || s == "" {
		return 0, fmt.Errorf("bad duration %q", v)
	}
	var d time.Duration
	num, inTime := "", false
	for _, r := range s {
		if r >= '0' && r <= '9' {
			num += string(r)
			continue
		}
		if r == 'T' {
			inTime = true
			continue
		}
		unit := map[rune]time.Duration{'W': 7 * 24 * time.Hour, 'D': 24 * time.Hour, 'H': time.Hour, 'S': time.Second}[r]
		if r == 'M' && inTime {
			unit = time.Minute
		}
		n, err := strconv.Atoi(num)
		if err != nil || unit == 0 {
			return 0, fmt.Errorf("bad duration %q", v)
		}
		d, num = d+time.Duration(n)*unit, ""
	}
	if neg {
		d = -d
	}
	return d, nil
}

func span(c *ical.Component, local *time.Location) (a, b time.Time, allDay bool, err error) {
	p, ok := c.Get("DTSTART")
	if !ok {
		return a, b, false, fmt.Errorf("no start")
	}
	if a, allDay, err = dateProp(p, local); err != nil {
		return
	}
	if p, ok := c.Get("DTEND"); ok {
		b, _, err = dateProp(p, local)
	} else if p, ok := c.Get("DURATION"); ok {
		var d time.Duration
		if d, err = duration(p.Value); allDay {
			b = a.AddDate(0, 0, int(d.Hours()/24))
		} else {
			b = a.Add(d)
		}
	} else if b = a; allDay {
		b = a.AddDate(0, 0, 1)
	}
	if err == nil && (b.Before(a) || allDay && !b.After(a)) {
		b = a
		if allDay {
			b = a.AddDate(0, 0, 1)
		}
	}
	return
}

func text(c *ical.Component, name string) string {
	p, _ := c.Get(name)
	return ical.UnescapeText(p.Value)
}

// decode reads one calendar file into e, keeping e's identity. It reports what
// it cannot represent by making the event read-only here, which leaves the
// original untouched on its own calendar.
func decode(data string, local *time.Location, e *store.Event) (modified time.Time, err error) {
	root, err := ical.ParseLoose([]byte(data))
	if err != nil {
		return modified, err
	}
	var master *ical.Component
	var singles []*ical.Component
	for _, c := range root.Subs {
		if c.Name != "VEVENT" {
			continue
		}
		if _, ok := c.Get("RECURRENCE-ID"); ok {
			singles = append(singles, c)
		} else if master == nil {
			master = c
		}
	}
	e.ReadOnly = false
	if master == nil {
		if len(singles) == 0 {
			return modified, fmt.Errorf("no event in the file")
		}
		// Invited to one repeat of someone else's series.
		master, singles, e.ReadOnly = singles[0], nil, true
	}
	a, b, allDay, err := span(master, local)
	if err != nil {
		return modified, err
	}
	e.TZ = a.Location().String()
	if e.TZ == "UTC" || e.TZ == "Local" {
		e.TZ = local.String()
		if _, repeats := master.Get("RRULE"); repeats && !allDay {
			e.TZ = "UTC"
		}
	}
	e.UID, e.Title = text(master, "UID"), text(master, "SUMMARY")
	e.StartsAt, e.EndsAt, e.AllDay = domain.FormatTime(a), domain.FormatTime(b), allDay
	e.Location, e.Notes = text(master, "LOCATION"), text(master, "DESCRIPTION")
	e.RRule, e.Exdates, e.Overrides = "", nil, nil
	if e.Title == "" {
		e.Title = "(untitled)"
	}
	raw := data
	e.Raw = &raw

	rules := master.All("RRULE")
	if len(rules) > 0 {
		e.RRule = rules[0].Value
		if _, err := rrule.StrToROption(e.RRule); err != nil {
			e.ReadOnly = true
		}
	}
	if len(rules) > 1 || len(master.All("RDATE")) > 0 || len(master.All("EXRULE")) > 0 {
		e.ReadOnly = true
	}
	for _, p := range master.All("EXDATE") {
		for _, v := range strings.Split(p.Value, ",") {
			t, _, err := dateProp(ical.Prop{Name: p.Name, Params: p.Params, Value: v}, local)
			if err != nil {
				return modified, err
			}
			e.Exdates = append(e.Exdates, domain.FormatTime(t))
		}
	}
	for _, c := range singles {
		p, _ := c.Get("RECURRENCE-ID")
		if p.Param("RANGE") != "" {
			e.ReadOnly = true
		}
		orig, _, err := dateProp(p, local)
		if err != nil {
			return modified, err
		}
		if st, _ := c.Get("STATUS"); strings.EqualFold(st.Value, "CANCELLED") {
			e.Exdates = append(e.Exdates, domain.FormatTime(orig))
			continue
		}
		x, y, _, err := span(c, local)
		if err != nil {
			return modified, err
		}
		e.Overrides = append(e.Overrides, store.EventOverride{OriginalStart: domain.FormatTime(orig), Title: text(c, "SUMMARY"), StartsAt: domain.FormatTime(x), EndsAt: domain.FormatTime(y),
			Location: text(c, "LOCATION"), Notes: text(c, "DESCRIPTION")})
	}
	if p, ok := master.Get("LAST-MODIFIED"); ok {
		modified, _, _ = dateProp(p, time.UTC)
	} else if p, ok := master.Get("DTSTAMP"); ok {
		modified, _, _ = dateProp(p, time.UTC)
	}
	return modified, nil
}

// --- event to iCalendar ---

func setProp(c *ical.Component, p ical.Prop) {
	for i, q := range c.Props {
		if strings.EqualFold(q.Name, p.Name) {
			c.Props[i] = p
			return
		}
	}
	c.Props = append(c.Props, p)
}

func dropProp(c *ical.Component, names ...string) {
	c.Props = slices.DeleteFunc(c.Props, func(p ical.Prop) bool {
		return slices.ContainsFunc(names, func(n string) bool { return strings.EqualFold(n, p.Name) })
	})
}

func setText(c *ical.Component, name, v string) {
	if v == "" {
		dropProp(c, name)
		return
	}
	// An unchanged value keeps its line, and any parameters on it.
	if old, ok := c.Get(name); ok && ical.UnescapeText(old.Value) == v {
		return
	}
	setProp(c, ical.Prop{Name: name, Value: ical.EscapeText(v)})
}

func stamp(name, utc string, e store.Event, loc *time.Location) ical.Prop {
	t, _ := domain.ParseTime(utc)
	switch {
	case e.AllDay:
		return ical.Prop{Name: name, Params: []ical.Param{{Name: "VALUE", Value: "DATE"}}, Value: t.In(loc).Format("20060102")}
	case e.TZ == "UTC":
		return ical.Prop{Name: name, Value: t.Format("20060102T150405Z")}
	}
	return ical.Prop{Name: name, Params: []ical.Param{{Name: "TZID", Value: e.TZ}}, Value: t.In(loc).Format("20060102T150405")}
}

// encode writes e over the server's own copy, so attendees, alarms and anything
// else not understood here come back out exactly as they went in.
func encode(e store.Event, now time.Time) ([]byte, error) {
	loc, err := time.LoadLocation(e.TZ)
	if err != nil {
		return nil, fmt.Errorf("calsync: zone %q: %w", e.TZ, err)
	}
	var root *ical.Component
	if e.Raw != nil {
		if root, err = ical.ParseLoose([]byte(*e.Raw)); err != nil {
			return nil, err
		}
	} else {
		root = ical.New("VCALENDAR")
		root.Add("VERSION", "2.0")
		root.Add("PRODID", "-//Navi//Workspace//EN")
		root.Add("CALSCALE", "GREGORIAN")
	}
	dropProp(root, "METHOD") // not allowed in a stored event

	singles := map[string]*ical.Component{}
	var master *ical.Component
	var rest []*ical.Component
	for _, c := range root.Subs {
		p, isSingle := c.Get("RECURRENCE-ID")
		switch {
		case c.Name != "VEVENT":
			rest = append(rest, c)
		case isSingle:
			if t, _, err := dateProp(p, loc); err == nil {
				singles[domain.FormatTime(t)] = c
			}
		case master == nil:
			master = c
		}
	}
	if master == nil {
		master = ical.New("VEVENT")
		master.Add("UID", e.UID)
		master.Add("CREATED", now.UTC().Format("20060102T150405Z"))
	}
	seq := 0
	if p, ok := master.Get("SEQUENCE"); ok {
		seq, _ = strconv.Atoi(p.Value)
		seq++
	}
	common := func(c *ical.Component, title, location, notes, from, to string) {
		at := now.UTC().Format("20060102T150405Z")
		setProp(c, ical.Prop{Name: "DTSTAMP", Value: at})
		setProp(c, ical.Prop{Name: "LAST-MODIFIED", Value: at})
		setProp(c, ical.Prop{Name: "SEQUENCE", Value: strconv.Itoa(seq)})
		setText(c, "SUMMARY", title)
		if old, ok := c.Get("LOCATION"); ok && ical.UnescapeText(old.Value) != location {
			// The map pin belongs to the old place.
			dropProp(c, "X-APPLE-STRUCTURED-LOCATION")
		}
		setText(c, "LOCATION", location)
		setText(c, "DESCRIPTION", notes)
		setProp(c, stamp("DTSTART", from, e, loc))
		dropProp(c, "DURATION")
		setProp(c, stamp("DTEND", to, e, loc))
	}
	common(master, e.Title, e.Location, e.Notes, e.StartsAt, e.EndsAt)
	dropProp(master, "EXDATE", "RRULE")
	if e.RRule != "" {
		master.Add("RRULE", e.RRule)
		for _, x := range e.Exdates {
			p := stamp("EXDATE", x, e, loc)
			master.Props = append(master.Props, p)
		}
	}
	events := []*ical.Component{master}
	for _, o := range e.Overrides {
		c := singles[o.OriginalStart]
		if c == nil {
			c = ical.New("VEVENT")
			c.Add("UID", e.UID)
			p := stamp("RECURRENCE-ID", o.OriginalStart, e, loc)
			c.Props = append(c.Props, p)
		}
		common(c, o.Title, o.Location, o.Notes, o.StartsAt, o.EndsAt)
		events = append(events, c)
	}
	if !e.AllDay && e.TZ != "UTC" && !slices.ContainsFunc(rest, func(c *ical.Component) bool {
		p, _ := c.Get("TZID")
		return c.Name == "VTIMEZONE" && p.Value == e.TZ
	}) {
		a, _ := domain.ParseTime(e.StartsAt)
		rest = append(rest, feed.VTimezone(loc, a, a))
	}
	root.Subs = append(rest, events...)
	return ical.Encode(root), nil
}
