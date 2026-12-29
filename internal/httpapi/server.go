// Package httpapi builds the HTTP server: the mux, the middleware chain, and
// the handlers.
//
// Routing is stdlib net/http.ServeMux. Since Go 1.22 it handles method matching
// and path wildcards, which covers every route in docs/07-api-spec.md, and
// middleware is ordinary func(http.Handler) http.Handler.
package httpapi

import (
	"context"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/aidenpaleczny/navi/internal/config"
	"github.com/aidenpaleczny/navi/internal/domain"
	"github.com/aidenpaleczny/navi/internal/health"
	"github.com/aidenpaleczny/navi/internal/materializer"
	"github.com/aidenpaleczny/navi/internal/metrics"
	"github.com/aidenpaleczny/navi/internal/store"
)

// Store is the slice of the repository the handlers in this package use. It is
// declared here, by the consumer, rather than exported by internal/store: this
// package depends on three methods, and saying so is what keeps a handler from
// reaching a query it has no business with as the repository grows.
type Store interface {
	Ping(ctx context.Context) error
	PendingOverdue(ctx context.Context, floor time.Time) (int, error)
	Horizon(ctx context.Context) (int, bool, error)

	// ResolveOccurrence carries the whole of the resolution decision, so the
	// handler maps an outcome onto a status code and judges nothing itself.
	ResolveOccurrence(ctx context.Context, id string, to domain.Status, note *string,
		source domain.ResolutionSource, now time.Time) (store.Resolution, error)

	// SnoozeOccurrence is the same arrangement one row wider: the state
	// machine, the cap, the parent write and the child write all happen inside
	// it, and at is the pure callback that answers when the child starts.
	SnoozeOccurrence(ctx context.Context, id string, source domain.ResolutionSource,
		now time.Time, at func(domain.Item, domain.Occurrence) (time.Time, error)) (store.Snooze, error)

	// TodaysOccurrences backs GET /api/today. It is the method the agent's
	// context block reads too: one "what is due today".
	TodaysOccurrences(ctx context.Context, loc *time.Location) ([]store.TodayOccurrence, error)

	// ListCalendar and LastMaterializedThrough back GET /api/occurrences: the
	// range read, and the horizon that tells an empty month from an unmaterialized
	// one.
	ListCalendar(ctx context.Context, from, to time.Time, f store.CalendarFilter) ([]store.CalendarOccurrence, error)
	LastMaterializedThrough(ctx context.Context) (time.Time, bool, error)

	// CurrentTZ is read once per snooze, before the transaction opens, so the
	// delta resolves against the zone the device is actually in (C6).
	CurrentTZ(ctx context.Context) (string, bool, error)

	// The three pause writes (I6). Item-scoped pausing re-materializes inside
	// its own transaction, so it takes the same rematerialize callback
	// UpdateItemAndMaterialize does; the global pair writes one kv row each and
	// leaves the re-plan to the handler, which is where the materializer is.
	PauseItemAndMaterialize(ctx context.Context, id string, until *time.Time, now time.Time,
		rematerialize func(domain.Item, []domain.Occurrence) (store.Plan, error)) (domain.Item, store.Applied, error)
	SetGlobalPauseUntil(ctx context.Context, until time.Time) error
	ClearGlobalPause(ctx context.Context) error
}

// Mounter registers a group of routes on the mux. *web.App is the one
// implementation; it is an interface so this package names no web internals and
// a nil one simply leaves /app unregistered.
type Mounter interface {
	Mount(mux *http.ServeMux)
}

// Server holds what the handlers read. Nothing in this struct is written after
// New returns.
type Server struct {
	log     *slog.Logger
	health  *health.Registry
	metrics *metrics.Metrics
	store   Store

	// mat re-plans an item's occurrences after a pause is set or lifted, which
	// is what actually clears the pending rows inside a new window.
	//
	// A concrete type rather than a consumer-declared interface, which is the
	// one place this package departs from the rule Store's comment states: the
	// Begin/PlanFor handshake returns materializer's unexported run type, so no
	// interface anywhere can name those methods. internal/agent holds it
	// concretely for exactly the same reason.
	mat *materializer.Materializer

	// claimFloor is the scheduler's oldest firable start time. It is a value
	// rather than a callback because the floor is fixed at process start and
	// never moves; passing it in is what makes /healthz count exactly what the
	// scheduler would claim.
	claimFloor time.Time

	// stats backs the three /api/stats routes. nil leaves them unregistered.
	stats Stats

	// defaultTZ is cfg.Schedule.DefaultTZ, the bottom rung of schedule.Zones —
	// where a floating item's wall clock resolves when kv.current_tz has never
	// been set and the item carries no zone of its own. A plain value for the
	// same reason claimFloor is one: it never changes for the life of the
	// process, and a second config group would suggest it might.
	defaultTZ *time.Location
}

// New builds the http.Server. It takes the HTTP config group rather than the
// whole configuration, so a handler cannot reach a credential it has no
// business with.
//
// chatWebhook is the conversational transport's own inbound handler —
// *telegram.Inbound today, mounted the same way m.Handler() is: the package
// that owns a wire format hands this one a ready http.Handler rather than
// this package importing telegram's internals. nil means CHAT_TRANSPORT
// names nothing (still the default outside P1 testing), in which case the
// route is never registered and a POST to it 404s from the mux itself rather
// than reaching a handler with nothing configured to verify against.
func New(cfg config.HTTP, log *slog.Logger, h *health.Registry, m *metrics.Metrics, st Store, mat *materializer.Materializer, claimFloor time.Time, defaultTZ *time.Location, chatWebhook http.Handler, stats Stats, app Mounter, extra ...Mounter) *http.Server {
	s := &Server{
		log: log, health: h, metrics: m, store: st, mat: mat,
		claimFloor: claimFloor, defaultTZ: defaultTZ, stats: stats,
	}

	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", s.handleHealthz)

	// Everything under /api is authenticated by Cloudflare Access at the tunnel
	// edge, one-time PIN (docs/07-api-spec.md#authentication,
	// ops/cloudflared-ingress.md) — there is no in-process check here because
	// there is no session for one to read, and D-014's "auth is resolved before
	// the handler runs" is that decision.
	//
	// Two routes, one state machine. Resolve is every terminal status; snooze is
	// the one edge that also writes a row, because the chain continues in a
	// child rather than in the row that was asked about (D-010).
	mux.HandleFunc("POST /api/occurrences/{id}/resolve", s.handleResolveOccurrence)
	mux.HandleFunc("POST /api/occurrences/{id}/snooze", s.handleSnoozeOccurrence)
	mux.HandleFunc("GET /api/today", s.handleToday)
	mux.HandleFunc("GET /api/occurrences", s.handleListOccurrences)

	// Statistics: three reads over one aggregation path (internal/stats). They
	// serialise what Stats returns and compute nothing.
	if stats != nil {
		mux.HandleFunc("GET /api/stats/summary", serveStats(s, "summary", stats.Summary))
		mux.HandleFunc("GET /api/stats/timeseries", serveStats(s, "timeseries", stats.Timeseries))
		mux.HandleFunc("GET /api/stats/heatmap", serveStats(s, "heatmap", stats.Heatmap))
		mux.HandleFunc("GET /api/goals/{id}/progress", s.handleGoalProgress(stats))
	}

	// The browser surface, behind the same Access policy as /api. Its routes are
	// all reads; the day view writes by POSTing to the two routes above, so the
	// outcome mapping is not reimplemented there (D-014).
	if app != nil {
		app.Mount(mux)
	}

	// Routes that authenticate themselves rather than through Access: today the
	// .ics feed, whose path token is its credential (docs/07-api-spec.md).
	for _, m := range extra {
		if m != nil {
			m.Mount(mux)
		}
	}

	// Two more, one mechanism at two scopes (I6). Neither is a resolution and
	// neither touches the state machine: pausing suspends a window, and the
	// occurrences inside it stop existing rather than acquiring an outcome —
	// which is the whole point, since "away until Monday" is not eighteen skips.
	mux.HandleFunc("POST /api/items/{id}/pause", s.handlePauseItem)
	mux.HandleFunc("POST /api/pause", s.handlePauseGlobal)

	// /metrics is served on the same listener but is deliberately absent from
	// the tunnel ingress table: it carries no secrets, but it describes usage
	// patterns in detail and has no reason to leave the host.
	mux.Handle("GET /metrics", m.Handler())

	if chatWebhook != nil {
		// Authenticated by its own shared secret (D8), not by Cloudflare
		// Access — Telegram has no session to put behind it.
		mux.Handle("POST /webhook/telegram", chatWebhook)
	}

	// Access authenticates the browser with a cookie, so a page on another site
	// could otherwise make it act. Requests that are not from a browser carry
	// neither header this reads and pass through.
	guard := http.NewCrossOriginProtection()

	return &http.Server{
		Addr:    cfg.Addr,
		Handler: recoverPanic(log)(logRequests(log)(guard.Handler(mux))),

		// A read header timeout is the one timeout that is always right to set:
		// without it a stalled client holds a connection open indefinitely.
		ReadHeaderTimeout: 10 * time.Second,
	}
}

// logRequests logs one line per request at debug, and elevates 5xx to error.
func logRequests(log *slog.Logger) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			start := time.Now()
			rec := &statusRecorder{ResponseWriter: w, status: http.StatusOK}

			next.ServeHTTP(rec, r)

			level := slog.LevelDebug
			if rec.status >= http.StatusInternalServerError {
				level = slog.LevelError
			}
			path := r.URL.Path
			if strings.HasPrefix(path, "/calendar/") {
				// The path is the calendar feed's credential (D10): it must never
				// reach a log line.
				path = "/calendar/[redacted]"
			}
			log.LogAttrs(r.Context(), level, "request",
				slog.String("method", r.Method),
				slog.String("path", path),
				slog.Int("status", rec.status),
				slog.Duration("took", time.Since(start)),
			)
		})
	}
}

// recoverPanic keeps one bad handler from taking the process down. It is the
// only recover outside the supervisor's per-tick one.
func recoverPanic(log *slog.Logger) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			defer func() {
				if rec := recover(); rec != nil {
					path := r.URL.Path
					if strings.HasPrefix(path, "/calendar/") {
						path = "/calendar/[redacted]"
					}
					log.Error("panic in handler",
						"method", r.Method, "path", path, "err", rec)
					w.WriteHeader(http.StatusInternalServerError)
				}
			}()
			next.ServeHTTP(w, r)
		})
	}
}

type statusRecorder struct {
	http.ResponseWriter
	status  int
	written bool
}

func (r *statusRecorder) WriteHeader(status int) {
	if r.written {
		return
	}
	r.written = true
	r.status = status
	r.ResponseWriter.WriteHeader(status)
}

func (r *statusRecorder) Write(b []byte) (int, error) {
	r.written = true
	return r.ResponseWriter.Write(b)
}
