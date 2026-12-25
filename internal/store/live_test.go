package store

import (
	"database/sql"
	"path/filepath"
	"reflect"
	"testing"
	"time"
)

func TestUpgradeKeepsHistory(t *testing.T) {
	path := filepath.Join(t.TempDir(), "tapo.db")
	old, err := sql.Open("sqlite", dsn(path))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := old.Exec(migrations[0] + `
		PRAGMA user_version = 1;
		INSERT INTO device VALUES (1, '` + lamp.MAC + `', 'Lamp', 'P110M');
		INSERT INTO reading VALUES (1, 1800000000, 12, 6600, 7000, NULL, NULL, 4, 5);`); err != nil {
		t.Fatal(err)
	}
	_ = old.Close()

	s := open(t, path)
	wantMinutes(t, s, Minute{Start: start, Samples: 12, PowerAvgMilliwatts: 6600, PowerMaxMilliwatts: 7000,
		TodayWh: new(4), MonthWh: new(5)})
	if newest, err := s.Newest(t.Context()); err != nil || !newest.Equal(start) {
		t.Errorf("newest %v, error %v", newest, err)
	}
	if err := s.StartRecorder(t.Context(), ""); err != nil {
		t.Error(err)
	}
}

func TestLive(t *testing.T) {
	s := open(t, filepath.Join(t.TempDir(), "tapo.db"))
	first := Live{Address: "1", PolledAt: start, Problem: "unreachable"}
	full := Live{Address: "1", Device: lamp, PolledAt: start.Add(time.Second), On: true, PowerMilliwatts: 6600,
		VoltageMillivolts: new(240000), CurrentMilliamps: new(60), TodayWh: new(4), MonthWh: new(5)}
	other := Live{Address: "2", PolledAt: start}
	for _, l := range []Live{first, full, other} {
		if err := s.SaveLive(t.Context(), l); err != nil {
			t.Fatal(err)
		}
	}
	if got, err := s.Live(t.Context()); err != nil || !reflect.DeepEqual(got, []Live{full, other}) {
		t.Errorf("got %+v, error %v", got, err)
	}
	if err := s.RemoveLive(t.Context(), "1"); err != nil {
		t.Fatal(err)
	}
	if got, _ := s.Live(t.Context()); !reflect.DeepEqual(got, []Live{other}) {
		t.Errorf("after removing: %+v", got)
	}
}

func TestRecorderState(t *testing.T) {
	ctx := t.Context()
	s := open(t, filepath.Join(t.TempDir(), "tapo.db"))
	if newest, err := s.Newest(ctx); err != nil || !newest.IsZero() {
		t.Errorf("empty database: newest %v, error %v", newest, err)
	}
	// A request from before the start is forgotten.
	if err := s.RequestStop(ctx); err != nil {
		t.Fatal(err)
	}
	if err := s.StartRecorder(ctx, "b1"); err != nil {
		t.Fatal(err)
	}
	if build, err := s.RecorderBuild(ctx); build != "b1" || err != nil {
		t.Errorf("build %q, error %v", build, err)
	}
	if stop, err := s.Beat(ctx, "no plugs"); stop || err != nil {
		t.Errorf("stop %t, error %v", stop, err)
	}
	if seen, msg, err := s.Recorder(ctx); time.Since(seen) > 5*time.Second || msg != "no plugs" || err != nil {
		t.Errorf("seen %v, message %q, error %v", seen, msg, err)
	}
	if err := s.RequestStop(ctx); err != nil {
		t.Fatal(err)
	}
	if stop, err := s.Beat(ctx, ""); !stop || err != nil {
		t.Errorf("stop %t, error %v", stop, err)
	}
	if err := s.EndRecorder(ctx, ""); err != nil {
		t.Fatal(err)
	}
	if seen, _, _ := s.Recorder(ctx); time.Since(seen) < time.Hour {
		t.Errorf("seen %v after it ended", seen)
	}
}

func TestHours(t *testing.T) {
	s := open(t, filepath.Join(t.TempDir(), "tapo.db"))
	h := Hour{Start: start, Wh: 50, GapWh: 20, GapMinutes: 30}
	if err := s.SaveHours(t.Context(), lamp.MAC, []Hour{h}); err == nil {
		t.Error("saved for a plug that is not known")
	}
	save(t, s, lamp, Minute{Start: start, Samples: 1})
	next := h
	next.Start = start.Add(time.Hour)
	for range 2 { // again is fine
		if err := s.SaveHours(t.Context(), lamp.MAC, []Hour{next, h}); err != nil {
			t.Fatal(err)
		}
	}
	if got, err := s.Hours(t.Context(), lamp.MAC, start); err != nil || !reflect.DeepEqual(got, []Hour{h, next}) {
		t.Errorf("got %+v, error %v", got, err)
	}
	if got, err := s.Hours(t.Context(), lamp.MAC, next.Start); err != nil || len(got) != 1 {
		t.Errorf("later: got %+v, error %v", got, err)
	}
}

func TestGapPower(t *testing.T) {
	s := open(t, filepath.Join(t.TempDir(), "tapo.db"))
	power := []PowerAt{{At: start, Watts: 0, OK: true}, {At: start.Add(5 * time.Minute)}, {At: start.Add(10 * time.Minute), Watts: 9, OK: true}}
	if err := s.SaveGapPower(t.Context(), lamp.MAC, power); err == nil {
		t.Error("saved for a plug that is not known")
	}
	save(t, s, lamp, Minute{Start: start, Samples: 1})
	for range 2 { // again is fine
		if err := s.SaveGapPower(t.Context(), lamp.MAC, power); err != nil {
			t.Fatal(err)
		}
	}
	if got, err := s.GapPower(t.Context(), lamp.MAC, start, power[2].At); err != nil || !reflect.DeepEqual(got, power[:2]) {
		t.Errorf("got %+v, error %v", got, err)
	}
}
