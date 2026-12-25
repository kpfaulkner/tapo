package version

import (
	"os"
	"path/filepath"
	"testing"
)

func TestFingerprint(t *testing.T) {
	file := func(contents string) string {
		path := filepath.Join(t.TempDir(), "tapo")
		if err := os.WriteFile(path, []byte(contents), 0o600); err != nil {
			t.Fatal(err)
		}
		return fingerprint(path)
	}
	if a := file("a"); len(a) != 16 || a != file("a") || a == file("b") {
		t.Errorf("got %q for a, %q for b", a, file("b"))
	}
	if got := fingerprint(filepath.Join(t.TempDir(), "none")); got != "" {
		t.Errorf("without a file: %q", got)
	}
	if Build() == "" {
		t.Error("this program has no fingerprint")
	}
}
