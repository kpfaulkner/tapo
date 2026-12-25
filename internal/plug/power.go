package plug

import (
	"context"
	"fmt"
	"time"
)

const (
	// PowerStep is the time between two values of the power history.
	PowerStep = 5 * time.Minute
	// MaxPowerHistory is how much of it a plug gives in one request.
	MaxPowerHistory = 12 * time.Hour
)

// PowerPoint is what a plug measured at one moment, as remembered by the plug. It is
// not an average, so energy can't be worked out from it. OK is false if the plug knows
// nothing of that time.
type PowerPoint struct {
	At    time.Time
	Watts int
	OK    bool
}

// PowerHistory reads the power at every PowerStep from one time to another. These are
// moved to the next whole step.
func (c *Client) PowerHistory(ctx context.Context, from, to time.Time) ([]PowerPoint, error) {
	next := func(t time.Time) time.Time { return t.Add(PowerStep - 1).Truncate(PowerStep) }
	from, to = next(from), next(to)
	if length := to.Sub(from); length <= 0 || length > MaxPowerHistory {
		return nil, fmt.Errorf("a plug gives up to %v of power at a time, not %v", MaxPowerHistory, length)
	}
	var r struct {
		Start    int64  `json:"start_timestamp"`
		Interval int    `json:"interval"`
		Data     []*int `json:"data"`
	}
	params := energyDataParams{Start: from.Unix(), End: to.Unix(), Interval: int(PowerStep / time.Minute)}
	if err := c.call(ctx, "get_power_data", params, &r); err != nil {
		return nil, err
	}
	if r.Interval != params.Interval || r.Start <= 0 {
		return nil, fmt.Errorf("get_power_data: got an interval of %d minutes from %d, want %d", r.Interval, r.Start, params.Interval)
	}
	var out []PowerPoint
	for i, watts := range r.Data {
		p := PowerPoint{At: time.Unix(r.Start, 0).In(from.Location()).Add(time.Duration(i) * PowerStep)}
		if watts != nil && *watts >= 0 { // it is null or -1 if unknown
			p.Watts, p.OK = *watts, true
		}
		out = append(out, p)
	}
	return out, nil
}
