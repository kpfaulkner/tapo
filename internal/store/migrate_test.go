package store

import (
	"database/sql"
	"fmt"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"github.com/kpfaulkner/tapo/internal/alert"
	"github.com/kpfaulkner/tapo/internal/price"
)

// saved has what an app of each version could have saved in the tables that were
// new or changed in it, as statements for the database as it was then. Add to it
// with every migration, and to the checks in TestUpgradeFromEveryVersion.
var saved = []string{
	1: `INSERT INTO device VALUES (1, '02-00-00-00-00-01', 'Lamp', 'P110M');
		INSERT INTO reading VALUES (1, 1800000000, 12, 6600, 7000, NULL, NULL, 4, 5);`,
	2: `INSERT INTO live VALUES ('1', '02-00-00-00-00-01', 'Lamp', 'P110M', 1800000000, '', 1, 6600, NULL, NULL, 4, 5);
		UPDATE recorder SET seen_at = 1800000000, message = 'hello';`,
	3: `INSERT INTO price_list VALUES (1, '2026-12-24');
		INSERT INTO price VALUES (1, 0, 0, 10), (1, 0, 300, 20), (1, 1, 0, 30);`,
	4: `INSERT INTO price_list VALUES (2, '2027-07-01');
		INSERT INTO price VALUES (2, '01-01', 0, 0, 40), (2, '04-01', 0, 0, 50);`,
	5: `UPDATE backup SET enabled = 0, folder = 'D:\', last_at = 1800000000;`,
	6: `INSERT INTO alert_rule VALUES (3, '02-00-00-00-00-01', 0, 10000, 3600, 1);
		INSERT INTO alert VALUES (7, 3, '02-00-00-00-00-01', 1800000000, 'Lamp', 'It is off.', 0);
		UPDATE alert_state SET problem = 'refused';`,
	7: `UPDATE price_list SET supply_microdollars = 900000 WHERE id = 1;
		UPDATE bill SET starts_on = '2026-11-05', months = 3;`,
	8: `UPDATE recorder SET paused = 1;
		UPDATE icon SET shown = 0, hinted = 1;`,
	9:  `INSERT INTO hour_use VALUES (1, 1800000000, 50, 20, 30);`,
	10: `UPDATE recorder SET build = 'abc';`,
	11: `INSERT INTO gap_power VALUES (1, 1800000000, 60);`,
	12: `INSERT INTO note VALUES (1, '', 1800000000, 'Holiday');`,
}

// oldDatabase makes a database as an app of an older version left it, which was
// itself upgraded at every version before.
func oldDatabase(t *testing.T, path string, version int) {
	t.Helper()
	db, err := sql.Open("sqlite", dsn(path))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	for v := 1; v <= version; v++ {
		if _, err := db.Exec(migrations[v-1] + saved[v]); err != nil {
			t.Fatalf("version %d: %v", v, err)
		}
	}
	if _, err := db.Exec(fmt.Sprintf("PRAGMA user_version = %d", version)); err != nil {
		t.Fatal(err)
	}
}

// schema returns how each table and index was made.
func schema(t *testing.T, s *Store) map[string]string {
	t.Helper()
	rows, err := s.db.Query("SELECT name, coalesce(sql, '') FROM sqlite_master")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = rows.Close() }()
	out := map[string]string{}
	for rows.Next() {
		var name, text string
		if err := rows.Scan(&name, &text); err != nil {
			t.Fatal(err)
		}
		out[name] = text
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return out
}

func TestUpgradeFromEveryVersion(t *testing.T) {
	if len(saved) != len(migrations)+1 {
		t.Fatalf("there are %d migrations: add what the last one can save, and check it", len(migrations))
	}
	fresh := schema(t, open(t, filepath.Join(t.TempDir(), "tapo.db")))
	for version := 1; version <= len(migrations); version++ {
		t.Run(fmt.Sprint(version), func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "tapo.db")
			oldDatabase(t, path, version)
			s := open(t, path)
			if want := version < len(migrations); s.Upgraded() != want {
				t.Errorf("upgraded %t, want %t", s.Upgraded(), want)
			}
			if got := schema(t, s); !reflect.DeepEqual(got, fresh) {
				t.Errorf("tables %v, want those of a new database: %v", got, fresh)
			}

			ctx := t.Context()
			// check compares with what was saved since a version, or else what is in a
			// new database.
			check := func(since int, what string, got any, err error, kept, usual any) {
				t.Helper()
				want := usual
				if version >= since {
					want = kept
				}
				if err != nil || !reflect.DeepEqual(got, want) {
					t.Errorf("%s: got %+v, error %v; want %+v", what, got, err, want)
				}
			}

			wantMinutes(t, s, Minute{Start: start, Samples: 12, PowerAvgMilliwatts: 6600, PowerMaxMilliwatts: 7000,
				TodayWh: new(4), MonthWh: new(5)})
			devices, err := s.Devices(ctx)
			check(1, "devices", devices, err, []Device{lamp}, nil)

			live, err := s.Live(ctx)
			check(2, "live", live, err, []Live{{Address: "1", Device: lamp, PolledAt: start, On: true,
				PowerMilliwatts: 6600, TodayWh: new(4), MonthWh: new(5)}}, []Live(nil))
			seen, message, err := s.Recorder(ctx)
			check(2, "recorder seen", seen.Unix(), err, start.Unix(), int64(0))
			check(2, "recorder message", message, nil, "hello", "")

			prices, err := s.Prices(ctx)
			first := allYear("2026-12-24", price.Table{{Start: 0, Price: 10}, {Start: 300, Price: 20}}, price.Table{{Start: 0, Price: 30}})
			if version >= 7 {
				first.Supply = 900_000
			}
			second := price.List{StartsOn: "2027-07-01", Seasons: []price.Season{
				{StartsOn: "01-01", Weekday: price.Table{{Start: 0, Price: 40}}},
				{StartsOn: "04-01", Weekday: price.Table{{Start: 0, Price: 50}}}}}
			if version == 3 {
				check(3, "prices", prices, err, price.Book{first}, nil)
			} else {
				check(4, "prices", prices, err, price.Book{first, second}, price.Book(nil))
			}

			backup, err := s.Backup(ctx)
			check(5, "backup", backup, err, Backup{Folder: `D:\`, LastAt: start}, Backup{Enabled: true})

			rules, err := s.Rules(ctx)
			check(6, "rules", rules, err, []alert.Rule{{ID: 3, MAC: lamp.MAC, Milliwatts: 10_000, For: time.Hour, Enabled: true}}, []alert.Rule(nil))
			alerts, err := s.Alerts(ctx)
			check(6, "alerts", alerts, err, []Alert{{ID: 7, RuleID: 3, MAC: lamp.MAC, At: start, Title: "Lamp", Text: "It is off."}}, []Alert(nil))
			state, err := s.AlertState(ctx)
			check(6, "alert state", state, err, AlertState{Newest: 7, Unseen: 1, Problem: "refused"}, AlertState{})

			cycle, err := s.Cycle(ctx)
			check(7, "bill", cycle, err, price.Cycle{StartsOn: "2026-11-05", Months: 3}, price.Cycle{})

			paused, err := s.Paused(ctx)
			check(8, "paused", paused, err, true, false)
			icon, err := s.Icon(ctx)
			check(8, "icon", icon, err, Icon{Hinted: true}, Icon{Shown: true})

			hours, err := s.Hours(ctx, lamp.MAC, start)
			check(9, "hours", hours, err, []Hour{{Start: start, Wh: 50, GapWh: 20, GapMinutes: 30}}, []Hour(nil))

			build, err := s.RecorderBuild(ctx)
			check(10, "build", build, err, "abc", "")

			power, err := s.GapPower(ctx, lamp.MAC, start, start.Add(time.Hour))
			check(11, "power in gaps", power, err, []PowerAt{{At: start, Watts: 60, OK: true}}, []PowerAt(nil))

			notes, err := s.Notes(ctx)
			check(12, "notes", notes, err, []Note{{ID: 1, At: start, Text: "Holiday"}}, []Note(nil))
		})
	}
}

func TestPlugName(t *testing.T) {
	devices := []Device{{MAC: "a", Name: "Heater"}, {MAC: "b", Name: "Lamp"}, {MAC: "c", Name: "Heater"}, {MAC: "d"}, {MAC: "e"}}
	for mac, want := range map[string]string{"a": "Heater (a)", "b": "Lamp", "c": "Heater (c)", "d": "d", "gone": "gone"} {
		if got := PlugName(devices, mac); got != want {
			t.Errorf("%s: %q, want %q", mac, got, want)
		}
	}
}
