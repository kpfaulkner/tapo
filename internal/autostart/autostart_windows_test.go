package autostart

import (
	"slices"
	"testing"
)

func TestSetGetRemove(t *testing.T) {
	const name = "tapo-test-only"
	t.Cleanup(func() { _ = Remove(name) })
	want := []string{`C:\no such dir\tapo.exe`, "-record", "-db", `C:\a "b"\t.db`}
	if err := Set(name, want); err != nil {
		t.Fatal(err)
	}
	if got, err := Get(name); err != nil || !slices.Equal(got, want) {
		t.Errorf("got %q, error %v", got, err)
	}
	for range 2 { // removing nothing is fine
		if err := Remove(name); err != nil {
			t.Error(err)
		}
	}
	if got, err := Get(name); err != nil || got != nil {
		t.Errorf("after removing: %q, error %v", got, err)
	}
}
