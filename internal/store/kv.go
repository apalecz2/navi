package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/aidenpaleczny/navi/internal/domain"
	"github.com/aidenpaleczny/navi/internal/store/sqlc"
)

// Keys in the kv table. They are constants here rather than string literals at
// each use, because a typo in a key is a silently absent value and not an
// error.
const (
	// KeyLastMaterializedThrough is how far ahead occurrences exist. The
	// sweeper reads it to detect a missed nightly run, and /healthz reports the
	// distance from now as horizon_days.
	//
	// It holds an ISO-8601 UTC instant in domain.TimeLayout, not a date. That
	// makes both readers subtraction rather than calendar arithmetic, and it
	// means neither needs a timezone to answer "how many days of runway is
	// there". Session 5 writes it; nothing writes it yet, and the absence is
	// reported as absent rather than as a horizon of zero.
	KeyLastMaterializedThrough = "last_materialized_through"

	// KeyCurrentTZ is the device timezone, which drives floating items.
	KeyCurrentTZ = "current_tz"

	// KeyLastReconcileDate prevents a duplicate check-in after a restart.
	//
	// It holds the last completed reconciliation *slot*, not a bare date:
	// "2026-08-19T21:00", a local date and a local HH:MM joined by a T. A bare
	// date would be wrong the moment an item carries its own reconcile_at
	// (K8), because the 14:00 pass would then suppress the 21:00 one - which
	// is a legitimately separate pass, not a duplicate. Both halves are
	// fixed-width and zero-padded, so "has this slot already run" is a string
	// comparison, and it is monotonic within a day and across days.
	KeyLastReconcileDate = "last_reconcile_date"

	// KeyGlobalPauseUntil is vacation mode (I6).
	KeyGlobalPauseUntil = "global_pause_until"

	// KeyLastTouchedItem is A9's "most recently touched item" - the referent
	// for a follow-up like "make it more like five times" that never renames
	// the item. Holds a bare item id; empty or absent both mean "nothing
	// touched yet."
	KeyLastTouchedItem = "last_touched_item"

	// KeyBriefingPending holds the morning briefing composed ahead of send time
	// (O6, invariant 1): "{date}\n{text}", a local ISO date and the composed
	// body joined by a newline. Written by the briefing loop's compose phase
	// ~30 minutes early, read and deleted by its send phase. Absent means
	// nothing has been composed for today yet, in which case the send phase
	// renders the plain template with no model call.
	KeyBriefingPending = "briefing_pending"

	// KeyLastBriefingDate is the local date of the last briefing actually sent -
	// the latch that stops the send phase running twice across a restart, the
	// same role KeyLastReconcileDate plays for the check-in. A bare date is
	// enough here because there is only ever one briefing per day and no
	// per-item override.
	KeyLastBriefingDate = "last_briefing_date"

	// KeyBriefingAwaiting records that a briefing is waiting on a reply (O8):
	// "{date}\t{sent_at}", the local ISO date and the RFC3339 instant it went
	// out, tab-separated. Set by the send phase, cleared by the evaluate phase
	// the moment any inbound message lands after sent_at or once the grace
	// window closes with none. Its presence is the only "still awaiting" state
	// there is - deleting it ends the evaluation, so there is no separate
	// "evaluated" flag.
	KeyBriefingAwaiting = "briefing_awaiting_response"

	// KeyDigestPending holds the weekly digest composed ahead of send time,
	// "{date}\n{text}" like KeyBriefingPending. Absent means nothing is staged,
	// and the send phase renders the template with no model call.
	KeyDigestPending = "digest_pending"

	// KeyLastDigest is the digest's send latch and its reply window in one slot:
	// "{date}\t{sent_at}". sent_at is empty when the week was too thin to send
	// anything (the date is still latched, so the pass does not repeat all
	// evening), and a reply is recognised while now is inside DigestReplyWindow
	// of a non-empty sent_at. Never deleted, only overwritten.
	KeyLastDigest = "last_digest"
)

// getKV returns a raw value and whether it was present. Absence is not an
// error: every key in this table is optional state that has a defined meaning
// when missing.
func (s *Store) getKV(ctx context.Context, key string) (string, bool, error) {
	value, err := s.read.GetKV(ctx, key)
	if errors.Is(err, sql.ErrNoRows) {
		return "", false, nil
	}
	if err != nil {
		return "", false, fmt.Errorf("store: get %s: %w", key, err)
	}
	return value, true, nil
}

// setKV writes a raw value.
func (s *Store) setKV(ctx context.Context, key, value string) error {
	err := s.tx(context.WithValue(ctx, ctxQuiet, true), func(q *sqlc.Queries) error {
		return q.SetKV(ctx, sqlc.SetKVParams{
			Key:       key,
			Value:     value,
			UpdatedAt: domain.FormatTime(time.Now()),
		})
	})
	if err != nil {
		return fmt.Errorf("store: set %s: %w", key, err)
	}
	return nil
}

// SchemaVersion returns the applied migration version.
func (s *Store) SchemaVersion(ctx context.Context) (int, error) {
	return currentVersion(ctx, s.reader)
}

// LastMaterializedThrough returns the end of the materialization horizon and
// whether it has ever been set. A database that has never materialized reports
// false, which /healthz renders as a null horizon rather than as zero days.
func (s *Store) LastMaterializedThrough(ctx context.Context) (time.Time, bool, error) {
	value, ok, err := s.getKV(ctx, KeyLastMaterializedThrough)
	if err != nil || !ok {
		return time.Time{}, false, err
	}
	t, err := domain.ParseTime(value)
	if err != nil {
		return time.Time{}, false, fmt.Errorf("store: %s: %w", KeyLastMaterializedThrough, err)
	}
	return t, true, nil
}

// SetLastMaterializedThrough records how far ahead occurrences now exist.
func (s *Store) SetLastMaterializedThrough(ctx context.Context, through time.Time) error {
	return s.setKV(ctx, KeyLastMaterializedThrough, domain.FormatTime(through))
}

// Horizon is how much runway the materializer has left, in whole days, and
// whether anything has ever been materialized.
//
// It lives here for the same reason OverdueGrace does: /healthz and the
// navi_materializer_horizon_days gauge both report it, the sweeper acts on it,
// and three callers computing the same subtraction is three places for it to
// drift. Absent is not zero — a database that has never materialized has no
// horizon, and reporting that as zero days would be indistinguishable from a
// horizon that has run out, which is the one state the number exists to catch.
func (s *Store) Horizon(ctx context.Context) (int, bool, error) {
	through, ok, err := s.LastMaterializedThrough(ctx)
	if err != nil || !ok {
		return 0, false, err
	}
	return HorizonDays(through, time.Now()), true, nil
}

// HorizonDays is how many whole days of occurrences exist ahead of now. A
// horizon in the past is zero rather than negative: the number is "how much
// runway is left", and there is no such thing as less than none.
//
// Whole days, so a healthy system running a 30-day horizon reads 29 rather than
// flickering between 29 and 30 on the second the run finished. Truncating also
// errs the safe way: it under-reports the runway and never over-reports it,
// which is the direction an alerting threshold wants to be wrong in.
func HorizonDays(through, now time.Time) int {
	days := int(through.Sub(now) / (24 * time.Hour))
	if days < 0 {
		return 0
	}
	return days
}

// GlobalPauseUntil is vacation mode (I6): no occurrence is generated, notified,
// or reconciled before it. Absent means not paused.
//
// It is global rather than per item because "I'm away until Monday" is one
// statement, and resolving it into eighteen individual skips produces both worse
// statistics and a worse conversation.
func (s *Store) GlobalPauseUntil(ctx context.Context) (time.Time, bool, error) {
	value, ok, err := s.getKV(ctx, KeyGlobalPauseUntil)
	if err != nil || !ok {
		return time.Time{}, false, err
	}
	t, err := domain.ParseTime(value)
	if err != nil {
		return time.Time{}, false, fmt.Errorf("store: %s: %w", KeyGlobalPauseUntil, err)
	}
	return t, true, nil
}

// SetGlobalPauseUntil enters vacation mode. Like SetCurrentTZ it writes one row
// and nothing else: re-materializing the items whose future occurrences now fall
// inside the window is the caller's, because the caller is the one that knows
// whether it wants to wait for the answer.
func (s *Store) SetGlobalPauseUntil(ctx context.Context, until time.Time) error {
	return s.setKV(ctx, KeyGlobalPauseUntil, domain.FormatTime(until))
}

// ClearGlobalPause lifts vacation mode by deleting the key, so the absent case
// GlobalPauseUntil already handles is the only "not paused" state there is.
// Writing an instant in the past would work identically today and would leave
// a value nobody can tell from a stale one.
//
// Same division of labour as its setter: it writes one row, and the caller
// re-materializes the items whose occurrences the lifted window was
// suppressing.
func (s *Store) ClearGlobalPause(ctx context.Context) error {
	err := s.tx(ctx, func(q *sqlc.Queries) error {
		return q.DeleteKV(ctx, KeyGlobalPauseUntil)
	})
	if err != nil {
		return fmt.Errorf("store: clear %s: %w", KeyGlobalPauseUntil, err)
	}
	return nil
}

// LastReconcileSlot returns the last completed reconciliation slot and whether
// one has ever run. The value is opaque to this package - see
// KeyLastReconcileDate for its shape and why it is a slot rather than a date -
// so it goes through no parse on the way out, and comparing two of them is the
// reconciler's business.
func (s *Store) LastReconcileSlot(ctx context.Context) (string, bool, error) {
	return s.getKV(ctx, KeyLastReconcileDate)
}

// CurrentTZ returns the device timezone and whether it has ever been set. It is
// the IANA name as stored, not a *time.Location: loading it is
// schedule.LoadLocation's job, and this package does not import the schedule
// machinery.
//
// Absent is a normal state, not an error. A database that has never been told
// where the user is falls back to the item's own zone and then to the
// deployment default, which is what schedule.Zones does with the two values.
func (s *Store) CurrentTZ(ctx context.Context) (string, bool, error) {
	return s.getKV(ctx, KeyCurrentTZ)
}

// SetCurrentTZ records where the device is (C7). Changing it is what triggers
// re-materialization of every floating item's future pending occurrences —
// which the caller does, because this writes one row and nothing else.
func (s *Store) SetCurrentTZ(ctx context.Context, tz string) error {
	return s.setKV(ctx, KeyCurrentTZ, tz)
}

// LastTouchedItemID returns the item a create_item, update_item or
// delete_item call last resolved to, and whether one has ever been recorded.
// An empty stored value reads the same as absent - the two never need telling
// apart, since both mean "the model has nothing to resolve 'it' against."
//
// A touched item is not guaranteed live: delete_item still records the id it
// archived, deliberately (see internal/agent/execute.go). A later reference to
// it fails the ordinary store.LiveItem check with a plain "item is archived"
// error, which is enough for the ladder to work with - there is no separate
// invalidation path.
func (s *Store) LastTouchedItemID(ctx context.Context) (string, bool, error) {
	id, ok, err := s.getKV(ctx, KeyLastTouchedItem)
	if err != nil || !ok || id == "" {
		return "", false, err
	}
	return id, true, nil
}

// SetLastTouchedItem records the item a write just resolved to (A9).
func (s *Store) SetLastTouchedItem(ctx context.Context, itemID string) error {
	return s.setKV(ctx, KeyLastTouchedItem, itemID)
}
