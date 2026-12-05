package store

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"

	"github.com/squalor-xyz/slicer-go/internal/jsonio"
)

// The project's own text files beside the index: the render templates under
// .slicer/templates/, the prompt overrides under .slicer/prompts/ and the
// raw config.json. Each read sees a write a staged mutation holds, and each
// write is held by an open stage, so a render-first mutation renders the
// proposed text and a failed render leaves the files as they were.

// readExact returns a file's text byte for byte, or nil when there is no
// file. Text that is not UTF-8 is code io, naming the file.
func readExact(path string) (*string, error) {
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if detail := jsonio.UTF8Error(data); detail != "" {
		return nil, stateError("io", "%s: not valid UTF-8: %s", path, detail)
	}
	text := string(data)
	return &text, nil
}

// putText replaces path with text atomically, or removes it when text is
// nil; removing a file that is already gone is not an error.
func putText(path string, text *string) error {
	if text == nil {
		if err := os.Remove(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
		return nil
	}
	return jsonio.WriteAtomic(path, []byte(*text))
}

// templatePath and promptPath are where root keeps a template and a prompt
// override.
func templatePath(root, name string) string {
	return filepath.Join(root, DirName, TemplatesDirName, name)
}

func promptPath(root, name string) string {
	return filepath.Join(root, DirName, PromptsDirName, name+".md")
}

// ReadTemplateExact returns root's copy of template name byte for byte, or
// nil when the file is missing, without loading the project.
func ReadTemplateExact(root, name string) (*string, error) {
	return readExact(templatePath(root, name))
}

// ReadPromptExact returns root's override of prompt name byte for byte, or
// nil when there is none, without loading the project.
func ReadPromptExact(root, name string) (*string, error) { return readExact(promptPath(root, name)) }

// fileExact reads path, or the text a stage holds for it.
func (s *State) fileExact(path string) (*string, error) {
	if s.stage != nil {
		if text, ok := s.stage.files.get(path); ok {
			return text, nil
		}
	}
	return readExact(path)
}

// putFile writes text to path (nil removes it), or holds the write for the
// staged commit.
func (s *State) putFile(path string, text *string) error {
	if s.stage != nil {
		s.stage.files.set(path, text)
		return nil
	}
	return putText(path, text)
}

// TemplateExact returns the project's template name byte for byte, a staged
// write included, or nil when it is missing.
func (s *State) TemplateExact(name string) (*string, error) {
	return s.fileExact(templatePath(s.Root, name))
}

// SaveTemplate writes the project's template name.
func (s *State) SaveTemplate(name, text string) error {
	return s.putFile(templatePath(s.Root, name), &text)
}

// TemplatePath is where the project keeps template name.
func (s *State) TemplatePath(name string) string { return templatePath(s.Root, name) }

// PromptExact returns the project's override of prompt name byte for byte,
// a staged write or deletion included, or nil when there is none.
func (s *State) PromptExact(name string) (*string, error) {
	return s.fileExact(promptPath(s.Root, name))
}

// SavePrompt writes the project's override of prompt name, creating
// .slicer/prompts/ when needed.
func (s *State) SavePrompt(name, text string) error {
	return s.putFile(promptPath(s.Root, name), &text)
}

// DeletePrompt removes the project's override of prompt name.
func (s *State) DeletePrompt(name string) error { return s.putFile(promptPath(s.Root, name), nil) }

// ConfigRaw returns config.json as stored, a staged write included: an
// object, unknown keys kept in their order. A file that is not an object is
// code config.
func (s *State) ConfigRaw() (jsonio.Object, error) {
	if s.stage != nil && s.stage.config != nil {
		return s.stage.config, nil
	}
	path := filepath.Join(s.Dir(), ConfigName)
	v, err := jsonio.Read(path)
	if err != nil {
		return nil, err
	}
	obj, ok := v.(jsonio.Object)
	if !ok {
		return nil, stateError("config", "%s: expected a JSON object", path)
	}
	return obj, nil
}

// SaveConfigRaw writes raw as config.json, or holds the write for the staged
// commit.
func (s *State) SaveConfigRaw(raw jsonio.Object) error {
	if s.stage != nil {
		s.stage.config = raw
		return nil
	}
	return jsonio.WriteJSON(filepath.Join(s.Dir(), ConfigName), raw)
}
