package domain

import (
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/teambition/rrule-go"
)

var weekdays = []string{"SU", "MO", "TU", "WE", "TH", "FR", "SA"}

// CleanRepeat checks a task's repeat rule and ties it to a day: "weekly" for a
// task due on a Friday becomes "weekly on Friday". due may be empty.
func CleanRepeat(rule, due, today string) (string, error) {
	rule = strings.TrimPrefix(strings.ToUpper(strings.TrimSpace(rule)), "RRULE:")
	if rule == "" {
		return "", nil
	}
	bad := Invalid("repeat_valid", "repeat", "a task repeats by day, week, month or year, as in FREQ=WEEKLY;BYDAY=FR")
	p := map[string]string{}
	for _, part := range strings.Split(rule, ";") {
		k, v, ok := strings.Cut(part, "=")
		if !ok {
			return "", bad
		}
		p[k] = v
	}
	on, err := time.Parse(DateLayout, firstOf(due, today))
	if err != nil {
		return "", bad
	}
	out := "FREQ=" + p["FREQ"]
	if n, err := strconv.Atoi(p["INTERVAL"]); p["INTERVAL"] != "" && (err != nil || n < 1 || n > 99) {
		return "", bad
	} else if n > 1 {
		out += ";INTERVAL=" + strconv.Itoa(n)
	}
	switch p["FREQ"] {
	case "DAILY":
	case "WEEKLY":
		out += ";BYDAY=" + firstOf(p["BYDAY"], weekdays[on.Weekday()])
	case "MONTHLY":
		out += ";BYMONTHDAY=" + firstOf(p["BYMONTHDAY"], strconv.Itoa(on.Day()))
	case "YEARLY":
		out += ";BYMONTH=" + firstOf(p["BYMONTH"], strconv.Itoa(int(on.Month()))) + ";BYMONTHDAY=" + firstOf(p["BYMONTHDAY"], strconv.Itoa(on.Day()))
	default:
		return "", bad
	}
	if _, err := rrule.StrToROption(out); err != nil {
		return "", bad
	}
	if _, ok := NextRepeat(out, on.Format(DateLayout), on.Format(DateLayout)); !ok {
		return "", bad
	}
	return out, nil
}

func firstOf(a, b string) string {
	if a != "" {
		return a
	}
	return b
}

// NextRepeat is the first date the rule lands on that is on or after from.
// anchor is where counting starts: every second week needs a week to count from.
func NextRepeat(rule, anchor, from string) (string, bool) {
	start, err := time.Parse(DateLayout, anchor)
	if err != nil {
		return "", false
	}
	after, err := time.Parse(DateLayout, from)
	if err != nil {
		return "", false
	}
	opt, err := rrule.StrToROption(rule)
	if err != nil {
		return "", false
	}
	// The 31st of a short month is its last day, not a month left out.
	if len(opt.Bymonthday) == 1 && opt.Bymonthday[0] > 28 {
		for d := 28; d < opt.Bymonthday[0]; d++ {
			opt.Bymonthday = append(opt.Bymonthday, d)
		}
		opt.Bysetpos = []int{-1}
	}
	opt.Dtstart = start
	r, err := rrule.NewRRule(*opt)
	if err != nil {
		return "", false
	}
	next := r.After(after, true)
	return next.Format(DateLayout), !next.IsZero()
}

// Appears is the day a repeat starts to show: the week it is due in for a weekly
// one, its month for a monthly one, and otherwise the day itself.
func Appears(rule, due string, weekStart int) string {
	d, err := time.Parse(DateLayout, due)
	if err != nil {
		return due
	}
	switch {
	case strings.Contains(rule, "FREQ=WEEKLY"):
		if strings.Contains(rule, ",") {
			return due // several days a week: each shows on its own day
		}
		d = d.AddDate(0, 0, -((int(d.Weekday()) - weekStart + 7) % 7))
	case strings.Contains(rule, "FREQ=MONTHLY"), strings.Contains(rule, "FREQ=YEARLY"):
		d = d.AddDate(0, 0, 1-d.Day())
	}
	return d.Format(DateLayout)
}

// DescribeRepeat is a rule in words: "every Friday", "every 2 weeks on Monday".
func DescribeRepeat(rule string) string {
	opt, err := rrule.StrToROption(rule)
	if rule == "" || err != nil {
		return ""
	}
	every := func(unit string) string {
		if opt.Interval > 1 {
			return fmt.Sprintf("every %d %ss", opt.Interval, unit)
		}
		return "every " + unit
	}
	switch opt.Freq {
	case rrule.DAILY:
		return every("day")
	case rrule.WEEKLY:
		_, by, _ := strings.Cut(rule, "BYDAY=")
		by, _, _ = strings.Cut(by, ";")
		if by == "MO,TU,WE,TH,FR" && opt.Interval <= 1 {
			return "every weekday"
		}
		names := []string{}
		for _, d := range strings.Split(by, ",") {
			for i, w := range weekdays {
				if w == d {
					names = append(names, time.Weekday(i).String())
				}
			}
		}
		days := strings.Join(names, " and ")
		if len(names) > 2 {
			days = strings.Join(names[:len(names)-1], ", ") + " and " + names[len(names)-1]
		}
		if opt.Interval > 1 {
			return every("week") + " on " + days
		}
		return "every " + days
	case rrule.MONTHLY:
		return fmt.Sprintf("%s on the %s", every("month"), ordinal(opt.Bymonthday))
	}
	month := time.January
	if len(opt.Bymonth) > 0 {
		month = time.Month(opt.Bymonth[0])
	}
	day := 1
	if len(opt.Bymonthday) > 0 {
		day = opt.Bymonthday[0]
	}
	return fmt.Sprintf("%s on %s %d", every("year"), month.String()[:3], day)
}

func ordinal(days []int) string {
	if len(days) == 0 {
		return "1st"
	}
	n := days[0]
	suffix := "th"
	if n%100 < 11 || n%100 > 13 {
		switch n % 10 {
		case 1:
			suffix = "st"
		case 2:
			suffix = "nd"
		case 3:
			suffix = "rd"
		}
	}
	return strconv.Itoa(n) + suffix
}
