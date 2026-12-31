// Package store keeps the history of readings in a SQLite database.
package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	_ "modernc.org/sqlite" // the "sqlite" driver
)

// migrations bring a database up to date. How many have been applied is saved in
// it, so never change one that has been released: add another.
var migrations = []string{`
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
`, `
CREATE TABLE live (
	address    TEXT PRIMARY KEY,
	mac        TEXT NOT NULL,
	name       TEXT NOT NULL,
	model      TEXT NOT NULL,
	polled_at  INTEGER NOT NULL, -- Unix seconds
	problem    TEXT NOT NULL,
	is_on      INTEGER NOT NULL,
	power_mw   INTEGER NOT NULL,
	voltage_mv INTEGER,
	current_ma INTEGER,
	today_wh   INTEGER,
	month_wh   INTEGER
);
CREATE TABLE recorder ( -- always one row
	seen_at INTEGER NOT NULL, -- Unix seconds, or 0 if it has ended
	message TEXT NOT NULL,
	stop    INTEGER NOT NULL
);
INSERT INTO recorder VALUES (0, '', 0);
`, `
CREATE TABLE price_list (
	id        INTEGER PRIMARY KEY,
	starts_on TEXT NOT NULL UNIQUE -- local date, such as 2026-12-24
);
CREATE TABLE price (
	list_id      INTEGER NOT NULL REFERENCES price_list(id) ON DELETE CASCADE,
	weekend      INTEGER NOT NULL, -- 0 or 1
	start_minute INTEGER NOT NULL, -- after midnight
	microdollars INTEGER NOT NULL, -- per kWh
	PRIMARY KEY (list_id, weekend, start_minute)
) WITHOUT ROWID;
`, `
-- Adds the season. A primary key cannot be changed, so this makes a new table.
CREATE TABLE new_price (
	list_id      INTEGER NOT NULL REFERENCES price_list(id) ON DELETE CASCADE,
	season       TEXT NOT NULL,    -- its first day, such as 04-01
	weekend      INTEGER NOT NULL, -- 0 or 1
	start_minute INTEGER NOT NULL, -- after midnight
	microdollars INTEGER NOT NULL, -- per kWh
	PRIMARY KEY (list_id, season, weekend, start_minute)
) WITHOUT ROWID;
INSERT INTO new_price SELECT list_id, '01-01', weekend, start_minute, microdollars FROM price;
DROP TABLE price;
ALTER TABLE new_price RENAME TO price;
`, `
CREATE TABLE backup ( -- always one row
	enabled       INTEGER NOT NULL,
	folder        TEXT NOT NULL,    -- empty for the usual one
	requested     INTEGER NOT NULL,
	last_at       INTEGER NOT NULL, -- Unix seconds, or 0 for never
	problem       TEXT NOT NULL,
	failing_since INTEGER NOT NULL  -- Unix seconds, or 0 if the last one worked
);
INSERT INTO backup VALUES (1, '', 0, 0, '', 0);
`, `
CREATE TABLE alert_rule (
	id          INTEGER PRIMARY KEY AUTOINCREMENT, -- never used again, as alerts refer to it
	mac         TEXT NOT NULL,    -- empty for all plugs
	kind        INTEGER NOT NULL,
	limit_mw    INTEGER NOT NULL,
	for_seconds INTEGER NOT NULL,
	enabled     INTEGER NOT NULL
);
CREATE TABLE alert (
	id      INTEGER PRIMARY KEY AUTOINCREMENT,
	rule_id INTEGER NOT NULL, -- which may be gone, or 0 for one about all plugs
	mac     TEXT NOT NULL,    -- empty for all plugs
	at      INTEGER NOT NULL, -- Unix seconds
	title   TEXT NOT NULL,
	text    TEXT NOT NULL,
	seen    INTEGER NOT NULL
);
CREATE INDEX alert_by_rule ON alert (rule_id, mac, at);
CREATE TABLE alert_state ( -- always one row
	test    INTEGER NOT NULL, -- 1 if a test notification is wanted
	problem TEXT NOT NULL     -- with the last notification
);
INSERT INTO alert_state VALUES (0, '');
`, `
ALTER TABLE price_list ADD COLUMN supply_microdollars INTEGER NOT NULL DEFAULT 0; -- per day
CREATE TABLE bill ( -- always one row
	starts_on TEXT NOT NULL,   -- the first day of any bill, or empty for calendar months
	months    INTEGER NOT NULL -- that each covers, or 0 for calendar months
);
INSERT INTO bill VALUES ('', 0);
`, `
ALTER TABLE recorder ADD COLUMN paused INTEGER NOT NULL DEFAULT 0; -- 1 if the user stopped it
CREATE TABLE icon ( -- the one beside the clock, always one row
	shown  INTEGER NOT NULL,
	hinted INTEGER NOT NULL -- 1 if the user knows how to keep it in view
);
INSERT INTO icon VALUES (1, 0);
`, `
CREATE TABLE hour_use ( -- from the plug's own history, for hours with a gap in the readings
	device_id   INTEGER NOT NULL REFERENCES device(id),
	hour        INTEGER NOT NULL, -- start of the hour, Unix seconds
	wh          INTEGER NOT NULL, -- in the whole hour
	gap_wh      INTEGER NOT NULL, -- the part that was not recorded
	gap_minutes INTEGER NOT NULL, -- without readings
	PRIMARY KEY (device_id, hour)
) WITHOUT ROWID;
`, `
ALTER TABLE recorder ADD COLUMN build TEXT NOT NULL DEFAULT ''; -- the program that runs
`, `
CREATE TABLE gap_power ( -- from the plug's own history, for times without readings
	device_id INTEGER NOT NULL REFERENCES device(id),
	at        INTEGER NOT NULL, -- when it was measured, Unix seconds
	watts     INTEGER,          -- NULL if the plug does not know
	PRIMARY KEY (device_id, at)
) WITHOUT ROWID;
`, `
CREATE TABLE note ( -- what the user wrote about a time in the graphs
	id   INTEGER PRIMARY KEY,
	mac  TEXT NOT NULL,    -- empty for all plugs
	at   INTEGER NOT NULL, -- Unix seconds
	text TEXT NOT NULL
);
`}

// Device identifies a plug. The MAC address is what ties readings to it, as its
// IP address and name can change.
type Device struct {
	MAC, Name, Model string
}

// PlugName returns the name of the plug with the given MAC address, with that
// address if another has the same name. It is just the address if the plug has no
// name or is not in devices.
func PlugName(devices []Device, mac string) string {
	name, same := "", 0
	for _, d := range devices {
		if d.MAC == mac {
			name = d.Name
		}
	}
	if name == "" {
		return mac
	}
	for _, d := range devices {
		if d.Name == name {
			same++
		}
	}
	if same > 1 {
		return fmt.Sprintf("%s (%s)", name, mac)
	}
	return name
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
	db       *sql.DB
	upgraded bool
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
	upgraded, err := migrate(db)
	if err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("open %s: %w", path, err)
	}
	return &Store{db: db, upgraded: upgraded}, nil
}

// dsn turns an absolute path into a URI, so that characters such as ? and # in
// it are not taken for options.
func dsn(path string) string {
	return fileURI(path, url.Values{
		// WAL lets the app read while the recorder writes. With it, NORMAL is safe
		// and avoids waiting for the disk at every write.
		"_pragma": {"busy_timeout(5000)", "journal_mode(WAL)", "synchronous(NORMAL)", "foreign_keys(1)"},
		"_txlock": {"immediate"},
	}.Encode())
}

func fileURI(path, query string) string {
	p := filepath.ToSlash(path)
	if !strings.HasPrefix(p, "/") {
		p = "/" + p // C:/dir becomes /C:/dir
	}
	u := url.URL{Scheme: "file", Path: p, RawQuery: query}
	return u.String()
}

func errNewer(version int) error {
	return fmt.Errorf("it was made by a newer version of the app (database version %d, want %d)", version, len(migrations))
}

// Upgraded reports whether opening the database made it unusable for the version of
// the app that used it before.
func (s *Store) Upgraded() bool { return s.upgraded }

func migrate(db *sql.DB) (upgraded bool, err error) {
	tx, err := db.Begin()
	if err != nil {
		return false, err
	}
	defer func() { _ = tx.Rollback() }()
	var version int
	if err := tx.QueryRow("PRAGMA user_version").Scan(&version); err != nil {
		return false, err
	}
	if version > len(migrations) {
		return false, errNewer(version)
	}
	for _, m := range migrations[version:] {
		if _, err := tx.Exec(m); err != nil {
			return false, err
		}
	}
	if _, err := tx.Exec(fmt.Sprintf("PRAGMA user_version = %d", len(migrations))); err != nil {
		return false, err
	}
	return version > 0 && version < len(migrations), tx.Commit()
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

// Devices returns every plug that has been recorded, in the order they were first
// seen. That never changes, so it can be used to give them colours.
func (s *Store) Devices(ctx context.Context) ([]Device, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT mac, name, model FROM device ORDER BY id`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []Device
	for rows.Next() {
		var d Device
		if err := rows.Scan(&d.MAC, &d.Name, &d.Model); err != nil {
			return nil, err
		}
		out = append(out, d)
	}
	return out, rows.Err()
}

// Power is what a plug drew during some time, in milliwatts. Peak is the highest
// average of a minute.
type Power struct{ Average, Peak float64 }

// Power returns the power of a plug for each step between two times, keyed by the
// number of steps after from. Steps without readings are missing.
func (s *Store) Power(ctx context.Context, mac string, from, to time.Time, step time.Duration) (map[int]Power, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT (minute - ?1) / ?2 AS step, avg(power_avg_mw), max(power_avg_mw)
		FROM device CROSS JOIN reading ON reading.device_id = device.id
		WHERE mac = ?3 AND minute >= ?1 AND minute < ?4
		GROUP BY step`, from.Unix(), int64(step/time.Second), mac, to.Unix())
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := map[int]Power{}
	for rows.Next() {
		var i int
		var p Power
		if err := rows.Scan(&i, &p.Average, &p.Peak); err != nil {
			return nil, err
		}
		out[i] = p
	}
	return out, rows.Err()
}

// PeakTogether returns the highest power of several plugs added up, in the same way
// as Power. That is not the sum of their peaks, which can be at different times.
func (s *Store) PeakTogether(ctx context.Context, macs []string, from, to time.Time, step time.Duration) (map[int]float64, error) {
	list, err := json.Marshal(macs)
	if err != nil {
		return nil, err
	}
	rows, err := s.db.QueryContext(ctx, `
		SELECT (minute - ?1) / ?2 AS step, max(power) FROM (
			SELECT minute, sum(power_avg_mw) AS power
			FROM device CROSS JOIN reading ON reading.device_id = device.id
			WHERE mac IN (SELECT value FROM json_each(?3)) AND minute >= ?1 AND minute < ?4
			GROUP BY minute)
		GROUP BY step`, from.Unix(), int64(step/time.Second), string(list), to.Unix())
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := map[int]float64{}
	for rows.Next() {
		var i int
		var peak float64
		if err := rows.Scan(&i, &peak); err != nil {
			return nil, err
		}
		out[i] = peak
	}
	return out, rows.Err()
}

// Total is a plug's own count of the energy it has used that day.
type Total struct {
	Minute  time.Time
	TodayWh int
}

// Totals calls fn with the daily totals recorded for a plug between two times,
// oldest first. It starts with the last total before from, if there is one, so
// that the first increase can be worked out. In the same way, it ends with the
// first total that is not before to.
func (s *Store) Totals(ctx context.Context, mac string, from, to time.Time, fn func(Total)) error {
	rows, err := s.db.QueryContext(ctx, `
		SELECT minute, today_wh
		FROM device CROSS JOIN reading ON reading.device_id = device.id
		WHERE mac = ?1 AND today_wh IS NOT NULL
			AND minute <= coalesce((
				SELECT minute FROM reading AS later
				WHERE later.device_id = device.id AND later.minute >= ?3 AND later.today_wh IS NOT NULL
				ORDER BY later.minute LIMIT 1), ?3)
			AND minute >= coalesce((
				SELECT minute FROM reading AS earlier
				WHERE earlier.device_id = device.id AND earlier.minute < ?2 AND earlier.today_wh IS NOT NULL
				ORDER BY earlier.minute DESC LIMIT 1), ?2)
		ORDER BY minute`, mac, from.Unix(), to.Unix())
	if err != nil {
		return err
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var t Total
		var minute int64
		if err := rows.Scan(&minute, &t.TodayWh); err != nil {
			return err
		}
		t.Minute = time.Unix(minute, 0)
		fn(t)
	}
	return rows.Err()
}

// First returns the time of the first reading of any plug, or zero if there are
// none.
func (s *Store) First(ctx context.Context) (time.Time, error) {
	var minute sql.NullInt64
	err := s.db.QueryRowContext(ctx, `
		SELECT min((SELECT min(minute) FROM reading WHERE device_id = device.id)) FROM device`).Scan(&minute)
	if err != nil || !minute.Valid {
		return time.Time{}, err
	}
	return time.Unix(minute.Int64, 0), nil
}

// MonthTotal returns the plug's own count of the energy it used in a month, in
// Wh, as last recorded between two times in that month. It is 0 if there is
// none.
func (s *Store) MonthTotal(ctx context.Context, mac string, from, to time.Time) (int, error) {
	var wh int
	err := s.db.QueryRowContext(ctx, `
		SELECT month_wh FROM device CROSS JOIN reading ON reading.device_id = device.id
		WHERE mac = ? AND month_wh IS NOT NULL AND minute >= ? AND minute < ?
		ORDER BY minute DESC LIMIT 1`, mac, from.Unix(), to.Unix()).Scan(&wh)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, nil
	}
	return wh, err
}
