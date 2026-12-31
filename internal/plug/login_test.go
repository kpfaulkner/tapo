package plug

import (
	"crypto/sha1"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/insomniacslk/tapo"
)

// protocol is one of the ways to log in.
type protocol struct {
	fakeSession
	loginErr error
	logins   []string
}

func (p *protocol) Handshake(host, username, password string) error {
	p.logins = append(p.logins, host+" "+username+" "+password)
	return p.loginErr
}

func TestLoginPicksTheProtocol(t *testing.T) {
	refused := errors.New("not found")
	rejected := fmt.Errorf("wrong password: %w", tapo.ErrAuthRejected)
	for _, tt := range []struct {
		name       string
		tpap, klap error
		want       string // the protocol used
		klapLogins int
	}{
		{"TPAP", nil, nil, "TPAP", 0},
		{"KLAP only", refused, nil, "KLAP", 1},
		// Plugs lock out callers after a few failures, so don't try again.
		{"wrong password", rejected, nil, "", 0},
		{"neither", refused, errors.New("no route"), "", 1},
	} {
		tpap, klap := &protocol{loginErr: tt.tpap}, &protocol{loginErr: tt.klap}
		s, err := loginWith(tpap, klap, "plug", Credentials{Username: "me", Password: "secret"})
		got := ""
		switch s {
		case tapo.Session(tpap):
			got = "TPAP"
		case tapo.Session(klap):
			got = "KLAP"
		}
		if got != tt.want || (err == nil) != (tt.want != "") {
			t.Errorf("%s: logged in with %q, error %v", tt.name, got, err)
		}
		if errors.Is(err, ErrAuthRejected) != (tt.tpap == rejected) {
			t.Errorf("%s: error %v", tt.name, err)
		}
		if len(tpap.logins) != 1 || len(klap.logins) != tt.klapLogins {
			t.Errorf("%s: %d and %d logins", tt.name, len(tpap.logins), len(klap.logins))
		}
		for _, l := range append(tpap.logins, klap.logins...) {
			if l != "plug me secret" {
				t.Errorf("%s: logged in with other details", tt.name)
			}
		}
		if tt.klap != nil && (!errors.Is(err, tt.tpap) || !errors.Is(err, tt.klap)) {
			t.Errorf("%s: %v doesn't give both reasons", tt.name, err)
		}
	}
}

// These use the library's own sessions, as a wrong password is recognised by the
// text of its error.
func TestWrongPasswordWithKLAP(t *testing.T) {
	sum := func(s string) []byte { h := sha1.Sum([]byte(s)); return h[:] }
	user := sha256.Sum256(append(sum("me"), sum("secret")...))
	broken := false
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/app/handshake1" && !broken:
			local, _ := io.ReadAll(r.Body)
			remote := []byte("0123456789abcdef")
			proof := sha256.Sum256(append(append(local, remote...), user[:]...))
			_, _ = w.Write(append(remote, proof[:]...))
		case r.URL.Path == "/app/handshake2" && !broken:
		default:
			http.Error(w, "no", http.StatusForbidden)
		}
	}))
	defer srv.Close()
	host := strings.TrimPrefix(srv.URL, "http://")

	if s, err := login(host, Credentials{"me", "secret"}); err != nil {
		t.Errorf("right password: %v", err)
	} else if _, ok := s.(*tapo.KlapSession); !ok {
		t.Errorf("right password: logged in with %T", s)
	}
	_, err := login(host, Credentials{"me", "wrong"})
	if !errors.Is(err, ErrWrongPassword) || !LoginRejected(err) || errors.Is(err, ErrAuthRejected) {
		t.Errorf("wrong password: %v", err)
	}
	broken = true
	if _, err := login(host, Credentials{"me", "secret"}); err == nil || LoginRejected(err) {
		t.Errorf("plug fails: %v", err)
	}
}

// A plug that speaks TPAP and was out of reach for a moment is not taken for one
// with another password.
func TestNoAnswerIsNotAWrongPassword(t *testing.T) {
	tpap := &protocol{loginErr: fmt.Errorf("not TPAP: %w", &url.Error{Op: "Post", URL: "http://plug/", Err: errors.New("timeout")})}
	klap := &protocol{loginErr: errors.New(klapMismatch)}
	if _, err := loginWith(tpap, klap, "plug", Credentials{}); err == nil || LoginRejected(err) {
		t.Errorf("got %v", err)
	}
}
