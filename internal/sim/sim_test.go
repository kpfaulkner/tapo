package sim

import (
	"testing"
	"testing/synctest"
	"time"
)

func TestEnergyFollowsPower(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		p := &Plug{watts: 100}
		if _, err := p.Read(t.Context()); err != nil {
			t.Fatal(err)
		}
		time.Sleep(2 * time.Hour)
		r, err := p.Read(t.Context())
		if err != nil || r.Usage.TodayWh != 200 || r.PowerWatts() != 100 {
			t.Errorf("got %+v, error %v; want 200 Wh at 100 W", r.Usage, err)
		}
	})
}

func TestHistory(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		time.Sleep(90 * time.Minute) // the clock starts at midnight UTC
		h, err := (&Plug{watts: 100}).History(t.Context(), time.Now().UTC(), 2)
		if err != nil || len(h.Days) != 2 || len(h.Days[0].Wh) != 24 || len(h.Days[1].Wh) != 2 || h.Days[1].Wh[1] != 100 {
			t.Errorf("got %+v, error %v", h, err)
		}
	})
}

func TestOfflineCycle(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		p := &Plug{cycle: 45 * time.Second, offline: 15 * time.Second}
		for _, wantOffline := range []bool{false, false, true, false} { // at 0, 15, 30 and 45s
			if _, err := p.Info(t.Context()); (err != nil) != wantOffline {
				t.Errorf("got error %v, want offline %v", err, wantOffline)
			}
			time.Sleep(15 * time.Second)
		}
	})
}
