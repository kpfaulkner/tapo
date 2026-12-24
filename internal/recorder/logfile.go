package recorder

import (
	"os"
	"sync"
)

const maxLogSize = 1 << 20

// LogFile is a log that starts again when it gets big, keeping one old file.
type LogFile struct {
	path string

	mu   sync.Mutex
	f    *os.File
	size int64
}

// OpenLog opens the log at path, adding to what is there.
func OpenLog(path string) (*LogFile, error) {
	l := &LogFile{path: path}
	return l, l.open()
}

func (l *LogFile) open() error {
	f, err := os.OpenFile(l.path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	info, err := f.Stat()
	if err != nil {
		_ = f.Close()
		return err
	}
	l.f, l.size = f, info.Size()
	return nil
}

// Write implements io.Writer.
func (l *LogFile) Write(b []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.size > 0 && l.size+int64(len(b)) > maxLogSize {
		_ = l.f.Close()
		// If this fails the same file just goes on growing.
		_ = os.Rename(l.path, l.path+".old")
		if err := l.open(); err != nil {
			return 0, err
		}
	}
	n, err := l.f.Write(b)
	l.size += int64(n)
	return n, err
}
