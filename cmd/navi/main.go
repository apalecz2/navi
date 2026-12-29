// Command navi is the whole service: an HTTP API and five background loops in
// one process, in one container (D-019).
//
// This file is wiring and nothing else. It loads configuration, builds the
// logger and the two registries, registers the loops, starts the server, and
// shuts everything down in the order D12 requires. Anything that makes a
// decision belongs in a package.
package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"net/http"
	"os"
	"os/signal"
	"runtime"
	"syscall"
	"time"

	// A scratch image has no /usr/share/zoneinfo, and every schedule in this
	// system resolves against an IANA zone. Embedding the database is what keeps
	// a missing tzdb from looking like correct behaviour until the first DST
	// boundary.
	_ "time/tzdata"

	"github.com/aidenpaleczny/navi/internal/agent"
	"github.com/aidenpaleczny/navi/internal/briefing"
	"github.com/aidenpaleczny/navi/internal/calsync"
	"github.com/aidenpaleczny/navi/internal/coach"
	"github.com/aidenpaleczny/navi/internal/config"
	"github.com/aidenpaleczny/navi/internal/conversation"
	"github.com/aidenpaleczny/navi/internal/copywriter"
	"github.com/aidenpaleczny/navi/internal/defaults"
	"github.com/aidenpaleczny/navi/internal/digest"
	"github.com/aidenpaleczny/navi/internal/domain"
	"github.com/aidenpaleczny/navi/internal/feed"
	"github.com/aidenpaleczny/navi/internal/health"
	"github.com/aidenpaleczny/navi/internal/httpapi"
	"github.com/aidenpaleczny/navi/internal/materializer"
	"github.com/aidenpaleczny/navi/internal/mcpserver"
	"github.com/aidenpaleczny/navi/internal/metrics"
	"github.com/aidenpaleczny/navi/internal/model"
	"github.com/aidenpaleczny/navi/internal/proactive"
	"github.com/aidenpaleczny/navi/internal/reconciler"
	"github.com/aidenpaleczny/navi/internal/schedule"
	"github.com/aidenpaleczny/navi/internal/scheduler"
	"github.com/aidenpaleczny/navi/internal/secrets"
	"github.com/aidenpaleczny/navi/internal/stats"
	"github.com/aidenpaleczny/navi/internal/store"
	"github.com/aidenpaleczny/navi/internal/supervisor"
	"github.com/aidenpaleczny/navi/internal/sweeper"
	"github.com/aidenpaleczny/navi/internal/transport/logging"
	"github.com/aidenpaleczny/navi/internal/transport/telegram"
	"github.com/aidenpaleczny/navi/internal/workspace"
	"github.com/aidenpaleczny/navi/internal/wsapi"
	"github.com/aidenpaleczny/navi/web"
)

// shutdownTimeout bounds each phase of shutdown: draining HTTP, then joining
// the loops. Both are expected to take milliseconds.
const shutdownTimeout = 5 * time.Second

// scrapeTimeout bounds the query behind navi_pending_overdue. A scrape must not
// be able to hold a connection longer than the interval between scrapes.
const scrapeTimeout = 2 * time.Second

func main() {
	if err := run(); err != nil {
		// Configuration failures happen before the logger exists, and a
		// container that exits during startup leaves nothing behind but this
		// line, so it names the variable and the reason.
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run() error {
	cfg, err := config.Load()
	if err != nil {
		return err
	}

	log := slog.New(slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{Level: cfg.Log.Level}))
	slog.SetDefault(log)
	log.Info("starting", "config", cfg)

	// The vocabulary table is read once, here, and handed to whatever needs it
	// (D-016). Reading it before the store means a typo in defaults.yaml is a
	// failed boot with a line naming the offending key, rather than a rejected
	// reminder three days later. Nothing consumes it until P1 wires the
	// validator into the create path and the same value into the system prompt.
	table, err := defaults.Load(cfg.Files.DefaultsPath())
	if err != nil {
		return err
	}
	if err := schedule.CheckTable(table); err != nil {
		return fmt.Errorf("config: %s: %w", cfg.Files.DefaultsPath(), err)
	}
	log.Info("vocabulary defaults loaded", "path", cfg.Files.DefaultsPath(), "table", table.Summary())

	h := health.New()
	m := metrics.New()

	// The store opens before anything that could use it, and a failure here is
	// fatal: this service is the database, and a process that starts without
	// one would report healthy loops that cannot do any work. Opening also
	// applies any pending migrations.
	st, err := store.Open(context.Background(), cfg.Data, log)
	if err != nil {
		return err
	}
	defer func() {
		if err := st.Close(); err != nil {
			log.Error("store close", "err", err)
		}
	}()

	notifier, err := notifyTransport(cfg.Transport.Notify, cfg.Telegram, log)
	if err != nil {
		return err
	}
	if notifier.Name() == config.LoggingTransport {
		// The one misconfiguration that looks exactly like a working system:
		// loops tick, rows are claimed and marked notified, /healthz is green,
		// and no phone ever buzzes. It is the right default for `go run` and
		// wrong in a container, so it says so every boot.
		log.Warn("notifications are going to the log, not to a device",
			"notify_transport", notifier.Name())
	}

	// The sweeper backfills the horizon by calling the materializer, so it holds
	// the same instance the supervisor drives rather than one of its own.
	// Built before chatTransport, which needs it too (the conversation
	// loop's agent.Tools re-materializes on every write).
	mat := materializer.New(log.With("loop", materializer.Name), st, cfg.Schedule.DefaultTZ)

	// The model stack, built here rather than inside chatTransport because two
	// components need it now: the conversation ladder and the reconciler's
	// check-in composer.
	//
	// The gate is unchanged — it exists iff a chat transport does — and that is
	// deliberate rather than inherited. internal/config makes MODEL_API_KEY
	// required exactly when CHAT_TRANSPORT is set, so building unconditionally
	// would either fail the boot of a deployment that never wanted a model, or
	// run with an empty key and spend one doomed request every evening to reach
	// a template that was going to be sent anyway. And the configuration where
	// it is nil is the one where it matters least: a check-in nobody can reply
	// to does not need to be prettier than the template.
	modelClient, routing, err := modelStack(cfg.Transport.Chat, cfg.Model.Provider, cfg.Model.APIKey,
		cfg.Files.ModelRoutingPath(), st, m, log)
	if err != nil {
		return err
	}

	ws := workspace.New(st, mat, table, cfg.Schedule.DefaultTZ, log.With("component", "workspace"))
	if err := ws.EnsureHome(context.Background()); err != nil {
		return err
	}
	coachLoop := coach.New(ws, notifier, log.With("loop", coach.Name), coach.Options{
		PublicURL: cfg.PublicURL, Companion: cfg.Companion, Chat: cfg.Transport.Chat != "",
	})

	inbound, chatIntake, err := inboundTransport(cfg.Transport.Chat, cfg.Telegram,
		modelClient, routing, cfg.Files.PersonaPath(),
		ws, coachLoop, mat, table, cfg.Schedule.DefaultTZ, m, log, cfg.Transport.Notify)
	if err != nil {
		return err
	}
	// With a webhook secret Telegram calls in; without one the bot asks it for
	// messages, which needs no public address at all.
	var chatWebhook http.Handler
	if inbound != nil && cfg.Telegram.WebhookSecret != "" {
		chatWebhook = inbound
	}

	// Nil composer when there is no model client, which composeCheckIn treats
	// as an ordinary template pass rather than as a failure.
	var composer reconciler.Composer
	if modelClient != nil {
		composer = reconciler.NewModelComposer(modelClient, routing, cfg.Files.PersonaPath())
	}

	// The briefing's composer follows the identical nil-able pattern and shares
	// the same model stack (modelStack above): no chat transport means no model
	// client means every morning briefing is the plain template, which is the
	// right answer there.
	var briefingComposer briefing.Composer
	if modelClient != nil {
		briefingComposer = briefing.NewModelComposer(modelClient, routing, cfg.Files.PersonaPath())
	}

	// The copywriter's generator, the same nil-able shape and the same shared
	// stack. Nil means every reminder fires as its title, which is the right
	// answer for a deployment with no model and is the state "delete the API key"
	// degrades to. The persona path is the same one the ladder and both composers
	// were handed: all four call defaults.GetPersona, so they read the same file
	// on every call and an edit reaches all of them without a restart.
	var copyGenerator copywriter.Generator
	if modelClient != nil {
		copyGenerator = copywriter.NewModelGenerator(modelClient, routing, cfg.Files.PersonaPath())
	}

	// The proactive loop's composer: the same nil-able pattern and the same shared
	// stack. Nil means every proposal is the template, which still states the
	// alternative and still offers leaving things as they are.
	var proposalComposer proactive.Composer
	if modelClient != nil {
		proposalComposer = proactive.NewModelComposer(modelClient, routing, cfg.Files.PersonaPath())
	}

	// One statistics service for the API routes, the stats view and the
	// copywriter's context blob, so a streak in a reminder and a streak on the
	// page are one computation (V6).
	statsSvc := stats.New(st, cfg.Schedule.DefaultTZ)
	if inbound != nil {
		// Zero-value on start (RegisterLoop's argument): a webhook that has
		// never seen a message should read as "no data yet" and not be
		// missing from the series entirely.
		m.RegisterInboundAccepted(telegram.Name)
		m.RegisterInboundDropped("allowlist")
		m.RegisterInboundDropped("queue_full")
		m.RegisterInboundDropped("callback_decode")
	}

	// Loops run under their own context so shutdown can drain HTTP first and
	// cancel them second (D12).
	loopCtx, cancelLoops := context.WithCancel(context.Background())
	defer cancelLoops()

	// The scheduler's recovery window is measured back from now, which is process
	// start (C9, Q-2).
	sched := scheduler.New(log.With("loop", scheduler.Name), st, notifier, m, time.Now())

	// The claim floor is fixed for the life of the process, so the gauge, the
	// health endpoint, and the claim itself are all driven by the one value
	// rather than by three thresholds that can drift.
	claimFloor := sched.ClaimFloor()
	m.RegisterPendingOverdue(func() float64 { return pendingOverdue(st, claimFloor, log) })
	m.RegisterHorizonDays(func() float64 { return horizonDays(st, log) })
	m.RegisterTransition(string(domain.StatusPending), string(domain.StatusNotified), scheduler.Source)

	// Every edge the resolution endpoint can legally produce, so a dashboard
	// reads a zero rather than a gap before the first resolution of a given
	// shape.
	//
	// The sources are the ones that have a caller. notification joins the set in
	// the session that gave it one — the Telegram callback handler — and only
	// when a chat webhook actually exists to receive a tap, on the same rule that
	// gates the inbound counters above. sweeper still has none until
	// reconciliation, and registering it now would export a zero for something
	// nothing can send.
	resolutionSources := []domain.ResolutionSource{domain.ResolvedByWeb, domain.ResolvedByAgent}
	if inbound != nil {
		resolutionSources = append(resolutionSources, domain.ResolvedByNotification)
	}

	for _, from := range []domain.Status{domain.StatusPending, domain.StatusNotified} {
		for _, to := range []domain.Status{domain.StatusCompleted, domain.StatusSkipped, domain.StatusMissed} {
			for _, src := range resolutionSources {
				m.RegisterTransition(string(from), string(to), string(src))
			}
		}
	}

	// The reconciler's two edges, registered by hand and unconditionally.
	//
	// By hand, because it does not belong in resolutionSources: that loop
	// crosses every source with every (from, to) the endpoint can produce, and
	// the reconciler can produce exactly two. Adding it there would export
	// zeros for pending -> completed and notified -> snoozed by a source that
	// cannot reach either, which is the same misreporting the block above
	// refuses for a source with no caller.
	//
	// Unconditionally, because unlike notification this needs no transport to
	// exist. The reconciler loop always runs, so the grace pass can always fire,
	// so a zero here is a true statement about a quiet week rather than about a
	// feature that is switched off.
	for _, from := range []domain.Status{domain.StatusPending, domain.StatusNotified} {
		m.RegisterTransition(string(from), string(domain.StatusMissed), string(domain.ResolvedByReconciler))
	}

	// Snooze is registered separately rather than folded into the loop above,
	// because snoozed is reachable only from notified: adding it to that `to`
	// list would export a zero for pending -> snoozed, an edge the transition
	// table forbids. Same argument the block's own comment makes about a source
	// with no caller — a series for something that cannot happen misreports the
	// system just as surely as a missing one does.
	for _, src := range resolutionSources {
		m.RegisterTransition(string(domain.StatusNotified), string(domain.StatusSnoozed), string(src))
	}

	sup := supervisor.New(log, h, m)
	loops := []supervisor.Loop{
		mat.Loop(),
		sched.Loop(),
		sweeper.New(log.With("loop", sweeper.Name), st, mat, cfg.Schedule.DefaultTZ).Loop(),
		// Sends through the same notifier as reminders do. Its mornings, evenings
		// and follow-ups are built from what is in the database, so nothing it
		// says waits on a model.
		coachLoop.Loop(),
	}
	if chatIntake != nil {
		loops = append(loops, chatIntake.Loop())
	}
	if inbound != nil && chatWebhook == nil {
		loops = append(loops, telegram.NewPoller(inbound, st, log.With("loop", telegram.PollerName)).Loop())
	}

	// The AI loops, all or none. Each has a template it falls back to, so a nil
	// composer is a supported state. The coach leaves closing the day, mornings
	// and evenings to them when they run, or everything would be asked twice.
	if cfg.Companion {
		loops = append(loops,
			copywriter.New(log.With("loop", copywriter.Name), st, statsSvc, copyGenerator, m, cfg.Schedule.DefaultTZ).Loop(),
			reconciler.New(log.With("loop", reconciler.Name), st, notifier, m, composer, cfg.Schedule.ReconcileAt, cfg.Schedule.DefaultTZ).Loop(),
			briefing.New(log.With("loop", briefing.Name), st, notifier, m, briefingComposer, cfg.Schedule.BriefingAt, cfg.Schedule.DefaultTZ).Loop(),
			proactive.New(log.With("loop", proactive.Name), st, statsSvc, notifier, m, proposalComposer, cfg.Schedule.DefaultTZ).Loop(),
		)
		// The weekly digest exists only when DIGEST_AT is set as well.
		if cfg.Schedule.DigestAt != "" {
			var digestComposer digest.Composer
			if modelClient != nil {
				digestComposer = digest.NewModelComposer(modelClient, routing, cfg.Files.PersonaPath())
			}
			m.RegisterDigest()
			loops = append(loops, digest.New(log.With("loop", digest.Name), st, statsSvc, notifier, m,
				digestComposer, cfg.Schedule.DigestAt, cfg.Schedule.DefaultTZ).Loop())
		}
	}

	var syncer wsapi.Syncer
	if cfg.CalDAV.Username != "" {
		cal, err := calsync.New(ws, log.With("loop", calsync.Name), calsync.Config(cfg.CalDAV))
		if err != nil {
			return err
		}
		ws.OnEventChange = cal.Changed
		syncer = cal
		loops = append(loops, cal.Loop())
	}
	sup.Register(loops...)
	sup.Start(loopCtx)

	// mat again, and the same instance the supervisor and the sweeper drive:
	// the pause routes re-plan the items whose occurrences a new window
	// suppresses, and a second materializer would mean two random generators
	// drawing for the same items.
	// The calendar path token is the first secret this deployment owns (D10):
	// generated into the data directory on first run, never given a default and
	// never logged. Rotating it is deleting the file and restarting; the old URL
	// then 404s like any other. The value stays inside this scope - the request
	// logger redacts /calendar/ paths for the same reason.
	calendarToken, err := secrets.Ensure(cfg.Data.Dir, secrets.CalendarTokenFile)
	if err != nil {
		return err
	}
	// The key Claude connects with, made the same way. It opens the whole
	// workspace, so it is shown only on the settings page, behind Access.
	accessKey, err := secrets.Ensure(cfg.Data.Dir, secrets.AccessKeyFile)
	if err != nil {
		return err
	}
	connect := map[string]string{"url": cfg.PublicURL, "key": accessKey, "calendar_feed": "/calendar/" + calendarToken + ".ics"}
	calFeed := feed.New(log.With("component", "feed"), st, calendarToken, cfg.Schedule.DefaultTZ)

	srv := httpapi.New(cfg.HTTP, log, h, m, st, mat, claimFloor, cfg.Schedule.DefaultTZ, chatWebhook,
		statsSvc,
		web.New(),
		calFeed,
		wsapi.New(ws, log.With("component", "api"), syncer, connect),
		mcpserver.New(ws, log.With("component", "mcp"), accessKey, cfg.PublicURL))
	serveErr := make(chan error, 1)
	go func() {
		log.Info("http listening", "addr", srv.Addr)
		if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			serveErr <- fmt.Errorf("http: serve: %w", err)
			return
		}
		serveErr <- nil
	}()

	signalCtx, stopSignals := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stopSignals()

	select {
	case err := <-serveErr:
		if err != nil {
			cancelLoops()
			sup.Wait()
			return err
		}
	case <-signalCtx.Done():
		stopSignals() // a second signal from here on kills the process outright
		log.Info("shutdown signal received")
	}

	// Drain in-flight requests first, so nothing is cut off mid-write, and only
	// then cancel the loops (D12).
	drainCtx, cancelDrain := context.WithTimeout(context.Background(), shutdownTimeout)
	defer cancelDrain()
	if err := srv.Shutdown(drainCtx); err != nil {
		log.Error("http shutdown", "err", err)
	}

	cancelLoops()
	if !waitFor(sup.Wait, shutdownTimeout) {
		log.Error("loops did not stop within timeout", "timeout", shutdownTimeout)
	}

	// Reported so the goroutine-leak check after a shutdown is a log line rather
	// than a profiling session. A clean exit leaves a handful.
	log.Info("shutdown complete", "goroutines", runtime.NumGoroutine())
	return nil
}

// notifyTransport resolves NOTIFY_TRANSPORT to an adapter.
//
// An unknown name is a boot failure rather than a fallback. A typo that quietly
// degraded to the logging transport would produce a container that ticks, claims
// rows, reports healthy, and never reaches a phone — which is the failure this
// whole switch exists to make impossible.
//
// Telegram's supports_actions became true in session 15, and this switch did
// not change — the flip is a line inside the adapter, which is the entire point
// of building against scheduler.Notifier instead of a concrete type, and the
// only test D-007 gets before a second adapter exists.
func notifyTransport(name string, tg config.Telegram, log *slog.Logger) (scheduler.Notifier, error) {
	switch name {
	case config.LoggingTransport:
		return logging.New(log.With("transport", logging.Name)), nil
	case config.TelegramTransport:
		return telegram.New(tg.BotToken, tg.AllowedSenderID), nil
	default:
		return nil, fmt.Errorf("config: NOTIFY_TRANSPORT %q is not a known adapter", name)
	}
}

// modelStack builds the model client and its routing table, or returns
// (nil, nil, nil) when no chat transport names one.
//
// Two components read it — the conversation ladder and the reconciler's
// check-in composer — which is why it is built here instead of inside
// chatTransport. Both must get the same client: llm_calls, the tier metrics,
// and the provider validation are per-client, and a second one would report a
// second system.
//
// A nil client is a supported configuration, not an error. The caller decides
// what to do without one, and both callers degrade rather than fail: no
// webhook, and a templated check-in.
func modelStack(chatName, provider, apiKey, routingPath string,
	st *store.Store, m *metrics.Metrics, log *slog.Logger) (*model.Client, *model.Routing, error) {
	if chatName == "" {
		return nil, nil, nil
	}

	routing, err := model.LoadRouting(routingPath)
	if err != nil {
		return nil, nil, err
	}
	// MODEL_PROVIDER and config/model.yaml's base_urls are two independent
	// places to say "which provider" — this is what keeps a flip of one from
	// silently sending the other's key to the wrong host
	// (internal/model.ValidateProvider).
	if err := routing.ValidateProvider(model.Provider(provider)); err != nil {
		return nil, nil, fmt.Errorf("config: MODEL_PROVIDER %q: %w", provider, err)
	}
	return model.New(log.With("component", "model"), routing, apiKey, st, m), routing, nil
}

// inboundTransport builds the half that listens. Reminders on Telegram are
// enough to want it: their buttons and the coach's have to go somewhere. The AI
// conversation behind it exists only when CHAT_TRANSPORT asks for one.
//
// An unknown non-empty name is a boot failure, same reasoning as
// notifyTransport: a typo that quietly ran with no inbound route would look
// entirely healthy and simply never hear from anyone.
func inboundTransport(chat string, tg config.Telegram,
	client *model.Client, routing *model.Routing, personaPath string,
	ws *workspace.Service, console telegram.Console,
	mat *materializer.Materializer, table *defaults.Table, defaultTZ *time.Location,
	m *metrics.Metrics, log *slog.Logger, notify string) (*telegram.Inbound, *conversation.Intake, error) {
	if chat != "" && chat != config.TelegramTransport {
		return nil, nil, fmt.Errorf("config: CHAT_TRANSPORT %q is not a known adapter", chat)
	}
	if chat == "" && notify != config.TelegramTransport {
		return nil, nil, nil
	}
	st := ws.Store()
	sender := telegram.New(tg.BotToken, tg.AllowedSenderID)
	var intake *conversation.Intake
	var dispatcher telegram.Dispatcher // left nil, not a nil *Intake
	if chat != "" {
		tools := agent.New(st, mat, table, defaultTZ, m)
		intake = conversation.NewIntake(conversation.New(client, tools, routing, st, table, personaPath, defaultTZ, sender))
		dispatcher = intake
	}
	// The resolver goes through the workspace so a tap still works on a day that
	// has been closed.
	in := telegram.NewInbound(tg.WebhookSecret, tg.AllowedSenderID, st, workspace.Resolver{Store: st, WS: ws}, sender, dispatcher, m, defaultTZ,
		log.With("transport", telegram.Name))
	in.SetConsole(console)
	return in, intake, nil
}

// pendingOverdue answers navi_pending_overdue at scrape time. NaN rather than
// zero when the database cannot be reached, because a gap in the series is what
// "unknown" looks like on a dashboard and zero is what "healthy" looks like.
func pendingOverdue(st *store.Store, claimFloor time.Time, log *slog.Logger) float64 {
	ctx, cancel := context.WithTimeout(context.Background(), scrapeTimeout)
	defer cancel()

	n, err := st.PendingOverdue(ctx, claimFloor)
	if err != nil {
		log.Error("metrics: pending overdue", "err", err)
		return math.NaN()
	}
	return float64(n)
}

// horizonDays answers navi_materializer_horizon_days at scrape time. NaN both
// when the database cannot be reached and when nothing has ever been
// materialized: a database with no horizon has no number to report, and zero is
// the specific reading that means the horizon ran out.
func horizonDays(st *store.Store, log *slog.Logger) float64 {
	ctx, cancel := context.WithTimeout(context.Background(), scrapeTimeout)
	defer cancel()

	days, ok, err := st.Horizon(ctx)
	if err != nil {
		log.Error("metrics: horizon", "err", err)
		return math.NaN()
	}
	if !ok {
		return math.NaN()
	}
	return float64(days)
}

// waitFor runs wait and reports whether it returned before the timeout.
func waitFor(wait func(), timeout time.Duration) bool {
	done := make(chan struct{})
	go func() {
		wait()
		close(done)
	}()
	select {
	case <-done:
		return true
	case <-time.After(timeout):
		return false
	}
}
