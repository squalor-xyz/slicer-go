package tui

import tea "charm.land/bubbletea/v2"

// Run shows the project discovered from root until the user quits.
func Run(root string) error {
	m, err := launch(root)
	if err != nil {
		return err
	}
	_, err = tea.NewProgram(m).Run()
	return err
}

// launch is the model as the program starts it: on an empty roadmap it opens
// with the offer to run the wizard.
func launch(root string) (*Model, error) {
	m, err := New(root)
	if err != nil {
		return nil, err
	}
	m.offerWizard()
	return m, nil
}
