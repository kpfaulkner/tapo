package recorder

import (
	"bytes"
	"database/sql"
	"log"
	"strings"
	"testing"
	"time"

	"github.com/kpfaulkner/tapo/internal/monitor"
	"github.com/kpfaulkner/tapo/internal/plug"
)

// The app shows that readings can't be saved, until they can be again.
func TestSaysWhenReadingsCannotBeSaved(t *testing.T) {
	for table, breaks := range map[string]string{
		"history":     "CREATE TRIGGER broken BEFORE INSERT ON reading BEGIN SELECT RAISE(ABORT, 'the disk is full'); END",
		"live values": "CREATE TRIGGER broken BEFORE INSERT ON live BEGIN SELECT RAISE(ABORT, 'the disk is full'); END",
	} {
		t.Run(table, func(t *testing.T) {
			db, path := openDB(t)
			other, err := sql.Open("sqlite", path)
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = other.Close() }()
			run := func(statement string) {
				t.Helper()
				if _, err := other.Exec(statement); err != nil {
					t.Fatal(err)
				}
			}
			var logged bytes.Buffer
			r := newRecorder(Config{DB: db, Log: log.New(&logged, "", 0)})
			minute := time.Now().Truncate(time.Minute).Add(-time.Hour)
			poll := func() { // one a minute, so each saves the one before
				t.Helper()
				minute = minute.Add(time.Minute)
				s := monitor.Status{Addr: "1", Time: minute, Info: plug.Info{MAC: "a"}}
				s.Reading.Usage = &plug.Usage{PowerMilliwatts: 5000}
				r.save(s)
			}

			poll()
			poll()
			if m := r.message(); m != "" {
				t.Fatalf("message %q while all is well", m)
			}
			run(breaks)
			for range 3 {
				poll()
				if m := r.message(); !strings.HasPrefix(m, "Recording problem: ") || !strings.Contains(m, "the disk is full") {
					t.Fatalf("message %q", m)
				}
			}
			if n := strings.Count(logged.String(), "Recording problem"); n != 1 {
				t.Errorf("logged %d times, want once:\n%s", n, &logged)
			}
			run("DROP TRIGGER broken")
			poll()
			poll()
			if m := r.message(); m != "" {
				t.Errorf("message %q after it works again", m)
			}
			saved, err := db.Minutes(t.Context(), "a", minute.Add(-time.Hour), minute.Add(time.Hour))
			if err != nil || len(saved) == 0 || !saved[len(saved)-1].Start.Equal(minute.Add(-time.Minute)) {
				t.Errorf("saved %+v, error %v, want the minute before the last", saved, err)
			}
		})
	}
}
