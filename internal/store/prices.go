package store

import (
	"context"
	"fmt"

	"github.com/kpfaulkner/tapo/internal/price"
)

// Prices returns every price list, oldest first.
func (s *Store) Prices(ctx context.Context) (price.Book, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT starts_on, weekend, start_minute, microdollars
		FROM price_list JOIN price ON price.list_id = price_list.id
		ORDER BY starts_on, weekend, start_minute`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out price.Book
	for rows.Next() {
		var date string
		var weekend bool
		var e price.Entry
		if err := rows.Scan(&date, &weekend, &e.Start, &e.Price); err != nil {
			return nil, err
		}
		if len(out) == 0 || out[len(out)-1].StartsOn != date {
			out = append(out, price.List{StartsOn: date})
		}
		l := &out[len(out)-1]
		if weekend {
			l.Weekend = append(l.Weekend, e)
		} else {
			l.Weekday = append(l.Weekday, e)
		}
	}
	return out, rows.Err()
}

// SavePrices saves a price list. replaces is the date of the list it is a new
// version of, or empty if it is an addition.
func (s *Store) SavePrices(ctx context.Context, l price.List, replaces string) error {
	if err := l.Check(); err != nil {
		return err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if _, err := tx.ExecContext(ctx, "DELETE FROM price_list WHERE starts_on = ?", replaces); err != nil {
		return err
	}
	var taken bool
	if err := tx.QueryRowContext(ctx, "SELECT EXISTS (SELECT 1 FROM price_list WHERE starts_on = ?)",
		l.StartsOn).Scan(&taken); err != nil {
		return err
	}
	if taken {
		return fmt.Errorf("there are already prices starting from %s", l.StartsOn)
	}
	var id int64
	if err := tx.QueryRowContext(ctx, "INSERT INTO price_list (starts_on) VALUES (?) RETURNING id",
		l.StartsOn).Scan(&id); err != nil {
		return err
	}
	for weekend, table := range []price.Table{l.Weekday, l.Weekend} {
		for _, e := range table {
			if _, err := tx.ExecContext(ctx, `
				INSERT INTO price (list_id, weekend, start_minute, microdollars) VALUES (?, ?, ?, ?)`,
				id, weekend, e.Start, e.Price); err != nil {
				return err
			}
		}
	}
	return tx.Commit()
}

// DeletePrices deletes the price list that starts on the given date.
func (s *Store) DeletePrices(ctx context.Context, startsOn string) error {
	_, err := s.db.ExecContext(ctx, "DELETE FROM price_list WHERE starts_on = ?", startsOn)
	return err
}
