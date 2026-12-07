package tui

import tea "charm.land/bubbletea/v2"

// Run shows the project discovered from root until the user quits.
func Run(root string) error {
	m, err := New(root)
	if err != nil {
		return err
	}
	_, err = tea.NewProgram(m).Run()
	return err
}
