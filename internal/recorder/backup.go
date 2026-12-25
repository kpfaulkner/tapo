package recorder

import (
	"context"
	"sync"
	"sync/atomic"
	"time"

	"github.com/kpfaulkner/tapo/internal/store"
)

const (
	backupInterval = 24 * time.Hour
	backupRetry    = time.Hour          // after a failure
	backupSave     = time.Minute        // between attempts to save how one went
	backupOverdue  = 7 * 24 * time.Hour // when to warn about it outside the Data tab
)

// backups makes backups when they are due, while recording goes on.
type backups struct {
	*recorder
	running sync.WaitGroup
	busy    atomic.Bool
	tried   time.Time // when the last one was started

	// How the last one went, if that could not be saved yet. It is not for use
	// while busy.
	unsaved func(context.Context) error
	saving  time.Time // the last attempt
}

func (b *backups) check(ctx context.Context, now time.Time) {
	if b.Backup == nil || b.busy.Load() {
		return
	}
	// Until it is saved, the database says that a backup is still due.
	if b.unsaved != nil {
		if now.Sub(b.saving).Abs() < backupSave {
			return
		}
		b.saving = now
		if b.write(b.unsaved) != nil {
			return
		}
		b.unsaved = nil
	}
	state, err := b.DB.Backup(ctx)
	if err != nil {
		if ctx.Err() == nil {
			b.Log.Print("read backup settings: ", err)
		}
		return
	}
	if state.Requests == 0 && !b.due(ctx, state, now) {
		return
	}
	b.tried = now
	b.busy.Store(true)
	b.running.Go(func() {
		defer b.busy.Store(false)
		b.make(ctx, state, now)
	})
}

func (b *backups) due(ctx context.Context, s store.Backup, now time.Time) bool {
	if !s.Enabled || !s.FailingSince.IsZero() && !b.tried.IsZero() && now.Sub(b.tried).Abs() < backupRetry {
		return false
	}
	// The clock may have been wrong, and the last one in the future.
	if !s.LastAt.IsZero() && now.Sub(s.LastAt).Abs() < backupInterval {
		return false
	}
	newest, err := b.DB.Newest(ctx)
	return err == nil && !newest.IsZero() // there is something to back up
}

func (b *backups) make(ctx context.Context, s store.Backup, now time.Time) {
	warning, err := b.Backup(ctx, s.Folder)
	if ctx.Err() != nil {
		return // stopping. It is made the next time.
	}
	if err != nil {
		b.Log.Print("backup: ", err)
	} else {
		b.Log.Print("backup made. ", warning)
	}
	save := func(ctx context.Context) error {
		if err != nil {
			return b.DB.BackupFailed(ctx, now, s.Requests, err.Error())
		}
		return b.DB.BackupMade(ctx, now, s.Requests, warning)
	}
	if err := b.write(save); err != nil {
		b.Log.Print("save backup state: ", err)
		b.unsaved, b.saving = save, time.Now()
	}
}

// backupMessage returns what to say if there has been no backup for a long time.
func backupMessage(b store.Backup, now time.Time) string {
	since := b.FailingSince
	if !b.LastAt.IsZero() {
		since = b.LastAt
	}
	if !b.Enabled || b.FailingSince.IsZero() || now.Sub(since) < backupOverdue {
		return ""
	}
	return "There has been no backup since " + since.Format("2 Jan 2006") + ". See the Data tab."
}
