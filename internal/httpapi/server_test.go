package httpapi

import (
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/aidenpaleczny/navi/internal/config"
	"github.com/aidenpaleczny/navi/internal/health"
	"github.com/aidenpaleczny/navi/internal/metrics"
)

// The body is not JSON, so a request that gets through answers 400 and writes
// nothing. telegram-service sends no Sec-Fetch-Site at all.
func TestOtherSitesCannotPost(t *testing.T) {
	h := New(config.HTTP{}, slog.New(slog.NewTextHandler(io.Discard, nil)), health.New(), metrics.New(),
		nil, nil, time.Time{}, time.UTC, nil, nil, nil).Handler
	for site, want := range map[string]int{
		"cross-site": http.StatusForbidden, "same-origin": http.StatusBadRequest, "": http.StatusBadRequest,
	} {
		req := httptest.NewRequest(http.MethodPost, "/api/pause", strings.NewReader("no"))
		if site != "" {
			req.Header.Set("Sec-Fetch-Site", site)
		}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != want {
			t.Errorf("Sec-Fetch-Site %q: status %d, want %d", site, rec.Code, want)
		}
	}
}
