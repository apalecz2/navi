package workspace

import (
	"context"
	"errors"
	"time"

	"github.com/aidenpaleczny/navi/internal/domain"
	"github.com/aidenpaleczny/navi/internal/store"
)

// Resolver is the store as the reminder buttons see it, with one difference: a
// button still works after its day has closed. Tapping Done on yesterday's
// reminder is a correction, not an error to explain. Taps arrive on the same
// route as everything else, marked with their source; other callers keep the
// plain rules.
type Resolver struct {
	*store.Store
	WS *Service
}

// ResolveOccurrence settles an occurrence, correcting it when it is closed.
func (r Resolver) ResolveOccurrence(ctx context.Context, id string, to domain.Status, note *string, source domain.ResolutionSource, now time.Time) (store.Resolution, error) {
	res, err := r.Store.ResolveOccurrence(ctx, id, to, note, source, now)
	var te *domain.TransitionError
	if source != domain.ResolvedByNotification || !errors.As(err, &te) || te.From == domain.StatusSnoozed {
		return res, err
	}
	if err := r.WS.SetOccurrence(store.WithActor(ctx, "telegram"), id, string(to)); err != nil {
		return res, err
	}
	occ, err := r.Store.GetOccurrence(ctx, id)
	return store.Resolution{Occurrence: occ, Previous: te.From, Outcome: domain.OutcomeApplied}, err
}
