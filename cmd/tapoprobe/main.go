// Command tapoprobe finds Tapo plugs on the local network and prints their
// energy readings.
//
//	tapoprobe -discover                     list devices, no login needed
//	tapoprobe                               read every energy plug found
//	tapoprobe -interval 10s 192.168.1.20    poll the given plugs
//
// Credentials are those of the Tapo app. They come from TAPO_USERNAME and
// TAPO_PASSWORD, or are asked for.
package main

import (
	"bufio"
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"strings"
	"sync"
	"time"

	"golang.org/x/term"

	"github.com/kpfaulkner/tapo/internal/plug"
)

const readTimeout = 25 * time.Second

func main() {
	discoverOnly := flag.Bool("discover", false, "list devices and exit, without logging in")
	wait := flag.Duration("wait", 5*time.Second, "how long to wait for discovery replies")
	interval := flag.Duration("interval", 0, "keep polling at this interval (0 reads once)")
	flag.Parse()

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	if err := run(ctx, flag.Args(), *discoverOnly, *wait, *interval); err != nil {
		fmt.Fprintln(os.Stderr, "tapoprobe:", err)
		os.Exit(1)
	}
}

func run(ctx context.Context, hosts []string, discoverOnly bool, wait, interval time.Duration) error {
	if discoverOnly || len(hosts) == 0 {
		dctx, cancel := context.WithTimeout(ctx, wait)
		found, err := plug.Discover(dctx)
		cancel()
		if err != nil {
			return err
		}
		for _, f := range found {
			fmt.Printf("found %-15s  %-12s %-18s %s\n", f.Addr, f.Model, f.Type, f.Protocol)
			if len(flag.Args()) == 0 && hasEnergyMonitoring(f.Model) {
				hosts = append(hosts, f.Addr.String())
			}
		}
		if discoverOnly {
			fmt.Printf("%d device(s)\n", len(found))
			return nil
		}
	}
	if len(hosts) == 0 {
		return errors.New("no energy monitoring plugs found; try passing their IP addresses")
	}
	creds, err := credentials()
	if err != nil {
		return err
	}

	var wg sync.WaitGroup
	errs := make([]error, len(hosts))
	for i, h := range hosts {
		wg.Go(func() { errs[i] = poll(ctx, h, creds, interval) })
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

func hasEnergyMonitoring(model string) bool {
	return strings.HasPrefix(model, "P110") || strings.HasPrefix(model, "P115")
}

// poll prints readings from one plug until ctx is done, or once if interval is
// zero. It gives up if the plug rejects the credentials.
func poll(ctx context.Context, host string, creds plug.Credentials, interval time.Duration) error {
	c := plug.NewClient(host, creds)
	name := ""
	for {
		err := sample(ctx, c, host, &name)
		if ctx.Err() != nil {
			return nil
		}
		if err != nil {
			fmt.Printf("%s  %-15s  ERROR %s\n", stamp(), host, strings.ReplaceAll(err.Error(), "\n", "; "))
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

func sample(ctx context.Context, c *plug.Client, host string, name *string) error {
	ctx, cancel := context.WithTimeout(ctx, readTimeout)
	defer cancel()
	if *name == "" {
		info, err := c.Info(ctx)
		if err != nil {
			return err
		}
		*name = info.Name
		fmt.Printf("%s  %-15s  %q %s, firmware %s, %s, on=%t\n",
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
	fmt.Println(line)
	return nil
}

func stamp() string { return time.Now().Format(time.TimeOnly) }

func credentials() (plug.Credentials, error) {
	c := plug.Credentials{Username: os.Getenv("TAPO_USERNAME"), Password: os.Getenv("TAPO_PASSWORD")}
	if c.Username != "" && c.Password != "" {
		return c, nil
	}
	stdin := int(os.Stdin.Fd())
	if !term.IsTerminal(stdin) {
		return c, errors.New("set TAPO_USERNAME and TAPO_PASSWORD, or run in a terminal to be asked")
	}
	if c.Username == "" {
		fmt.Fprint(os.Stderr, "Tapo account email: ")
		s, err := bufio.NewReader(os.Stdin).ReadString('\n')
		if err != nil {
			return c, err
		}
		c.Username = strings.TrimSpace(s)
	}
	if c.Password == "" {
		fmt.Fprint(os.Stderr, "Tapo account password: ")
		b, err := term.ReadPassword(stdin)
		fmt.Fprintln(os.Stderr)
		if err != nil {
			return c, err
		}
		c.Password = string(b)
	}
	return c, nil
}
