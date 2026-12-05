package store

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"

	"github.com/squalor-xyz/slicer-go/internal/jsonio"
	"github.com/squalor-xyz/slicer-go/internal/roles"
)

// The relay-roles matrix beside the index. It is loaded on first use, a
// staged mutation holds its write until the commit, and a matrix of an
// older schema is read as it is: only a save writes the current schema.
const (
	RolesName       = "relay-roles.json"
	LegacyRolesName = "relay-roles.md"
)

// rolesPath is where root keeps the matrix.
func rolesPath(root string) string { return filepath.Join(root, DirName, RolesName) }

// ReadRoles reads root's matrix without loading the project, or nil when
// there is none. A path that exists but is not a file is code io; a file
// that is not a usable matrix is code corrupt (schema_too_new when its
// schema is newer than this build's).
func ReadRoles(root string) (*roles.Matrix, error) {
	path := rolesPath(root)
	info, err := os.Stat(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, stateError("io", "%s is not a file", path)
	}
	v, err := readStateJSON(path, IndexConflictHint)
	if err != nil {
		return nil, err
	}
	return usable(path, func() (*roles.Matrix, error) { return roles.MatrixFromDict(v) })
}

// RolesPath is the project's relay-roles.json.
func (s *State) RolesPath() string { return rolesPath(s.Root) }

// Roles returns the project's matrix, a staged one included, or nil when
// there is none. It is read once and kept.
func (s *State) Roles() (*roles.Matrix, error) {
	if !s.rolesLoaded {
		m, err := ReadRoles(s.Root)
		if err != nil {
			return nil, err
		}
		s.roles, s.rolesLoaded = m, true
	}
	return s.roles, nil
}

// SetRoles replaces the matrix in memory; SaveRoles writes it.
func (s *State) SetRoles(m *roles.Matrix) { s.roles, s.rolesLoaded = m, true }

// SaveRoles writes the matrix, or holds the write for the staged commit.
func (s *State) SaveRoles() error {
	if s.stage != nil {
		s.stage.roles = true
		return nil
	}
	return jsonio.WriteJSON(s.RolesPath(), s.roles.ToDict())
}

// DeleteFile removes a file under .slicer/, or holds the removal for the
// staged commit, which removes it after every state write.
func (s *State) DeleteFile(path string) error { return s.putFile(path, nil) }
