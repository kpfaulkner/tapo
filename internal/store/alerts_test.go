package store

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/kpfaulkner/tapo/internal/alert"
)

func TestAlerts(t *testing.T) {
	s := open(t, filepath.Join(t.TempDir(), "tapo.db"))
	ctx := t.Context()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	want := alert.Rule{MAC: "a", Kind: alert.Finished, Milliwatts: 10_500, For: 5 * time.Minute, Enabled: true}
	must(s.SaveRule(ctx, want))
	rule := func() alert.Rule {
		t.Helper()
		rules, err := s.Rules(ctx)
		if err != nil || len(rules) != 1 {
			t.Fatalf("got %+v, error %v", rules, err)
		}
		return rules[0]
	}
	first := rule()
	if want.ID = first.ID; first != want {
		t.Errorf("got %+v, want %+v", first, want)
	}
	must(s.EnableRule(ctx, first.ID, false))
	if rule().Enabled {
		t.Error("still on")
	}
	must(s.SaveRule(ctx, first))
	second := rule()
	if second.ID == first.ID {
		t.Error("a changed rule kept its ID")
	}

	at := time.Unix(1_800_000_000, 0)
	must(s.SaveAlert(ctx, Alert{RuleID: second.ID, MAC: "a", At: at, Title: "A", Text: "kept"}))
	must(s.SaveAlert(ctx, Alert{RuleID: first.ID, MAC: "a", At: at, Title: "A", Text: "of a deleted rule"}))
	for i := range keepAlerts + 5 {
		must(s.SaveAlert(ctx, Alert{At: at.Add(time.Duration(i) * time.Minute), Title: "All plugs"}))
	}
	alerts, err := s.Alerts(ctx)
	must(err)
	if len(alerts) != keepAlerts || !alerts[0].At.After(alerts[1].At) {
		t.Errorf("%d alerts, the first at %v and %v", len(alerts), alerts[0].At, alerts[1].At)
	}
	if last, err := s.LastAlert(ctx, second.ID, "a"); err != nil || !last.Equal(at) {
		t.Errorf("the last alert of a rule was forgotten: %v, %v", last, err)
	}
	if last, err := s.LastAlert(ctx, first.ID, "a"); err != nil || !last.IsZero() {
		t.Errorf("the last alert of a deleted rule was kept: %v, %v", last, err)
	}

	must(s.RequestTestAlert(ctx))
	state, err := s.AlertState(ctx)
	must(err)
	if state.Newest != alerts[0].ID || state.Unseen != keepAlerts+1 || !state.Test {
		t.Errorf("got %+v", state)
	}
	must(s.SeeAlerts(ctx, alerts[1].ID))
	must(s.Notified(ctx, "refused"))
	if state, err = s.AlertState(ctx); err != nil || state.Unseen != 1 || state.Test || state.Problem != "refused" {
		t.Errorf("got %+v, error %v", state, err)
	}
	must(s.DeleteRule(ctx, second.ID))
	if rules, err := s.Rules(ctx); err != nil || len(rules) != 0 {
		t.Errorf("got %+v, error %v", rules, err)
	}
}
