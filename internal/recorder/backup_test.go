package recorder

import (
	"context"
	"errors"
	"io"
	"log"
	"testing"
	"time"

	"github.com/kpfaulkner/tapo/internal/store"
)

func TestBackupSchedule(t *testing.T) {
	db, _ := openDB(t)
	ctx := t.Context()
	var folders []string
	var result error
	b := &backups{recorder: &recorder{Config: Config{DB: db, Log: log.New(io.Discard, "", 0),
		Backup: func(_ context.Context, folder string) (string, error) {
			folders = append(folders, folder)
			return "", result
		}}}}
	now := time.Now().Truncate(time.Second)
	check := func(name string, at time.Duration, want bool) {
		t.Helper()
		before := len(folders)
		b.check(ctx, now.Add(at))
		b.running.Wait()
		if made := len(folders) > before; made != want {
			t.Errorf("%s: made one: %t, want %t", name, made, want)
		}
	}
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	check("nothing recorded yet", 0, false)
	must(db.Save(ctx, store.Device{MAC: "a"}, store.Minute{Start: now, Samples: 1}))
	check("first", 0, true)
	check("soon after", time.Hour, false)
	check("a day later", 24*time.Hour, true)
	must(db.RequestBackup(ctx))
	check("asked for", 25*time.Hour, true)
	check("only once", 25*time.Hour+time.Second, false)
	must(db.SetBackup(ctx, false, "x"))
	check("switched off", 90*time.Hour, false)
	must(db.RequestBackup(ctx))
	check("asked for while switched off", 90*time.Hour, true)
	if last := folders[len(folders)-1]; last != "x" {
		t.Errorf("made in %q", last)
	}
	check("clock set back", 0, false)

	must(db.SetBackup(ctx, true, ""))
	result = errors.New("disk is full")
	check("fails", 200*time.Hour, true)
	check("not at once again", 200*time.Hour+time.Minute, false)
	check("an hour later", 201*time.Hour, true)
	s, err := db.Backup(ctx)
	must(err)
	if s.Problem != "disk is full" || !s.FailingSince.Equal(now.Add(200*time.Hour)) || !s.LastAt.Equal(now.Add(90*time.Hour)) {
		t.Errorf("got %+v", s)
	}
	if m := backupMessage(s, now.Add(201*time.Hour)); m != "" {
		t.Errorf("message too soon: %q", m)
	}
	if backupMessage(s, now.Add((90+7*24)*time.Hour)) == "" {
		t.Error("no message after 7 days")
	}
	result = nil
	check("works again", 202*time.Hour, true)
	if s, err = db.Backup(ctx); err != nil || s.Problem != "" || !s.FailingSince.IsZero() {
		t.Errorf("got %+v, error %v", s, err)
	}
}
