package agent

import (
	"context"
	"time"

	"github.com/aidenpaleczny/navi/internal/domain"
	"github.com/aidenpaleczny/navi/internal/schedule"
	"github.com/aidenpaleczny/navi/internal/stats"
	"github.com/aidenpaleczny/navi/internal/store"
)

// Occurrence is the next-three shape 07-api-spec.md's next_occurrences and
// 06-agent-spec.md's confirmation both want: an id (so a follow-up "push
// that one" can reference it) and a formatted instant, ready to print or
// hand to a model verbatim without another domain.FormatTime call at the far
// end.
type Occurrence struct {
	ID       string `json:"id"`
	StartsAt string `json:"starts_at"`
}

// Resolved is one row of bulk_resolve's answer: what the occurrence is now, and
// whether this call is what made it so.
//
// Applied false is not a failure. It is the idempotency table's second row —
// the occurrence was already in the requested terminal state — and the
// confirmation is better for saying "already done" than for claiming credit.
type Resolved struct {
	OccurrenceID string `json:"occurrence_id"`

	// ItemTitle is what the confirmation names. A resolution reply says
	// "marked stretching and vitamins done", never an occurrence id, and this
	// is the only place the mapping is available for free — the renderer has
	// no store. Empty when the item could not be read, which the renderer
	// degrades to a count rather than treating as an error.
	ItemTitle string `json:"item_title,omitempty"`

	Status  string `json:"status"`
	Applied bool   `json:"applied"`

	// ChainCompleted is the snooze chain rolled up (D-011, R7): true when any
	// link of this chain has completed, which is what a streak counts. A
	// reminder that was never snoozed is a chain of one and this simply mirrors
	// its own status.
	ChainCompleted bool `json:"chain_completed"`
}

// Result is what every handler returns. Fields are populated per tool:
// list_items sets Items; create_item and update_item set Item, Applied,
// NextOccurrences and Inferred; delete_item sets Item and Applied only;
// bulk_resolve sets Resolutions only; pause sets PausedUntil and Applied, plus
// Item when it is item-scoped.
type Result struct {
	Item            *domain.Item  `json:"item,omitempty"`
	Items           []domain.Item `json:"items,omitempty"`
	NextOccurrences []Occurrence  `json:"next_occurrences,omitempty"`
	Resolutions     []Resolved    `json:"resolutions,omitempty"`

	// PausedUntil is the window pause just set, formatted, or nil when it just
	// lifted one. It is a separate field rather than read off Item because a
	// global pause has no item to read it off — kv.global_pause_until is not a
	// column on anything.
	PausedUntil *string `json:"paused_until,omitempty"`

	// Timezone is the zone set_timezone just recorded.
	Timezone string `json:"timezone,omitempty"`

	// Goal tools (P3.5). Goal and GoalProgress are set by create_goal and
	// update_goal; Goals by list_goals; GoalUpdate by log_goal_progress. The
	// progress on all of them is store.GoalProgress, computed fresh from chains
	// or from the newest goal_updates row - never a stored counter - so the
	// number a confirmation states is the same one context injection shows.
	Goal         *domain.Goal         `json:"goal,omitempty"`
	Goals        []store.GoalProgress `json:"goals,omitempty"`
	GoalUpdate   *domain.GoalUpdate   `json:"goal_update,omitempty"`
	GoalProgress *store.GoalProgress  `json:"goal_progress,omitempty"`

	// Proposal is propose_change's answer: the suggestion as recorded, which is
	// all it did. The conversation layer words the confirmation from it and tags
	// the reply with its context_ref.
	Proposal *domain.Proposal `json:"proposal,omitempty"`

	// Stats is get_stats' answer: the same typed summary GET /api/stats/summary
	// serialises, so a number stated in chat is the dashboard's number (V6).
	Stats *stats.Summary `json:"stats,omitempty"`

	// Inferred is the vocabulary-default fields resolveSchedule filled in
	// that the caller did not supply - A5's "state every inferred
	// parameter." Empty when the schedule was fully specified, or for a
	// handler that never resolves a schedule at all.
	Inferred []schedule.Inference `json:"inferred,omitempty"`

	// Applied is diagnostic only - naviseed and future logging read it, a
	// model never sees it.
	Applied store.Applied `json:"-"`
}

// nextOccurrences reads the first three pending, future, non-override rows
// for an item - the confirmation's material, present before any
// confirmation UI exists so the plumbing is provably correct the moment it
// is needed.
func nextOccurrences(ctx context.Context, st *store.Store, itemID string, after time.Time) ([]Occurrence, error) {
	rows, err := st.ListOccurrencesForItem(ctx, itemID) // already ordered by starts_at, id
	if err != nil {
		return nil, err
	}
	out := make([]Occurrence, 0, 3)
	for _, occ := range rows {
		if occ.Status != domain.StatusPending || !occ.StartsAt.After(after) {
			continue
		}
		out = append(out, Occurrence{ID: occ.ID, StartsAt: domain.FormatTime(occ.StartsAt)})
		if len(out) == 3 {
			break
		}
	}
	return out, nil
}
