package store

import (
	"context"
	"database/sql"
	"fmt"

	"github.com/aidenpaleczny/navi/internal/domain"
)

const keyTitlesTidied = "titles_tidied"

// TidyTitles brings titles written before domain.Tidy existed into line. It
// runs once. It is not recorded as a change: undo should not bring them back.
// Labels, shapes and calendar events keep the words they were given.
func (s *Store) TidyTitles(ctx context.Context) error {
	if _, done, err := s.getKV(ctx, keyTitlesTidied); err != nil || done {
		return err
	}
	type row struct{ id, title string }
	err := s.wtx(ctx, func(tx *sql.Tx) error {
		for _, t := range []struct{ table, where string }{
			{"objects", "WHERE type NOT IN ('text', 'shape', 'event')"}, {"items", "WHERE kind = 'reminder'"},
			{"goals", ""}, {"goal_series", ""}, {"steps", ""},
		} {
			rows, err := collect(ctx, tx, func(r *row) []any { return []any{&r.id, &r.title} }, `SELECT id, title FROM `+t.table+` `+t.where)
			if err != nil {
				return err
			}
			for _, r := range rows {
				if tidy := domain.Tidy(r.title); tidy != "" && tidy != r.title {
					if _, err := tx.ExecContext(ctx, `UPDATE `+t.table+` SET title = ? WHERE id = ?`, tidy, r.id); err != nil {
						return fmt.Errorf("store: tidy %s: %w", t.table, err)
					}
				}
			}
		}
		return nil
	})
	if err != nil {
		return err
	}
	return s.setKV(ctx, keyTitlesTidied, "1")
}
