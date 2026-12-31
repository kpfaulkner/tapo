package main

import (
	"bytes"
	"context"
	"errors"
	"net/netip"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/kpfaulkner/tapo/internal/plug"
)

// output collects what several plugs print at once.
type output struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (o *output) Write(b []byte) (int, error) {
	o.mu.Lock()
	defer o.mu.Unlock()
	return o.b.Write(b)
}

func wantOutput(t *testing.T, o *output, texts ...string) {
	t.Helper()
	for _, text := range texts {
		if !strings.Contains(o.b.String(), text) {
			t.Errorf("no %q in:\n%s", text, o.b.String())
		}
	}
}

var me = plug.Credentials{Username: "me", Password: "secret"}

func TestRun(t *testing.T) {
	found := []plug.Found{
		{Addr: netip.MustParseAddr("192.0.2.1"), Model: "P110M(AU)", Type: "SMART.TAPOPLUG", Protocol: "KLAP"},
		{Addr: netip.MustParseAddr("192.0.2.2"), Model: "L530"}, // a bulb
		{Addr: netip.MustParseAddr("192.0.2.3"), Model: "P115"},
	}
	problem := errors.New("no network")
	for name, tt := range map[string]struct {
		hosts        []string
		discoverOnly bool
		found        []plug.Found
		discoverErr  error
		loginErr     error
		bad          string // the plug that fails

		read    []string
		output  []string
		wantErr string
	}{
		"energy plugs that are found": {found: found, read: []string{"192.0.2.1", "192.0.2.3"}, output: []string{"192.0.2.1", "KLAP", "L530"}},
		"only the given plugs":        {hosts: []string{"192.0.2.9"}, discoverErr: problem, read: []string{"192.0.2.9"}},
		"only discover":               {discoverOnly: true, found: found, loginErr: problem, output: []string{"192.0.2.2", "3 device(s)"}},
		"discover with a given plug":  {hosts: []string{"192.0.2.9"}, discoverOnly: true, found: found, output: []string{"3 device(s)"}},
		"discovery fails":             {discoverErr: problem, wantErr: "no network"},
		"only a bulb":                 {found: found[1:2], wantErr: "no energy monitoring plugs found"},
		"no login":                    {found: found, loginErr: problem, wantErr: "no network"},
		"one of two fails":            {found: found, bad: "192.0.2.1", read: []string{"192.0.2.1", "192.0.2.3"}, wantErr: "1 of 2 plug(s) failed"},
	} {
		t.Run(name, func(t *testing.T) {
			var out output
			p := probe{out: &out,
				discover: func(ctx context.Context) ([]plug.Found, error) {
					if _, limited := ctx.Deadline(); !limited {
						t.Error("discovery can go on for ever")
					}
					return tt.found, tt.discoverErr
				},
				login: func() (plug.Credentials, error) { return me, tt.loginErr }}
			var mu sync.Mutex
			var read []string
			err := p.run(t.Context(), tt.hosts, tt.discoverOnly, time.Second, func(_ context.Context, host string, account plug.Credentials) error {
				mu.Lock()
				defer mu.Unlock()
				if account != me {
					t.Errorf("%s: logs in as %+v", host, account)
				}
				read = append(read, host)
				if host == tt.bad {
					return errors.New("unreachable")
				}
				return nil
			})
			if tt.wantErr == "" && err != nil || tt.wantErr != "" && (err == nil || !strings.Contains(err.Error(), tt.wantErr)) {
				t.Errorf("error %v, want %q", err, tt.wantErr)
			}
			if slices.Sort(read); !slices.Equal(read, tt.read) {
				t.Errorf("read %q, want %q", read, tt.read)
			}
			wantOutput(t, &out, tt.output...)
		})
	}
}

// moody is a plug whose readings fail in turn as errs says, and then work.
type moody struct {
	fakePlug
	infos, reads int
	infoErr      error
	errs         []error
	reading      plug.Reading
}

func (m *moody) Info(ctx context.Context) (plug.Info, error) {
	m.infos++
	if m.infoErr != nil {
		return plug.Info{}, m.infoErr
	}
	return m.fakePlug.Info(ctx)
}

func (m *moody) Read(context.Context) (plug.Reading, error) {
	m.reads++
	if m.reads <= len(m.errs) && m.errs[m.reads-1] != nil {
		return plug.Reading{}, m.errs[m.reads-1]
	}
	return m.reading, nil
}

func probeOf(s source) (probe, *output) {
	out := &output{}
	return probe{out: out, connect: func(string, plug.Credentials) source { return s }}, out
}

func TestPollOnce(t *testing.T) {
	full := &moody{reading: plug.Reading{
		Meter: &plug.Meter{PowerMilliwatts: 61_500, VoltageMillivolts: 241_300, CurrentMilliamps: 255},
		Usage: &plug.Usage{TodayWh: 1234, MonthWh: 56_789}}}
	p, out := probeOf(full)
	if err := p.poll(t.Context(), "192.0.2.1", me, 0); err != nil || full.reads != 1 {
		t.Errorf("read %d times, error %v", full.reads, err)
	}
	wantOutput(t, out, `"Fridge" P110M, firmware 1.4.1, KLAP, on=false`,
		`"Fridge" 61.5 W  241.3 V  0.255 A  today 1.234 kWh  month 56.789 kWh`)

	// A plug that gives only one of the two.
	p, out = probeOf(&moody{reading: plug.Reading{Usage: &plug.Usage{PowerMilliwatts: 5000}}})
	if err := p.poll(t.Context(), "192.0.2.1", me, 0); err != nil {
		t.Error(err)
	}
	wantOutput(t, out, `5.0 W  today 0.000 kWh`)

	p, out = probeOf(&moody{infoErr: errors.New("first\nsecond")})
	if err := p.poll(t.Context(), "192.0.2.1", me, 0); err == nil {
		t.Error("no error")
	}
	wantOutput(t, out, "ERROR first; second\n")
}

func TestPollGoesOn(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		// It goes on after a problem, and asks for the name only once.
		m := &moody{errs: []error{nil, errors.New("busy")}, reading: plug.Reading{Usage: &plug.Usage{}}}
		p, out := probeOf(m)
		ctx, cancel := context.WithTimeout(t.Context(), 35*time.Second)
		defer cancel()
		if err := p.poll(ctx, "192.0.2.1", me, 10*time.Second); err != nil {
			t.Errorf("stopping it gives error %v", err)
		}
		if m.reads != 4 || m.infos != 1 {
			t.Errorf("read %d times, want 4; asked for the name %d times, want 1", m.reads, m.infos)
		}
		wantOutput(t, out, "ERROR busy")

		// But not with a wrong password, as that can lock the account.
		m = &moody{errs: []error{plug.ErrAuthRejected}}
		p, _ = probeOf(m)
		if err := p.poll(t.Context(), "192.0.2.1", me, 10*time.Second); !errors.Is(err, plug.ErrAuthRejected) || m.reads != 1 {
			t.Errorf("tried %d times, error %v", m.reads, err)
		}
	})
}

// stuck is a plug that only stops answering when it is told to.
type stuck struct{ fakePlug }

func (*stuck) Read(ctx context.Context) (plug.Reading, error) {
	<-ctx.Done()
	return plug.Reading{}, ctx.Err()
}

func TestPollStuckPlug(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		// Stopping the program is not a problem with the plug.
		p, out := probeOf(&stuck{})
		ctx, cancel := context.WithTimeout(t.Context(), time.Second)
		defer cancel()
		if err := p.poll(ctx, "192.0.2.1", me, 0); err != nil || strings.Contains(out.b.String(), "ERROR") {
			t.Errorf("stopped: error %v, output:\n%s", err, out.b.String())
		}

		p, _ = probeOf(&stuck{})
		began := time.Now()
		if err := p.poll(t.Context(), "192.0.2.1", me, 0); !errors.Is(err, context.DeadlineExceeded) || time.Since(began) != readTimeout {
			t.Errorf("gave up after %v with error %v, want %v", time.Since(began), err, readTimeout)
		}
	})
}

func TestRemembered(t *testing.T) {
	problem := errors.New("not\nallowed")
	history := func(more string, err error) func(context.Context, source, time.Time) (string, error) {
		return func(context.Context, source, time.Time) (string, error) { return more, err }
	}
	p, out := probeOf(&fakePlug{})
	if err := p.remembered(t.Context(), "192.0.2.1", me, history("the hours\n", nil)); err != nil {
		t.Error(err)
	}
	wantOutput(t, out, `"Fridge" P110M`, "30 Wh today, 900 Wh this month\nthe hours\n")

	// What it got before a problem is printed as well.
	p, out = probeOf(&fakePlug{})
	if err := p.remembered(t.Context(), "192.0.2.1", me, history("some hours\n", problem)); !errors.Is(err, problem) {
		t.Errorf("error %v", err)
	}
	wantOutput(t, out, `"Fridge" P110M`, "some hours\n192.0.2.1", "ERROR not; allowed\n")

	p, out = probeOf(&moody{infoErr: problem})
	if err := p.remembered(t.Context(), "192.0.2.1", me, func(context.Context, source, time.Time) (string, error) {
		t.Error("asks a plug that doesn't answer for more")
		return "", nil
	}); !errors.Is(err, problem) {
		t.Errorf("error %v", err)
	}
	wantOutput(t, out, "ERROR not; allowed\n")
}
