// Package backup makes, checks, deletes and restores copies of the database.
package backup

import (
	"cmp"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/kpfaulkner/tapo/internal/store"
)

// How many backups are kept: the newest of each of the last days that have one,
// and the first of each of the last months.
const (
	keepDays   = 7
	keepMonths = 3
)

const (
	timeLayout   = "2006-01-02-1504"
	nameEnd      = ".db.gz"
	countComment = "readings="
	tempSuffix   = ".tmp"
)

// owner is the database that backups are of. It is in their names, as several
// databases, also of other computers, can have the same folder.
type owner string

// ownerOf returns the owner for the database at path, such as "tapo-DESKTOP-1a2b".
func ownerOf(path string) owner {
	if absolute, err := filepath.Abs(path); err == nil {
		path = absolute
	}
	host, _ := os.Hostname()
	clean := func(s string) string {
		return strings.Map(func(r rune) rune {
			if r < 0x80 && (unicode.IsLetter(r) || unicode.IsDigit(r)) {
				return r
			}
			return '_'
		}, s)
	}
	base := strings.TrimSuffix(filepath.Base(path), filepath.Ext(path))
	sum := sha256.Sum256([]byte(strings.ToLower(host + "\n" + path)))
	return owner(fmt.Sprintf("%s-%s-%x", clean(base), clean(host), sum[:2]))
}

func (o owner) name(at time.Time) string { return string(o) + "-" + at.Format(timeLayout) + nameEnd }

// madeAt returns when the backup with the given name was made. ok is false if it
// is not one of this owner. Up to v0.1.0 all were named after tapo only, so those
// count as belonging to every database with that name.
func (o owner) madeAt(name string) (at time.Time, ok bool) {
	stamp, ok := strings.CutPrefix(name, string(o)+"-")
	if !ok && strings.HasPrefix(string(o), "tapo-") {
		stamp, ok = strings.CutPrefix(name, "tapo-")
	}
	if !ok {
		return time.Time{}, false
	}
	stamp, ok = strings.CutSuffix(stamp, nameEnd)
	at, err := time.Parse(timeLayout, stamp)
	return at, ok && err == nil && at.Format(timeLayout) == stamp
}

// DefaultFolder returns where backups of the database at path go unless the user
// says otherwise.
func DefaultFolder(path string) string { return filepath.Join(filepath.Dir(path), "backups") }

// Make makes a backup of db, which is at path, and then deletes the old ones that
// are no longer needed. folder is empty for the usual one. warning says why old
// ones were not deleted, if that is so.
func Make(ctx context.Context, db *store.Store, path, folder string, now time.Time) (warning string, err error) {
	if folder == "" {
		folder = DefaultFolder(path)
		if err := os.MkdirAll(folder, 0o700); err != nil {
			return "", err
		}
	} else if info, err := os.Stat(folder); err != nil || !info.IsDir() {
		// Not created, as it may be on a drive that is not connected.
		return "", fmt.Errorf("the folder %s can't be found", folder)
	}

	// The full copy is made beside the database, so that a folder that syncs only
	// gets the finished backup.
	copied := path + ".backup" + tempSuffix
	if err := removeIfThere(copied); err != nil {
		return "", err
	}
	defer func() { _ = removeIfThere(copied) }()
	if err := db.CopyTo(ctx, copied); err != nil {
		return "", fmt.Errorf("copy the database: %w", err)
	}
	info, err := store.Inspect(ctx, copied)
	if err != nil {
		return "", fmt.Errorf("check the copy: %w", err)
	}
	o := ownerOf(path)
	o.cleanUp(folder)
	name := o.name(now)
	temp := filepath.Join(folder, name+tempSuffix)
	defer func() { _ = removeIfThere(temp) }()
	if err := compress(ctx, copied, temp, info.Readings, now); err != nil {
		return "", fmt.Errorf("write the backup: %w", err)
	}
	if err := verify(ctx, temp); err != nil {
		return "", fmt.Errorf("check the backup: %w", err)
	}
	if err := os.Rename(temp, filepath.Join(folder, name)); err != nil {
		return "", err
	}
	return o.prune(folder, name, info.Readings)
}

// cleanUp deletes backups that were not finished.
func (o owner) cleanUp(folder string) {
	entries, _ := os.ReadDir(folder)
	for _, e := range entries {
		if name, ok := strings.CutSuffix(e.Name(), tempSuffix); ok {
			if _, ok := o.madeAt(name); ok {
				_ = os.Remove(filepath.Join(folder, e.Name()))
			}
		}
	}
}

// prune deletes old backups, unless one of them has more readings than the new
// one. History only grows, so that would mean that some was lost.
func (o owner) prune(folder, newest string, readings int64) (warning string, err error) {
	entries, err := os.ReadDir(folder)
	if err != nil {
		return "", err
	}
	var names []string
	for _, e := range entries {
		if _, ok := o.madeAt(e.Name()); ok && e.Type().IsRegular() {
			names = append(names, e.Name())
		}
	}
	for _, name := range names {
		if name != newest && countIn(filepath.Join(folder, name)) > readings {
			return "The new backup has fewer readings than " + name + ", so no old backups were deleted.", nil
		}
	}
	for _, name := range o.unneeded(names) {
		if name != newest {
			err = errors.Join(err, os.Remove(filepath.Join(folder, name)))
		}
	}
	if err != nil {
		return "Old backups could not be deleted: " + err.Error(), nil
	}
	return "", nil
}

// unneeded returns which of the backups to delete.
func (o owner) unneeded(names []string) []string {
	names = slices.Clone(names)
	slices.SortFunc(names, func(a, b string) int { // oldest first
		x, _ := o.madeAt(a)
		y, _ := o.madeAt(b)
		return cmp.Or(x.Compare(y), cmp.Compare(a, b))
	})
	keep := map[string]bool{}
	days, months := map[string]bool{}, map[string]string{}
	var order []string // of the months, newest first
	for _, name := range slices.Backward(names) {
		at, _ := o.madeAt(name)
		if day := at.Format(time.DateOnly); !days[day] && len(days) < keepDays {
			days[day] = true
			keep[name] = true
		}
		month := at.Format("2006-01")
		if months[month] == "" {
			order = append(order, month)
		}
		months[month] = name // in the end the first of that month
	}
	for _, month := range order[:min(keepMonths, len(order))] {
		keep[months[month]] = true
	}
	return slices.DeleteFunc(names, func(name string) bool { return keep[name] })
}

func compress(ctx context.Context, from, to string, readings int64, now time.Time) (err error) {
	in, err := os.Open(from)
	if err != nil {
		return err
	}
	defer func() { _ = in.Close() }()
	out, err := os.OpenFile(to, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, out.Close()) }()
	z := gzip.NewWriter(out)
	z.Name = "tapo.db"
	z.ModTime = now
	z.Comment = countComment + strconv.FormatInt(readings, 10)
	if _, err := io.Copy(z, reader{ctx, in}); err != nil {
		return err
	}
	if err := z.Close(); err != nil {
		return err
	}
	return out.Sync()
}

// verify reads the whole backup, which has a checksum.
func verify(ctx context.Context, path string) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer func() { _ = f.Close() }()
	z, err := gzip.NewReader(reader{ctx, f})
	if err != nil {
		return err
	}
	_, err = io.Copy(io.Discard, z)
	return err
}

// countIn returns how many readings are in a backup, or 0 if that is unknown.
func countIn(path string) int64 {
	f, err := os.Open(path)
	if err != nil {
		return 0
	}
	defer func() { _ = f.Close() }()
	z, err := gzip.NewReader(f)
	if err != nil {
		return 0
	}
	n, _ := strconv.ParseInt(strings.TrimPrefix(z.Comment, countComment), 10, 64)
	return n
}

// reader stops when ctx is done.
type reader struct {
	ctx context.Context
	r   io.Reader
}

func (r reader) Read(b []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	return r.r.Read(b)
}

func removeIfThere(path string) error {
	if err := os.Remove(path); !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return nil
}
