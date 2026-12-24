package ui

import (
	"strings"

	"github.com/kpfaulkner/guie/ui"

	"github.com/kpfaulkner/tapo/internal/plug"
)

// NewLogin returns a form that asks for the Tapo login. submit is called with
// it, and the form stays open if that fails. cancel is called to close the form
// without changes, and is nil if there is no login to go back to.
func NewLogin(problem string, submit func(plug.Credentials) error, cancel func()) ui.Widget {
	username := ui.NewTextField(ui.Placeholder("Email"))
	password := ui.NewTextField(ui.Placeholder("Password"), ui.Masked())
	message := ui.NewLabel(problem)

	send := func() {
		c := plug.Credentials{Username: strings.TrimSpace(username.Text()), Password: password.Text()}
		if c.Username == "" || c.Password == "" {
			message.SetText("Enter both the email and the password.")
			return
		}
		if err := submit(c); err != nil {
			message.SetText(err.Error())
		}
	}
	username.OnSubmit(func(string) { password.RequestFocus() })
	password.OnSubmit(func(string) { send() })

	buttons := newBox(ui.HBox(12))
	save := ui.NewButton("Save")
	save.OnClick(send)
	buttons.Add(save)
	if cancel != nil {
		b := ui.NewButton("Cancel", ui.ButtonFlat())
		b.OnClick(cancel)
		buttons.Add(b)
	}

	form := newBox(ui.VBox(12))
	form.SetPadding(padding)
	form.Add(ui.NewLabel("Tapo login", ui.LabelFont(ui.DefaultFont(24))))
	form.Add(ui.NewLabel("The email and password you use in the Tapo app. Capitals matter in both."))
	form.Add(ui.NewLabel("They are saved in your system's credential store."))
	form.Add(username)
	form.Add(password)
	form.Add(buttons)
	form.Add(message)
	return form
}
