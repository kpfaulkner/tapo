# Tapo Energy Monitor

A desktop app that records the energy use of TP-Link Tapo smart plugs, and shows what each of them costs you. It reads the plugs directly over your own network and keeps the history on your computer.

This is an unofficial project. It is not affiliated with, or endorsed by, TP-Link.

<!-- TODO: add a screenshot, for example of the Graphs tab:
![The Graphs tab](docs/screenshot.png)
-->

## What it does

- **Live readings:** the power now, and the energy used today and this month, for each plug and in total.
- **Graphs:** power, energy and cost from the last hour up to the last 30 days, or any part of the history that you zoom in on. You can compare with an earlier period, and add notes to mark what was happening.
- **Costs:** prices can depend on the time of day, weekends, the season and the date. There is an estimate of your next bill, including the daily supply charge. It only covers what is plugged into your Tapo plugs.
- **Alerts:** for example when the fridge has used almost nothing for 3 hours, the washing machine has finished, or a plug can't be reached.
- **Background recording:** it can go on recording while the window is closed, and start when you sign in.
- **Filling gaps:** if nothing was recording for a while, it asks the plugs for the hours that they remember, up to about 8 days back.
- **Backups and export:** a daily backup that you can restore, and export to CSV.

## What you need

- **Plugs that measure energy:** models starting with P110 or P115. It has been tested with the P110M.
- **A Tapo account:** the email address and password that you use in the Tapo app.
- **The same network:** the computer and the plugs must be on the same local network.

| System | Window and recording | Recording from sign-in | Tray icon and notifications |
|---|---|---|---|
| Windows | Yes | Yes | Yes |
| macOS 13 or later | Yes, but less tested | Yes, from the app bundle | No |
| Linux | Builds, but untested | No | No |

## Installing

Download the zip for your system from the [releases page](https://github.com/kpfaulkner/tapo/releases) and unpack it. The programs are not signed with a paid certificate, so your system warns about them the first time.

- **Windows** (Intel or AMD): run `tapo.exe`. If you see "Windows protected your PC", choose More info, then Run anyway.
- **macOS** (Apple Silicon): move the app to Applications and open it. If it is blocked, allow it in System Settings, under Privacy & Security. Also allow it to use the local network when asked, or it can't reach the plugs.

Enter your Tapo login when it asks. It then looks for your plugs, which takes a few seconds.

### If no plugs are found

- Check that the plugs are on the same network as the computer, and not on a guest network.
- Give their IP addresses yourself: `tapo 192.168.1.20 192.168.1.21`

## Your data and your login

- **The login** is saved in Credential Manager on Windows, or the Keychain on macOS. You can set `TAPO_USERNAME` and `TAPO_PASSWORD` instead. It is used to log in to the plugs on your own network.
- **The history** is an SQLite database, `tapo.db`. It is in `%APPDATA%\tapo` on Windows, and `~/Library/Application Support/tapo` on macOS. Backups and the log, `recorder.log`, are there too, unless you choose another folder for backups.
- **A wrong password** can lock a plug if it is tried too often, so the app stops trying when a plug rejects the login.

The plugs' local interface is not documented by TP-Link, and a firmware update could stop this app from working.

## Command line

```
tapo                 find the plugs on the network
tapo 192.168.1.20    use the given plugs
tapo -sim            use simulated plugs, and forget their history afterwards
tapo -db FILE        use FILE instead of the usual database
tapo -interval 10s   change the time between readings, which is 5 seconds
tapo -stop           stop the background recorder
tapo -version        print the version
```

`tapoprobe` is a small tool that prints readings in a terminal. `tapoprobe -discover` lists the Tapo devices on your network, without a login.

## Building from source

You need Go 1.27 or later. To try the app without any plugs:

```
go run ./cmd/tapo -sim
```

With `make`, `make build` puts both programs in `bin/`, and `make check` runs `go vet` and the tests. The tests need no plugs or login. On a Mac, `make app` builds the app bundle. `make help` lists the rest.

[IMPLEMENTATION.md](IMPLEMENTATION.md) explains how the code works, and [design.md](design.md) why it is that way.

## Licence

[Apache License 2.0](LICENSE). The plugs are read with [insomniacslk/tapo](https://github.com/insomniacslk/tapo), and the window is made with [guie](https://github.com/kpfaulkner/guie).
