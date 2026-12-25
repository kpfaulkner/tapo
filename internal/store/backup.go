package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"path/filepath"
	"time"
)

// Backup is how backups are made, and how the last one went. The recorder makes
// them, and the app chooses how.
type Backup struct {
	Enabled  bool   // make one every day
	Folder   string // empty for the usual one
	Requests int    // for one now, that have not been answered

	LastAt       time.Time // when the last good one was made, or zero
	Problem      string    // with the last attempt, or a warning about a good one
	FailingSince time.Time // zero if the last attempt worked
}

// Backup returns the backup settings and state.
func (s *Store) Backup(ctx context.Context) (Backup, error) {
	var b Backup
	var last, failing int64
	err := s.db.QueryRowContext(ctx, `
		SELECT enabled, folder, requested, last_at, problem, failing_since FROM backup`).Scan(
		&b.Enabled, &b.Folder, &b.Requests, &last, &b.Problem, &failing)
	b.LastAt, b.FailingSince = timeOrZero(last), timeOrZero(failing)
	return b, err
}

func timeOrZero(unix int64) time.Time {
	if unix == 0 {
		return time.Time{}
	}
	return time.Unix(unix, 0)
}

// SetBackup says whether and where to make backups.
func (s *Store) SetBackup(ctx context.Context, enabled bool, folder string) error {
	_, err := s.db.ExecContext(ctx, "UPDATE backup SET enabled = ?, folder = ?", enabled, folder)
	return err
}

// RequestBackup asks the recorder to make a backup now.
func (s *Store) RequestBackup(ctx context.Context) error {
	_, err := s.db.ExecContext(ctx, "UPDATE backup SET requested = requested + 1")
	return err
}

// answered keeps requests that were made after the backup started, as they can be
// for another folder. Its argument is how many there were then.
const answered = "requested = CASE requested WHEN ? THEN 0 ELSE requested END"

// BackupMade records a good backup. warning is empty if there is none, and
// requests is what Backup returned when it started.
func (s *Store) BackupMade(ctx context.Context, at time.Time, requests int, warning string) error {
	_, err := s.db.ExecContext(ctx, "UPDATE backup SET "+answered+", last_at = ?, problem = ?, failing_since = 0",
		requests, at.Unix(), warning)
	return err
}

// BackupFailed records why no backup could be made. requests is as for BackupMade.
func (s *Store) BackupFailed(ctx context.Context, at time.Time, requests int, problem string) error {
	_, err := s.db.ExecContext(ctx, "UPDATE backup SET "+answered+`, problem = ?,
			failing_since = CASE failing_since WHEN 0 THEN ? ELSE failing_since END`, requests, problem, at.Unix())
	return err
}

// KeepBackupState puts back the settings and state of an earlier database.
func (s *Store) KeepBackupState(ctx context.Context, b Backup) error {
	last := int64(0)
	if !b.LastAt.IsZero() {
		last = b.LastAt.Unix()
	}
	_, err := s.db.ExecContext(ctx, `
		UPDATE backup SET enabled = ?, folder = ?, requested = 0, last_at = ?, problem = '', failing_since = 0`,
		b.Enabled, b.Folder, last)
	return err
}

// CopyTo writes a complete copy of the database to a new file, also while it is
// in use.
func (s *Store) CopyTo(ctx context.Context, path string) error {
	_, err := s.db.ExecContext(ctx, "VACUUM INTO ?", path)
	return err
}

// Info is what a database holds.
type Info struct {
	Readings    int64
	First, Last time.Time // of the readings, or zero
}

// Inspect checks that the file at path is an undamaged database that Open can
// use, and says what it holds. It does not change it.
func Inspect(ctx context.Context, path string) (Info, error) {
	path, err := filepath.Abs(path)
	if err != nil {
		return Info{}, err
	}
	db, err := sql.Open("sqlite", fileURI(path, "mode=rw"))
	if err != nil {
		return Info{}, err
	}
	defer func() { _ = db.Close() }()
	var version, tables int
	if err := db.QueryRowContext(ctx, "PRAGMA user_version").Scan(&version); err != nil {
		return Info{}, fmt.Errorf("it is damaged, or not a database: %w", err)
	}
	if version > len(migrations) {
		return Info{}, errNewer(version)
	}
	err = db.QueryRowContext(ctx, `
		SELECT count(*) FROM sqlite_schema WHERE type = 'table' AND name IN ('device', 'reading')`).Scan(&tables)
	if err != nil {
		return Info{}, fmt.Errorf("it is damaged, or not a database: %w", err)
	}
	if version < 1 || tables != 2 {
		return Info{}, errors.New("it was not made by this app")
	}
	var check string
	if err := db.QueryRowContext(ctx, "PRAGMA quick_check(1)").Scan(&check); err != nil {
		return Info{}, fmt.Errorf("it is damaged: %w", err)
	}
	if check != "ok" {
		return Info{}, errors.New("it is damaged: " + check)
	}
	var info Info
	var first, last sql.NullInt64
	err = db.QueryRowContext(ctx, "SELECT count(*), min(minute), max(minute) FROM reading").Scan(&info.Readings, &first, &last)
	if err != nil {
		return Info{}, err
	}
	info.First, info.Last = timeOrZero(first.Int64), timeOrZero(last.Int64)
	return info, nil
}
