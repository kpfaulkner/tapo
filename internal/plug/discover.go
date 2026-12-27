package plug

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/binary"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"hash/crc32"
	"net"
	"net/netip"
	"slices"
	"strings"
	"time"
)

const (
	discoveryPort       = 20002
	discoveryHeaderSize = 16
	discoveryInitialCRC = 0x5A6B7C8D
	discoveryResend     = time.Second
)

// Found is a device that answered discovery. Discovery needs no credentials.
type Found struct {
	Addr     netip.Addr
	Model    string
	Type     string
	MAC      string
	Protocol string // "KLAP", "TPAP" or "AES"
}

// HasEnergyMonitoring reports whether the device is a model that measures energy.
func (f Found) HasEnergyMonitoring() bool {
	return strings.HasPrefix(f.Model, "P110") || strings.HasPrefix(f.Model, "P115")
}

// Discover broadcasts on every IPv4 network until ctx is done and returns the
// devices that answered, ordered by address. The broadcast also wakes the local
// API of plugs that only start it once they have been probed.
func Discover(ctx context.Context) ([]Found, error) {
	addrs, err := broadcastAddrs()
	if err != nil {
		return nil, err
	}
	var targets []netip.AddrPort
	for _, a := range addrs {
		targets = append(targets, netip.AddrPortFrom(a, discoveryPort))
	}
	return discover(ctx, targets)
}

// discover is Discover for the given addresses.
func discover(ctx context.Context, targets []netip.AddrPort) ([]Found, error) {
	query, err := discoveryQuery()
	if err != nil {
		return nil, err
	}
	conn, err := net.ListenUDP("udp4", nil)
	if err != nil {
		return nil, fmt.Errorf("listen for discovery replies: %w", err)
	}
	defer func() { _ = conn.Close() }()

	found := map[netip.Addr]Found{}
	buf := make([]byte, 4096)
	for ctx.Err() == nil {
		// Some interfaces (VPNs, for example) refuse broadcasts, so only fail
		// if none of them accepted the packet.
		var sendErrs []error
		for _, t := range targets {
			if _, err := conn.WriteToUDPAddrPort(query, t); err != nil {
				sendErrs = append(sendErrs, err)
			}
		}
		if len(sendErrs) == len(targets) {
			return nil, fmt.Errorf("send discovery: %w", errors.Join(sendErrs...))
		}

		deadline := time.Now().Add(discoveryResend)
		if d, ok := ctx.Deadline(); ok && d.Before(deadline) {
			deadline = d
		}
		if err := conn.SetReadDeadline(deadline); err != nil {
			return nil, err
		}
		for time.Now().Before(deadline) {
			n, from, err := conn.ReadFromUDPAddrPort(buf)
			if err != nil {
				// A timeout, or Windows relaying an ICMP error for one of the
				// sends. Neither ends discovery.
				continue
			}
			if f, ok := parseDiscoveryReply(from.Addr().Unmap(), buf[:n]); ok {
				found[f.Addr] = f
			}
		}
	}

	out := make([]Found, 0, len(found))
	for _, f := range found {
		out = append(out, f)
	}
	slices.SortFunc(out, func(a, b Found) int { return a.Addr.Compare(b.Addr) })
	return out, nil
}

// discoveryQuery builds a TP-Link discovery (TDP) packet: a 16 byte header with
// a CRC over the whole packet, then JSON holding an RSA public key. The device
// encrypts its private details with that key. We don't need them, so the
// private key is discarded.
func discoveryQuery() ([]byte, error) {
	key, err := rsa.GenerateKey(rand.Reader, 1024)
	if err != nil {
		return nil, fmt.Errorf("generate discovery key: %w", err)
	}
	pub := pem.EncodeToMemory(&pem.Block{
		Type:  "RSA PUBLIC KEY",
		Bytes: x509.MarshalPKCS1PublicKey(&key.PublicKey),
	})
	body, err := json.Marshal(map[string]any{"params": map[string]string{"rsa_key": string(pub)}})
	if err != nil {
		return nil, err
	}

	p := make([]byte, discoveryHeaderSize, discoveryHeaderSize+len(body))
	p[0] = 2                                             // version
	binary.BigEndian.PutUint16(p[2:], 1)                 // op code
	binary.BigEndian.PutUint16(p[4:], uint16(len(body))) // payload size
	p[6] = 17                                            // flags
	if _, err := rand.Read(p[8:12]); err != nil {        // serial
		return nil, err
	}
	binary.BigEndian.PutUint32(p[12:], discoveryInitialCRC)
	p = append(p, body...)
	binary.BigEndian.PutUint32(p[12:], crc32.ChecksumIEEE(p))
	return p, nil
}

func parseDiscoveryReply(from netip.Addr, b []byte) (Found, bool) {
	if len(b) <= discoveryHeaderSize {
		return Found{}, false
	}
	var r struct {
		Result struct {
			Type   string `json:"device_type"`
			Model  string `json:"device_model"`
			MAC    string `json:"mac"`
			Scheme struct {
				EncryptType string `json:"encrypt_type"`
			} `json:"mgt_encrypt_schm"`
		} `json:"result"`
	}
	if json.Unmarshal(b[discoveryHeaderSize:], &r) != nil || r.Result.Model == "" {
		return Found{}, false
	}
	return Found{
		Addr:     from,
		Model:    r.Result.Model,
		Type:     r.Result.Type,
		MAC:      r.Result.MAC,
		Protocol: r.Result.Scheme.EncryptType,
	}, true
}

// broadcastAddrs returns the broadcast address of each active IPv4 network. The
// limited broadcast 255.255.255.255 alone would leave by one interface only.
func broadcastAddrs() ([]netip.Addr, error) {
	ifaces, err := net.Interfaces()
	if err != nil {
		return nil, fmt.Errorf("list network interfaces: %w", err)
	}
	out := []netip.Addr{netip.AddrFrom4([4]byte{255, 255, 255, 255})}
	for _, i := range ifaces {
		if i.Flags&net.FlagUp == 0 || i.Flags&net.FlagBroadcast == 0 {
			continue
		}
		addrs, err := i.Addrs()
		if err != nil {
			continue
		}
		for _, a := range addrs {
			if n, ok := a.(*net.IPNet); ok {
				if b, ok := broadcastOf(n); ok && !slices.Contains(out, b) {
					out = append(out, b)
				}
			}
		}
	}
	return out, nil
}

func broadcastOf(n *net.IPNet) (netip.Addr, bool) {
	ip := n.IP.To4()
	ones, bits := n.Mask.Size()
	if ip == nil || bits != 32 || ones > 30 {
		return netip.Addr{}, false
	}
	var b [4]byte
	for i := range b {
		b[i] = ip[i] | ^n.Mask[i]
	}
	return netip.AddrFrom4(b), true
}
