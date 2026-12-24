package recorder

import (
	"errors"
	"os"
	"time"
)

// ErrLocked means that another recorder is running.
var ErrLocked = errors.New("another recorder is running")

// TryLock locks the database at path for one recorder. The system releases the
// lock when the returned file is closed or the program ends, however it ends.
func TryLock(path string) (*os.File, error) {
	f, err := os.OpenFile(path+".lock", os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}
	if err := lockFile(f); err != nil {
		_ = f.Close()
		return nil, err
	}
	return f, nil
}

// Lock is TryLock with a few tries, as the app takes the lock for a moment to
// see whether a recorder is running.
func Lock(path string) (*os.File, error) {
	for try := 0; ; try++ {
		f, err := TryLock(path)
		if err == nil || !errors.Is(err, ErrLocked) || try == 5 {
			return f, err
		}
		time.Sleep(200 * time.Millisecond)
	}
}
