package store

import (
	"path/filepath"
	"reflect"
	"testing"
	"time"
)

var (
	lamp  = Device{MAC: "02-00-00-00-00-01", Name: "Lamp", Model: "P110M"}
	start = time.Unix(1_800_000_000, 0)
)

func open(t *testing.T, path string) *Store {
	t.Helper()
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	return s
}

func save(t *testing.T, s *Store, d Device, m Minute) {
	t.Helper()
	if err := s.Save(t.Context(), d, m); err != nil {
		t.Fatal(err)
	}
}

func wantMinutes(t *testing.T, s *Store, want ...Minute) {
	t.Helper()
	got, err := s.Minutes(t.Context(), lamp.MAC, start, start.Add(time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got %+v, want %+v", got, want)
	}
}

func TestSurvivesReopening(t *testing.T) {
	// The directory does not exist yet, and # and % are special in a URI.
	path := filepath.Join(t.TempDir(), "a #1 100%", "tapo.db")
	full := Minute{Start: start, Samples: 12, PowerAvgMilliwatts: 6600, PowerMaxMilliwatts: 7000,
		VoltageAvgMillivolts: new(242900), CurrentAvgMilliamps: new(67), TodayWh: new(4), MonthWh: new(5)}
	partial := Minute{Start: start.Add(time.Minute), Samples: 1}
	s := open(t, path)
	save(t, s, lamp, full)
	save(t, s, lamp, partial)
	save(t, s, Device{MAC: "02-00-00-00-00-02"}, full)
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	wantMinutes(t, open(t, path), full, partial)
}

func TestSameMinuteIsMerged(t *testing.T) {
	s := open(t, filepath.Join(t.TempDir(), "tapo.db"))
	save(t, s, lamp, Minute{Start: start, Samples: 3, PowerAvgMilliwatts: 1000, PowerMaxMilliwatts: 5000,
		VoltageAvgMillivolts: new(240000), TodayWh: new(10), MonthWh: new(20)})
	save(t, s, lamp, Minute{Start: start, Samples: 1, PowerAvgMilliwatts: 2000, PowerMaxMilliwatts: 2000,
		VoltageAvgMillivolts: new(244000), CurrentAvgMilliamps: new(50), TodayWh: new(11)})
	wantMinutes(t, s, Minute{Start: start, Samples: 4, PowerAvgMilliwatts: 1250, PowerMaxMilliwatts: 5000,
		VoltageAvgMillivolts: new(241000), CurrentAvgMilliamps: new(50), TodayWh: new(11), MonthWh: new(20)})
}

func TestRefusesNewerDatabase(t *testing.T) {
	path := filepath.Join(t.TempDir(), "tapo.db")
	if _, err := open(t, path).db.Exec("PRAGMA user_version = 99"); err != nil {
		t.Fatal(err)
	}
	if s, err := Open(path); err == nil {
		_ = s.Close()
		t.Error("want an error")
	}
}
