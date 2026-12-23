# M0 findings: reading energy data from the Tapo P110M

Researched 2026-12-23.

**Result: feasible in Go over the local network, but not yet confirmed against our own plugs.**

## Chosen route: Tapo local API

Each plug runs an HTTP API on the LAN. It needs the TP-Link account email and password (case sensitive).

Since firmware 1.4.0 a plug speaks one of two login protocols, depending on
Me > Third-Party Services > Third-Party Compatibility in the Tapo app:

| Setting | Protocol |
| --- | --- |
| On | KLAP |
| Off | TPAP (SPAKE2+ login) |

We use `github.com/insomniacslk/tapo` v1.2.0 (MIT), which has both. Most other Go libraries looked at are KLAP or older only.
A P110M session captured on firmware 1.4.4, in the test data of the Rust library `mihai-dinculescu/tapo`,
uses the TPAP options that the Go library implements.

Data available:

- `get_energy_usage`: power (mW), energy today and this month (Wh), runtime (minutes)
- `get_emeter_data`: power (mW), voltage (mV), current (mA), energy (Wh). Present in the P110M capture.

## Alternative: Matter

P110M firmware 1.3.2 and later reports energy over Matter according to TP-Link's forum announcement.
`github.com/SukramJ/go-fabric` is a Go Matter controller, but is new and large. Each plug would also have to be
paired with our app. Keep as a fallback if TP-Link closes the local API.

## Risks

- The local API is unofficial. TP-Link has changed the login before and may again.
- Repeated failed logins can lock a plug, so the client must not retry rejected credentials.
- Some firmware reportedly starts the local API only after a discovery packet (UDP 20002).

## Trying it

    go run ./cmd/tapoprobe -discover            # list devices, no login
    go run ./cmd/tapoprobe                      # read all energy plugs found
    go run ./cmd/tapoprobe -interval 10s IP...  # poll specific plugs
