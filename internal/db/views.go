package db

import "context"

// ViewDelta is the views counted for one page on one day since the last flush.
type ViewDelta struct {
	PageID  int64
	Day     string // YYYY-MM-DD, UTC
	Views   int64
	Uniques int64
	At      int64 // newest view, unix seconds
}

// AddViews adds the deltas to page_views_daily and pages.views_total and moves
// last_viewed_at forward, in one transaction.
func (d *DB) AddViews(ctx context.Context, deltas []ViewDelta) error {
	if len(deltas) == 0 {
		return nil
	}
	tx, err := d.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, v := range deltas {
		res, err := tx.ExecContext(ctx,
			`UPDATE pages SET views_total = views_total + ?, last_viewed_at = MAX(COALESCE(last_viewed_at, 0), ?) WHERE id = ?`,
			v.Views, v.At, v.PageID)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n == 0 {
			continue // page purged since the hit
		}
		if _, err := tx.ExecContext(ctx,
			`INSERT INTO page_views_daily (page_id, day, views, uniques) VALUES (?, ?, ?, ?)
			 ON CONFLICT(page_id, day) DO UPDATE SET views = views + excluded.views, uniques = uniques + excluded.uniques`,
			v.PageID, v.Day, v.Views, v.Uniques); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// DayViews is one row of page_views_daily.
type DayViews struct {
	Day     string
	Views   int64
	Uniques int64
}

// ViewDays returns the daily rows from fromDay (inclusive), oldest first.
func (d *DB) ViewDays(ctx context.Context, pageID int64, fromDay string) ([]DayViews, error) {
	rows, err := d.QueryContext(ctx,
		`SELECT day, views, uniques FROM page_views_daily WHERE page_id = ? AND day >= ? ORDER BY day`, pageID, fromDay)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []DayViews
	for rows.Next() {
		var v DayViews
		if err := rows.Scan(&v.Day, &v.Views, &v.Uniques); err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, rows.Err()
}

// ViewsSince sums the views from fromDay (inclusive).
func (d *DB) ViewsSince(ctx context.Context, pageID int64, fromDay string) (int64, error) {
	var n int64
	err := d.QueryRowContext(ctx,
		`SELECT COALESCE(SUM(views), 0) FROM page_views_daily WHERE page_id = ? AND day >= ?`, pageID, fromDay).Scan(&n)
	return n, err
}

// DeleteViewsBefore deletes daily rows older than day (retention).
func (d *DB) DeleteViewsBefore(ctx context.Context, day string) (int64, error) {
	res, err := d.ExecContext(ctx, `DELETE FROM page_views_daily WHERE day < ?`, day)
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}
