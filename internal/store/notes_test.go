package store

import (
	"path/filepath"
	"slices"
	"testing"
	"time"
)

func TestNotes(t *testing.T) {
	s := open(t, filepath.Join(t.TempDir(), "tapo.db"))
	ctx := t.Context()
	at := time.Unix(1_800_000_000, 0)
	for _, n := range []Note{{MAC: "a", At: at.Add(time.Hour), Text: "later"}, {At: at, Text: "all plugs"}, {MAC: "b", At: at, Text: "b"}} {
		if err := s.SaveNote(ctx, n); err != nil {
			t.Fatal(err)
		}
	}
	want := []Note{{2, "", at, "all plugs"}, {3, "b", at, "b"}, {1, "a", at.Add(time.Hour), "later"}}
	check := func() {
		t.Helper()
		if got, err := s.Notes(ctx); err != nil || !slices.Equal(got, want) {
			t.Errorf("got %+v, %v, want %+v", got, err, want)
		}
	}
	check()

	want[1] = Note{3, "a", at.Add(time.Minute), "changed"}
	if err := s.SaveNote(ctx, want[1]); err != nil {
		t.Fatal(err)
	}
	check()
	if err := s.DeleteNote(ctx, 2); err != nil {
		t.Fatal(err)
	}
	want = want[1:]
	check()
}
