package recorder

import (
	"context"
	"errors"
	"os/exec"
	"sync/atomic"
	"time"

	"github.com/kpfaulkner/tapo/internal/monitor"
	"github.com/kpfaulkner/tapo/internal/store"
)

const (
	watchInterval = time.Second
	staleAfter    = 15 * time.Second // without a sign of life
	startWait     = 10 * time.Second // between attempts to start it
	maxStarts     = 3                // attempts in a row
	stopTimeout   = 15 * time.Second
)

// ErrNotRunning is the error of every plug while there is no recorder.
var ErrNotRunning = errors.New("the recorder is not running")

// Snapshot is what the recorder last reported.
type Snapshot struct {
	Plugs   []monitor.Status
	Message string    // a problem to show, if any
	Newest  time.Time // the latest minute of history

	Read   bool // whether the rest could be read
	Backup store.Backup
	Alerts store.AlertState
	Icon   store.Icon
}

// Watcher follows the recorder from the app, and starts it when it is not
// running.
type Watcher struct {
	// Build identifies this program. If it is not empty, Run replaces a recorder that
	// is another program, such as the one from before an update.
	Build string

	db      *store.Store
	path    string // of the database
	command func() *exec.Cmd

	children atomic.Int32 // started here and still running
	starts   atomic.Int32 // since it was last seen running
}

// NewWatcher returns a watcher of the recorder for the database at path. command
// returns the command that starts it.
func NewWatcher(db *store.Store, path string, command func() *exec.Cmd) *Watcher {
	return &Watcher{db: db, path: path, command: command}
}

// Run calls show every second until ctx is done. It starts the recorder even if
// the user stopped that earlier, but not if they do so while it is running.
func (w *Watcher) Run(ctx context.Context, show func(Snapshot)) {
	resumeErr := w.db.Resume(ctx)
	ticker := time.NewTicker(watchInterval)
	defer ticker.Stop()
	var lastStart time.Time
	checked := false
	for {
		s, running, err := w.snapshot(ctx)
		paused := false
		if err == nil && !running {
			paused, err = w.db.Paused(ctx)
		}
		err = errors.Join(err, resumeErr)
		resumeErr = nil // once is enough
		if ctx.Err() != nil {
			return
		}
		switch {
		case err != nil:
			s.Message = "Could not read the database: " + err.Error()
		case running:
			w.starts.Store(0)
			// Only once, or two windows of different versions would go on replacing
			// each other's recorder.
			if !checked {
				checked = true
				var replaced bool
				if replaced, err = w.replaceOther(ctx); err != nil {
					s.Message = "Could not restart the recorder: " + err.Error()
				} else if replaced {
					s.Message = "Restarting the recorder, as this is another version..."
				}
			}
		case paused:
			s.Message = "Recording was stopped. Close and open this window to go on."
		case w.starts.Load() < maxStarts || time.Since(lastStart) < startWait:
			if time.Since(lastStart) >= startWait {
				lastStart = time.Now()
				w.starts.Add(1)
				err = w.Start()
			}
			s.Message = "Starting the recorder..."
			if err != nil {
				s.Message = "Could not start the recorder: " + err.Error()
			}
		case s.Message == "":
			s.Message = "The recorder keeps stopping. See recorder.log beside the database."
		}
		show(s)
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

// replaceOther makes a recorder that is another program end. Run then starts this
// one.
func (w *Watcher) replaceOther(ctx context.Context) (replaced bool, err error) {
	if w.Build == "" {
		return false, nil
	}
	build, err := w.db.RecorderBuild(ctx)
	if err != nil || build == w.Build {
		return false, err
	}
	return true, w.Restart(ctx)
}

func (w *Watcher) snapshot(ctx context.Context) (s Snapshot, running bool, err error) {
	seen, message, err := w.db.Recorder(ctx)
	if err != nil {
		return s, false, err
	}
	s.Message = message
	// Seen in the future means that the clock was set back since.
	running = time.Since(seen).Abs() < staleAfter
	live, err := w.db.Live(ctx)
	if err != nil {
		return s, running, err
	}
	for _, l := range live {
		status := statusOf(l)
		if !running {
			read := status.Time
			status.Time, status.Err = time.Now(), ErrNotRunning
			status = status.Outdated(read)
			status.Time = read
		}
		s.Plugs = append(s.Plugs, status)
	}
	if s.Newest, err = w.db.Newest(ctx); err != nil {
		return s, running, err
	}
	if s.Alerts, err = w.db.AlertState(ctx); err != nil {
		return s, running, err
	}
	if s.Icon, err = w.db.Icon(ctx); err != nil {
		return s, running, err
	}
	if s.Backup, err = w.db.Backup(ctx); err != nil {
		return s, running, err
	}
	s.Read = true
	if s.Message == "" {
		s.Message = backupMessage(s.Backup, time.Now())
	}
	return s, running, nil
}

// Start starts the recorder. It ends by itself if there already is one.
func (w *Watcher) Start() error {
	cmd := w.command()
	detach(cmd)
	if err := cmd.Start(); err != nil {
		return err
	}
	w.children.Add(1)
	go func() {
		_ = cmd.Wait() // it reports its own problems
		w.children.Add(-1)
	}()
	return nil
}

// Restart makes the recorder start again, for example to use a new password.
// Run does the starting.
func (w *Watcher) Restart(ctx context.Context) error {
	w.starts.Store(0)
	return errors.Join(w.db.Resume(ctx), w.db.RequestStop(ctx))
}

// Stop stops the recorder and waits until it has. Run must have returned.
func (w *Watcher) Stop() error {
	ctx, cancel := context.WithTimeout(context.Background(), stopTimeout)
	defer cancel()
	for {
		// One that is still starting forgets the request, so repeat it.
		if err := w.db.RequestStop(ctx); err != nil {
			return err
		}
		if w.children.Load() == 0 {
			if l, err := TryLock(w.path); err == nil {
				return l.Close()
			} else if !errors.Is(err, ErrLocked) {
				return err
			}
		}
		select {
		case <-ctx.Done():
			return errors.New("the recorder did not stop in time")
		case <-time.After(200 * time.Millisecond):
		}
	}
}
