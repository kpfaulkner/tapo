// Package price holds the price of energy by time of day, and how it changes
// over the years.
package price

import (
	"errors"
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"
)

// Micro is an amount in millionths of a dollar. Whole numbers avoid rounding
// errors.
type Micro int64

// DateLayout is how the first day of a list is written.
const DateLayout = "2006-01-02"

const minutesPerDay = 24 * 60

// Entry is the price per kWh from a time of day until the next entry.
type Entry struct {
	Start int // minutes after midnight
	Price Micro
}

// Table covers a whole day. The time before its first entry has the price of the
// last one.
type Table []Entry

// List is a set of prices and the first day they apply to.
type List struct {
	StartsOn string // as DateLayout, in local time
	Weekday  Table
	Weekend  Table // empty if weekends are like other days
}

// Book is every list, oldest first.
type Book []List

// Check returns what is wrong with the list, if anything, and puts its entries
// in order.
func (l *List) Check() error {
	if d, err := time.Parse(DateLayout, l.StartsOn); err != nil || d.Format(DateLayout) != l.StartsOn {
		return errors.New("choose the date the prices start from")
	}
	if len(l.Weekday) == 0 {
		return errors.New("enter at least one price")
	}
	for _, t := range []Table{l.Weekday, l.Weekend} {
		slices.SortFunc(t, func(a, b Entry) int { return a.Start - b.Start })
		for i, e := range t {
			switch {
			case e.Start < 0 || e.Start >= minutesPerDay:
				return errors.New("times must be from 00:00 to 23:59")
			case e.Price < 0:
				return errors.New("prices cannot be negative")
			case i > 0 && t[i-1].Start == e.Start:
				return fmt.Errorf("two prices start at %s", FormatTime(e.Start))
			}
		}
	}
	return nil
}

// At returns the price per kWh at t, by the date and time of t's time zone. ok is
// false if there are no prices. The first list also covers the time before it.
func (b Book) At(t time.Time) (m Micro, ok bool) {
	if len(b) == 0 {
		return 0, false
	}
	list := b[0]
	if len(b) > 1 {
		date := t.Format(DateLayout)
		for _, l := range b[1:] {
			if l.StartsOn <= date {
				list = l
			}
		}
	}
	table := list.Weekday
	if day := t.Weekday(); len(list.Weekend) > 0 && (day == time.Saturday || day == time.Sunday) {
		table = list.Weekend
	}
	if len(table) == 0 {
		return 0, false
	}
	minute := t.Hour()*60 + t.Minute()
	e := table[len(table)-1]
	for _, next := range table {
		if next.Start > minute {
			break
		}
		e = next
	}
	return e.Price, true
}

// ParseTime reads a time of day such as "5:00" or "17:30" as minutes after
// midnight.
func ParseTime(s string) (int, error) {
	t, err := time.Parse("15:04", strings.TrimSpace(s))
	if err != nil {
		return 0, fmt.Errorf("%q is not a time such as 17:30", s)
	}
	return t.Hour()*60 + t.Minute(), nil
}

// FormatTime writes minutes after midnight as a time of day.
func FormatTime(minutes int) string { return fmt.Sprintf("%02d:%02d", minutes/60, minutes%60) }

// Parse reads an amount in dollars, with or without the dollar sign.
func Parse(s string) (Micro, error) {
	number := strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(s), "$"))
	v, err := strconv.ParseFloat(number, 64)
	// Far more than any real price, to catch mistakes.
	if err != nil || math.IsNaN(v) || math.Abs(v) > 1000 {
		return 0, fmt.Errorf("%q is not a price in dollars such as 0.25", s)
	}
	return Micro(math.Round(v * 1e6)), nil
}

// Format writes the amount in dollars as it would be typed in, without the
// dollar sign.
func (m Micro) Format() string { return strconv.FormatFloat(float64(m)/1e6, 'f', -1, 64) }
