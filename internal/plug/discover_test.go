package plug

import (
	"context"
	"net"
	"net/netip"
	"slices"
	"testing"
	"time"
)

// TestDiscover searches on this computer only, with stand-ins for the devices.
func TestDiscover(t *testing.T) {
	// device answers the n-th search it gets, twice.
	device := func(n int, reply string) netip.AddrPort {
		t.Helper()
		conn, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = conn.Close() })
		go func() {
			b := make([]byte, 4096)
			for i := 1; ; i++ {
				size, from, err := conn.ReadFromUDPAddrPort(b)
				if err != nil {
					return
				}
				if i >= n && size > discoveryHeaderSize {
					for range 2 {
						_, _ = conn.WriteToUDPAddrPort(append(make([]byte, discoveryHeaderSize), reply...), from)
					}
				}
			}
		}()
		return conn.LocalAddr().(*net.UDPAddr).AddrPort()
	}
	search := func(targets ...netip.AddrPort) ([]Found, error) {
		ctx, cancel := context.WithTimeout(t.Context(), 1500*time.Millisecond) // it searches twice
		defer cancel()
		return discover(ctx, targets)
	}
	const reply = `{"result":{"device_type":"SMART.TAPOPLUG","device_model":"P110M(AU)","mac":"M","mgt_encrypt_schm":{"encrypt_type":"KLAP"}}}`
	want := []Found{{Addr: netip.MustParseAddr("127.0.0.1"), Model: "P110M(AU)", Type: "SMART.TAPOPLUG", MAC: "M", Protocol: "KLAP"}}
	refused := netip.MustParseAddrPort("[::1]:9") // can't be sent to, like some VPNs

	if got, err := search(refused, device(1, "nonsense"), device(1, reply)); err != nil || !slices.Equal(got, want) {
		t.Errorf("got %+v, error %v", got, err)
	}
	if got, err := search(device(2, reply)); err != nil || !slices.Equal(got, want) {
		t.Errorf("a device that misses the first search: %+v, error %v", got, err)
	}
	if got, err := search(device(1, "nonsense")); err != nil || len(got) != 0 {
		t.Errorf("no devices: %+v, error %v", got, err)
	}
	if _, err := search(refused); err == nil {
		t.Error("no network at all: want an error")
	}
}

func TestBroadcastAddrs(t *testing.T) {
	got, err := broadcastAddrs()
	if err != nil || len(got) == 0 || got[0] != netip.MustParseAddr("255.255.255.255") {
		t.Fatalf("got %v, error %v", got, err)
	}
	// All networks of this computer, once each.
	sorted := slices.SortedFunc(slices.Values(got), netip.Addr.Compare)
	if len(slices.Compact(sorted)) != len(got) {
		t.Errorf("twice in %v", got)
	}
	ifaces, err := net.Interfaces()
	if err != nil {
		t.Fatal(err)
	}
	for _, i := range ifaces {
		addrs, _ := i.Addrs()
		for _, a := range addrs {
			n, ok := a.(*net.IPNet)
			if !ok {
				continue
			}
			b, ok := broadcastOf(n)
			usable := ok && i.Flags&net.FlagUp != 0 && i.Flags&net.FlagBroadcast != 0
			if usable && !slices.Contains(got, b) {
				t.Errorf("%s (%v) is left out of %v", i.Name, n, got)
			}
			if ok && n.IP.IsLoopback() && slices.Contains(got, b) {
				t.Errorf("searches on this computer itself: %v", got)
			}
		}
	}
}
