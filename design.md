# TAPO

## AIM

Integrate with Tapo P110M Matter Smart.
Use the Go language.
UI package should be github.com/kpfaulkner/guie

## Milestones

M0 (done). Explore/search to determine if it is possible to integrate with the Tapo P110M Matter Smart monitor. Want to be able to get energy readings from multiple Tapo devices.

M1 (done). Basic skeleton (UI).
M2 (done). Add SQLite DB (modernc.org/sqlite) for storing readings per device so we have history. Need to determine how frequent we need to query devices.
M3 (done). Allow generating of graphs:
  1) Per device, show Current, Total kWh today, Total kWh this month
  2) Across all devices, show combined current, total today, total month
  3) Allow limiting of time range...  show last hour, day, week, month

M4 (done). Background recorder on the same PC, so history has no gaps while the app is closed. Until then, readings are only recorded while the app is running. Includes saving the credentials (M5), which it needs.
M5 (done). Allow saving of tapo credentials. Not super concerned about security but any secure local storage options will be appreciated.
M6 (done). Allow user to enter time ranges and prices. For example, might specify:
   - between 00:00 and 05:00 the price per kWh is $0.027
   - between 5:00 and 12:00 the price per kWh is $0.051
   etc...  this way we can determine how much each device is costing us (and total)
M7 (done). On the graph page... allow all plugs to be displayed at once so it's easier to compare. Make "All Plugs" show every plug at the same time (graphs overlapping) but add a new "Combined" which is basically what "All Plugs" is now.

M8 (done). Allow prices/costs to not just be weekday vs weekends... but also prices change for date ranges. eg. between 1st Jan to 30th March might be one set of prices... then April to July might be another set.   So allow the user to also define different sets of prices for different date ranges.
M9 (done). On graph page, allow the line graph to switch between average power (W) and cost.
M10. Support macOS, including recording in the background from login.
M11 (done). Back up the history automatically, restore it, and export readings and costs to CSV.
M12 (done). In graphs, allow use to select timerange (by clicking/dragging on graph) to filter down to specific time ranges. Ie zoom in on time ranges and have graphs/details redisplayed.
M13 (done). Alerts. A Windows notification when a plug does something worth knowing, by rules set for each plug. eg. the fridge has used almost nothing for 3 hours, the heater has been on for 4 hours, the washing machine has finished, or a plug can't be reached.
M14 (done). Compare periods. This month against last month for each plug, in kWh and dollars, and two periods on one graph.
M15 (done). Bill estimate. Include the daily supply charge, and show what the current bill is heading for.
M16 (done). Tray icon. Power now beside the Windows clock, a click to open the app, and a sign that recording works.
M17. macOS menu bar. The same as M16 for a Mac: power now in the menu bar, with a menu to see each plug and open the app.
M18 (done). Build with GitHub Actions. Windows on every push to main, macOS only when a tag is created, to limit the cost.
M19 (done). In Windows (unsure about MacOS) there is no icon for the application (in the task bar)
M20 (done). When app loads it checks the database and any timeframes where data is missing for a tapo device, it queries the device for historical information (hour by hour). I want to be able to use this to catch missing data when application is not running. 
M21 (done). In the time dropdown of the graphs, add "Today" and "Yesterday", from 00:00 to 23:59 of those days.
M22 (done). Click on a line in the graph to add a note at that time, to help narrow down what was happening at that point.
M23 (done). Show the peak power in the line graph as well as the average, as short spikes look lower in longer ranges.

## Milestone designs

### M0: read energy data from multiple P110Ms

**Status:** done. Login and readings confirmed on a real P110M (firmware 1.4.1, TPAP). Remaining checks are below. Research and alternatives are in [docs/m0-findings.md](docs/m0-findings.md).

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
- **Rejected credentials:** if a TPAP login is rejected, stop polling that plug, as repeated failures can lock it. With KLAP the password is checked on our side, so a wrong one is shown as rejected too, but polling goes on.
- **Credentials:** the Tapo account email and password, from `TAPO_USERNAME` and `TAPO_PASSWORD`, the saved login (M4), or a prompt in `tapoprobe`.

#### Done when

- [x] `tapoprobe` logs in to a real P110M using the tapo package.
- [x] It reads at least two plugs in the same run.
- [ ] Power and today's energy match the Tapo app.
- [ ] It keeps polling for an hour, including after a plug is unplugged and reconnected.

#### Open questions

None. Discovery finds all three of our plugs, and all use TPAP. The one read so far has firmware 1.4.1.

### M1: basic UI skeleton

**Status:** done. Uses real plugs by default, or simulated ones with `-sim`.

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
- A plug that rejects the login shows "Login rejected" and, with TPAP, is not polled again.
- Rows keep their place as readings change. Click a column header to sort again.

guie is pinned to a commit on `main`, as the latest tag (v0.0.3) is 18 commits behind.

#### Not included yet

- Reading history and charts.
- Switching plugs on and off.

### M2: store reading history

**Status:** done. Recording confirmed on five real plugs. Remaining checks are below.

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

- [x] Readings from all plugs are stored each minute and are still there after a restart.
- [ ] A plug that changes IP address keeps its history.
- [ ] Unplugging a plug leaves a gap, not zeros.

### M3: graphs

**Status:** done. Tested with simulated readings. Remaining checks need the real plugs.

"Current" in the milestone means power now, in watts, not electrical current in amps.

#### What is shown

A Graphs tab beside the existing table, with dropdowns for the time range and for which plug (or all plugs, see M7).

| Part | One plug | All plugs |
| --- | --- | --- |
| Figures | Power now (W), kWh today, kWh this month | The same, added up |
| Power graph | Line of average power (W) | Line of combined power (W) |
| Energy graph | Bars of energy used (kWh) | Bars of combined energy (kWh) |

The figures always showed now, today and this month. Since M21 they are for the times in the graphs (see there).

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
| Last 24 hours | 5 minutes | hour |
| Last 7 days | 30 minutes | day |
| Last 30 days | 2 hours | day |

Hours and days on the graphs are in local time. Bars are whole hours or days, except the last, so the last 7 days are today and the 6 days before it.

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

**Status:** done. Recording confirmed on real plugs. Remaining checks are below. It includes the saved login from M5, as a program without a window can't ask for the password.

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
- **Rejected login:** with TPAP, that plug isn't polled again until the credentials change or the recorder restarts. Changing the credentials in the app restarts the recorder.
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
- [x] History recorded before M4 is still there.
- [ ] It runs for a week without its memory use growing.

### M6: prices and costs

**Status:** done. Tested with made-up readings. Remaining checks need the real plugs and prices. Uses the history from M2, so past usage gets a cost too.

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
- The energy graph in the Graphs tab has a switch between kWh and cost (see M9), and its tooltip shows both.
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
- Seasonal prices that repeat by themselves, which are M8.
- Daily supply charges, as they don't depend on any plug. The total is therefore less than the bill.
- Solar feed-in, tiered prices that depend on how much is used, and currencies other than dollars.

#### Done when

- [ ] The example prices above can be entered, and are still there after a restart.
- [ ] A cost worked out by hand from a plug's energy, on both sides of a price change, matches the Costs tab.
- [ ] The plugs add up to the total, and the cost bars for today add up to today's cost.
- [ ] With different weekend prices, energy used late on Friday and early on Saturday gets the right price on each side of midnight, and the same for Sunday to Monday.
- [ ] Prices starting tomorrow leave today's cost as it is.
- [ ] Closing the recorder for an hour over a price change splits that energy between both prices.

### M7: compare plugs on the graphs

**Status:** done. Tested with five made-up plugs. Remaining checks need the real plugs.

#### The dropdown

| Choice | Shows |
| --- | --- |
| All plugs | Every plug at once, each in its own colour. The choice when the app starts. |
| Combined | All plugs added up, which is what "All plugs" showed before |
| A single plug | That plug, as before |

The time range and the energy or cost switch work with all three. The figures at the top are totals for both All plugs and Combined.

#### All plugs

- **Power graph:** one line per plug, drawn over each other on the same axis. Gaps break each line separately.
- **Energy graph:** one bar per period as before, stacked, with a part for each plug. Overlapping bars would hide each other, and 5 bars side by side for each of 24 hours would be too thin to read. The full height still shows the total, so it matches Combined.

A thin gap in the background colour separates the parts of a bar. Parts are stacked in the same order in every bar, with the first plug at the bottom.

#### Legend

A row above the graphs has a coloured mark and name for each plug, and applies to both graphs.

- **Clicking a plug** hides or shows it, and its name is dimmed and crossed out while hidden. The axis then fits what's left. This matters because a heater at 2000 W flattens a 5 W plug onto the bottom line.
- **Pointing at a plug** makes it stand out by fading the others. This also helps when two lines are close, or two colours are hard to tell apart.
- Hidden plugs stay hidden until the app is closed, also after switching to another view. A bar's height then only covers the plugs shown.
- If the row is too long for the window it wraps onto another line.

#### Hovering

One box lists every plug shown at that time, highest first, with its colour mark, name and value, and the total at the bottom. A plug without readings then is listed as "No readings". On the energy graph each value has energy and cost, as before.

#### Colours

| Order | Colour | Order | Colour |
| --- | --- | --- | --- |
| 1 | `#338ced` blue | 5 | `#f2e52a` yellow |
| 2 | `#f08030` orange | 6 | `#2fb567` green |
| 3 | `#72eaf0` light cyan | 7 | `#f090d0` pink |
| 4 | `#d4209a` magenta | 8 | `#8a6a1e` brown |

- Colours are given out in the order plugs were first recorded, so a plug keeps its colour when others are hidden, renamed or added.
- Every pair was checked, not only neighbours, for full colour vision and for red-green colour blindness, and each colour for contrast on the app's background. They differ in lightness as well as in hue. The first set was only checked for neighbours, and its aqua and green were hard to tell apart. Names are always shown as well.
- There are no more than 8 colours, as more can't be told apart. From the 9th plug on, plugs are added up as a grey "Other plugs", and can still be chosen on their own.
- Combined and single plugs keep the current single colour.

#### Structure

| Part | Purpose |
| --- | --- |
| `internal/store` | `Devices` returns plugs in the order they were first recorded, which is the order for colours. Queries are for one plug at a time. |
| `internal/graph` | `Data` holds a series per plug, and `Combine` adds them up. |
| `internal/chart` | Draws several series: overlapping lines or stacked bars, faded or not, the longer hover box, and the legend. One series looks as it did before. |
| `internal/ui` | The dropdown, the colours, and which plugs are hidden. |

All plugs are loaded together, so hiding one, or switching between the views, doesn't read the database again. The database itself doesn't change.

#### Not included

- Remembering hidden plugs after a restart.
- Choosing the colours.
- Separate small graphs for each plug, each with its own axis. That would suit comparing the shape of very different loads, if hiding the big ones isn't enough.

#### Done when

- [ ] All plugs shows a line for each real plug, and each can be found from the legend.
- [ ] Combined shows the same as All plugs did before.
- [ ] Hiding the highest plug rescales the axis so that smaller ones can be read, and no colours change.
- [ ] For any bar, the parts add up to the same bar in Combined, in energy and in cost.
- [x] A month of five plugs loads in under a second (0.2s with made-up readings).

### M8: prices for different times of the year

**Status:** done. Tested with made-up prices, and the upgrade on a copy of the real database. Remaining checks need the real prices.

M6 allows prices to change on a date: a price list applies from its first day until the next list starts. M8 adds prices that depend on the time of year and come back every year, without entering them again.

#### Seasons

A price list is split into seasons. Each season has its own prices by time of day, and its own weekend prices if they differ.

| From | To | Prices |
| --- | --- | --- |
| 1 Jan | 31 Mar | First set |
| 1 Apr | 31 Jul | Second set |
| 1 Aug | 31 Dec | Third set |

- Only the first day of a season is entered. **To** is worked out from the next season, and the last one runs until the first one starts again. As with times of day, that way there can't be gaps or overlaps.
- So a year with prices for only January to March and April to July isn't possible: without a third season, the second runs until 31 December. The screen shows this, so it's easy to notice.
- Seasons have a day and month but no year, and repeat every year.
- A season can run over New Year, for example 1 November to 31 March.
- A list with one season has the same prices all year, which is how every list worked before M8.
- Two seasons can't start on the same day, and none can start on 29 February, as most years don't have one.

#### Seasons or a new price list

| What changes | What to use |
| --- | --- |
| Prices depend on the time of year | Seasons in one list |
| The energy company changes its prices | **New prices from...**, which copies the list with all its seasons |
| Prices for a date range that won't come back | **New prices from...** on its first day, and again on the day after it ends |

Each list has its own seasons, so changing next year's prices doesn't change what this year cost.

#### Entering seasons

The Prices screen has a row for seasons, between the list's start date and the prices:

- **One season:** the row says "Same prices all year", with an **Add a season** button.
- **More than one:** a dropdown shows the seasons by their dates, such as "1 Apr to 31 Jul". Beside it is **Remove this season**, and above the prices is the first day of the chosen season, as a day and a month.
- **Add a season** copies the prices being shown, as usually only some of them differ, and suggests a first day, which can be changed. The season that was already there starts on 1 January unless changed.
- The weekend checkbox and the tables below belong to the season being shown.
- The screen opens on the season that applies today.
- Switching between seasons keeps what has been typed. **Save** checks and saves the whole list. If something is wrong, it goes to the season with the problem.
- Switching to another list, or cancelling, asks first if there are unsaved changes, as there is more to lose.

#### Calculating costs

To find the price at a given time:

1. The list: the newest one that has started by that date, as in M6.
2. The season: the last one in that list to have started by that day of the year. Before the first season's day, it's the last season, carried over from the year before.
3. The weekday or weekend table, and then the time of day, as in M6.

- Seasons change at midnight, local time.
- A list that starts in the middle of a season uses that season from its first day.
- The first list also covers everything before it, with its seasons.
- The Costs tab and the cost graph didn't need changes. A month with a change of season in it adds up both parts at their own prices.

#### Structure

| Part | Purpose |
| --- | --- |
| `internal/price` | `List` holds seasons, and each `Season` holds its first day and the weekday and weekend tables. Checking and finding a price include the season. |
| `internal/store` | The changed table below, as migration 4. |
| `internal/ui` | The seasons on the Prices screen. |

The recorder and `internal/graph` didn't need to change.

#### Tables

`price` has a new column, which is also part of the primary key, after `list_id`:

| Column | Meaning |
| --- | --- |
| `season` | First day of the season as month and day, such as `04-01` |

SQLite can't change a primary key, so the migration copies the rows to a new table. Prices entered before M8 become a single season starting `01-01`, so all costs stay the same. A season always has at least one price, so it doesn't need a table of its own.

#### Not included

- Names for seasons, such as Summer. Their dates identify them.
- Seasons that start on a different date each year, such as the first Sunday of April. If daylight saving matters to a plan, use the nearest fixed date.
- Public holidays, daily supply charges and tiered prices, as in M6.

#### Done when

- [ ] The prices entered before M8 are still there, and last month's cost is unchanged.
- [ ] Three seasons with different prices can be entered, and are still there after a restart.
- [ ] Energy used on both sides of midnight at a change of season gets the right price on each side.
- [ ] A season over New Year gives the same prices on 31 December and 1 January.
- [ ] The same day gets the same price in two different years, without entering anything again.
- [ ] A new price list changes its seasons from its first day on, and leaves earlier costs as they are.

### M9: cost on the line graph

**Status:** done. Tested with made-up readings and prices. Remaining checks need the real ones.

The line graph can show cost instead of average power, for all plugs, combined or a single one, and for every time range.

#### What the line shows

The line shows what the plugs cost to run at that moment, in **cents per hour**: the average power times the price at that time. For example, 60 W at $0.25 per kWh is 1.5 cents per hour.

| Option | Why (not) |
| --- | --- |
| Cents per hour (chosen) | The cost version of power. It has the same meaning in every time range, and a change of price shows as a step in the line, even if the power stays the same. |
| Cost of each point | The numbers would depend on the range, as a point is 1 minute in the last hour but 2 hours in the last 30 days. The bars already show the cost of each period. |
| Running total | Always goes up, so it hides when the money is spent. Added later as another choice, see below. |

Cents, not dollars, because most plugs cost well under a dollar an hour: a 6 W plug would be $0.0015.

#### Choosing it

Each graph has its own dropdown, directly above it in place of its title:

| Graph | Choices |
| --- | --- |
| Line | Average power (W), Cost (cents per hour), Total cost so far ($) |
| Bars | Energy used (kWh), Cost ($) |

- The bars' dropdown was in the row at the top before M9. With both there, it wouldn't be clear which "Cost" belongs to which graph.
- They work separately, so power can be compared with the cost of the same hours.
- The row at the top keeps the time range and the plugs, which apply to both graphs.
- The app starts with power and energy, as before.

#### Behaviour

- **Hovering** shows both power and cost, whichever is chosen, for example "60.0 W, 1.5 cents/hour". With several plugs, the box lists them all, with the total at the bottom, as in M7.
- **Amounts** show 1 decimal, or 2 below 1 cent.
- **Gaps** break the line in the same places as for power.
- **Legend:** colours, hiding and fading work the same as for power.
- **Without prices**, the graphs stay on power and energy, with a note to enter prices in the Costs tab. Once there are prices, the graph changes to cost.
- Switching doesn't read the database again.

#### Total cost so far

Added after M9. The line starts from zero at the left edge of the graph and climbs to what the whole time range cost.

- It is based on the plug's own kWh count, like the bars and the Costs tab, not on average power.
- While nothing is used or recorded, the line stays flat instead of breaking. A plug's line starts at its first known use in the time range.
- In the last 7 and 30 days, it can differ from the bars added up: the line starts at this time of day 7 or 30 days ago, and the bars at a midnight. The last 24 hours can differ in the same way, by up to an hour.
- Hovering shows the total up to then, such as "$0.42 so far".

#### Calculating it

This is about cents per hour. All plugs pay the same price, so it only has to be worked out once for each point, and then multiplied by the power of each plug.

A price can change in the middle of a point, for example at 07:00 in a 2-hour point. The point then uses the average price over its minutes. This assumes even use within the point, which is close enough for a line. The last point only counts the minutes up to now.

The line won't match the cost bars exactly:

| | Line | Bars and Costs tab |
| --- | --- | --- |
| Based on | Average power | The plug's own kWh count |
| While nothing was recorded | A gap | Energy is spread over the gap (M6) |

The bars and the Costs tab are the ones to compare with a bill.

#### Structure

| Part | Purpose |
| --- | --- |
| `internal/graph` | `Data` also holds the average price for each point of the line. |
| `internal/chart` | Charts without a title of their own, as the dropdown takes its place. |
| `internal/ui` | The two dropdowns, and the cost of each point. |

`internal/price`, the database and the recorder didn't need to change.

#### Not included

- Remembering the choice after a restart.
- A "Cost now" figure beside "Power now".
- A line for the price itself.

#### Done when

- [ ] The line switches between power and cost for all plugs, Combined and a single plug, in every time range.
- [ ] A point worked out by hand, from its power and the price at that time, matches the hover box.
- [x] A steady load over a price change shows a step in the cost line, and none in the power line.
- [x] Switching one graph leaves the other as it was.
- [x] A month of five plugs still loads in under a second (0.2 to 0.3s with made-up readings).

### M10: macOS

**Status:** code written, and tested as far as possible on Windows. Not run on a Mac yet, so not done.

The app already builds for macOS, but has never been run on one. This milestone makes it work there as it does on Windows.

#### What is missing

| Part | On macOS before M10 |
| --- | --- |
| Reading plugs, graphs, costs, database | Should work as they are. The database goes in `~/Library/Application Support/tapo`. |
| Saved login | Should work. It goes in the login Keychain. |
| Starting and stopping the recorder with the app | Written, never run |
| Recording from login | Missing, so the checkbox is disabled |
| Permission to reach the plugs | Not handled. See below. |
| A program to open from Finder | Missing. The build is a bare file that opens in Terminal. |

#### Permission to reach the plugs

Since macOS 15, a program needs the user's permission to contact devices on the local network. That covers both finding the plugs and reading them. Without it, connections fail with "no route to host", which looks like a network fault.

Commands run in Terminal don't need it, but programs started at login do. So a bare recorder could work when tried by hand, and then record nothing after a restart.

Apple's advice for this is what shapes the rest of the design:

- The app has to be a proper app bundle with an identifier, so that macOS can ask once and remember the answer for the app and its recorder.
- The login entry has to name that app, using `AssociatedBundleIdentifiers`.
- The app should be signed, as the signature is how macOS recognises it.

Details are in [Apple's note TN3179](https://developer.apple.com/documentation/technotes/tn3179-understanding-local-network-privacy).

#### The app bundle

`make app`, run on a Mac, builds `bin/Tapo Energy Monitor.app`, to be moved to Applications.

- Its identifier is `com.github.kpfaulkner.tapo`. It must not change, or macOS treats it as another app.
- `Info.plist` includes the reason shown when macOS asks for network permission: "Finds your Tapo plugs and reads their energy use."
- It's signed on that Mac, by default without an Apple account ("ad hoc"). Apple only promises that the permission is remembered reliably with a certificate from Apple, so after a rebuild macOS may ask again. `make app SIGN="..."` uses a certificate instead.
- Before replacing it with a new build, close it and stop the recorder: `"/Applications/Tapo Energy Monitor.app/Contents/MacOS/tapo" -stop`.
- It's for use on the Mac that built it. Giving it to others would need a paid Apple developer account, which isn't included.

#### Recording from login

The checkbox works as on Windows. In place of the registry key, it writes a file, `~/Library/LaunchAgents/com.github.kpfaulkner.tapo.recorder.plist`, holding the same command with `RunAtLoad`. macOS runs it at the next login. Unticking the checkbox deletes the file.

- **Only from the app bundle:** the checkbox stays disabled for a bare program, as the permission wouldn't work.
- **Not while macOS runs it from a temporary place,** as it does with a downloaded app that hasn't been moved yet. The app then says to move it to Applications first.
- **If the app is moved:** opening it corrects the path in the login entry. This is added for Windows too. If there is still a program at the old path, opening a second copy changes nothing, unless that copy upgraded the database. The old program can't open it any more, so the new one takes over.
- **macOS shows a notice** that the app added a background item. It can be switched off in System Settings, under Login Items. The app can't see that, so its checkbox stays ticked, but opening the app still starts the recorder.
- **After a crash** it isn't restarted until the app is opened or the next login, as on Windows.

#### When permission is missing

If contacting the network fails with "no route to host" on macOS, the app shows: "macOS may be blocking access to your plugs. Allow Tapo Energy Monitor in System Settings, Privacy & Security, Local Network." A plug that is switched off can give the same error, so it's only shown if finding plugs fails that way, or if every plug does. The original error is in `recorder.log`.

The recorder keeps trying, so it carries on once permission is given. That also avoids a known macOS bug where the question isn't shown for programs that stop straight away.

#### Structure

| Part | Purpose |
| --- | --- |
| `internal/autostart` | A macOS version that reads, writes and deletes the file. Creating and reading its text is plain code, so it's tested on every system. |
| `internal/recorder` | The permission message. |
| `cmd/tapo` | When the checkbox is available, and correcting a path that has moved. |
| `build/macos` | `Info.plist` and the icon. |
| `Makefile` | `make app`. |

The database, the graphs and the prices don't need to change. Each computer has its own history, as the database isn't shared.

#### Not included

- Moving the history from Windows to a Mac. Copying `tapo.db` with both recorders stopped should work.
- A menu bar icon.
- Recording while the Mac is asleep, which includes a laptop with its lid closed. That's a gap, as on Windows.
- Recording from login on Linux.

#### Done when

Without a Mac:

- [x] The login file is written, read back and deleted correctly in tests, including paths with spaces.
- [x] The message shows in the right cases, in tests with made-up errors.
- [x] `make app` puts the app together, tried on Windows without the signing.
- [ ] Windows works as before. The tests pass and the app runs with simulated plugs. Still to check with real ones.

On a Mac:

- [ ] `make app` builds and signs the app.
- [ ] The app opens from Applications, finds the plugs after permission is given, and shows readings.
- [ ] The login is saved, and isn't asked for the next time.
- [ ] With the checkbox on, closing the app leaves the recorder running and still reading the plugs, with no icon in the Dock. The app opens again while it runs.
- [ ] After a restart and login, readings are recorded without opening the app.
- [ ] With the checkbox off, closing the app stops the recorder, and nothing starts at the next login.
- [ ] Refusing permission shows the message, and allowing it afterwards starts the readings.

### M11: backup and export

**Status:** done. Tested with simulated plugs, and with a copy of the real history. Remaining checks are below.

All history and prices are in one file on one PC. This milestone keeps copies of it, puts one back when needed, and exports readings for use in a spreadsheet.

#### The Data tab

A fourth tab, **Data**, beside Costs:

| Section | Contents |
| --- | --- |
| Backup | A checkbox "Back up every day", the folder with a **Change** button, when the last backup was made, **Back up now**, and **Restore...** |
| Export | What to export, the period, and **Export...** |

#### Daily backup

- **On by default**, to a `backups` folder beside the database. That protects against a damaged file or a mistake, but not a failed disk, so the tab suggests choosing a folder on another drive or one that syncs, such as OneDrive.
- **Made by the recorder,** as it's the program that is always running. It makes one when the newest is over a day old, including soon after it starts, but not before there are any readings. The app only shows the result, and passes on "Back up now" through the database, as it does for stopping the recorder.
- **A proper copy:** just copying `tapo.db` isn't safe, as the newest readings are often still in `tapo.db-wal`. SQLite's `VACUUM INTO` makes a complete, single file while recording goes on.
- **Checked before it counts:** the copy is made beside the database and checked with SQLite's `quick_check`. It's then compressed into the backup folder under a temporary name, read back, and only then given its real name. A folder that syncs only gets the finished file. An unfinished backup can't be mistaken for a good one.
- **Named by database, computer and local date and time,** such as `tapo-DESKTOP-1a2b-2026-12-25-0930.db.gz`. The four characters stand for the computer and the place of the database. So several databases or computers can share a folder, and only delete their own backups. Up to v0.1.0 the names were like `tapo-2026-12-25-0930.db.gz`. Those are still cleaned up.
- **Contents:** all readings and prices. The Tapo login isn't in the database, so it isn't in the backup.

Measured with made-up readings, for five plugs and a full year:

| | |
| --- | --- |
| Making and checking a copy | Under 1s |
| Size | 78 MB, or 30 MB compressed |
| Compressing | 2.5s |

#### How many are kept

The newest backup of each of the last 7 days that have one, and the first of each of the last 3 months. Every backup holds the whole history, so older ones only matter if a problem goes unnoticed. After a year that's up to 10 files and about 0.3 GB.

- Only files with the app's own naming are ever deleted, and only after a new backup has succeeded.
- **Nothing is deleted if the new backup has fewer readings than any of the others.** Each backup holds its number of readings, so they don't have to be unpacked. History only grows, so that means something is wrong, such as a new empty database in place of the old one. The tab says so. It also happens after restoring an old backup, until the history has caught up.
- Each computer needs a folder of its own, as the names don't say which one a backup is from.

#### When a backup fails

For example, if the drive is unplugged or full. A chosen folder that is missing isn't created, as it may be on a drive that isn't connected. The recorder carries on recording, tries again every hour, and writes the reason to `recorder.log`. The Data tab shows the problem. If there has been no backup for 7 days, it's also shown on the Plugs tab, as few people would look in the Data tab.

#### Restore

1. **Restore...** opens a file dialog in the backup folder. It takes backups, and also plain `.db` files, such as one set aside by an earlier restore.
2. The app unpacks the file to a temporary one and checks it: that it's undamaged, is a database of this app, and isn't from a newer version. A backup from an older version is upgraded as usual.
3. It then asks, giving the dates: "Restore this backup? It has readings from 1 Mar 2026 to 24 Dec 2026, and replaces all history and prices."
4. The recorder stops, the current database is renamed to `tapo-before-restore-<date and time>.db`, the backup takes its place, and the recorder starts again.

- The current database is never deleted, so a restore can be undone by restoring that file. If a step fails, it's put back.
- Readings made since the backup are missing afterwards. The plug's own count still covers today, so only the days in between are lost.
- **If the database can't be opened,** the app now only shows an error. It will offer Restore there too, as that is when it's needed most.
- **On a new PC,** or to move from Windows to a Mac: install the app, then restore the backup. The Tapo login has to be entered again.

#### Export

| Choice | One row for each | Columns |
| --- | --- | --- |
| Daily use and costs | Plug and day | Date, plug, MAC address, kWh, cost |
| Hourly use and costs | Plug and hour | Start, plug, MAC address, kWh, cost |
| All readings | Plug and minute | Start, start in UTC, plug, MAC address, average W, highest W, volts, amps, the plug's kWh today and this month |

- **Period:** the same as the Costs tab, plus "Everything".
- **kWh and costs** are worked out as in the Costs tab, so they add up to the same. The cost is empty if there are no prices. Days and hours without a known use have no row.
- **Format:** CSV that opens directly in Excel, Google Sheets or LibreOffice. Times are local, such as `2026-12-24 17:30`. Numbers have no units, and use a point for decimals. Plug names that a spreadsheet would run as a formula are written as plain text.
- **Large exports:** five plugs make about 220,000 rows of readings a month, and Excel can only open about a million. The app says so after exporting more than that.
- It's written in the background, under a temporary name until it's complete, so a failed export doesn't leave half a file or damage the one it replaces.

#### Settings

Whether to back up, the folder and the last result are saved in the database, as both the app and the recorder need them. That takes a new `backup` table with one row, so database version 5. Older versions of the app can't open the database after that.

The folder belongs to one PC, so after a restore the current settings are kept, not the ones in the backup. If the database couldn't be opened, they're unknown, so backups go on in the folder that the restored one came from.

Choosing another folder makes a backup there straight away, which shows whether it works.

With `-sim`, there are no backups.

#### Structure

| Part | Purpose |
| --- | --- |
| `internal/backup` | Making, checking, listing, deleting and restoring backups. |
| `internal/export` | Writing the CSV files. |
| `internal/store` | Making the copy, and the settings. |
| `internal/graph` | Energy and cost by hour and day for any period, shared with the Costs tab. |
| `internal/recorder` | When to make a backup. |
| `internal/ui` | The Data tab. |
| `cmd/tapo` | Swapping the database during a restore, and offering that when it can't be opened. |

#### Not included

- Uploading to a cloud service. A folder that syncs does that.
- Encrypting backups. They show when plugs were in use, so take care with a shared folder.
- Combining a backup with newer readings.
- Importing CSV files.
- Exporting on a schedule.

#### Done when

- [ ] A backup is made every day without opening the app, and readings carry on without a gap.
- [ ] A backup restored on another PC, or with an empty database, shows the same graphs and costs. In tests, all readings come back.
- [x] A damaged file, a file that isn't a backup, and one from a newer version are all refused, and the current history is unchanged.
- [x] If the backup folder is missing, recording carries on, the problem shows, and backups start again once it's back.
- [x] Old backups are deleted as described, and other files in the folder are left alone.
- [x] An export adds up to the Costs tab.
- [ ] An export opens correctly in Excel.

### M12: zoom and move through the graphs

**Status:** done. Tested with made-up readings. Remaining checks need the real ones.

Dragging across a graph zooms in on those times, with finer detail. **Earlier** and **Later** buttons move through the history, which also makes readings older than 30 days visible for the first time.

#### Zooming in

- **Drag across either graph,** in either direction. The chosen part is shaded, with its start, end and length shown beside it. On release, both graphs show those times.
- **The selection covers whole points or bars,** whichever was dragged over. So dragging over one day's bar zooms in on that day.
- **A click without a drag does nothing,** nor does dragging back to where it started. Dragging past the edge stops at the edge.
- **The shortest range is 10 minutes,** as there is one reading a minute. A smaller selection is widened to that.
- **New readings don't move the graph during a drag.**

#### Detail

The detail depends on the length of the range, to keep the line below about 450 points:

| Length, up to | One point per | One bar per |
| --- | --- | --- |
| 2 hours | 1 minute | 5 minutes |
| 8 hours | 3 minutes | 15 minutes |
| 36 hours | 5 minutes | hour |
| 4 days | 15 minutes | 3 hours |
| 8 days | 30 minutes | day |
| 16 days | 1 hour | day |
| 31 days | 2 hours | day |

A range is widened to start and end on whole bars. Both graphs then cover exactly the same times, so the end of "Total cost so far" matches the bars added up.

The four ranges in the dropdown keep the detail they have now. For small plugs, 5-minute bars stay coarse, as the plug counts whole Wh.

#### Moving around

These go in the row at the top, after the dropdowns:

| Control | What it does |
| --- | --- |
| **Earlier** | Moves back by the length of the range. Disabled at the first reading. |
| **Later** | Moves forward by the same, but never past now. Disabled there. |
| **Back** | Undoes the last zoom or move, like in a web browser. |
| **Reset** | Returns to the range in the dropdown, ending now. |

- Back and Reset are disabled until there is something to undo. Choosing a range in the dropdown also resets.
- The times shown are written out, for example "Thu 24 Dec 2026, 16:00 to 18:30".
- Earlier from "Last 7 days" shows the 7 whole days before the first bar. Later from there returns to "Last 7 days".
- Whole days move by whole days, so Later from yesterday shows today, including the part still to come.
- Changing the plug, hiding plugs, or switching to cost keeps the times.

#### Following now, or staying still

The ranges in the dropdown end now and keep moving, as before. After a zoom or a move, the graphs stay on the chosen times. If those include now, new readings are still added until the end is reached.

#### The figures at the top

They are for the times in the graphs. At first this was only so after a zoom or a move. Since M21 it always is:

| Figure | Meaning |
| --- | --- |
| Average power | Over the time with readings |
| Energy used | The bars added up. If recording stopped partway, use is spread over the gap (M6), also when the range starts or ends inside it. |
| Cost | The same. Left out if there are no prices. |
| Power now | The latest reading. Only for the ranges that include now, not after a zoom or a move. |

They are for the plugs chosen in the dropdown. Hidden plugs are still counted.

"Total cost so far" starts from zero at the beginning of the range.

#### Structure

| Part | Purpose |
| --- | --- |
| `internal/graph` | Loads any start and end, and chooses the detail. The dropdown's ranges become one case of that. |
| `internal/chart` | Dragging: the shading, and reporting which slots were chosen. It still knows nothing about times. |
| `internal/store` | When the first reading was, and the plug's count just after the range, for a gap at its end. |
| `internal/ui` | The buttons, the steps for Back, the figures, and labels on the axis that suit any length. |

The database and the recorder don't need to change.

guie keeps sending mouse movement to the graph where a drag started, even outside it, so dragging needs nothing new there.

#### Not included

- Zooming with the mouse wheel or the keyboard.
- Choosing exact dates and times in a form.
- Ranges over 31 days, such as a whole year.
- Two periods on one graph, such as this week and last week.
- Remembering the zoom after a restart.
- Exporting the range on screen. M11 exports whole periods.

#### Done when

- [ ] Dragging over a few hours in "Last 30 days" shows when a plug switched on, to within a few minutes.
- [x] Zooming works from both graphs, in both directions, and several times in a row. Back undoes each step, and Reset returns to a graph that follows now.
- [x] Earlier reaches the first reading, and Later returns to now.
- [ ] For a whole day, the energy and cost figures match the bars, the end of "Total cost so far", and the Costs tab for yesterday.
- [x] A zoomed graph doesn't move when new readings arrive.
- [ ] Zooming and moving work for all plugs, Combined and a single plug, and across a change of daylight saving time.
- [x] Each step loads in under a second with a year of readings (0.2s for a month of five plugs, with made-up readings).

### M13: alerts

**Status:** done. Tested with simulated plugs and made-up readings. Seeing a notification appear, and the checks with real plugs, are still to do.

The recorder watches the readings and shows a Windows notification when a rule is met, also while the window is closed. Like all recording, that only works while the PC is on and awake, and someone is logged in.

#### The rules

| Rule | For example |
| --- | --- |
| Stays below ... W for ... | Fridge: below 10 W for 3 hours |
| Stays above ... W for ... | Heater: above 500 W for 4 hours |
| Finished: was above ... W, then below it for ... | Washing machine: above 10 W, then below for 5 minutes |
| Can't be reached for ... | Any plug: 1 hour |

- Each rule is for one plug, and a plug can have several. "Can't be reached" can also be set for all plugs at once.
- There are no rules to begin with. The app can't know what is plugged in, so it doesn't guess.
- A plug that was switched off reports 0 W, so "stays below" covers that. One that lost its own power can't be reached, so a freezer needs both rules. The form says so.

#### Choosing the numbers

The hard part is knowing what is normal: a fridge is near 0 W for part of every hour. So before saving, the form tries the rule on the last 7 days of readings and says what would have happened, for example:

- "In the last 7 days this would have alerted 9 times, last on Thu 24 Dec at 14:10."
- "It would not have alerted. The longest time below 10 W was 48 minutes."

This uses the same code as the real thing. "Can't be reached" has no such check, as a gap in the readings can also mean that nothing was recording.

#### When a rule is met

- **Once each time:** a rule alerts once, and again only after its condition has ended and is met anew.
- **Based on the one-minute averages,** so a short spike or dip within a minute doesn't matter. Alerts can be a minute or so late.
- **A gap in the readings of over 10 minutes starts the count again,** as nobody knows what happened in between. Shorter gaps are ignored.
- **After a restart** the recorder reads back enough history to go on where it was, and doesn't repeat alerts that were already given.
- **A new or changed rule** alerts straight away if its condition is already met, however long ago that started.
- **Finished** needs at least 2 minutes above the limit first, so that pressing a button on the machine isn't a run.
- **Can't be reached** only counts time that the recorder was running and the PC awake. It also covers plugs that weren't found since the recorder started, or that don't answer at an address given on the command line, if the recorder before that knew which plug it was. If no plug can be reached, there is one alert for all of them, as it's probably the network. If some stay away after the others are back, they are counted again and get their own alert.

#### Notifications

They use the same Windows feature as the tray icon, `Shell_NotifyIcon`, called directly, so no package is needed. Windows only shows a notification for a program that has an icon beside the clock, so M13 adds a plain one, with the app's name. A click on either opens the app. M16 makes the icon useful.

- The plug's name is the title, and the text says what happened: "Below 10 W for 3 hours, since 11:20".
- On Windows 11, they disappear by themselves after a moment, so **missed alerts are kept in the app**. Until they've been seen, the Plugs tab says how many are new. They count as seen when the Alerts tab shows while the window has the focus.
- They follow the Windows notification settings. If those are off, alerts still show in the app, and the Alerts tab says that they are off after an alert or **Send a test**. Windows doesn't say if they are off for this program only, or if Do not disturb is on.
- Windows holds back notifications in the first hour after a new user's first login. They are then only in the app.
- On macOS and Linux, alerts only show in the app for now. M17 adds a mark in the Mac's menu bar.

#### The Alerts tab

A new tab, between Costs and Data:

- **Rules:** a list with the plug, the rule, and whether it's on. Buttons to add, change, switch off and delete.
- **Recent alerts:** time, plug and text, newest first. The last 200 are kept.

#### Storage

Three tables in a new database version, 6: `alert_rule`, `alert`, and `alert_state` for the test and the last problem with notifications. Older versions of the app can't open the database after that. Rules are included in backups, and belong to a plug's MAC address, so they survive a change of name or address.

#### Structure

| Part | Purpose |
| --- | --- |
| `internal/alert` | Decides when a rule is met, from a series of minutes. Used for both live and past readings. No UI or Windows code. |
| `internal/tray` | The icon and notifications on Windows. Does nothing on other systems. |
| `internal/store` | Rules and alerts. |
| `internal/recorder` | Passes on each saved minute, and shows alerts. |
| `internal/ui` | The Alerts tab. |

A failure to show a notification is logged, and must never stop recording.

#### Not included

- Email, phone notifications, sounds and quiet hours.
- Rules on kWh or cost, such as a monthly budget.
- Rules that learn what is normal by themselves.
- Switching a plug off as a result.

#### Done when

- [x] Each kind of rule alerts once per occurrence, in tests with made-up readings, including gaps, restarts and a change of daylight saving time.
- [x] The check against the last 7 days gives the same alerts as recording those days would have.
- [ ] A real notification shows with the window closed, and a click opens the app. (Windows accepted it, and a simulated click opened the app. It wasn't seen, as notifications were switched off on the test PC.)
- [ ] Unplugging a real plug alerts after the chosen time, and only once.
- [x] With Windows notifications off, the alert still shows in the app.
- [ ] A washing machine or similar gives one "Finished" per run, not one per pause.

### M14: compare periods

**Status:** done. Tested with made-up readings. It needs more history before it says much about the real ones, which start on 24 December 2026.

#### On the Costs tab

A second dropdown: No comparison (at the start), The period before, or Same time last year. The table then shows the change instead of the share:

| Plug | Energy | Change | Cost | Change |
| --- | --- | --- | --- | --- |
| Heater | 41.200 kWh | +12.900 kWh (+46 %) | $9.80 | +$3.10 (+46 %) |
| Fridge | 9.100 kWh | -0.300 kWh (-3 %) | $2.20 | -$0.10 (-4 %) |

- Energy and cost both have a change, as they differ when prices or the time of use did. Each period uses its own prices.
- All columns can be sorted, so the biggest increase is one click away.
- The change in total is above the table, with both periods written out, such as "1 to 25 Dec until 16:20 against 1 to 25 Nov until 16:20".
- A plug without readings before shows "New", and one without any now shows "No readings".
- There is no percentage of 1000 or more, as that only says there was hardly any use before.
- "Same time last year" is only in the list once readings go back a year. The same goes for "Year before" on the graphs.

**An unfinished period is compared with the same part of the other one.** Otherwise, this month would always look cheap on the 5th:

| Period | The period before | Same time last year |
| --- | --- | --- |
| Today | Yesterday, up to the same time | The same date, up to the same time |
| Yesterday | The day before | The same date |
| This month | Last month, up to the same day and time | The same month, up to the same day and time |
| Last month | The month before | The same month |

If the other month was shorter, it's used up to its end. A single 29 February is compared with the 28th.

#### Missing readings

They make a comparison wrong, for example if recording only started halfway through last month.

- **What counts as recorded** is the time whose use is known. After a gap within one day, the plug's own count fills it in (M6), so nothing is missing. After a gap over midnight, the time from the start of the gap until midnight is missing.
- **If more than a tenth of a plug's time is missing** in either period, its change has no percentage, and neither has the total. A new plug has the same effect on the total.
- **The Costs tab names the plug with the least,** such as "Only partly recorded in 1 to 25 Nov until 16:20: Heater (12 days of 25 days) and 2 other plugs". The graphs just say that some use wasn't recorded.
- The numbers themselves are not adjusted.

#### On the Graphs tab

A dropdown: No comparison, Day before, Week before, 4 weeks before, or Year before.

- **The line graph** gets a second, grey line with the earlier period, shifted onto the same times.
- **The bars** get a grey bar beside each one.
- **The legend** says which times are which. Clicking the earlier period hides it.
- **Hovering** shows both, with their own dates, and the change.
- **The figures** at the top are for the times in the graphs, with the change, also if the graphs end now.
- **It works for Combined and a single plug.** With All plugs there would be too many lines, so choosing a comparison switches to Combined, and choosing All plugs ends the comparison.
- It follows zooming, moving, Reset, and the switch to cost. "Total cost so far" then shows which period is ahead.
- If the graphs end now, the earlier period ends at the same time of day. So the last bars cover the same length of time.

"4 weeks" and "Year" (52 weeks) are whole weeks, so weekends line up with weekends.

**When daylight saving time changes,** the periods are still matched by the clock. An hour that only one of them has is empty in the other. The use in an hour that came twice is in the bar before, so the bars still add up to the total.

The times of a zoomed graph moved from the top row to beside the title of the first graph, as there was no room left.

#### Structure

| Part | Purpose |
| --- | --- |
| `internal/graph` | `compare.go`: the matching earlier period, loading it, and how much of a period was recorded. |
| `internal/chart` | `compare.go`: a second series beside the first instead of stacked. |
| `internal/ui` | `compare.go` and `costs.go`: the dropdowns, columns and texts. |

The database and the recorder don't change.

#### Not included

- Any two periods of choice. Moving through the graphs covers most of that.
- More than two periods at once.
- Working out how much of a change is due to prices, and how much to use.
- Comparisons in the CSV export.
- Noticing that a plug was moved to another appliance. It's compared with itself.

#### Done when

- [x] For each period, the compared numbers are those the Costs tab showed at that time.
- [x] The end of a month is right, such as 31 March against February, and a leap year.
- [x] A period that was only partly recorded says so.
- [x] Both graphs show two weeks that line up by weekday and time, also after zooming, and across a change of daylight saving time.
- [ ] With real readings, a plug that was used more this week stands out. Possible from 7 January 2027, with two full weeks.

### M15: bill estimate

**Status:** done. Tested with made-up readings. How good the estimate is with real ones shows after the first full bill.

A new choice in the Costs tab's period dropdown, **This bill**, shows what the plugs cost since the bill started, and what that is heading for.

#### What it needs to know

On the Prices screen:

- **Daily supply charge,** in dollars. It's part of a price list, so a change of price keeps the earlier one for earlier days. Empty means none.
- **What a bill covers:** a calendar month (at the start), or 1, 2 or 3 months with the first day of any bill. This is the same for all price lists. A bill that would start on the 31st starts on the last day of a shorter month.

Prices and the charge should be entered as they are on the bill, with or without tax. The app doesn't add any.

#### What it shows

> **$41.70 so far, about $65 by 31 Dec**
>
> Plugs: 56.800 kWh, $14.20 so far, about $31 in all. Supply charge: $27.50 so far, $34.10 in all.
>
> 1 to 25 Dec until 16:20, bill until 31 Dec. This only covers what is plugged into your Tapo plugs, so the real bill is higher.

The table has the cost so far and the estimate for each plug. If use is missing, the tab names the plug with the least readings, as in M14.

Estimates are in whole dollars, and called "about". More digits would suggest more than is known. An estimate is never less than the cost so far.

**With a comparison** (M14), the table shows the changes instead, against just as many days of the bill before, or the same part of the bill a year earlier. The supply charge isn't compared.

#### How it's estimated

1. **Usual use:** the average for each plug and hour of the day over the last 28 days, separately for weekdays and weekends.
2. **The rest of the bill:** that use for every minute still to come, at the price that applies then. This takes in different prices at night and weekends, and a season or new prices that start before the bill ends.
3. **Added to** what was used so far. Supply charges are simply the number of days, today included.

- **Only time that was recorded counts** in the average. An hour that was hardly ever recorded gets the average of the same hour on the other kind of day, or else of the whole day.
- **It needs 7 full days with readings.** Before that, only "so far" is shown, with the reason.
- **A new plug** gets the average since its first reading. With less than a day of readings it shows "Too new", and counts in the total with its cost so far.
- **A plug that stopped** two days or more before the others isn't expected to use any more.
- It can't know about a heat wave or a holiday. The estimate follows within days, as recent use changes the average.
- Use that wasn't recorded is missing from "so far" too.

The other periods, the graphs and the export stay as they are, without the supply charge.

#### Checking it

`graph.LoadBill` takes the time that counts as now, so it can estimate a bill in the past as if it were still that day. The tests do this with made-up readings: with steady use, the estimate on each of 24 days is within 0.4% of the final cost, across weekend prices, a new season and new prices.

#### Storage

A `supply_microdollars` for each price list, and a table `bill` with one row for when bills start, in database version 7. Older versions of the app can't open the database after that.

#### Structure

| Part | Purpose |
| --- | --- |
| `internal/price` | The supply charge, and `cycle.go`: when a bill starts and ends. |
| `internal/graph` | `bill.go`: usual use, and the estimate. |
| `internal/store` | The new fields. |
| `internal/ui` | The new fields on the Prices screen, and `bill.go`: This bill on the Costs tab. |

A 3-month bill of five plugs loads in half a second.

#### Not included

- The rest of the home, which no plug measures.
- Discounts, solar feed-in, tiered prices, and tax worked out separately.
- Budgets, and an alert when the estimate goes over one.
- Bills that don't start on a fixed day of the month.

#### Done when

- [x] "So far" matches the Costs tab for a bill that is a calendar month.
- [x] With steady use, the estimate on any day equals the final cost, also with weekend prices and a new season partway.
- [x] Bills of 1, 2 and 3 months start and end on the right days, including those that start on the 31st.
- [x] A change of supply charge partway through a bill is counted by day.
- [x] With less than 7 days of readings there is no estimate, and the reason shows.
- [ ] At the end of a real bill, the estimate from halfway through is compared with what was used, and noted here.

### M16: tray icon

**Status:** done. It builds on the plain icon from M13. Tested with simulated plugs on a real desktop at 100 % scaling. The checks that need real plugs, a restart, other scaling or time are still to do.

#### What it does

- **Pointing at it** shows "412 W now, 3.2 kWh today. 5 of 5 plugs online."
- **A click** opens the app. If its window is already open, that comes to the front instead of a second one. A double click doesn't start two.
- **A right click** opens a menu:

| Item | What it does |
| --- | --- |
| Open | The same as a click |
| Each plug with its power, highest first | For reading only. At most 10. |
| Stop recording | Stops until the app is opened or the next login, after asking |

The app starts a recorder that isn't running, so it has to know that this one was stopped on purpose. That is kept in the database. A window that is open then says so, and doesn't start it until it's closed and opened again.

- **The icon itself** shows the state:

| Icon | Meaning |
| --- | --- |
| Normal | Recording |
| With a yellow triangle | A problem: no plug can be reached, or saving fails. Pointing at it says what. |
| With a red dot | There are alerts that haven't been seen. This goes before a problem. |

The marks differ in shape too, as not everyone sees the difference between yellow and red.

No icon means that nothing is recording, which is as useful to know.

#### Where it runs

In the recorder, as it's the program that is always running. The icon is therefore there while recording, with or without the window, and goes away when recording stops.

- Windows hides new icons behind the arrow beside the clock, and a program can't change that. The Plugs tab says how to drag it out, until that is dismissed.
- It's on by default. A checkbox on the Plugs tab, "Show an icon beside the clock", turns it off. Alerts then only add it for as long as their notification shows.
- The icon runs on its own thread, with its own hidden window. A failure there is logged and must never affect recording.
- It follows the scaling of the screen with the clock, and is drawn at exactly the size Windows asks for.
- When Explorer restarts, all icons are lost. Windows then tells every ordinary window, so the hidden one has to be of that kind, and the icon is added again. It also says so when only the scaling changes, while the icon is still there, so any old one is removed first.
- The icon isn't registered with a fixed ID, as Windows ties that to the program's path, and it would stop working when the app is moved.

The app's own window and `tapo.exe` also get the icon made for the Mac app, in place of the general one they have now.

#### Structure

| Part | Purpose |
| --- | --- |
| `internal/appicon` | Draws the icon at any size, with or without a mark. Also used for the window. |
| `internal/traymenu` | What the tooltip, menu and mark should be, from the recorder's state. Plain code, for M17 too. |
| `internal/tray` | Shows that on Windows, added to what M13 has. |
| `internal/recorder` | Passes on the state each second, as read from the database, so that it's the same as in the app. |
| `internal/store` | The checkbox, the hint, and whether recording was stopped on purpose, in database version 8. |
| `cmd/tapo` | Opening the app or bringing it to the front, and the icon of the program. |

`make resources` puts the icon and name in `tapo.exe`, with the tool [go-winres](https://github.com/tc-hib/go-winres). What it makes is committed, so it's only needed after a change.

Restoring a backup keeps this computer's choice for the icon.

#### Not included

- The power as a number in the icon. It's too small to read at that size.
- A small window with graphs above the icon.
- A menu bar icon on macOS, which is M17, or a tray icon on Linux.
- Switching plugs on and off.

#### Done when

- [ ] The icon shows the same power and kWh as the Plugs tab, within a few seconds. (Both read the same values, checked in tests. Not yet compared with real plugs.)
- [x] It opens the app, and brings an open or minimised window to the front.
- [ ] It's there after a restart and login, without opening the app.
- [x] It isn't left behind when recording stops.
- [ ] It comes back after Explorer restarts. (It does when sent the message that Windows sends then.)
- [ ] The marks appear and go away with a problem and with alerts. (Checked in tests, not by eye beside the clock.)
- [ ] It's sharp at 100, 150 and 200 % display scaling. (The images are, at each size. Only 100 % was tried.)
- [ ] A month of running doesn't use more and more memory. (6,000 changes in a row didn't.)

### M17: macOS menu bar

**Status:** designed, not started. It needs a Mac to build and test, and M10 working there first.

The Mac version of M16. It follows the menu bar app in the `lpw-drive` project (its M20), which uses the package [menuet](https://github.com/caseymrm/menuet). That one builds and passes a launch check on macOS, but its design notes say it hasn't been fully tried on a real Mac yet.

#### What it shows

An icon in the menu bar, with the power now beside it, such as "412 W". Unlike beside the Windows clock, there is room for text here. A click opens the menu:

| Item | What it does |
| --- | --- |
| 412 W now, 3.2 kWh today | For reading only |
| 5 of 5 plugs online | For reading only. With a problem, it says what is wrong instead. |
| Each plug with its power, highest first | For reading only. At most 10. |
| 2 new alerts | Opens the app. Only there if M13 is done and there are any. |
| Open Tapo Energy Monitor | Opens the app, or brings its window to the front |
| Show power in the menu bar | On or off, as space there can be short |
| Stop recording | Stops until the app is opened or the next login, after asking |

- **The icon** is black and transparent, and macOS colours it to suit a light or dark menu bar. So the marks from M16 can't be yellow and red: there is one mark, and the menu says what it's for.
- **While the menu is open** it's updated when something changes.
- **No keyboard shortcuts,** as menuet makes those work in every program.

#### A separate small program

Both menuet and the app's window need to run the main part of a Mac program, and only one can. So the menu bar gets its own program, as in `lpw-drive`. The recorder stays separate too, so a failure in the menu can't stop recording.

- **It only reads the database,** where the recorder already saves the power now and any problem. It never contacts the plugs, and doesn't need the Tapo login.
- **So it doesn't need permission for the local network.** In `lpw-drive`, a second program with its own identity had trouble getting that permission. Here only the app and its recorder need it, as in M10.
- **It never upgrades the database.** If the version isn't the one it knows, it says to open the app.

#### Starting and stopping

- The recorder opens it, so it's there whenever something is recording, also after a login. There is no second login item to switch on, and menuet's own "start at login" is hidden.
- It closes by itself when the recorder stops. If the recorder ended without being asked to, it stays and shows "Not recording" with the mark, until the app is opened.
- Only one can run at a time, using a lock file.
- The checkbox from M16 on the Plugs tab turns it on and off, here called "Show in the menu bar". menuet's Quit item closes it until the recorder next starts, and is named "Hide until next start", as recording goes on.

#### Building it

- It's a small app inside the main one, at `Contents/Library/LoginItems/Tapo Menu.app`, so there is still one thing to move to Applications. Its identifier is `com.github.kpfaulkner.tapo.menu`.
- Its `Info.plist` sets `LSUIElement`, so there is no icon in the Dock, and needs macOS 13, the same as the app.
- menuet needs cgo and Apple's compiler, so this program can only be built on a Mac. `make app` already is, and builds both. The small app is signed first, then the main one around it.
- **Everything else still builds on any system without cgo.** The program's files are left out of other builds.
- menuet's version is fixed, starting with v2.18.0 as in `lpw-drive`, as its authors say it still changes a lot. Its updates and "Move to Applications" question stay off.
- The icon is drawn by a small Go program at normal and double size, with and without the mark, as the app's icon is too detailed at that size.

#### Structure

| Part | Purpose |
| --- | --- |
| `internal/traymenu` | What the text, menu and mark should be, from the recorder's state. Plain code, shared with M16 and tested on every system. |
| `cmd/menubar` | Shows that with menuet, and handles clicks. Mac only, and as small as possible. |
| `internal/recorder` | Opens the program when recording starts. |
| `build/macos` | The second `Info.plist` and the menu bar icons. |
| `Makefile` | `make app` builds and signs both. |

Reading the database is done in the background, every few seconds. Building the menu only uses what was last read, as slow work there would freeze it.

`internal/traymenu` and the checkbox exist since M16.

#### Not included

- Mac notifications for alerts. According to the notes in `lpw-drive`, they need a paid Apple developer account.
- Graphs in the menu.
- Switching plugs on and off.

#### Done when

Without a Mac:

- [ ] The text, menu and mark are right in tests: recording, a problem, nothing recording, no plugs, more than 10 plugs, and new alerts.
- [ ] Windows and Linux still build without cgo.

On a Mac:

- [ ] `make app` builds and signs both, and the main app keeps its network permission.
- [ ] The menu shows the same power and kWh as the Plugs tab, within a few seconds.
- [ ] The icon is clear in light and dark menu bars, and there is none in the Dock.
- [ ] It opens the app, and brings an open window to the front.
- [ ] After a restart and login it's there without opening the app, once.
- [ ] It goes away with Stop recording, and shows "Not recording" if the recorder is ended from Activity Monitor.
- [ ] macOS never asks for network permission for it.

### M18: build with GitHub Actions

**Status:** done. v0.1.0 was the first release. Opening the Mac app on a real Mac is still to do, with M10.

#### What runs when

| Event | Tests | Windows build | macOS build | Release |
| --- | --- | --- | --- | --- |
| Push to `main` | On Windows and Linux | Yes | No | No |
| A tag starting with `v`, such as `v1.2.0` | On Windows, Linux and macOS | Yes | Yes | Yes, with both |
| Started by hand on the Actions page | On Windows and Linux | Yes | No | No |

- Pushes to other branches and pull requests run nothing.
- **A macOS runner is only ever used for a tag.** The jobs check for that themselves, so starting a build by hand can't use one by mistake, not even when it's started for a tag.
- The tests on Linux use Go's race detector, which finds mistakes in code that runs at the same time. It needs a C compiler, which this PC doesn't have. It skips `internal/graph`, which only calculates and would take minutes.
- A tag that isn't like `v1.2.0` fails before anything is built, as macOS only accepts such versions.
- To make a release: `git tag v1.2.0`, then `git push origin v1.2.0`.

#### Cost

The repository is private, so minutes count. GitHub's prices in December 2026, per minute, with each job rounded up to a whole minute:

| Runner | Price |
| --- | --- |
| Linux | $0.006 |
| Windows | $0.010 |
| macOS | $0.062 |

A free account includes $12 a month, which is about 190 minutes of macOS if used for nothing else. To keep it low:

- The macOS job starts only after the Windows tests and build have passed, so a simple mistake doesn't cost macOS minutes.
- There is one macOS job, which tests, builds and packs. Separate jobs would each be set up and rounded up.
- It's stopped after 20 minutes if it hangs.
- The Windows programs are built on Linux, which is cheaper and works as they don't need cgo. Only the tests of the Windows parts need Windows.
- A newer push to `main` cancels an older build that is still running. Tags are never cancelled.
- Files from builds are deleted after 7 days, except those in a release, as storage is limited too.
- A free account has 500 MB for the files of all private repositories together. When it's full, uploading fails, and so does the build. Files in releases don't count.

Prices are on [GitHub's page](https://docs.github.com/en/billing/reference/actions-runner-pricing).

#### What it makes

| File | Contents |
| --- | --- |
| `tapo-v1.2.0-windows-amd64.zip` | `tapo.exe` and `tapoprobe.exe` |
| `tapo-v1.2.0-macos-arm64.zip` | `Tapo Energy Monitor.app`, for Apple Silicon |

- For a tag, both are added to a GitHub release with notes made from the commits. If either build fails, there is no release.
- For `main`, the Windows file can be downloaded from the build's page, with the commit in its name.
- The app is packed with `ditto`, which keeps what its signature needs. The signature is checked after unpacking.
- **The version** is the tag. It's put into the programs, shown at the bottom of the Plugs tab and written to `recorder.log`, and set in the Mac app's `Info.plist`. Other builds show the commit, with a `+` if there were changes since. `tapo -version` and `tapoprobe -version` print it.

#### Opening a downloaded build

Neither is signed with a paid certificate, so both systems warn about them:

- **Windows** may show "Windows protected your PC". More info, then Run anyway, opens it.
- **macOS** blocks it the first time. It can be allowed in System Settings, under Privacy & Security. Each new version may also need the local network permission again, as described in M10.

Signing for real needs a paid Apple account and a Windows certificate. Until then, no secrets are stored on GitHub.

#### Structure

| Part | Purpose |
| --- | --- |
| `.github/workflows/build.yml` | Jobs for the Windows tests, the Windows build, macOS, and the release. |
| `Makefile` | Takes a version, and packs the files. |
| `internal/version` | Knows the version, for both programs. |

Only the release job may write to the repository. The Go version comes from the `toolchain` line in `go.mod`, so releases are made with the same one as on this PC.

#### Not included

- Linux and Intel Mac builds. `make` still makes them.
- Updating the app by itself.
- An installer.
- The version in the file properties of `tapo.exe`, which always says 1.0.0.0.

#### Done when

- [x] A push to `main` tests and builds Windows, and starts no macOS job.
- [ ] Starting a build by hand starts no macOS job.
- [x] A tag makes a release with both files.
- [ ] With a failing test, a tag starts no macOS job and makes no release.
- [x] The Windows file from a release runs on this PC and shows the right version.
- [ ] The Mac file opens on a real Mac and finds the plugs.
- [x] The cost of one release is noted here: about $0.15 for v0.1.0, of which $0.12 for 2 minutes of macOS.

### M19: taskbar icon

**Status:** done, as part of M16. Nothing else needs to be built.

This was noted a few hours before M16 was built. Until then neither the window nor `tapo.exe` had an icon, so Windows showed its general one. M16 gave the same icon to both:

| Where | Where the icon comes from |
| --- | --- |
| Taskbar, title bar and Alt+Tab | The window, set in `cmd/tapo/app.go` when it opens |
| File Explorer, shortcuts and a pinned app | `tapo.exe`, put there by `make resources` |
| Mac: Dock and Finder | `Tapo Energy Monitor.app`, made in M10 |

A Mac window has no icon of its own. Without the `.app`, such as with `go run`, the Dock shows a general icon.

If the old icon is still there somewhere on Windows, it is a shortcut or a pinned app from before M16, as Windows keeps a copy. Removing and adding it again should help.

#### Done when

- [x] The taskbar shows the icon while the app is open. (Seen on 26 December 2026, on Windows 11 at 100 % scaling.)
- [x] `tapo.exe` has the icon.
- [ ] A shortcut or pinned app shows the icon.
- [ ] The Dock and Finder on a Mac show the icon. This waits for a Mac, like M10.

### M20: fill gaps from the plug's own history

**Status:** done. `tapoprobe -history` reads the history from a real plug. The first real gap, a night of 8 hours, was filled correctly for all five plugs. Two checks are still to do, see below.

A plug counts its energy use for each hour by itself, also while nothing is recording. The recorder asks for the hours that are missing, so that energy and costs are complete after the PC was off.

#### What was found

Read from the garage plug (P110M, firmware 1.4.1) on 26 December 2026:

- `get_energy_data` gives the use in each hour in whole Wh, for up to 8 days in one request. The hours are those of the local day, and there are always 24.
- It matches the official app, and what this app recorded, within 3 Wh for each hour. All hours together are exactly the plug's own total for the month.
- Hours before the plug was set up are 0, the same as for no use. So are hours to come.
- The plugs are only two days old, so how far back it goes is not known yet.

Read from the floater plug, the same model and firmware, on the same day:

- `get_power_data` gives the power every 5 minutes in whole watts, for up to 12 hours in one request. It has all of the night in which nothing was recorded.
- These are measurements at that moment, not averages. When the heater came on, the plug says 920 W for 19:10. The app recorded 921 W just before that, but an average of 836 W for the 5 minutes before and 1037 W for those after.

There was a real gap that night, from 22:46 to 06:59, on all five plugs. By their count for the month, they used about 7.2 kWh in it. The app knows about 6.1 kWh of that, spread evenly since midnight. The other 1.1 kWh was used before midnight and is missing.

#### When it asks

The recorder does this, as it is what talks to the plugs. It looks for gaps:

- when it has started and a plug answers, which covers "when the app loads",
- when a plug answers again after it could not be reached, or after the computer slept.

A gap is where a plug's readings are more than 10 minutes apart, the same as where use is spread evenly now. All hours that the gap touches are asked for, but only once they are over. For a gap that ends at 06:59, that is a minute after 07:00. The earlier hours are filled in as soon as the gap shows, about a minute after recording starts.

- It goes back 8 days at most, which is one request for each plug. See the open questions.
- If it fails, it tries again after 10 minutes, and after 6 failures the next day. It also looks once a day for gaps that went unnoticed. If a plug doesn't have this request, it isn't asked again until the recorder restarts.
- If the plug's clock differs from the computer's by more than 5 minutes, the hours can't be trusted. They are not used, and the log says why.
- Each plug is only asked by its own poller, between two polls, as a client can do one thing at a time.

#### How it's used

The readings are not changed, and no readings are made up. The hours are kept in a table of their own, and used when energy and costs are worked out:

- **Hours that are partly recorded:** only the plug's figure less what was already recorded in that hour goes into the gap. Nothing is counted twice.
- **The day on which the gap ends:** the total is known exactly from the plug's count for that day, as now. The hours decide how it is divided, instead of evenly.
- **Earlier days in the gap:** the hours are the use. Now that is left out.
- **Within an hour** the use is spread evenly, so the cost is only an estimate if the price changes during it.
- **Without hours for a gap,** everything stays as it is now.

The power every 5 minutes fills the gap in the line graph, and is kept in another table. It is never used for energy or costs, as it isn't an average. The recorder makes one request between two polls until it has everything, so that recording goes on. If this fails, the hours are still filled in.

As all energy and costs come from the same calculation, this also corrects the Costs tab, the bill and its estimate, comparisons, and the daily and hourly export.

#### After an update

The first time this ran on the real database, the gap was not filled: the window was new, but the recorder from before the update was still running. So when a window opens, it now restarts a recorder that is another program than itself.

Two builds can have the same version, so the recorder saves a fingerprint of its program file. This is checked once for each window. Otherwise two windows of different versions would go on replacing each other's recorder.

#### What is shown

Energy is known in one of three ways, and what was not recorded as it happened is said to be so:

| How | When it was used is known |
| --- | --- |
| Recorded | To the minute |
| From the plug's own history | To the hour |
| Estimated | Only in total for that time, so it is spread evenly |

- Energy bars and costs are filled in. Pointing at a bar says how much of it was not recorded, such as "0.353 kWh, of which 0.200 from the plug's history". The bar itself looks the same, as colours tell the plugs apart, and one bar can have all three.
- The Costs tab says how much of a period came from the plugs' history, and how much is estimated.
- The daily and hourly export have a column for each of the two.
- The line with power, or its cost, is dashed where it comes from the plug's history, and pointing at it says so. It only fills points without any readings. Something that was on for less than 5 minutes may not show.
- The total cost so far goes up during the gap, by the hours.
- Voltage and current stay unknown, and the export of all readings has no rows for the gap.
- Alerts are not given about the past.
- The Costs tab already says when less was recorded than the plug counted that month. That message goes away once the gap is filled, and stays if it can't be.

#### Structure

| Part | Purpose |
| --- | --- |
| `internal/plug` | `Client.History` for the hours, `Client.PowerHistory` for the power. |
| `internal/recorder` | Asks for the missing hours and power and saves them, in `catchup.go`. |
| `internal/store` | The hours, in database version 9, and the power, in version 11. |
| `internal/graph` | Finds the gaps, and uses the hours to fill them. |
| `internal/ui`, `internal/export` | Say what was not recorded as it happened. |
| `internal/sim` | Simulated plugs that remember their hours. |

#### Tables

| `hour_use` | Meaning |
| --- | --- |
| `device_id`, `hour` | The key. `hour` is the start, in Unix seconds. |
| `wh` | What the plug counted in that hour. |
| `gap_wh` | The part of it that was not recorded. |
| `gap_minutes` | For how long there are no readings in that hour. |

| `gap_power` | Meaning |
| --- | --- |
| `device_id`, `at` | The key. `at` is when it was measured, in Unix seconds. |
| `watts` | The power, or NULL if the plug was asked but doesn't know. |

The `recorder` table also says which program the recorder is, in database version 10.

A row in `hour_use` with 0 says that the plug was asked and gave 0. Only hours that a gap touches are saved. Backups include the table. Versions up to v0.1.x can't open the database after this.

#### Not included

- Use from before the first reading. The first day is already counted from midnight.
- Daily or monthly history, for gaps that are longer than the plug remembers by the hour.

#### Open questions

- **How far back does it go?** Run `tapoprobe -history -days 30`, and `tapoprobe -power -hours 700` for the power, in the middle of January, when the plugs are old enough. If it is more than 8 days, gaps can be filled for longer.
- **When a plug is reset,** its hours become 0. If the plug's count for the month went up more during a gap than its hours add up to, the difference stays missing, and the Costs tab says so.

#### Done when

- [x] The hours from a real plug match the official app.
- [x] A recorder from before an update is replaced when the window opens. (Checked in tests with real processes.)
- [x] What is recorded, caught up and estimated can be told apart in the Graphs and Costs tabs and the export.
- [x] The line with power is dashed where it was filled in. (Seen with the floater's figures on a copy of the real database.)
- [x] The gap of 25 to 26 December is filled for all five plugs, and the energy in it matches their counts for the month within 1 % or 10 Wh. (7216 of 7218 Wh in all, and at most 1 Wh off for each plug.)
- [ ] After recording was off for an hour or more, including midnight, the hours in the Graphs tab match the official app.
- [x] Nothing is counted twice in the hours where a gap starts and ends.
- [ ] A plug that was unreachable for an hour while recording went on is filled in too.
- [x] Days on which the clocks change are right. (Checked in tests. When they go back, the plug counts the two hours with the same name as one, so each gets half.)
- [x] A plug that refuses the request, or has the wrong time, changes nothing else.

### M21: today and yesterday in the graphs

**Status:** done. Tested with made-up readings, and looked at with a copy of the real ones.

The dropdown for the time gets two calendar days, beside the ranges that end now:

Last hour, Last 24 hours, **Today**, **Yesterday**, Last 7 days, Last 30 days

It still starts with Last 24 hours.

#### What they show

- **The whole day,** from 00:00 until the next 00:00. The rest of today stays empty, so the time of day is always at the same place.
- **The same detail as the last 24 hours:** a point every 5 minutes and a bar for each hour.
- **The date** is beside the title of the first graph.
- **They move along at midnight.** If the app is left open on Today, it shows the new day from then on.
- "Total cost so far" starts from zero at midnight and stops at now. In a day that was reached with Later, it used to go on as a flat line until midnight, which is corrected too.
- When the clocks change, the day has 23 or 25 bars.

#### The figures at the top

| Range | Figures |
| --- | --- |
| Yesterday, or after a zoom or a move | Average power, Energy used and Cost of the times in the graphs |
| All others, including Today | The same, and Power now |

Ranges that include now used to show Power now, Today and This month, whatever the range was. So "Last 7 days" never said what those days used, and the figures seemed to change for no reason. The energy today is now one click away, and this month is still in the table of plugs.

#### Moving and comparing

- **Earlier** from Today shows yesterday, and from Yesterday the day before.
- **Later** from Yesterday shows today. From Today it is disabled.
- **Reset** returns to the day in the dropdown.
- **A comparison** of Today with an earlier day stops at the same time of day, as in M14. Yesterday is compared as a whole.

#### Structure

Only `internal/graph` (`graph.go` and `view.go`) and the Graphs tab change. The Costs tab has had these two periods since M6, and nothing new is stored.

#### Not included

- This month and last month as calendar months. The Costs tab has those.
- Remembering the choice after a restart.

#### Done when

- [x] Today and Yesterday cover those days from midnight to midnight, also when the clocks change.
- [x] Nothing is drawn for the part of today that is still to come.
- [x] Earlier, Later, Reset and comparisons work from both.
- [x] They change to the new day at midnight. (Checked in tests with made-up times.)
- [x] The energy and cost of both days match the Costs tab, with a copy of the real readings.

### M22: notes in the graphs

**Status:** done. Tested with made-up readings, and looked at with a copy of the real ones.

Click a line in the first graph to write down what was happening at that time, such as "kettle on".

#### Adding a note

- **A click** opens a small dialog with the plug, date and time filled in. The plug is that of the line nearest to the mouse, which has a bigger dot when pointing at the graph.
- **All of it can be changed,** as lines can be close together, and a point in a long graph covers up to 2 hours.
- **A note can be about all plugs,** such as a power cut. That is what a click gives when the plugs are combined.
- **Dragging** still zooms in.
- A note has up to 200 characters, and can't be in the future.

#### Seeing and changing notes

- **A white ring** on the line marks a note. Pointing at it shows the text, below the readings.
- **Click the ring** to change or delete the note. If there are several at that point, a menu lists them, and can add another.

| Shown | Notes |
| --- | --- |
| All plugs | On the line of their plug, but not if it is hidden. Those about all plugs are at the top |
| Combined | All of them, on the one line, with the name of the plug |
| One plug | Its own, and those about all plugs |
| A comparison | On both lines, each with the notes of its own time |

A note at a time without readings is at the bottom of the graph.

#### The list

The **Notes** tab lists all notes, newest first.

- **Search** looks in the text, the plug's name and the date. A note must have all of the words, in any order, such as "fridge dec". Capitals don't matter.
- **Show in graph**, or a double-click, opens the graphs with the 2 hours before and after the note, and its plug if that wasn't showing. Back returns to the earlier times.
- **Change or delete** opens the same dialog as in the graph.
- A long note is shown in full below the table when it is selected.

#### Structure

| Part | Change |
| --- | --- |
| `internal/store` | The table `note`, in database version 12. So backups include the notes |
| `internal/chart` | Marks on lines, and clicks |
| `internal/ui` | Which notes belong where, the dialog, and the list |

#### Not included

- Notes in the bar graph. A bar is a whole hour or day.
- Notes in the CSV export.

#### Done when

- [x] A click on a line adds a note for that plug and time, and a drag still zooms in.
- [x] Notes stay with their time and plug in all ranges, and when combined or compared.
- [x] They can be changed and deleted.
- [x] A problem with saving is shown, and what was written is kept.
- [x] All notes are in a list, which can be searched and leads to the graph.

### M23: peak power in the graphs

**Status:** done. Tested with made-up readings, and with a copy of the real ones.

A point of the line graph is an average, and covers more time in a longer range: 5 minutes in 24 hours, but 30 minutes in 7 days and 2 hours in 30 days. So a short spike looks lower in a longer range. A washing machine that heated at 2160 W for 23 minutes showed as 2163 W in 24 hours, and as 979 W in 7 days, below a garage that used 1540 W for hours.

The average stays the usual choice, as it is what matters for energy and costs. The peak is shown as well:

- **Pointing at the graph** shows both, such as "979.2 W average, peak 2170.8 W", and the time the point covers, such as "10:30 to 11:00". The peak is left out if it is the same as the average.
- **Peak power (W)** in the dropdown of the line graph draws the peaks. It needs no prices.

#### What the peak is

- The highest **one-minute average** in the point. Shorter spikes within a minute don't show. So it is the same in every range, as long as the point includes that minute.
- For times from the plug's own history, the highest of its measurements, 5 minutes apart.
- **Combined:** the highest minute of all plugs added up. That is not the sum of their peaks, which can be at different times. For the same reason, there is no total under a list of peaks.
- Energy and costs don't change. They come from the plug's own kWh count.

#### Done when

- [x] A short spike has the same peak in 24 hours, 7 days and 30 days.
- [x] Pointing at the graph shows the average, the peak and the time covered.
- [x] The peak of combined plugs is that of their sum.
- [x] It also works for comparisons, the plug's own history and more than 8 plugs.
