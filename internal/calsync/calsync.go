// Package calsync keeps the workspace's calendar and a CalDAV account in step.
//
// One calendar, named Navi, is written in both directions. Every other calendar
// is read and never written, so nothing here can damage an event that was made
// somewhere else. Writes are conditional on the version last seen: the server
// refuses one made from a stale copy, and the two edits are then merged.
package calsync

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/aidenpaleczny/navi/internal/domain"
	"github.com/aidenpaleczny/navi/internal/store"
	"github.com/aidenpaleczny/navi/internal/supervisor"
	"github.com/aidenpaleczny/navi/internal/workspace"
)

// Name is the loop's name in /healthz.
const Name = "calendar"

// Every is how long a change made on a phone can take to arrive.
const Every = 2 * time.Minute

// Config is where to sync and as whom.
type Config struct {
	URL, Username, Password string
	// Calendar is the name of the one written to.
	Calendar string
}

// Sync is the loop.
type Sync struct {
	ws   *workspace.Service
	st   *store.Store
	log  *slog.Logger
	cfg  Config
	c    *client
	kick chan struct{}

	mu     sync.Mutex
	status Status
	next   time.Time
	force  bool
	tags   map[string]string
}

// Status is what the settings page shows.
type Status struct {
	Configured bool   `json:"configured"`
	Account    string `json:"account"`
	LastSync   string `json:"last_sync"`
	Error      string `json:"error"`
	// Held is set when a sync stopped itself rather than delete a lot at once.
	Held bool `json:"held"`
}

// New returns a Sync, or an error when the address is not usable.
func New(ws *workspace.Service, log *slog.Logger, cfg Config) (*Sync, error) {
	c, err := newClient(cfg.URL, cfg.Username, cfg.Password)
	if err != nil {
		return nil, err
	}
	return &Sync{ws: ws, st: ws.Store(), log: log, cfg: cfg, c: c, kick: make(chan struct{}, 1), tags: map[string]string{},
		status: Status{Configured: true, Account: cfg.Username}}, nil
}

// Status returns how the last run went.
func (s *Sync) Status() any {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.status
}

// Kick asks for a run now. Pressing sync by hand also accepts a deletion that
// was being held.
func (s *Sync) Kick() {
	s.mu.Lock()
	s.force = s.force || s.status.Held
	s.next = time.Time{}
	s.mu.Unlock()
	s.wake()
}

// Changed is Kick without that consent, for edits made in the app.
func (s *Sync) Changed() { s.wake() }

func (s *Sync) wake() {
	select {
	case s.kick <- struct{}{}:
	default:
	}
}

// Loop is the sync as a supervised loop.
func (s *Sync) Loop() supervisor.Loop {
	return supervisor.Loop{Name: Name, Interval: 30 * time.Second, Tick: s.Tick}
}

// Tick waits for something to do for most of its interval, so an edit goes out
// at once and an idle calendar costs one small request every two minutes.
func (s *Sync) Tick(ctx context.Context) error {
	end := time.NewTimer(25 * time.Second)
	defer end.Stop()
	for {
		s.mu.Lock()
		wait := time.Until(s.next)
		s.mu.Unlock()
		if wait > 0 {
			due := time.NewTimer(wait)
			select {
			case <-ctx.Done():
				due.Stop()
				return nil
			case <-end.C:
				due.Stop()
				return nil
			case <-s.kick:
				time.Sleep(300 * time.Millisecond) // a drag is several edits
			case <-due.C:
			}
			due.Stop()
		}
		if err := s.Once(ctx); err != nil && ctx.Err() == nil {
			s.log.Warn("calendar sync", "err", err)
		}
		if ctx.Err() != nil {
			return nil
		}
	}
}

// Once runs one sync and records how it went.
func (s *Sync) Once(ctx context.Context) error {
	s.mu.Lock()
	force := s.force
	s.force = false
	s.mu.Unlock()

	err := s.run(store.WithActor(ctx, "calendar"), force)

	s.mu.Lock()
	defer s.mu.Unlock()
	s.next = time.Now().Add(Every)
	var held heldError
	s.status.Held = errors.As(err, &held)
	switch {
	case err == nil:
		s.status.Error, s.status.LastSync = "", domain.FormatTime(time.Now())
	case errors.Is(err, errAuth):
		// Asking again with a wrong password gets an account locked.
		s.next = time.Now().Add(30 * time.Minute)
		s.status.Error = err.Error()
	default:
		s.status.Error = strings.TrimPrefix(err.Error(), "calsync: ")
	}
	return err
}

type heldError struct{ n, of int }

func (h heldError) Error() string {
	return fmt.Sprintf("%d of %d events disappeared from the server at once, so nothing was removed here. Sync by hand to accept that.", h.n, h.of)
}

func (s *Sync) run(ctx context.Context, force bool) error {
	remote, err := s.c.calendars(ctx)
	if err != nil {
		return err
	}
	local, err := s.st.ListCalendars(ctx)
	if err != nil {
		return err
	}
	var errs []error
	seen := map[string]bool{}
	haveNavi := false
	for _, rc := range remote {
		seen[rc.href] = true
		i := slices.IndexFunc(local, func(c store.Calendar) bool { return c.Href != nil && *c.Href == rc.href })
		mine := !haveNavi && strings.EqualFold(strings.TrimSpace(rc.name), s.cfg.Calendar)
		if mine {
			haveNavi = true
			i = slices.IndexFunc(local, func(c store.Calendar) bool { return c.Writable })
		}
		var cal store.Calendar
		if i >= 0 {
			cal = local[i]
		} else {
			cal = store.Calendar{Color: rc.color, Visible: true}
			if cal.Color == "" {
				cal.Color = "#8a94a6"
			}
		}
		if mine && cal.Href != nil && *cal.Href != rc.href {
			// A calendar deleted and made again: its events here are new to it.
			if err := s.detach(ctx, cal.ID); err != nil {
				return err
			}
		}
		if cal.ID == "" || cal.Href == nil || *cal.Href != rc.href || cal.Name != rc.name {
			href := rc.href
			cal.Href, cal.Name, cal.Writable = &href, rc.name, mine
			if cal, err = s.st.PutCalendar(ctx, cal); err != nil {
				return err
			}
		}
		if err := s.calendar(ctx, cal, rc.tag, force); err != nil {
			if errors.Is(err, errAuth) {
				return err
			}
			errs = append(errs, err)
		}
	}
	for _, c := range local {
		if !c.Writable && c.Href != nil && !seen[*c.Href] && len(remote) > 0 {
			if err := s.st.DeleteCalendar(ctx, c.ID); err != nil {
				errs = append(errs, err)
			}
		}
	}
	if !haveNavi {
		errs = append(errs, fmt.Errorf("calsync: no calendar named %q was found; make one in Apple Calendar and events made here will go there", s.cfg.Calendar))
	}
	return errors.Join(errs...)
}

// detach forgets a calendar's server copies, so its events are sent afresh.
func (s *Sync) detach(ctx context.Context, calendarID string) error {
	s.ws.EventMu.Lock()
	defer s.ws.EventMu.Unlock()
	evs, err := s.st.CalendarEvents(ctx, calendarID)
	if err != nil {
		return err
	}
	for _, e := range evs {
		if e.DeletedAt != nil {
			err = s.st.PurgeEvent(ctx, e.ID)
		} else {
			e.Href, e.ETag, e.Base, e.Dirty = nil, nil, nil, true
			_, err = s.st.PutEvent(ctx, e)
		}
		if err != nil {
			return err
		}
	}
	return nil
}

func (s *Sync) calendar(ctx context.Context, cal store.Calendar, tag string, force bool) error {
	evs, err := s.st.CalendarEvents(ctx, cal.ID)
	if err != nil {
		return err
	}
	pull := tag == "" || s.tags[cal.ID] != tag || force
	if pull {
		if err := s.pull(ctx, cal, evs, force); err != nil {
			return err
		}
		s.tags[cal.ID] = tag
	}
	if !cal.Writable {
		return nil
	}
	if evs, err = s.st.CalendarEvents(ctx, cal.ID); err != nil {
		return err
	}
	var errs []error
	for _, e := range evs {
		if e.Dirty && !e.ReadOnly {
			if err := s.push(ctx, cal, e); err != nil {
				if errors.Is(err, errAuth) || ctx.Err() != nil {
					return err
				}
				errs = append(errs, fmt.Errorf("%s: %w", e.Title, err))
			}
			delete(s.tags, cal.ID) // our own write moves the tag
		}
	}
	return errors.Join(errs...)
}

func (s *Sync) pull(ctx context.Context, cal store.Calendar, evs []store.Event, force bool) error {
	tags, err := s.c.etags(ctx, *cal.Href)
	if err != nil {
		return err
	}
	byHref := map[string]store.Event{}
	var gone []store.Event
	for _, e := range evs {
		if e.Href == nil {
			continue
		}
		byHref[*e.Href] = e
		if _, there := tags[*e.Href]; !there {
			gone = append(gone, e)
		}
	}
	// An empty answer from a server having a bad day looks exactly like someone
	// clearing their calendar. Only one of those should be believed quietly.
	if n := len(gone); !force && n > 3 && (n > 10 || n*5 > len(byHref)) {
		return heldError{n, len(byHref)}
	}
	var want []string
	for href, etag := range tags {
		if e, ok := byHref[href]; !ok || e.ETag == nil || *e.ETag != etag {
			want = append(want, href)
		}
	}
	slices.Sort(want)
	changed, err := s.c.fetch(ctx, *cal.Href, want)
	if err != nil {
		return err
	}
	for _, r := range changed {
		if err := s.take(ctx, cal, r); err != nil {
			// One event nobody can read must not hold up the rest.
			s.log.Warn("calendar event skipped", "err", err)
		}
	}
	for _, e := range gone {
		if err := s.vanished(ctx, e); err != nil {
			return err
		}
	}
	return nil
}

// vanished handles an event deleted on the server. An edit made here since then
// wins: losing a deletion costs a tap, losing an edit costs the edit.
func (s *Sync) vanished(ctx context.Context, e store.Event) error {
	s.ws.EventMu.Lock()
	defer s.ws.EventMu.Unlock()
	if e.Dirty && e.DeletedAt == nil {
		e.Href, e.ETag, e.Base = nil, nil, nil
		_, err := s.st.PutEvent(ctx, e)
		return err
	}
	return s.st.PurgeEvent(ctx, e.ID)
}

// take brings one server copy in, merging it with an unsent local edit.
func (s *Sync) take(ctx context.Context, cal store.Calendar, r remoteEvent) error {
	s.ws.EventMu.Lock()
	defer s.ws.EventMu.Unlock()

	evs, err := s.st.CalendarEvents(ctx, cal.ID)
	if err != nil {
		return err
	}
	theirs := store.Event{}
	modified, err := decode(r.data, s.ws.Zone(ctx), &theirs)
	if err != nil {
		return fmt.Errorf("calsync: %s: %w", r.href, err)
	}
	i := slices.IndexFunc(evs, func(e store.Event) bool {
		return e.Href != nil && *e.Href == r.href || e.UID == theirs.UID
	})
	e := store.Event{CalendarID: cal.ID}
	if i >= 0 {
		e = evs[i]
	}
	remote := fieldsOf(theirs)
	merged, dirty := remote, false
	switch {
	case i < 0 || !e.Dirty:
	case e.DeletedAt != nil && len(e.Base) > 0 && same(json.RawMessage(e.Base), remote):
		dirty = true // only the version moved; the deletion still stands
		merged = fieldsOf(e)
	case e.DeletedAt != nil:
		// Changed there after it was deleted here: someone still wants it.
		e.DeletedAt = nil
	default:
		var base fields
		if len(e.Base) == 0 || json.Unmarshal(e.Base, &base) != nil {
			base = remote
		}
		mine, _ := domain.ParseTime(e.UpdatedAt)
		var lost []clash
		merged, lost = merge(base, fieldsOf(e), remote, mine.After(modified))
		dirty = !same(merged, remote)
		for _, l := range lost {
			if err := s.st.AddConflict(ctx, store.SyncConflict{EventID: e.ID, Title: merged.Title, Field: l.field, Kept: l.kept, Discarded: l.discarded}); err != nil {
				return err
			}
		}
	}
	href, etag := r.href, r.etag
	e.UID, e.Raw, e.ReadOnly = theirs.UID, theirs.Raw, theirs.ReadOnly || !cal.Writable
	e.Href, e.ETag, e.Base, e.Dirty = &href, &etag, remote.json(), dirty
	merged.apply(&e)
	_, err = s.st.PutEvent(ctx, e)
	return err
}

func (s *Sync) push(ctx context.Context, cal store.Calendar, e store.Event) error {
	if e.DeletedAt != nil {
		if e.Href != nil {
			err := s.c.remove(ctx, *e.Href, *e.ETag)
			if errors.Is(err, errChanged) {
				return s.refetch(ctx, cal, *e.Href)
			}
			if err != nil && !errors.Is(err, errNotThere) {
				return err
			}
		}
		return s.st.PurgeEvent(ctx, e.ID)
	}
	sent := fieldsOf(e)
	data, err := encode(e, s.ws.Now())
	if err != nil {
		return err
	}
	href, etag := strings.TrimRight(*cal.Href, "/")+"/"+e.ID+".ics", ""
	if e.Href != nil {
		href, etag = *e.Href, *e.ETag
	}
	etag, err = s.c.put(ctx, href, etag, data)
	if errors.Is(err, errChanged) {
		return s.refetch(ctx, cal, href)
	}
	if errors.Is(err, errNotThere) && e.Href != nil {
		return s.vanished(ctx, e)
	}
	if err != nil {
		return err
	}
	raw := string(data)
	if etag == "" {
		// The server rewrote what it was given, so ask what it kept.
		r, err := s.c.one(ctx, *cal.Href, href)
		if err != nil {
			return err
		}
		etag, raw = r.etag, r.data
	}
	s.ws.EventMu.Lock()
	defer s.ws.EventMu.Unlock()
	cur, err := s.st.CalendarEvents(ctx, cal.ID)
	if err != nil {
		return err
	}
	i := slices.IndexFunc(cur, func(c store.Event) bool { return c.ID == e.ID })
	if i < 0 {
		return nil // removed while it was being sent; the next pull deletes it there
	}
	now := cur[i]
	now.Href, now.ETag, now.Raw, now.Base = &href, &etag, &raw, sent.json()
	now.Dirty = now.DeletedAt != nil || !same(fieldsOf(now), sent)
	_, err = s.st.PutEvent(ctx, now)
	return err
}

func (s *Sync) refetch(ctx context.Context, cal store.Calendar, href string) error {
	r, err := s.c.one(ctx, *cal.Href, href)
	if errors.Is(err, errNotThere) {
		return nil // the next pull sees it is gone
	}
	if err != nil {
		return err
	}
	defer s.wake() // still dirty, so it goes out on the next run
	return s.take(ctx, cal, r)
}
