// Package sweeper is the backstop for the other loops: snooze-cap enforcement,
// log retention, and re-running materialization when the horizon has thinned
// because a nightly run was missed.
//
// Retention is per 04-data-model.md: llm_calls 90 days (L7), conversations 180.
//
// Snooze-cap enforcement is listed against this loop in 03-architecture.md's
// loop table and deliberately has no code here, because there is nothing for an
// hourly pass to find. The cap is checked before a child is written
// (domain.CheckSnoozeCap, in store.SnoozeOccurrence), so no row can ever exist
// above it, and a chain sitting exactly at the cap has an ordinary pending live
// link the scheduler fires like any other. Past the cap the snooze request
// itself resolves the chain as missed (R8) — synchronously, at the moment it is
// asked for, which is also what keeps that missed honest under D-008.
//
// The one state that looks like work is lowering items.snooze_cap after
// children already exist. It is not: the live child still fires, and the next
// snooze request is refused at the endpoint against the new cap. Do not add a
// pass here on the strength of the loop table's wording alone.
package sweeper

import (
	"context"
	"errors"
	"log/slog"
	"time"

	"github.com/aidenpaleczny/navi/internal/materializer"
	"github.com/aidenpaleczny/navi/internal/schedule"
	"github.com/aidenpaleczny/navi/internal/store"
	"github.com/aidenpaleczny/navi/internal/supervisor"
)

// Name is the loop's identity in logs, /healthz, and the metric labels.
const Name = "sweeper"

// Interval is the poll interval. Nothing this loop does is urgent; everything
// it does is a correction to something else that was.
const Interval = time.Hour

// MinHorizonDays is the horizon below which materialization is re-run. The
// materializer targets 30 days, so five days of slack absorbs a missed night
// without reacting to one.
const MinHorizonDays = 25

// LLMCallRetention is L7's retention policy for llm_calls, per
// 04-data-model.md: 90 days, because it is the largest table by row count
// within a month and nothing older is useful once the ladder is tuned.
const LLMCallRetention = 90 * 24 * time.Hour

// ConversationRetention is how long the transcript is kept, per 04-data-model.md.
const ConversationRetention = 180 * 24 * time.Hour

// Store is the narrow view this loop needs. Declared here rather than taken as
// the concrete type because the horizon, retention, and the goal
// period-end pass are all this backstop asks the database for, and saying so is
// what keeps it from growing into a second scheduler.
type Store interface {
	Horizon(ctx context.Context) (int, bool, error)
	PruneLLMCalls(ctx context.Context, before time.Time) (int64, error)
	PruneConversations(ctx context.Context, before time.Time) (int64, error)

	// The goal period-end pass (P3.5). CurrentTZ resolves the person's zone the
	// same way the reconciler's grace pass does, so "the period ended" agrees
	// with how a goal's local dates were written; EvaluateDueGoals reads
	// period_end < today and writes met or missed - code, not the clock, the
	// same principle K6 gives missed on occurrences.
	CurrentTZ(ctx context.Context) (string, bool, error)
	EvaluateDueGoals(ctx context.Context, now time.Time, loc *time.Location) (store.GoalEvaluation, error)
}

// Materializer is the one call this loop makes into the expansion path. The
// sweeper decides when the horizon is too short; it does not know how a schedule
// becomes rows, and it should not learn.
type Materializer interface {
	All(ctx context.Context) (materializer.Result, error)
}

// Sweeper enforces caps, applies retention, backfills materialization, and
// evaluates goals whose period has ended.
type Sweeper struct {
	log       *slog.Logger
	store     Store
	mat       Materializer
	defaultTZ *time.Location
}

// New returns a sweeper. defaultTZ is the deployment default zone, the fallback
// under kv.current_tz when resolving the person's clock for goal evaluation.
func New(log *slog.Logger, st Store, mat Materializer, defaultTZ *time.Location) *Sweeper {
	return &Sweeper{log: log, store: st, mat: mat, defaultTZ: defaultTZ}
}

// Loop describes this loop to the supervisor.
func (s *Sweeper) Loop() supervisor.Loop {
	return supervisor.Loop{Name: Name, Interval: Interval, Tick: s.Tick}
}

// Tick re-runs materialization when the horizon has thinned, prunes rows past
// their retention, and evaluates goals whose period has ended.
//
// The jobs have nothing to do with each other, so one that fails does not stop
// the next: an item with a schedule nothing can read would otherwise hold up
// retention and every goal for as long as it exists.
func (s *Sweeper) Tick(ctx context.Context) error {
	return errors.Join(
		s.backfill(ctx),
		s.prune(ctx, "llm_calls", LLMCallRetention, s.store.PruneLLMCalls),
		s.prune(ctx, "conversations", ConversationRetention, s.store.PruneConversations),
		s.evaluateGoals(ctx),
	)
}

// backfill counts an absent horizon as thin. A database that has never
// materialized is either brand new or has had every nightly run since it was
// created fail, and both are what this is for.
func (s *Sweeper) backfill(ctx context.Context) error {
	days, ok, err := s.store.Horizon(ctx)
	if err != nil {
		return err
	}
	if ok && days >= MinHorizonDays {
		return nil
	}
	res, err := s.mat.All(ctx)
	if err != nil {
		return err
	}
	s.log.Info("horizon backfilled", "was_days", days, "had_horizon", ok, "result", res)
	return nil
}

func (s *Sweeper) prune(ctx context.Context, table string, keep time.Duration, del func(context.Context, time.Time) (int64, error)) error {
	n, err := del(ctx, time.Now().Add(-keep))
	if err != nil {
		return err
	}
	if n > 0 {
		s.log.Info("rows pruned", "table", table, "rows", n)
	}
	return nil
}

// evaluateGoals is the goal period-end pass (P3.5,
// docs/11-goals-spec.md#lifecycle). It runs every tick: the SELECT behind it
// filters status = 'active' and the write is one-way, so an hourly re-pass over
// a goal already concluded is a zero-row update, not a second verdict. The zone
// is the person's, resolved like the reconciler's grace pass resolves its own.
func (s *Sweeper) evaluateGoals(ctx context.Context) error {
	zones, err := schedule.LoadZones(ctx, s.store, s.defaultTZ)
	if err != nil {
		return err
	}
	eval, err := s.store.EvaluateDueGoals(ctx, time.Now(), zones.Local())
	if err != nil {
		return err
	}
	if eval.Met+eval.Missed > 0 {
		s.log.Info("goals evaluated", "met", eval.Met, "missed", eval.Missed, "considered", eval.Considered)
	}
	return nil
}
