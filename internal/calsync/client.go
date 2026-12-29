package calsync

import (
	"bytes"
	"context"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// client speaks the slice of CalDAV a sync needs: find the calendars, list
// etags, fetch bodies, and write or delete conditionally.
type client struct {
	base       *url.URL
	user, pass string
	http       *http.Client
}

var (
	errAuth     = errors.New("the calendar server refused the username or app-specific password")
	errChanged  = errors.New("calsync: changed on the server")
	errNotThere = errors.New("calsync: not on the server")
)

func newClient(base, user, pass string) (*client, error) {
	u, err := url.Parse(base)
	if err != nil || u.Host == "" {
		return nil, fmt.Errorf("calsync: CALDAV_URL %q is not a URL", base)
	}
	return &client{base: u, user: user, pass: pass, http: &http.Client{Timeout: 30 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error {
		return http.ErrUseLastResponse // followed by hand, keeping the method and checking the host
	}}}, nil
}

// trusted reports whether the password may be sent to a host. iCloud answers
// from caldav.icloud.com but keeps calendars on p34-caldav.icloud.com.
func (c *client) trusted(u *url.URL) bool {
	if u.Host == c.base.Host {
		return u.Scheme == c.base.Scheme
	}
	if u.Scheme != "https" {
		return false
	}
	parts := strings.Split(c.base.Hostname(), ".")
	return len(parts) >= 3 && strings.HasSuffix(u.Hostname(), "."+strings.Join(parts[1:], "."))
}

func (c *client) do(ctx context.Context, method, href string, header map[string]string, body []byte) (*http.Response, []byte, error) {
	ref, err := url.Parse(href)
	if err != nil {
		return nil, nil, fmt.Errorf("calsync: bad address %q", href)
	}
	u := c.base.ResolveReference(ref)
	for hop := 0; hop < 5; hop++ {
		if !c.trusted(u) {
			return nil, nil, fmt.Errorf("calsync: the server pointed at %s, which is not part of it", u.Host)
		}
		req, err := http.NewRequestWithContext(ctx, method, u.String(), bytes.NewReader(body))
		if err != nil {
			return nil, nil, fmt.Errorf("calsync: %w", err)
		}
		req.SetBasicAuth(c.user, c.pass)
		req.Header.Set("User-Agent", "navi")
		for k, v := range header {
			req.Header.Set(k, v)
		}
		res, err := c.http.Do(req)
		if err != nil {
			return nil, nil, fmt.Errorf("calsync: %s: %w", method, err)
		}
		data, err := io.ReadAll(io.LimitReader(res.Body, 64<<20))
		res.Body.Close()
		if err != nil {
			return nil, nil, fmt.Errorf("calsync: %s: %w", method, err)
		}
		if loc := res.Header.Get("Location"); res.StatusCode >= 300 && res.StatusCode < 400 && loc != "" {
			next, err := url.Parse(loc)
			if err != nil {
				return nil, nil, fmt.Errorf("calsync: bad redirect %q", loc)
			}
			u = u.ResolveReference(next)
			continue
		}
		switch {
		case res.StatusCode == http.StatusUnauthorized || res.StatusCode == http.StatusForbidden && method == "PROPFIND":
			return res, data, errAuth
		case res.StatusCode == http.StatusPreconditionFailed:
			return res, data, errChanged
		case res.StatusCode == http.StatusNotFound || res.StatusCode == http.StatusGone:
			return res, data, errNotThere
		case res.StatusCode >= 400:
			return res, data, fmt.Errorf("calsync: %s answered %s", method, res.Status)
		}
		return res, data, nil
	}
	return nil, nil, errors.New("calsync: too many redirects")
}

type multistatus struct {
	Responses []struct {
		Href  string `xml:"DAV: href"`
		Stats []struct {
			Status string `xml:"DAV: status"`
			Prop   prop   `xml:"DAV: prop"`
		} `xml:"DAV: propstat"`
	} `xml:"DAV: response"`
}

type hrefProp struct {
	Href string `xml:"DAV: href"`
}

type prop struct {
	Principal hrefProp `xml:"DAV: current-user-principal"`
	Home      hrefProp `xml:"urn:ietf:params:xml:ns:caldav calendar-home-set"`
	Name      string   `xml:"DAV: displayname"`
	ETag      string   `xml:"DAV: getetag"`
	Data      string   `xml:"urn:ietf:params:xml:ns:caldav calendar-data"`
	CTag      string   `xml:"http://calendarserver.org/ns/ getctag"`
	SyncToken string   `xml:"DAV: sync-token"`
	Color     string   `xml:"http://apple.com/ns/ical/ calendar-color"`
	Type      struct {
		Calendar *struct{} `xml:"urn:ietf:params:xml:ns:caldav calendar"`
	} `xml:"DAV: resourcetype"`
	Comps *struct {
		Comp []struct {
			Name string `xml:"name,attr"`
		} `xml:"urn:ietf:params:xml:ns:caldav comp"`
	} `xml:"urn:ietf:params:xml:ns:caldav supported-calendar-component-set"`
}

type found struct {
	href string
	prop
}

func (c *client) query(ctx context.Context, method, href, depth, body string) ([]found, error) {
	res, data, err := c.do(ctx, method, href, map[string]string{"Depth": depth, "Content-Type": "application/xml; charset=utf-8"}, []byte(`<?xml version="1.0" encoding="utf-8"?>`+body))
	if err != nil {
		return nil, err
	}
	if res.StatusCode != http.StatusMultiStatus {
		return nil, fmt.Errorf("calsync: %s answered %s", method, res.Status)
	}
	var ms multistatus
	if err := xml.Unmarshal(data, &ms); err != nil {
		return nil, fmt.Errorf("calsync: unreadable answer: %w", err)
	}
	var out []found
	for _, r := range ms.Responses {
		for _, s := range r.Stats {
			if strings.Contains(s.Status, " 200") {
				out = append(out, found{c.absolute(r.Href), s.Prop})
			}
		}
	}
	return out, nil
}

// absolute makes hrefs comparable: servers mix full URLs and bare paths.
func (c *client) absolute(href string) string {
	u, err := url.Parse(strings.TrimSpace(href))
	if err != nil {
		return href
	}
	u = c.base.ResolveReference(u)
	if u.Port() == "443" && u.Scheme == "https" {
		u.Host = u.Hostname()
	}
	return u.String()
}

const ns = ` xmlns="DAV:" xmlns:C="urn:ietf:params:xml:ns:caldav" xmlns:S="http://calendarserver.org/ns/" xmlns:A="http://apple.com/ns/ical/"`

type remoteCalendar struct{ href, name, color, tag string }

func (c *client) calendars(ctx context.Context) ([]remoteCalendar, error) {
	first := func(href, prop string, pick func(prop) string) (string, error) {
		fs, err := c.query(ctx, "PROPFIND", href, "0", `<propfind`+ns+`><prop>`+prop+`</prop></propfind>`)
		if err != nil {
			return "", err
		}
		for _, f := range fs {
			if v := pick(f.prop); v != "" {
				return c.resolve(href, v), nil
			}
		}
		return "", errNotThere
	}
	principal, err := first(c.base.String(), `<current-user-principal/>`, func(p prop) string { return p.Principal.Href })
	if errors.Is(err, errNotThere) {
		principal, err = first(c.absolute("/.well-known/caldav"), `<current-user-principal/>`, func(p prop) string { return p.Principal.Href })
	}
	if err != nil {
		return nil, err
	}
	home, err := first(principal, `<C:calendar-home-set/>`, func(p prop) string { return p.Home.Href })
	if err != nil {
		return nil, err
	}
	fs, err := c.query(ctx, "PROPFIND", home, "1", `<propfind`+ns+`><prop><resourcetype/><displayname/><C:supported-calendar-component-set/><S:getctag/><sync-token/><A:calendar-color/></prop></propfind>`)
	if err != nil {
		return nil, err
	}
	var out []remoteCalendar
	for _, f := range fs {
		if f.Type.Calendar == nil {
			continue
		}
		events := f.Comps == nil
		if f.Comps != nil {
			for _, k := range f.Comps.Comp {
				events = events || k.Name == "VEVENT"
			}
		}
		if !events {
			continue // reminders lists look like calendars
		}
		rc := remoteCalendar{href: c.resolve(home, f.href), name: f.Name, color: f.Color, tag: f.CTag + "|" + f.SyncToken}
		if len(rc.color) == 9 {
			rc.color = rc.color[:7] // Apple adds alpha
		}
		if f.CTag == "" && f.SyncToken == "" {
			rc.tag = "" // nothing to compare, so always list
		}
		out = append(out, rc)
	}
	return out, nil
}

// resolve keeps a path on the host that named it.
func (c *client) resolve(from, href string) string {
	a, err1 := url.Parse(from)
	b, err2 := url.Parse(strings.TrimSpace(href))
	if err1 != nil || err2 != nil {
		return href
	}
	return c.absolute(a.ResolveReference(b).String())
}

func (c *client) etags(ctx context.Context, cal string) (map[string]string, error) {
	fs, err := c.query(ctx, "PROPFIND", cal, "1", `<propfind`+ns+`><prop><getetag/><resourcetype/></prop></propfind>`)
	if err != nil {
		return nil, err
	}
	out := map[string]string{}
	for _, f := range fs {
		if href := c.resolve(cal, f.href); f.ETag != "" && !strings.HasSuffix(href, "/") {
			out[href] = f.ETag
		}
	}
	return out, nil
}

type remoteEvent struct{ href, etag, data string }

func (c *client) fetch(ctx context.Context, cal string, hrefs []string) ([]remoteEvent, error) {
	var out []remoteEvent
	for len(hrefs) > 0 {
		n := min(50, len(hrefs))
		var b strings.Builder
		b.WriteString(`<C:calendar-multiget` + ns + `><prop><getetag/><C:calendar-data/></prop>`)
		for _, h := range hrefs[:n] {
			u, err := url.Parse(h)
			if err != nil {
				continue
			}
			b.WriteString("<href>")
			_ = xml.EscapeText(&b, []byte(u.EscapedPath()))
			b.WriteString("</href>")
		}
		b.WriteString(`</C:calendar-multiget>`)
		fs, err := c.query(ctx, "REPORT", cal, "1", b.String())
		if err != nil {
			return nil, err
		}
		for _, f := range fs {
			if f.Data != "" {
				out = append(out, remoteEvent{c.resolve(cal, f.href), f.ETag, f.Data})
			}
		}
		hrefs = hrefs[n:]
	}
	return out, nil
}

func (c *client) one(ctx context.Context, cal, href string) (remoteEvent, error) {
	evs, err := c.fetch(ctx, cal, []string{href})
	if err != nil {
		return remoteEvent{}, err
	}
	if len(evs) == 0 {
		return remoteEvent{}, errNotThere
	}
	return evs[0], nil
}

// put writes an event only if it is still the version etag names, or, with no
// etag, only if nothing is there yet.
func (c *client) put(ctx context.Context, href, etag string, data []byte) (string, error) {
	h := map[string]string{"Content-Type": "text/calendar; charset=utf-8", "If-None-Match": "*"}
	if etag != "" {
		delete(h, "If-None-Match")
		h["If-Match"] = etag
	}
	res, _, err := c.do(ctx, http.MethodPut, href, h, data)
	if err != nil {
		return "", err
	}
	return res.Header.Get("ETag"), nil
}

func (c *client) remove(ctx context.Context, href, etag string) error {
	_, _, err := c.do(ctx, http.MethodDelete, href, map[string]string{"If-Match": etag}, nil)
	return err
}
