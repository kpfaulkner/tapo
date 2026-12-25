// Package price holds the price of energy by time of day and time of year, and how
// it changes over the years.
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

// DayLayout is how the first day of a season is written.
const DayLayout = "01-02"

const minutesPerDay = 24 * 60

// Entry is the price per kWh from a time of day until the next entry.
type Entry struct {
	Start int // minutes after midnight
	Price Micro
}

// Table covers a whole day. The time before its first entry has the price of the
// last one.
type Table []Entry

// Season is a set of prices for part of every year.
type Season struct {
	StartsOn string // as DayLayout, in local time
	Weekday  Table
	Weekend  Table // empty if weekends are like other days
}

// List is a set of prices and the first day they apply to. Its seasons are in
// order, and each lasts until the next. The time of year before the first one
// belongs to the last one.
type List struct {
	StartsOn string // as DateLayout, in local time
	Seasons  []Season
	Supply   Micro // charged for every day, whatever is used
}

// Book is every list, oldest first.
type Book []List

// SeasonError is a problem with one season of a list.
type SeasonError struct {
	Index int // in the list as it was given
	Err   error
}

func (e *SeasonError) Error() string { return e.Err.Error() }

func (e *SeasonError) Unwrap() error { return e.Err }

// Check returns what is wrong with the list, if anything, and otherwise puts its
// seasons and their entries in order.
func (l *List) Check() error {
	if d, err := time.Parse(DateLayout, l.StartsOn); err != nil || d.Format(DateLayout) != l.StartsOn {
		return errors.New("choose the date the prices start from")
	}
	if l.Supply < 0 {
		return errors.New("the supply charge cannot be negative")
	}
	if len(l.Seasons) == 0 {
		return errors.New("enter at least one price")
	}
	for i := range l.Seasons {
		s := &l.Seasons[i]
		if err := s.check(); err != nil {
			return &SeasonError{i, err}
		}
		if slices.ContainsFunc(l.Seasons[:i], func(o Season) bool { return o.StartsOn == s.StartsOn }) {
			return &SeasonError{i, errors.New("two seasons start on the same day")}
		}
	}
	slices.SortFunc(l.Seasons, func(a, b Season) int { return strings.Compare(a.StartsOn, b.StartsOn) })
	return nil
}

// ParseDay reads the first day of a season. The year of the result means nothing.
// It refuses 29 February, as most years don't have one.
func ParseDay(s string) (time.Time, error) {
	d, err := time.Parse(DateLayout, "2001-"+s)
	if err != nil {
		return time.Time{}, errors.New("choose the first day of the season")
	}
	return d, nil
}

func (s *Season) check() error {
	if _, err := ParseDay(s.StartsOn); err != nil {
		return err
	}
	if len(s.Weekday) == 0 {
		return errors.New("enter at least one price")
	}
	for _, t := range []Table{s.Weekday, s.Weekend} {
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

// SeasonAt returns the index of the season that t is in. There must be one.
func (l List) SeasonAt(t time.Time) int {
	day := t.Format(DayLayout)
	in := len(l.Seasons) - 1
	for i, s := range l.Seasons {
		if s.StartsOn <= day {
			in = i
		}
	}
	return in
}

// listOn returns the list for the day that t is in. There must be one.
func (b Book) listOn(t time.Time) List {
	list := b[0]
	if len(b) > 1 {
		date := t.Format(DateLayout)
		for _, l := range b[1:] {
			if l.StartsOn <= date {
				list = l
			}
		}
	}
	return list
}

// At returns the price per kWh at t, by the date and time of t's time zone. ok is
// false if there are no prices. The first list also covers the time before it.
func (b Book) At(t time.Time) (m Micro, ok bool) {
	if len(b) == 0 {
		return 0, false
	}
	list := b.listOn(t)
	if len(list.Seasons) == 0 {
		return 0, false
	}
	season := list.Seasons[list.SeasonAt(t)]
	table := season.Weekday
	if day := t.Weekday(); len(season.Weekend) > 0 && (day == time.Saturday || day == time.Sunday) {
		table = season.Weekend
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
