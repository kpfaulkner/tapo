package plug

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"
	_ "time/tzdata"
)

func sydney(t *testing.T) *time.Location {
	t.Helper()
	loc, err := time.LoadLocation("Australia/Sydney")
	if err != nil {
		t.Fatal(err)
	}
	return loc
}

func TestHistoryParams(t *testing.T) {
	loc := sydney(t)
	at := func(m time.Month, d, h int) time.Time { return time.Date(2026, m, d, h, 0, 0, 0, loc) }
	for _, tt := range []struct {
		name       string
		last       time.Time
		days       int
		start, end time.Time
	}{
		{"usual", at(12, 26, 15), 8, at(12, 19, 0), at(12, 27, 0)},
		{"day of 25 hours", at(4, 5, 12), 1, at(4, 5, 1), at(4, 6, 0)},
		{"day of 23 hours", at(10, 4, 12), 1, at(10, 4, 0), at(10, 5, 0)},
	} {
		got := historyParams(tt.last, tt.days)
		if want := (energyDataParams{tt.start.Unix(), tt.end.Unix() - 1, 60}); got != want {
			t.Errorf("%s: got %+v, want %+v", tt.name, got, want)
		}
		// The plug gives a day for every 24 hours or part of that.
		if days := (got.End - got.Start + 86399) / 86400; days != int64(tt.days) {
			t.Errorf("%s: this asks for %d days", tt.name, days)
		}
	}
}

// historyWith returns what is read if the plug's clock is at the given time, and it
// used 100 Wh in hour 0, 101 in hour 1 and so on.
func historyWith(t *testing.T, start time.Time, hours int, clock string) (History, *fakeSession, error) {
	t.Helper()
	data := make([]int, hours)
	for i := range data {
		data[i] = 100 + i
	}
	reply, err := json.Marshal(map[string]any{"error_code": 0, "result": map[string]any{
		"local_time": clock, "start_timestamp": start.Unix(), "interval": 60, "data": data}})
	if err != nil {
		t.Fatal(err)
	}
	logins := 0
	s := &fakeSession{replies: map[string]string{"get_energy_data": string(reply)}}
	h, err := clientWith(s, &logins).History(context.Background(), start, 2)
	return h, s, err
}

func TestHistory(t *testing.T) {
	loc := sydney(t)
	start := time.Date(2026, 12, 25, 0, 0, 0, 0, loc)
	h, s, err := historyWith(t, start, 48, "2026-12-26 09:30:00")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(s.last, `"params":{"start_timestamp":`) {
		t.Errorf("the request has no times: %s", s.last)
	}
	if len(h.Days) != 2 || len(h.Days[0].Wh) != 24 || len(h.Days[1].Wh) != 10 {
		t.Fatalf("hours to come must be left out: %+v", h.Days)
	}
	if d := h.Days[1]; !d.Date.Equal(start.AddDate(0, 0, 1)) || d.Wh[9] != 133 {
		t.Errorf("wrong second day: %+v", d)
	}
	if !h.Clock.Equal(time.Date(2026, 12, 26, 9, 30, 0, 0, loc)) {
		t.Errorf("wrong clock: %v", h.Clock)
	}
}

func TestHistoryWhenTheClocksChange(t *testing.T) {
	loc := sydney(t)
	for _, day := range []time.Time{time.Date(2026, 4, 5, 0, 0, 0, 0, loc), time.Date(2026, 10, 4, 0, 0, 0, 0, loc)} {
		h, _, err := historyWith(t, day, 48, "2027-01-01 00:00:00")
		if err != nil {
			t.Fatal(err)
		}
		if len(h.Days) != 2 || len(h.Days[0].Wh) != 24 || h.Days[1].Wh[0] != 124 || !h.Days[1].Date.Equal(day.AddDate(0, 0, 1)) {
			t.Errorf("%s: %+v", day.Format(time.DateOnly), h.Days)
		}
	}
}

func TestHistoryRefusesWhatItCannotRead(t *testing.T) {
	logins := 0
	now := time.Now()
	if _, err := clientWith(&fakeSession{}, &logins).History(context.Background(), now, 9); err == nil || logins != 0 {
		t.Errorf("9 days: error %v after %d logins", err, logins)
	}
	if _, err := clientWith(&fakeSession{}, &logins).History(context.Background(), now, 1); !errors.Is(err, ErrRefused) {
		t.Errorf("a plug that does not know it: %v", err)
	}
	for _, reply := range []string{
		`{"error_code":0,"result":{}}`,
		`{"error_code":0,"result":{"local_time":"2026-12-26 09:30:00","start_timestamp":1,"interval":1440,"data":[1]}}`,
		`{"error_code":0,"result":{"local_time":"2026-12-26 09:30:00","interval":60,"data":[1]}}`,
		`{"error_code":0,"result":{"local_time":"","start_timestamp":1,"interval":60,"data":[1]}}`,
	} {
		s := &fakeSession{replies: map[string]string{"get_energy_data": reply}}
		if h, err := clientWith(s, &logins).History(context.Background(), now, 1); err == nil {
			t.Errorf("%s: got %+v, want an error", reply, h)
		}
	}
}
