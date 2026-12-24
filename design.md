# TAPO

## AIM

Integrate with Tapo P110M Matter Smart.
Use the Go language.
UI package should be github.com/kpfaulkner/guie

## Milestones

M0. Explore/search to determine if it is possible to integrate with the Tapo P110M Matter Smart monitor. Want to be able to get energy readings from multiple Tapo devices.

M1. Basic skeleton (UI).
M2. Add SQLite DB (modernc.org/sqlite) for storing readings per device so we have history. Need to determine how frequent we need to query devices.
M3. Allow generating of graphs:
  1) Per device, show Current, Total kWh today, Total kWh this month
  2) Across all devices, show combined current, total today, total month
  3) Allow limiting of time range...  show last hour, day, week, month

M4. Background recorder on the same PC, so history has no gaps while the app is closed. Until then, readings are only recorded while the app is running. Includes saving the credentials (M5), which it needs.
M5. Allow saving of tapo credentials. Not super concerned about security but any secure local storage options will be appreciated.
M6. Allow user to enter time ranges and prices. For example, might specify:
   - between 00:00 and 05:00 the price per kWh is $0.027
   - between 5:00 and 12:00 the price per kWh is $0.051
   etc...  this way we can determine how much each device is costing us (and total)
M7. On the graph page... allow all plugs to be displayed at once so it's easier to compare. Make "All Plugs" show every plug at the same time (graphs overlapping) but add a new "Combined" which is basically what "All Plugs" is now.

## Milestone designs

### M0: read energy data from multiple P110Ms

**Status:** login and readings confirmed on a real P110M (firmware 1.4.1, TPAP). Remaining checks are below. Research and alternatives are in [docs/m0-findings.md](docs/m0-findings.md).

#### Approach

Talk to each plug directly over the LAN using its local HTTP API, through `github.com/insomniacslk/tapo` (v1.2.0, MIT). Matter is the fallback if the local API doesn't work out.

The package was chosen because it supports both login protocols used since firmware 1.4.0. The plug's protocol depends on "Third-Party Compatibility" in the Tapo app: KLAP when on, TPAP when off.

#### Structure

| Part | Purpose |
| --- | --- |
| `internal/plug` | Finds plugs, logs in, reads energy data. Wraps the tapo package so the UI never uses it directly. |
| `cmd/tapoprobe` | Command-line tool to prove M0 on real plugs. |

`internal/plug` provides:

- `Discover(ctx)`: lists the Tapo devices on the network. No login needed.
- `NewClient(host, credentials)`: one client per plug.
- `Client.Info(ctx)`: name, model, firmware, on/off state.
- `Client.Read(ctx)`: one energy reading.

#### Use of the tapo package

We use its KLAP and TPAP sessions (`NewKlapSession`, `NewTpapSession`), not its higher-level `Plug` type, because:

- `Plug` has no call for `get_emeter_data`, which provides voltage and current.
- `Plug` can fall back to the oldest login protocol, which doesn't authenticate the device.

Discovery is our own code: the package's version stops at the first reply it can't parse.

#### Data

| Method | Values |
| --- | --- |
| `get_energy_usage` | Power (mW), energy today and this month (Wh), runtime today and this month (minutes) |
| `get_emeter_data` | Power (mW), voltage (mV), current (mA), energy (Wh) |

A reading combines both. If a plug supports only one, the reading contains just that part.

#### Behaviour

- **Login:** try TPAP, then KLAP. The session is reused between readings.
- **Multiple plugs:** each is polled independently, so one failing or slow plug doesn't hold up the others.
- **Errors:** if a plug can't be reached or its session expires, log in again on the next poll.
- **Rejected credentials:** if a TPAP login is rejected, stop polling that plug, as repeated failures can lock it.
- **Credentials:** the Tapo account email and password, from `TAPO_USERNAME` and `TAPO_PASSWORD`, the saved login (M4), or a prompt in `tapoprobe`.

#### Done when

- [x] `tapoprobe` logs in to a real P110M using the tapo package.
- [ ] It reads at least two plugs in the same run.
- [ ] Power and today's energy match the Tapo app.
- [ ] It keeps polling for an hour, including after a plug is unplugged and reconnected.

#### Open questions

None. Discovery finds all three of our plugs, and all use TPAP. The one read so far has firmware 1.4.1.

### M1: basic UI skeleton

**Status:** uses real plugs by default, or simulated ones with `-sim`.

Run it with `go run ./cmd/tapo`. It discovers plugs, or uses the IP addresses given as arguments.
The login is described under M4. The `-interval` flag sets the time between readings (default 5s).

#### Structure

| Part | Purpose |
| --- | --- |
| `cmd/tapo` | Starts the app, or the recorder (M4). |
| `internal/ui` | The main window, built with guie: totals above a sortable table with a row per plug. |
| `internal/monitor` | Polls each plug independently and reports its latest status. |
| `internal/creds` | Gets the account credentials, for both programs. |
| `internal/sim` | Simulated plugs: steady, variable, switched off, and one that drops offline for 15s of every 45s. |

`monitor.Device` is the interface between them. `plug.Client` and the simulated plugs both fit it.

Polling runs in the background. Updates reach the window through guie's `App.Do`, as widgets may only be used from the UI goroutine.

#### Behaviour

- An unreachable plug shows no live values and is left out of total power. Its last known energy totals stay visible and still count towards today's total.
- A plug that rejects the login shows "Login rejected" and is not polled again.
- Rows keep their place as readings change. Click a column header to sort again.

guie is pinned to a commit on `main`, as the latest tag (v0.0.3) is 18 commits behind.

#### Not included yet

- Reading history and charts.
- Switching plugs on and off.

### M2: store reading history

**Status:** built and tested with simulated plugs. Remaining checks need the real plugs.

#### How often to query and store

Keep polling every 5s for the live view, but store one row per plug per minute.

| Stored | Rows per year, 3 plugs | Rough size |
| --- | --- | --- |
| Every 5s poll | 19 million | 1 GB or more |
| One per minute | 1.6 million | 100 MB |

One-minute rows are detailed enough for the shortest graph in M3 (an hour, so 60 points). Nothing is deleted for now.

#### Structure

| Part | Purpose |
| --- | --- |
| `internal/store` | Opens the SQLite database (`modernc.org/sqlite`, which needs no cgo), creates the tables, saves and queries readings. |
| `internal/history` | Combines each plug's polls into one-minute rows and passes them to the store. |
| `internal/plug` | `Info` gains the plug's MAC address, from `get_device_info`. |
| `cmd/tapo` | Sends each status to both the window and `internal/history`. |

`internal/store` and `internal/history` don't depend on the UI, so the background service (M4) can use them too.

#### Tables

`device`: one row per plug.

| Column | Meaning |
| --- | --- |
| `id` | Primary key |
| `mac` | Identifies the plug, unique. The IP address isn't used, as the router can change it. |
| `name`, `model` | Latest values from the plug |

`reading`: one row per plug per minute. The primary key is `device_id` and `minute`.

| Column | Meaning |
| --- | --- |
| `device_id` | The plug |
| `minute` | Start of the minute, Unix seconds (UTC) |
| `samples` | Number of polls combined |
| `power_avg_mw`, `power_max_mw` | Average and peak power |
| `voltage_avg_mv`, `current_avg_ma` | Averages, null if the plug doesn't report them |
| `today_wh`, `month_wh` | The plug's own totals at the last poll of the minute, null if not reported |

#### Behaviour

- **Recording:** only while the recorder is running (see M4). The plug keeps counting while it is not, so its totals are right again at the next poll, but the power history has a gap.
- **Failed polls:** not stored. A minute with no successful poll has no row, which is different from a row with 0 W.
- **Stopping:** the unfinished minute is saved. If recording starts again within that minute, the new polls are merged into the same row, using `samples` to weight the averages.
- **Location:** `tapo/tapo.db` in the user's config directory (`%AppData%` on Windows). A `-db` flag overrides it.
- **Simulated plugs:** `-sim` only saves to a temporary database unless `-db` is given, so fake readings can't end up in the real history.
- **Database errors:** shown in the window. Live readings carry on. A minute that can't be saved is dropped, not retried.
- **Credentials:** never stored in the database.

#### Done when

- [ ] Readings from all three plugs are stored each minute and are still there after a restart.
- [ ] A plug that changes IP address keeps its history.
- [ ] Unplugging a plug leaves a gap, not zeros.

### M3: graphs

**Status:** built and tested with simulated readings. Remaining checks need the real plugs.

"Current" in the milestone means power now, in watts, not electrical current in amps.

#### What is shown

A Graphs tab beside the existing table, with two dropdowns: the time range, and which plug (or all plugs).

| Part | One plug | All plugs |
| --- | --- | --- |
| Figures | Power now (W), kWh today, kWh this month | The same, added up |
| Power graph | Line of average power (W) | Line of combined power (W) |
| Energy graph | Bars of energy used (kWh) | Bars of combined energy (kWh) |

The figures always show now, today and this month. The time range only changes the graphs.

#### Structure

| Part | Purpose |
| --- | --- |
| `internal/store` | Queries for average power and daily totals. |
| `internal/graph` | Works out the points and bars for a time range. |
| `internal/chart` | Draws line and bar charts. Knows nothing about plugs. |
| `internal/ui` | The Graphs tab. |

#### Time ranges

Each range ends now. Rows are grouped in the query to keep graphs readable and quick to draw.

| Range | Power: one point per | Energy: one bar per |
| --- | --- | --- |
| Last hour | 1 minute | 5 minutes |
| Last day | 5 minutes | hour |
| Last week (7 days) | 30 minutes | day |
| Last month (30 days) | 2 hours | day |

Hours and days on the graphs are in local time. Bars are whole hours or days, except the last, so the last week is today and the 6 days before it.

#### Calculations

- **Combined power:** average each plug within a point first, then add the plugs together. Adding raw rows would be wrong when plugs have different numbers of rows.
- **Energy per bar:** the increase in `today_wh` between readings. When it drops, the plug has started a new day, so the new value is the increase. The same applies if the date changed during a gap of over 10 minutes, as the new day's total can already be higher.
- **Energy used while nothing was recorded:** spread over the gap, as described under M6. Energy from before a midnight that was missed can't be placed on a day, so it's left out of the bars.
- **Small bars:** the plug counts whole Wh, so 5-minute bars are coarse for small loads. A 6 W load uses only 0.5 Wh in that time.

#### Drawing

guie has no chart widget, but its `CanvasWidget` is meant for this and provides lines, rectangles and text. Our own small line and bar charts go in `internal/chart`, so no charting package is needed.

- Gaps in the data break the line instead of dropping to zero.
- If only some plugs have data for a point, the combined line shows the sum of those plugs.
- Hovering shows the time and value.
- Colours follow the guie theme.
- Queries run in the background and reach the window through `App.Do`. Graphs refresh once a minute, when new rows arrive, but only while the tab is showing.

#### Done when

- [ ] Every range works for one plug and for all plugs.
- [ ] Today's and this month's kWh match the Tapo app.
- [ ] A period with the app closed shows as a gap in the power graph.

### M4: background recorder

**Status:** built and tested with simulated plugs. Remaining checks need the real plugs. It includes the saved login from M5, as a program without a window can't ask for the password.

The recorder runs on the same Windows PC as the app. It's the only program that talks to the plugs. The app becomes a viewer: it shows what the recorder writes to the database.

#### How it runs

The recorder is the same program as the app, started with `tapo -record`, and has no window. It's an ordinary program that starts when the user logs in, not a Windows service:

| | Starts at login (chosen) | Windows service |
| --- | --- | --- |
| Records before anyone logs in | No | Yes |
| Install | No admin rights needed | Needs admin rights |
| Database and saved password | Same user as the app, so both just work | Runs as another account by default, so both need to move somewhere shared |

The cost is a gap between a restart and the next login. Logging out also stops recording, but locking the PC doesn't. If that turns out to matter, the recorder can be wrapped in a service later.

Nothing is recorded while the PC is off or asleep.

#### Turning it on

A checkbox in the app: **Keep recording when this window is closed**. It's off until the user ticks it.

| | Off | On |
| --- | --- | --- |
| Opening the app | Starts the recorder if it isn't running | The same |
| Closing the app | Stops the recorder | Leaves it running |
| Logging in to Windows | Nothing | Starts the recorder |

The app always works through the recorder, so there is one way of polling and recording, not two. With `-sim` the recorder uses simulated plugs and, unless `-db` is given, a temporary database that is deleted on closing.

The checkbox is stored only as the login entry, so it applies to the database it was ticked for. `-interval` and any IP addresses in use at that moment are kept too.

Starting at login uses the `HKCU\Software\Microsoft\Windows\CurrentVersion\Run` registry key. It needs a fixed path, so the checkbox is disabled under `go run`, which builds to a temporary directory.

#### Structure

| Part | Purpose |
| --- | --- |
| `internal/recorder` | Finds the plugs, runs `internal/monitor` and `internal/history`, writes live values. Also the app's side: starting, following and stopping the recorder. |
| `internal/autostart` | Adds and removes the registry entry. Does nothing on other systems. |
| `internal/store` | The new tables below, and an upgrade from version 1 that keeps the history. |
| `internal/creds` | Saves the login in the system's credential store. |
| `internal/ui` | The login form and the checkbox. |
| `cmd/tapo` | `-record` runs the recorder. Without it, starts the recorder and shows the window. |

#### Tables

`live`: one row per plug, cleared when the recorder starts and overwritten at every poll. This is how the 5s readings reach the app, as `reading` only has whole minutes.

| Column | Meaning |
| --- | --- |
| `address` | The plug's current IP address |
| `mac`, `name`, `model` | The plug, empty until it has been read once |
| `polled_at` | Time of the last poll |
| `problem` | Empty, `unreachable` or `rejected` |
| `is_on`, `power_mw`, `voltage_mv`, `current_ma`, `today_wh`, `month_wh` | Values from the last successful poll |

`recorder`: a single row.

| Column | Meaning |
| --- | --- |
| `seen_at` | When the recorder was last alive (updated every second), or 0 if it has ended |
| `message` | A problem to show in the app, such as no plugs found |
| `stop` | Set by the app to ask the recorder to finish |

#### Behaviour

- **One recorder at a time:** it holds a lock on a file beside the database. A second one exits straight away. Windows releases the lock if the recorder crashes.
- **Finding plugs:** discovery runs at startup and then every 5 minutes, every minute while a plug can't be reached, or every 15s while there are none. Plugs are matched by MAC address, so new plugs and changed IP addresses are picked up without a restart. If the network isn't ready at login, it keeps trying.
- **Fixed addresses:** `-interval` and IP addresses are passed to the recorder. If any addresses are given, discovery is off. A recorder that is already running keeps the options it was started with.
- **Rejected login:** that plug isn't polled again until the credentials change or the recorder restarts. Changing the credentials in the app restarts the recorder.
- **Recorder stops unexpectedly:** if `seen_at` is over 15s old, the app says so, shows no live values, and starts the recorder again. It gives up after 3 failures in a row and shows the reason.
- **Stopping:** when asked, it saves the unfinished minute and exits. If Windows shuts down or logs out, up to a minute of power history is lost. Energy isn't, as the plug keeps its own count.
- **Waking from sleep:** the sleep shows as a gap, and polling carries on.
- **Problems:** logged to `recorder.log` beside the database, as there is no console. It starts again at 1 MB, keeping one old file. Credentials are never logged.
- **Login:** asked for in the window the first time, then saved in Windows Credential Manager. `TAPO_USERNAME` and `TAPO_PASSWORD` are used instead if set.
- **Updating:** Windows won't replace `tapo.exe` while the recorder is running, so `make build` needs it stopped first. `tapo -stop` does that.

#### Not included

- Recording on another machine. That needs a network API, as SQLite files don't work reliably over network shares.
- Recording before login, as above.

#### Done when

- [ ] With the checkbox on, closing the app for 10 minutes leaves no gap in the graphs.
- [ ] After a restart and login, recording starts without opening the app.
- [ ] With the checkbox off, closing the app leaves no `tapo.exe` running.
- [ ] Ending the recorder in Task Manager while the app is open gets it started again.
- [ ] A plug added, or given a new IP address, is picked up within about 5 minutes.
- [ ] History recorded before M4 is still there.
- [ ] It runs for a week without its memory use growing.

### M6: prices and costs

**Status:** built and tested with made-up readings. Remaining checks need the real plugs and prices. Uses the history from M2, so past usage gets a cost too.

#### Entering prices

A **Prices** screen, opened from the Costs tab, holds a list of times of day, each with a price per kWh:

| From | To | Price per kWh |
| --- | --- | --- |
| 00:00 | 05:00 | $0.027 |
| 05:00 | 12:00 | $0.051 |
| 12:00 | 00:00 | $0.040 |

- Only **From** and the price are entered. **To** is worked out from the next row, and the last row runs until the first one starts again. That way there can't be gaps or overlaps.
- One row is a flat price for the whole day.
- Times are local, to the minute. Two rows can't start at the same time.
- **Weekends:** ticking **Different prices at weekends** adds a second table for Saturday and Sunday, starting as a copy of the first. Unticked, the one table covers every day.
- The day changes at midnight. If a table's first row starts later than 00:00, the time before it uses the last row of the same table. So Saturday 00:00 to 05:00 always has a weekend price, even if Friday's last row started at 22:00.
- Prices are entered as they should be charged, so including any tax. Zero is allowed, negative isn't.

#### When prices change

The tables together are a price list. Each list has a date it starts from, so a new price doesn't change what earlier usage cost. **New prices from...** copies the list being shown and asks for the date. The first list also covers everything before its date, so existing history gets a cost.

Costs are worked out when shown, never stored. Correcting a mistake in a list therefore corrects its past costs too.

#### Showing costs

A **Costs** tab with a dropdown for the period: today, yesterday, this month or last month. These are calendar periods, unlike the graph ranges, so that they can be compared with a bill.

| Plug | Energy | Cost | Share |
| --- | --- | --- | --- |
| TV Corner | 12.000 kWh | $0.48 | 60 % |
| Will | 8.000 kWh | $0.32 | 40 % |

- Plugs are sorted by cost, highest first. The total is above the table, as the table can be sorted.
- The energy graph in the Graphs tab has a switch between kWh and cost, and its tooltip shows both.
- Without any prices, the Costs tab shows the energy and a button to enter them.
- Amounts show 2 decimals, or 3 below $0.10, as a small plug can cost less than a cent a day.

#### Calculating costs

Each increase in a plug's `today_wh` is multiplied by the price at that time. A plug's cost is the sum of its increases, and the total is the sum of the plugs, all rounded only when shown.

**Energy used while nothing was recorded** needs care, as the price may have changed during the gap:

| Gap | Before M6 | Since M6 |
| --- | --- | --- |
| Up to 10 minutes | Counted when recording resumes | The same |
| Longer, within one day | Counted when recording resumes | Spread evenly over the gap |
| Over midnight, the new day's part | Counted when recording resumes | Spread evenly from midnight to when recording resumes |
| Over midnight, the part before it | Unknown, left out | The same |

A plug's first ever reading is treated like a gap since midnight.

Spreading is an estimate, but a better one than putting it all at the moment recording resumes. The energy graph uses it too, so its bars always match the costs, and it no longer shows one tall bar after a gap. The power graph still shows the gap.

**Missing energy:** the plug's own `month_wh` shows how much it really used this month. If the recorded energy is more than 1% below that, the Costs tab says so, for example "Recorded 41.00 of 47.00 kWh", as the cost is too low by the same share. This will happen in the first month, which started before recording did.

#### Structure

| Part | Purpose |
| --- | --- |
| `internal/price` | Price lists: checking them, and finding the price at a given time. |
| `internal/store` | Tables for the prices, as a new migration. |
| `internal/graph` | Spreads energy over gaps, adds costs to the bars, and adds up energy and cost per plug for a period. |
| `internal/ui` | The Costs tab, the Prices screen and the graph switch. |

The recorder doesn't need to change, or to know about prices.

#### Tables

`price_list`: one row per list.

| Column | Meaning |
| --- | --- |
| `id` | Primary key |
| `starts_on` | First local date it applies to, as `2026-12-24`, unique |

`price`: one row per time of day, for weekdays and weekends separately.

| Column | Meaning |
| --- | --- |
| `list_id` | The list |
| `weekend` | 0 for the weekday table, 1 for the weekend table. A list without weekend rows uses its weekday table every day. |
| `start_minute` | Minutes after midnight, 0 to 1439 |
| `microdollars` | Price per kWh in millionths of a dollar, so $0.027 is 27000. Whole numbers avoid rounding errors. |

The primary key of `price` is `list_id`, `weekend` and `start_minute`.

#### Not included

- Different prices for single days of the week. Saturday and Sunday share a table.
- Public holidays, which count as the day of the week they fall on. Some plans charge weekend prices on them, so check the bill.
- Seasonal prices that repeat by themselves. They can be entered as a new list when each season starts.
- Daily supply charges, as they don't depend on any plug. The total is therefore less than the bill.
- Solar feed-in, tiered prices that depend on how much is used, and currencies other than dollars.

#### Done when

- [ ] The example prices above can be entered, and are still there after a restart.
- [ ] A cost worked out by hand from a plug's energy, on both sides of a price change, matches the Costs tab.
- [ ] The plugs add up to the total, and the cost bars for today add up to today's cost.
- [ ] With different weekend prices, energy used late on Friday and early on Saturday gets the right price on each side of midnight, and the same for Sunday to Monday.
- [ ] Prices starting tomorrow leave today's cost as it is.
- [ ] Closing the recorder for an hour over a price change splits that energy between both prices.
