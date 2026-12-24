package main

import (
	"context"
	"errors"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"

	"github.com/kpfaulkner/guie/ui"

	"github.com/kpfaulkner/tapo/internal/autostart"
	"github.com/kpfaulkner/tapo/internal/creds"
	"github.com/kpfaulkner/tapo/internal/plug"
	"github.com/kpfaulkner/tapo/internal/recorder"
	"github.com/kpfaulkner/tapo/internal/store"
	tapoui "github.com/kpfaulkner/tapo/internal/ui"
)

const autostartName = "TapoEnergyMonitor"

// application is the program with a window.
type application struct {
	settings settings
	program  string // path of this program
	app      *ui.App
	db       *store.Store
	watcher  *recorder.Watcher

	window  *tapoui.Window // nil until there is a login
	watched chan struct{}  // closed when watcher.Run has returned
}

func runApp(ctx context.Context, s settings) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	app := ui.NewApp(ui.WithTitle("Tapo energy monitor"), ui.WithSize(960, 680))
	context.AfterFunc(ctx, app.Quit)

	if s.simulate && s.db == "" {
		dir, err := os.MkdirTemp("", "tapo-sim")
		if err != nil {
			return err
		}
		defer func() { _ = os.RemoveAll(dir) }()
		s.db = filepath.Join(dir, "tapo.db")
	}
	program, err := os.Executable()
	var db *store.Store
	if err == nil {
		db, err = s.open()
	}
	if err != nil {
		// Also shown in the window, as the Windows build has no console.
		log.Print(err)
		app.SetContent(ui.NewLabel("Could not start: " + err.Error()))
		return app.Run()
	}
	defer func() { _ = db.Close() }()

	a := &application{settings: s, program: program, app: app, db: db, watched: make(chan struct{})}
	a.watcher = recorder.NewWatcher(db, s.db, func() *exec.Cmd {
		c := s.recordCommand(program)
		return exec.Command(c[0], c[1:]...)
	})
	if _, err := creds.Load(); err != nil && !s.simulate {
		problem := ""
		if !errors.Is(err, creds.ErrNone) {
			problem = err.Error()
		}
		a.showLogin(ctx, problem)
	} else {
		a.showWindow(ctx)
	}

	err = app.Run()
	cancel()
	if a.window == nil {
		return err
	}
	<-a.watched
	if !a.keeps() {
		err = errors.Join(err, a.watcher.Stop())
	}
	return err
}

// showWindow shows the main window. The first time, it also starts following the
// recorder.
func (a *application) showWindow(ctx context.Context) {
	if a.window == nil {
		o := tapoui.Options{Source: a.db, Keep: a.keeps()}
		if a.settings.simulate {
			o.Note = "Simulated plugs"
		} else {
			o.Login = func() { a.showLogin(ctx, "") }
			if autostart.Supported && !isGoRun(a.program) {
				o.SetKeep = a.setKeep
			}
		}
		a.window = tapoui.NewWindow(a.app, o)
		go func() {
			defer close(a.watched)
			a.watcher.Run(ctx, func(s recorder.Snapshot) { a.app.Do(func() { a.window.Show(s) }) })
		}()
	}
	a.app.SetContent(a.window.Widget())
}

func (a *application) showLogin(ctx context.Context, problem string) {
	var cancel func()
	if a.window != nil {
		cancel = func() { a.showWindow(ctx) }
	}
	a.app.SetContent(tapoui.NewLogin(problem, func(c plug.Credentials) error {
		if _, ok := creds.FromEnv(); ok {
			return errors.New("TAPO_USERNAME and TAPO_PASSWORD are set, and are used instead. Remove them first.")
		}
		if err := creds.Save(c); err != nil {
			return err
		}
		if err := a.watcher.Restart(ctx); err != nil {
			return err
		}
		a.showWindow(ctx)
		return nil
	}, cancel))
}

// keeps reports whether the recorder for this database is left running, which is
// the case if it also starts at login.
func (a *application) keeps() bool {
	command, err := autostart.Get(autostartName)
	if err != nil {
		log.Print("read the login programs: ", err)
	}
	i := slices.Index(command, "-db")
	return i >= 0 && i+1 < len(command) && strings.EqualFold(command[i+1], a.settings.db)
}

func (a *application) setKeep(on bool) error {
	if !on {
		return autostart.Remove(autostartName)
	}
	// The environment may be different at the next login.
	if c, ok := creds.FromEnv(); ok {
		if err := creds.Save(c); err != nil {
			return err
		}
	}
	return autostart.Set(autostartName, a.settings.recordCommand(a.program))
}

// isGoRun reports whether program was built by "go run", which deletes it
// afterwards.
func isGoRun(program string) bool { return strings.Contains(program, "go-build") }
