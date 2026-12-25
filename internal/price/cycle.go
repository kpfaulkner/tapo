package price

import (
	"errors"
	"time"
)

// Cycle is when bills start. The zero value is for bills that cover a calendar
// month.
type Cycle struct {
	StartsOn string // the first day of any bill, as DateLayout
	Months   int    // that each bill covers: 1, 2 or 3
}

// Check returns what is wrong with the cycle, if anything.
func (c Cycle) Check() error {
	if c == (Cycle{}) {
		return nil
	}
	if d, err := time.Parse(DateLayout, c.StartsOn); err != nil || d.Format(DateLayout) != c.StartsOn {
		return errors.New("choose the first day of a bill")
	}
	if c.Months < 1 || c.Months > 3 {
		return errors.New("a bill must cover 1, 2 or 3 months")
	}
	return nil
}

// Bill returns the first day of the bill that t is in, and of the next. A bill
// that would start on the 31st starts on the last day of a shorter month.
func (c Cycle) Bill(t time.Time) (from, to time.Time) {
	first, err := time.Parse(DateLayout, c.StartsOn)
	months := c.Months
	if err != nil || months < 1 {
		first, months = time.Date(2001, 1, 1, 0, 0, 0, 0, time.UTC), 1
	}
	start := func(n int) time.Time {
		month := time.Date(first.Year(), first.Month()+time.Month(n*months), 1, 0, 0, 0, 0, t.Location())
		last := month.AddDate(0, 1, -1).Day()
		return month.AddDate(0, 0, min(first.Day(), last)-1)
	}
	// The month alone gives at most one too many, or two if it was negative.
	n := ((t.Year()-first.Year())*12+int(t.Month()-first.Month()))/months + 1
	for start(n).After(t) {
		n--
	}
	return start(n), start(n + 1)
}

// SupplyOn returns the supply charge for the day that t is in.
func (b Book) SupplyOn(t time.Time) Micro {
	if len(b) == 0 {
		return 0
	}
	return b.listOn(t).Supply
}
