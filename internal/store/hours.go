package store

import (
	"context"
	"database/sql"
	"time"
)

// Hour is what a plug counted by itself in an hour that was not completely
// recorded. The recorder gets it from the plug afterwards.
type Hour struct {
	Start time.Time
	Wh    int // in the whole hour
	// GapWh is the part of it that was not recorded, and GapMinutes for how long
	// nothing was.
	GapWh, GapMinutes int
}

// SaveHours stores hours of a plug that has readings, replacing those that are
// there.
func (s *Store) SaveHours(ctx context.Context, mac string, hours []Hour) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	for _, h := range hours {
		if _, err := tx.ExecContext(ctx, `
			INSERT OR REPLACE INTO hour_use (device_id, hour, wh, gap_wh, gap_minutes)
			VALUES ((SELECT id FROM device WHERE mac = ?), ?, ?, ?, ?)`,
			mac, h.Start.Unix(), h.Wh, h.GapWh, h.GapMinutes); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// Hours returns the stored hours of a plug that start at or after a time, oldest
// first.
func (s *Store) Hours(ctx context.Context, mac string, from time.Time) ([]Hour, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT hour, wh, gap_wh, gap_minutes FROM hour_use JOIN device ON device.id = hour_use.device_id
		WHERE mac = ? AND hour >= ? ORDER BY hour`, mac, from.Unix())
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []Hour
	for rows.Next() {
		var h Hour
		var start int64
		if err := rows.Scan(&start, &h.Wh, &h.GapWh, &h.GapMinutes); err != nil {
			return nil, err
		}
		h.Start = time.Unix(start, 0)
		out = append(out, h)
	}
	return out, rows.Err()
}

// PowerAt is the power that a plug measured by itself at a moment for which there is
// no reading. OK is false if it was asked, but does not know.
type PowerAt struct {
	At    time.Time
	Watts int
	OK    bool
}

// SaveGapPower stores the power that a plug with readings remembers, replacing what
// is there.
func (s *Store) SaveGapPower(ctx context.Context, mac string, power []PowerAt) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	for _, p := range power {
		if _, err := tx.ExecContext(ctx, `
			INSERT OR REPLACE INTO gap_power (device_id, at, watts)
			VALUES ((SELECT id FROM device WHERE mac = ?), ?, ?)`,
			mac, p.At.Unix(), sql.NullInt64{Int64: int64(p.Watts), Valid: p.OK}); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// GapPower returns the stored power of a plug from one time until before another,
// oldest first.
func (s *Store) GapPower(ctx context.Context, mac string, from, to time.Time) ([]PowerAt, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT at, watts FROM gap_power JOIN device ON device.id = gap_power.device_id
		WHERE mac = ? AND at >= ? AND at < ? ORDER BY at`, mac, from.Unix(), to.Unix())
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []PowerAt
	for rows.Next() {
		var at int64
		var watts sql.NullInt64
		if err := rows.Scan(&at, &watts); err != nil {
			return nil, err
		}
		out = append(out, PowerAt{At: time.Unix(at, 0), Watts: int(watts.Int64), OK: watts.Valid})
	}
	return out, rows.Err()
}
