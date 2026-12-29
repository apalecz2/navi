package workspace

import (
	"context"
	"encoding/csv"
	"encoding/json"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/aidenpaleczny/navi/internal/domain"
	"github.com/aidenpaleczny/navi/internal/store"
)

// ImportInput is a spreadsheet of days: one row a day with a column per habit,
// or the same thing turned on its side.
type ImportInput struct {
	CSV string `json:"csv"`
	// DayFirst reads 03/04 as 3 April.
	DayFirst bool `json:"day_first"`
	// Columns maps a column heading to what to do with it: "skip", "new", or
	// the id of an existing habit or tracker. Unlisted columns are matched by
	// title and created when nothing matches.
	Columns  map[string]string `json:"columns"`
	ParentID *string           `json:"parent_id"`
	Commit   bool              `json:"commit"`
}

// ImportColumn is what one column turned out to be.
type ImportColumn struct {
	Name    string `json:"name"`
	Kind    string `json:"kind"` // habit or tracker
	Target  string `json:"target"`
	Matched string `json:"matched,omitempty"`
	Done    int    `json:"done"`
	Missed  int    `json:"missed"`
	Blank   int    `json:"blank"`
	Values  int    `json:"values"`
	Added   int    `json:"added"`

	days []cell
}

type cell struct {
	date  string
	done  bool
	value float64
}

// ImportResult is the preview, or what was written.
type ImportResult struct {
	From     string          `json:"from"`
	To       string          `json:"to"`
	Rows     int             `json:"rows"`
	Bad      []string        `json:"bad"` // rows whose date could not be read
	Columns  []*ImportColumn `json:"columns"`
	Imported bool            `json:"imported"`
}

var truthy = []string{"x", "✓", "✔", "✅", "☑", "y", "yes", "true", "done", "t"}
var falsy = []string{"0", "n", "no", "false", "-", "✗", "✘", "❌", "missed", "f"}

func parseSheetDate(v string, dayFirst bool) (string, bool) {
	v = strings.TrimSpace(v)
	layouts := []string{"2006-01-02", "2006/1/2", "1/2/2006", "1/2/06", "1-2-2006", "Jan 2, 2006", "January 2, 2006", "Mon, Jan 2, 2006", "Monday, January 2, 2006", "2 Jan 2006", "2-Jan-2006", "2-Jan-06", "Jan 2 2006"}
	if dayFirst {
		layouts = append([]string{"2/1/2006", "2/1/06", "2-1-2006", "2.1.2006"}, layouts...)
	}
	for _, l := range layouts {
		if t, err := time.Parse(l, v); err == nil {
			return t.Format(domain.DateLayout), true
		}
	}
	return "", false
}

// Import reads a sheet, and with Commit writes it. Days a habit already has a
// row for are left as they are, so importing twice changes nothing.
func (s *Service) Import(ctx context.Context, in ImportInput) (ImportResult, error) {
	res := ImportResult{Bad: []string{}, Columns: []*ImportColumn{}}
	r := csv.NewReader(strings.NewReader(strings.TrimPrefix(in.CSV, "\ufeff")))
	r.FieldsPerRecord, r.LazyQuotes = -1, true
	if line, _, _ := strings.Cut(in.CSV, "\n"); strings.Count(line, "\t") > strings.Count(line, ",") {
		r.Comma = '\t' // pasted straight from a spreadsheet
	}
	rows, err := r.ReadAll()
	if err != nil {
		return res, domain.Invalid("csv_valid", "csv", "that is not a readable CSV: %v", err)
	}
	rows = slices.DeleteFunc(rows, func(row []string) bool {
		return !slices.ContainsFunc(row, func(c string) bool { return strings.TrimSpace(c) != "" })
	})
	if len(rows) < 2 {
		return res, domain.Invalid("csv_rows", "csv", "the sheet needs a heading row and at least one day")
	}
	if n := 0; len(rows[0]) > 2 {
		for _, c := range rows[0][1:] {
			if _, ok := parseSheetDate(c, in.DayFirst); ok {
				n++
			}
		}
		if n > (len(rows[0])-1)/2 { // dates run across the top
			rows = transpose(rows)
		}
	}
	// The date is the first column that mostly holds dates.
	dateCol, best := 0, 0
	for c := range rows[0] {
		n := 0
		for _, row := range rows[1:] {
			if c < len(row) {
				if _, ok := parseSheetDate(row[c], in.DayFirst); ok {
					n++
				}
			}
		}
		if n > best {
			dateCol, best = c, n
		}
	}
	if best == 0 {
		return res, domain.Invalid("csv_dates", "csv", "no column of dates was found; dates like 2026-01-31 or 1/31/2026 work")
	}

	today, loc := s.Today(ctx)
	objs, err := s.st.ListObjects(ctx)
	if err != nil {
		return res, err
	}
	for c, name := range rows[0] {
		if name = strings.TrimSpace(name); c == dateCol || name == "" {
			continue
		}
		col := &ImportColumn{Name: name, Kind: "habit", Target: in.Columns[name]}
		numeric := true
		for i, row := range rows[1:] {
			date, ok := parseSheetDate(at(row, dateCol), in.DayFirst)
			if !ok {
				if len(res.Columns) == 0 {
					res.Bad = append(res.Bad, fmt.Sprintf("row %d: %q", i+2, at(row, dateCol)))
				}
				continue
			}
			if date > today {
				continue
			}
			if res.From == "" || date < res.From {
				res.From = date
			}
			res.To = max(res.To, date)
			if len(res.Columns) == 0 {
				res.Rows++
			}
			v := strings.ToLower(strings.TrimSpace(at(row, c)))
			num, numErr := strconv.ParseFloat(v, 64)
			switch {
			case v == "":
				col.Blank++
				continue
			case slices.Contains(falsy, v):
				numeric = numeric && v == "0"
				col.days = append(col.days, cell{date, false, 0})
			case slices.Contains(truthy, v):
				numeric = false
				col.days = append(col.days, cell{date, true, 1})
			case numErr == nil:
				col.days = append(col.days, cell{date, num != 0, num})
			default:
				numeric = false
				col.days = append(col.days, cell{date, true, 1}) // any other note means something was done
			}
		}
		// Numbers other than 0 and 1 are measurements, not ticks.
		if numeric && slices.ContainsFunc(col.days, func(d cell) bool { return d.value != 0 && d.value != 1 }) {
			col.Kind, col.Values = "tracker", len(col.days)
		} else {
			for _, d := range col.days {
				if d.done {
					col.Done++
				} else {
					col.Missed++
				}
			}
		}
		if col.Target == "" {
			col.Target = "new"
			for _, o := range objs {
				if o.Type == col.Kind && strings.EqualFold(strings.TrimSpace(o.Title), name) {
					col.Target, col.Matched = o.ID, o.Title
				}
			}
		}
		res.Columns = append(res.Columns, col)
	}
	if !in.Commit {
		return res, nil
	}

	for _, col := range res.Columns {
		if col.Target == "skip" || len(col.days) == 0 {
			continue
		}
		place := Placement{ParentID: in.ParentID}
		if col.Kind == "tracker" {
			if col.Target == "new" {
				t, err := s.CreateTracker(ctx, col.Name, store.Tracker{}, place)
				if err != nil {
					return res, err
				}
				col.Target = t.ID
			}
			for _, d := range col.days {
				if err := s.st.LogTracker(ctx, col.Target, d.date, &d.value, ""); err != nil {
					return res, err
				}
				col.Added++
			}
			continue
		}
		if col.Target == "new" {
			hour := "09:00"
			if low := strings.ToLower(col.Name); strings.Contains(low, "night") || strings.Contains(low, "evening") || strings.Contains(low, "pm") {
				hour = "21:00"
			}
			off := false
			if col.Target, err = s.CreateHabit(ctx, HabitInput{Title: &col.Name, Notify: &off,
				Schedule: json.RawMessage(`{"kind":"fixed","rrule":"FREQ=DAILY","at":"` + hour + `"}`)}, place); err != nil {
				return res, err
			}
		}
		item, err := s.st.GetItem(ctx, col.Target)
		if err != nil {
			return res, err
		}
		var days []store.ImportDay
		for _, d := range col.days {
			status := domain.StatusMissed
			if d.done {
				status = domain.StatusCompleted
			}
			day, _ := parseDay("date", d.date, loc)
			days = append(days, store.ImportDay{At: timeOfDay(item.Schedule, day), Status: status})
		}
		if col.Added, err = s.st.ImportDays(ctx, col.Target, days, func(t time.Time) string { return t.In(loc).Format(domain.DateLayout) }); err != nil {
			return res, err
		}
	}
	res.Imported = true
	return res, nil
}

func at(row []string, i int) string {
	if i < len(row) {
		return row[i]
	}
	return ""
}

func transpose(rows [][]string) [][]string {
	width := 0
	for _, r := range rows {
		width = max(width, len(r))
	}
	out := make([][]string, width)
	for c := range out {
		out[c] = make([]string, len(rows))
		for r := range rows {
			out[c][r] = at(rows[r], c)
		}
	}
	return out
}
