# Tapo Energy Monitor

A desktop app that records the energy use of TP-Link Tapo smart plugs, and shows what each of them costs you. It reads the plugs directly over your own network and keeps the history on your computer.

This is an unofficial project. It is not affiliated with, or endorsed by, TP-Link.

## A quick look

### What is using power, and when

![The Graphs tab with the last 24 hours: a line for the power of each plug, and bars for the energy used in each hour](docs/tapo1.png)

The Graphs tab, here with the last 24 hours. Each plug has its own colour.

- **The figures at the top** are for all plugs together: the average power, the energy used and what it cost in this period, and the power right now.
- **The lines** show the power of each plug. The blue one, "floater", stands out: it drew about 1,000 W from 01:00 to 06:00, and again in the evening from 19:00.
- **Dashed lines** are from times when the app wasn't recording. It got them from the plugs' own memory afterwards.
- **The bars** show the energy used in each hour, divided by plug. The taller the bar, the more was used.

The menus above choose the period, the plugs, and an earlier period to compare with. Drag across a graph to zoom in, and click a line to add a note about what was happening.

### Entering your prices

<img src="docs/tapo2.png" alt="The Prices screen, with prices for different times on weekdays and at weekends" width="500">

To work out costs, the app needs the prices from your electricity bill. Choose Prices on the Costs tab to enter them. In this example:

- **Weekdays have a peak price:** $0.591 per kWh from 14:00 to 20:00, more than twice the price at other times.
- **Weekends have their own prices,** without that peak.
- **The prices apply from a date.** When they change, "New prices from..." adds the new ones, and earlier use keeps its old price.

If your price is always the same, one line is enough. You can also enter a daily supply charge, and "Add a season" is for prices that depend on the time of year.

### What it costs

![The Graphs tab with the total cost so far of each plug over the last 24 hours](docs/tapo3.png)

The same 24 hours, with "Total cost so far ($)" chosen above the lines. Each line adds up what a plug has cost since the start of the period, so where it ends is the total for that plug.

- **A steep line** means that the plug is costing a lot at that moment. A flat one costs next to nothing.
- **"floater" cost the most,** about $2.75 of the $7.50 in total, although it was only on for part of the day.
- **The price matters too.** Most lines get steeper at 14:00, when the peak price starts, and less steep at 20:00, when it ends.

The Costs tab has the totals for each plug in a table. Choose "This bill" there for an estimate of your current bill.

## What it does

- **Live readings:** the power now, and the energy used today and this month, for each plug and in total.
- **Graphs:** power, energy and cost from the last hour up to the last 30 days, or any part of the history that you zoom in on. You can compare with an earlier period, and add notes to mark what was happening.
- **Costs:** prices can depend on the time of day, weekends, the season and the date. There is an estimate of your current bill, including the daily supply charge. It only covers what is plugged into your Tapo plugs.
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
