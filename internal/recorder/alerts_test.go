package recorder

import (
	"errors"
	"io"
	"log"
	"slices"
	"testing"
	"time"

	"github.com/kpfaulkner/tapo/internal/alert"
	"github.com/kpfaulkner/tapo/internal/store"
)

// TestAlertsLikeTheTrial records a washing machine and a fridge for a day, with
// restarts, and compares the alerts with trying the rules afterwards.
func TestAlertsLikeTheTrial(t *testing.T) {
	db, _ := openDB(t)
	ctx := t.Context()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	rules := []alert.Rule{
		{MAC: "washer", Kind: alert.Finished, Milliwatts: 10_000, For: 5 * time.Minute, Enabled: true},
		{MAC: "fridge", Kind: alert.Below, Milliwatts: 10_000, For: 2 * time.Hour, Enabled: true},
		{MAC: "fridge", Kind: alert.Below, Milliwatts: 10_000, For: time.Hour}, // off
	}
	for _, r := range rules {
		must(db.SaveRule(ctx, r))
	}
	var shown []string
	notifyErr := errors.New("Windows refused it")
	restart := func() *recorder {
		return newRecorder(Config{DB: db, Log: log.New(io.Discard, "", 0), Notify: func(title, text string) error {
			shown = append(shown, title+": "+text)
			return notifyErr
		}})
	}
	r := restart()
	start := time.Date(2026, 12, 24, 0, 0, 0, 0, time.Local)
	readings := map[string][]alert.Reading{}
	for i := range 24 * 60 {
		// Two runs with a pause, and a fridge that stops at 15:00.
		washer, fridge := 1, 2
		if h := i % 720; h >= 60 && h < 90 || h >= 93 && h < 130 {
			washer = 400
		}
		if i%60 < 20 && i < 15*60 {
			fridge = 90
		}
		at := start.Add(time.Duration(i) * time.Minute)
		for mac, watts := range map[string]int{"washer": washer, "fridge": fridge} {
			must(r.alerts.Save(ctx, store.Device{MAC: mac, Name: "My " + mac}, store.Minute{Start: at, Samples: 12, PowerAvgMilliwatts: watts * 1000}))
			readings[mac] = append(readings[mac], alert.Reading{Start: at, Milliwatts: watts * 1000})
		}
		if i%100 == 99 || i == 134 || i == 16*60+19 {
			r = restart() // just when a minute was saved, which is not checked yet
		}
		r.alerts.check(ctx, at.Add(time.Minute))
	}

	alerts, err := db.Alerts(ctx)
	must(err)
	var got, want []string
	for _, a := range alerts {
		got = append(got, a.At.Format("15:04 ")+a.Title+": "+a.Text)
	}
	for _, rule := range rules[:2] {
		for _, e := range alert.Try(rule, readings[rule.MAC]).Events {
			want = append(want, e.At.Format("15:04 ")+"My "+rule.MAC+": "+rule.Text(e))
		}
	}
	slices.Sort(got)
	slices.Sort(want)
	if len(want) != 3 || !slices.Equal(got, want) {
		t.Errorf("got  %q\nwant %q", got, want)
	}
	if len(shown) != 3 {
		t.Errorf("shown: %q", shown)
	}
	if s, err := db.AlertState(ctx); err != nil || s.Problem != "No notifications: Windows refused it" || s.Unseen != 3 {
		t.Errorf("got %+v, error %v", s, err)
	}
	notifyErr = nil
	must(db.RequestTestAlert(ctx))
	r.alerts.check(ctx, start)
	if s, err := db.AlertState(ctx); err != nil || s.Problem != "" || s.Test || len(shown) != 4 {
		t.Errorf("after a test: %+v, error %v, shown %q", s, err, shown)
	}
}

// An alert says which plug it is about, also if another has the same name.
func TestAlertTitleOfPlugsWithTheSameName(t *testing.T) {
	db, _ := openDB(t)
	for _, mac := range []string{"a", "b"} {
		if err := db.Save(t.Context(), store.Device{MAC: mac, Name: "Heater"}, store.Minute{Start: time.Now(), Samples: 1}); err != nil {
			t.Fatal(err)
		}
	}
	var shown string
	r := newRecorder(Config{DB: db, Log: log.New(io.Discard, "", 0), Notify: func(title, _ string) error {
		shown = title
		return nil
	}})
	if err := r.alerts.raise(t.Context(), alert.Rule{ID: 1}, "b", time.Now(), "It is off."); err != nil {
		t.Fatal(err)
	}
	if shown != "Heater (b)" {
		t.Errorf("shown as %q, want Heater (b)", shown)
	}
}

func TestAlertsAboutMissingPlugs(t *testing.T) {
	db, _ := openDB(t)
	ctx := t.Context()
	now := time.Now().Truncate(time.Second)
	for _, mac := range []string{"a", "b"} {
		if err := db.Save(ctx, store.Device{MAC: mac, Name: "Plug " + mac}, store.Minute{Start: now, Samples: 1}); err != nil {
			t.Fatal(err)
		}
	}
	if err := db.SaveRule(ctx, alert.Rule{Kind: alert.Unreachable, For: 5 * time.Minute, Enabled: true}); err != nil {
		t.Fatal(err)
	}
	var r *recorder
	run := func(minutes int) {
		for range minutes * 6 {
			now = now.Add(10 * time.Second)
			r.alerts.check(ctx, now)
		}
	}
	titles := func() (out []string) {
		alerts, err := db.Alerts(ctx)
		if err != nil {
			t.Fatal(err)
		}
		for _, a := range alerts {
			out = append(out, a.Title)
		}
		return out
	}
	restart := func() { r = newRecorder(Config{DB: db, Log: log.New(io.Discard, "", 0)}) }
	restart()
	r.alerts.answered("a", true) // b is never found
	run(8)
	if got := titles(); !slices.Equal(got, []string{"Plug b"}) {
		t.Errorf("got %q", got)
	}
	restart()
	r.alerts.answered("a", true)
	run(8)
	if got := titles(); len(got) != 1 {
		t.Errorf("again after a restart: %q", got)
	}
	r.alerts.answered("a", false)
	run(8)
	restart()
	run(8)
	if got := titles(); !slices.Equal(got, []string{"All plugs", "Plug b"}) {
		t.Errorf("without any plug: %q", got)
	}
}
