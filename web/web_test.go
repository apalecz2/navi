package web

import (
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"
)

func TestServesTheAppAndItsFiles(t *testing.T) {
	a := &App{files: fstest.MapFS{"index.html": {Data: []byte("<app>")}, "assets/x.js": {Data: []byte("js")}, "sw.js": {Data: []byte("sw")}}}
	for path, want := range map[string]struct {
		code        int
		body, cache string
	}{
		"/":                   {200, "<app>", "no-cache"},
		"/map/01ABC":          {200, "<app>", "no-cache"},
		"/assets/x.js":        {200, "js", "public, max-age=31536000, immutable"},
		"/sw.js":              {200, "sw", "no-cache"},
		"/assets/gone.js":     {404, "", ""},
		"/api/nothing":        {404, "", ""},
		"/.well-known/openid": {404, "", ""},
	} {
		w := httptest.NewRecorder()
		r := httptest.NewRequest("GET", "/", nil)
		r.URL.Path = path
		a.ServeHTTP(w, r)
		if w.Code != want.code || !strings.Contains(w.Body.String(), want.body) || want.cache != "" && w.Header().Get("Cache-Control") != want.cache {
			t.Errorf("%s: %d %q %q", path, w.Code, w.Body, w.Header().Get("Cache-Control"))
		}
	}
	w := httptest.NewRecorder()
	(&App{files: fstest.MapFS{}}).ServeHTTP(w, httptest.NewRequest("GET", "/", nil))
	if w.Code != 503 {
		t.Errorf("not built: %d", w.Code)
	}
}
