// Package wsapi is the workspace over HTTP: thin handlers that decode, call
// internal/workspace and encode. No rule lives here.
package wsapi

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"strconv"
	"time"

	"github.com/aidenpaleczny/navi/internal/domain"
	"github.com/aidenpaleczny/navi/internal/store"
	"github.com/aidenpaleczny/navi/internal/workspace"
)

const maxBody = 8 << 20 // a decade of a wide spreadsheet is under one

// Syncer is the calendar sync as the settings page sees it.
type Syncer interface {
	Status() any
	Kick()
}

// API mounts the routes.
type API struct {
	ws      *workspace.Service
	st      *store.Store
	log     *slog.Logger
	sync    Syncer
	connect map[string]string
	build   string
}

// Serving says which build of the browser app this server hands out.
func (a *API) Serving(build string) *API { a.build = build; return a }

// New returns an API. sync may be nil. connect is shown on the settings page:
// what to paste into Claude to connect it.
func New(ws *workspace.Service, log *slog.Logger, sync Syncer, connect map[string]string) *API {
	return &API{ws: ws, st: ws.Store(), log: log, sync: sync, connect: connect}
}

type none struct{}

// handle adapts a typed function to a route. In is decoded from the body when
// there is one; an unknown field is an error, so a typo cannot pass as success.
func handle[In, Out any](a *API, fn func(ctx context.Context, r *http.Request, in In) (Out, error)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var in In
		if r.Method != http.MethodGet && r.ContentLength != 0 {
			dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxBody))
			dec.DisallowUnknownFields()
			if err := dec.Decode(&in); err != nil && !errors.Is(err, io.EOF) {
				a.write(w, http.StatusBadRequest, map[string]string{"error": "bad_request", "message": "the request could not be read: " + err.Error()})
				return
			}
		}
		out, err := fn(store.WithActor(r.Context(), "web"), r, in)
		if err != nil {
			a.fail(w, r, err)
			return
		}
		if _, empty := any(out).(none); empty {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		a.write(w, http.StatusOK, out)
	}
}

func (a *API) write(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	if err := json.NewEncoder(w).Encode(v); err != nil {
		a.log.Debug("encode response", "err", err)
	}
}

func (a *API) fail(w http.ResponseWriter, r *http.Request, err error) {
	var ve *domain.ValidationError
	switch {
	case errors.As(err, &ve):
		a.write(w, http.StatusBadRequest, map[string]string{"error": ve.Rule, "message": ve.Message, "field": ve.Field})
	case errors.Is(err, store.ErrNotFound):
		a.write(w, http.StatusNotFound, map[string]string{"error": "not_found", "message": "that no longer exists"})
	case errors.Is(err, errConflict):
		a.write(w, http.StatusConflict, map[string]string{"error": "conflict", "message": "this page changed somewhere else since you opened it"})
	case r.Context().Err() != nil:
		// The page went away; nobody is reading.
	default:
		a.log.Error("workspace request", "method", r.Method, "path", r.URL.Path, "err", err)
		a.write(w, http.StatusInternalServerError, map[string]string{"error": "internal", "message": "something went wrong on the server"})
	}
}

var errConflict = errors.New("wsapi: note changed")

type made struct {
	ID string `json:"id"`
}

type create struct {
	Type      string              `json:"type"`
	Title     string              `json:"title"`
	TargetID  *string             `json:"target_id"`
	Placement workspace.Placement `json:"place"`

	Task    *workspace.TaskInput  `json:"task"`
	Habit   *workspace.HabitInput `json:"habit"`
	Goal    *workspace.GoalInput  `json:"goal"`
	Tracker *store.Tracker        `json:"tracker"`
	Body    string                `json:"body"`
}

// create makes any kind of object, so the map has one way to add things.
func (a *API) create(ctx context.Context, _ *http.Request, in create) (made, error) {
	var id string
	var err error
	switch in.Type {
	case "task":
		if in.Task == nil {
			in.Task = &workspace.TaskInput{}
		}
		in.Task.Title = &in.Title
		var t store.Task
		t, err = a.ws.CreateTask(ctx, *in.Task, in.Placement)
		id = t.ID
	case "habit":
		if in.Habit == nil {
			in.Habit = &workspace.HabitInput{}
		}
		in.Habit.Title = &in.Title
		id, err = a.ws.CreateHabit(ctx, *in.Habit, in.Placement)
	case "goal":
		if in.Goal == nil {
			in.Goal = &workspace.GoalInput{}
		}
		in.Goal.Title = in.Title
		id, err = a.ws.CreateGoal(ctx, *in.Goal, in.Placement)
	case "note":
		var n store.Note
		n, err = a.ws.CreateNote(ctx, in.Title, in.Body, in.Placement)
		id = n.ID
	case "tracker":
		if in.Tracker == nil {
			in.Tracker = &store.Tracker{}
		}
		var t store.Tracker
		t, err = a.ws.CreateTracker(ctx, in.Title, *in.Tracker, in.Placement)
		id = t.ID
	default:
		var o store.Object
		o, err = a.ws.CreateObject(ctx, in.Type, in.Title, in.TargetID, in.Placement)
		id = o.ID
	}
	return made{id}, err
}

func parseUntil(v *string) (*time.Time, error) {
	if v == nil || *v == "" {
		return nil, nil
	}
	t, err := time.Parse(time.RFC3339, *v)
	if err != nil {
		return nil, domain.Invalid("time_valid", "until", "until must be a time")
	}
	return &t, nil
}

// Mount adds the routes.
func (a *API) Mount(mux *http.ServeMux) {
	q := func(r *http.Request, k string) string { return r.URL.Query().Get(k) }
	id := func(r *http.Request) string { return r.PathValue("id") }
	route := func(pattern string, h http.HandlerFunc) {
		method, path, _ := cut(pattern)
		mux.HandleFunc(method+" /api/ws"+path, h)
	}

	// --- reading ---
	route("GET /state", handle(a, func(ctx context.Context, _ *http.Request, _ none) (workspace.State, error) { return a.ws.State(ctx) }))
	route("GET /rev", handle(a, func(ctx context.Context, _ *http.Request, _ none) (map[string]any, error) {
		today, _ := a.ws.Today(ctx)
		return map[string]any{"rev": a.st.Rev(), "today": today, "build": a.build}, nil
	}))
	route("GET /range", handle(a, func(ctx context.Context, r *http.Request, _ none) (workspace.Range, error) {
		return a.ws.Range(ctx, q(r, "from"), q(r, "to"))
	}))
	route("GET /search", handle(a, func(ctx context.Context, r *http.Request, _ none) ([]workspace.Hit, error) {
		return a.ws.Search(ctx, q(r, "q"), 30)
	}))
	route("GET /review", handle(a, func(ctx context.Context, r *http.Request, _ none) (workspace.Review, error) {
		return a.ws.Review(ctx, q(r, "from"), q(r, "to"))
	}))
	route("GET /burndown", handle(a, func(ctx context.Context, r *http.Request, _ none) ([]workspace.BurnDay, error) {
		return a.ws.Burndown(ctx, q(r, "scope"), q(r, "from"), q(r, "to"), q(r, "unit"))
	}))
	route("GET /exercise", handle(a, func(ctx context.Context, r *http.Request, _ none) ([]store.ExerciseSet, error) {
		return a.st.ExerciseHistory(ctx, q(r, "title"))
	}))
	route("GET /goals/{id}/history", handle(a, func(ctx context.Context, r *http.Request, _ none) ([]workspace.Goal, error) {
		return a.ws.GoalHistory(ctx, id(r), 12)
	}))
	route("GET /history/{id}", handle(a, func(ctx context.Context, r *http.Request, _ none) ([]store.ObjectEvent, error) {
		return a.st.History(ctx, id(r), 50)
	}))
	route("GET /notes/{id}", handle(a, func(ctx context.Context, r *http.Request, _ none) (store.Note, error) {
		return a.st.GetNote(ctx, id(r))
	}))
	route("GET /journal/{date}", handle(a, func(ctx context.Context, r *http.Request, _ none) (*store.Note, error) {
		n, err := a.ws.Journal(ctx, r.PathValue("date"), false)
		if errors.Is(err, store.ErrNotFound) {
			return nil, nil // a blank day is not an error
		}
		return &n, err
	}))
	route("GET /connect", handle(a, func(context.Context, *http.Request, none) (map[string]string, error) { return a.connect, nil }))
	mux.HandleFunc("GET /api/ws/export", func(w http.ResponseWriter, r *http.Request) {
		dump, err := a.st.Export(r.Context())
		if err != nil {
			a.fail(w, r, err)
			return
		}
		w.Header().Set("Content-Disposition", `attachment; filename="navi-`+time.Now().Format("2006-01-02")+`.json"`)
		a.write(w, http.StatusOK, dump)
	})

	// --- the map ---
	route("POST /objects", handle(a, a.create))
	route("PATCH /objects", handle(a, func(ctx context.Context, _ *http.Request, in map[string]store.Fields) (none, error) {
		for k := range in {
			_, err := a.ws.PatchObjects(ctx, in, k)
			return none{}, err
		}
		return none{}, nil
	}))
	route("DELETE /objects/{id}", handle(a, func(ctx context.Context, r *http.Request, _ none) (none, error) {
		return none{}, a.ws.Archive(ctx, id(r))
	}))
	route("POST /undo", handle(a, func(ctx context.Context, _ *http.Request, _ none) (none, error) { return none{}, a.ws.Undo(ctx, "") }))
	route("POST /redo", handle(a, func(ctx context.Context, _ *http.Request, _ none) (none, error) { return none{}, a.ws.Redo(ctx) }))
	type link struct {
		From     string `json:"from_id"`
		To       string `json:"to_id"`
		Relation string `json:"relation"`
	}
	route("POST /links", handle(a, func(ctx context.Context, _ *http.Request, in link) (store.Link, error) {
		return a.st.CreateLink(ctx, in.From, in.To, in.Relation)
	}))
	route("DELETE /links/{id}", handle(a, func(ctx context.Context, r *http.Request, _ none) (none, error) {
		return none{}, a.st.DeleteLink(ctx, id(r))
	}))

	// --- records ---
	route("PATCH /tasks/{id}", handle(a, func(ctx context.Context, r *http.Request, in workspace.TaskInput) (store.Task, error) {
		return a.ws.UpdateTask(ctx, id(r), in)
	}))
	type note struct {
		Body string  `json:"body"`
		Base *string `json:"base"` // the text the edit started from
	}
	route("PUT /notes/{id}", handle(a, func(ctx context.Context, r *http.Request, in note) (store.Note, error) {
		if in.Base != nil {
			cur, err := a.st.GetNote(ctx, id(r))
			if err != nil {
				return cur, err
			}
			if cur.Body != *in.Base && cur.Body != in.Body {
				return cur, errConflict
			}
		}
		return a.st.SetNoteBody(ctx, id(r), in.Body)
	}))
	route("POST /journal/{date}", handle(a, func(ctx context.Context, r *http.Request, _ none) (store.Note, error) {
		return a.ws.Journal(ctx, r.PathValue("date"), true)
	}))
	route("PUT /trackers/{id}", handle(a, func(ctx context.Context, r *http.Request, in store.Tracker) (none, error) {
		in.ID = id(r)
		if in.Direction != "down" {
			in.Direction = "up"
		}
		return none{}, a.st.UpdateTracker(ctx, in)
	}))
	type trackerLog struct {
		Date  string   `json:"date"`
		Value *float64 `json:"value"`
		Note  string   `json:"note"`
	}
	route("POST /trackers/{id}/log", handle(a, func(ctx context.Context, r *http.Request, in trackerLog) (none, error) {
		return none{}, a.ws.LogTracker(ctx, id(r), in.Date, in.Value, in.Note)
	}))

	// --- habits ---
	route("PATCH /habits/{id}", handle(a, func(ctx context.Context, r *http.Request, in workspace.HabitInput) (none, error) {
		return none{}, a.ws.UpdateHabit(ctx, id(r), in)
	}))
	route("POST /habits/{id}/task", handle(a, func(ctx context.Context, r *http.Request, _ none) (store.Task, error) {
		return a.ws.HabitToTask(ctx, id(r))
	}))
	type until struct {
		Until *string `json:"until"`
	}
	route("POST /habits/{id}/pause", handle(a, func(ctx context.Context, r *http.Request, in until) (none, error) {
		t, err := parseUntil(in.Until)
		if err != nil {
			return none{}, err
		}
		return none{}, a.ws.PauseHabit(ctx, id(r), t)
	}))
	route("POST /pause", handle(a, func(ctx context.Context, _ *http.Request, in until) (none, error) {
		t, err := parseUntil(in.Until)
		if err != nil {
			return none{}, err
		}
		return none{}, a.ws.PauseAll(ctx, t)
	}))
	type habitDay struct {
		Date         string `json:"date"`
		Status       string `json:"status"`
		OccurrenceID string `json:"occurrence_id"`
	}
	route("POST /habits/{id}/day", handle(a, func(ctx context.Context, r *http.Request, in habitDay) (none, error) {
		if in.OccurrenceID != "" {
			return none{}, a.ws.SetOccurrence(ctx, in.OccurrenceID, in.Status)
		}
		return none{}, a.ws.SetHabitDay(ctx, id(r), in.Date, in.Status)
	}))
	type step struct {
		Date     string   `json:"date"`
		StepID   string   `json:"step_id"`
		SetNo    int      `json:"set_no"`
		Reps     *int     `json:"reps"`
		WeightKg *float64 `json:"weight_kg"`
		Seconds  *int     `json:"seconds"`
		Done     bool     `json:"done"`
	}
	route("POST /habits/{id}/step", handle(a, func(ctx context.Context, r *http.Request, in step) (none, error) {
		return none{}, a.ws.LogStep(ctx, id(r), in.Date, store.StepLog{StepID: in.StepID, SetNo: in.SetNo, Reps: in.Reps, WeightKg: in.WeightKg, Seconds: in.Seconds}, in.Done)
	}))
	type goal struct {
		Title   *string `json:"title"`
		Target  *int    `json:"target"`
		Percent *int    `json:"percent"`
		Note    *string `json:"note"`
	}
	route("PATCH /goals/{id}", handle(a, func(ctx context.Context, r *http.Request, in goal) (none, error) {
		return none{}, a.ws.UpdateGoal(ctx, id(r), in.Title, in.Target, in.Percent, in.Note)
	}))

	// --- time ---
	route("POST /timer", handle(a, func(ctx context.Context, _ *http.Request, in workspace.TimeInput) (store.TimeEntry, error) {
		return a.ws.StartTimer(ctx, in)
	}))
	type stop struct {
		At *string `json:"at"`
	}
	route("POST /timer/stop", handle(a, func(ctx context.Context, _ *http.Request, in stop) (none, error) {
		return none{}, a.ws.StopTimer(ctx, in.At)
	}))
	route("POST /time", handle(a, func(ctx context.Context, _ *http.Request, in workspace.TimeInput) (store.TimeEntry, error) {
		return a.ws.PutTime(ctx, "", in)
	}))
	route("PATCH /time/{id}", handle(a, func(ctx context.Context, r *http.Request, in workspace.TimeInput) (store.TimeEntry, error) {
		return a.ws.PutTime(ctx, id(r), in)
	}))
	route("DELETE /time/{id}", handle(a, func(ctx context.Context, r *http.Request, _ none) (none, error) {
		return none{}, a.st.DeleteTime(ctx, id(r))
	}))
	route("PUT /categories", handle(a, func(ctx context.Context, _ *http.Request, in store.TimeCategory) (store.TimeCategory, error) {
		if in.Name == "" {
			return in, domain.Invalid("name_required", "name", "a category needs a name")
		}
		return a.st.PutCategory(ctx, in)
	}))

	// --- calendar ---
	route("POST /events", handle(a, func(ctx context.Context, _ *http.Request, in workspace.EventInput) (store.Event, error) {
		return a.ws.CreateEvent(ctx, in)
	}))
	route("GET /events/{id}", handle(a, func(ctx context.Context, r *http.Request, _ none) (store.Event, error) {
		return a.st.GetEvent(ctx, id(r))
	}))
	route("PATCH /events/{id}", handle(a, func(ctx context.Context, r *http.Request, in workspace.EventInput) (store.Event, error) {
		return a.ws.UpdateEvent(ctx, id(r), q(r, "original"), in)
	}))
	route("GET /events/{id}/on", handle(a, func(ctx context.Context, r *http.Request, _ none) (workspace.Instance, error) {
		return a.ws.Appearance(ctx, id(r), q(r, "original"))
	}))
	type during struct {
		Original string `json:"original_start"`
		ObjectID string `json:"object_id"`
		On       bool   `json:"on"`
	}
	route("POST /events/{id}/done", handle(a, func(ctx context.Context, r *http.Request, in during) (none, error) {
		return none{}, a.ws.LinkEvent(ctx, id(r), in.Original, in.ObjectID, in.On)
	}))
	route("POST /events/{id}/log", handle(a, func(ctx context.Context, r *http.Request, in during) ([]store.TimeEntry, error) {
		return a.ws.LogEvent(ctx, id(r), in.Original)
	}))
	route("POST /planned/{id}", handle(a, func(ctx context.Context, r *http.Request, _ none) ([]store.TimeEntry, error) {
		return a.ws.LogDay(ctx, id(r))
	}))
	route("DELETE /events/{id}", handle(a, func(ctx context.Context, r *http.Request, _ none) (none, error) {
		return none{}, a.ws.DeleteEvent(ctx, id(r), q(r, "original"))
	}))
	type calendar struct {
		Color   *string `json:"color"`
		Visible *bool   `json:"visible"`
	}
	route("PATCH /calendars/{id}", handle(a, func(ctx context.Context, r *http.Request, in calendar) (none, error) {
		cals, err := a.st.ListCalendars(ctx)
		if err != nil {
			return none{}, err
		}
		for _, c := range cals {
			if c.ID == id(r) {
				if in.Color != nil {
					c.Color = *in.Color
				}
				if in.Visible != nil {
					c.Visible = *in.Visible
				}
				_, err := a.st.PutCalendar(ctx, c)
				return none{}, err
			}
		}
		return none{}, store.ErrNotFound
	}))
	route("DELETE /conflicts/{id}", handle(a, func(ctx context.Context, r *http.Request, _ none) (none, error) {
		return none{}, a.st.DismissConflict(ctx, id(r))
	}))
	route("GET /sync", handle(a, func(context.Context, *http.Request, none) (any, error) {
		if a.sync == nil {
			return map[string]bool{"configured": false}, nil
		}
		return a.sync.Status(), nil
	}))
	route("POST /sync", handle(a, func(context.Context, *http.Request, none) (none, error) {
		if a.sync != nil {
			a.sync.Kick()
		}
		return none{}, nil
	}))

	// --- everything else ---
	route("PATCH /settings", handle(a, func(ctx context.Context, _ *http.Request, in json.RawMessage) (workspace.Settings, error) {
		return a.ws.SaveSettings(ctx, in)
	}))
	route("POST /starter", handle(a, func(ctx context.Context, _ *http.Request, _ none) (none, error) { return none{}, a.ws.Starter(ctx) }))
	route("POST /import", handle(a, func(ctx context.Context, _ *http.Request, in workspace.ImportInput) (workspace.ImportResult, error) {
		return a.ws.Import(ctx, in)
	}))
	type sinceEvents struct {
		Rev    int64         `json:"rev"`
		Nudges []store.Nudge `json:"nudges"`
	}
	route("GET /nudges", handle(a, func(ctx context.Context, r *http.Request, _ none) (sinceEvents, error) {
		days, _ := strconv.Atoi(q(r, "days"))
		n, err := a.st.NudgesSince(ctx, time.Now().AddDate(0, 0, -max(days, 1)))
		return sinceEvents{a.st.Rev(), n}, err
	}))
	route("POST /revoke", handle(a, func(ctx context.Context, _ *http.Request, _ none) (none, error) { return none{}, a.st.RevokeOAuth(ctx) }))
}

func cut(pattern string) (method, path string, ok bool) {
	for i := range pattern {
		if pattern[i] == ' ' {
			return pattern[:i], pattern[i+1:], true
		}
	}
	return "GET", pattern, false
}
