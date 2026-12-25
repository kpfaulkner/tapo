package store

import (
	"context"
	"time"
)

// Live is the latest known about one plug. It is how the recorder passes current
// values to the app. Pointers are nil if the plug has not reported the value.
type Live struct {
	Address  string
	Device   Device
	PolledAt time.Time
	Problem  string // empty if the last poll succeeded
	On       bool

	PowerMilliwatts   int
	VoltageMillivolts *int
	CurrentMilliamps  *int
	TodayWh           *int
	MonthWh           *int
}

// SaveLive replaces what is known about the plug at l.Address.
func (s *Store) SaveLive(ctx context.Context, l Live) error {
	_, err := s.db.ExecContext(ctx, `
		INSERT OR REPLACE INTO live (address, mac, name, model, polled_at, problem, is_on,
			power_mw, voltage_mv, current_ma, today_wh, month_wh)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		l.Address, l.Device.MAC, l.Device.Name, l.Device.Model, l.PolledAt.Unix(), l.Problem, l.On,
		l.PowerMilliwatts, l.VoltageMillivolts, l.CurrentMilliamps, l.TodayWh, l.MonthWh)
	return err
}

// RemoveLive forgets the plug at address, but not its history.
func (s *Store) RemoveLive(ctx context.Context, address string) error {
	_, err := s.db.ExecContext(ctx, "DELETE FROM live WHERE address = ?", address)
	return err
}

// Live returns the latest about every plug, ordered by address.
func (s *Store) Live(ctx context.Context) ([]Live, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT address, mac, name, model, polled_at, problem, is_on,
			power_mw, voltage_mv, current_ma, today_wh, month_wh
		FROM live ORDER BY address`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []Live
	for rows.Next() {
		var l Live
		var polled int64
		if err := rows.Scan(&l.Address, &l.Device.MAC, &l.Device.Name, &l.Device.Model, &polled, &l.Problem, &l.On,
			&l.PowerMilliwatts, &l.VoltageMillivolts, &l.CurrentMilliamps, &l.TodayWh, &l.MonthWh); err != nil {
			return nil, err
		}
		l.PolledAt = time.Unix(polled, 0)
		out = append(out, l)
	}
	return out, rows.Err()
}

// Newest returns the latest minute saved for any plug, or the zero time.
func (s *Store) Newest(ctx context.Context) (time.Time, error) {
	var minute *int64
	err := s.db.QueryRowContext(ctx, `
		SELECT max((SELECT max(minute) FROM reading WHERE device_id = device.id)) FROM device`).Scan(&minute)
	if err != nil || minute == nil {
		return time.Time{}, err
	}
	return time.Unix(*minute, 0), nil
}

// StartRecorder marks the recorder as running and clears what an earlier one
// left behind. build identifies the program that it is.
func (s *Store) StartRecorder(ctx context.Context, build string) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if _, err := tx.ExecContext(ctx, "DELETE FROM live"); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, "UPDATE recorder SET seen_at = ?, message = '', stop = 0, paused = 0, build = ?",
		time.Now().Unix(), build); err != nil {
		return err
	}
	return tx.Commit()
}

// Beat says that the recorder is still running. message is a problem to show in
// the app, if any. It returns whether the recorder has been asked to stop.
func (s *Store) Beat(ctx context.Context, message string) (stop bool, err error) {
	err = s.db.QueryRowContext(ctx, "UPDATE recorder SET seen_at = ?, message = ? RETURNING stop",
		time.Now().Unix(), message).Scan(&stop)
	return stop, err
}

// EndRecorder marks the recorder as not running. message says why, if that was
// not on request.
func (s *Store) EndRecorder(ctx context.Context, message string) error {
	_, err := s.db.ExecContext(ctx, "UPDATE recorder SET seen_at = 0, message = ?", message)
	return err
}

// RequestStop asks the recorder to finish.
func (s *Store) RequestStop(ctx context.Context) error {
	_, err := s.db.ExecContext(ctx, "UPDATE recorder SET stop = 1")
	return err
}

// Recorder returns when the recorder was last seen running, which is long ago if
// it has ended, and its message.
func (s *Store) Recorder(ctx context.Context) (seen time.Time, message string, err error) {
	var at int64
	err = s.db.QueryRowContext(ctx, "SELECT seen_at, message FROM recorder").Scan(&at, &message)
	return time.Unix(at, 0), message, err
}

// RecorderBuild returns which program the last recorder was, as it was given to
// StartRecorder. It is empty for versions that did not say.
func (s *Store) RecorderBuild(ctx context.Context) (build string, err error) {
	err = s.db.QueryRowContext(ctx, "SELECT build FROM recorder").Scan(&build)
	return build, err
}
