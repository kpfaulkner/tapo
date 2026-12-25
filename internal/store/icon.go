package store

import "context"

// Icon is about the icon beside the clock.
type Icon struct {
	Shown  bool // as the user chose
	Hinted bool // the user knows how to keep it in view
}

// Icon returns the settings of the icon beside the clock.
func (s *Store) Icon(ctx context.Context) (Icon, error) {
	var i Icon
	err := s.db.QueryRowContext(ctx, "SELECT shown, hinted FROM icon").Scan(&i.Shown, &i.Hinted)
	return i, err
}

// SetIcon changes the settings of the icon beside the clock.
func (s *Store) SetIcon(ctx context.Context, i Icon) error {
	_, err := s.db.ExecContext(ctx, "UPDATE icon SET shown = ?, hinted = ?", i.Shown, i.Hinted)
	return err
}

// Pause asks the recorder to finish, and the app not to start it again until
// Resume or the next StartRecorder.
func (s *Store) Pause(ctx context.Context) error {
	_, err := s.db.ExecContext(ctx, "UPDATE recorder SET stop = 1, paused = 1")
	return err
}

// Resume lets the app start the recorder again.
func (s *Store) Resume(ctx context.Context) error {
	_, err := s.db.ExecContext(ctx, "UPDATE recorder SET paused = 0")
	return err
}

// Paused reports whether the user has stopped the recorder with Pause.
func (s *Store) Paused(ctx context.Context) (paused bool, err error) {
	err = s.db.QueryRowContext(ctx, "SELECT paused FROM recorder").Scan(&paused)
	return paused, err
}
