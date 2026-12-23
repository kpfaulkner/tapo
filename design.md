# TAPO

## AIM

Integrate with Tapo P110M Matter Smart.
Use the Go language.
UI package should be github.com/kpfaulkner/guie

## Milestones

M0. Explore/search to determine if it is possible to integrate with the Tapo P110M Matter Smart monitor. Want to be able to get energy readings from multiple Tapo devices.

M1. Basic skeleton (UI).


## Milestone designs

### M0: read energy data from multiple P110Ms

**Status:** probe written, not yet confirmed against a real plug. Research and alternatives are in [docs/m0-findings.md](docs/m0-findings.md).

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

- [ ] `tapoprobe` logs in to a real P110M using the tapo package.
- [ ] It reads at least two plugs in the same run.
- [ ] Power and today's energy match the Tapo app.
- [ ] It keeps polling for an hour, including after a plug is unplugged and reconnected.

#### Open questions

- Which firmware and Third-Party Compatibility setting do our plugs have?
- Does discovery find our plugs? Not testable until the first one arrives. Passing IP addresses to `tapoprobe` skips discovery.

### M1: basic UI skeleton

**Status:** working with simulated plugs. Real plugs are connected once M0 is confirmed.

Run it with `go run ./cmd/tapo`. The `-interval` flag sets the time between readings (default 2s).

#### Structure

| Part | Purpose |
| --- | --- |
| `cmd/tapo` | Starts the app and connects the parts below. |
| `internal/ui` | The main window, built with guie: totals above a sortable table with a row per plug. |
| `internal/monitor` | Polls each plug independently and reports its latest status. |
| `internal/sim` | Simulated plugs: steady, variable, switched off, and one that drops offline for 15s of every 45s. |

`monitor.Device` is the interface between them. `plug.Client` and the simulated plugs both fit it, so switching to real plugs only changes `cmd/tapo`.

Polling runs in the background. Updates reach the window through guie's `App.Do`, as widgets may only be used from the UI goroutine.

#### Behaviour

- An unreachable plug shows no live values and is left out of total power. Its last known energy totals stay visible and still count towards today's total.
- A plug that rejects the login shows "Login rejected" and is not polled again.
- Rows keep their place as readings change. Click a column header to sort again.

guie is pinned to a commit on `main`, as the latest tag (v0.0.3) is 18 commits behind.

#### Not included yet

- Real plugs: entering credentials, and choosing or discovering plugs.
- Reading history and charts.
- Switching plugs on and off.
