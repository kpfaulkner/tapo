package ui

import (
	"context"
	"errors"
	"os"
	"path/filepath"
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
	show := func() { w.Show(recorder.Snapshot{Backup: state()}) }
	click(t, h, "Data")
	wantTexts(t, h, "No backup yet.", folder, "Back up every day")

	click(t, h, "Back up now")
	wantTexts(t, h, "Backing up...")
	if !state().Requested {
		t.Error("no backup was asked for")
	}
	at := time.Date(2026, 12, 25, 9, 30, 0, 0, time.Local)
	if err := db.BackupMade(t.Context(), at, ""); err != nil {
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
	if err := db.BackupFailed(t.Context(), at, "the disk is full"); err != nil {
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
