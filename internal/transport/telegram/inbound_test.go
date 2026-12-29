package telegram_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/aidenpaleczny/navi/internal/coach"
	"github.com/aidenpaleczny/navi/internal/conversation"
	"github.com/aidenpaleczny/navi/internal/testkit"
	"github.com/aidenpaleczny/navi/internal/transport/telegram"
	"github.com/aidenpaleczny/navi/internal/workspace"
)

type noMetrics struct{}

func (noMetrics) IncInboundAccepted(string) {}

type wire struct {
	Toast   string `json:"toast"`
	Body    string `json:"body"`
	Buttons [][]struct {
		Label string `json:"label"`
		Data  string `json:"data"`
	} `json:"buttons"`
}

// The whole path of an answer: /today is forwarded, the list goes out with
// buttons, a tap comes back, the habit is ticked and the list redraws.
func TestATapAnswersTheList(t *testing.T) {
	k := testkit.New(t)
	var sent []wire
	service := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var m wire
		if err := json.NewDecoder(r.Body).Decode(&m); err != nil || r.URL.Path != "/messages" || r.Header.Get("Authorization") != "Bearer tok" {
			t.Errorf("sent %s %v", r.URL.Path, err)
		}
		sent = append(sent, m)
		_, _ = w.Write([]byte(`{"external_id":"7"}`))
	}))
	defer service.Close()
	tr := telegram.New(service.URL, "tok")
	c := coach.New(k.Service, tr, k.Log, coach.Options{})
	mux := http.NewServeMux()
	telegram.NewInbound("tok", k.St, c, noMetrics{}, k.Log).Mount(mux)
	// A new Intake every time: a restart must carry on from the database alone.
	tick := func() {
		k.Ok(conversation.NewIntake(k.St, coach.Inbox{Coach: c, Out: tr}).Tick(k.Ctx))
	}
	post := func(path, token, body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(body))
		req.Header.Set("Authorization", "Bearer "+token)
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, req)
		return rec
	}

	k.At(0, 8, 0)
	title := "Read"
	_, err := k.CreateHabit(k.Act(), workspace.HabitInput{Title: &title, Schedule: json.RawMessage(`{"kind":"fixed","rrule":"FREQ=DAILY","at":"23:30"}`)}, workspace.Placement{})
	k.Ok(err)

	const today = `{"sender_id":"1","text":"/today","external_id":"41"}`
	if code := post("/internal/messages", "wrong", today).Code; code != http.StatusUnauthorized {
		t.Fatalf("wrong token: %d", code)
	}
	for range 2 { // the second is a redelivery
		if code := post("/internal/messages", "tok", today).Code; code != http.StatusOK {
			t.Fatalf("message: %d", code)
		}
		tick()
	}
	if len(sent) != 1 || len(sent[0].Buttons) == 0 || !strings.HasSuffix(sent[0].Buttons[0][0].Label, "Read") {
		t.Fatalf("sent %+v", sent)
	}

	tap := `{"data":"` + sent[0].Buttons[0][0].Data + `"}`
	if code := post("/internal/buttons", "", tap).Code; code != http.StatusUnauthorized {
		t.Fatalf("tap with no token: %d", code)
	}
	if code := post("/internal/buttons", "tok", `{}`).Code; code != http.StatusBadRequest {
		t.Fatalf("empty tap: %d", code)
	}
	rec := post("/internal/buttons", "tok", tap)
	var got wire
	k.Ok(json.Unmarshal(rec.Body.Bytes(), &got))
	hs, err := k.Habits(k.Ctx)
	k.Ok(err)
	if rec.Code != http.StatusOK || got.Toast != "Done" || got.Buttons[0][0].Label != "✅ Read" || hs[0].Stats.Total != 1 {
		t.Fatalf("%d %+v, total %d", rec.Code, got, hs[0].Stats.Total)
	}
}

// A reply that cannot be delivered must not make the command run again.
func TestACommandRunsOnce(t *testing.T) {
	k := testkit.New(t)
	down := telegram.New("http://127.0.0.1:1", "tok")
	c := coach.New(k.Service, down, k.Log, coach.Options{})
	mux := http.NewServeMux()
	telegram.NewInbound("tok", k.St, c, noMetrics{}, k.Log).Mount(mux)
	req := httptest.NewRequest(http.MethodPost, "/internal/messages", strings.NewReader(`{"text":"buy milk","external_id":"1"}`))
	req.Header.Set("Authorization", "Bearer tok")
	mux.ServeHTTP(httptest.NewRecorder(), req)

	in := conversation.NewIntake(k.St, coach.Inbox{Coach: c, Out: down})
	if err := in.Tick(k.Ctx); err == nil {
		t.Fatal("a failed reply was not reported")
	}
	k.Ok(in.Tick(k.Ctx))
	tasks, err := k.St.ListTasks(k.Ctx)
	k.Ok(err)
	if len(tasks) != 1 {
		t.Fatalf("%d tasks", len(tasks))
	}
	if _, waiting, err := k.St.NextWaitingMessage(k.Ctx); err != nil || waiting {
		t.Fatalf("still waiting: %v %v", waiting, err)
	}
}
