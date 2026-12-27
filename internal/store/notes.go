package store

import (
	"context"
	"time"
)

// Note is what the user wrote about a time in the graphs.
type Note struct {
	ID   int64
	MAC  string // of the plug, or empty for all plugs
	At   time.Time
	Text string
}

// Notes returns every note, oldest first. They are written by hand, so there are
// never many.
func (s *Store) Notes(ctx context.Context) ([]Note, error) {
	rows, err := s.db.QueryContext(ctx, "SELECT id, mac, at, text FROM note ORDER BY at, id")
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []Note
	for rows.Next() {
		var n Note
		var at int64
		if err := rows.Scan(&n.ID, &n.MAC, &at, &n.Text); err != nil {
			return nil, err
		}
		n.At = time.Unix(at, 0)
		out = append(out, n)
	}
	return out, rows.Err()
}

// SaveNote adds a note, or changes the one with n's ID if it has one.
func (s *Store) SaveNote(ctx context.Context, n Note) error {
	if n.ID == 0 {
		_, err := s.db.ExecContext(ctx, "INSERT INTO note (mac, at, text) VALUES (?, ?, ?)", n.MAC, n.At.Unix(), n.Text)
		return err
	}
	_, err := s.db.ExecContext(ctx, "UPDATE note SET mac = ?, at = ?, text = ? WHERE id = ?", n.MAC, n.At.Unix(), n.Text, n.ID)
	return err
}

// DeleteNote deletes a note.
func (s *Store) DeleteNote(ctx context.Context, id int64) error {
	_, err := s.db.ExecContext(ctx, "DELETE FROM note WHERE id = ?", id)
	return err
}
