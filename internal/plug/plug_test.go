package plug

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"hash/crc32"
	"net"
	"net/netip"
	"testing"
	"time"

	"github.com/insomniacslk/tapo"
)

// fakeSession answers with canned replies, keyed by method.
type fakeSession struct {
	replies map[string]string
	err     error
	block   chan struct{}
	last    string // request
}

func (f *fakeSession) Handshake(_, _, _ string) error { return nil }
func (f *fakeSession) Host() string                   { return "" }
func (f *fakeSession) Request(p []byte) (*tapo.UntypedResponse, error) {
	if f.block != nil {
		<-f.block
	}
	if f.err != nil {
		return nil, f.err
	}
	f.last = string(p)
	var req struct {
		Method string `json:"method"`
	}
	if err := json.Unmarshal(p, &req); err != nil {
		return nil, err
	}
	reply, ok := f.replies[req.Method]
	if !ok {
		reply = `{"error_code":-1001}`
	}
	var r tapo.UntypedResponse
	return &r, json.Unmarshal([]byte(reply), &r)
}

func clientWith(s tapo.Session, logins *int) *Client {
	c := NewClient("plug", Credentials{})
	c.login = func(string, Credentials) (tapo.Session, error) {
		*logins++
		return s, nil
	}
	return c
}

const (
	usageReply = `{"error_code":0,"result":{"today_runtime":90,"month_runtime":900,"today_energy":120,"month_energy":3400,"current_power":7400}}`
	// Values captured from a P110M on firmware 1.4.4.
	meterReply = `{"error_code":0,"result":{"current_ma":164,"voltage_mv":119716,"power_mw":7387,"energy_wh":851,"energy_mwh":851358}}`
)

func TestReadCombinesBothSources(t *testing.T) {
	logins := 0
	c := clientWith(&fakeSession{replies: map[string]string{
		"get_energy_usage": usageReply, "get_emeter_data": meterReply}}, &logins)
	r, err := c.Read(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if r.PowerWatts() != 7.387 || r.Usage.TodayWh != 120 || r.Usage.MonthWh != 3400 || r.Meter.VoltageMillivolts != 119716 {
		t.Errorf("unexpected reading: %+v %+v", r.Usage, r.Meter)
	}
	if logins != 1 {
		t.Errorf("logged in %d times, want 1", logins)
	}
}

func TestInfo(t *testing.T) {
	logins := 0
	c := clientWith(&fakeSession{replies: map[string]string{"get_device_info": `{"error_code":0,"result":{"nickname":"TGFtcA==",` +
		`"model":"P110M","mac":"02-00-00-00-00-01","fw_ver":"1.4.1","device_on":true}}`}}, &logins)
	got, err := c.Info(context.Background())
	want := Info{Name: "Lamp", Model: "P110M", MAC: "02-00-00-00-00-01", Firmware: "1.4.1", On: true}
	if err != nil || got != want {
		t.Errorf("got %+v, error %v; want %+v", got, err, want)
	}
}

func TestReadToleratesOneMissingSource(t *testing.T) {
	for method, reply := range map[string]string{"get_energy_usage": usageReply, "get_emeter_data": meterReply} {
		logins := 0
		c := clientWith(&fakeSession{replies: map[string]string{method: reply}}, &logins)
		r, err := c.Read(context.Background())
		if err != nil || r.PowerWatts() == 0 {
			t.Errorf("%s only: reading %+v, error %v", method, r, err)
		}
	}
	logins := 0
	if _, err := clientWith(&fakeSession{}, &logins).Read(context.Background()); err == nil {
		t.Error("no source at all: want an error")
	}
}

func TestFailureLogsInAgain(t *testing.T) {
	logins := 0
	s := &fakeSession{err: errors.New("connection reset")}
	c := clientWith(s, &logins)
	if _, err := c.Read(context.Background()); err == nil {
		t.Fatal("want an error")
	}
	s.err = nil
	s.replies = map[string]string{"get_energy_usage": usageReply}
	if _, err := c.Read(context.Background()); err != nil {
		t.Fatal(err)
	}
	if logins != 2 {
		t.Errorf("logged in %d times, want 2", logins)
	}
}

func TestUnresponsivePlugTimesOut(t *testing.T) {
	logins := 0
	s := &fakeSession{block: make(chan struct{})}
	defer close(s.block)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	if _, err := clientWith(s, &logins).Read(ctx); !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("got %v, want a deadline error", err)
	}
}

func TestDiscoveryQuery(t *testing.T) {
	p, err := discoveryQuery()
	if err != nil {
		t.Fatal(err)
	}
	if got := int(binary.BigEndian.Uint16(p[4:])); got != len(p)-16 {
		t.Errorf("payload size %d, want %d", got, len(p)-16)
	}
	crc := binary.BigEndian.Uint32(p[12:])
	binary.BigEndian.PutUint32(p[12:], discoveryInitialCRC)
	if want := crc32.ChecksumIEEE(p); crc != want {
		t.Errorf("CRC %x, want %x", crc, want)
	}
}

func TestParseDiscoveryReply(t *testing.T) {
	addr := netip.MustParseAddr("192.168.1.100")
	body := `{"error_code":0,"result":{"device_type":"SMART.TAPOPLUG","device_model":"P110M(US)","mac":"AA-BB-CC-DD-EE-FF","mgt_encrypt_schm":{"encrypt_type":"TPAP"}}}`
	f, ok := parseDiscoveryReply(addr, append(make([]byte, 16), body...))
	if !ok || f.Model != "P110M(US)" || f.Protocol != "TPAP" || f.Addr != addr {
		t.Errorf("got %+v, %v", f, ok)
	}
	for _, bad := range [][]byte{nil, make([]byte, 16), append(make([]byte, 16), "junk"...)} {
		if _, ok := parseDiscoveryReply(addr, bad); ok {
			t.Errorf("accepted %q", bad)
		}
	}
}

func TestBroadcastOf(t *testing.T) {
	for cidr, want := range map[string]string{"192.168.1.20/24": "192.168.1.255", "10.1.2.3/22": "10.1.3.255", "10.0.0.1/32": ""} {
		ip, n, _ := net.ParseCIDR(cidr)
		n.IP = ip
		b, ok := broadcastOf(n)
		if ok != (want != "") || (ok && b.String() != want) {
			t.Errorf("%s: got %v %v, want %q", cidr, b, ok, want)
		}
	}
}

func TestHasEnergyMonitoring(t *testing.T) {
	for model, want := range map[string]bool{"P110M(AU)": true, "P115": true, "P100": false, "L530": false} {
		if got := (Found{Model: model}).HasEnergyMonitoring(); got != want {
			t.Errorf("%s: got %t, want %t", model, got, want)
		}
	}
}
