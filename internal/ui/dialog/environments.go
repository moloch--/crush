package dialog

import (
	"slices"
	"strings"

	"charm.land/bubbles/v2/help"
	"charm.land/bubbles/v2/key"
	"charm.land/bubbles/v2/textinput"
	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/crush/internal/ui/common"
	"github.com/charmbracelet/crush/internal/ui/list"
	uv "github.com/charmbracelet/ultraviolet"
)

// EnvironmentsID identifies the environment picker.
const EnvironmentsID = "environments"

// EnvironmentProfile describes a named local working directory.
type EnvironmentProfile struct {
	Name       string
	WorkingDir string
}

// ActionSelectEnvironment asks the UI to prepare another environment.
type ActionSelectEnvironment struct{ Name string }

// Environments is a searchable picker for configured environments.
type Environments struct {
	com     *common.Common
	input   textinput.Model
	help    help.Model
	list    *list.FilterableList
	loading bool
	keys    struct{ selectItem, previous, next, close key.Binding }
}

// NewEnvironments creates a picker, initially selecting the active profile.
func NewEnvironments(com *common.Common, profiles []EnvironmentProfile, active string) *Environments {
	d := &Environments{com: com, input: textinput.New(), help: help.New(), list: list.NewFilterableList()}
	d.input.SetVirtualCursor(false)
	d.input.Placeholder = "Filter environments"
	d.input.SetStyles(com.Styles.TextInput)
	d.input.Focus()
	d.help.Styles = com.Styles.DialogHelpStyles()
	d.list.Focus()
	d.keys.selectItem = key.NewBinding(key.WithKeys("enter"), key.WithHelp("enter", "switch"))
	d.keys.previous = key.NewBinding(key.WithKeys("up", "ctrl+p"))
	d.keys.next = key.NewBinding(key.WithKeys("down", "ctrl+n"))
	d.keys.close = CloseKey
	profiles = slices.Clone(profiles)
	slices.SortFunc(profiles, func(a, b EnvironmentProfile) int { return strings.Compare(a.Name, b.Name) })
	items := make([]list.FilterableItem, 0, len(profiles))
	selected := 0
	for i, profile := range profiles {
		title := profile.Name
		if profile.Name == active {
			title += " (active)"
			selected = i
		}
		items = append(items, NewCommandItem(com.Styles, profile.Name, title, "", ActionSelectEnvironment{Name: profile.Name}).WithDescription(profile.WorkingDir))
	}
	d.list.SetItems(items...)
	d.list.SetSelected(selected)
	return d
}

func (*Environments) ID() string { return EnvironmentsID }

// SetLoading prevents selection while the UI prepares an environment.
func (d *Environments) SetLoading(loading bool) { d.loading = loading }

func (d *Environments) HandleMsg(msg tea.Msg) Action {
	if d.loading {
		return nil
	}
	switch msg := msg.(type) {
	case tea.KeyPressMsg:
		switch {
		case key.Matches(msg, d.keys.close):
			return ActionClose{}
		case key.Matches(msg, d.keys.previous):
			d.list.SelectPrev()
			d.list.ScrollToSelected()
			return nil
		case key.Matches(msg, d.keys.next):
			d.list.SelectNext()
			d.list.ScrollToSelected()
			return nil
		case key.Matches(msg, d.keys.selectItem):
			if item, ok := d.list.SelectedItem().(*CommandItem); ok {
				return item.Action()
			}
			return nil
		}
	case tea.PasteMsg:
	default:
		return nil
	}
	previous := d.input.Value()
	var cmd tea.Cmd
	d.input, cmd = d.input.Update(msg)
	if previous != d.input.Value() {
		d.list.SetFilter(d.input.Value())
		d.list.SetSelected(0)
		d.list.ScrollToTop()
	}
	return ActionCmd{Cmd: cmd}
}

func (d *Environments) Draw(scr uv.Screen, area uv.Rectangle) *tea.Cursor {
	f := newPickerFrame(d.com.Styles, area, defaultDialogMaxWidth, defaultDialogHeight, &d.input, &d.help, d)
	f.Title = "Switch environment"
	if d.loading {
		f.Title = "Opening environment…"
	}
	f.addInput()
	f.addList(d.list, len(d.list.FilteredItems()) == 0, emptyNoMatches, func(int) { d.list.ScrollToSelected() })
	view := f.Render()
	var cursor *tea.Cursor
	if !d.loading {
		cursor = InputCursor(d.com.Styles, d.input.Cursor())
	}
	DrawCenterCursor(scr, area, view, cursor)
	return cursor
}

func (d *Environments) ShortHelp() []key.Binding {
	if d.loading {
		return nil
	}
	return dialogHelp(d.keys.selectItem, d.keys.close, upDownKey("choose"))
}

func (d *Environments) FullHelp() [][]key.Binding { return [][]key.Binding{d.ShortHelp()} }
