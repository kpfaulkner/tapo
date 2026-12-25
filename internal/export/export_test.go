package export

import (
	"encoding/csv"
	"math"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/kpfaulkner/tapo/internal/graph"
	"github.com/kpfaulkner/tapo/internal/price"
	"github.com/kpfaulkner/tapo/internal/store"
)

var zone = time.FixedZone("ACST", 9*3600+1800)

func at(day, hour, minute int) time.Time { return time.Date(2026, 12, day, hour, minute, 0, 0, zone) }

func TestExport(t *testing.T) {
	s, err := store.Open(filepath.Join(t.TempDir(), "tapo.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = s.Close() }()
	path := filepath.Join(t.TempDir(), "out.csv")
	now := at(25, 9, 0)
	export := func(kind Kind, period int) [][]string {
		t.Helper()
		n, err := ToFile(t.Context(), path, s, kind, period, now)
		if err != nil {
			t.Fatal(err)
		}
		b, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		text, ok := strings.CutPrefix(string(b), "\ufeff")
		if !ok || !strings.Contains(text, "\r\n") {
			t.Error("not as Excel wants it")
		}
		rows, err := csv.NewReader(strings.NewReader(text)).ReadAll()
		if err != nil || len(rows) != n+1 {
			t.Fatalf("%d rows for %d, error %v", len(rows), n, err)
		}
		return rows[1:]
	}
	if rows := export(Readings, 4); len(rows) != 0 {
		t.Errorf("without readings: %q", rows)
	}

	for day := 20; day < 25; day++ {
		for minute := 0; minute < 24*60; minute += 7 {
			for mac, name := range map[string]string{"a": `Zoë's "lamp", big`, "b": "=1+1"} {
				m := store.Minute{Start: at(day, 0, minute), Samples: 1, PowerAvgMilliwatts: 60_500, PowerMaxMilliwatts: 70_000,
					VoltageAvgMillivolts: new(240_100), TodayWh: new(minute), MonthWh: new(minute)}
				if err := s.Save(t.Context(), store.Device{MAC: mac, Name: name}, m); err != nil {
					t.Fatal(err)
				}
			}
		}
	}
	if rows := export(Daily, 2); rows[0][4] != "" {
		t.Errorf("a cost without prices: %q", rows[0])
	}
	l := price.List{StartsOn: "2026-01-01", Seasons: []price.Season{{StartsOn: "01-01", Weekday: price.Table{{Price: 123_456}, {Start: 420, Price: 300_001}}}}}
	if err := s.SavePrices(t.Context(), l, ""); err != nil {
		t.Fatal(err)
	}

	// Every period adds up to the Costs tab.
	for i := range graph.PeriodNames() {
		costs, err := graph.LoadCosts(t.Context(), s, graph.Period(i), now)
		if err != nil {
			t.Fatal(err)
		}
		for _, kind := range []Kind{Daily, Hourly} {
			var kWh, cost float64
			for _, r := range export(kind, i) {
				e, _ := strconv.ParseFloat(r[3], 64)
				c, _ := strconv.ParseFloat(r[4], 64)
				kWh += e
				cost += c
			}
			if math.Abs(kWh-costs.KWh) > 1e-3 || math.Abs(cost-costs.Cost) > 1e-3 {
				t.Errorf("%s, kind %d: %v kWh and $%v, want %v and %v", graph.PeriodNames()[i], kind, kWh, cost, costs.KWh, costs.Cost)
			}
		}
	}

	names := map[string]bool{}
	daily := export(Daily, 4)
	for _, r := range daily {
		names[r[1]] = true
	}
	if len(daily) != 10 || daily[0][0] != "2026-12-20" || !names[`Zoë's "lamp", big`] || !names["'=1+1"] {
		t.Errorf("%d rows, first %q, names %v", len(daily), daily[0], names)
	}
	r := export(Readings, 1)[1]
	r[2], r[3] = "", ""
	if want := "2026-12-24 00:07|2026-12-23 14:37|||60.5|70|240.1||0.007|0.007"; strings.Join(r, "|") != want {
		t.Errorf("got %q, want %q", strings.Join(r, "|"), want)
	}

	// A failed export leaves the earlier file as it was.
	before, _ := os.ReadFile(path)
	_ = s.Close()
	if _, err := ToFile(t.Context(), path, s, Daily, 1, now); err == nil {
		t.Error("no error from a closed database")
	}
	if after, _ := os.ReadFile(path); string(after) != string(before) {
		t.Error("the file changed")
	}
	if files, _ := os.ReadDir(filepath.Dir(path)); len(files) != 1 {
		t.Errorf("%d files are left", len(files))
	}
}

func TestExportSaysHowUseIsKnown(t *testing.T) {
	s, err := store.Open(filepath.Join(t.TempDir(), "tapo.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = s.Close() }()
	for hour, wh := range map[int]int{0: 0, 1: 10, 3: 70} {
		if err := s.Save(t.Context(), store.Device{MAC: "a"}, store.Minute{Start: at(24, hour, 0), Samples: 1, TodayWh: new(wh)}); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.SaveHours(t.Context(), "a", []store.Hour{{Start: at(24, 2, 0), Wh: 40, GapWh: 40, GapMinutes: 60}}); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "out.csv")
	if _, err := ToFile(t.Context(), path, s, Daily, 0, at(24, 4, 0)); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"Cost ($),Of which from plug's history (kWh),Of which estimated (kWh)", ",0.07,,0.04,0.03\r\n"} {
		if !strings.Contains(string(b), want) {
			t.Errorf("no %q in %s", want, b)
		}
	}
}
