package ui

import (
	"context"
	"errors"
	"slices"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/kpfaulkner/guie/geom"
	"github.com/kpfaulkner/guie/ui"

	"github.com/kpfaulkner/tapo/internal/chart"
	"github.com/kpfaulkner/tapo/internal/graph"
	"github.com/kpfaulkner/tapo/internal/store"
)

const maxNoteLength = 200

// GraphSource is where the graphs and their notes come from. *store.Store is one.
type GraphSource interface {
	graph.Source
	Notes(ctx context.Context) ([]store.Note, error)
	SaveNote(ctx context.Context, n store.Note) error
	DeleteNote(ctx context.Context, id int64) error
}

// noteLine is what a line in the power graph means for notes.
type noteLine struct {
	points []graph.Point
	key    string // a MAC address, otherPlugs, or empty for all plugs added up
}

// showNotes marks the notes on the lines of the power graph, which must be those
// that it shows.
func (g *Graphs) showNotes(lines ...noteLine) {
	g.noteLines, g.marks, g.marked = lines, nil, nil
	single := g.choice != allPlugs
	for _, n := range g.notes {
		add := func(series int, l noteLine) {
			slot, ok := slotAt(l.points, g.data.Step, n.At)
			if !ok {
				return
			}
			text := n.At.Format("15:04") + " "
			if n.MAC != g.choice || n.MAC == "" {
				text += plugName(g.devices, n.MAC) + ": "
			}
			g.marks = append(g.marks, chart.Mark{Series: series, Slot: slot, Text: text + n.Text})
			g.marked = append(g.marked, n)
		}
		if n.MAC == "" && !single {
			if len(lines) > 0 {
				add(-1, lines[0])
			}
			continue
		}
		for i, l := range lines {
			if n.MAC == "" || l.key == "" || l.key == n.MAC || l.key == otherPlugs && g.isOther(n.MAC) {
				add(i, l)
			}
		}
	}
	g.powerChart.SetMarks(g.marks)
}

// isOther reports whether a plug is part of the line for other plugs.
func (g *Graphs) isOther(mac string) bool {
	return slices.IndexFunc(g.data.Plugs, func(s graph.Series) bool { return s.Device.MAC == mac }) >= len(plugColours)
}

// slotAt returns which of the points a time belongs to.
func slotAt(points []graph.Point, step time.Duration, at time.Time) (int, bool) {
	after := sort.Search(len(points), func(i int) bool { return points[i].Start.After(at) })
	if after == 0 || !at.Before(graph.Next(points[after-1].Start, step)) {
		return 0, false
	}
	return after - 1, true
}

// clicked opens the note at a point of the power graph, or a new one.
func (g *Graphs) clicked(series, slot int, at geom.Point) {
	var here []store.Note
	for i, m := range g.marks {
		if m.Series == series && m.Slot == slot {
			here = append(here, g.marked[i])
		}
	}
	add := func() { g.editNote(g.newNote(series, slot)) }
	switch len(here) {
	case 0:
		add()
	case 1:
		g.editNote(here[0])
	default:
		var items []ui.MenuItem
		for _, n := range here {
			text := []rune(n.At.Format("15:04") + " " + n.Text)
			if len(text) > 50 {
				text = append(text[:47], []rune("...")...)
			}
			items = append(items, ui.MenuItem{Label: string(text), Action: func() { g.editNote(n) }})
		}
		g.app.ShowContextMenu(at, append(items, ui.MenuItem{Label: "Add a note", Action: add})...)
	}
}

// aroundNote is how much of the graph shows before and after a note from the list.
const aroundNote = 2 * time.Hour

// showNote shows the time around a note, and its plug if that isn't showing.
func (g *Graphs) showNote(n store.Note) {
	if n.MAC != "" && g.single() && g.choice != n.MAC {
		g.choice = n.MAC
		g.showDevices(g.devices)
	}
	delete(g.hidden, n.MAC)
	if g.isOther(n.MAC) {
		delete(g.hidden, otherPlugs)
	}
	g.compare = graph.NotBack
	g.compareMenu.show(0)
	to := n.At.Add(aroundNote)
	if now := time.Now(); to.After(now) {
		to = now
	}
	g.move(g.view.Zoom(n.At.Add(-aroundNote), to))
}

// newNote returns an empty note about a point of the power graph.
func (g *Graphs) newNote(series, slot int) store.Note {
	l := g.noteLines[max(0, series)]
	n := store.Note{MAC: l.key, At: l.points[slot].Start}
	switch {
	case series < 0:
		n.MAC = ""
	case l.key == otherPlugs:
		n.MAC = g.data.Plugs[len(plugColours)].Device.MAC
	}
	if now := time.Now().Truncate(time.Minute); n.At.After(now) { // the rest of today
		n.At = now
	}
	return n
}

// noteForm is a dialog to write a note, or to change or delete one.
type noteForm struct {
	app              *ui.App
	source           GraphSource
	saved            func()
	note             store.Note
	popup            *ui.Popup
	date, time, text *ui.TextField
	message          *ui.Label
	buttons          []*ui.Button
}

func (g *Graphs) editNote(n store.Note) *noteForm {
	return openNote(g.app, g.source, g.devices, n, g.Refresh)
}

// openNote opens the dialog. A note without an ID is a new one. saved is called
// when something was changed.
func openNote(app *ui.App, source GraphSource, devices []store.Device, n store.Note, saved func()) *noteForm {
	f := &noteForm{app: app, source: source, saved: saved, note: n, date: ui.NewTextField(), time: ui.NewTextField(),
		text: ui.NewTextField(ui.Placeholder("What was happening?")), message: ui.NewLabel("")}
	f.date.SetText(n.At.Format(time.DateOnly))
	f.time.SetText(n.At.Format("15:04"))
	f.text.SetText(n.Text)

	macs, names := []string{""}, []string{allPlugsName}
	for _, d := range devices {
		macs, names = append(macs, d.MAC), append(names, plugName(devices, d.MAC))
	}
	if !slices.Contains(macs, n.MAC) {
		macs, names = append(macs, n.MAC), append(names, n.MAC)
	}
	plugs := ui.NewDropdown(names, ui.DropdownSelected(slices.Index(macs, n.MAC)))
	plugs.OnSelect(func(i int) { f.note.MAC = macs[i] })

	button := func(text string, onClick func()) *ui.Button {
		b := ui.NewButton(text)
		b.OnClick(onClick)
		f.buttons = append(f.buttons, b)
		return b
	}
	title := "Add a note"
	buttons := newBox(ui.HBox(12))
	buttons.Add(button("Save", f.save))
	buttons.Add(button("Cancel", func() { app.Close(f.popup) }))
	if n.ID != 0 {
		title = "Change a note"
		buttons.Add(button("Delete", func() {
			f.store("Could not delete it: ", func(ctx context.Context) error { return source.DeleteNote(ctx, n.ID) })
		}))
	}
	for _, field := range []*ui.TextField{f.date, f.time, f.text} {
		field.OnSubmit(func(string) { f.save() })
	}

	row := func(widgets ...ui.Widget) *ui.Container {
		b := newBox(ui.HBox(12))
		for _, w := range widgets {
			b.Add(w)
		}
		return b
	}
	look := app.Theme()
	box := newBox(ui.VBox(12))
	box.SetBackground(look.Palette.Surface)
	box.SetBorder(look.Palette.Border, look.BorderWidth)
	box.SetCornerRadius(look.CornerRadius)
	box.SetPadding(padding)
	box.Add(ui.NewLabel(title, ui.LabelFont(ui.DefaultFont(24))))
	box.Add(row(ui.NewLabel("Plug"), plugs))
	box.Add(row(ui.NewLabel("Date"), f.date, ui.NewLabel("Time"), f.time))
	box.Add(f.text)
	box.Add(f.message)
	box.Add(buttons)
	f.popup = app.ShowModal(box)
	f.text.RequestFocus()
	return f
}

// read returns the note as entered.
func (f *noteForm) read() (store.Note, error) {
	n := f.note
	n.Text = strings.Join(strings.Fields(f.text.Text()), " ")
	switch length := utf8.RuneCountInString(n.Text); {
	case length == 0:
		return n, errors.New("Write something first.")
	case length > maxNoteLength:
		return n, errors.New("That is too long. A note can have 200 characters.")
	}
	const layout = time.DateOnly + " 15:04"
	entered := strings.TrimSpace(f.date.Text()) + " " + strings.TrimSpace(f.time.Text())
	if entered == n.At.Format(layout) {
		return n, nil // also when the clocks change and there are two of that time
	}
	at, err := time.ParseInLocation(layout, entered, time.Local)
	if err != nil {
		return n, errors.New("Enter the time like 2026-12-24 and 18:30.")
	}
	if at.After(time.Now()) {
		return n, errors.New("That time is still to come.")
	}
	n.At = at
	return n, nil
}

func (f *noteForm) save() {
	n, err := f.read()
	if err != nil {
		f.message.SetText(err.Error())
		if n.Text == "" {
			f.text.RequestFocus()
		}
		return
	}
	f.store("Could not save: ", func(ctx context.Context) error { return f.source.SaveNote(ctx, n) })
}

// store changes the database in the background, and closes the dialog if that
// works.
func (f *noteForm) store(problem string, change func(context.Context) error) {
	if !f.buttons[0].Enabled() {
		return // Enter was pressed twice
	}
	enable := func(on bool) {
		for _, b := range f.buttons {
			b.SetEnabled(on)
		}
	}
	enable(false)
	f.message.SetText("")
	var err error
	saveAsync(f.app, func() {
		ctx, cancel := context.WithTimeout(context.Background(), saveTimeout)
		defer cancel()
		err = change(ctx)
	}, func() {
		if err != nil {
			enable(true)
			f.message.SetText(problem + err.Error())
			return
		}
		f.app.Close(f.popup)
		f.saved()
	})
}
