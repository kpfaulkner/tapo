package ui

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/kpfaulkner/guie/ui"

	"github.com/kpfaulkner/tapo/internal/price"
)

const (
	saveTimeout = 10 * time.Second
	dateLayout  = "2 Jan 2006"
)

// prices is the screen for entering prices. It takes the place of the main
// window's content until it is closed.
type prices struct {
	app    *ui.App
	source Source
	close  func()
	book   price.Book

	replaces  string // the date of the list being changed, or empty for a new one
	date      *ui.DateField
	weekday   *priceTable
	weekend   *priceTable
	different *ui.Checkbox
	message   *ui.Label
}

// showPrices opens the screen with the newest prices. close is called to go
// back.
func showPrices(app *ui.App, source Source, close func()) {
	p := &prices{app: app, source: source, close: close}
	if err := p.load(); err != nil {
		p.show(price.List{}, "")
		p.message.SetText("Could not read the prices: " + err.Error())
		return
	}
	p.showNewest()
}

func (p *prices) load() error {
	ctx, cancel := context.WithTimeout(context.Background(), saveTimeout)
	defer cancel()
	var err error
	p.book, err = p.source.Prices(ctx)
	return err
}

func (p *prices) showNewest() {
	if len(p.book) == 0 {
		p.show(price.List{StartsOn: time.Now().Format(price.DateLayout)}, "")
		return
	}
	l := p.book[len(p.book)-1]
	p.show(l, l.StartsOn)
}

// show fills the screen with a list. replaces is its date in the database, or
// empty if it is new.
func (p *prices) show(l price.List, replaces string) {
	p.replaces = replaces
	p.message = ui.NewLabel("")
	if start, err := time.Parse(price.DateLayout, l.StartsOn); err == nil {
		p.date = ui.NewDateField(ui.DateFieldFormat(dateLayout), ui.DateFieldValue(start))
	} else {
		p.date = ui.NewDateField(ui.DateFieldFormat(dateLayout))
	}

	root := newBox(ui.VBox(12))
	root.SetPadding(padding)
	root.Add(ui.NewLabel("Prices", ui.LabelFont(ui.DefaultFont(24))))
	if len(p.book) > 0 {
		root.Add(p.listBar(l))
	}

	from := newBox(ui.HBox(12))
	from.Add(ui.NewLabel("These prices start on"))
	from.Add(p.date)
	if len(p.book) == 0 || replaces == p.book[0].StartsOn {
		from.Add(ui.NewLabel("and are also used for everything before that."))
	}
	root.Add(from)

	p.weekday = newPriceTable(l.Weekday)
	p.weekend = newPriceTable(l.Weekend)
	weekdayTitle, weekendTitle := ui.NewLabel(""), ui.NewLabel("Saturday and Sunday")
	setWeekend := func(on bool) {
		weekdayTitle.SetText("Every day")
		if on {
			weekdayTitle.SetText("Monday to Friday")
		}
		weekendTitle.SetVisible(on)
		p.weekend.root.SetVisible(on)
	}
	p.different = ui.NewCheckbox("Different prices at weekends", ui.Checked(len(l.Weekend) > 0))
	p.different.OnChange(func(on bool) {
		if on && p.weekend.empty() {
			p.weekend.copyFrom(p.weekday)
		}
		setWeekend(on)
	})
	setWeekend(p.different.IsChecked())
	root.Add(p.different)

	tables := newBox(ui.VBox(8))
	tables.SetPadding(padding)
	tables.Add(weekdayTitle)
	tables.Add(p.weekday.root)
	tables.Add(weekendTitle)
	tables.Add(p.weekend.root)
	scroll := ui.NewScrollView()
	scroll.SetContent(tables)
	root.Add(scroll, ui.Weight(1))

	root.Add(p.message)
	buttons := newBox(ui.HBox(12))
	save := ui.NewButton("Save")
	save.OnClick(p.save)
	cancel := ui.NewButton("Cancel", ui.ButtonFlat())
	cancel.OnClick(p.close)
	buttons.Add(save)
	buttons.Add(cancel)
	root.Add(buttons)
	p.app.SetContent(root)
}

// listBar chooses between the lists, and adds or deletes one.
func (p *prices) listBar(l price.List) ui.Widget {
	bar := newBox(ui.HBox(12))
	names := make([]string, len(p.book))
	for i, other := range p.book {
		names[i] = "From " + formatDate(other.StartsOn)
	}
	selected := slices.IndexFunc(p.book, func(o price.List) bool { return o.StartsOn == p.replaces })
	lists := ui.NewDropdown(names, ui.DropdownSelected(selected), ui.DropdownPlaceholder("New prices"))
	lists.OnSelect(func(i int) { p.show(p.book[i], p.book[i].StartsOn) })
	bar.Add(lists)
	if p.replaces == "" {
		return bar
	}

	add := ui.NewButton("New prices from...")
	add.OnClick(func() {
		l.StartsOn = time.Now().AddDate(0, 0, 1).Format(price.DateLayout)
		p.show(l, "")
		p.message.SetText("Choose the date these prices start, change them, and save.")
	})
	bar.Add(add)
	remove := ui.NewButton("Delete these prices", ui.ButtonFlat())
	remove.OnClick(func() {
		p.app.ShowConfirm("Delete prices", "Delete the prices from "+formatDate(p.replaces)+"?", func(ok bool) {
			if ok {
				p.remove()
			}
		}, ui.ConfirmLabels("Delete", "Cancel"), ui.ConfirmDefaultCancel())
	})
	bar.Add(remove)
	return bar
}

func (p *prices) remove() {
	ctx, cancel := context.WithTimeout(context.Background(), saveTimeout)
	defer cancel()
	if err := errors.Join(p.source.DeletePrices(ctx, p.replaces), p.load()); err != nil {
		p.message.SetText("Could not delete the prices: " + err.Error())
		return
	}
	p.showNewest()
}

func (p *prices) save() {
	l, err := p.list()
	if err == nil {
		ctx, cancel := context.WithTimeout(context.Background(), saveTimeout)
		defer cancel()
		err = p.source.SavePrices(ctx, l, p.replaces)
	}
	if err != nil {
		p.message.SetText("Not saved: " + err.Error() + ".")
		return
	}
	p.close()
}

// list reads what has been entered.
func (p *prices) list() (price.List, error) {
	var l price.List
	if d, ok := p.date.Value(); ok {
		l.StartsOn = d.Format(price.DateLayout)
	}
	var err error
	if l.Weekday, err = p.weekday.read(); err != nil {
		return l, err
	}
	if p.different.IsChecked() {
		if l.Weekend, err = p.weekend.read(); err != nil {
			return l, err
		}
		if len(l.Weekend) == 0 {
			return l, errors.New("enter at least one price for weekends")
		}
	}
	return l, l.Check()
}

func formatDate(date string) string {
	d, err := time.Parse(price.DateLayout, date)
	if err != nil {
		return date
	}
	return d.Format(dateLayout)
}

// priceTable is a table for entering prices by time of day.
type priceTable struct {
	root, body *ui.Container
	rows       []*priceRow
}

type priceRow struct {
	box         *ui.Container
	from, price *ui.TextField
	to          *ui.Label
}

func newPriceTable(t price.Table) *priceTable {
	p := &priceTable{root: newBox(ui.VBox(8)), body: newBox(ui.VBox(8))}
	p.root.Add(ui.NewLabel("From, until, and price per kWh in dollars"))
	p.root.Add(p.body)
	add := ui.NewButton("Add a time")
	add.OnClick(func() { p.add("", "") })
	line := newBox(ui.HBox(0)) // keeps the button from being stretched
	line.Add(add)
	p.root.Add(line)
	for _, e := range t {
		p.add(price.FormatTime(e.Start), e.Price.Format())
	}
	if len(t) == 0 {
		p.add("00:00", "")
	}
	return p
}

func (p *priceTable) add(from, amount string) {
	r := &priceRow{
		box:   newBox(ui.HBox(12)),
		from:  ui.NewTextField(ui.Placeholder("17:30")),
		price: ui.NewTextField(ui.Placeholder("0.25")),
		to:    ui.NewLabel(""),
	}
	r.from.SetText(from)
	r.price.SetText(amount)
	r.from.OnChange(func(string) { p.updateEnds() })
	remove := ui.NewButton("Remove", ui.ButtonFlat())
	remove.OnClick(func() {
		p.body.Remove(r.box)
		p.rows = slices.DeleteFunc(p.rows, func(o *priceRow) bool { return o == r })
		p.updateEnds()
	})
	r.box.Add(r.from)
	r.box.Add(r.to)
	r.box.Add(r.price)
	r.box.Add(remove)
	p.rows = append(p.rows, r)
	p.body.Add(r.box)
	p.updateEnds()
}

// updateEnds works out when each price ends: when the next one starts.
func (p *priceTable) updateEnds() {
	var starts []int
	for _, r := range p.rows {
		if start, err := price.ParseTime(r.from.Text()); err == nil {
			starts = append(starts, start)
		}
	}
	slices.Sort(starts)
	for _, r := range p.rows {
		end := "--:--"
		if start, err := price.ParseTime(r.from.Text()); err == nil {
			i, _ := slices.BinarySearch(starts, start+1)
			end = price.FormatTime(starts[i%len(starts)])
		}
		r.to.SetText("to " + end)
	}
}

func (p *priceTable) empty() bool {
	return !slices.ContainsFunc(p.rows, func(r *priceRow) bool { return r.price.Text() != "" })
}

func (p *priceTable) copyFrom(o *priceTable) {
	for _, r := range p.rows {
		p.body.Remove(r.box)
	}
	p.rows = nil
	for _, r := range o.rows {
		p.add(r.from.Text(), r.price.Text())
	}
}

// read returns what has been entered. Rows left completely empty are ignored.
func (p *priceTable) read() (price.Table, error) {
	var t price.Table
	for _, r := range p.rows {
		if r.from.Text() == "" && r.price.Text() == "" {
			continue
		}
		start, err := price.ParseTime(r.from.Text())
		if err != nil {
			return nil, err
		}
		amount, err := price.Parse(r.price.Text())
		if err != nil {
			return nil, fmt.Errorf("the price from %s: %w", price.FormatTime(start), err)
		}
		t = append(t, price.Entry{Start: start, Price: amount})
	}
	return t, nil
}
