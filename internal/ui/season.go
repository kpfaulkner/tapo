package ui

import (
	"errors"
	"strconv"
	"time"

	"github.com/kpfaulkner/guie/ui"

	"github.com/kpfaulkner/tapo/internal/price"
)

const newYear = "01-01"

// season is the part of the prices screen for the prices of one season.
type season struct {
	dates     *ui.Container // chooses the first day, not needed for a single season
	root      *ui.Container // everything else
	until     *ui.Label
	different *ui.Checkbox
	weekday   *priceTable
	weekend   *priceTable

	start    string // as price.DayLayout
	onChange func() // called when the user changes start
}

func newSeason(s price.Season, onChange func()) *season {
	e := &season{
		root:     newBox(ui.VBox(8)),
		dates:    newBox(ui.HBox(12)),
		until:    ui.NewLabel(""),
		weekday:  newPriceTable(s.Weekday),
		weekend:  newPriceTable(s.Weekend),
		onChange: onChange,
	}
	e.setStart(s.StartsOn)

	weekdayTitle, weekendTitle := ui.NewLabel(""), ui.NewLabel("Saturday and Sunday")
	setWeekend := func(on bool) {
		weekdayTitle.SetText("Every day")
		if on {
			weekdayTitle.SetText("Monday to Friday")
		}
		weekendTitle.SetVisible(on)
		e.weekend.root.SetVisible(on)
	}
	e.different = ui.NewCheckbox("Different prices at weekends", ui.Checked(len(s.Weekend) > 0))
	e.different.OnChange(func(on bool) {
		if on && e.weekend.empty() {
			e.weekend.copyFrom(e.weekday)
		}
		setWeekend(on)
	})
	setWeekend(e.different.IsChecked())

	e.root.Add(e.different)
	e.root.Add(weekdayTitle)
	e.root.Add(e.weekday.root)
	e.root.Add(weekendTitle)
	e.root.Add(e.weekend.root)
	return e
}

// setStart changes the first day and what chooses it. The days offered depend on
// the month, and the options of a dropdown are fixed, so both are replaced.
func (e *season) setStart(start string) {
	e.start = start
	d, err := price.ParseDay(start)
	if err != nil {
		d, _ = price.ParseDay(newYear)
	}
	clearBox(e.dates)

	change := func(month time.Month, day int) {
		last := time.Date(d.Year(), month+1, 0, 0, 0, 0, 0, time.UTC).Day()
		next := time.Date(d.Year(), month, min(day, last), 0, 0, 0, 0, time.UTC).Format(price.DayLayout)
		e.setStart(next)
		e.onChange()
	}
	var days, months []string
	for i := range time.Date(d.Year(), d.Month()+1, 0, 0, 0, 0, 0, time.UTC).Day() {
		days = append(days, strconv.Itoa(i+1))
	}
	for m := time.January; m <= time.December; m++ {
		months = append(months, m.String())
	}
	day := ui.NewDropdown(days, ui.DropdownSelected(d.Day()-1))
	month := ui.NewDropdown(months, ui.DropdownSelected(int(d.Month())-1))
	day.OnSelect(func(i int) { change(d.Month(), i+1) })
	month.OnSelect(func(i int) { change(time.Month(i+1), d.Day()) })

	e.dates.Add(ui.NewLabel("This season is from"))
	e.dates.Add(day)
	e.dates.Add(month)
	e.dates.Add(e.until)
	e.dates.Add(ui.NewLabel("every year"))
}

// copyFrom copies the prices of another season, but not its first day.
func (e *season) copyFrom(o *season) {
	e.weekday.copyFrom(o.weekday)
	if o.different.IsChecked() {
		e.weekend.copyFrom(o.weekend)
		e.different.SetChecked(true)
	}
}

// read returns what has been entered.
func (e *season) read() (price.Season, error) {
	s := price.Season{StartsOn: e.start}
	var err error
	if s.Weekday, err = e.weekday.read(); err != nil {
		return s, err
	}
	if !e.different.IsChecked() {
		return s, nil
	}
	if s.Weekend, err = e.weekend.read(); err != nil {
		return s, err
	}
	if len(s.Weekend) == 0 {
		return s, errors.New("enter at least one price for weekends")
	}
	return s, nil
}

// shiftDay moves a day of the year by a number of days, round New Year if needed.
func shiftDay(day string, by int) string {
	d, err := price.ParseDay(day)
	if err != nil {
		return day
	}
	return d.AddDate(0, 0, by).Format(price.DayLayout)
}

func formatDay(day string) string {
	d, err := price.ParseDay(day)
	if err != nil {
		return day
	}
	return d.Format("2 Jan")
}
