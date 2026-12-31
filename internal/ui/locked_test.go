package ui

import (
	"database/sql"
	"path/filepath"
	"testing"
	"time"

	"github.com/kpfaulkner/guie/guitest"

	"github.com/kpfaulkner/tapo/internal/price"
	"github.com/kpfaulkner/tapo/internal/recorder"
	"github.com/kpfaulkner/tapo/internal/store"
)

// lockable is a database that another program can keep locked, so that every
// change has to wait.
type lockable struct {
	*store.Store
	t     *testing.T
	other *sql.DB
}

func openLockable(t *testing.T) *lockable {
	t.Helper()
	path := filepath.Join(t.TempDir(), "tapo.db")
	db, err := store.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	other, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = other.Close() })
	other.SetMaxOpenConns(1) // a transaction belongs to a connection
	return &lockable{Store: db, t: t, other: other}
}

func (l *lockable) exec(statement string) {
	l.t.Helper()
	if _, err := l.other.Exec(statement); err != nil {
		l.t.Fatal(err)
	}
}

// whileLocked does something with the window while the database is locked, and
// checks that this does not wait for it. during looks at the window meanwhile.
func (l *lockable) whileLocked(h *guitest.Harness, do, during func()) {
	l.t.Helper()
	l.exec("BEGIN IMMEDIATE")
	h.HoldAsync(true)
	began := time.Now()
	do()
	h.Step()
	if took := time.Since(began); took > 2*time.Second { // it waits for 5 seconds
		l.t.Errorf("the window did not respond for %v", took)
	}
	during()
	l.exec("ROLLBACK")
	h.HoldAsync(false)
	h.Step()
}

func TestPricesWhileLocked(t *testing.T) {
	db := openLockable(t)
	for _, day := range []string{"2026-01-01", "2027-01-01"} {
		l := price.List{StartsOn: day, Seasons: []price.Season{{StartsOn: newYear, Weekday: price.Table{{Price: 250_000}}}}}
		if err := db.SavePrices(t.Context(), l, ""); err != nil {
			t.Fatal(err)
		}
	}
	lists := func() int {
		t.Helper()
		b, err := db.Prices(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		return len(b)
	}
	h := guitest.New(1200, 800)
	closed := 0
	showPrices(h.App, db, func() { closed++ })
	click(t, h, "Delete these prices")
	h.Step()
	db.whileLocked(h, func() { click(t, h, "Delete") }, func() {
		wantTexts(t, h, "Deleting the prices...")
	})
	wantTexts(t, h, "From 1 Jan 2026")
	if n := lists(); n != 1 {
		t.Errorf("%d lists after deleting one of two", n)
	}

	click(t, h, "0.25")
	h.TypeText("1").Step()
	db.whileLocked(h, func() { click(t, h, "Save") }, func() {
		// What is typed now would be lost.
		wantTexts(t, h, "Saving the prices...")
		if h.Frame().HasText("Save") || closed != 0 {
			t.Errorf("closed %d times, texts = %q", closed, h.Frame().Texts())
		}
	})
	if closed != 1 {
		t.Errorf("closed %d times after saving, want once", closed)
	}
	if b, err := db.Prices(t.Context()); err != nil || len(b) != 1 || b[0].Seasons[0].Weekday[0].Price == 250_000 {
		t.Errorf("saved %+v, error %v", b, err)
	}
}

// A save that fails goes back to what was typed.
func TestPricesThatCannotBeSaved(t *testing.T) {
	db := openLockable(t)
	h := guitest.New(1200, 800)
	closed := false
	showPrices(h.App, db, func() { closed = true })
	click(t, h, "0.25")
	h.TypeText("0.31").Step()
	db.exec("CREATE TRIGGER no BEFORE INSERT ON price BEGIN SELECT RAISE(ABORT, 'disk full'); END")
	click(t, h, "Save")
	h.Step()
	if !h.Frame().TextContaining("Not saved: ") || !h.Frame().TextContaining("disk full") || !h.Frame().HasText("0.31") || closed {
		t.Errorf("closed %t, texts = %q", closed, h.Frame().Texts())
	}
	db.exec("DROP TRIGGER no")

	// The bill comes last. If only that fails, the prices are there, and saving
	// again must replace them.
	db.exec("CREATE TRIGGER no BEFORE UPDATE ON bill BEGIN SELECT RAISE(ABORT, 'disk full'); END")
	click(t, h, "Save")
	h.Step()
	if !h.Frame().TextContaining("Not saved: ") || closed {
		t.Errorf("closed %t, texts = %q", closed, h.Frame().Texts())
	}
	db.exec("DROP TRIGGER no")
	click(t, h, "Save")
	h.Step()
	if b, err := db.Prices(t.Context()); err != nil || len(b) != 1 || !closed {
		t.Errorf("closed %t, saved %+v, error %v", closed, b, err)
	}
}

func TestIconSettingWhileLocked(t *testing.T) {
	db := openLockable(t)
	h := guitest.New(960, 680)
	w := NewWindow(h.App, Options{Source: db, Icon: true})
	h.SetContent(w.Widget())
	state := func() store.Icon {
		t.Helper()
		i, err := db.Icon(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		return i
	}
	const box = "Show an icon beside the clock"
	w.Show(recorder.Snapshot{Read: true, Icon: state()})
	db.whileLocked(h, func() { click(t, h, box) }, func() {
		// The recorder reports every second, with the old setting until it is saved.
		w.Show(recorder.Snapshot{Read: true, Icon: state()})
		if w.icon.checkbox.IsChecked() {
			t.Error("the choice went back while it is being saved")
		}
		click(t, h, box) // a second change could be saved before the first
		click(t, h, "OK")
		h.Step()
		if w.icon.checkbox.IsChecked() {
			t.Error("it can be changed while it is being saved")
		}
	})
	if got := state(); got != (store.Icon{}) || w.icon.checkbox.IsChecked() {
		t.Errorf("saved %+v, checked %t", got, w.icon.checkbox.IsChecked())
	}
	click(t, h, box) // possible again
	h.Step()
	if got := state(); !got.Shown || !w.icon.checkbox.IsChecked() {
		t.Errorf("switched on again: saved %+v, checked %t", got, w.icon.checkbox.IsChecked())
	}
}
