package backup

import (
	"bufio"
	"compress/gzip"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/kpfaulkner/tapo/internal/store"
)

// SQLite's own files beside a database, which belong to it.
var sidecars = []string{"-wal", "-shm"}

func unpacked(path string) string { return path + ".restore" + tempSuffix }

// Prepare unpacks and checks a backup, or a database that is not compressed, to
// restore as the database at path. It changes nothing until Replace is called.
func Prepare(ctx context.Context, from, path string) (store.Info, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return store.Info{}, err
	}
	if err := Discard(path); err != nil {
		return store.Info{}, err
	}
	info, err := prepare(ctx, from, unpacked(path))
	if err != nil {
		return store.Info{}, errors.Join(err, Discard(path))
	}
	return info, nil
}

func prepare(ctx context.Context, from, to string) (store.Info, error) {
	if err := unpack(ctx, from, to); err != nil {
		return store.Info{}, fmt.Errorf("read the backup: %w", err)
	}
	// The newest readings of a database that was not closed are in here.
	if err := unpack(ctx, from+"-wal", to+"-wal"); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return store.Info{}, fmt.Errorf("read the backup: %w", err)
	}
	info, err := store.Inspect(ctx, to)
	if err != nil {
		return store.Info{}, fmt.Errorf("this file can't be restored, as %w", err)
	}
	return info, nil
}

// unpack copies a file, decompressing it if needed.
func unpack(ctx context.Context, from, to string) (err error) {
	in, err := os.Open(from)
	if err != nil {
		return err
	}
	defer func() { _ = in.Close() }()
	buffered := bufio.NewReader(reader{ctx, in})
	var data io.Reader = buffered
	if magic, _ := buffered.Peek(2); string(magic) == "\x1f\x8b" {
		if data, err = gzip.NewReader(buffered); err != nil {
			return err
		}
	}
	out, err := os.OpenFile(to, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, out.Close()) }()
	if _, err := io.Copy(out, data); err != nil {
		return err
	}
	return out.Sync()
}

// Discard forgets what Prepare unpacked.
func Discard(path string) error {
	var err error
	for _, suffix := range append([]string{""}, sidecars...) {
		err = errors.Join(err, removeIfThere(unpacked(path)+suffix))
	}
	return err
}

// Replace puts what Prepare unpacked in place of the database at path, which must
// not be in use. The old one is kept, under the name that is returned. undo puts
// it back.
func Replace(path string, now time.Time) (old string, undo func() error, err error) {
	if _, err := os.Stat(unpacked(path)); err != nil {
		return "", nil, fmt.Errorf("find the unpacked backup: %w", err)
	}
	old = strings.TrimSuffix(path, filepath.Ext(path)) + "-before-restore-" + now.Format("2006-01-02-150405") + filepath.Ext(path)
	if err := move(path, old); err != nil {
		return "", nil, fmt.Errorf("set the current history aside: %w", err)
	}
	if err := move(unpacked(path), path); err != nil {
		return "", nil, errors.Join(fmt.Errorf("put the backup in place: %w", err), move(old, path))
	}
	return old, func() error {
		return errors.Join(move(path, unpacked(path)), move(old, path), Discard(path))
	}, nil
}

// move renames a database with the files that belong to it. A file that is not
// there is skipped. If one can't be moved, the others are moved back.
func move(from, to string) error {
	var done []string
	for _, suffix := range append([]string{""}, sidecars...) {
		err := os.Rename(from+suffix, to+suffix)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			for _, d := range done {
				err = errors.Join(err, os.Rename(to+d, from+d))
			}
			return err
		}
		done = append(done, suffix)
	}
	return nil
}
