package domain

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// Captured is a task as somebody typed it, with the parts Capture understood
// taken out of the title. Empty fields were not mentioned.
type Captured struct {
	Title           string `json:"title"`
	DueOn           string `json:"due_on,omitempty"`
	DueTime         string `json:"due_time,omitempty"`
	FocusOn         string `json:"focus_on,omitempty"`
	Priority        int    `json:"priority,omitempty"`
	EstimateMinutes int    `json:"estimate_minutes,omitempty"`
	Within          string `json:"within,omitempty"`
	Repeat          string `json:"repeat,omitempty"`
}

const dayWords = `(?:mon|tue|wed|thu|fri|sat|sun)(?:day|sday|nesday|rsday|urday)?`

const monthWords = `(jan|feb|mar|apr|may|jun|jul|aug|sep|sept|oct|nov|dec)(?:uary|ruary|ch|il|e|y|ust|tember|ember|ober)?`

var (
	capRemind   = regexp.MustCompile(`(?i)^ (?:please )?remind me (?:to |about )?`)
	capPriority = regexp.MustCompile(` !([123]) `)
	capWithin   = regexp.MustCompile(` #([\p{L}\d_-]+) `)
	capEvery    = regexp.MustCompile(`(?i) every (other |\d{1,2} )?(?:(day|weekday|week|month|year)s?|(` + dayWords + `(?:(?:, and |, | and )` + dayWords + `)*))(?: on the (\d{1,2})(?:st|nd|rd|th)?)? `)
	capDays     = regexp.MustCompile(`(?i)(mon|tue|wed|thu|fri|sat|sun)`)
	capIn       = regexp.MustCompile(`(?i) in (\d{1,3}) ?(minutes|minute|mins|min|m|hours|hour|hrs|hr|h) `)
	capLength   = regexp.MustCompile(`(?i) (\d+(?:\.\d)?)(h|hr|m|min) `)
	capToday    = regexp.MustCompile(`(?i) (?:by |on |due )?(today|tonight|tomorrow|tmr) `)
	capWeekday  = regexp.MustCompile(`(?i) (?:by |on |due |next )?(mon|tue|wed|thu|fri|sat|sun)(?:day|sday|nesday|rsday|urday)? `)
	capISO      = regexp.MustCompile(`(?i) (?:by |on |due )?(\d{4}-\d{2}-\d{2}) `)
	capMonthDay = regexp.MustCompile(`(?i) (?:by |on |due )?` + monthWords + ` (\d{1,2})(?:st|nd|rd|th)? `)
	capDayMonth = regexp.MustCompile(`(?i) (?:by |on |due )?(?:the )?(\d{1,2})(?:st|nd|rd|th)? (?:of )?` + monthWords + ` `)
	capAhead    = regexp.MustCompile(`(?i) in (\d{1,3}) (day|week)s? `)
	capMeridiem = regexp.MustCompile(`(?i) (?:at )?(\d{1,2})(?::(\d{2}))? ?(am|pm) `)
	capClock    = regexp.MustCompile(` (?:at )?([01]?\d|2[0-3]):([0-5]\d) `)
	capBareHour = regexp.MustCompile(`(?i) at (\d{1,2}) $`)
)

// Capture reads a line like "Call mum tomorrow 5pm !2 30m #work". Only words it
// is sure about are taken out; the rest is the title. today and now are the
// owner's own. It has a twin in web/src/capture.ts, and testdata/capture.json
// holds both to the same answers.
func Capture(text, today, now string) Captured {
	out := Captured{}
	t := " " + strings.Join(strings.Fields(text), " ") + " "
	take := func(re *regexp.Regexp, fn func(m []string) bool) {
		at := re.FindStringSubmatchIndex(t)
		if at == nil {
			return
		}
		if m := re.FindStringSubmatch(t); fn(m) {
			t = t[:at[0]] + " " + t[at[1]:]
		}
	}
	day0, _ := time.Parse(DateLayout, today)
	add := func(n int) string { return day0.AddDate(0, 0, n).Format(DateLayout) }
	num := func(s string) int { n, _ := strconv.Atoi(s); return n }
	at := func(m int) string { return fmt.Sprintf("%02d:%02d", m/60, m%60) }

	take(capRemind, func([]string) bool { return true })
	take(capPriority, func(m []string) bool { out.Priority = num(m[1]); return true })
	take(capWithin, func(m []string) bool {
		out.Within = strings.ReplaceAll(strings.ToLower(m[1]), "_", " ")
		return true
	})
	first := "" // where a repeat starts when no date is given
	take(capEvery, func(m []string) bool {
		every := ""
		if n := num(strings.TrimSpace(m[1])); n > 1 {
			every = ";INTERVAL=" + strconv.Itoa(n)
		} else if m[1] != "" && n == 0 {
			every = ";INTERVAL=2"
		}
		first = today
		unit := strings.ToLower(m[2])
		if m[4] != "" && (unit != "month" || num(m[4]) < 1 || num(m[4]) > 31) {
			return false
		}
		switch unit {
		case "day":
			out.Repeat = "FREQ=DAILY" + every
		case "week":
			out.Repeat = "FREQ=WEEKLY" + every
		case "year":
			out.Repeat = "FREQ=YEARLY" + every
		case "month":
			out.Repeat = "FREQ=MONTHLY" + every
			if m[4] != "" {
				out.Repeat += ";BYMONTHDAY=" + strconv.Itoa(num(m[4]))
			}
		default:
			list := "MO,TU,WE,TH,FR"
			if unit == "" {
				said := map[string]bool{}
				for _, d := range capDays.FindAllString(m[3], -1) {
					said[strings.ToUpper(d[:2])] = true
				}
				days := []string{}
				for _, d := range []string{"MO", "TU", "WE", "TH", "FR", "SA", "SU"} {
					if said[d] {
						days = append(days, d)
					}
				}
				list = strings.Join(days, ",")
			}
			out.Repeat = "FREQ=WEEKLY" + every + ";BYDAY=" + list
		}
		return true
	})
	if clock, err := time.Parse("15:04", now); err == nil {
		take(capIn, func(m []string) bool {
			n := num(m[1])
			if strings.HasPrefix(strings.ToLower(m[2]), "h") {
				n *= 60
			}
			n += clock.Hour()*60 + clock.Minute()
			out.DueOn, out.DueTime = add(n/1440), at(n%1440)
			if n < 1440 {
				out.FocusOn = today
			}
			return true
		})
	}
	take(capLength, func(m []string) bool {
		n, _ := strconv.ParseFloat(m[1], 64)
		if strings.HasPrefix(strings.ToLower(m[2]), "h") {
			n *= 60
		}
		out.EstimateMinutes = int(n + 0.5)
		return true
	})
	if out.DueOn == "" {
		take(capToday, func(m []string) bool {
			switch strings.ToLower(m[1]) {
			case "tomorrow", "tmr":
				out.DueOn = add(1)
			case "tonight":
				out.DueOn, out.FocusOn, out.DueTime = today, today, "20:00"
			default:
				out.DueOn, out.FocusOn = today, today
			}
			return true
		})
	}
	if out.DueOn == "" {
		take(capWeekday, func(m []string) bool {
			want := strings.Index("sunmontuewedthufrisat", strings.ToLower(m[1])) / 3
			n := (want - int(day0.Weekday()) + 7) % 7
			if n == 0 {
				n = 7
			}
			out.DueOn = add(n)
			return true
		})
	}
	if out.DueOn == "" {
		take(capISO, func(m []string) bool {
			_, err := time.Parse(DateLayout, m[1])
			out.DueOn = m[1]
			if err != nil {
				out.DueOn = ""
			}
			return err == nil
		})
	}
	onDate := func(month, day string) bool {
		mo := strings.Index("janfebmaraprmayjunjulaugsepoctnovdec", strings.ToLower(month)[:3])/3 + 1
		d := time.Date(day0.Year(), time.Month(mo), num(day), 0, 0, 0, 0, time.UTC)
		if d.Before(day0) {
			d = time.Date(day0.Year()+1, time.Month(mo), num(day), 0, 0, 0, 0, time.UTC)
		}
		if int(d.Month()) != mo {
			return false // there is no such day
		}
		out.DueOn = d.Format(DateLayout)
		return true
	}
	if out.DueOn == "" {
		take(capMonthDay, func(m []string) bool { return onDate(m[1], m[2]) })
	}
	if out.DueOn == "" {
		take(capDayMonth, func(m []string) bool { return onDate(m[2], m[1]) })
	}
	if out.DueOn == "" {
		take(capAhead, func(m []string) bool {
			n := num(m[1])
			if strings.EqualFold(m[2], "week") {
				n *= 7
			}
			out.DueOn = add(n)
			return true
		})
	}
	timed := out.DueTime != "" && out.DueTime != "20:00"
	if !timed {
		take(capMeridiem, func(m []string) bool {
			h, mm := num(m[1]), num(m[2])
			if h > 12 || mm > 59 {
				return false
			}
			h %= 12
			if strings.EqualFold(m[3], "pm") {
				h += 12
			}
			out.DueTime, timed = at(h*60+mm), true
			return true
		})
	}
	if !timed {
		take(capClock, func(m []string) bool { out.DueTime, timed = at(num(m[1])*60+num(m[2])), true; return true })
	}
	if !timed {
		// "at 2" is the afternoon and "at 9" the morning, as people mean it.
		take(capBareHour, func(m []string) bool {
			h := num(m[1])
			if h < 1 || h > 23 {
				return false
			}
			if h < 7 {
				h += 12
			}
			out.DueTime = at(h * 60)
			return true
		})
	}
	if out.Repeat != "" && out.DueOn == "" {
		if strings.HasPrefix(out.Repeat, "FREQ=DAILY") && out.DueTime != "" && out.DueTime <= now {
			first = add(1)
		}
		if out.DueOn = first; strings.Contains(out.Repeat, ";BY") {
			out.DueOn, _ = NextRepeat(out.Repeat, first, first)
		}
	}
	if out.DueTime != "" && out.DueOn == "" {
		out.DueOn, out.FocusOn = today, today
	}
	out.Title = strings.Join(strings.Fields(t), " ")
	return out
}
