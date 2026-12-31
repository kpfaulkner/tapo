// Command tapoprobe finds Tapo plugs on the local network and prints their
// energy readings.
//
//	tapoprobe -discover                     list devices, no login needed
//	tapoprobe                               read every energy plug found
//	tapoprobe -interval 10s 192.168.1.20    poll the given plugs
//	tapoprobe -history 192.168.1.20         print the use in each hour that a plug remembers
//	tapoprobe -history -days 30             go back further than the usual 8 days
//	tapoprobe -power 192.168.1.20           print the power every 5 minutes that a plug remembers
//	tapoprobe -power -hours 100             go back further than the usual 24 hours
//
// Credentials are those of the Tapo app. They come from TAPO_USERNAME and
// TAPO_PASSWORD, or are asked for.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"strings"
	"sync"
	"time"

	"github.com/kpfaulkner/tapo/internal/creds"
	"github.com/kpfaulkner/tapo/internal/plug"
	"github.com/kpfaulkner/tapo/internal/version"
)

const readTimeout = 25 * time.Second

// probe is the program, with what it needs from outside.
type probe struct {
	out      io.Writer // written to by all plugs at once
	discover func(ctx context.Context) ([]plug.Found, error)
	login    func() (plug.Credentials, error)
	connect  func(host string, account plug.Credentials) source
}

func main() {
	discoverOnly := flag.Bool("discover", false, "list devices and exit, without logging in")
	wait := flag.Duration("wait", 5*time.Second, "how long to wait for discovery replies")
	interval := flag.Duration("interval", 0, "keep polling at this interval (0 reads once)")
	historyOnly := flag.Bool("history", false, "print the energy used in each hour, from the plug's own memory")
	days := flag.Int("days", plug.MaxHistoryDays, "how many days to print with -history, including today")
	powerOnly := flag.Bool("power", false, "print the power every 5 minutes, from the plug's own memory")
	hours := flag.Int("hours", 24, "how many hours to print with -power")
	showVersion := flag.Bool("version", false, "print the version")
	flag.Parse()
	if *showVersion {
		fmt.Println(version.String())
		return
	}

	p := probe{out: os.Stdout, discover: plug.Discover, login: creds.Get,
		connect: func(host string, account plug.Credentials) source { return plug.NewClient(host, account) }}
	read := func(ctx context.Context, host string, account plug.Credentials) error {
		return p.poll(ctx, host, account, *interval)
	}
	if (*historyOnly || *powerOnly) && (*days < 1 || *hours < 1 || *interval != 0 || *historyOnly && *powerOnly) {
		fmt.Fprintln(os.Stderr, "tapoprobe: use one of -history and -power, with at least 1 for -days and -hours, and no -interval")
		os.Exit(2)
	}
	if *powerOnly {
		read = func(ctx context.Context, host string, account plug.Credentials) error {
			return p.remembered(ctx, host, account, func(ctx context.Context, c source, now time.Time) (string, error) {
				return readPower(ctx, c, *hours, now)
			})
		}
	}
	if *historyOnly {
		read = func(ctx context.Context, host string, account plug.Credentials) error {
			return p.remembered(ctx, host, account, func(ctx context.Context, c source, now time.Time) (string, error) {
				return readHistory(ctx, c, *days, now)
			})
		}
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	if err := p.run(ctx, flag.Args(), *discoverOnly, *wait, read); err != nil {
		fmt.Fprintln(os.Stderr, "tapoprobe:", err)
		os.Exit(1)
	}
}

// run finds the plugs, unless hosts names them, and calls read for all of them at
// once.
func (p probe) run(ctx context.Context, hosts []string, discoverOnly bool, wait time.Duration,
	read func(ctx context.Context, host string, account plug.Credentials) error) error {
	if discoverOnly || len(hosts) == 0 {
		dctx, cancel := context.WithTimeout(ctx, wait)
		found, err := p.discover(dctx)
		cancel()
		if err != nil {
			return err
		}
		for _, f := range found {
			fmt.Fprintf(p.out, "found %-15s  %-12s %-18s %s\n", f.Addr, f.Model, f.Type, f.Protocol)
			if f.HasEnergyMonitoring() {
				hosts = append(hosts, f.Addr.String())
			}
		}
		if discoverOnly {
			fmt.Fprintf(p.out, "%d device(s)\n", len(found))
			return nil
		}
	}
	if len(hosts) == 0 {
		return errors.New("no energy monitoring plugs found; try passing their IP addresses")
	}
	account, err := p.login()
	if err != nil {
		return err
	}

	var wg sync.WaitGroup
	errs := make([]error, len(hosts))
	for i, h := range hosts {
		wg.Go(func() { errs[i] = read(ctx, h, account) })
	}
	wg.Wait()
	failed := 0
	for _, err := range errs {
		if err != nil {
			failed++
		}
	}
	if failed > 0 {
		return fmt.Errorf("%d of %d plug(s) failed", failed, len(hosts))
	}
	return nil
}

// poll prints readings from one plug until ctx is done, or once if interval is
// zero. It gives up if the plug rejects the credentials.
func (p probe) poll(ctx context.Context, host string, account plug.Credentials, interval time.Duration) error {
	c := p.connect(host, account)
	name := ""
	for {
		err := p.sample(ctx, c, host, &name)
		if ctx.Err() != nil {
			return nil
		}
		if err != nil {
			fmt.Fprintf(p.out, "%s  %-15s  ERROR %s\n", stamp(), host, strings.ReplaceAll(err.Error(), "\n", "; "))
		}
		if interval <= 0 || errors.Is(err, plug.ErrAuthRejected) {
			return err
		}
		select {
		case <-ctx.Done():
			return nil
		case <-time.After(interval):
		}
	}
}

func (p probe) sample(ctx context.Context, c source, host string, name *string) error {
	ctx, cancel := context.WithTimeout(ctx, readTimeout)
	defer cancel()
	if *name == "" {
		info, err := c.Info(ctx)
		if err != nil {
			return err
		}
		*name = info.Name
		fmt.Fprintf(p.out, "%s  %-15s  %q %s, firmware %s, %s, on=%t\n",
			stamp(), host, info.Name, info.Model, info.Firmware, c.Protocol(), info.On)
	}
	r, err := c.Read(ctx)
	if err != nil {
		return err
	}
	line := fmt.Sprintf("%s  %-15s  %q %.1f W", stamp(), host, *name, r.PowerWatts())
	if m := r.Meter; m != nil {
		line += fmt.Sprintf("  %.1f V  %.3f A", float64(m.VoltageMillivolts)/1000, float64(m.CurrentMilliamps)/1000)
	}
	if u := r.Usage; u != nil {
		line += fmt.Sprintf("  today %.3f kWh  month %.3f kWh", float64(u.TodayWh)/1000, float64(u.MonthWh)/1000)
	}
	fmt.Fprintln(p.out, line)
	return nil
}

func stamp() string { return time.Now().Format(time.TimeOnly) }
