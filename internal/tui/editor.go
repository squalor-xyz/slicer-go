package tui

// The external editor: the screen is handed to $EDITOR on a temporary file and
// taken back when it exits.

import (
	"errors"
	"os"
	"os/exec"
	"strings"

	tea "charm.land/bubbletea/v2"

	serr "github.com/squalor-xyz/slicer-go/internal/errors"
	"github.com/squalor-xyz/slicer-go/internal/jsonio"
	"github.com/squalor-xyz/slicer-go/internal/pytext"
)

// editedMsg is the editor's outcome. A nil body with no error means the editor
// exited non-zero.
type editedMsg struct {
	request entry
	body    *string
	err     error
}

// openEditor edits request.body as `slicer edit` does: $EDITOR (vi when unset)
// on a new temporary .md file that is removed on every path, and the saved text
// with trailing newlines stripped.
func (m *Model) openEditor(request entry) tea.Cmd {
	refuse := func(err error) tea.Cmd {
		return func() tea.Msg { return editedMsg{request: request, err: err} }
	}
	f, err := os.CreateTemp("", "*.md")
	if err != nil {
		return refuse(err)
	}
	path := f.Name()
	_, writeErr := f.WriteString(request.body + "\n")
	if err := f.Close(); writeErr == nil {
		writeErr = err
	}
	if writeErr != nil {
		os.Remove(path)
		return refuse(writeErr)
	}
	editor, ok := os.LookupEnv("EDITOR")
	if !ok {
		editor = "vi"
	}
	argv := append(pytext.Fields(editor), path)
	return m.exec(exec.Command(argv[0], argv[1:]...), func(err error) tea.Msg {
		defer os.Remove(path)
		var exit *exec.ExitError
		switch {
		case errors.As(err, &exit):
			return editedMsg{request: request}
		case err != nil:
			return editedMsg{request: request, err: err}
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return editedMsg{request: request, err: err}
		}
		if detail := jsonio.UTF8Error(data); detail != "" {
			return editedMsg{request: request,
				err: &serr.SlicerError{Code: "io", Message: path + ": not valid UTF-8: " + detail}}
		}
		text := strings.TrimRight(jsonio.UniversalNewlines(string(data)), "\n")
		return editedMsg{request: request, body: &text}
	})
}
