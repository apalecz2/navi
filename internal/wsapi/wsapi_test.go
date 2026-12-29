package wsapi_test

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/aidenpaleczny/navi/internal/testkit"
	"github.com/aidenpaleczny/navi/internal/wsapi"
)

type client struct {
	t  *testing.T
	ts *httptest.Server
	k  *testkit.Kit
}

func serve(t *testing.T) client {
	k := testkit.New(t)
	k.At(0, 12, 0)
	k.Ok(k.EnsureHome(k.Ctx))
	mux := http.NewServeMux()
	wsapi.New(k.Service, k.Log, nil, map[string]string{"key": "k"}).Mount(mux)
	ts := httptest.NewServer(mux)
	t.Cleanup(ts.Close)
	return client{t, ts, k}
}

func (c client) do(method, path, body string, want int) map[string]any {
	c.t.Helper()
	req, _ := http.NewRequest(method, c.ts.URL+"/api/ws"+path, strings.NewReader(body))
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		c.t.Fatal(err)
	}
	defer res.Body.Close()
	raw, _ := io.ReadAll(res.Body)
	if res.StatusCode != want {
		c.t.Fatalf("%s %s: %d, want %d: %s", method, path, res.StatusCode, want, raw)
	}
	out := map[string]any{}
	_ = json.Unmarshal(raw, &out)
	return out
}

func TestMakeChangeUndo(t *testing.T) {
	c := serve(t)
	area := c.do("POST", "/objects", `{"type":"area","title":"Work"}`, 200)["id"].(string)
	task := c.do("POST", "/objects", `{"type":"task","title":"Invoice","place":{"parent_id":"`+area+`"},"task":{"priority":2}}`, 200)["id"].(string)
	c.do("PATCH", "/objects", `{"`+task+`":{"x":40,"y":80}}`, 204)
	c.do("PATCH", "/tasks/"+task, `{"status":"done"}`, 200)
	find := func() map[string]any {
		for _, x := range c.do("GET", "/state", "", 200)["tasks"].([]any) {
			if x := x.(map[string]any); x["id"] == task {
				return x
			}
		}
		return nil
	}
	if find()["status"] != "done" {
		t.Fatal(find())
	}
	c.do("POST", "/undo", "", 204)
	if find()["status"] != "todo" {
		t.Fatal("undo did not take the last change back", find())
	}
	c.do("POST", "/redo", "", 204)
	if find()["status"] != "done" {
		t.Fatal("redo", find())
	}
	c.do("DELETE", "/objects/"+area, "", 204)
	if find() != nil {
		t.Fatal("a task outlived the area it was in")
	}
}

func TestBadRequestsSayWhy(t *testing.T) {
	c := serve(t)
	area := c.do("POST", "/objects", `{"type":"area","title":"A"}`, 200)["id"].(string)
	inner := c.do("POST", "/objects", `{"type":"area","title":"B","place":{"parent_id":"`+area+`"}}`, 200)["id"].(string)
	for _, x := range []struct {
		method, path, body string
		status             int
	}{
		{"POST", "/objects", `{"type":"area","titel":"typo"}`, 400},
		{"POST", "/objects", `{`, 400},
		{"POST", "/objects", `{"type":"spaceship","title":"x"}`, 400},
		{"PATCH", "/objects", `{"` + area + `":{"parent_id":"` + inner + `"}}`, 400}, // inside itself
		{"PATCH", "/objects", `{"` + area + `":{"id":"other"}}`, 400},
		{"PATCH", "/tasks/nope", `{"status":"done"}`, 404},
		{"GET", "/range?from=yesterday&to=today", "", 400},
		{"PATCH", "/settings", `{"tz":"Mars/Olympus"}`, 400},
	} {
		if m := c.do(x.method, x.path, x.body, x.status)["message"]; m == nil || m == "" {
			t.Errorf("%s %s %s: no message", x.method, x.path, x.body)
		}
	}
}

func TestNoteSavesDoNotOverwrite(t *testing.T) {
	c := serve(t)
	id := c.do("POST", "/objects", `{"type":"note","title":"N","body":"one"}`, 200)["id"].(string)
	c.do("PUT", "/notes/"+id, `{"body":"two","base":"one"}`, 200)
	c.do("PUT", "/notes/"+id, `{"body":"three","base":"one"}`, 409)
	if b := c.do("GET", "/notes/"+id, "", 200)["body"]; b != "two" {
		t.Fatalf("body %q", b)
	}
}

func TestExportHoldsEverything(t *testing.T) {
	c := serve(t)
	c.do("POST", "/starter", "", 204)
	out := c.do("GET", "/export", "", 200)
	raw, _ := json.Marshal(out)
	for _, w := range []string{"Morning stretch", "Squat", "10 health habits a week", "Deep work"} {
		if !strings.Contains(string(raw), w) {
			t.Errorf("the export has no %q", w)
		}
	}
}
