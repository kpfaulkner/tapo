// Command tapo shows live energy readings from Tapo plugs and records their
// history.
//
//	tapo                 discover the plugs on the network
//	tapo 192.168.1.20    use the given plugs
//	tapo -sim            use simulated plugs, without recording them
//	tapo -db FILE        record to FILE instead of the usual database
//
// Credentials are those of the Tapo app. They come from TAPO_USERNAME and
// TAPO_PASSWORD, or are asked for if there is a terminal.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log"
	"os"
	"os/signal"
	"slices"
	"time"

	"github.com/kpfaulkner/guie/ui"

	"github.com/kpfaulkner/tapo/internal/creds"
	"github.com/kpfaulkner/tapo/internal/graph"
	"github.com/kpfaulkner/tapo/internal/history"
	"github.com/kpfaulkner/tapo/internal/monitor"
	"github.com/kpfaulkner/tapo/internal/plug"
	"github.com/kpfaulkner/tapo/internal/sim"
	"github.com/kpfaulkner/tapo/internal/store"
	tapoui "github.com/kpfaulkner/tapo/internal/ui"
)

func main() {
	interval := flag.Duration("interval", 5*time.Second, "time between readings")
	wait := flag.Duration("wait", 3*time.Second, "how long to wait for discovery replies")
	simulate := flag.Bool("sim", false, "use simulated plugs")
	dbPath := flag.String("db", "", "database file (default tapo/tapo.db in the user's config directory; none with -sim)")
	flag.Parse()
	if *interval <= 0 {
		log.Fatal("-interval must be more than zero")
	}

	var targets []monitor.Target
	var err error
	note := ""
	if *simulate {
		targets, note = sim.Targets(), "Simulated plugs"
	} else {
		targets, err = realTargets(flag.Args(), *wait)
	}

	app := ui.NewApp(ui.WithTitle("Tapo energy monitor"), ui.WithSize(960, 680))
	// Ctrl+C closes the window, so that the last readings are saved.
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	context.AfterFunc(ctx, app.Quit)

	finish := func() {}
	if err != nil {
		// Also shown in the window, as the Windows build has no console.
		log.Print(err)
		app.SetContent(ui.NewLabel("Could not start: " + err.Error()))
	} else {
		finish = start(ctx, app, targets, *interval, note, *dbPath, !*simulate || *dbPath != "")
	}

	err = app.Run()
	stop()
	finish()
	if err != nil {
		log.Fatal(err)
	}
}

// start shows the targets in the window and polls them until ctx is done. If
// record is set it also saves their history. The returned function waits for
// polling to end and saves what is left.
func start(ctx context.Context, app *ui.App, targets []monitor.Target, interval time.Duration,
	note, dbPath string, record bool) (finish func()) {
	addrs := make([]string, len(targets))
	for i, t := range targets {
		addrs[i] = t.Addr
	}
	view := tapoui.NewView(addrs, note)

	// Without a database the live readings still work.
	var db *store.Store
	var recorder *history.Recorder
	var source graph.Source
	if record {
		var err error
		if db, err = openStore(dbPath); err != nil {
			log.Print("not recording: ", err)
			view.SetNote("Not recording: " + err.Error())
		} else {
			recorder, source = history.NewRecorder(db), db
		}
	}
	graphs := tapoui.NewGraphs(app, source)

	tabs := ui.NewTabContainer()
	tabs.AddTab("Plugs", view.Widget())
	tabs.AddTab("Graphs", graphs.Widget())
	tabs.OnChange(func(i int) { graphs.SetActive(i == 1) })
	app.SetContent(tabs)

	done := make(chan struct{})
	go func() {
		defer close(done)
		monitor.Run(ctx, targets, interval, func(s monitor.Status) {
			app.Do(func() {
				view.Update(s)
				graphs.Update(s)
			})
			if recorder == nil {
				return
			}
			saved, err := recorder.Add(s)
			switch {
			case err != nil:
				log.Print("recording: ", err)
				app.Do(func() { view.SetNote("Recording problem: " + err.Error()) })
			case saved > 0:
				app.Do(func() {
					view.SetNote(note)
					graphs.Refresh()
				})
			}
		})
	}()
	return func() {
		<-done
		if recorder == nil {
			return
		}
		if err := recorder.Flush(); err != nil {
			log.Print("recording: ", err)
		}
		if err := db.Close(); err != nil {
			log.Print("close database: ", err)
		}
	}
}

func openStore(path string) (*store.Store, error) {
	if path == "" {
		var err error
		if path, err = store.DefaultPath(); err != nil {
			return nil, err
		}
	}
	return store.Open(path)
}

// realTargets returns the plugs at hosts, or every energy plug that answers
// discovery if there are none.
func realTargets(hosts []string, wait time.Duration) ([]monitor.Target, error) {
	if len(hosts) == 0 {
		ctx, cancel := context.WithTimeout(context.Background(), wait)
		defer cancel()
		found, err := plug.Discover(ctx)
		if err != nil {
			return nil, fmt.Errorf("discover plugs: %w", err)
		}
		for _, f := range found {
			if f.HasEnergyMonitoring() {
				hosts = append(hosts, f.Addr.String())
			}
		}
	}
	if len(hosts) == 0 {
		return nil, errors.New("no energy monitoring plugs found; try passing their IP addresses")
	}
	account, err := creds.Get()
	if err != nil {
		return nil, fmt.Errorf("get credentials: %w", err)
	}

	var targets []monitor.Target
	for _, h := range hosts {
		// Rows are identified by address, so ignore repeats.
		if slices.ContainsFunc(targets, func(t monitor.Target) bool { return t.Addr == h }) {
			continue
		}
		targets = append(targets, monitor.Target{Addr: h, Device: plug.NewClient(h, account)})
	}
	return targets, nil
}
