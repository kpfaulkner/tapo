// Package store keeps the history of readings in a SQLite database.
package store

import (
	"context"
	"database/sql"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	_ "modernc.org/sqlite" // the "sqlite" driver
)

// schemaVersion is saved in the database, so that a later version of the app
// can tell which tables it has.
const schemaVersion = 1

const schema = `
CREATE TABLE device (
	id    INTEGER PRIMARY KEY,
	mac   TEXT NOT NULL UNIQUE,
	name  TEXT NOT NULL,
	model TEXT NOT NULL
);
CREATE TABLE reading (
	device_id      INTEGER NOT NULL REFERENCES device(id),
	minute         INTEGER NOT NULL, -- start of the minute, Unix seconds
	samples        INTEGER NOT NULL,
	power_avg_mw   INTEGER NOT NULL,
	power_max_mw   INTEGER NOT NULL,
	voltage_avg_mv INTEGER,
	current_avg_ma INTEGER,
	today_wh       INTEGER,
	month_wh       INTEGER,
	PRIMARY KEY (device_id, minute)
) WITHOUT ROWID;
`

// Device identifies a plug. The MAC address is what ties readings to it, as its
// IP address and name can change.
type Device struct {
	MAC, Name, Model string
}

// Minute combines the polls of one plug during one minute. Pointers are nil if
// the plug did not report the value.
type Minute struct {
	Start   time.Time
	Samples int

	PowerAvgMilliwatts   int
	PowerMaxMilliwatts   int
	VoltageAvgMillivolts *int
	CurrentAvgMilliamps  *int
	// The plug's own totals at the end of the minute.
	TodayWh *int
	MonthWh *int
}

// Store is an open database. It is safe for concurrent use.
type Store struct {
	db *sql.DB
}

// DefaultPath returns where the database is kept unless the user says otherwise.
func DefaultPath() (string, error) {
	dir, err := os.UserConfigDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "tapo", "tapo.db"), nil
}

// Open opens the database at path, creating it and its directory if needed.
func Open(path string) (*Store, error) {
	path, err := filepath.Abs(path)
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, err
	}
	db, err := sql.Open("sqlite", dsn(path))
	if err != nil {
		return nil, err
	}
	if err := migrate(db); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("open %s: %w", path, err)
	}
	return &Store{db: db}, nil
}

// dsn turns an absolute path into a URI, so that characters such as ? and # in
// it are not taken for options.
func dsn(path string) string {
	p := filepath.ToSlash(path)
	if !strings.HasPrefix(p, "/") {
		p = "/" + p // C:/dir becomes /C:/dir
	}
	u := url.URL{Scheme: "file", Path: p, RawQuery: url.Values{
		// WAL lets another program read while this one writes.
		"_pragma": {"busy_timeout(5000)", "journal_mode(WAL)", "foreign_keys(1)"},
		"_txlock": {"immediate"},
	}.Encode()}
	return u.String()
}

func migrate(db *sql.DB) error {
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	var version int
	if err := tx.QueryRow("PRAGMA user_version").Scan(&version); err != nil {
		return err
	}
	switch version {
	case schemaVersion:
		return nil
	case 0: // a new database
	default:
		return fmt.Errorf("database version %d is not supported, want %d", version, schemaVersion)
	}
	if _, err := tx.Exec(schema); err != nil {
		return err
	}
	if _, err := tx.Exec(fmt.Sprintf("PRAGMA user_version = %d", schemaVersion)); err != nil {
		return err
	}
	return tx.Commit()
}

// Close closes the database.
func (s *Store) Close() error { return s.db.Close() }

// Save stores one minute of a plug's readings and its latest name. If that
// minute is already there, from before a restart, the two are merged.
func (s *Store) Save(ctx context.Context, d Device, m Minute) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	var id int64
	err = tx.QueryRowContext(ctx, `
		INSERT INTO device (mac, name, model) VALUES (?, ?, ?)
		ON CONFLICT (mac) DO UPDATE SET name = excluded.name, model = excluded.model
		RETURNING id`, d.MAC, d.Name, d.Model).Scan(&id)
	if err != nil {
		return fmt.Errorf("save device: %w", err)
	}
	_, err = tx.ExecContext(ctx, `
		INSERT INTO reading (device_id, minute, samples, power_avg_mw, power_max_mw,
			voltage_avg_mv, current_avg_ma, today_wh, month_wh)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT (device_id, minute) DO UPDATE SET
			samples = reading.samples + excluded.samples,
			power_avg_mw = (reading.power_avg_mw * reading.samples + excluded.power_avg_mw * excluded.samples)
				/ (reading.samples + excluded.samples),
			power_max_mw = max(reading.power_max_mw, excluded.power_max_mw),
			voltage_avg_mv = coalesce(
				(reading.voltage_avg_mv * reading.samples + excluded.voltage_avg_mv * excluded.samples)
					/ (reading.samples + excluded.samples),
				excluded.voltage_avg_mv, reading.voltage_avg_mv),
			current_avg_ma = coalesce(
				(reading.current_avg_ma * reading.samples + excluded.current_avg_ma * excluded.samples)
					/ (reading.samples + excluded.samples),
				excluded.current_avg_ma, reading.current_avg_ma),
			today_wh = coalesce(excluded.today_wh, reading.today_wh),
			month_wh = coalesce(excluded.month_wh, reading.month_wh)`,
		id, m.Start.Unix(), m.Samples, m.PowerAvgMilliwatts, m.PowerMaxMilliwatts,
		m.VoltageAvgMillivolts, m.CurrentAvgMilliamps, m.TodayWh, m.MonthWh)
	if err != nil {
		return fmt.Errorf("save reading: %w", err)
	}
	return tx.Commit()
}

// Minutes returns what is stored for the plug with the given MAC address from
// one time up to, but not including, another, oldest first.
func (s *Store) Minutes(ctx context.Context, mac string, from, to time.Time) ([]Minute, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT minute, samples, power_avg_mw, power_max_mw, voltage_avg_mv, current_avg_ma, today_wh, month_wh
		FROM reading JOIN device ON device.id = reading.device_id
		WHERE mac = ? AND minute >= ? AND minute < ?
		ORDER BY minute`, mac, from.Unix(), to.Unix())
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []Minute
	for rows.Next() {
		var m Minute
		var start int64
		if err := rows.Scan(&start, &m.Samples, &m.PowerAvgMilliwatts, &m.PowerMaxMilliwatts,
			&m.VoltageAvgMillivolts, &m.CurrentAvgMilliamps, &m.TodayWh, &m.MonthWh); err != nil {
			return nil, err
		}
		m.Start = time.Unix(start, 0)
		out = append(out, m)
	}
	return out, rows.Err()
}
