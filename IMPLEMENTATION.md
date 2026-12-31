# Implementation

How the Tapo energy monitor works inside: its architecture, its packages, and the structures and functions that matter most.

`design.md` says what each milestone should do and why. This document describes the code as it is now. Each section starts with a simple summary ("In short"), followed by the details.

## Contents

1. [The big picture](#1-the-big-picture)
2. [Packages and how they depend on each other](#2-packages-and-how-they-depend-on-each-other)
3. [Starting up and the command line](#3-starting-up-and-the-command-line)
4. [Talking to the plugs](#4-talking-to-the-plugs)
5. [Polling](#5-polling)
6. [The recorder](#6-the-recorder)
7. [How the window and the recorder work together](#7-how-the-window-and-the-recorder-work-together)
8. [The database](#8-the-database)
9. [From polls to history](#9-from-polls-to-history)
10. [Prices and billing periods](#10-prices-and-billing-periods)
11. [Turning readings into energy, costs and graphs](#11-turning-readings-into-energy-costs-and-graphs)
12. [The bill estimate](#12-the-bill-estimate)
13. [Alerts](#13-alerts)
14. [The tray icon and notifications](#14-the-tray-icon-and-notifications)
15. [Backup and restore](#15-backup-and-restore)
16. [CSV export](#16-csv-export)
17. [The user interface](#17-the-user-interface)
18. [Drawing the charts](#18-drawing-the-charts)
19. [The login, and starting at login](#19-the-login-and-starting-at-login)
20. [Goroutines and locks](#20-goroutines-and-locks)
21. [What happens when something goes wrong](#21-what-happens-when-something-goes-wrong)
22. [Building, testing and releasing](#22-building-testing-and-releasing)
23. [Where to make common changes](#23-where-to-make-common-changes)

## 1. The big picture

**In short:** The app is one program that runs as two processes. The *recorder* has no window. It reads the plugs and writes to a database. The *window* only reads that database and shows it. They never talk to each other directly: everything goes through the database file.

```
  Tapo plugs                                             You
      ^                                                   |
      | local network                                     v
+-----+----------------------------+      +---------------+---------------+
| Recorder (tapo -record)          |      | Window (tapo)                 |
|                                  |      |                               |
| finds and polls the plugs        |      | Plugs, Graphs, Costs,         |
| combines polls into minutes      |      | Alerts and Data tabs          |
| checks alert rules               |      | starts the recorder if needed |
| makes backups                    |      |                               |
| shows the tray icon (Windows)    |      |                               |
+-----+----------------------------+      +---------------+---------------+
      | live values, minutes,                             | reads everything,
      | alerts, "still running"                           | writes settings
      v                                                   v and requests
+-----+---------------------------------------------------+---------------+
| tapo.db (SQLite)                                                        |
+-------------------------------------------------------------------------+
```

The reasons for this shape:

- **Recording can outlive the window.** With "Keep recording when this window is closed" on, the recorder keeps running and also starts at login.
- **Only one program polls the plugs.** A lock file makes sure there is one recorder for each database.
- **A crash in one process does not stop the other.** The window starts a recorder that has disappeared.
- **No network port or other channel is needed.** SQLite in WAL mode lets one process read while the other writes.

One reading's journey through the system:

1. A poller in the recorder reads a plug, by default every 5 seconds.
2. The result replaces that plug's row in the `live` table, and is added to the current minute in memory.
3. When the minute is over, one row with averages goes into the `reading` table, and the alert rules look at it.
4. The window reads the live values every second. When it sees a newer minute, it also reloads the graphs or costs if they are showing.

Costs are never stored. They are worked out from the readings and the price lists whenever they are shown, so correcting a price also corrects the past.

## 2. Packages and how they depend on each other

**In short:** `cmd/` has the two programs, and `internal/` has the parts they are made of. Parts that calculate know nothing about windows, networks or the operating system, which keeps them easy to test.

| Package | What it does |
|---|---|
| `cmd/tapo` | The app: command line, window process, recorder process, login item, restoring |
| `cmd/tapoprobe` | A command line tool that finds plugs and prints readings, without a database |
| `internal/plug` | Finds plugs on the network and talks to one plug |
| `internal/monitor` | Polls plugs at an interval and reports their status |
| `internal/sim` | Simulated plugs, for `-sim` |
| `internal/history` | Combines polls into one-minute rows |
| `internal/recorder` | The recorder's main loop, and the `Watcher` that follows it from the window |
| `internal/store` | The SQLite database |
| `internal/price` | Prices by date, season, kind of day and time, and billing periods |
| `internal/graph` | Turns readings into graph points, energy use, costs and estimates |
| `internal/alert` | Decides when an alert rule is met |
| `internal/backup` | Makes, checks, deletes and restores backups |
| `internal/export` | Writes CSV files |
| `internal/chart` | Chart and legend widgets |
| `internal/ui` | The content of the window |
| `internal/traymenu` | What the tray icon says, independent of the system |
| `internal/tray` | The Windows tray icon and notifications. Does nothing on other systems |
| `internal/appicon` | Draws the app's icon at any size, with a warning mark if needed |
| `internal/creds` | Gets and saves the Tapo login |
| `internal/autostart` | Runs a command at login, on Windows and macOS |
| `internal/version` | The version of the program |

The main dependencies, where an arrow means "uses":

```
cmd/tapo --> ui --> graph --> price
   |         |        |
   |         |        +-----> store --> alert, price
   |         +--> chart
   |         +--> export --> graph, store
   |         +--> recorder --> history --> monitor --> plug
   |                 |
   |                 +--> alert, store, traymenu
   +--> backup --> store
   +--> tray --> traymenu (--> store), appicon
   +--> creds, autostart, sim
```

Small interfaces separate the parts, mostly so that tests can use a stand-in:

| Interface | Implemented by | Used by |
|---|---|---|
| `monitor.Device` | `plug.Client`, `sim.Plug` | Polling |
| `history.Saver` | `store.Store`, and the recorder's `alerts` around it | Saving minutes |
| `graph.Source` | `store.Store` | Graphs and costs |
| `export.Source` | `store.Store` | CSV export |
| `ui.Source` | `store.Store` | The whole window |

External packages:

| Package | For |
|---|---|
| `github.com/insomniacslk/tapo` | The plugs' encrypted local protocols |
| `github.com/kpfaulkner/guie` | Windows, widgets and drawing (built on Ebiten) |
| `modernc.org/sqlite` | SQLite without a C compiler |
| `github.com/zalando/go-keyring` | The system's credential store |
| `golang.org/x/sys`, `golang.org/x/term` | Windows functions, and typing a password in a terminal |

None of these need cgo on the supported desktop systems, so every platform can be compiled from any other.

## 3. Starting up and the command line

**In short:** `main` reads the options and then does one of three things: open the window, run the recorder, or stop the recorder. The window starts the recorder by running its own program again with `-record`.

This is all in `cmd/tapo`:

| File | Contents |
|---|---|
| `main.go` | `parse`, the `settings` struct, `stopRecorder` |
| `app.go` | `runApp` and the `application` struct: everything about the window process |
| `record.go` | `runRecorder` and `record`: everything about the recorder process |
| `keep.go` | Recording after the window closes, and starting at login |
| `restore.go` | Replacing the database with a backup |

### Options

| Option | Meaning |
|---|---|
| (none) | Open the window, and find the plugs |
| addresses, such as `192.168.1.20` | Use these plugs instead of looking for them |
| `-interval` | Time between readings, 5 seconds by default |
| `-db FILE` | Use another database |
| `-sim` | Simulated plugs. Without `-db`, their database is temporary |
| `-record` | Be the recorder |
| `-stop` | Stop the recorder for this database |
| `-version` | Print the version |

`settings` holds the options that both processes need. `settings.recordCommand` turns them back into a command line, so the recorder always gets the same database, interval and plugs as the window. The same command is stored for starting at login. The Tapo password is never part of it.

### The window process

`application` holds the state of the window process: the database, the `Watcher`, the main window and what is needed to end cleanly. `runApp` goes through these steps:

1. Create the `guie` app.
2. `open` opens the database and makes a `recorder.Watcher`.
3. `begin` shows the login form if there is no saved login, and otherwise calls `showWindow`.
4. `showWindow` builds the main window the first time, and calls `follow`. That starts the goroutine which reads the database every second.
5. When the window closes, `finish` waits for changes that are still being saved (`ui.WaitForSaves`), stops the recorder, unless the user chose to keep it running, and closes the database.

If the database can't be opened, `showFailure` shows why, and offers to restore a backup.

### The recorder process

`runRecorder` goes through these steps:

1. Open the database. If this or one of the next two steps fails, `logFailure` writes the reason to `recorder.log`, as nobody sees the error otherwise.
2. Take the lock with `recorder.Lock`. If another recorder has it, end quietly.
3. Open the log and, on Windows, make the tray icon.
4. `record` loads the login, sets up a `recorder.Config` and calls `recorder.Run`, which only returns when it is time to stop.

## 4. Talking to the plugs

**In short:** The app first shouts on the local network "are there any Tapo devices?" and collects the answers. It then logs in to each plug directly and asks for its energy readings. Nothing in this goes through the internet.

### Finding plugs (`internal/plug/discover.go`)

`Discover` sends a UDP broadcast to port 20002 on every active IPv4 network, repeats that every second until its context ends, and returns a `Found` for each device that answered. This needs no login.

- `discoveryQuery` builds the packet: a 16 byte header with a checksum, then JSON with a public key. Devices use that key to encrypt private details. The app does not need those, so it throws the private key away.
- `discover` does the searching for a given list of addresses, so that tests can search on one computer only.
- `broadcastAddrs` lists the broadcast address of each network. The general address `255.255.255.255` alone would leave by one network adapter only.
- `Found.HasEnergyMonitoring` accepts models starting with `P110` or `P115`.

The recorder gives discovery 3 seconds each time (`discoveryWait`).

### Reading a plug (`internal/plug/client.go`)

`Client` talks to one plug. Its main methods are:

| Method | Returns |
|---|---|
| `Info` | `plug.Info`: name, model, MAC address, firmware, and whether it is switched on |
| `Read` | `plug.Reading`: the plug's own totals and its electrical measurements |
| `History` | The energy used in each hour of up to 8 days, from the plug's own memory. Used to fill gaps, and by `tapoprobe -history` |
| `PowerHistory` | The power every 5 minutes, for up to 12 hours, from the plug's own memory. Each is a measurement at that moment, not an average. Used to fill the line graph, and by `tapoprobe -power` |

A `Reading` has two parts, as they come from separate requests. Either is nil if the firmware does not offer it:

- `Usage`: power, and the energy counted today and this month.
- `Meter`: power, voltage and current.

`Reading.PowerWatts` takes the power from `Meter` if it is there, and otherwise from `Usage`.

### Logging in

`login` tries the TPAP protocol first and KLAP second (in `loginWith`, which tests give stand-ins for both). Which one a plug speaks depends on its firmware and on "Third-Party Compatibility" in the Tapo app. Two rules protect the account:

- If a plug **rejects** a TPAP login (`ErrAuthRejected`), nothing else is tried, and that plug is not polled again. Plugs lock out callers after repeated failures.
- The older AES protocol is never used, as it does not prove that the device is a real plug.

With KLAP, the password is checked on this computer, against a proof that the plug sends. A mismatch is `ErrWrongPassword`. The window shows "Login rejected" for both (`LoginRejected` covers the two), but here polling goes on, as it can't lock the plug. The library has no error value for a mismatch, so `loginWith` compares the text of its error. `TestWrongPasswordWithKLAP` runs the library itself, and fails if an update changes that text.

### Working around the library

`Client.call` runs one request and deals with a few properties of the protocol library:

- It takes no context and some requests have no timeout. So each request runs in its own goroutine, which is abandoned along with its session when the context ends.
- It can panic on a malformed reply. That is recovered and becomes an error.
- It logs device details and session data. That log is discarded.

After any failure to communicate, the session is dropped and the next call logs in again. An error code from the plug itself (`deviceError`) keeps the session, as the connection still works.

## 5. Polling

**In short:** Each plug has its own loop: read, report, wait, repeat. A slow or missing plug therefore never holds up the others.

This is `internal/monitor`. `Run` starts one `poll` loop for each `Target` and calls a report function after every attempt. `sample` allows 25 seconds for one attempt.

The result is a `Status`, which is used all through the app:

```go
type Status struct {
	Addr    string
	Time    time.Time // when the poll finished
	Info    plug.Info
	Reading plug.Reading
	Err     error
}
```

When a poll fails, `Err` is set and `Info` and `Reading` keep the last good values. The window can then still show the name and today's energy of a plug that can't be reached.

`Status.Outdated` guards against a mistake in that: if the last good reading is from an earlier day or month, it clears those totals, so that yesterday's energy is not shown as today's.

`Target.Info` holds what is already known about a plug. It matters for plugs given by address: if one does not answer after a restart, its MAC address is still known, so an alert rule for it still works.

`internal/sim` implements the same `Device` interface with four imaginary plugs. One of them drops off the network for 15 seconds of every 45, to exercise the error handling.

## 6. The recorder

**In short:** The recorder's main loop ticks once a second. At each tick it says "I'm still running", checks whether it has been asked to stop, makes a backup if one is due, checks the alert rules and updates the tray icon. The polling itself happens beside this loop.

This is `internal/recorder/recorder.go`. `Config` says what to record, and brings in everything outside the package as functions:

| Field | Purpose |
|---|---|
| `DB`, `Interval`, `Log` | The database, time between readings, and the log |
| `Fixed` | Plugs that are always polled. If there are any, the network is not searched |
| `Find`, `Connect` | Look for plugs, and make a `monitor.Device` for one address |
| `Backup` | Make a backup, or nil for none |
| `Notify`, `Show` | Show a notification, and update the tray icon. Nil if there is no icon |

The tests use this to run the real loop without plugs, a tray icon or a real backup folder.

### The main loop

`Run` creates a `recorder` struct and loops over three events:

- **The context ended:** stop.
- **A search for plugs finished:** `found` handles the result.
- **A second passed:**
  1. `store.Store.Beat` saves the time and any problem, and returns whether to stop.
  2. `backups.check` starts a backup if one is due.
  3. `alerts.check` applies the alert rules.
  4. `show` gives the state to the tray icon.

### Following plugs that move

`recorder.polls` holds a `polling` for each plug, by MAC address. A router can give a plug another IP address, so `found` compares each search result with what is being polled. If a plug has moved, its old loop is stopped and a new one starts at the new address. The history continues, as it belongs to the MAC address.

`findDelay` decides when to search again:

| Situation | Search again after |
|---|---|
| Everything answers | 5 minutes |
| A plug can't be reached | 1 minute |
| No plugs are known | 15 seconds |

### What happens with each poll

`recorder.start` starts a plug's loop. For every `Status`, it:

1. logs a change between working and not working (not every poll),
2. tells the alerts whether the plug answers,
3. calls `save`, which writes the live values and passes the status to `history.Recorder`.

### Filling gaps

A plug remembers its use for each hour, also while nothing records. `catchUp` in `catchup.go` uses that to fill gaps. Each plug has its own, and `check` runs on its poller after every poll, as a `plug.Client` can only do one thing at a time.

1. After the first good poll, or one that is more than 10 minutes after the last, it waits until the current minute is saved. Only then does the gap show in the history.
2. `graph.MissingHours` returns the hours of the last 8 days that a gap touches, with the minutes that are missing and the energy that was recorded in the rest.
3. `fill` asks the plug for the hours that are over. An hour that is still going on is asked for just after it ends.
4. `combine` subtracts what was recorded from the plug's figure, so that nothing counts twice. The rest is saved with `SaveHours`.

After the hours, `fillPower` does the same for the line graph. `graph.MissingPower` returns the moments in the gaps, 5 minutes apart, and `SaveGapPower` stores the plug's power at them. It makes one request for each poll, so that recording goes on. What the plug doesn't know is saved as unknown, so that it isn't asked for again. This power is never used for energy, as it isn't an average.

A failure is tried again after 10 minutes. A plug that refuses the request (`plug.ErrRefused`) isn't asked again until the recorder restarts, and hours from a plug whose clock is more than 5 minutes off are not used.

### Stopping

Everything is ended in order: wait for a running backup to give up, stop the pollers and wait for them, save the unfinished minutes, and mark the recorder as ended. Those last writes use their own context (`recorder.write`), so that they still finish while everything else is stopping.

### The lock file

`TryLock` in `lock.go` locks `tapo.db.lock` with `LockFileEx` on Windows and `flock` elsewhere. The operating system releases it when the process ends, however it ends, so a crash never leaves a stale lock. `Lock` tries a few times, as the window holds the lock for a moment when it checks whether a recorder is running.

### The log

`LogFile` writes `recorder.log` beside the database. At 1 MB it is renamed to `recorder.log.old` and a new one starts.

## 7. How the window and the recorder work together

**In short:** They leave notes for each other in the database. The recorder writes "I was alive at this time" every second. The window writes notes such as "please stop" or "please make a backup". If the recorder's note gets too old, the window starts a new one.

The notes are single-row tables:

| Note | Written by | Read by |
|---|---|---|
| `recorder.seen_at`, `recorder.message` | Recorder, every second | Window |
| `recorder.build` | Recorder, when it starts | Window |
| `recorder.stop` | Window, or the tray menu | Recorder |
| `recorder.paused` | Tray menu ("Stop recording") | Window |
| `backup.requested` | Window | Recorder |
| `alert_state.test` | Window | Recorder |
| `alert_state.problem` | Recorder | Window |
| `live` (one row for each plug) | Recorder | Window, tray icon |

### Watcher

`recorder.Watcher` (in `watch.go`) is the window's side. `Watcher.Run` calls `snapshot` every second and passes the result, a `Snapshot`, to the window:

```go
type Snapshot struct {
	Plugs   []monitor.Status
	Message string    // a problem to show, if any
	Newest  time.Time // the latest minute of history

	Read   bool // whether the rest could be read
	Backup store.Backup
	Alerts store.AlertState
	Icon   store.Icon
}
```

It also looks after the recorder:

- The recorder counts as running if it was seen in the last 15 seconds (`staleAfter`). Seen further in the future means that the clock was set back since, so that doesn't count.
- If it is not running, `Watcher.Start` starts it, at most 3 times in a row and 10 seconds apart. After that the window points to `recorder.log`.
- If the user stopped it from the tray menu, it is *paused* and is not started again until the window is opened again.

The `detach` function starts the recorder independent of the window, without a console, so it survives when the window closes.

### After an update

A recorder from before an update would go on running, with the old code. `StartRecorder` therefore saves which program the recorder is (`version.Build`, a fingerprint of the program file, as two builds can have the same version). The first time `Watcher.Run` sees a running recorder, it restarts one that is not the same program as the window. It checks only once, or two windows of different versions would go on replacing each other's recorder.

### Stopping safely

`Watcher.Stop` asks the recorder to stop, again and again, until it can take the lock itself. Holding the lock proves that the recorder has really ended. The request is repeated because a recorder that is still starting clears old requests.

`Watcher.Restart` only asks it to stop. `Run` then notices that it is gone and starts a new one, for example with a new password.

`record` calls `StartRecorder`, which clears old requests, *before* it reads the login. A login that is changed just after that still causes a restart.

## 8. The database

**In short:** Everything is in one SQLite file. The biggest table has one row for each plug for each minute. The rest are settings, prices, alerts and the notes from the previous section.

This is `internal/store`. `Store` is an open database, safe to use from several goroutines.

By default the file is `tapo/tapo.db` in the user's configuration directory, which is `%APPDATA%` on Windows. Beside it are:

| File | What it is |
|---|---|
| `tapo.db-wal`, `tapo.db-shm` | SQLite's own working files. They belong to the database |
| `tapo.db.lock` | The recorder's lock |
| `recorder.log`, `recorder.log.old` | The recorder's log |
| `backups/` | The usual folder for backups |
| `tapo-before-restore-<time>.db` | The earlier database, after restoring a backup |

### Tables

| Table | Contents |
|---|---|
| `device` | Each plug ever seen: MAC address, name and model |
| `reading` | One row for each plug and minute |
| `hour_use` | Hours from the plugs' own history, only for those with a gap in the readings |
| `gap_power` | Power from the plugs' own history, for times without readings |
| `live` | The latest status of each plug being polled |
| `recorder` | One row: signs of life and requests |
| `price_list` | A set of prices, the first day it applies, and the daily supply charge |
| `price` | One price: list, season, weekday or weekend, start time |
| `bill` | One row: when bills start and how many months they cover |
| `backup` | One row: backup settings, and how the last one went |
| `note` | Notes in the graphs: plug (or empty for all), time and text |
| `alert_rule` | The alert rules |
| `alert` | Alerts that were given |
| `alert_state` | One row: test request, and the last notification problem |
| `icon` | One row: settings of the tray icon |

The columns of `reading`:

| Column | Meaning |
|---|---|
| `device_id`, `minute` | The key. `minute` is the start, in Unix seconds |
| `samples` | How many polls it combines |
| `power_avg_mw`, `power_max_mw` | Average and highest power |
| `voltage_avg_mv`, `current_avg_ma` | Averages, or NULL |
| `today_wh`, `month_wh` | The plug's own totals at the end of the minute, or NULL |

Each plug adds 1,440 rows a day. The table is `WITHOUT ROWID`, so rows are stored in the order of plug and time, which is the order the graphs read them in.

### Conventions

- **Whole numbers with the unit in the name:** milliwatts, millivolts, watt hours, millionths of a dollar. This avoids rounding errors in storage.
- **Times are Unix seconds**, and times of day are worked out when reading. Dates of prices and bills are local dates as text, as they mean a day on the calendar.
- **NULL means "not reported"**, which differs from zero. In Go these are pointers.
- **A MAC address identifies a plug.** Its name and IP address can change.

### Opening and upgrading

`Open` creates or upgrades the database. `migrations` is a list of SQL scripts, and SQLite's `user_version` says how many have been applied. All missing ones run in one transaction, so an upgrade happens completely or not at all. **A released migration must never be changed: add a new one.**

A database from a newer version of the app is refused. `Store.Upgraded` reports whether this program has just upgraded it, which means an older copy of the program can't open it any more. The login item is then corrected to use this copy (section 19).

The connection settings are in `dsn`:

| Setting | Why |
|---|---|
| `journal_mode(WAL)` | The window can read while the recorder writes |
| `synchronous(NORMAL)` | Safe with WAL, without waiting for the disk at every write |
| `busy_timeout(5000)` | Wait up to 5 seconds for another writer |
| `foreign_keys(1)` | Deleting a price list deletes its prices |
| `_txlock=immediate` | A transaction claims the right to write at its start |

### Functions worth knowing

| Function | Purpose |
|---|---|
| `Save` | Stores a minute, and merges it if part of that minute is already there |
| `Minutes` | The raw minutes of a plug, for exports and alert rules |
| `Power` | Average and peak power for each step of a graph, worked out by SQLite. The peak is the highest minute |
| `PeakTogether` | The peak of several plugs added up |
| `Totals` | The plug's daily totals, for energy and costs. Includes one reading before and one after the period, so that use across the edges can be worked out |
| `MonthTotal` | The plug's own count for a month |
| `First`, `Newest`, `LastReading` | How far the history goes |
| `SaveHours`, `Hours` | Hours from the plugs' own history |
| `SaveGapPower`, `GapPower` | Power from the plugs' own history |
| `Notes`, `SaveNote`, `DeleteNote` | The notes in the graphs |
| `SaveLive`, `Live` | The latest status of each plug |
| `Beat`, `RequestStop`, `Pause`, `Resume` | The notes between the processes |
| `CopyTo`, `Inspect` | A complete copy while in use, and checking a file |

## 9. From polls to history

**In short:** Saving every poll would make a huge database. The app adds up the polls of each minute in memory instead, and saves one row with the averages.

This is `history.Recorder`. It keeps an unfinished `minute` for each plug, by MAC address.

- `Add` first saves every minute that is over, for all plugs, and then adds the new poll. Even a failed poll moves time forward this way, but it is not counted in the averages.
- If the clock is set back, `Add` also saves the minutes that are now in the future. Otherwise they would collect every poll until the clock has caught up.
- `Flush` saves what is unfinished when the recorder stops. If it starts again within the same minute, `store.Store.Save` merges the two parts, weighted by their number of samples.
- A minute that can't be saved is dropped, and the problem is shown in the window. Otherwise a broken database would slowly fill the memory.

The recorder doesn't give `history.Recorder` the database directly. It gives it its `alerts` struct, whose `Save` saves the minute and then queues it for the alert rules. So the rules only ever see minutes that were really saved.

## 10. Prices and billing periods

**In short:** To find the price at some moment, the app asks four questions in turn: which price list applied on that date, which season is it, is it a weekday or the weekend, and what time is it?

This is `internal/price`. The types follow those questions:

```
Book            all price lists, oldest first
 +- List        applies from a date, with a daily supply charge
     +- Season  applies from a day of the year, such as 04-01
         +- Weekday  Table   prices by start time
         +- Weekend  Table   empty if weekends are like other days
```

- `Micro` is an amount in millionths of a dollar.
- `Entry` is a price from a start time until the next entry. The time before the first entry of a `Table` has the price of the last one, so a night rate can run past midnight.
- Seasons also wrap around: the time of year before the first one belongs to the last one.
- The oldest list also covers all time before it.

| Function | Purpose |
|---|---|
| `Book.At` | The price per kWh at a moment, or not ok without prices |
| `Book.SupplyOn` | The supply charge for a day |
| `List.Check` | Finds mistakes, and puts seasons and entries in order |
| `Parse`, `ParseTime`, `ParseDay` | Read what the user typed |

`Cycle` says when bills start: any first day, and how many months each bill covers. Its zero value means calendar months. `Cycle.Bill` returns the first day of the bill that a moment is in, and of the next one. A bill that would start on the 31st starts on the last day of a shorter month.

There are no built-in prices. Until the user enters some, energy is shown without costs.

## 11. Turning readings into energy, costs and graphs

**In short:** The plugs count their own energy, and start again from zero each day. The app looks at how much that count went up between two readings. That increase is the energy used, and multiplying it by the price at that moment gives the cost.

This is `internal/graph`. It only calculates: it reads from a `Source` and returns plain data.

### Energy from the plug's counter

Everything about energy and cost goes through one function, `use`. It compares two daily totals and says how much was used, and when:

| Situation | What it does |
|---|---|
| Readings up to 10 minutes apart | The increase belongs to the minute of the later reading |
| The total went down | A new day started, so the new total is what was used |
| A longer gap within a day | The increase is divided over the gap |
| A longer gap across midnight | The new total is divided over the time since midnight. What was used before that midnight is only known from the plug's own history, and otherwise left out |
| The first reading ever | The total is spread evenly since midnight |

For a longer gap, `useInGap` divides the energy by the plug's own hours (`hour_use`) if they are there, and evenly if not. Since midnight the total is known exactly, so the hours are scaled to add up to it. Each amount has an `Origin`, which the window and the export pass on:

| Origin | When it was used is known |
|---|---|
| `Recorded` | To the minute |
| `CaughtUp` | To the hour, from the plug's own history |
| `Estimated` | Only in total, and spread evenly |

This is more exact than adding up power readings, and it includes energy that was used during the day while the recorder was not running.

`usageAndSpans` applies this to all totals in a period and multiplies each part by `Book.At` for its minute. It also reports which stretches of time are covered. `usage` does the same, but adds up those stretches. The graphs, the Costs tab, the bill and the CSV export all use these two, so their numbers agree.

### What the graphs cover

A `View` says which times the graphs show:

- **Live:** one of the `Range` values, which move along with the time. Last hour, 24 hours, 7 days and 30 days end now. `WholeToday` and `WholeYesterday` go from midnight to midnight, so Today has empty points for the time to come. `View.fixed` works out their times.
- **Fixed:** exact `From` and `To` times, after zooming or moving.

| Method | Purpose |
|---|---|
| `View.Zoom` | A view of the times dragged over, widened to whole bars. At least 10 minutes |
| `View.Earlier`, `View.Later` | The same length just before or after |
| `View.WholeDay`, `View.ShowsNow` | Whether it is Today or Yesterday, and whether it is a `Range` that includes now, for the figure with the power now |
| `View.HasEarlier`, `View.HasLater` | Whether those buttons make sense |
| `View.layout` | The empty points and bars to fill |

How long each point of the line and each bar is depends on the length:

| Live range | Point | Bar |
|---|---|---|
| Last hour | 1 minute | 5 minutes |
| Last 24 hours, Today, Yesterday | 5 minutes | 1 hour |
| Last 7 days | 30 minutes | 1 day |
| Last 30 days | 2 hours | 1 day |

Fixed views use the `details` table, which has a few more steps in between.

Bars for days follow the local calendar, so a day can be 23 or 25 hours when daylight saving time changes. `Next` and `alignDown` take care of that.

### Loading the data

`Load` returns a `Data` with one `Series` for each plug:

| Field of `Series` | Contents |
|---|---|
| `Power` | Average watts in each point, and the highest minute in `Peak`. Points without readings get the plug's own history if there is any, and have `FromPlug` set |
| `Energy` | kWh in each bar |
| `Cost` | Dollars in each bar |
| `CostSoFar` | Dollars from the start of the graph until each point |
| `CaughtUp`, `Estimated` | The parts of `Energy` with that origin |
| `Known`, `Complete` | How much of the time was recorded, and whether that is nearly all |

Each value is a `Point` with a start time, a value and `OK`. `OK` is false if there are no readings. That makes a gap in the graph, which is not the same as zero.

`Combine` adds up several plugs, for totals. It can't know their peak, as each plug has its own at another time. `Data.Combined` and `Data.Rest` (the plugs after the first `Separate`, which is 8) do have it, as `loadPeaks` asks the database for the highest minute of the sum.

### Periods, costs and comparisons

`Period` is a calendar period (today, yesterday, this month, last month), unlike a `Range`, so that it can be compared with a bill. `LoadCosts` returns `Costs`, with a `PlugCost` for each plug, the most expensive first. For months, `Costs.Counted` is the total according to the plugs themselves. If that is clearly more than what was recorded, the Costs tab says that the cost is too low.

For comparisons (`compare.go`):

- `LoadCostsBefore` compares a period with the one before it, or a year earlier. If the current one has not ended, only the same part of the earlier one counts.
- `LoadBefore` loads the graphs some days earlier. `Back` uses whole weeks (7, 28 or 364 days) for anything beyond a day, so that weekends are compared with weekends.
- `complete` decides whether a percentage makes sense: at most a tenth of the time may be missing, or 10 minutes if that is longer.

`LoadUse` returns use and cost for each hour or day, for the CSV export.

## 12. The bill estimate

**In short:** The app learns what each plug usually uses at each hour, separately for weekdays and weekends. It then assumes that the rest of the bill will look the same, and applies the prices that will be charged.

This is `internal/graph/bill.go`. `LoadBill` returns a `Bill`, which has the costs until now, the supply charge until now and for the whole bill, and an estimate for each plug.

1. `loadHabit` looks at the last 28 days. It divides use over 48 *slots*: 24 hours of a weekday and 24 of a weekend day (`slotOf`). For each slot it keeps the energy and how long was recorded.
2. `habit.perMinute` gives the usual use in a slot. If a slot has less than 30 minutes of readings, it uses the same hour of the other kind of day, and otherwise the plug's average.
3. `LoadBill` goes through every minute until the end of the bill and adds up the price for each slot.
4. The estimate is the cost until now, plus for each slot the usual use times those prices.

There are some safeguards:

- There is no estimate until 7 earlier days have readings (`DaysNeeded`). `Bill.HasEstimate` reports whether there is one.
- A plug with less than a day of readings counts with its cost until now only.
- A plug whose readings stopped 2 days before those of the others is taken to be no longer used.

`LoadBillBefore` works out the same part of an earlier bill, for comparing.

## 13. Alerts

**In short:** The user makes rules, such as "tell me if the fridge stays below 10 W for 3 hours". Each new minute of readings goes past the rules. When one is met, the recorder saves an alert and shows a notification.

There are two parts. `internal/alert` decides whether a rule is met, and knows nothing about databases or notifications. `internal/recorder/alerts.go` feeds it, and saves and shows the result.

### Rules

A `Rule` has a plug, a `Kind`, a limit in milliwatts and a length of time:

| Kind | Met when |
|---|---|
| `Below` | Power stays below the limit for that long |
| `Above` | Power stays above the limit for that long |
| `Finished` | Power was above the limit for at least 2 minutes, and has then not been above it for that long |
| `Unreachable` | The plug has not answered for that long. This rule can be for all plugs |

The values of `Kind` are saved in the database, so they must not change.

### Power rules: Checker

A `Checker` applies one rule to a plug's readings, oldest first. `Checker.Add` takes a minute and returns an `Event` if it makes the rule be met. Each time the condition holds, it alerts once. It can alert again only after the condition has ended.

If readings are more than 10 minutes apart (`MaxGap`), it is unknown what happened in between, so the checker starts again.

**After a restart**, `alerts.resume` makes a new checker and feeds it the history it needs (`Rule.History`). `Checker.Pending` then decides whether an alert is still due, by comparing the event with when this rule last alerted. This way nothing is alerted twice, and something that happened during a short interruption is not missed. A rule that has never alerted does so straight away if its condition already holds.

`Try` applies a rule to past readings. The rule form uses it to show what a rule would have done in the last 7 days.

### Unreachable plugs: Reach

`Reach.Check` is called every second with whether each plug answers:

- It counts time only while the computer is awake. If two calls are more than 30 seconds apart, the computer was asleep, and that time is left out.
- If a rule is met while *none* of several plugs has answered for at least a minute, it is probably the network. It then gives a single alert about all plugs. When the network is back, plugs that are still missing count from zero.
- Plugs in the history that were never found also count as missing, unless the plugs were given by address.

### Giving an alert

`alerts.raise` saves the alert and then shows a notification, even if saving failed. `SaveAlert` keeps the latest 200, and also the latest of each existing rule and plug, as `LastAlert` needs it.

Changing a rule gives it a new ID, because its earlier alerts were about something else.

The window marks alerts as seen only while the Alerts tab is showing *and* the window has the focus (`ui.Alerts`).

## 14. The tray icon and notifications

**In short:** On Windows, the recorder shows an icon beside the clock with the current power. It can also show notifications. It belongs to the recorder and not to the window, so it is there while the window is closed, and shows that recording works.

### What it says

`traymenu.Make` takes the status of the plugs, any problem and the number of new alerts. It returns a `Menu`: the text when pointing at the icon, a line for each plug (at most 10, highest power first) and a `Mark`. It has no Windows code, so it can be tested anywhere.

`appicon.Draw` draws the icon at any size. A mark is a yellow triangle for a problem, or a red dot for new alerts. They differ in shape as well as in colour.

### How it works with Windows

`internal/tray/tray_windows.go` calls the Windows functions directly.

- `New` starts a goroutine locked to one operating system thread (`Tray.run`). It makes an invisible window, as Windows sends the icon's events to a window.
- `Tray.handle` receives those events: a click opens the app, a right click opens the menu (`openMenu` in `menu_windows.go`).
- `Tray.Show` saves what to show, and sends a message to that thread only if something changed. It returns immediately.
- `Tray.update` makes the icon match what is wanted: add, change or remove it.
- `Tray.Notify` shows a notification. Windows only allows that for a program with an icon, so if the user has switched the icon off, it appears for up to a minute.

If Explorer restarts, the icon is lost. Windows announces a new taskbar with the message `TaskbarCreated`, and the icon is then added again.

### The two locks

Windows can take a while to answer `Shell_NotifyIcon`, so there are two locks:

- `wantMu` protects what to show. It is only held for a moment, so the recorder never waits for Explorer in `Show`.
- `mu` protects the icon itself, and is held during calls to Windows.

A message that Windows sends to all programs could arrive on the thread while it holds `mu`. `handle` therefore never takes `mu` for those: it posts itself a message for later (`wmUpdate` or `wmAddAgain`).

### Opening the window

`opener` in `cmd/tapo/record.go` brings an existing window to the front, or starts the app if there is none. It ignores further clicks for 15 seconds while the app is starting. The window is found by its title (`settings.title`), which is different for simulated plugs.

On other systems, `tray_other.go` has the same functions, which do nothing.

## 15. Backup and restore

**In short:** Once a day the recorder makes a compressed copy of the database, checks it, and deletes old copies that are no longer needed. To restore one, it is first unpacked and checked beside the current database. Only then are the two swapped, and the old one is kept.

### When (`internal/recorder/backup.go`)

`backups.check` runs every second and starts a backup if the last good one is 24 hours old, or if the user asked for one. After a failure it tries again an hour later. The backup runs in its own goroutine, while recording goes on.

Two details prevent mistakes:

- **Requests are counted.** The result only clears the requests if their number has not changed since the backup started. A request made during a backup, perhaps for another folder, is kept.
- **The result is remembered if it can't be saved.** Otherwise the database would still say that a backup is due, and the recorder would make one after another.

After 7 days without a good backup, the main window warns about it.

### How (`internal/backup/backup.go`)

`Make` goes through these steps:

1. `CopyTo` makes a complete copy beside the database with `VACUUM INTO`, which is safe while it is in use.
2. `store.Inspect` checks that copy.
3. `compress` writes it to the backup folder under a temporary name, with the number of readings in the gzip header.
4. `verify` reads the whole file back.
5. It gets its real name, and `prune` deletes old ones.

A name looks like `tapo-DESKTOP-1a2b-2026-12-25-0930.db.gz`: database, computer, and four characters worked out from the computer and full path (`ownerOf`). Several databases can therefore share a folder, and each only deletes its own backups. Names from v0.1.0, without the computer, still count for databases called `tapo`.

`unneeded` keeps the newest backup of each of the last 7 days that have one, and the first of each of the last 3 months. **If an old backup has more readings than the new one, nothing is deleted**, as that suggests that history was lost.

A chosen folder is never created if it is missing, as it may be on a drive that is not connected.

### Restoring

| Step | Function | What happens |
|---|---|---|
| 1 | `backup.Prepare` | Unpacks and checks the file beside the database. Nothing has changed yet |
| 2 | (the window) | Shows which dates the backup covers, and asks for confirmation |
| 3 | `application.replaceDatabase` | Stops the recorder and closes the database |
| 4 | `swap` | Takes the lock, so no recorder can start |
| 5 | `backup.Replace` | Renames the current database, and puts the backup in its place |
| 6 | `adopt` | Opens it, which upgrades it if needed, and puts back this computer's own settings |
| 7 | `application.begin` | Shows the window again |

If step 6 fails, `undo` puts the earlier database back. The settings for backups and the tray icon are not restored, as they belong to the computer and not to the history.

`move` renames a database together with its `-wal` and `-shm` files. The newest data can be in there.

## 16. CSV export

**In short:** The Data tab writes a file that opens in a spreadsheet, with use and costs for each day or hour, or all readings.

This is `internal/export`. `ToFile` writes one `Kind` (`Daily`, `Hourly` or `Readings`) for a period.

- It writes to a temporary file first, and renames it at the end. An existing file is never left half overwritten.
- Daily and hourly use come from `graph.LoadUse`, so they match the Costs tab. Two columns say how much came from the plug's history and how much is estimated.
- Readings are read 30 days at a time, to keep memory use low.
- The file starts with a byte order mark, so that Excel reads accented names correctly.
- `text` puts an apostrophe before names that start with a character such as `=`, so that a spreadsheet does not run a plug's name as a formula.
- The window warns if there are more rows than Excel can open (`MaxRows`).

## 17. The user interface

**In short:** The window has six tabs, and each has its own struct. Slow work, such as reading the database, always happens in the background, and the result is then handed back to the window. This keeps the window responsive.

This is `internal/ui`, built with `guie`. `Window` in `window.go` holds the tabs:

| Tab | Struct | File | Shows |
|---|---|---|---|
| Plugs | `View` | `ui.go` | Total power, a table of plugs, and the main settings |
| Graphs | `Graphs` | `graphs.go`, `compare.go`, `notes.go` | Power line and energy bars, and notes |
| Notes | `NoteList` | `notelist.go` | All notes, and a search |
| Costs | `Costs` | `costs.go`, `bill.go` | Use and cost for each plug, and the bill |
| Alerts | `Alerts` | `alerts.go` | Rules, and past alerts |
| Data | `Data` | `data.go` | Backups, restoring and export |

Some screens take the place of the window's content until they are closed:

| Screen | Function | File |
|---|---|---|
| Tapo login | `NewLogin` | `login.go` |
| Prices | `showPrices` | `prices.go`, `season.go` |
| Alert rule | `showRule` | `rule.go` |
| Database can't be opened | `NewFailure` | `restore.go` |

`Options` has what the window needs from the program, such as the database and functions to change the login. A nil function means that something is not possible, for example starting at login on Linux.

### The one rule about goroutines

Widgets may only be used from the UI goroutine. There are two ways to get there:

- `app.Do(fn)` runs a function on it. The `Watcher` uses this to deliver a `Snapshot`.
- `app.Async(work, done)` runs `work` in the background and then `done` on the UI goroutine.

Everything that uses the database goes through `Async`, as it can have to wait for seconds while another program has the database locked. Anything that could be lost or saved twice meanwhile is switched off: buttons are disabled, and the prices screen shows only what it is doing (`prices.wait`). A change is saved with `saveAsync`, which is `Async` that the program waits for before it ends.

Nearly every tab uses the same pattern for loading:

```go
g.loads++
load := g.loads
g.app.Async(func() {
	// read the database
}, func() {
	if load != g.loads {
		return // a newer load has started
	}
	// show the result
})
```

The counter matters because loads can finish out of order. Without it, an old result could replace a newer one.

### When things are refreshed

`Window.Show` receives a snapshot every second and updates the live values. If `Snapshot.Newest` has changed, there is a new minute of history, and it refreshes the graphs and costs. Those only load while their tab is showing (`SetActive`).

### Graphs

`Graphs` keeps what was chosen (plugs, view, comparison, what the line and bars show) separate from what is loaded:

- `Refresh` loads new data. It is needed when the *times* change.
- `draw` shows the loaded data. It is enough when only the *choice* changes, such as another plug, hiding one, or switching from watts to cost.

Other parts worth knowing:

- `lines` decides what to draw: each plug, all combined, or a single one. Plugs get their colours in the order in which they were first seen, so a colour never moves to another plug. After 8 plugs, the rest are combined as "Other plugs".
- `powerValues` turns a series into what the line graph shows: average power, peak power or a cost. With peaks there is no total for several plugs, as they are at different times.
- `updateFigures` shows the average power, energy and cost of the times in the graphs, and the power now if they include now.
- `Graphs.past` holds earlier views for the Back button.
- New data that arrives while the user is dragging across a chart is not shown until the drag ends (`missed`).
- `originText` and `originNote` (in `origin.go`) say how much of a bar or a period was not recorded as it happened.
- `drawCompared` shows a period and the same one earlier. This works for one plug or for all combined, as there would be too many lines otherwise.

Notes are in `notes.go`:

- `Refresh` reads all of them, as there are never many. `showNotes` then finds the line and slot of each, and passes them to the chart as marks. `noteLine` says which plug a line is about.
- `clicked` gets a line and slot from the chart. It opens the note there, a menu if there are several, or a new note (`newNote`).
- `openNote` opens the dialog, a `noteForm`, also for the Notes tab. It is on top of the graphs, rather than in their place like the forms for prices and rules.
- `showNote` shows the time around a note that was chosen in the Notes tab. `NoteList` has all notes in memory, so `fill` searches them without reading the database.

### Prices

`prices` is the most involved form. Each `season` has a `priceTable` for weekdays and one for weekends, and each `priceRow` is a start time and a price. `list` reads the whole form into a `price.List`, and `List.Check` finds mistakes. If something was changed, `leave` asks before closing.

### Fixed options

The options of a `guie` dropdown and the columns of a table can't be changed after they are made. Where they need to change, the code makes a new widget inside a small container, as in `Graphs.showDevices` and `Costs.newTable`.

## 18. Drawing the charts

**In short:** The charts are drawn from scratch: grid, axis labels, then lines or bars, and finally the box that appears when pointing at them. The chart does not know what it shows. It gets numbers, colours and ready-made text.

This is `internal/chart`. `Chart` is a widget made by `NewLine` or `NewBars`. Its data is:

| Type | Meaning |
|---|---|
| `Slot` | A position on the horizontal axis, with its name and an optional label |
| `Series` | A line, or one part of every bar: a name, a colour and values |
| `Value` | A number, the same in words, and `OK` |

`Show` replaces the data. `ShowCompared` shows two series beside each other, with the change in words (`Comparison`).

`draw` works from back to front:

1. `highest` finds the largest value, and `scale` chooses round steps of 1, 2 or 5 times a power of ten, with at most 4 steps.
2. `plot` converts between slots, values and positions on the screen.
3. The grid lines, the numbers and `drawTicks`, which skips labels that don't fit.
4. `drawLines` or `drawBars`. A line is broken where there are no readings, dashed where the power is from the plug's own history (`dashes`), and bars of several plugs are stacked.
5. `drawTooltip`, if the pointer is over the chart.

Each unbroken part of a line, or each dash, is drawn with one call to `DrawPolyline`. This was added to `guie` to use much less memory than drawing each short piece separately.

Dragging is in `drag.go`: `OnDrag` takes a function that names the chosen times, and one that is called at the end. `Graphs` uses it for zooming.

Notes are in `marks.go`. `SetMarks` puts a `Mark` on a line, or at the top of the chart, and its text goes in the box that `drawTooltip` draws. `OnClick` reports clicks: `target` finds the mark within reach of the mouse, or else the nearest line. The same function chooses what is shown when pointing, so a click is always about what is shown.

`Legend` names the series by colour, and wraps onto more lines if needed. Clicking an item hides it, and pointing at it fades the others (`Chart.Highlight`).

## 19. The login, and starting at login

**In short:** The Tapo password is kept in the operating system's own password store, not in the database, the log or a command line. If recording should go on, the recorder is registered as a program that starts when the user logs in to the computer.

### The Tapo login (`internal/creds`)

| System | Where it is saved |
|---|---|
| Windows | Credential Manager |
| macOS | Login Keychain |
| Linux | The desktop's Secret Service |

`Load` first looks at `TAPO_USERNAME` and `TAPO_PASSWORD`, and then in that store. `Save` saves a login. `Get` also asks in a terminal, and is only used by `tapoprobe`.

The recorder loads the login itself. The window never passes it on.

### Starting at login (`internal/autostart`)

`Get`, `Set` and `Remove` manage one command:

| System | How |
|---|---|
| Windows | A value in the registry key `HKCU\Software\Microsoft\Windows\CurrentVersion\Run` |
| macOS | A file in `~/Library/LaunchAgents` (the `agent` type) |
| Others | Not supported |

There is no separate setting for "Keep recording when this window is closed": it is on if the login command exists and is for this database (`application.kept`). So what the checkbox shows can never differ from what will happen.

`followMove` corrects the command in two cases: if there is no longer a program at its path, or if this program has just upgraded the database, which makes the older one unable to open it. `movedCommand` has the logic.

`keepsFrom` decides whether this copy of the program can be started at login. It can't with `go run`, which deletes the program afterwards, or on macOS outside a real app bundle.

## 20. Goroutines and locks

**In short:** Many things happen at once, but each piece of data has one clear owner. The main loops own most of it, and other goroutines hand their results over instead of changing it themselves.

### In the recorder

| Goroutine | Number | What it does |
|---|---|---|
| Main loop | 1 | `recorder.Run`. Owns `polls`, the alert checkers and `backups` |
| Poller | 1 for each plug | Polls, writes live values, adds to the history, fills gaps |
| Request | 1 for each request to a plug | Can be abandoned if the plug doesn't answer |
| Search | At most 1 | Looks for plugs, and returns the result over a channel |
| Backup | At most 1 | Makes a backup |
| Tray | 1, on its own system thread | Owns the tray window |

### In the window

| Goroutine | What it does |
|---|---|
| UI | Owns every widget and everything in `internal/ui` |
| `Watcher.Run` | Reads the database every second |
| `Async` work | Loads and saves, one for each request |
| Restore | Replaces the database |

### Locks

| Lock | Protects |
|---|---|
| `recorder.mu` | Problems to show in the window |
| `alerts.mu` | Minutes and answers handed over by the pollers |
| `history.Recorder.mu` | Unfinished minutes |
| `Tray.mu`, `Tray.wantMu` | See section 14 |
| `opener.mu` | Starting the app only once |
| `tapo.db.lock` | One recorder for each database, across processes |

The pollers don't check alert rules themselves. They only add to a queue under `alerts.mu`, and the main loop does the rest. So the checkers need no lock.

## 21. What happens when something goes wrong

**In short:** The recorder is meant to run for months without attention. A problem in one part should not stop the others, and the user should be able to see it.

| Problem | What happens |
|---|---|
| A plug can't be reached | Its status shows that. Polling goes on, and a search runs every minute in case it has moved |
| A plug rejects the login | Its status shows that. With TPAP it is not polled again until the recorder restarts, for example after changing the login. With KLAP it is tried again at each poll |
| No plugs are found | The window says so, and the search goes on |
| macOS may be blocking the network | `maybeBlocked` recognises the error, and the window says which setting to change |
| A minute can't be saved | That minute is lost, the window shows it, and recording goes on |
| The recorder ends unexpectedly | The window starts it again, up to 3 times in a row |
| The recorder can't start | The reason is in `recorder.log`. If it is the login, the window shows it too |
| A backup fails | It is tried again after an hour. The Data tab says why, and the main window warns after 7 days |
| An alert can't be saved | The notification still appears, once |
| Notifications are switched off in Windows | The Alerts tab says so |
| The tray icon can't be made | It is logged, and recording goes on |
| The database is damaged or too new | The window says so, and offers to restore a backup |
| The computer sleeps | Alerts about missing plugs don't count that time. The energy used meanwhile is filled in from the plug's own history |
| Nothing records for a while | The same, for up to 8 days back. Without that history, the energy is spread evenly, and what was used before a midnight in the gap is missing |

The log only records changes, such as a plug going missing and coming back. It would fill up quickly if it recorded every failed poll.

## 22. Building, testing and releasing

**In short:** `make build` builds for this computer and `make test` runs the tests. GitHub builds a Windows version at every push to `main`. Pushing a tag such as `v1.2.0` also builds macOS and makes a release.

### Make targets

| Command | What it does |
|---|---|
| `make build` | Builds both programs into `bin/` |
| `make build-all` | Builds for Windows, Linux and macOS, on Intel/AMD and ARM |
| `make run ARGS="-sim"` | Runs the app, here with simulated plugs |
| `make test`, `make check` | The tests, and those with `go vet` |
| `make race` | The tests with the race detector. Needs a C compiler |
| `make lint` | golangci-lint, for the code of every system. The first time, it builds the version that is set in the Makefile |
| `make app` | The macOS app bundle, on a Mac only |
| `make package-windows`, `make package-macos` | The zip files to download |
| `make resources` | Renews the icon inside `tapo.exe` after a change |

Windows builds of `tapo` are linked with `-H=windowsgui`, so that no console window opens. The `.syso` files in `cmd/tapo` hold the icon and name, and `go build` includes them automatically.

`version.String` returns the release version, which the Makefile sets when linking. For other builds it is the commit, with `+` if there were changes since.

### Tests

The tests need no plugs and no login. The main techniques:

- **Stand-ins for interfaces and functions**, such as `monitor.Device` and those in `recorder.Config`.
- **Real SQLite databases** in temporary folders, as the SQL is an important part of what is tested.
- **The program as its own recorder.** `TestMain` in `cmd/tapo` lets the test program run as the recorder, so tests start and stop real processes with simulated plugs. The credential store is always a stand-in.
- **A made-up clock** (`testing/synctest`) where the code waits, such as between searches for plugs. Minutes then pass at once.
- **Time as an argument.** Functions such as `graph.Load`, `alert.Reach.Check` and `backup.Make` are given the time, so tests can choose any date, including changes of daylight saving time.
- **System-specific code split from logic.** `traymenu` and the macOS `agent` are tested on every system.

### GitHub Actions (`.github/workflows/build.yml`)

| Job | When | What |
|---|---|---|
| `test-windows` | Push to `main`, or a tag | Vet and tests on Windows |
| `lint` | The same | `make lint` |
| `build-windows` | The same | Builds the Windows zip on Linux, and runs the race detector |
| `build-macos` | Tags only | Tests and builds the macOS app |
| `release` | Tags only | Makes the release with both zips |

macOS runners cost much more, so that job only runs for a tag, and after everything else has passed.

## 23. Where to make common changes

**In short:** This is a list of starting points. In most cases the compiler or a test points out what was forgotten, but not always.

**Store something new.** Add a migration at the end of `migrations` in `internal/store/store.go`, never change an existing one, and add functions to `Store`. `TestUpgradeFromEveryVersion` fails until it also covers the new version. If the window uses them, add them to `ui.Source`. Remember that older versions of the app can't open the database after that.

**Record another value from the plugs.** Add it to `plug.Usage` or `plug.Meter`, then to `history.minute`, `store.Minute`, and `Save` and `Minutes`. To show it live, also change `store.Live`, `liveOf` and `statusOf`.

**Support another model of plug.** Change `Found.HasEnergyMonitoring`, and check with `tapoprobe` which values it reports.

**Add a kind of alert rule.** Add a `Kind` with a new number, handle it in `Checker.Add`, `Rule.Describe` and `Rule.Text`, and add it to `ruleKinds` in `internal/ui/rule.go`.

**Add a range to the graphs.** Add a `Range` and its entry in `ranges` in `internal/graph/graph.go`. The dropdown follows by itself. If it doesn't end now, also change `View.fixed`, `View.WholeDay` and `View.ShowsNow`.

**Add a tab.** Make a struct with `Widget`, and `SetActive` if it loads data. Add it in `NewWindow`. Note that `OnChange` there uses the tabs' numbers.

**Change how costs are calculated.** Change `use` or `usageAndSpans` in `internal/graph/graph.go`, or `Book.At` in `internal/price`. Everything that shows a cost uses these.

**Try something without real plugs.** `go run ./cmd/tapo -sim` uses simulated plugs and a temporary database, and leaves the real history alone.
