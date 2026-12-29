package mcpserver_test

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/aidenpaleczny/navi/internal/mcpserver"
	"github.com/aidenpaleczny/navi/internal/testkit"
)

const key = "test-access-key"

type bearer string

func (b bearer) RoundTrip(r *http.Request) (*http.Response, error) {
	r = r.Clone(r.Context())
	r.Header.Set("Authorization", "Bearer "+string(b))
	return http.DefaultTransport.RoundTrip(r)
}

func serve(t *testing.T) (*testkit.Kit, *httptest.Server) {
	k := testkit.New(t)
	k.At(0, 12, 0)
	k.Ok(k.EnsureHome(k.Ctx))
	mux := http.NewServeMux()
	mcpserver.New(k.Service, k.Log, key, "").Mount(mux)
	ts := httptest.NewServer(mux)
	t.Cleanup(ts.Close)
	return k, ts
}

func connect(t *testing.T, ts *httptest.Server, token string) (*mcp.ClientSession, error) {
	c := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "1"}, nil)
	return c.Connect(context.Background(), &mcp.StreamableClientTransport{Endpoint: ts.URL + "/mcp", HTTPClient: &http.Client{Transport: bearer(token)}}, nil)
}

// What Claude is told to write down comes back as it will be shown.
func TestClaudeBuildsARoutine(t *testing.T) {
	k, ts := serve(t)
	cs, err := connect(t, ts, key)
	k.Ok(err)
	defer cs.Close()
	call := func(name string, args map[string]any) string {
		t.Helper()
		res, err := cs.CallTool(k.Ctx, &mcp.CallToolParams{Name: name, Arguments: args})
		k.Ok(err)
		text := res.Content[0].(*mcp.TextContent).Text
		if res.IsError {
			t.Fatal(name, text)
		}
		return text
	}
	id := func(s string) string {
		var o struct{ ID string }
		k.Ok(json.Unmarshal([]byte(s), &o))
		return o.ID
	}
	h := id(call("create_habit", map[string]any{"title": "evening stretch.", "time": "21:00", "steps": []any{map[string]any{"title": "pancake stretch", "kind": "timed", "sets": 2, "seconds": 30, "note": "Back long"}}}))
	if got := call("get", map[string]any{"id": h}); !strings.Contains(got, `"Evening stretch"`) || !strings.Contains(got, `"Pancake stretch"`) || !strings.Contains(got, "Back long") {
		t.Fatal(got)
	}
	n := id(call("create_tracker", map[string]any{"title": "back pain", "unit": "/10", "direction": "down", "target": 0}))
	call("log_number", map[string]any{"id": n, "value": 4})
	if got := call("search", map[string]any{"query": "back pain"}); !strings.Contains(got, "Back pain") {
		t.Fatal(got)
	}
}

func TestClaudeRunsTheDay(t *testing.T) {
	k, ts := serve(t)
	if _, err := connect(t, ts, "wrong"); err == nil {
		t.Fatal("a wrong key connected")
	}
	cs, err := connect(t, ts, key)
	k.Ok(err)
	defer cs.Close()

	call := func(name string, args map[string]any) map[string]any {
		t.Helper()
		res, err := cs.CallTool(k.Ctx, &mcp.CallToolParams{Name: name, Arguments: args})
		k.Ok(err)
		text := res.Content[0].(*mcp.TextContent).Text
		if res.IsError {
			return map[string]any{"error": text}
		}
		out := map[string]any{}
		if json.Unmarshal([]byte(text), &out) != nil {
			out["list"] = text
		}
		return out
	}
	list, err := cs.ListTools(k.Ctx, nil)
	k.Ok(err)
	for _, tool := range list.Tools {
		if tool.Description == "" || tool.Annotations == nil {
			t.Errorf("%s has no description or hints", tool.Name)
		}
	}

	area := call("create_container", map[string]any{"title": "Health", "type": "area"})["id"]
	habit := call("create_habit", map[string]any{"title": "Stretch", "time": "08:00", "parent_id": area, "steps": []any{map[string]any{"title": "Hips"}}})["id"]
	call("check_off", map[string]any{"id": habit})
	call("check_off", map[string]any{"id": habit, "date": k.Date(-1)})
	got := call("get", map[string]any{"id": habit})
	if got["path"] != "Health" || got["last_30_days"].(map[string]any)[k.Date(-1)] != "completed" {
		t.Fatalf("%v", got)
	}
	gym := call("create_habit", map[string]any{"title": "Gym", "times_per_week": 3, "time": "18:00"})
	if gym["error"] != nil {
		t.Fatal(gym)
	}

	made := call("create_task", map[string]any{"title": "Book flights", "due_on": k.Date(2), "focus_on": k.Date(0)})
	task := made["task"].(map[string]any)["id"]
	if o := call("overview", nil); len(o["tasks"].([]any)) != 1 || len(o["habits"].([]any)) == 0 {
		t.Fatalf("%v", o)
	}
	done := call("update_task", map[string]any{"id": task, "status": "done"})
	call("undo", map[string]any{"undo": done["undo"]})
	if got := call("get", map[string]any{"id": task})["task"].(map[string]any); got["status"] != "todo" {
		t.Fatalf("not undone: %v", got)
	}

	ev := call("create_event", map[string]any{"title": "Dentist", "start": k.Date(1) + "T10:00", "end": k.Date(1) + "T10:30"})
	call("update_event", map[string]any{"id": ev["id"], "start": k.Date(1) + "T11:00"})
	evs := call("list_events", map[string]any{"from": k.Date(1), "to": k.Date(1)})["list"].(string)
	if !strings.Contains(evs, k.Date(1)+"T11:30") {
		t.Fatalf("moving the start should keep the length: %s", evs)
	}
	call("delete_event", map[string]any{"id": ev["id"]})

	call("log_time", map[string]any{"start": k.Date(0) + "T09:00", "end": k.Date(0) + "T10:00", "object_id": task})
	if r := call("log_time", map[string]any{"start": k.Date(0) + "T09:30", "end": k.Date(0) + "T10:30"}); !strings.Contains(r["error"].(string), "overlaps") {
		t.Fatalf("%v", r)
	}
	note := call("create_note", map[string]any{"title": "Trip", "body": "Lisbon"})["id"]
	call("update_note", map[string]any{"id": note, "append": "Porto"})
	if b := call("get", map[string]any{"id": note})["body"]; b != "Lisbon\nPorto" {
		t.Fatalf("%q", b)
	}
	call("journal", map[string]any{"text": "ok day"})
	call("create_goal", map[string]any{"title": "Weekly", "metric": "completions", "scope_id": area, "target": 5, "repeats_every": "week"})
	for _, c := range []struct {
		name string
		args map[string]any
	}{{"browse", nil}, {"search", map[string]any{"query": "trip"}}, {"review", map[string]any{"from": k.Date(-6), "to": k.Date(0)}}, {"list_tasks", nil},
		{"list_time", map[string]any{"from": k.Date(0), "to": k.Date(0)}}, {"start_timer", map[string]any{"note": "x"}}, {"stop_timer", nil},
		{"move", map[string]any{"id": task, "parent_id": area}}, {"link", map[string]any{"from_id": task, "to_id": habit}},
		{"update_habit", map[string]any{"id": habit, "when": map[string]any{"time": "07:00", "days": []string{"MO"}}, "nag": "firm"}},
		{"pause", map[string]any{"until": k.Date(3)}}, {"pause", nil}, {"archive", map[string]any{"id": area}}} {
		if r := call(c.name, c.args); r["error"] != nil {
			t.Errorf("%s: %v", c.name, r["error"])
		}
	}
	if r := call("get", map[string]any{"id": "nope"}); !strings.Contains(r["error"].(string), "nothing has that id") {
		t.Fatalf("%v", r)
	}
	hist, _ := k.St.History(k.Ctx, task.(string), 5)
	if hist[0].Source != "claude" {
		t.Fatalf("labelled %q", hist[0].Source)
	}
}

func TestSignIn(t *testing.T) {
	k, ts := serve(t)
	client := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	post := func(path, typ, body string) (int, map[string]any, http.Header) {
		res, err := client.Post(ts.URL+path, typ, strings.NewReader(body))
		k.Ok(err)
		defer res.Body.Close()
		b, _ := io.ReadAll(res.Body)
		out := map[string]any{}
		_ = json.Unmarshal(b, &out)
		return res.StatusCode, out, res.Header
	}
	form := "application/x-www-form-urlencoded"

	res, err := client.Post(ts.URL+"/mcp", "application/json", strings.NewReader("{}"))
	k.Ok(err)
	res.Body.Close()
	if res.StatusCode != 401 || !strings.Contains(res.Header.Get("WWW-Authenticate"), "/.well-known/oauth-protected-resource") {
		t.Fatalf("%d %v", res.StatusCode, res.Header)
	}

	for _, evil := range []string{"https://evil.example/api/mcp/auth_callback", "https://claude.ai.evil.example/api/mcp/auth_callback", "https://claude.ai/elsewhere", "http://claude.ai/api/mcp/auth_callback", "https://claude.ai@evil.example/api/mcp/auth_callback", "javascript:alert(1)"} {
		if code, _, _ := post("/oauth/register", "application/json", `{"client_name":"x","redirect_uris":["`+evil+`"]}`); code != 400 {
			t.Errorf("%s was accepted", evil)
		}
	}
	back := "https://claude.ai/api/mcp/auth_callback"
	code, reg, _ := post("/oauth/register", "application/json", `{"client_name":"Claude <b>","redirect_uris":["`+back+`"]}`)
	if code != 201 {
		t.Fatal(code, reg)
	}
	verifier := strings.Repeat("v", 50)
	sum := sha256.Sum256([]byte(verifier))
	q := url.Values{"client_id": {reg["client_id"].(string)}, "redirect_uri": {back}, "state": {"s1"}, "code_challenge": {base64.RawURLEncoding.EncodeToString(sum[:])}, "code_challenge_method": {"S256"}, "response_type": {"code"}, "resource": {ts.URL + "/mcp"}}

	res, err = client.Get(ts.URL + "/oauth/authorize?" + q.Encode())
	k.Ok(err)
	html, _ := io.ReadAll(res.Body)
	res.Body.Close()
	if res.StatusCode != 200 || strings.Contains(string(html), "<b>") {
		t.Fatalf("%d %s", res.StatusCode, html)
	}
	q.Set("key", "guess")
	if code, _, _ = post("/oauth/authorize", form, q.Encode()); code != 403 {
		t.Fatalf("a wrong key gave %d", code)
	}
	q.Set("key", key)
	code, _, h := post("/oauth/authorize", form, q.Encode())
	loc, _ := url.Parse(h.Get("Location"))
	if code != 303 || loc.Host != "claude.ai" || loc.Query().Get("state") != "s1" {
		t.Fatalf("%d %s", code, loc)
	}
	ex := url.Values{"grant_type": {"authorization_code"}, "code": {loc.Query().Get("code")}, "client_id": q["client_id"], "redirect_uri": {back}, "code_verifier": {verifier}}
	code, tok, _ := post("/oauth/token", form, ex.Encode())
	if code != 200 {
		t.Fatal(code, tok)
	}
	if code, _, _ = post("/oauth/token", form, ex.Encode()); code != 400 {
		t.Fatal("a code worked twice")
	}
	cs, err := connect(t, ts, tok["access_token"].(string))
	k.Ok(err)
	cs.Close()

	// Refreshing replaces the refresh token.
	rf := url.Values{"grant_type": {"refresh_token"}, "refresh_token": {tok["refresh_token"].(string)}, "client_id": q["client_id"]}
	code, tok2, _ := post("/oauth/token", form, rf.Encode())
	if code != 200 {
		t.Fatal(code, tok2)
	}
	if code, _, _ = post("/oauth/token", form, rf.Encode()); code != 400 {
		t.Fatal("a refresh token worked twice")
	}

	// A wrong verifier spends the code.
	_, _, h = post("/oauth/authorize", form, q.Encode())
	loc, _ = url.Parse(h.Get("Location"))
	ex.Set("code", loc.Query().Get("code"))
	ex.Set("code_verifier", "nope")
	if code, _, _ = post("/oauth/token", form, ex.Encode()); code != 400 {
		t.Fatal("PKCE is not checked")
	}
	k.Ok(k.St.RevokeOAuth(k.Ctx))
	if _, err := connect(t, ts, tok2["access_token"].(string)); err == nil {
		t.Fatal("still connected after signing out")
	}
}
