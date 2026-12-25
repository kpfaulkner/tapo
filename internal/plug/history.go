package plug

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"
)

// MaxHistoryDays is how many days a plug gives in one request.
const MaxHistoryDays = 8

// History is the energy use that a plug remembers by itself.
type History struct {
	Clock time.Time // of the plug, read as a time in the time zone that was asked for
	Days  []HistoryDay
}

// HistoryDay is the use in each hour of a local day, in Wh. There are 24, also when
// the clocks change, but fewer on the day that the plug's clock is in: up to and
// including the current hour. The plug gives 0 for hours that it knows nothing of.
type HistoryDay struct {
	Date time.Time // midnight
	Wh   []int
}

// energyDataParams asks for energy data. The times are Unix seconds.
type energyDataParams struct {
	Start    int64 `json:"start_timestamp"`
	End      int64 `json:"end_timestamp"`
	Interval int   `json:"interval"` // minutes
}

// historyParams asks for whole days. The plug gives as many days of 24 hours as it
// takes to cover the times, from the midnight before the first. A day on which the
// clocks go back is longer, so the start is then later by as much.
func historyParams(last time.Time, days int) energyDataParams {
	y, m, d := last.Date()
	midnight := func(d int) time.Time { return time.Date(y, m, d, 0, 0, 0, 0, last.Location()) }
	start, end := midnight(d-days+1), midnight(d+1)
	if latest := end.Add(-time.Duration(days) * 24 * time.Hour); latest.After(start) {
		start = latest
	}
	return energyDataParams{Start: start.Unix(), End: end.Unix() - 1, Interval: 60}
}

// History reads the use in each hour of a number of days, the last of which has
// the time last in it. Days are those of last's time zone, which must be the one
// that the plug is set to.
func (c *Client) History(ctx context.Context, last time.Time, days int) (History, error) {
	if days < 1 || days > MaxHistoryDays {
		return History{}, fmt.Errorf("a plug gives 1 to %d days at a time, not %d", MaxHistoryDays, days)
	}
	var r struct {
		LocalTime string `json:"local_time"`
		Start     int64  `json:"start_timestamp"`
		Interval  int    `json:"interval"`
		Data      []int  `json:"data"`
	}
	if err := c.call(ctx, "get_energy_data", historyParams(last, days), &r); err != nil {
		return History{}, err
	}
	if r.Interval != 60 {
		return History{}, fmt.Errorf("get_energy_data: got an interval of %d minutes, want 60", r.Interval)
	}
	if r.Start <= 0 {
		return History{}, errors.New("get_energy_data: the reply has no start time")
	}
	clock, err := time.ParseInLocation(time.DateTime, strings.Replace(r.LocalTime, "T", " ", 1), last.Location())
	if err != nil {
		return History{}, fmt.Errorf("get_energy_data: read the plug's clock: %w", err)
	}
	h := History{Clock: clock}
	y, m, d := time.Unix(r.Start, 0).In(last.Location()).Date()
	for i, wh := range r.Data {
		date := time.Date(y, m, d+i/24, 0, 0, 0, 0, last.Location())
		// Hours to come are 0 too, which would look like no use. Compare what the
		// clocks show, as an hour can happen twice.
		if date.Format(time.DateOnly)+fmt.Sprintf(" %02d", i%24) > clock.Format("2006-01-02 15") {
			break
		}
		if i%24 == 0 {
			h.Days = append(h.Days, HistoryDay{Date: date})
		}
		day := &h.Days[len(h.Days)-1]
		day.Wh = append(day.Wh, wh)
	}
	return h, nil
}
