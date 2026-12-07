package store

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"unicode/utf8"

	"github.com/squalor-xyz/slicer-go/internal/jsonio"
	"github.com/squalor-xyz/slicer-go/internal/vcs"
)

// GitignoreName is the project's git ignore file, under DirName.
const GitignoreName = ".gitignore"

// ensureGitignore makes git ignore .slicer/name, as Python's
// feedback.ensure_gitignore does with plain file IO: no git writes. Normally
// that is a line in .slicer/.gitignore. When root is the top of a linked
// worktree that file is tracked and shared with the branch, so the line
// **/.slicer/name goes into the repository's info/exclude instead. Nothing is
// written when the file already lists the line. The line is advisory, so an
// error reading or writing is returned for the caller to ignore.
func ensureGitignore(root, name string) error {
	path := filepath.Join(root, DirName, GitignoreName)
	have, _, err := readGitignoreLines(path)
	if err != nil {
		return err
	}
	if containsLine(have, name) {
		return nil
	}
	common, linked := vcs.LinkedWorktreeCommonDir(root)
	if !linked {
		_, err = addLines(path, name)
		return err
	}
	_, err = addLines(filepath.Join(common, "info", "exclude"), "**/"+DirName+"/"+name)
	return err
}

// EnsureGitignore is Python's feedback.ensure_gitignore(root, name): git
// ignores .slicer/name, by plain file IO with no git writes and no staging.
// The line goes in .slicer/.gitignore, and an error reading or writing that
// file is returned. At the top of a linked worktree that file is tracked and
// shared with the branch, so the line goes to the repository's info/exclude
// instead. That file is outside the worktree, where a sandbox may refuse
// writes, so a failure there is ignored: the line is advisory and never
// blocks the write it guards.
func EnsureGitignore(root, name string) error {
	path := filepath.Join(root, DirName, GitignoreName)
	have, _, err := readGitignoreLines(path)
	if err != nil {
		return err
	}
	if containsLine(have, name) {
		return nil
	}
	common, linked := vcs.LinkedWorktreeCommonDir(root)
	if !linked {
		_, err = addLines(path, name)
		return err
	}
	_, _ = addLines(filepath.Join(common, "info", "exclude"), "**/"+DirName+"/"+name)
	return nil
}

// AddGitignoreLines is Python's feedback.add_gitignore_lines: .slicer/.gitignore
// lists every name. It returns the ones it had to add, in the given order. It
// always writes that file, also at the top of a linked worktree.
func AddGitignoreLines(root string, names ...string) ([]string, error) {
	return addLines(filepath.Join(root, DirName, GitignoreName), names...)
}

// addLines appends to the text file at path those of lines that are not
// already lines of it, after a newline when the file lacks a final one, and
// returns them. The file is read with universal newlines, as Python's
// read_text does, and written whole and atomically; a missing parent directory
// is created. A file that has every line is not written.
func addLines(path string, lines ...string) ([]string, error) {
	have, text, err := readGitignoreLines(path)
	if err != nil {
		return nil, err
	}
	var added []string
	for _, line := range lines {
		if !containsLine(have, line) {
			added = append(added, line)
		}
	}
	if len(added) == 0 {
		return nil, nil
	}
	if text != "" && !strings.HasSuffix(text, "\n") {
		text += "\n"
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o777); err != nil {
		return nil, err
	}
	return added, jsonio.WriteAtomic(path, []byte(text+strings.Join(added, "\n")+"\n"))
}

// readGitignoreLines reads the file at path as Python's Path.read_text does
// (UTF-8, "\r\n" and "\r" read as "\n"), and returns its text and its lines
// at str.splitlines boundaries. A path that is not a file reads as empty.
func readGitignoreLines(path string) (lines []string, text string, err error) {
	info, err := os.Stat(path)
	if errors.Is(err, fs.ErrNotExist) || (err == nil && !info.Mode().IsRegular()) {
		return nil, "", nil
	}
	if err != nil {
		return nil, "", err
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, "", err
	}
	if !utf8.Valid(data) {
		return nil, "", errors.New(path + ": not valid UTF-8")
	}
	text = strings.ReplaceAll(strings.ReplaceAll(string(data), "\r\n", "\n"), "\r", "\n")
	return splitLines(text), text, nil
}

func containsLine(lines []string, want string) bool {
	for _, l := range lines {
		if l == want {
			return true
		}
	}
	return false
}

// lineBoundaries are the characters Python's str.splitlines splits at; the
// last two are U+2028 and U+2029, written as their UTF-8 bytes.
const lineBoundaries = "\n\r\v\f\x1c\x1d\x1e\u0085\xe2\x80\xa8\xe2\x80\xa9"

// splitLines splits text at Python's str.splitlines boundaries, dropping
// them ("\r\n" counts as one); "" has no lines and a final boundary ends the
// last line.
func splitLines(text string) []string {
	var lines []string
	for text != "" {
		i := strings.IndexAny(text, lineBoundaries)
		if i < 0 {
			lines = append(lines, text)
			break
		}
		lines = append(lines, text[:i])
		width := 1
		switch {
		case strings.HasPrefix(text[i:], "\r\n"):
			width = 2
		case text[i] >= utf8.RuneSelf:
			_, width = utf8.DecodeRuneInString(text[i:])
		}
		text = text[i+width:]
	}
	return lines
}
