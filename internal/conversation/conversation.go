// Package conversation is the escalation ladder and the bounded intake loop
// that drains it (docs/06-agent-spec.md#escalation-ladder). It is the first
// caller of model.Client.Complete for the crud task, and the first caller of
// agent.Tools.Call driven by a real model rather than the hand-written
// arguments cmd/naviseed uses to prove the tools work without one.
//
// It imports model, agent, store, defaults, transport and domain - never SQL
// directly, on the same "all SQL lives in the repository module" discipline
// every other package follows.
package conversation

import (
	"context"
	"time"

	"github.com/aidenpaleczny/navi/internal/agent"
	"github.com/aidenpaleczny/navi/internal/defaults"
	"github.com/aidenpaleczny/navi/internal/domain"
	"github.com/aidenpaleczny/navi/internal/model"
	"github.com/aidenpaleczny/navi/internal/store"
	"github.com/aidenpaleczny/navi/internal/transport"
)

// Store is the narrow slice of the repository this package needs: writing
// every conversations row a turn produces, reading the last ~20 for A10's
// cross-turn history, and reading everything docs/06-agent-spec.md#context-
// injection's block needs - active items, today's occurrences, global pause,
// last touched, one item by id - the same live lookups agent.Tools' own
// resolveCreateZone makes, so there is nothing here to cache and nothing to
// drift.
type Store interface {
	CreateConversation(ctx context.Context, n domain.NewConversation) (domain.Conversation, bool, error)
	ListConversationHistory(ctx context.Context, limit int) ([]domain.Conversation, error)

	// The inbound queue: Intake reads the first, and both Intake and Handle
	// write the second.
	NextWaitingMessage(ctx context.Context) (domain.Conversation, bool, error)
	MarkMessageHandled(ctx context.Context, id string, now time.Time) error

	CurrentTZ(ctx context.Context) (string, bool, error)
	GlobalPauseUntil(ctx context.Context) (time.Time, bool, error)
	ListActiveItems(ctx context.Context) ([]domain.Item, error)
	TodaysOccurrences(ctx context.Context, loc *time.Location) ([]store.TodayOccurrence, error)
	LastTouchedItemID(ctx context.Context) (string, bool, error)
	GetItem(ctx context.Context, id string) (domain.Item, error)

	// Active goals and their current progress, for the context-injection block
	// both the agent and (next session) the briefing composer read - a widened
	// read of "what's active", not a second path. Progress is computed fresh
	// inside this call: a count over chains for an item-linked goal, the newest
	// goal_updates row for a freestanding one, never a stored counter.
	ListGoalProgress(ctx context.Context, filter store.GoalFilter, loc *time.Location) ([]store.GoalProgress, error)

	// The Context ref block's two reads. The first says which occurrences a
	// check-in asked about and has not been answered for; the second says which
	// check-in that was. They are separate because they answer different
	// questions and one of them is shared with the reconciler's grace pass —
	// "still answerable" and "not yet missed" have to be the same set.
	ListAwaitingReconciliation(ctx context.Context, loc *time.Location) ([]store.Awaiting, error)
	LatestContextRef(ctx context.Context, pattern string) (string, bool, error)

	// The briefing's equivalent of the first read: is a morning briefing still
	// waiting on a reply, and which day's. A widened "awaiting read", sibling to
	// ListAwaitingReconciliation rather than a second recognition mechanism -
	// the briefing loop's EvaluateResponse reads the same slot.
	BriefingAwaiting(ctx context.Context) (date string, sentAt time.Time, ok bool, err error)

	// The weekly digest's: the context_ref of a digest sent inside its reply
	// window, or ok=false. Time-limited and never spent by a reply, because the
	// digest asks nothing it will later score.
	OpenDigest(ctx context.Context, now time.Time) (ref string, ok bool, err error)

	// The proposal equivalent: which unprompted suggestions can still be agreed
	// to, and closing the ones a turn has shown and gone past. A proposal is on
	// offer for exactly one turn that executes a tool (see Handle), so nothing a
	// model later mistakes for a "yes" can find it.
	OpenProposals(ctx context.Context, now time.Time) ([]domain.Proposal, error)
	PassProposals(ctx context.Context, ids []string, now time.Time) error
}

// Sender is the outbound half this package needs - Send only, satisfied
// structurally by *telegram.Transport (or any future chat adapter) without
// this package importing a concrete one.
type Sender interface {
	Send(ctx context.Context, msg transport.Outbound) (string, error)
}

// Ladder holds everything one turn needs. Built once, in main (or naviseed),
// and passed by value into Handle - the same shape agent.Tools uses.
type Ladder struct {
	client      *model.Client
	tools       *agent.Tools
	routing     *model.Routing
	store       Store
	defaultsTbl *defaults.Table
	personaPath string
	defaultTZ   *time.Location
	sender      Sender
}

// New returns a Ladder.
func New(client *model.Client, tools *agent.Tools, routing *model.Routing,
	st Store, table *defaults.Table, personaPath string,
	defaultTZ *time.Location, sender Sender) *Ladder {
	return &Ladder{
		client:      client,
		tools:       tools,
		routing:     routing,
		store:       st,
		defaultsTbl: table,
		personaPath: personaPath,
		defaultTZ:   defaultTZ,
		sender:      sender,
	}
}
