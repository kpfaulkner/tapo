package ui

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/kpfaulkner/guie/guitest"
	"github.com/kpfaulkner/guie/render"

	"github.com/kpfaulkner/tapo/internal/recorder"
	"github.com/kpfaulkner/tapo/internal/store"
)

func TestDataTab(t *testing.T) {
	db, err := store.Open(filepath.Join(t.TempDir(), "tapo.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	folder := t.TempDir()
	if err := os.WriteFile(filepath.Join(folder, "tapo-2026-12-24-0930.db.gz"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	var events []string
	var prepareErr error
	h := guitest.New(1100, 760)
	w := NewWindow(h.App, Options{Source: db, Restorer: &Restorer{
		Folder: folder,
		Prepare: func(_ context.Context, path string) (store.Info, error) {
			events = append(events, "prepare "+filepath.Base(path))
			return store.Info{Readings: 5, First: time.Date(2026, 3, 1, 9, 0, 0, 0, time.Local),
				Last: time.Date(2026, 12, 24, 9, 0, 0, 0, time.Local)}, prepareErr
		},
		Restore: func() { events = append(events, "restore") },
		Discard: func() { events = append(events, "discard") },
	}})
	h.SetContent(w.Widget())
	state := func() store.Backup {
		t.Helper()
		b, err := db.Backup(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
	show := func() { w.Show(recorder.Snapshot{Read: true, Backup: state()}) }
	click(t, h, "Data")
	wantTexts(t, h, "No backup yet.", folder, "Back up every day")

	click(t, h, "Back up now")
	wantTexts(t, h, "Backing up...")
	if state().Requests == 0 {
		t.Error("no backup was asked for")
	}
	at := time.Date(2026, 12, 25, 9, 30, 0, 0, time.Local)
	if err := db.BackupMade(t.Context(), at, state().Requests, ""); err != nil {
		t.Fatal(err)
	}
	show()
	wantTexts(t, h, "Last backup: Fri 25 Dec 2026 09:30")

	click(t, h, "Back up every day")
	h.Step()
	show()
	if state().Enabled || w.data.daily.IsChecked() {
		t.Error("still on")
	}
	click(t, h, "Back up every day")
	h.Step()
	if !state().Enabled {
		t.Error("still off")
	}
	if err := db.BackupFailed(t.Context(), at, 0, "the disk is full"); err != nil {
		t.Fatal(err)
	}
	show()
	wantTexts(t, h, "The last backup failed: the disk is full")

	restore := func(answer string) {
		t.Helper()
		events = nil
		click(t, h, "Restore...")
		click(t, h, "tapo-2026-12-24-0930.db.gz")
		h.Step()
		h.TypeKey(render.KeyEnter)
		h.Step()
		if answer != "" {
			wantTexts(t, h, "It has readings from 1 Mar 2026 to 24 Dec 2026, and replaces all history and prices.")
			click(t, h, answer)
			h.Step()
		}
	}
	restore("Cancel")
	if len(events) != 2 || events[0] != "prepare tapo-2026-12-24-0930.db.gz" || events[1] != "discard" {
		t.Errorf("cancelled: %q", events)
	}
	restore("Replace my history")
	if len(events) != 2 || events[1] != "restore" {
		t.Errorf("confirmed: %q", events)
	}
	prepareErr = errors.New("this file can't be restored")
	restore("")
	wantTexts(t, h, "this file can't be restored")
	if len(events) != 1 {
		t.Errorf("after an error: %q", events)
	}
}

// The file goes where the user says, and holds what was recorded.
func TestExport(t *testing.T) {
	db, err := store.Open(filepath.Join(t.TempDir(), "tapo.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	h := guitest.New(1100, 760)
	h.SetContent(NewWindow(h.App, Options{Source: db}).Widget())
	click(t, h, "Data")
	folder := t.TempDir()
	export := func(name string) string {
		t.Helper()
		click(t, h, "Export...")
		wantTexts(t, h, "Export to CSV")
		h.TypeText(filepath.Join(folder, name)).Step() // replaces the suggested name
		h.TypeKey(render.KeyEnter)
		waitWhile(t, h, "Exporting...")
		b, err := os.ReadFile(filepath.Join(folder, name+".csv")) // the ending is added
		if err != nil {
			t.Fatalf("%v; texts = %q", err, h.Frame().Texts())
		}
		return string(b)
	}

	if text := export("empty"); strings.Count(text, "\n") != 1 {
		t.Errorf("without readings: %q, want only headings", text)
	}
	wantTexts(t, h, "There was nothing recorded in that period, so the file only has headings.")

	start := time.Now().Truncate(time.Minute).Add(-time.Minute)
	if err := db.Save(t.Context(), store.Device{MAC: "a", Name: "Lamp"}, store.Minute{Start: start, Samples: 1, PowerAvgMilliwatts: 5000, TodayWh: new(7), MonthWh: new(8)}); err != nil {
		t.Fatal(err)
	}
	if text := export("lamp"); strings.Count(text, "\n") != 2 || !strings.Contains(text, "Lamp") {
		t.Errorf("exported %q", text)
	}
	wantTexts(t, h, "Exported 1 rows to "+filepath.Join(folder, "lamp.csv"))

	click(t, h, "Export...")
	click(t, h, "Cancel")
	h.Step()
	if files, err := os.ReadDir(folder); err != nil || len(files) != 2 {
		t.Errorf("after cancelling: files %v, error %v", files, err)
	}

	// A folder that isn't there can't be written to.
	click(t, h, "Export...")
	h.TypeText(filepath.Join(folder, "missing", "x")).Step()
	h.TypeKey(render.KeyEnter)
	h.Step()
	if _, err := os.Stat(filepath.Join(folder, "missing")); err == nil {
		t.Error("made a folder")
	}
}

// waitWhile waits until text is no longer drawn.
func waitWhile(t *testing.T, h *guitest.Harness, text string) {
	t.Helper()
	for deadline := time.Now().Add(10 * time.Second); h.Step().HasText(text); time.Sleep(5 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("%q is still shown", text)
		}
	}
}

func TestChooseBackupFolder(t *testing.T) {
	db, err := store.Open(filepath.Join(t.TempDir(), "tapo.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	usual, other := t.TempDir(), t.TempDir()
	h := guitest.New(1100, 760)
	h.SetContent(NewWindow(h.App, Options{Source: db, Restorer: &Restorer{Folder: usual}}).Widget())
	click(t, h, "Data")
	for _, c := range []struct{ choose, want string }{{other, other}, {usual, ""}} { // the usual one has no name
		click(t, h, "Change folder...")
		wantTexts(t, h, "Choose where to keep backups")
		field := false
		for _, op := range h.Frame().OpsOfKind(guitest.OpDrawText) {
			if op.Text == "Folder:" {
				h.Click(op.A.X+120, op.A.Y+3)
				field = true
				break
			}
		}
		if !field {
			t.Fatalf("no field; texts = %q", h.Frame().Texts())
		}
		h.TypeText(c.choose).Step()
		click(t, h, "Select")
		h.Step()
		wantTexts(t, h, c.choose, "Backing up...") // which shows whether it works
		if b, err := db.Backup(t.Context()); err != nil || b.Folder != c.want || b.Requests != 1 || !b.Enabled {
			t.Errorf("chose %q: %+v, error %v", c.choose, b, err)
		}
		if err := db.BackupMade(t.Context(), time.Now(), 1, ""); err != nil {
			t.Fatal(err)
		}
	}
}

func TestDatabaseThatCannotBeOpened(t *testing.T) {
	folder := t.TempDir()
	if err := os.WriteFile(filepath.Join(folder, "tapo-2026-12-24-0930.db.gz"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	restored := false
	prepareErr := errors.New("this file can't be restored")
	h := guitest.New(1100, 760)
	h.SetContent(NewFailure(h.App, "file is not a database", &Restorer{
		Folder:  folder,
		Prepare: func(context.Context, string) (store.Info, error) { return store.Info{}, prepareErr },
		Restore: func() { restored = true },
	}))
	wantTexts(t, h, "Could not open the history", "file is not a database")
	choose := func() {
		t.Helper()
		click(t, h, "Restore a backup...")
		click(t, h, "tapo-2026-12-24-0930.db.gz")
		h.Step()
		h.TypeKey(render.KeyEnter)
		h.Step()
	}
	choose()
	wantTexts(t, h, "this file can't be restored")
	prepareErr = nil
	choose()
	wantTexts(t, h, "It replaces all history and prices, but has no readings.")
	if restored {
		t.Error("restored before it was confirmed")
	}
	click(t, h, "Replace my history")
	h.Step()
	if !restored {
		t.Error("not restored")
	}
}

func TestExportResult(t *testing.T) {
	for want, got := range map[string]string{
		"Exported 5 rows to x.csv":    exportResult("x.csv", 5, nil),
		"Could not export: disk full": exportResult("x.csv", 0, errors.New("disk full")),
		"Exported 1048576 rows to x.csv. Excel can only open the first 1048576. Choose a shorter period to see them all.": exportResult("x.csv", 1_048_576, nil),
	} {
		if got != want {
			t.Errorf("got %q, want %q", got, want)
		}
	}
}
