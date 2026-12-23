// Command tapo shows live energy readings from Tapo plugs. For now the plugs are
// simulated.
package main

import (
	"context"
	"flag"
	"log"
	"time"

	"github.com/kpfaulkner/guie/ui"

	"github.com/kpfaulkner/tapo/internal/monitor"
	"github.com/kpfaulkner/tapo/internal/sim"
	tapoui "github.com/kpfaulkner/tapo/internal/ui"
)

func main() {
	interval := flag.Duration("interval", 2*time.Second, "time between readings")
	flag.Parse()
	if *interval <= 0 {
		log.Fatal("-interval must be more than zero")
	}

	targets := sim.Targets()
	addrs := make([]string, len(targets))
	for i, t := range targets {
		addrs[i] = t.Addr
	}

	app := ui.NewApp(ui.WithTitle("Tapo energy monitor"), ui.WithSize(960, 420))
	view := tapoui.NewView(addrs, "Simulated plugs")
	app.SetContent(view.Widget())

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go monitor.Run(ctx, targets, *interval, func(s monitor.Status) {
		app.Do(func() { view.Update(s) })
	})

	if err := app.Run(); err != nil {
		log.Fatal(err)
	}
}
