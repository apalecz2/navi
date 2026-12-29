package model

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/aidenpaleczny/navi/internal/config"
	"github.com/aidenpaleczny/navi/internal/metrics"
	"github.com/aidenpaleczny/navi/internal/store"
)

func TestHTMLErrorPageKeepsItsStatus(t *testing.T) {
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	st, err := store.Open(context.Background(), config.Data{Dir: t.TempDir()}, log)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = st.Close() }()

	for status, want := range map[int]ErrorKind{
		http.StatusBadGateway: KindUnavailable, http.StatusTooManyRequests: KindRateLimited, http.StatusOK: KindMalformed,
	} {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(status)
			_, _ = io.WriteString(w, "<html>oops</html>")
		}))
		routing := &Routing{Tasks: map[Task]TaskRouting{TaskCRUD: {Tiers: []Tier{{Model: "m", BaseURL: srv.URL, TimeoutSeconds: 5}}}}}
		_, err := New(log, routing, "", st, metrics.New()).Complete(context.Background(), Request{Task: TaskCRUD, Tier: 1})
		srv.Close()
		var mErr *Error
		if !errors.As(err, &mErr) || mErr.Kind != want {
			t.Errorf("status %d gave %v, want %s", status, err, want)
		}
	}
}
