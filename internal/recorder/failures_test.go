package recorder

import (
	"context"
	"database/sql"
	"io"
	"log"
	"testing"
	"time"

	"github.com/kpfaulkner/tapo/internal/alert"
	"github.com/kpfaulkner/tapo/internal/monitor"
	"github.com/kpfaulkner/tapo/internal/plug"
	"github.com/kpfaulkner/tapo/internal/store"
)

// heater returns a recorder with a heater that has been on for some hours, after
// half an hour off, and a rule about that. shown counts the notifications. run
// changes the database directly.
func heater(t *testing.T, hours int) (r *recorder, shown *int, run func(statement string)) {
	t.Helper()
	db, path := openDB(t)
	now := time.Now().Truncate(time.Minute)
	for i := hours*60 + 30; i > 0; i-- {
		m := store.Minute{Start: now.Add(-time.Duration(i) * time.Minute), Samples: 1}
		if i <= hours*60 {
			m.PowerAvgMilliwatts = 900_000
		}
		if err := db.Save(t.Context(), store.Device{MAC: "h", Name: "Heater"}, m); err != nil {
			t.Fatal(err)
		}
	}
	if err := db.SaveRule(t.Context(), alert.Rule{MAC: "h", Kind: alert.Above, Milliwatts: 500_000, For: time.Hour, Enabled: true}); err != nil {
		t.Fatal(err)
	}
	other, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = other.Close() })
	shown = new(int)
	r = newRecorder(Config{DB: db, Log: log.New(io.Discard, "", 0),
		Notify: func(string, string) error { *shown++; return nil }})
	return r, shown, func(statement string) {
		t.Helper()
		if _, err := other.Exec(statement); err != nil {
			t.Fatal(err)
		}
	}
}

func TestNewRuleAlertsStraightAway(t *testing.T) {
	for _, hours := range []int{5, 48} { // 48 is more than is read back
		r, shown, _ := heater(t, hours)
		for range 3 {
			r.alerts.check(t.Context(), time.Now())
		}
		if *shown != 1 {
			t.Errorf("on for %d hours: %d alerts, want 1", hours, *shown)
		}
		r.alerts = newAlerts(r) // as after a restart
		r.alerts.check(t.Context(), time.Now())
		if *shown != 1 {
			t.Errorf("on for %d hours: alerted again after a restart", hours)
		}
	}
}

func TestAlertThatCannotBeSavedShowsOnce(t *testing.T) {
	r, shown, run := heater(t, 5)
	run("CREATE TRIGGER broken BEFORE INSERT ON alert BEGIN SELECT RAISE(ABORT, 'the disk is full'); END")
	for range 5 {
		r.alerts.check(t.Context(), time.Now())
	}
	if *shown != 1 {
		t.Errorf("shown %d times", *shown)
	}
}

func TestBackupIsNotRepeatedIfItsStateCannotBeSaved(t *testing.T) {
	r, _, run := heater(t, 1)
	made := 0
	r.Backup = func(context.Context, string) (string, error) { made++; return "", nil }
	b := &backups{recorder: r}
	now := time.Now()
	check := func(after time.Duration) {
		b.check(t.Context(), now.Add(after))
		b.running.Wait()
	}
	run("CREATE TRIGGER broken BEFORE UPDATE ON backup BEGIN SELECT RAISE(ABORT, 'the disk is full'); END")
	for i := range 300 {
		check(time.Duration(i) * time.Second)
	}
	if made != 1 {
		t.Fatalf("made %d backups", made)
	}
	run("DROP TRIGGER broken")
	check(10 * time.Minute)
	if s, err := r.DB.Backup(t.Context()); err != nil || s.LastAt.Unix() != now.Unix() || made != 1 {
		t.Errorf("state %+v, error %v, made %d", s, err, made)
	}
}

func TestBackupRequestedDuringAnother(t *testing.T) {
	r, _, _ := heater(t, 1)
	var folders []string
	r.Backup = func(_ context.Context, folder string) (string, error) {
		if folders = append(folders, folder); len(folders) == 1 {
			if err := r.DB.SetBackup(t.Context(), true, "new"); err != nil {
				t.Error(err)
			}
			if err := r.DB.RequestBackup(t.Context()); err != nil {
				t.Error(err)
			}
		}
		return "", nil
	}
	b := &backups{recorder: r}
	for range 4 {
		b.check(t.Context(), time.Now())
		b.running.Wait()
	}
	if len(folders) != 2 || folders[1] != "new" {
		t.Errorf("backups went to %q", folders)
	}
}

// A plug with a given address that has not answered since the start is missing too.
func TestReachOfFixedPlug(t *testing.T) {
	r, shown, _ := heater(t, 0)
	if err := r.DB.SaveRule(t.Context(), alert.Rule{MAC: "h", Kind: alert.Unreachable, For: time.Minute, Enabled: true}); err != nil {
		t.Fatal(err)
	}
	r.Fixed = []monitor.Target{{Addr: "1", Device: deadPlug{}, Info: plug.Info{MAC: "h", Name: "Heater"}}}
	r.Interval = time.Hour
	r.start(t.Context(), "1", r.Fixed[0])
	eventually(t, "the first poll", func() bool {
		live, err := r.DB.Live(t.Context())
		return err == nil && len(live) == 1 && live[0].Device.MAC == "h"
	})
	now := time.Now()
	for i := range 1200 {
		r.alerts.check(t.Context(), now.Add(time.Duration(i)*time.Second))
	}
	if *shown != 1 {
		t.Errorf("%d alerts, want 1", *shown)
	}
}

type deadPlug struct{}

func (deadPlug) Info(context.Context) (plug.Info, error) {
	return plug.Info{}, context.DeadlineExceeded
}
func (deadPlug) Read(context.Context) (plug.Reading, error) {
	return plug.Reading{}, context.DeadlineExceeded
}
