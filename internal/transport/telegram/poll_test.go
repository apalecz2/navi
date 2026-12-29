package telegram_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/aidenpaleczny/navi/internal/coach"
	"github.com/aidenpaleczny/navi/internal/testkit"
	"github.com/aidenpaleczny/navi/internal/transport/telegram"
	"github.com/aidenpaleczny/navi/internal/workspace"
)

type noMetrics struct{}

func (noMetrics) IncInboundAccepted(string)            {}
func (noMetrics) IncInboundDropped(string)             {}
func (noMetrics) IncTransition(string, string, string) {}

// fakeAPI is Telegram: it hands out queued updates and keeps what is sent.
type fakeAPI struct {
	sync.Mutex
	next  int64
	queue []map[string]any
	calls []string // method and body, in order
}

func (f *fakeAPI) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.Lock()
	defer f.Unlock()
	method := r.URL.Path[strings.LastIndex(r.URL.Path, "/")+1:]
	in := map[string]any{}
	_ = json.NewDecoder(r.Body).Decode(&in)
	var result any = true
	switch method {
	case "getUpdates":
		out := []map[string]any{}
		for _, u := range f.queue {
			if float64(u["update_id"].(int64)) >= in["offset"].(float64) {
				out = append(out, u)
			}
		}
		result = out
	case "sendMessage":
		result = map[string]any{"message_id": 7, "chat": map[string]any{"id": 1}}
	}
	if method != "getUpdates" {
		raw, _ := json.Marshal(in)
		f.calls = append(f.calls, method+" "+string(raw))
	}
	_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "result": result})
}

func (f *fakeAPI) push(from int64, kind string, v map[string]any) {
	f.Lock()
	defer f.Unlock()
	f.next++
	v["from"] = map[string]any{"id": from}
	f.queue = append(f.queue, map[string]any{"update_id": f.next, kind: v})
}

func (f *fakeAPI) take() string {
	f.Lock()
	defer f.Unlock()
	s := strings.Join(f.calls, "\n")
	f.calls = nil
	return s
}

// The whole path of an answer: the evening list goes out, a tap comes back
// through polling, the habit is ticked and the message redraws itself.
func TestATapAnswersTheEveningList(t *testing.T) {
	k := testkit.New(t)
	api := &fakeAPI{}
	ts := httptest.NewServer(api)
	defer ts.Close()
	tr := telegram.New("token", "1", telegram.WithAPIBase(ts.URL))
	c := coach.New(k.Service, tr, k.Log, coach.Options{})
	in := telegram.NewInbound("", "1", k.St, workspace.Resolver{Store: k.St, WS: k.Service}, tr, nil, noMetrics{}, k.TZ, k.Log)
	in.SetConsole(c)
	p := telegram.NewPoller(in, k.St, k.Log)

	title := "Read"
	k.At(0, 8, 0)
	id, err := k.CreateHabit(k.Act(), workspace.HabitInput{Title: &title, Schedule: json.RawMessage(`{"kind":"fixed","rrule":"FREQ=DAILY","at":"23:30"}`)}, workspace.Placement{})
	k.Ok(err)

	say := func(from int64, text string) string {
		api.push(from, "message", map[string]any{"message_id": 3, "chat": map[string]any{"id": from}, "text": text})
		k.Ok(p.Tick(k.Ctx))
		return api.take()
	}
	list := say(1, "/today")
	if !strings.Contains(list, "Read") || !strings.Contains(list, "callback_data") {
		t.Fatalf("no list with buttons: %s", list)
	}
	i := strings.Index(list, `"callback_data":"`) + len(`"callback_data":"`)
	data := list[i : i+strings.Index(list[i:], `"`)]
	tap := func(from int64) string {
		api.push(from, "callback_query", map[string]any{"id": "q", "data": data, "message": map[string]any{"message_id": 7, "chat": map[string]any{"id": 1}}})
		k.Ok(p.Tick(k.Ctx))
		return api.take()
	}
	done := func() int {
		hs, err := k.Habits(k.Ctx)
		k.Ok(err)
		if len(hs) != 1 || hs[0].ID != id {
			t.Fatalf("%+v", hs)
		}
		return hs[0].Stats.Total
	}

	if out := tap(666); strings.Contains(out, "editMessage") || done() != 0 {
		t.Fatalf("a stranger's tap did something: %s", out)
	}
	if out := tap(1); !strings.Contains(out, "answerCallbackQuery") || !strings.Contains(out, "editMessageText") || !strings.Contains(out, "✅ Read") || done() != 1 {
		t.Fatalf("total %d after: %s", done(), out)
	}
	// A restart carries on from where it was and does not answer twice.
	k.Ok(telegram.NewPoller(in, k.St, k.Log).Tick(k.Ctx))
	if out := api.take(); strings.Contains(out, "answerCallbackQuery") {
		t.Fatalf("answered again after a restart: %s", out)
	}
	if out := say(666, "/today"); strings.Contains(out, "Read") {
		t.Fatalf("a stranger got the list: %s", out)
	}
}
