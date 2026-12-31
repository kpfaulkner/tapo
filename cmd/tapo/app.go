package main

import (
	"context"
	"errors"
	"image"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sync"
	"time"

	"github.com/kpfaulkner/guie/ui"

	"github.com/kpfaulkner/tapo/internal/appicon"
	"github.com/kpfaulkner/tapo/internal/autostart"
	"github.com/kpfaulkner/tapo/internal/creds"
	"github.com/kpfaulkner/tapo/internal/plug"
	"github.com/kpfaulkner/tapo/internal/recorder"
	"github.com/kpfaulkner/tapo/internal/store"
	"github.com/kpfaulkner/tapo/internal/tray"
	tapoui "github.com/kpfaulkner/tapo/internal/ui"
	"github.com/kpfaulkner/tapo/internal/version"
)

// restartTimeout is how long asking the recorder to start again can take.
const restartTimeout = 10 * time.Second

// application is the program with a window.
type application struct {
	settings settings
	program  string // path of this program
	build    string // identifies this program exactly
	entry    string // what the command to run at login is stored under
	app      *ui.App
	db       *store.Store // nil if it can't be opened
	watcher  *recorder.Watcher
	note     string // for the window, or empty

	window    *tapoui.Window // nil until there is a login
	unwatch   func()         // stops watcher.Run, or nil if it is not running
	watched   chan struct{}  // closed when watcher.Run has returned
	restoring sync.WaitGroup
	stopped   bool      // the recorder, for a restore
	newLogin  time.Time // when the recorder was asked to start again with one, or zero
}

func runApp(ctx context.Context, s settings) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	options := []ui.AppOption{ui.WithTitle(s.title()), ui.WithSize(960, 680)}
	if runtime.GOOS != "darwin" { // there it belongs to the app as a whole
		var icons []image.Image
		for _, size := range []int{16, 20, 24, 32, 40, 48, 64, 256} {
			icons = append(icons, appicon.Draw(size, appicon.None))
		}
		options = append(options, ui.WithIcon(icons...))
	}
	app := ui.NewApp(options...)
	context.AfterFunc(ctx, app.Quit)

	if s.simulate && s.db == "" {
		dir, err := os.MkdirTemp("", "tapo-sim")
		if err != nil {
			return err
		}
		defer func() { _ = os.RemoveAll(dir) }()
		s.db = filepath.Join(dir, "tapo.db")
	}
	a := &application{settings: s, app: app, entry: autostartName(), build: version.Build()}
	var err error
	if a.program, err = os.Executable(); err == nil {
		err = a.open()
	}
	if err != nil {
		// Also shown in the window, as the Windows build has no console.
		log.Print(err)
		a.showFailure(ctx, err)
	} else {
		a.begin(ctx, "")
	}
	err = app.Run()
	cancel()
	return errors.Join(err, a.finish())
}

// open opens the database.
func (a *application) open() error {
	db, err := a.settings.open()
	if err != nil {
		return err
	}
	a.db = db
	a.watcher = recorder.NewWatcher(db, a.settings.db, func() *exec.Cmd {
		c := a.settings.recordCommand(a.program)
		return exec.Command(c[0], c[1:]...)
	})
	a.watcher.Build = a.build
	return nil
}

// showFailure shows why the database can't be opened.
func (a *application) showFailure(ctx context.Context, err error) {
	if a.settings.db == "" || a.settings.simulate {
		a.app.SetContent(ui.NewLabel("Could not start: " + err.Error()))
		return
	}
	a.app.SetContent(tapoui.NewFailure(a.app, err.Error(), a.restorer(ctx)))
}

// begin shows the first screen for the open database, with a note if it is not
// empty.
func (a *application) begin(ctx context.Context, note string) {
	a.note = note
	if _, err := creds.Load(); err != nil && !a.settings.simulate {
		problem := ""
		if !errors.Is(err, creds.ErrNone) {
			problem = err.Error()
		}
		a.showLogin(ctx, problem)
		return
	}
	a.showWindow(ctx)
}

// finish ends everything after the window has closed.
func (a *application) finish() error {
	a.restoring.Wait()
	tapoui.WaitForSaves()
	if a.db == nil {
		return nil
	}
	var err error
	if a.unwatch != nil {
		a.stopFollowing()
		if !a.keeps() {
			err = a.watcher.Stop()
		} else if time.Since(a.newLogin) < time.Minute {
			err = a.restartRecorder()
		}
	} else if a.stopped && a.keeps() {
		err = a.watcher.Start() // the window was closed before that happened
	}
	a.stopped, a.newLogin = false, time.Time{}
	return errors.Join(err, a.db.Close())
}

// restartRecorder makes sure that the recorder goes on with a login that was
// changed just before the window closed. It was asked to stop, but the watcher may
// not have started it again.
func (a *application) restartRecorder() error {
	if paused, err := a.db.Paused(context.Background()); err != nil || paused {
		return err // the user has stopped it since
	}
	return errors.Join(a.watcher.Stop(), a.watcher.Start())
}

// follow shows what the recorder reports, and starts it if needed.
func (a *application) follow(ctx context.Context) {
	ctx, cancel := context.WithCancel(ctx)
	watched, watcher := make(chan struct{}), a.watcher
	a.unwatch, a.watched = cancel, watched
	a.stopped = false
	go func() {
		defer close(watched)
		watcher.Run(ctx, func(s recorder.Snapshot) {
			a.app.Do(func() {
				if a.window != nil {
					a.window.Show(s)
				}
			})
		})
	}()
}

func (a *application) stopFollowing() {
	if a.unwatch != nil {
		a.unwatch()
		<-a.watched
		a.unwatch = nil
	}
}

// showWindow shows the main window. The first time, it also starts following the
// recorder.
func (a *application) showWindow(ctx context.Context) {
	if a.window == nil {
		o := tapoui.Options{Source: a.db, Note: a.note, Keep: a.keeps(), Icon: tray.Supported,
			Version: version.String()}
		canKeep, note := keepsFrom(runtime.GOOS, a.program)
		if a.settings.simulate {
			o.Note = "Simulated plugs"
		} else {
			o.Restorer = a.restorer(ctx)
			o.Login = func() { a.showLogin(ctx, "") }
			if o.Note == "" {
				o.Note = note
			}
			if autostart.Supported && canKeep {
				o.SetKeep = a.setKeep
				a.followMove(a.db.Upgraded())
			}
		}
		a.window = tapoui.NewWindow(a.app, o)
		a.follow(ctx)
	}
	a.app.SetContent(a.window.Widget())
}

func (a *application) showLogin(ctx context.Context, problem string) {
	var cancel func()
	if a.window != nil {
		cancel = func() { a.showWindow(ctx) }
	}
	watcher := a.watcher
	a.app.SetContent(tapoui.NewLogin(a.app, problem, func(c plug.Credentials) error {
		if _, ok := creds.FromEnv(); ok {
			return errors.New("TAPO_USERNAME and TAPO_PASSWORD are set, and are used instead. Remove them first.")
		}
		if err := creds.Save(c); err != nil {
			return err
		}
		// Also when the window closes meanwhile, which ends ctx.
		ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), restartTimeout)
		defer cancel()
		a.newLogin = time.Now()
		return watcher.Restart(ctx)
	}, func() { a.showWindow(ctx) }, cancel))
}
