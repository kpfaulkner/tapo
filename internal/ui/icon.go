package ui

import (
	"context"

	"github.com/kpfaulkner/guie/ui"

	"github.com/kpfaulkner/tapo/internal/store"
)

const iconHint = "New icons are behind the arrow beside the clock. Drag it from there to beside the clock to keep it in view."

// iconSetting is the choice whether to show an icon beside the clock. While it
// is new, there is a hint, as Windows hides new icons.
type iconSetting struct {
	source  Source
	problem func(string) // shows a problem, or none

	checkbox *ui.Checkbox
	hint     *ui.Container // empty without a hint
	hinting  bool

	saved   store.Icon
	setting bool // the checkbox is being changed here, not by the user
}

func newIconSetting(source Source, problem func(string)) *iconSetting {
	s := &iconSetting{source: source, problem: problem, hint: newBox(ui.HBox(12)),
		checkbox: ui.NewCheckbox("Show an icon beside the clock"), saved: store.Icon{Hinted: true}}
	s.checkbox.SetEnabled(false) // until the setting is known
	s.checkbox.OnChange(func(on bool) {
		if !s.setting {
			s.save(store.Icon{Shown: on, Hinted: s.saved.Hinted})
		}
	})
	return s
}

func (s *iconSetting) save(i store.Icon) {
	ctx, cancel := context.WithTimeout(context.Background(), saveTimeout)
	defer cancel()
	if err := s.source.SetIcon(ctx, i); err != nil {
		s.problem("Could not change that: " + err.Error())
		i = s.saved
	} else {
		s.problem("")
	}
	s.show(i)
}

// show shows the setting as it is saved.
func (s *iconSetting) show(i store.Icon) {
	s.saved = i
	s.setting = true
	s.checkbox.SetChecked(i.Shown)
	s.setting = false
	s.checkbox.SetEnabled(true)
	if hint := i.Shown && !i.Hinted; hint != s.hinting {
		s.hinting = hint
		clearBox(s.hint)
		if hint {
			s.hint.Add(ui.NewLabel(iconHint))
			ok := ui.NewButton("OK")
			ok.OnClick(func() { s.save(store.Icon{Shown: s.saved.Shown, Hinted: true}) })
			s.hint.Add(ok)
		}
	}
}
