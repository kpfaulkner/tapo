package version

import (
	"crypto/sha256"
	"encoding/hex"
	"io"
	"os"
)

// Build identifies exactly this program, or is empty if that fails. Unlike String,
// it differs between two builds with changes since the same commit. Call it when
// the program starts, as its file can be replaced later.
func Build() string {
	path, err := os.Executable()
	if err != nil {
		return ""
	}
	return fingerprint(path)
}

func fingerprint(path string) string {
	f, err := os.Open(path)
	if err != nil {
		return ""
	}
	defer func() { _ = f.Close() }()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return ""
	}
	return hex.EncodeToString(h.Sum(nil)[:8])
}
