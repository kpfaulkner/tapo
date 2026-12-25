package main

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"time"

	"github.com/kpfaulkner/guie/ui"

	"github.com/kpfaulkner/tapo/internal/backup"
	"github.com/kpfaulkner/tapo/internal/recorder"
	"github.com/kpfaulkner/tapo/internal/store"
	tapoui "github.com/kpfaulkner/tapo/internal/ui"
)

// restorer returns what the window needs to restore backups.
func (a *application) restorer(ctx context.Context) *tapoui.Restorer {
	folder := "" // of the chosen backup
	return &tapoui.Restorer{
		Folder: backup.DefaultFolder(a.settings.db),
		Prepare: func(ctx context.Context, path string) (store.Info, error) {
			folder = filepath.Dir(path)
			return backup.Prepare(ctx, path, a.settings.db)
		},
		Restore: func() { a.restore(ctx, folder) },
		Discard: func() { _ = backup.Discard(a.settings.db) },
	}
}

// restore replaces the database with the backup that was prepared, and starts
// again with it. folder is where the backup was.
func (a *application) restore(ctx context.Context, folder string) {
	a.app.SetContent(ui.NewLabel("Restoring the backup..."))
	a.window = nil
	a.restoring.Go(func() {
		note, err := a.replaceDatabase(folder)
		if err != nil {
			note = "Not restored: " + err.Error()
			_ = backup.Discard(a.settings.db)
		}
		if a.db == nil {
			if openErr := a.open(); openErr != nil {
				a.app.Do(func() { a.showFailure(ctx, errors.Join(err, openErr)) })
				return
			}
		}
		a.app.Do(func() { a.begin(ctx, note) })
	})
}

// replaceDatabase lets go of the database and replaces it. It returns what to
// tell the user.
func (a *application) replaceDatabase(folder string) (note string, err error) {
	state, icon := store.Backup{Enabled: true}, store.Icon{Shown: true}
	if folder != backup.DefaultFolder(a.settings.db) {
		state.Folder = folder
	}
	a.stopFollowing()
	if a.db != nil {
		// The settings belong to this computer, so they are not restored.
		if state, err = a.db.Backup(context.Background()); err != nil {
			return "", err
		}
		if icon, err = a.db.Icon(context.Background()); err != nil {
			return "", err
		}
		a.stopped = true
		if err := a.watcher.Stop(); err != nil {
			return "", err
		}
		err := a.db.Close()
		a.db = nil
		if err != nil {
			return "", err
		}
	}
	old, err := swap(a.settings.db, state, icon)
	if err != nil {
		return "", err
	}
	return "Restored. The earlier history was kept in " + filepath.Base(old) + ".", nil
}

// swap puts the prepared backup in place of the database at path, with the given
// settings for backups and the icon. If that fails, the database is as it was.
func swap(path string, state store.Backup, icon store.Icon) (old string, err error) {
	lock, err := recorder.TryLock(path)
	if err != nil {
		return "", err
	}
	defer func() { _ = lock.Close() }()
	old, undo, err := backup.Replace(path, time.Now())
	if err != nil {
		return "", fmt.Errorf("%w. Close any other window of this app and try again", err)
	}
	if err := adopt(path, state, icon); err != nil {
		return "", errors.Join(err, undo())
	}
	return old, nil
}

// adopt upgrades a restored database if needed, and makes it this computer's.
func adopt(path string, state store.Backup, icon store.Icon) (err error) {
	db, err := store.Open(path)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, db.Close()) }()
	ctx := context.Background()
	if err := db.KeepBackupState(ctx, state); err != nil {
		return err
	}
	if err := db.SetIcon(ctx, icon); err != nil {
		return err
	}
	return db.EndRecorder(ctx, "") // the one that ran when the backup was made
}
