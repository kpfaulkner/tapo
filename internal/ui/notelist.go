package ui

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/kpfaulkner/guie/ui"

	"github.com/kpfaulkner/tapo/internal/chart"
	"github.com/kpfaulkner/tapo/internal/store"
)

// NoteList is the content of the notes tab: all notes, and a search. Like all
// widgets, it must only be used from the UI goroutine.
type NoteList struct {
	app    *ui.App
	source GraphSource

	root         *ui.Container
	search       *ui.TextField
	count, whole *ui.Label // whole is the selected note, if it can be too long for the table
	problem      *ui.Label
	table        *ui.Table
	show, change *ui.Button

	devices  []store.Device
	notes    []store.Note // all of them, newest first
	found    []store.Note // as in table
	selected int64        // ID of a note, or 0
	filling  bool         // so that filling the table is not taken for a choice
	active   bool
	loads    int // identifies the newest load, as they can finish out of order
}

// NewNoteList returns the notes tab for source. show shows a note in the graphs.
func NewNoteList(app *ui.App, source GraphSource, show func(store.Note)) *NoteList {
	l := &NoteList{app: app, source: source, root: newBox(ui.VBox(10)),
		search: ui.NewTextField(ui.Placeholder("Search the text, plug or date")),
		count:  ui.NewLabel(""), whole: ui.NewLabel(""), problem: ui.NewLabel("")}
	// with calls fn with the selected note, if there is one.
	with := func(fn func(store.Note)) func() {
		return func() {
			if n, ok := l.note(); ok {
				fn(n)
			}
		}
	}
	l.show = ui.NewButton("Show in graph")
	l.show.OnClick(with(show))
	l.change = ui.NewButton("Change or delete...")
	l.change.OnClick(with(func(n store.Note) { openNote(app, source, l.devices, n, l.Refresh) }))
	l.search.OnChange(func(string) { l.fill() })
	l.table = ui.NewTable([]ui.Column{
		{Title: "Time", Weight: 2, NoSort: true},
		{Title: "Plug", Weight: 2, NoSort: true},
		{Title: "Note", Weight: 6, NoSort: true},
	})
	l.table.SetStriped(true)
	l.table.OnSelect(func(i int) {
		if !l.filling && i >= 0 && i < len(l.found) {
			l.selected = l.found[i].ID
			l.showSelected()
		}
	})
	l.table.OnActivate(func(int) { with(show)() })

	bar := newBox(ui.HBox(12))
	bar.Add(l.search, ui.Weight(1))
	bar.Add(l.show)
	bar.Add(l.change)
	l.root.SetPadding(padding)
	l.root.Add(bar)
	l.root.Add(l.count)
	l.root.Add(l.table, ui.Weight(1))
	l.root.Add(l.whole)
	l.root.Add(l.problem)
	l.showSelected()
	return l
}

// Widget returns the widget to show in the tab.
func (l *NoteList) Widget() ui.Widget { return l.root }

// SetActive says whether the tab is showing. Notes are only read while it is.
func (l *NoteList) SetActive(active bool) {
	l.active = active
	l.Refresh()
}

// Refresh reads the notes again in the background.
func (l *NoteList) Refresh() {
	if !l.active {
		return
	}
	l.loads++
	load := l.loads
	var devices []store.Device
	var notes []store.Note
	var err error
	l.app.Async(func() {
		ctx, cancel := context.WithTimeout(context.Background(), loadTimeout)
		defer cancel()
		if devices, err = l.source.Devices(ctx); err == nil {
			notes, err = l.source.Notes(ctx)
		}
	}, func() {
		if load != l.loads {
			return
		}
		if err != nil {
			l.problem.SetText("Could not read the notes: " + err.Error())
			return
		}
		l.problem.SetText("")
		slices.Reverse(notes)
		l.devices, l.notes = devices, notes
		l.fill()
	})
}

// fill shows the notes that match the search.
func (l *NoteList) fill() {
	l.found = nil
	var rows [][]string
	selected := -1
	words := strings.Fields(strings.ToLower(l.search.Text()))
	for _, n := range l.notes {
		row := []string{n.At.Format("Mon 2 Jan 2006 15:04"), allPlugsName, n.Text}
		if n.MAC != "" {
			row[1] = n.MAC // unless the plug is known
		}
		for _, d := range l.devices {
			if d.MAC == n.MAC {
				row[1] = deviceName(l.devices, d)
			}
		}
		if !matches(strings.ToLower(strings.Join(row, "\n")), words) {
			continue
		}
		if n.ID == l.selected {
			selected = len(rows)
		}
		rows = append(rows, row)
		l.found = append(l.found, n)
	}

	l.filling = true
	l.table.SetRows(rows)
	if selected >= 0 {
		l.table.SetSelected(selected)
	} else {
		l.selected = 0
		l.table.ClearSelection()
	}
	l.filling = false

	switch {
	case len(l.notes) == 0:
		l.count.SetText("There are no notes yet. Click a line in the Graphs tab to add one.")
	case len(words) > 0:
		l.count.SetText(fmt.Sprintf("%d of %d notes", len(l.found), len(l.notes)))
	case len(l.notes) == 1:
		l.count.SetText("1 note")
	default:
		l.count.SetText(fmt.Sprintf("%d notes", len(l.notes)))
	}
	l.showSelected()
}

// matches reports whether text has all of the words, in any order.
func matches(text string, words []string) bool {
	return !slices.ContainsFunc(words, func(w string) bool { return !strings.Contains(text, w) })
}

// note returns the selected note.
func (l *NoteList) note() (store.Note, bool) {
	i := slices.IndexFunc(l.found, func(n store.Note) bool { return n.ID == l.selected })
	if i < 0 {
		return store.Note{}, false
	}
	return l.found[i], true
}

func (l *NoteList) showSelected() {
	n, ok := l.note()
	l.show.SetEnabled(ok)
	l.change.SetEnabled(ok)
	text := ""
	if len([]rune(n.Text)) > 50 {
		lines := chart.Wrap(n.Text, 800, func(s string) float64 { return ui.DefaultFont(14).Measure(s).W })
		text = strings.Join(lines, "\n")
	}
	l.whole.SetText(text)
}
