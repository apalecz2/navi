package domain

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// A reminder rule is one of
//
//	m:30              minutes before the thing's own time
//	d:1:09:00         days before its date, at a clock time
//	at:2026-01-31T09:00   a moment of its own
//
// all in local time.
var reminderRule = regexp.MustCompile(`^(?:m:(\d{1,5})|d:(\d{1,2}):((?:[01]\d|2[0-3]):[0-5]\d)|at:(\d{4}-\d{2}-\d{2}T(?:[01]\d|2[0-3]):[0-5]\d))$`)

// MaxRemindDays is how far ahead of a thing a reminder can be.
const MaxRemindDays = 14

// CheckReminders tidies a list of rules: valid, no repeats, never null.
func CheckReminders(rules []string) ([]string, error) {
	out, seen := []string{}, map[string]bool{}
	for _, r := range rules {
		m := reminderRule.FindStringSubmatch(r)
		ok := m != nil
		if ok && m[1] != "" {
			n, _ := strconv.Atoi(m[1])
			ok = n <= MaxRemindDays*1440
		}
		if ok && m[2] != "" {
			n, _ := strconv.Atoi(m[2])
			ok = n <= MaxRemindDays
		}
		if ok && m[4] != "" {
			_, err := time.Parse("2006-01-02T15:04", m[4])
			ok = err == nil
		}
		if !ok {
			return nil, Invalid("reminder_valid", "reminders", "%q is not a reminder; use m:30, d:1:09:00 or at:2026-01-31T09:00, at most %d days ahead", r, MaxRemindDays)
		}
		if !seen[r] {
			seen[r], out = true, append(out, r)
		}
	}
	if len(out) > 10 {
		return nil, Invalid("reminder_count", "reminders", "ten reminders on one thing is the limit")
	}
	return out, nil
}

// RemindAt says when a rule goes off for a thing on date (which may be empty)
// at clock (empty when it has no time). ok is false when the rule has nothing to
// count from.
func RemindAt(rule, date, clock string, loc *time.Location) (at time.Time, ok bool) {
	m := reminderRule.FindStringSubmatch(rule)
	if m == nil {
		return at, false
	}
	parse := func(v string, back int) (time.Time, bool) {
		t, err := time.ParseInLocation("2006-01-02T15:04", v, loc)
		if err != nil {
			return t, false
		}
		return t.AddDate(0, 0, -back), true
	}
	switch {
	case m[4] != "":
		return parse(m[4], 0)
	case date == "":
		return at, false
	case m[3] != "":
		n, _ := strconv.Atoi(m[2])
		return parse(date+"T"+m[3], n)
	case clock == "":
		return at, false
	}
	n, _ := strconv.Atoi(m[1])
	at, ok = parse(date+"T"+clock, 0)
	return at.Add(-time.Duration(n) * time.Minute), ok
}

// LatestReminder is the most recent of the rules to have gone off by now. A
// server that was off for an hour then says one thing, not three.
func LatestReminder(rules []string, date, clock string, now time.Time) (best time.Time, ok bool) {
	for _, r := range rules {
		if at, valid := RemindAt(r, date, clock, now.Location()); valid && !at.After(now) && (!ok || at.After(best)) {
			best, ok = at, true
		}
	}
	return best, ok
}

// DescribeReminder is a rule in words.
func DescribeReminder(rule string) string {
	m := reminderRule.FindStringSubmatch(rule)
	switch {
	case m == nil:
		return rule
	case m[4] != "":
		t, _ := time.Parse("2006-01-02T15:04", m[4])
		return t.Format("Mon, Jan 2 at " + SpokenClock)
	case m[3] != "":
		n, _ := strconv.Atoi(m[2])
		switch n {
		case 0:
			return "that day at " + Spoken(m[3])
		case 1:
			return "the day before at " + Spoken(m[3])
		}
		return fmt.Sprintf("%d days before at %s", n, Spoken(m[3]))
	}
	n, _ := strconv.Atoi(m[1])
	switch {
	case n == 0:
		return "at the time"
	case n%1440 == 0:
		return plural(n/1440, "day") + " before"
	case n%60 == 0:
		return plural(n/60, "hour") + " before"
	}
	return plural(n, "minute") + " before"
}

func plural(n int, unit string) string {
	if n == 1 {
		return "1 " + unit
	}
	return strconv.Itoa(n) + " " + unit + "s"
}

// WithoutTime drops the rules that count from a time, for a thing that no longer
// has one.
func WithoutTime(rules []string) []string {
	out := []string{}
	for _, r := range rules {
		if !strings.HasPrefix(r, "m:") {
			out = append(out, r)
		}
	}
	return out
}
