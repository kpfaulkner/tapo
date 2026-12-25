package store

import (
	"path/filepath"
	"testing"
)

func TestIcon(t *testing.T) {
	s := open(t, filepath.Join(t.TempDir(), "tapo.db"))
	if i, err := s.Icon(t.Context()); err != nil || !i.Shown || i.Hinted {
		t.Errorf("at first: %+v, error %v", i, err)
	}
	want := Icon{Shown: false, Hinted: true}
	if err := s.SetIcon(t.Context(), want); err != nil {
		t.Fatal(err)
	}
	if i, err := s.Icon(t.Context()); err != nil || i != want {
		t.Errorf("got %+v, error %v, want %+v", i, err, want)
	}
}

func TestPause(t *testing.T) {
	s := open(t, filepath.Join(t.TempDir(), "tapo.db"))
	ctx := t.Context()
	wantPaused := func(when string, want bool) {
		t.Helper()
		if got, err := s.Paused(ctx); err != nil || got != want {
			t.Errorf("%s: paused %t, error %v", when, got, err)
		}
	}
	wantPaused("at first", false)
	if err := s.Pause(ctx); err != nil {
		t.Fatal(err)
	}
	if stop, err := s.Beat(ctx, ""); err != nil || !stop {
		t.Errorf("the recorder is not asked to stop, error %v", err)
	}
	if err := s.EndRecorder(ctx, ""); err != nil {
		t.Fatal(err)
	}
	wantPaused("after the recorder ended", true)
	if err := s.Resume(ctx); err != nil {
		t.Fatal(err)
	}
	wantPaused("after resuming", false)
	if err := s.Pause(ctx); err != nil {
		t.Fatal(err)
	}
	if err := s.StartRecorder(ctx, ""); err != nil { // as at the next login
		t.Fatal(err)
	}
	wantPaused("after starting", false)
}
