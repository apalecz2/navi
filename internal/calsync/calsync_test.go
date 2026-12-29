package calsync

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/xml"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/aidenpaleczny/navi/internal/store"
	"github.com/aidenpaleczny/navi/internal/testkit"
	"github.com/aidenpaleczny/navi/internal/workspace"
)

// fake is a CalDAV server holding two calendars. Set NAVI_TEST_CALDAV to the
// address of a real one (with calendars Navi and Work, user and password "u")
// to run the round trip against it instead.
type fake struct {
	mu    sync.Mutex
	files map[string]string
	// noEtag makes PUT answer without an ETag, as servers that rewrite do.
	noEtag bool
}

func etag(s string) string {
	h := sha256.Sum256([]byte(s))
	return `"` + hex.EncodeToString(h[:8]) + `"`
}

var hrefs = regexp.MustCompile(`<href>([^<]+)</href>`)

func (f *fake) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if u, p, _ := r.BasicAuth(); u != "u" || p != "u" {
		w.WriteHeader(401)
		return
	}
	body, _ := io.ReadAll(r.Body)
	multi := func(rs ...string) {
		w.WriteHeader(207)
		fmt.Fprintf(w, `<?xml version="1.0"?><multistatus xmlns="DAV:" xmlns:C="urn:ietf:params:xml:ns:caldav" xmlns:S="http://calendarserver.org/ns/">%s</multistatus>`, strings.Join(rs, ""))
	}
	one := func(href, prop string) string {
		return `<response><href>` + href + `</href><propstat><prop>` + prop + `</prop><status>HTTP/1.1 200 OK</status></propstat></response>`
	}
	cal := func(p, name string) string {
		all := ""
		for k, v := range f.files {
			if strings.HasPrefix(k, p) {
				all += k + etag(v)
			}
		}
		return one(p, `<resourcetype><collection/><C:calendar/></resourcetype><displayname>`+name+`</displayname><S:getctag>`+fmt.Sprint(len(all), etag(sorted(all)))+`</S:getctag>`)
	}
	switch r.Method {
	case "PROPFIND":
		switch r.URL.Path {
		case "/":
			multi(one("/", `<current-user-principal><href>/u/</href></current-user-principal>`))
		case "/u/":
			if r.Header.Get("Depth") == "0" {
				multi(one("/u/", `<C:calendar-home-set><href>/u/</href></C:calendar-home-set>`))
				return
			}
			multi(one("/u/", `<resourcetype><collection/></resourcetype>`), cal("/u/navi/", "Navi"), cal("/u/work/", "Work"),
				one("/u/todo/", `<resourcetype><C:calendar/></resourcetype><displayname>Reminders</displayname><C:supported-calendar-component-set><C:comp name="VTODO"/></C:supported-calendar-component-set>`))
		default:
			var rs []string
			for k, v := range f.files {
				if strings.HasPrefix(k, r.URL.Path) {
					rs = append(rs, one(k, `<getetag>`+etag(v)+`</getetag>`))
				}
			}
			multi(rs...)
		}
	case "REPORT":
		var rs []string
		for _, m := range hrefs.FindAllStringSubmatch(string(body), -1) {
			if v, ok := f.files[m[1]]; ok {
				var b strings.Builder
				_ = xml.EscapeText(&b, []byte(v))
				rs = append(rs, one(m[1], `<getetag>`+etag(v)+`</getetag><C:calendar-data>`+b.String()+`</C:calendar-data>`))
			}
		}
		multi(rs...)
	case "PUT", "DELETE":
		old, there := f.files[r.URL.Path]
		if m := r.Header.Get("If-Match"); m != "" && (!there || m != etag(old)) || r.Header.Get("If-None-Match") == "*" && there {
			w.WriteHeader(412)
			return
		}
		if r.Method == "DELETE" {
			delete(f.files, r.URL.Path)
			w.WriteHeader(204)
			return
		}
		f.files[r.URL.Path] = string(body)
		if !f.noEtag {
			w.Header().Set("ETag", etag(string(body)))
		}
		w.WriteHeader(201)
	}
}

func sorted(s string) string {
	n := 0
	for _, r := range s {
		n += int(r) * int(r)
	}
	return fmt.Sprint(n)
}

type rig struct {
	*testkit.Kit
	s *Sync
	c *client // the phone's view
	f *fake
	t *testing.T
}

func setup(t *testing.T) *rig {
	k := testkit.NewIn(t, "America/Toronto")
	k.At(0, 9, 0)
	k.Ok(k.EnsureHome(k.Ctx))
	f := &fake{files: map[string]string{}}
	ts := httptest.NewServer(f)
	t.Cleanup(ts.Close)
	base := ts.URL + "/"
	if v := os.Getenv("NAVI_TEST_CALDAV"); v != "" {
		base = v
	}
	s, err := New(k.Service, k.Log, Config{URL: base, Username: "u", Password: "u", Calendar: "Navi"})
	k.Ok(err)
	c, _ := newClient(base, "u", "u")
	return &rig{k, s, c, f, t}
}

func (r *rig) sync() { r.t.Helper(); r.Ok(r.s.Once(r.Ctx)) }

func (r *rig) home(name string) string {
	r.t.Helper()
	cals, err := r.c.calendars(r.Ctx)
	r.Ok(err)
	for _, c := range cals {
		if c.name == name {
			return c.href
		}
	}
	r.t.Fatalf("no calendar %s in %v", name, cals)
	return ""
}

func (r *rig) remote(cal string) []remoteEvent {
	r.t.Helper()
	tags, err := r.c.etags(r.Ctx, r.home(cal))
	r.Ok(err)
	var hs []string
	for h := range tags {
		hs = append(hs, h)
	}
	out, err := r.c.fetch(r.Ctx, r.home(cal), hs)
	r.Ok(err)
	for i := range out {
		// Reading XML turns CRLF into LF unless the server escaped it.
		out[i].data = strings.ReplaceAll(strings.ReplaceAll(out[i].data, "\r\n", "\n"), "\n", "\r\n")
	}
	return out
}

func (r *rig) edit(e remoteEvent, old, new string) {
	r.t.Helper()
	if !strings.Contains(e.data, old) {
		r.t.Fatalf("%q is not in\n%s", old, e.data)
	}
	_, err := r.c.put(r.Ctx, e.href, e.etag, []byte(strings.Replace(e.data, old, new, 1)))
	r.Ok(err)
}

func (r *rig) events(from, to int) []workspace.Instance {
	r.t.Helper()
	evs, err := r.Events(r.Ctx, r.Date(from), r.Date(to))
	r.Ok(err)
	return evs
}

func p[T any](v T) *T { return &v }

func ics(uid, extra string) string {
	return "BEGIN:VCALENDAR\r\nVERSION:2.0\r\nPRODID:-//Apple Inc.//iOS//EN\r\nBEGIN:VEVENT\r\nUID:" + uid + "\r\nDTSTAMP:20200101T000000Z\r\n" + extra + "END:VEVENT\r\nEND:VCALENDAR\r\n"
}

func TestRoundTrip(t *testing.T) {
	r := setup(t)
	day := strings.ReplaceAll(r.Date(1), "-", "")
	_, err := r.c.put(r.Ctx, r.home("Work")+"standup.ics", "", []byte(ics("standup", "SUMMARY:Standup\\, daily\r\nDTSTART;TZID=America/Toronto:"+day+"T093000\r\nDURATION:PT15M\r\nRRULE:FREQ=DAILY;COUNT=5\r\n")))
	r.Ok(err)
	made, err := r.CreateEvent(r.Ctx, workspace.EventInput{Title: p("Dentist"), Start: p(r.Date(1) + "T14:00"), End: p(r.Date(1) + "T15:00"), Notes: p("bring; card, and\nform")})
	r.Ok(err)
	r.sync()

	// Out: the phone sees what was made here.
	sent := r.remote("Navi")
	if len(sent) != 1 || !strings.Contains(sent[0].data, "SUMMARY:Dentist") || !strings.Contains(sent[0].data, "DTSTART;TZID=America/Toronto:"+day+"T140000") || !strings.Contains(sent[0].data, "BEGIN:VTIMEZONE") {
		t.Fatalf("%+v", sent)
	}
	// In: other calendars arrive, and cannot be written.
	evs := r.events(1, 1)
	if len(evs) != 2 || evs[0].Title != "Standup, daily" || !evs[0].ReadOnly || evs[1].ReadOnly {
		t.Fatalf("%+v", evs)
	}
	if _, err := r.UpdateEvent(r.Ctx, evs[0].EventID, "", workspace.EventInput{Title: p("x")}); err == nil {
		t.Fatal("a read-only event was changed")
	}

	// The phone moves it and adds an alarm; then only the title changes here.
	r.edit(sent[0], day+"T140000\r\nDTEND", day+"T143000\r\nDTEND")
	r.edit(r.remote("Navi")[0], "END:VEVENT", "BEGIN:VALARM\r\nACTION:DISPLAY\r\nDESCRIPTION:soon\r\nTRIGGER:-PT10M\r\nEND:VALARM\r\nEND:VEVENT")
	r.sync()
	if e, _ := r.St.GetEvent(r.Ctx, made.ID); !strings.Contains(e.StartsAt, ":30:") {
		t.Fatalf("the move did not arrive: %s", e.StartsAt)
	}
	_, err = r.UpdateEvent(r.Ctx, made.ID, "", workspace.EventInput{Title: p("Dentist, Dr Wu")})
	r.Ok(err)
	r.sync()
	got := r.remote("Navi")[0].data
	if !strings.Contains(got, "T143000") || !strings.Contains(got, `Dr Wu`) || !strings.Contains(got, "BEGIN:VALARM") {
		t.Fatalf("lost something of the phone's:\n%s", got)
	}

	// Deleting works both ways.
	r.Ok(r.DeleteEvent(r.Ctx, made.ID, ""))
	r.sync()
	if left := r.remote("Navi"); len(left) != 0 {
		t.Fatalf("%+v", left)
	}
	w := r.remote("Work")[0]
	r.Ok(r.c.remove(r.Ctx, w.href, w.etag))
	r.sync()
	if evs := r.events(0, 9); len(evs) != 0 {
		t.Fatalf("%+v", evs)
	}
}

func TestBothSidesEdit(t *testing.T) {
	r := setup(t)
	made, err := r.CreateEvent(r.Ctx, workspace.EventInput{Title: p("Lunch"), Start: p(r.Date(1) + "T12:00"), End: p(r.Date(1) + "T13:00")})
	r.Ok(err)
	r.sync()

	// Different fields: both survive, nothing to report.
	r.edit(r.remote("Navi")[0], ":"+strings.ReplaceAll(r.Date(1), "-", "")+"T120000", ":"+strings.ReplaceAll(r.Date(1), "-", "")+"T123000")
	_, err = r.UpdateEvent(r.Ctx, made.ID, "", workspace.EventInput{Location: p("Cafe")})
	r.Ok(err)
	r.sync()
	got := r.remote("Navi")[0]
	cs, _ := r.St.ListConflicts(r.Ctx)
	if !strings.Contains(got.data, "T123000") || !strings.Contains(got.data, "LOCATION:Cafe") || len(cs) != 0 {
		t.Fatalf("%v\n%s", cs, got.data)
	}

	// The same field: newest wins and the other is kept for review.
	stampRE := regexp.MustCompile(`LAST-MODIFIED:\S+`)
	old := stampRE.FindString(got.data)
	changed := strings.Replace(got.data, "SUMMARY:Lunch", "SUMMARY:Lunch with Sam", 1)
	changed = strings.Replace(changed, old, "LAST-MODIFIED:20200101T000000Z", 1)
	_, err = r.c.put(r.Ctx, got.href, got.etag, []byte(changed))
	r.Ok(err)
	_, err = r.UpdateEvent(r.Ctx, made.ID, "", workspace.EventInput{Title: p("Late lunch")})
	r.Ok(err)
	r.sync()
	cs, _ = r.St.ListConflicts(r.Ctx)
	if d := r.remote("Navi")[0].data; !strings.Contains(d, "SUMMARY:Late lunch") || len(cs) != 1 || cs[0].Discarded != "Lunch with Sam" {
		t.Fatalf("%+v\n%s", cs, d)
	}

	// Deleted there, edited here: the edit wins.
	got = r.remote("Navi")[0]
	r.Ok(r.c.remove(r.Ctx, got.href, got.etag))
	_, err = r.UpdateEvent(r.Ctx, made.ID, "", workspace.EventInput{Title: p("Still on")})
	r.Ok(err)
	r.sync()
	if evs := r.remote("Navi"); len(evs) != 1 || !strings.Contains(evs[0].data, "Still on") {
		t.Fatalf("%+v", evs)
	}
	// Deleted here, changed there: it comes back.
	r.edit(r.remote("Navi")[0], "Still on", "Moved outside")
	r.Ok(r.DeleteEvent(r.Ctx, made.ID, ""))
	r.sync()
	if evs := r.events(1, 1); len(evs) != 1 || evs[0].Title != "Moved outside" {
		t.Fatalf("%+v", evs)
	}
}

func TestRepeats(t *testing.T) {
	r := setup(t)
	made, err := r.CreateEvent(r.Ctx, workspace.EventInput{Title: p("Run"), Start: p(r.Date(0) + "T18:00"), End: p(r.Date(0) + "T19:00"), RRule: p("FREQ=DAILY;UNTIL=" + strings.ReplaceAll(r.Date(4), "-", ""))})
	r.Ok(err)
	evs := r.events(0, 9)
	if len(evs) != 5 {
		t.Fatalf("until should include its own day: %d", len(evs))
	}
	_, err = r.UpdateEvent(r.Ctx, made.ID, evs[1].OriginalStart, workspace.EventInput{Start: p(r.Date(1) + "T20:00")})
	r.Ok(err)
	r.Ok(r.DeleteEvent(r.Ctx, made.ID, evs[2].OriginalStart))
	r.sync()
	d := r.remote("Navi")[0].data
	for _, want := range []string{"RRULE:FREQ=DAILY;UNTIL=", "EXDATE;TZID=America/Toronto:", "RECURRENCE-ID;TZID=America/Toronto:", "T200000"} {
		if !strings.Contains(d, want) {
			t.Fatalf("no %s in\n%s", want, d)
		}
	}
	// A second device reading that file sees the same days.
	var e store.Event
	_, err = decode(d, r.TZ, &e)
	r.Ok(err)
	here, _ := r.St.GetEvent(r.Ctx, made.ID)
	if !same(fieldsOf(e), fieldsOf(here)) {
		t.Fatalf("\n%s\n%s", fieldsOf(e).json(), fieldsOf(here).json())
	}
	// The phone cancels one more.
	r.edit(r.remote("Navi")[0], "RRULE:", "EXDATE;TZID=America/Toronto:"+strings.ReplaceAll(r.Date(3), "-", "")+"T180000\r\nRRULE:")
	r.sync()
	if evs := r.events(0, 9); len(evs) != 3 {
		t.Fatalf("%d left", len(evs))
	}
}

func TestStopsBeforeAMassDeletion(t *testing.T) {
	if os.Getenv("NAVI_TEST_CALDAV") != "" {
		t.Skip("needs the fake")
	}
	r := setup(t)
	day := strings.ReplaceAll(r.Date(1), "-", "")
	for i := range 12 {
		r.f.files[fmt.Sprintf("/u/work/%d.ics", i)] = ics(fmt.Sprint("e", i), "SUMMARY:E\r\nDTSTART;VALUE=DATE:"+day+"\r\n")
	}
	r.f.files["/u/work/bad.ics"] = "BEGIN:VCALENDAR\r\nBEGIN:VEVENT\r\nEND:VCALENDAR\r\n"
	r.sync()
	if evs := r.events(1, 1); len(evs) != 12 || !evs[0].AllDay || evs[0].EndDate != r.Date(1) {
		t.Fatalf("%d %+v", len(evs), evs)
	}
	clear(r.f.files)
	if err := r.s.Once(r.Ctx); err == nil || !r.s.Status().(Status).Held || len(r.events(1, 1)) != 12 {
		t.Fatalf("believed an empty server: %v", err)
	}
	r.s.Kick()
	r.sync()
	if len(r.events(1, 1)) != 0 || r.s.Status().(Status).Held {
		t.Fatal("syncing by hand should accept it")
	}
}

func TestServerThatRewrites(t *testing.T) {
	r := setup(t)
	r.f.noEtag = true
	made, err := r.CreateEvent(r.Ctx, workspace.EventInput{Title: p("A"), Start: p(r.Date(1)), End: p(r.Date(2)), AllDay: p(true)})
	r.Ok(err)
	r.sync()
	e, _ := r.St.GetEvent(r.Ctx, made.ID)
	if e.Dirty || e.ETag == nil || *e.ETag == "" {
		t.Fatalf("%+v", e)
	}
	if evs := r.events(1, 3); len(evs) != 1 || evs[0].EndDate != r.Date(2) {
		t.Fatalf("%+v", evs)
	}
}

func TestPasswordStaysHome(t *testing.T) {
	c, err := newClient("https://caldav.icloud.com/", "u", "p")
	if err != nil {
		t.Fatal(err)
	}
	for href, want := range map[string]bool{"https://p34-caldav.icloud.com/x": true, "https://caldav.icloud.com/x": true, "http://p34-caldav.icloud.com/": false, "https://evil.com/": false, "https://evilicloud.com/": false, "https://icloud.com.evil.com/": false} {
		if u, _ := c.base.Parse(href); c.trusted(u) != want {
			t.Errorf("%s: %v", href, !want)
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	ts := httptest.NewServer(&fake{files: map[string]string{}})
	defer ts.Close()
	c, _ = newClient(ts.URL, "u", "wrong")
	if _, err := c.calendars(ctx); err != errAuth {
		t.Fatal(err)
	}
}
