package conversation

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/aidenpaleczny/navi/internal/agent"
	"github.com/aidenpaleczny/navi/internal/config"
	"github.com/aidenpaleczny/navi/internal/defaults"
	"github.com/aidenpaleczny/navi/internal/domain"
	"github.com/aidenpaleczny/navi/internal/materializer"
	"github.com/aidenpaleczny/navi/internal/metrics"
	"github.com/aidenpaleczny/navi/internal/model"
	"github.com/aidenpaleczny/navi/internal/store"
	"github.com/aidenpaleczny/navi/internal/transport"
)

type sent []string

func (s *sent) Send(_ context.Context, msg transport.Outbound) (string, error) {
	*s = append(*s, msg.Body)
	return "", nil
}

type fixture struct {
	st     *store.Store
	ladder *Ladder
	sent   sent

	// asked is the user and assistant text of each model request, in order.
	asked [][]string

	// call is the tool call the model answers with; before runs first.
	tool, args string
	before     func()
}

// newFixture is a real store and a real ladder in Toronto, against a model that
// always answers with one tool call.
func newFixture(t *testing.T) *fixture {
	t.Helper()
	f := &fixture{tool: "list_items", args: `{}`}

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Messages []struct{ Role, Content string }
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		var texts []string
		for _, m := range req.Messages {
			if m.Role == "user" || (m.Role == "assistant" && m.Content != "") {
				texts = append(texts, m.Content)
			}
		}
		f.asked = append(f.asked, texts)
		if f.before != nil {
			f.before()
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"choices": []any{map[string]any{
			"finish_reason": "tool_calls",
			"message": map[string]any{"role": "assistant", "tool_calls": []any{map[string]any{
				"id": "c1", "type": "function",
				"function": map[string]any{"name": f.tool, "arguments": f.args},
			}}},
		}}})
	}))
	t.Cleanup(srv.Close)

	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	st, err := store.Open(context.Background(), config.Data{Dir: t.TempDir()}, log)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	table, err := defaults.Load("../../config/defaults.yaml")
	if err != nil {
		t.Fatal(err)
	}
	toronto, err := time.LoadLocation("America/Toronto")
	if err != nil {
		t.Fatal(err)
	}
	routing := &model.Routing{Tasks: map[model.Task]model.TaskRouting{
		model.TaskCRUD: {Tiers: []model.Tier{{Model: "m", BaseURL: srv.URL, TimeoutSeconds: 5}}},
	}}
	tools := agent.New(st, materializer.New(log, st, toronto), table, toronto, nil)
	f.st = st
	f.ladder = New(model.New(log, routing, "", st, metrics.New()), tools, routing, st, table, "none", toronto, &f.sent)
	return f
}

func (f *fixture) receive(t *testing.T, id, text string) {
	t.Helper()
	tr := "telegram"
	if _, _, err := f.st.CreateConversation(context.Background(), domain.NewConversation{
		Role: domain.RoleUser, Content: text, Transport: &tr, ExternalID: &id,
	}); err != nil {
		t.Fatal(err)
	}
}

func (f *fixture) tick(t *testing.T) {
	t.Helper()
	// A new Intake every time: nothing may depend on what the last one held.
	if err := NewIntake(f.st, f.ladder).Tick(context.Background()); err != nil {
		t.Fatal(err)
	}
}

func TestQueueSurvivesRestartInOrder(t *testing.T) {
	f := newFixture(t)
	f.receive(t, "1", "first")
	f.receive(t, "2", "second")
	for range 3 { // the third finds nothing
		f.tick(t)
	}

	if len(f.asked) != 2 || len(f.sent) != 2 {
		t.Fatalf("got %d model calls and %d replies, want 2 and 2", len(f.asked), len(f.sent))
	}
	if got := strings.Join(f.asked[0], "|"); got != "first" {
		t.Errorf("the first turn saw %q, want only its own message", got)
	}
	if got, want := strings.Join(f.asked[1], "|"), "first|"+f.sent[0]+"|second"; got != want {
		t.Errorf("the second turn saw %q, want %q", got, want)
	}
}

// A shutdown while the model is thinking leaves the message for the next start.
func TestShutdownMidTurnReplaysTheMessage(t *testing.T) {
	f := newFixture(t)
	f.receive(t, "1", "first")

	ctx, cancel := context.WithCancel(context.Background())
	f.before = cancel
	_ = NewIntake(f.st, f.ladder).Tick(ctx)
	if len(f.sent) != 0 {
		t.Fatalf("replied %q during shutdown", f.sent)
	}

	f.before = nil
	f.tick(t)
	if len(f.sent) != 1 {
		t.Errorf("got %d replies after the restart, want 1", len(f.sent))
	}
}

type brokenSender struct{}

func (brokenSender) Send(context.Context, transport.Outbound) (string, error) {
	return "", errors.New("down")
}

// A turn that fails for good is not retried every two seconds for ever.
func TestFailedTurnLeavesTheQueue(t *testing.T) {
	f := newFixture(t)
	f.receive(t, "1", "first")
	f.ladder.sender = brokenSender{}
	if err := NewIntake(f.st, f.ladder).Tick(context.Background()); err == nil {
		t.Fatal("want the send error")
	}
	if _, ok, err := f.st.NextWaitingMessage(context.Background()); ok || err != nil {
		t.Errorf("still waiting=%v err=%v, want it off the queue", ok, err)
	}
}

// say runs one message through a turn that answers with the given tool call.
func (f *fixture) say(t *testing.T, tool, args string) string {
	t.Helper()
	f.tool, f.args = tool, args
	f.receive(t, domain.NewID(), tool)
	f.tick(t)
	return f.sent[len(f.sent)-1]
}

func TestRepliesUseTheUsersClock(t *testing.T) {
	f := newFixture(t)
	reply := f.say(t, "create_item", `{"title":"pill","schedule":{"kind":"fixed","rrule":"FREQ=DAILY","at":"09:00"}}`)
	if strings.Count(reply, ", 9:00am") != 3 || strings.Contains(reply, "Z") {
		t.Errorf("reply %q, want three times at 9:00am local", reply)
	}
	reply = f.say(t, "pause", `{"scope":"global","until":"2099-12-28"}`)
	if !strings.Contains(reply, "Mon 28 Dec, 12:00am") {
		t.Errorf("reply %q, want the local date", reply)
	}
}

func TestSetTimezoneMovesOnlyWhatFollowsTheUser(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t)
	f.say(t, "create_item", `{"title":"pill","schedule":{"kind":"fixed","rrule":"FREQ=DAILY","at":"09:00"}}`)
	f.say(t, "create_item", `{"title":"call","tz_mode":"fixed","tz":"America/Toronto","schedule":{"kind":"fixed","rrule":"FREQ=DAILY","at":"09:00"}}`)

	if reply := f.say(t, "set_timezone", `{"tz":"Atlantis"}`); strings.Contains(reply, "Atlantis") {
		t.Errorf("accepted a zone that does not exist: %q", reply)
	}
	if reply := f.say(t, "set_timezone", `{"tz":"Europe/Lisbon"}`); !strings.Contains(reply, "Europe/Lisbon") {
		t.Fatalf("reply %q", reply)
	}

	items, err := f.st.ListActiveItems(ctx)
	if err != nil || len(items) != 2 {
		t.Fatalf("items %v err %v", items, err)
	}
	for _, item := range items {
		name := map[string]string{"Pill": "Europe/Lisbon", "Call": "America/Toronto"}[item.Title]
		loc, err := time.LoadLocation(name)
		if err != nil {
			t.Fatal(err)
		}
		occs, err := f.st.ListOccurrencesForItem(ctx, item.ID)
		if err != nil || len(occs) < 29 {
			t.Fatalf("%s has %d occurrences, err %v", item.Title, len(occs), err)
		}
		for _, o := range occs {
			if got := o.StartsAt.In(loc).Format("15:04"); got != "09:00" {
				t.Errorf("%s fires at %s in %s, want 09:00", item.Title, got, name)
			}
		}
	}
}
