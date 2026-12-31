package ui

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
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
	cycle  price.Cycle

	replaces  string // the date of the list being changed, or empty for a new one
	before    string // what was entered when the list was opened
	root      *ui.Container
	date      *ui.DateField
	supply    *ui.TextField
	bill      *billFields
	seasons   []*season // in order
	current   *season   // the one being shown
	listBar   *ui.Container
	seasonBar *ui.Container
	editors   *ui.Container
	message   *ui.Label
}

// showPrices opens the screen with the newest prices. close is called to go
// back.
func showPrices(app *ui.App, source Source, close func()) {
	p := &prices{app: app, source: source, close: close}
	var book price.Book
	var cycle price.Cycle
	var err error
	p.wait("Reading the prices...", func(ctx context.Context) { book, cycle, err = loadPrices(ctx, source) }, func() {
		if err != nil {
			p.show(price.List{}, "")
			p.message.SetText("Could not read the prices: " + err.Error())
			return
		}
		p.book, p.cycle = book, cycle
		p.showNewest()
	})
}

func loadPrices(ctx context.Context, source Source) (price.Book, price.Cycle, error) {
	book, err := source.Prices(ctx)
	if err != nil {
		return nil, price.Cycle{}, err
	}
	cycle, err := source.Cycle(ctx)
	return book, cycle, err
}

// wait uses the database in the background, as that can take seconds while it is
// locked. The screen only shows the text meanwhile, so that nothing can be typed
// that would be lost, or saved twice. done has to show something else.
func (p *prices) wait(text string, work func(context.Context), done func()) {
	box := newBox(ui.VBox(12))
	box.SetPadding(padding)
	box.Add(ui.NewLabel("Prices", ui.LabelFont(ui.DefaultFont(24))))
	box.Add(ui.NewLabel(text))
	p.app.SetContent(box)
	saveAsync(p.app, func() {
		ctx, cancel := context.WithTimeout(context.Background(), saveTimeout)
		defer cancel()
		work(ctx)
	}, done)
}

// goBack shows what was entered again, and what went wrong.
func (p *prices) goBack(problem string) {
	p.app.SetContent(p.root)
	p.message.SetText(problem)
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
	p.root = root
	root.SetPadding(padding)
	root.Add(ui.NewLabel("Prices", ui.LabelFont(ui.DefaultFont(24))))
	if len(p.book) > 0 {
		p.listBar = newBox(ui.HBox(12))
		p.fillListBar(l)
		root.Add(p.listBar)
	}

	from := newBox(ui.HBox(12))
	from.Add(ui.NewLabel("These prices start on"))
	from.Add(p.date)
	if len(p.book) == 0 || replaces == p.book[0].StartsOn {
		from.Add(ui.NewLabel("and are also used for everything before that."))
	}
	root.Add(from)

	p.supply = ui.NewTextField(ui.Placeholder("0"))
	if l.Supply != 0 {
		p.supply.SetText(l.Supply.Format())
	}
	supply := newBox(ui.HBox(12))
	supply.Add(ui.NewLabel("Daily supply charge in dollars"))
	supply.Add(p.supply)
	root.Add(supply)

	p.seasonBar = newBox(ui.HBox(12))
	root.Add(p.seasonBar)
	p.editors = newBox(ui.VBox(8))
	p.editors.SetPadding(padding)
	scroll := ui.NewScrollView()
	scroll.SetContent(p.editors)
	root.Add(scroll, ui.Weight(1))

	p.seasons = nil
	for _, s := range l.Seasons {
		p.addSeason(s)
	}
	if len(p.seasons) == 0 {
		p.addSeason(price.Season{StartsOn: newYear})
		p.current = p.seasons[0]
	} else {
		p.current = p.seasons[l.SeasonAt(time.Now())]
	}
	p.updateSeasons()
	p.bill = newBillFields(p.cycle)
	p.before = p.entered()

	root.Add(p.bill.root)
	root.Add(p.message)
	buttons := newBox(ui.HBox(12))
	save := ui.NewButton("Save")
	save.OnClick(p.save)
	cancel := ui.NewButton("Cancel", ui.ButtonFlat())
	cancel.OnClick(func() { p.leave(p.close, nil) })
	buttons.Add(save)
	buttons.Add(cancel)
	root.Add(buttons)
	p.app.SetContent(root)
}

// leave calls next, but asks first if that loses changes. keep is called if the
// user stays, and may be nil.
func (p *prices) leave(next, keep func()) {
	if p.entered() == p.before {
		next()
		return
	}
	p.app.ShowConfirm("Unsaved changes", "Leave these prices without saving your changes?", func(ok bool) {
		if ok {
			next()
		} else if keep != nil {
			keep()
		}
	}, ui.ConfirmLabels("Discard changes", "Keep editing"), ui.ConfirmDefaultCancel())
}

// entered returns everything on the screen, to find out whether it changed.
func (p *prices) entered() string {
	var b strings.Builder
	d, _ := p.date.Value()
	fmt.Fprintf(&b, "%s %q %v", d.Format(price.DateLayout), p.supply.Text(), p.bill.read())
	for _, s := range p.seasons {
		fmt.Fprintf(&b, "\n%s %q", s.start, s.weekday.texts())
		if s.different.IsChecked() {
			fmt.Fprintf(&b, " %q", s.weekend.texts())
		}
	}
	return b.String()
}

// fillListBar adds what chooses between the lists, and adds or deletes one.
func (p *prices) fillListBar(l price.List) {
	clearBox(p.listBar)
	names := make([]string, len(p.book))
	for i, other := range p.book {
		names[i] = "From " + formatDate(other.StartsOn)
	}
	selected := slices.IndexFunc(p.book, func(o price.List) bool { return o.StartsOn == p.replaces })
	lists := ui.NewDropdown(names, ui.DropdownSelected(selected), ui.DropdownPlaceholder("New prices"))
	lists.OnSelect(func(i int) {
		if i == selected {
			return
		}
		// Once the dropdown has closed its own popup.
		p.app.Do(func() {
			p.leave(func() { p.show(p.book[i], p.book[i].StartsOn) }, func() { p.fillListBar(l) })
		})
	})
	p.listBar.Add(lists)
	if p.replaces == "" {
		return
	}

	add := ui.NewButton("New prices from...")
	add.OnClick(func() {
		p.leave(func() {
			l.StartsOn = time.Now().AddDate(0, 0, 1).Format(price.DateLayout)
			p.show(l, "")
			p.message.SetText("Choose the date these prices start, change them, and save.")
		}, nil)
	})
	p.listBar.Add(add)
	remove := ui.NewButton("Delete these prices", ui.ButtonFlat())
	remove.OnClick(func() {
		p.app.ShowConfirm("Delete prices", "Delete the prices from "+formatDate(p.replaces)+"?", func(ok bool) {
			if ok {
				p.remove()
			}
		}, ui.ConfirmLabels("Delete", "Cancel"), ui.ConfirmDefaultCancel())
	})
	p.listBar.Add(remove)
}

func clearBox(c *ui.Container) {
	for _, w := range slices.Clone(c.Children()) {
		c.Remove(w)
	}
}

// addSeason adds a season to the screen, without showing it yet.
func (p *prices) addSeason(s price.Season) *season {
	n := newSeason(s, p.updateSeasons)
	p.seasons = append(p.seasons, n)
	return n
}

// updateSeasons shows the current season, and the dates of them all.
func (p *prices) updateSeasons() {
	slices.SortStableFunc(p.seasons, func(a, b *season) int { return strings.Compare(a.start, b.start) })
	several := len(p.seasons) > 1
	names := make([]string, len(p.seasons))
	for i, s := range p.seasons {
		// The next one, going round to the first, starts a day after this one ends.
		end := shiftDay(p.seasons[(i+1)%len(p.seasons)].start, -1)
		names[i] = formatDay(s.start) + " to " + formatDay(end)
		s.until.SetText("until " + formatDay(end))
	}
	p.showCurrent()

	clearBox(p.seasonBar)
	if several {
		p.seasonBar.Add(ui.NewLabel("Season"))
		choose := ui.NewDropdown(names, ui.DropdownSelected(slices.Index(p.seasons, p.current)))
		choose.OnSelect(func(i int) {
			p.current = p.seasons[i]
			p.showCurrent()
		})
		p.seasonBar.Add(choose)
	} else {
		p.seasonBar.Add(ui.NewLabel("Same prices all year"))
	}
	add := ui.NewButton("Add a season")
	add.OnClick(p.newSeason)
	p.seasonBar.Add(add)
	if several {
		remove := ui.NewButton("Remove this season", ui.ButtonFlat())
		remove.OnClick(p.removeSeason)
		p.seasonBar.Add(remove)
	}
}

// showCurrent shows only the current season. The others are taken away, as hidden
// widgets still take up space.
func (p *prices) showCurrent() {
	clearBox(p.editors)
	if len(p.seasons) > 1 {
		p.editors.Add(p.current.dates)
	}
	p.editors.Add(p.current.root)
}

// newSeason adds a copy of the current season, starting in the first month after
// it in which no other season starts.
func (p *prices) newSeason() {
	month, _ := price.ParseDay(p.current.start)
	month = time.Date(month.Year(), month.Month(), 1, 0, 0, 0, 0, time.UTC)
	for range 12 {
		month = month.AddDate(0, 1, 0)
		if !slices.ContainsFunc(p.seasons, func(s *season) bool { return s.start[:2] == month.Format("01") }) {
			break
		}
	}
	from := p.current
	p.current = p.addSeason(price.Season{StartsOn: month.Format(price.DayLayout)})
	p.current.copyFrom(from)
	p.updateSeasons()
	p.message.SetText("Choose the day this season starts, change its prices, and save.")
}

func (p *prices) removeSeason() {
	i := slices.Index(p.seasons, p.current)
	p.seasons = slices.Delete(p.seasons, i, i+1)
	p.current = p.seasons[max(0, i-1)]
	if len(p.seasons) == 1 {
		p.current.setStart(newYear)
	}
	p.message.SetText("")
	p.updateSeasons()
}

func (p *prices) remove() {
	date := p.replaces
	var book price.Book
	var cycle price.Cycle
	var err error
	p.wait("Deleting the prices...", func(ctx context.Context) {
		if err = p.source.DeletePrices(ctx, date); err == nil {
			book, cycle, err = loadPrices(ctx, p.source)
		}
	}, func() {
		if err != nil {
			p.goBack("Could not delete the prices: " + err.Error())
			return
		}
		p.book, p.cycle = book, cycle
		p.showNewest()
	})
}

func (p *prices) save() {
	l, err := p.list()
	cycle := p.bill.read()
	if err == nil {
		err = cycle.Check()
	}
	if err != nil {
		p.message.SetText("Not saved: " + err.Error() + ".")
		return
	}
	replaces := p.replaces
	p.wait("Saving the prices...", func(ctx context.Context) {
		// The prices can be refused, so they go first.
		if err = p.source.SavePrices(ctx, l, replaces); err == nil {
			replaces = l.StartsOn // if the rest fails, saving again replaces it
			err = p.source.SaveCycle(ctx, cycle)
		}
	}, func() {
		p.replaces = replaces
		if err != nil {
			p.goBack("Not saved: " + err.Error() + ".")
			return
		}
		p.close()
	})
}

// list reads what has been entered.
func (p *prices) list() (price.List, error) {
	var l price.List
	if d, ok := p.date.Value(); ok {
		l.StartsOn = d.Format(price.DateLayout)
	}
	if text := p.supply.Text(); strings.TrimSpace(text) != "" {
		var err error
		if l.Supply, err = price.Parse(text); err != nil {
			return l, fmt.Errorf("the supply charge: %w", err)
		}
	}
	for _, s := range p.seasons {
		read, err := s.read()
		if err != nil {
			p.current = s
			p.updateSeasons()
			return l, err
		}
		l.Seasons = append(l.Seasons, read)
	}
	err := l.Check()
	var bad *price.SeasonError
	if errors.As(err, &bad) {
		p.current = p.seasons[bad.Index]
		p.updateSeasons()
	}
	return l, err
}

// billFields choose when bills start, which is the same for all prices.
type billFields struct {
	root   *ui.Container
	months int
	first  *ui.DateField
}

func newBillFields(c price.Cycle) *billFields {
	b := &billFields{root: newBox(ui.HBox(12)), months: c.Months}
	options := []ui.DateFieldOption{ui.DateFieldFormat(dateLayout)}
	if d, err := time.Parse(price.DateLayout, c.StartsOn); err == nil {
		options = append(options, ui.DateFieldValue(d))
	}
	b.first = ui.NewDateField(options...)
	from := newBox(ui.HBox(12))
	from.Add(ui.NewLabel("The first day of any bill is"))
	from.Add(b.first)
	show := func() {
		if b.months > 0 {
			b.root.Add(from)
		} else {
			b.root.Remove(from)
		}
	}
	menu := ui.NewDropdown([]string{"a calendar month", "1 month", "2 months", "3 months"}, ui.DropdownSelected(b.months))
	menu.OnSelect(func(i int) {
		changed := (i > 0) != (b.months > 0)
		b.months = i
		if changed {
			show()
		}
	})
	b.root.Add(ui.NewLabel("Your bill covers"))
	b.root.Add(menu)
	if b.months > 0 {
		show()
	}
	return b
}

func (b *billFields) read() price.Cycle {
	if b.months == 0 {
		return price.Cycle{}
	}
	c := price.Cycle{Months: b.months}
	if d, ok := b.first.Value(); ok {
		c.StartsOn = d.Format(price.DateLayout)
	}
	return c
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

// texts returns everything typed into the table.
func (p *priceTable) texts() []string {
	var out []string
	for _, r := range p.rows {
		out = append(out, r.from.Text(), r.price.Text())
	}
	return out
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
