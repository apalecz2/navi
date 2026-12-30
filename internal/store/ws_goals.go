package store

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/aidenpaleczny/navi/internal/domain"
)

// GoalSeries is a goal that opens again each period. Its object carries its id;
// the period goals under it do not have objects of their own.
type GoalSeries struct {
	ID         string  `json:"id"`
	Title      string  `json:"title"`
	Metric     string  `json:"metric"`
	ScopeID    *string `json:"scope_id"`
	Target     int     `json:"target"`
	PeriodKind string  `json:"period_kind"`
	Active     bool    `json:"active"`
}

func seriesDest(g *GoalSeries) []any {
	return []any{&g.ID, &g.Title, &g.Metric, &g.ScopeID, &g.Target, &g.PeriodKind, &g.Active}
}

const seriesCols = `id, title, metric, scope_id, target, period_kind, active`

// ListSeries returns the active repeating goals.
func (s *Store) ListSeries(ctx context.Context) ([]GoalSeries, error) {
	return collect(ctx, s.reader, seriesDest, `SELECT `+seriesCols+` FROM goal_series WHERE active = 1 ORDER BY created_at, id`)
}

// CreateSeries writes a repeating goal and its object. The caller opens the
// first period with OpenPeriod.
func (s *Store) CreateSeries(ctx context.Context, n NewObject, g GoalSeries) (GoalSeries, error) {
	n.Type, n.Title = "goal", g.Title
	err := s.wtx(ctx, func(tx *sql.Tx) error {
		o, err := insertObjectTx(ctx, tx, n)
		if err != nil {
			return err
		}
		g.ID, g.Active = o.ID, true
		_, err = tx.ExecContext(ctx, `INSERT INTO goal_series (`+seriesCols+`, created_at) VALUES (?,?,?,?,?,?,1,?)`, g.ID, g.Title, g.Metric, g.ScopeID, g.Target, g.PeriodKind, o.CreatedAt)
		return err
	})
	return g, err
}

// SetSeriesTarget changes the target from the open period on.
func (s *Store) SetSeriesTarget(ctx context.Context, id string, target int) error {
	return s.wtx(ctx, func(tx *sql.Tx) error {
		if err := affected(tx.ExecContext(ctx, `UPDATE goal_series SET target = ? WHERE id = ?`, target, id)); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, `UPDATE goals SET target_count = ? WHERE series_id = ? AND status = 'active'`, target, id)
		return err
	})
}

// OpenPeriod creates the goal for one period of a series unless it exists. It
// carries a target of its own, so changing the series later rewrites nothing.
func (s *Store) OpenPeriod(ctx context.Context, g GoalSeries, start, end string) error {
	return s.wtx(context.WithValue(ctx, ctxQuiet, true), func(tx *sql.Tx) error {
		var n int
		if err := tx.QueryRowContext(ctx, `SELECT count(*) FROM goals WHERE series_id = ? AND period_start = ?`, g.ID, start).Scan(&n); err != nil || n > 0 {
			return err
		}
		var itemID *string
		if g.Metric == "completions" && g.ScopeID != nil {
			if err := tx.QueryRowContext(ctx, `SELECT count(*) FROM items WHERE id = ?`, *g.ScopeID).Scan(&n); err != nil {
				return err
			}
			if n > 0 {
				itemID = g.ScopeID
			}
		}
		now := domain.FormatTime(time.Now())
		_, err := tx.ExecContext(ctx, `INSERT INTO goals (id, title, period_kind, period_start, period_end, item_id, target_count, status, created_at, updated_at, series_id, metric, scope_id)
VALUES (?,?,?,?,?,?,?,'active',?,?,?,?,?)`, domain.NewID(), g.Title, g.PeriodKind, start, end, itemID, g.Target, now, now, g.ID, g.Metric, g.ScopeID)
		return err
	})
}

// CreateMetricGoal writes a single-period goal counted from a metric.
func (s *Store) CreateMetricGoal(ctx context.Context, n NewObject, g domain.Goal) (string, error) {
	n.Type, n.Title = "goal", g.Title
	var id string
	err := s.wtx(ctx, func(tx *sql.Tx) error {
		o, err := insertObjectTx(ctx, tx, n)
		if err != nil {
			return err
		}
		id = o.ID
		_, err = tx.ExecContext(ctx, `INSERT INTO goals (id, title, period_kind, period_start, period_end, item_id, target_count, status, created_at, updated_at, metric, scope_id)
VALUES (?,?,?,?,?,?,?,'active',?,?,?,?)`, id, g.Title, string(g.PeriodKind), g.PeriodStart, g.PeriodEnd, g.ItemID, g.TargetCount, o.CreatedAt, o.CreatedAt, g.Metric, g.ScopeID)
		return err
	})
	return id, err
}

// decorate fills in the columns the generated queries predate.
func (s *Store) decorate(ctx context.Context, goals []domain.Goal) error {
	type extra struct {
		id, metric    string
		series, scope *string
	}
	rows, err := collect(ctx, s.reader, func(e *extra) []any { return []any{&e.id, &e.metric, &e.series, &e.scope} }, `SELECT id, metric, series_id, scope_id FROM goals`)
	if err != nil {
		return err
	}
	by := make(map[string]extra, len(rows))
	for _, e := range rows {
		by[e.id] = e
	}
	for i := range goals {
		e := by[goals[i].ID]
		goals[i].Metric, goals[i].SeriesID, goals[i].ScopeID = e.metric, e.series, e.scope
	}
	return nil
}

// measure counts a metric over [from, to) for whatever scope names: one habit,
// a category, or anything inside a container. A nil scope is everything.
func (s *Store) measure(ctx context.Context, metric string, scope *string, from, to time.Time) (int, error) {
	inScope := `1 = 1`
	args := []any{domain.FormatTime(from), domain.FormatTime(to)}
	with := ``
	if scope != nil {
		with = `WITH RECURSIVE sub(id) AS (SELECT ?3 UNION SELECT o.id FROM objects o JOIN sub ON o.parent_id = sub.id) `
		args = append(args, *scope)
	}
	var q string
	switch metric {
	case "minutes":
		if scope != nil {
			inScope = `(t.category_id = ?3 OR t.object_id IN (SELECT id FROM sub))`
		}
		q = `SELECT ifnull(sum((julianday(min(ifnull(t.ended_at, strftime('%Y-%m-%dT%H:%M:%SZ','now')), ?2)) - julianday(max(t.started_at, ?1))) * 1440 * t.weight), 0)
FROM time_spans t WHERE t.started_at < ?2 AND ifnull(t.ended_at, '9999') > ?1 AND ` + inScope
	case "tasks":
		if scope != nil {
			inScope = `t.id IN (SELECT id FROM sub)`
		}
		q = `SELECT count(*) FROM tasks t WHERE t.status = 'done' AND t.completed_at >= ?1 AND t.completed_at < ?2 AND ` + inScope
	default:
		if scope != nil {
			inScope = `c.item_id IN (SELECT id FROM sub)`
		}
		q = `SELECT count(*) FROM chains c WHERE c.was_completed = 1 AND c.scheduled_at >= ?1 AND c.scheduled_at < ?2 AND ` + inScope
	}
	var n float64
	if err := s.reader.QueryRowContext(ctx, with+q, args...).Scan(&n); err != nil {
		return 0, fmt.Errorf("store: measure %s: %w", metric, err)
	}
	return int(n + 0.5), nil
}

// Measure is measure for the chart endpoints.
func (s *Store) Measure(ctx context.Context, metric string, scope *string, from, to time.Time) (int, error) {
	return s.measure(ctx, metric, scope, from, to)
}

// SeriesHistory returns a repeating goal's periods, oldest first.
func (s *Store) SeriesHistory(ctx context.Context, id string) ([]domain.Goal, error) {
	all, err := s.ListGoals(ctx, GoalFilterAll)
	if err != nil {
		return nil, err
	}
	out := slices.DeleteFunc(all, func(g domain.Goal) bool { return g.SeriesID == nil || *g.SeriesID != id })
	slices.SortFunc(out, func(a, b domain.Goal) int {
		if a.PeriodStart < b.PeriodStart {
			return -1
		}
		return 1
	})
	return out, nil
}

// --- settings, nudges, day close ---

const keySettings = "workspace_settings"

// LoadJSON reads a JSON value from kv into v, leaving v alone when unset.
func (s *Store) LoadJSON(ctx context.Context, key string, v any) error {
	raw, ok, err := s.getKV(ctx, key)
	if err != nil || !ok {
		return err
	}
	if err := json.Unmarshal([]byte(raw), v); err != nil {
		return fmt.Errorf("store: %s: %w", key, err)
	}
	return nil
}

// SaveJSON writes v to kv.
func (s *Store) SaveJSON(ctx context.Context, key string, v any) error {
	b, err := json.Marshal(v)
	if err != nil {
		return fmt.Errorf("store: %s: %w", key, err)
	}
	if key == SettingsKey {
		s.rev.Add(1)
	}
	return s.setKV(ctx, key, string(b))
}

// SettingsKey is where the workspace settings live.
const SettingsKey = keySettings

// Nudge is one thing the coach said.
type Nudge struct {
	ID        string `json:"id"`
	Kind      string `json:"kind"`
	SubjectID string `json:"subject_id"`
	Key       string `json:"key"`
	Body      string `json:"body"`
	SentAt    string `json:"sent_at"`
}

func nudgeDest(n *Nudge) []any {
	return []any{&n.ID, &n.Kind, &n.SubjectID, &n.Key, &n.Body, &n.SentAt}
}

// NudgesSince returns what was sent from an instant on, oldest first.
func (s *Store) NudgesSince(ctx context.Context, since time.Time) ([]Nudge, error) {
	return collect(ctx, s.reader, nudgeDest, `SELECT id, kind, subject_id, key, body, sent_at FROM nudges WHERE sent_at >= ? ORDER BY sent_at, id`, domain.FormatTime(since))
}

// RecordNudge claims a key before the send, so a crash can lose a nudge but
// never repeat one. It reports false when the key was already used.
func (s *Store) RecordNudge(ctx context.Context, n Nudge, at time.Time) (bool, error) {
	first := false
	err := s.wtx(context.WithValue(ctx, ctxQuiet, true), func(tx *sql.Tx) error {
		res, err := tx.ExecContext(ctx, `INSERT OR IGNORE INTO nudges (id, kind, subject_id, key, body, sent_at) VALUES (?,?,?,?,?,?)`,
			domain.NewID(), n.Kind, n.SubjectID, n.Key, n.Body, domain.FormatTime(at))
		if err != nil {
			return fmt.Errorf("store: nudge: %w", err)
		}
		rows, _ := res.RowsAffected()
		first = rows == 1
		return nil
	})
	return first, err
}

// ForgetNudge releases a key whose send failed.
func (s *Store) ForgetNudge(ctx context.Context, key string) error {
	return s.wtx(ctx, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `DELETE FROM nudges WHERE key = ?`, key)
		return err
	})
}

// LastActivity is the last time the owner themselves did anything: ticked,
// logged, wrote or moved something, from any surface.
func (s *Store) LastActivity(ctx context.Context) (time.Time, bool, error) {
	var v *string
	err := s.reader.QueryRowContext(ctx, `SELECT max(at) FROM (
  SELECT max(at) AS at FROM object_events WHERE source NOT IN ('system','coach')
  UNION ALL SELECT max(at) FROM occurrence_corrections WHERE source NOT IN ('system','coach')
  UNION ALL SELECT max(resolved_at) FROM occurrences WHERE resolution_source IN ('notification','web','agent')
  UNION ALL SELECT max(created_at) FROM time_entries
  UNION ALL SELECT max(at) FROM step_logs)`).Scan(&v)
	if err != nil || v == nil {
		return time.Time{}, false, err
	}
	t, err := domain.ParseTime(*v)
	return t, err == nil, err
}

// --- OAuth ---

// OAuthClient is an application allowed to ask for access.
type OAuthClient struct {
	ID           string
	Name         string
	RedirectURIs []string
}

// OAuthGrant is a code or token. Only its hash is stored.
type OAuthGrant struct {
	Kind, ClientID, RedirectURI, Challenge, Resource string
	ExpiresAt                                        time.Time
}

func hashToken(t string) string {
	h := sha256.Sum256([]byte(t))
	return hex.EncodeToString(h[:])
}

// PutOAuthClient registers a client.
func (s *Store) PutOAuthClient(ctx context.Context, c OAuthClient) error {
	uris, err := json.Marshal(c.RedirectURIs)
	if err != nil {
		return err
	}
	return s.wtx(ctx, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `INSERT INTO oauth_clients (id, name, redirect_uris, created_at) VALUES (?,?,?,?)`, c.ID, c.Name, string(uris), domain.FormatTime(time.Now()))
		return err
	})
}

// GetOAuthClient returns a registered client.
func (s *Store) GetOAuthClient(ctx context.Context, id string) (OAuthClient, error) {
	return one(ctx, s.reader, func(c *OAuthClient) []any { return []any{&c.ID, &c.Name, (*jsonStrings)(&c.RedirectURIs)} },
		`SELECT id, name, redirect_uris FROM oauth_clients WHERE id = ?`, id)
}

// CountOAuthClients bounds open registration.
func (s *Store) CountOAuthClients(ctx context.Context) (int, error) {
	var n int
	err := s.reader.QueryRowContext(ctx, `SELECT count(*) FROM oauth_clients`).Scan(&n)
	return n, err
}

// PutGrant stores a code or token, and drops expired ones while it is there.
func (s *Store) PutGrant(ctx context.Context, token string, g OAuthGrant) error {
	return s.wtx(ctx, func(tx *sql.Tx) error {
		now := domain.FormatTime(time.Now())
		if _, err := tx.ExecContext(ctx, `DELETE FROM oauth_grants WHERE expires_at < ?`, now); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, `INSERT INTO oauth_grants (hash, kind, client_id, redirect_uri, challenge, resource, expires_at, created_at) VALUES (?,?,?,?,?,?,?,?)`,
			hashToken(token), g.Kind, g.ClientID, g.RedirectURI, g.Challenge, g.Resource, domain.FormatTime(g.ExpiresAt), now)
		return err
	})
}

func grantDest(g *OAuthGrant) []any {
	return []any{&g.Kind, &g.ClientID, &g.RedirectURI, &g.Challenge, &g.Resource}
}

// CheckGrant looks up a live token of the given kind.
func (s *Store) CheckGrant(ctx context.Context, token, kind string) (OAuthGrant, error) {
	return one(ctx, s.reader, grantDest, `SELECT kind, client_id, redirect_uri, challenge, resource FROM oauth_grants WHERE hash = ? AND kind = ? AND expires_at > ?`,
		hashToken(token), kind, domain.FormatTime(time.Now()))
}

// TakeGrant is CheckGrant for things usable once: it deletes what it returns.
func (s *Store) TakeGrant(ctx context.Context, token, kind string) (OAuthGrant, error) {
	var g OAuthGrant
	err := s.wtx(ctx, func(tx *sql.Tx) error {
		var err error
		if g, err = one(ctx, tx, grantDest, `SELECT kind, client_id, redirect_uri, challenge, resource FROM oauth_grants WHERE hash = ? AND kind = ? AND expires_at > ?`,
			hashToken(token), kind, domain.FormatTime(time.Now())); err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, `DELETE FROM oauth_grants WHERE hash = ?`, hashToken(token))
		return err
	})
	return g, err
}

// RevokeOAuth signs every connected client out.
func (s *Store) RevokeOAuth(ctx context.Context) error {
	return s.wtx(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, `DELETE FROM oauth_grants`); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, `DELETE FROM oauth_clients`)
		return err
	})
}

// Export dumps every table the owner's data lives in. Credentials and caches
// stay out of it.
func (s *Store) Export(ctx context.Context) (map[string][]map[string]any, error) {
	out := map[string][]map[string]any{}
	for _, table := range []string{"objects", "links", "items", "occurrences", "occurrence_corrections", "tasks", "notes", "trackers", "tracker_logs",
		"steps", "step_logs", "goals", "goal_series", "goal_updates", "time_categories", "time_entries", "calendars", "events", "event_overrides", "event_links", "object_events"} {
		rows, err := s.reader.QueryContext(ctx, `SELECT * FROM `+table)
		if err != nil {
			return nil, fmt.Errorf("store: export %s: %w", table, err)
		}
		dump, err := dumpRows(rows)
		if err != nil {
			return nil, fmt.Errorf("store: export %s: %w", table, err)
		}
		out[table] = dump
	}
	return out, nil
}

func dumpRows(rows *sql.Rows) (_ []map[string]any, err error) {
	defer func() { err = errors.Join(err, rows.Close()) }()
	cols, err := rows.Columns()
	if err != nil {
		return nil, err
	}
	out := []map[string]any{}
	for rows.Next() {
		vals, dest := make([]any, len(cols)), make([]any, len(cols))
		for i := range vals {
			dest[i] = &vals[i]
		}
		if err := rows.Scan(dest...); err != nil {
			return nil, err
		}
		row := make(map[string]any, len(cols))
		for i, c := range cols {
			if b, ok := vals[i].([]byte); ok {
				vals[i] = string(b)
			}
			row[c] = vals[i]
		}
		out = append(out, row)
	}
	return out, rows.Err()
}
