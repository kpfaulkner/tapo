// Package plug finds Tapo energy monitoring plugs on the local network and
// reads their energy data.
package plug

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/url"

	"github.com/insomniacslk/tapo"
)

// The library logs device details and session data, so its log is dropped.
var discard = log.New(io.Discard, "", 0)

// ErrAuthRejected means the plug refused the credentials. Do not retry with the
// same ones: plugs lock out callers after repeated failures.
var ErrAuthRejected = tapo.ErrAuthRejected

// ErrWrongPassword means the credentials don't match those of a plug that speaks
// KLAP. That is worked out on this computer, not by the plug, so trying again
// can't lock anyone out.
var ErrWrongPassword = errors.New("wrong email or password")

// LoginRejected reports whether err is about the credentials, whichever protocol
// the plug speaks.
func LoginRejected(err error) bool {
	return errors.Is(err, ErrAuthRejected) || errors.Is(err, ErrWrongPassword)
}

// Credentials are those of the TP-Link account that owns the plugs. Both fields
// are case sensitive.
type Credentials struct {
	Username, Password string
}

// Info identifies a plug.
type Info struct {
	Name     string
	Model    string
	MAC      string // stays the same when the IP address changes
	Firmware string
	On       bool
}

// Reading is one energy sample. The two parts come from separate calls, and
// either is nil if the plug's firmware does not offer it.
type Reading struct {
	Usage *Usage
	Meter *Meter
}

// PowerWatts returns the current power draw.
func (r Reading) PowerWatts() float64 {
	switch {
	case r.Meter != nil:
		return float64(r.Meter.PowerMilliwatts) / 1000
	case r.Usage != nil:
		return float64(r.Usage.PowerMilliwatts) / 1000
	}
	return 0
}

// Usage holds the plug's running totals.
type Usage struct {
	PowerMilliwatts int `json:"current_power"`
	TodayWh         int `json:"today_energy"`
	MonthWh         int `json:"month_energy"`
	TodayMinutes    int `json:"today_runtime"`
	MonthMinutes    int `json:"month_runtime"`
}

// Meter holds the plug's electrical measurements.
type Meter struct {
	PowerMilliwatts   int `json:"power_mw"`
	VoltageMillivolts int `json:"voltage_mv"`
	CurrentMilliamps  int `json:"current_ma"`
	EnergyWh          int `json:"energy_wh"`
}

// Client talks to one plug. It logs in when needed and is not safe for
// concurrent use; use one Client per plug.
type Client struct {
	host    string
	creds   Credentials
	session tapo.Session
	// login is replaced in tests.
	login func(host string, creds Credentials) (tapo.Session, error)
}

// NewClient returns a client for the plug at host, an IP address or host name.
func NewClient(host string, creds Credentials) *Client {
	return &Client{host: host, creds: creds, login: login}
}

func login(host string, creds Credentials) (tapo.Session, error) {
	return loginWith(tapo.NewTpapSession(discard), tapo.NewKlapSession(discard), host, creds)
}

// klapMismatch is what the library says when the credentials don't match. It has
// no error value for that.
const klapMismatch = "KLAP handshake1 failed: authentication failed"

// loginWith picks the protocol the plug speaks. Since firmware 1.4.0 that is KLAP
// when "Third-Party Compatibility" is on in the Tapo app, and TPAP when it is
// off. The library's own Plug.Handshake is not used because it can fall back to
// the original protocol, which does not authenticate the device.
func loginWith(tpap, klap tapo.Session, host string, creds Credentials) (tapo.Session, error) {
	tpapErr := tpap.Handshake(host, creds.Username, creds.Password)
	if tpapErr == nil {
		return tpap, nil
	}
	if errors.Is(tpapErr, tapo.ErrAuthRejected) {
		return nil, tpapErr
	}
	klapErr := klap.Handshake(host, creds.Username, creds.Password)
	if klapErr == nil {
		return klap, nil
	}
	// If the first attempt didn't even get an answer, the network is to blame.
	var noAnswer *url.Error
	if klapErr.Error() == klapMismatch && !errors.As(tpapErr, &noAnswer) {
		return nil, fmt.Errorf("KLAP: %w", ErrWrongPassword)
	}
	return nil, errors.Join(fmt.Errorf("TPAP: %w", tpapErr), fmt.Errorf("KLAP: %w", klapErr))
}

// Protocol names the protocol in use, or is empty before the first login.
func (c *Client) Protocol() string {
	switch c.session.(type) {
	case *tapo.TpapSession:
		return "TPAP"
	case *tapo.KlapSession:
		return "KLAP"
	}
	return ""
}

// Info reads the plug's name, model and state.
func (c *Client) Info(ctx context.Context) (Info, error) {
	var r struct {
		Nickname string `json:"nickname"`
		Model    string `json:"model"`
		MAC      string `json:"mac"`
		Firmware string `json:"fw_ver"`
		On       bool   `json:"device_on"`
	}
	if err := c.call(ctx, "get_device_info", nil, &r); err != nil {
		return Info{}, err
	}
	name := r.Nickname
	if b, err := base64.StdEncoding.DecodeString(name); err == nil {
		name = string(b)
	}
	return Info{Name: name, Model: r.Model, MAC: r.MAC, Firmware: r.Firmware, On: r.On}, nil
}

// Read takes an energy sample. It fails only if the plug offers neither kind of
// data or cannot be reached.
func (c *Client) Read(ctx context.Context) (Reading, error) {
	var r Reading
	var usage Usage
	usageErr := c.call(ctx, "get_energy_usage", nil, &usage)
	if usageErr == nil {
		r.Usage = &usage
	} else if !isDeviceError(usageErr) {
		return Reading{}, usageErr
	}
	var meter Meter
	meterErr := c.call(ctx, "get_emeter_data", nil, &meter)
	if meterErr == nil {
		r.Meter = &meter
	} else if !isDeviceError(meterErr) {
		return Reading{}, meterErr
	}
	if r.Usage == nil && r.Meter == nil {
		return Reading{}, errors.Join(usageErr, meterErr)
	}
	return r, nil
}

// deviceError is an error code from the plug itself, as opposed to a failure to
// talk to it.
type deviceError struct {
	method string
	code   tapo.TapoStatus
}

func (e *deviceError) Error() string {
	return fmt.Sprintf("%s: device error %d (%v)", e.method, int(e.code), e.code)
}

// ErrRefused means that the plug itself answered with an error, for example as its
// firmware does not have the request.
var ErrRefused = errors.New("refused by the plug")

func (e *deviceError) Is(target error) bool { return target == ErrRefused }

func isDeviceError(err error) bool {
	var d *deviceError
	return errors.As(err, &d)
}

// call runs one method, with params unless that is nil, logging in first if there is no session. Any failure to
// talk to the plug drops the session, so the next call logs in again.
func (c *Client) call(ctx context.Context, method string, params, out any) error {
	type result struct {
		session tapo.Session
		resp    *tapo.UntypedResponse
		err     error
	}
	// The library takes no context and its KLAP requests have no timeout, so
	// run it aside and abandon it, session included, once ctx is done.
	done := make(chan result, 1)
	session := c.session
	go func() {
		var r result
		defer func() {
			// The library slices some replies without checking their length.
			if p := recover(); p != nil {
				r = result{err: fmt.Errorf("malformed reply: %v", p)}
			}
			done <- r
		}()
		if session == nil {
			if session, r.err = c.login(c.host, c.creds); r.err != nil {
				r.err = fmt.Errorf("login: %w", r.err)
				return
			}
		}
		r.session = session
		request := map[string]any{"method": method}
		if params != nil {
			request["params"] = params
		}
		payload, err := json.Marshal(request)
		if err != nil {
			r.err = err
			return
		}
		r.resp, r.err = session.Request(payload)
	}()

	c.session = nil
	var r result
	select {
	case <-ctx.Done():
		return fmt.Errorf("%s: %w", method, ctx.Err())
	case r = <-done:
	}
	if r.err != nil {
		return fmt.Errorf("%s: %w", method, r.err)
	}
	if r.resp.ErrorCode == tapo.StatusSessionTimeout {
		return fmt.Errorf("%s: %w", method, r.resp.ErrorCode)
	}
	c.session = r.session
	if r.resp.ErrorCode != tapo.StatusSuccess {
		return &deviceError{method, r.resp.ErrorCode}
	}
	if r.resp.Result == nil {
		return fmt.Errorf("%s: empty result", method)
	}
	if err := json.Unmarshal(*r.resp.Result, out); err != nil {
		return fmt.Errorf("%s: decode result: %w", method, err)
	}
	return nil
}
