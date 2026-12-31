package ui

import (
	"strings"

	"github.com/kpfaulkner/guie/ui"

	"github.com/kpfaulkner/tapo/internal/plug"
)

// NewLogin returns a form that asks for the Tapo login. submit is called with it
// in the background, so it must not use widgets. saved is called when that worked,
// and otherwise the form stays open. cancel is called to close the form without
// changes, and is nil if there is no login to go back to.
func NewLogin(app *ui.App, problem string, submit func(plug.Credentials) error, saved, cancel func()) ui.Widget {
	username := ui.NewTextField(ui.Placeholder("Email"))
	password := ui.NewTextField(ui.Placeholder("Password"), ui.Masked())
	message := ui.NewLabel(problem)

	var buttons []*ui.Button
	saving := false
	enable := func(on bool) {
		saving = !on
		for _, b := range buttons {
			b.SetEnabled(on)
		}
	}
	send := func() {
		if saving {
			return // Enter was pressed twice
		}
		c := plug.Credentials{Username: strings.TrimSpace(username.Text()), Password: password.Text()}
		if c.Username == "" || c.Password == "" {
			message.SetText("Enter both the email and the password.")
			return
		}
		enable(false)
		message.SetText("Saving...")
		var err error
		saveAsync(app, func() { err = submit(c) }, func() {
			enable(true)
			if err != nil {
				message.SetText(err.Error())
				return
			}
			saved()
		})
	}
	username.OnSubmit(func(string) { password.RequestFocus() })
	password.OnSubmit(func(string) { send() })

	bar := newBox(ui.HBox(12))
	save := ui.NewButton("Save")
	save.OnClick(send)
	bar.Add(save)
	buttons = append(buttons, save)
	if cancel != nil {
		b := ui.NewButton("Cancel", ui.ButtonFlat())
		b.OnClick(cancel)
		bar.Add(b)
		buttons = append(buttons, b)
	}

	form := newBox(ui.VBox(12))
	form.SetPadding(padding)
	form.Add(ui.NewLabel("Tapo login", ui.LabelFont(ui.DefaultFont(24))))
	form.Add(ui.NewLabel("The email and password you use in the Tapo app. Capitals matter in both."))
	form.Add(ui.NewLabel("They are saved in your system's credential store."))
	form.Add(username)
	form.Add(password)
	form.Add(bar)
	form.Add(message)
	return form
}
