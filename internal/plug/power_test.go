package plug

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"
)

func TestPowerHistory(t *testing.T) {
	logins := 0
	loc := time.FixedZone("ACST", 9*3600+1800)
	from := time.Date(2026, 12, 25, 22, 43, 10, 0, loc)
	start := time.Date(2026, 12, 25, 22, 45, 0, 0, loc)
	s := &fakeSession{replies: map[string]string{"get_power_data": fmt.Sprintf(
		`{"error_code":0,"result":{"start_timestamp":%d,"end_timestamp":%d,"interval":5,"data":[120,0,null,-1]}}`,
		start.Unix(), start.Add(20*time.Minute).Unix())}}
	c := clientWith(s, &logins)
	got, err := c.PowerHistory(context.Background(), from, from.Add(20*time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	if want := fmt.Sprintf(`"params":{"start_timestamp":%d,"end_timestamp":%d,"interval":5}`, start.Unix(), start.Add(20*time.Minute).Unix()); !strings.Contains(s.last, want) {
		t.Errorf("asked %s, want %s", s.last, want)
	}
	want := []PowerPoint{{start, 120, true}, {start.Add(5 * time.Minute), 0, true}, {start.Add(10 * time.Minute), 0, false}, {start.Add(15 * time.Minute), 0, false}}
	if fmt.Sprint(got) != fmt.Sprint(want) {
		t.Errorf("got %v, want %v", got, want)
	}

	// Times that are whole steps already stay as they are.
	if _, err := c.PowerHistory(context.Background(), start, start.Add(20*time.Minute)); err != nil {
		t.Errorf("whole steps: %v", err)
	}
	if want := fmt.Sprintf(`"start_timestamp":%d`, start.Unix()); !strings.Contains(s.last, want) {
		t.Errorf("asked %s, want %s", s.last, want)
	}

	if _, err := c.PowerHistory(context.Background(), from, from.Add(13*time.Hour)); err == nil {
		t.Error("13 hours at once: want an error")
	}
	s.replies = map[string]string{"get_power_data": `{"error_code":0,"result":{}}`}
	if _, err := c.PowerHistory(context.Background(), from, from.Add(time.Hour)); err == nil {
		t.Error("an empty reply: want an error")
	}
	s.replies = nil
	if _, err := c.PowerHistory(context.Background(), from, from.Add(time.Hour)); !errors.Is(err, ErrRefused) {
		t.Errorf("a plug that does not know it: %v", err)
	}
}
