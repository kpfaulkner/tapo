package store

import (
	"context"
	"database/sql"
	"time"

	"github.com/kpfaulkner/tapo/internal/alert"
)

const keepAlerts = 200

// Alert is something that the user was told about.
type Alert struct {
	ID     int64
	RuleID int64  // zero if it is about all plugs together
	MAC    string // empty in the same case
	At     time.Time
	Title  string
	Text   string
}

// Rules returns the alert rules, in the order they were made.
func (s *Store) Rules(ctx context.Context) ([]alert.Rule, error) {
	rows, err := s.db.QueryContext(ctx, "SELECT id, mac, kind, limit_mw, for_seconds, enabled FROM alert_rule ORDER BY id")
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []alert.Rule
	for rows.Next() {
		var r alert.Rule
		var seconds int64
		if err := rows.Scan(&r.ID, &r.MAC, &r.Kind, &r.Milliwatts, &seconds, &r.Enabled); err != nil {
			return nil, err
		}
		r.For = time.Duration(seconds) * time.Second
		out = append(out, r)
	}
	return out, rows.Err()
}

// SaveRule adds a rule. If r has an ID, it replaces that rule, but gets a new ID,
// as earlier alerts were about something else.
func (s *Store) SaveRule(ctx context.Context, r alert.Rule) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if _, err := tx.ExecContext(ctx, "DELETE FROM alert_rule WHERE id = ?", r.ID); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `
		INSERT INTO alert_rule (mac, kind, limit_mw, for_seconds, enabled) VALUES (?, ?, ?, ?, ?)`,
		r.MAC, r.Kind, r.Milliwatts, int64(r.For/time.Second), r.Enabled); err != nil {
		return err
	}
	return tx.Commit()
}

// EnableRule switches a rule on or off.
func (s *Store) EnableRule(ctx context.Context, id int64, on bool) error {
	_, err := s.db.ExecContext(ctx, "UPDATE alert_rule SET enabled = ? WHERE id = ?", on, id)
	return err
}

// DeleteRule deletes a rule, but not its alerts.
func (s *Store) DeleteRule(ctx context.Context, id int64) error {
	_, err := s.db.ExecContext(ctx, "DELETE FROM alert_rule WHERE id = ?", id)
	return err
}

// SaveAlert adds an alert and forgets old ones. The latest of each rule and plug
// is kept, as LastAlert needs it.
func (s *Store) SaveAlert(ctx context.Context, a Alert) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if _, err := tx.ExecContext(ctx, `
		INSERT INTO alert (rule_id, mac, at, title, text, seen) VALUES (?, ?, ?, ?, ?, 0)`,
		a.RuleID, a.MAC, a.At.Unix(), a.Title, a.Text); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `
		DELETE FROM alert WHERE id NOT IN (SELECT id FROM alert ORDER BY id DESC LIMIT ?)
			AND (id NOT IN (SELECT max(id) FROM alert GROUP BY rule_id, mac)
				OR rule_id != 0 AND rule_id NOT IN (SELECT id FROM alert_rule))`, keepAlerts); err != nil {
		return err
	}
	return tx.Commit()
}

// Alerts returns the latest alerts, newest first.
func (s *Store) Alerts(ctx context.Context) ([]Alert, error) {
	rows, err := s.db.QueryContext(ctx, "SELECT id, rule_id, mac, at, title, text FROM alert ORDER BY id DESC LIMIT ?", keepAlerts)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []Alert
	for rows.Next() {
		var a Alert
		var at int64
		if err := rows.Scan(&a.ID, &a.RuleID, &a.MAC, &at, &a.Title, &a.Text); err != nil {
			return nil, err
		}
		a.At = time.Unix(at, 0)
		out = append(out, a)
	}
	return out, rows.Err()
}

// LastAlert returns when a rule last alerted about a plug, or zero.
func (s *Store) LastAlert(ctx context.Context, rule int64, mac string) (time.Time, error) {
	var at sql.NullInt64
	err := s.db.QueryRowContext(ctx, "SELECT max(at) FROM alert WHERE rule_id = ? AND mac = ?", rule, mac).Scan(&at)
	return timeOrZero(at.Int64), err
}

// LastReading returns the latest minute saved for a plug, or zero.
func (s *Store) LastReading(ctx context.Context, mac string) (time.Time, error) {
	var minute sql.NullInt64
	err := s.db.QueryRowContext(ctx, `
		SELECT max(minute) FROM reading WHERE device_id = (SELECT id FROM device WHERE mac = ?)`, mac).Scan(&minute)
	return timeOrZero(minute.Int64), err
}

// AlertState sums up the alerts.
type AlertState struct {
	Newest  int64 // ID of the latest alert, or 0
	Unseen  int
	Test    bool   // a test notification is wanted
	Problem string // with the last notification
}

// AlertState returns a summary of the alerts.
func (s *Store) AlertState(ctx context.Context) (AlertState, error) {
	var a AlertState
	err := s.db.QueryRowContext(ctx, `
		SELECT (SELECT coalesce(max(id), 0) FROM alert), (SELECT count(*) FROM alert WHERE NOT seen), test, problem
		FROM alert_state`).Scan(&a.Newest, &a.Unseen, &a.Test, &a.Problem)
	return a, err
}

// SeeAlerts marks alerts as seen, up to and including the one with the given ID.
func (s *Store) SeeAlerts(ctx context.Context, newest int64) error {
	_, err := s.db.ExecContext(ctx, "UPDATE alert SET seen = 1 WHERE NOT seen AND id <= ?", newest)
	return err
}

// RequestTestAlert asks the recorder to show a test notification.
func (s *Store) RequestTestAlert(ctx context.Context) error {
	_, err := s.db.ExecContext(ctx, "UPDATE alert_state SET test = 1")
	return err
}

// Notified records that a notification was shown, or why it was not.
func (s *Store) Notified(ctx context.Context, problem string) error {
	_, err := s.db.ExecContext(ctx, "UPDATE alert_state SET test = 0, problem = ?", problem)
	return err
}
