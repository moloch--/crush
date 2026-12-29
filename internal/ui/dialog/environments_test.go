package dialog

import (
	"fmt"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/stretchr/testify/require"
)

func TestEnvironmentsSelectionAndFilter(t *testing.T) {
	t.Parallel()
	profiles := []EnvironmentProfile{{Name: "work", WorkingDir: "/projects/main"}, {Name: "lab", WorkingDir: "/sandbox/experiments"}}
	d := NewEnvironments(newPickerTestCommon(), profiles, "work")
	require.Equal(t, "work", profiles[0].Name, "sorting must not mutate the configured profiles")
	require.Equal(t, ActionSelectEnvironment{Name: "work"}, d.HandleMsg(tea.KeyPressMsg{Code: tea.KeyEnter}))
	require.Contains(t, strings.Join(drawFits(t, d, 80, 24), "\n"), "work (active)")
	for _, r := range "sandbox" {
		d.HandleMsg(keyMsg(r))
	}
	require.Len(t, d.list.FilteredItems(), 1, "directory names are searchable")
	require.Equal(t, ActionSelectEnvironment{Name: "lab"}, d.HandleMsg(tea.KeyPressMsg{Code: tea.KeyEnter}))
	d.HandleMsg(keyMsg('z'))
	require.Empty(t, d.list.FilteredItems())
	require.Nil(t, d.HandleMsg(tea.KeyPressMsg{Code: tea.KeyEnter}))

	d = NewEnvironments(newPickerTestCommon(), profiles, "work")
	for _, r := range "lab" {
		d.HandleMsg(keyMsg(r))
	}
	require.Equal(t, ActionSelectEnvironment{Name: "lab"}, d.HandleMsg(tea.KeyPressMsg{Code: tea.KeyEnter}))
}

func TestEnvironmentsLoadingBlocksInput(t *testing.T) {
	t.Parallel()
	d := NewEnvironments(newPickerTestCommon(), []EnvironmentProfile{{Name: "work"}}, "work")
	d.SetLoading(true)
	for _, msg := range []tea.Msg{keyMsg('x'), tea.KeyPressMsg{Code: tea.KeyEnter}, tea.KeyPressMsg{Code: tea.KeyEscape}, tea.PasteMsg{Content: "paste"}} {
		require.Nil(t, d.HandleMsg(msg))
	}
	require.Empty(t, d.input.Value())
	require.Empty(t, d.ShortHelp())
	require.Contains(t, strings.Join(drawFits(t, d, 80, 24), "\n"), "Opening environment")
	d.SetLoading(false)
	require.Equal(t, ActionClose{}, d.HandleMsg(tea.KeyPressMsg{Code: tea.KeyEscape}))
}

func TestEnvironmentsSmallTerminal(t *testing.T) {
	t.Parallel()
	for _, size := range [][2]int{{20, 8}, {40, 12}, {80, 24}} {
		t.Run(fmt.Sprint(size), func(t *testing.T) {
			t.Parallel()
			d := NewEnvironments(newPickerTestCommon(), []EnvironmentProfile{{Name: strings.Repeat("workspace", 10), WorkingDir: "/" + strings.Repeat("directory/", 20)}}, "")
			drawFits(t, d, size[0], size[1])
			d.SetLoading(true)
			drawFits(t, d, size[0], size[1])
		})
	}
}

func TestEnvironmentCommandRequiresProfiles(t *testing.T) {
	t.Parallel()
	c, err := NewCommands(newPickerTestCommon(), "", false, false, false, false, nil, nil)
	require.NoError(t, err)
	hasPicker := func() bool {
		for _, item := range c.defaultCommands() {
			if action, ok := item.Action().(ActionOpenDialog); ok && action.DialogID == EnvironmentsID {
				return true
			}
		}
		return false
	}
	require.False(t, hasPicker())
	c.SetHasEnvironments(true)
	require.True(t, hasPicker())
	c.SetHasEnvironments(false)
	require.False(t, hasPicker())
}
