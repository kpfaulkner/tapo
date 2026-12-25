// Command tapo shows live energy readings from Tapo plugs, and their history.
//
//	tapo                 find the plugs on the network
//	tapo 192.168.1.20    use the given plugs
//	tapo -sim            use simulated plugs, and forget their history afterwards
//	tapo -db FILE        use FILE instead of the usual database
//	tapo -stop           stop the background recorder
//	tapo -version        print the version
//
// The plugs are read by a recorder, which is this same program started with
// -record. It has no window. The app starts it when needed, and either stops it
// on closing or leaves it running, as chosen in the window.
//
// The login is that of the Tapo app. It is asked for once and saved, unless
// TAPO_USERNAME and TAPO_PASSWORD are set.
package main

import (
	"context"
	"flag"
	"fmt"
	"log"
	"os"
	"os/signal"
	"path/filepath"
	"runtime"
	"syscall"
	"time"

	"github.com/kpfaulkner/tapo/internal/autostart"
	"github.com/kpfaulkner/tapo/internal/recorder"
	"github.com/kpfaulkner/tapo/internal/store"
	"github.com/kpfaulkner/tapo/internal/version"
)

// settings are the command line options that the app passes on to the recorder.
type settings struct {
	db       string
	interval time.Duration
	simulate bool
	hosts    []string

	build string // identifies the program of the recorder, and is not passed on
}

func main() {
	s, record, stop := parse(os.Args)
	if s.interval <= 0 {
		log.Fatal("-interval must be more than zero")
	}

	// Ctrl+C and closing the console end the program in the normal way.
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	var err error
	switch {
	case record:
		err = runRecorder(ctx, s)
	case stop:
		err = stopRecorder(s)
	default:
		err = runApp(ctx, s)
	}
	if err != nil {
		cancel()
		log.Fatal(err)
	}
}

// parse reads the command line. If it is wrong, it says so and ends the program.
func parse(command []string) (s settings, record, stop bool) {
	f := flag.NewFlagSet(command[0], flag.ExitOnError)
	f.DurationVar(&s.interval, "interval", 5*time.Second, "time between readings")
	f.BoolVar(&s.simulate, "sim", false, "use simulated plugs")
	f.StringVar(&s.db, "db", "", "database file (default tapo/tapo.db in the user's config directory; temporary with -sim)")
	f.BoolVar(&record, "record", false, "record in the background, without a window")
	f.BoolVar(&stop, "stop", false, "stop the background recorder")
	f.BoolFunc("version", "print the version", func(string) error {
		fmt.Println(version.String())
		os.Exit(0)
		return nil
	})
	_ = f.Parse(command[1:]) // ends the program if it fails
	s.hosts = f.Args()
	return s, record, stop
}

// open opens the database, and sets s.db to where it is.
func (s *settings) open() (*store.Store, error) {
	var err error
	if s.db == "" {
		s.db, err = store.DefaultPath()
	} else {
		s.db, err = filepath.Abs(s.db)
	}
	if err != nil {
		return nil, err
	}
	return store.Open(s.db)
}

// recordCommand returns the command that starts the recorder.
func (s *settings) recordCommand(program string) []string {
	return append([]string{program, "-record"}, s.args()...)
}

// args returns the arguments that give another process these settings.
func (s *settings) args() []string {
	args := []string{"-db", s.db, "-interval", s.interval.String()}
	if s.simulate {
		args = append(args, "-sim")
	}
	return append(args, s.hosts...)
}

// title is that of the window. Clicking the icon beside the clock finds the window
// by it, so simulated plugs have another one.
func (s *settings) title() string {
	if s.simulate {
		return "Tapo energy monitor (simulated)"
	}
	return "Tapo energy monitor"
}

func stopRecorder(s settings) error {
	db, err := s.open()
	if err != nil {
		return err
	}
	defer func() { _ = db.Close() }()
	err = recorder.NewWatcher(db, s.db, nil).Stop()
	if program, programErr := os.Executable(); programErr == nil {
		if ok, _ := keepsFrom(runtime.GOOS, program); ok && autostart.Supported {
			(&application{settings: s, program: program, entry: autostartName()}).followMove(db.Upgraded())
		}
	}
	return err
}
