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

M4. Background service that records readings all the time, on an always-on machine, so history has no gaps while the app is closed. Until then, readings are only recorded while the app is running.
M5. Allow saving of tapo credentials. Not super concerned about security but any secure local storage options will be appreciated.
M6. Allow user to enter time ranges and prices. For example, might specify:
   - between 00:00 and 05:00 the price per kWh is $0.027
   - between 5:00 and 12:00 the price per kWh is $0.051
   etc...  this way we can determine how much each device is costing us (and total)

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
- **Credentials:** the Tapo account email and password, from `TAPO_USERNAME` and `TAPO_PASSWORD` or a prompt. Not saved to disk.

#### Done when

- [x] `tapoprobe` logs in to a real P110M using the tapo package.
- [ ] It reads at least two plugs in the same run.
- [ ] Power and today's energy match the Tapo app.
- [ ] It keeps polling for an hour, including after a plug is unplugged and reconnected.

#### Open questions

None. Discovery finds all three of our plugs, and all use TPAP. The one read so far has firmware 1.4.1.

### M1: basic UI skeleton

**Status:** uses real plugs by default, or simulated ones with `-sim`.

Run it with `go run ./cmd/tapo`. It discovers plugs once at startup, or uses the IP addresses given as arguments.
Credentials come from `TAPO_USERNAME` and `TAPO_PASSWORD`, or a terminal prompt. The Windows GUI build has no console,
so it needs the variables. The `-interval` flag sets the time between readings (default 5s).

#### Structure

| Part | Purpose |
| --- | --- |
| `cmd/tapo` | Starts the app and connects the parts below. |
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

- Entering credentials in the window, and finding plugs added after startup.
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

- **Recording:** only while the app is running. The plug keeps counting while the app is closed, so its totals are right again at the next poll, but the power history has a gap.
- **Failed polls:** not stored. A minute with no successful poll has no row, which is different from a row with 0 W.
- **Closing the app:** the unfinished minute is saved. If the app restarts within that minute, the new polls are merged into the same row, using `samples` to weight the averages.
- **Location:** `tapo/tapo.db` in the user's config directory (`%AppData%` on Windows). A `-db` flag overrides it.
- **Simulated plugs:** `-sim` doesn't save anything unless `-db` is given, so fake readings can't end up in the real history.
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

A Graphs tab beside the existing table, with two dropdowns: the time range, and which plug (or all plugs). It needs a database, so with `-sim` it needs `-db` too.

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
- **Energy used while the app was closed:** if `today_wh` shows it was used earlier the same day, it counts in the bar where recording resumed. Energy from before a midnight that the app missed can't be placed on a day, so it's left out of the bars.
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
