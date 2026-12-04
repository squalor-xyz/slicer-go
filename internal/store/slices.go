package store

import (
	"errors"
	"io/fs"
	"slices"

	"github.com/squalor-xyz/slicer-go/internal/jsonio"
	"github.com/squalor-xyz/slicer-go/internal/model"
)

// ordered is a string-keyed map that iterates in insertion order, as a
// Python dict does: setting an existing key keeps its place.
type ordered[V any] struct {
	keys []string
	vals map[string]V
}

func newOrdered[V any]() *ordered[V] { return &ordered[V]{vals: map[string]V{}} }

func (o *ordered[V]) get(k string) (V, bool) { v, ok := o.vals[k]; return v, ok }

func (o *ordered[V]) set(k string, v V) {
	if _, ok := o.vals[k]; !ok {
		o.keys = append(o.keys, k)
	}
	o.vals[k] = v
}

func (o *ordered[V]) del(k string) {
	if _, ok := o.vals[k]; ok {
		delete(o.vals, k)
		o.keys = slices.DeleteFunc(o.keys, func(s string) bool { return s == k })
	}
}

// Slices maps slice ids to bodies, reading files only when asked, as
// Python's LazySlices does. A single lookup reads one file; enumeration
// loads every file in folder order (open, done, retired, each by name).
type Slices struct {
	files       *ordered[string] // file stem -> path, as found at load
	boundary    string
	expectsBody func(string) bool
	read        map[string]*model.Slice // file stem -> parsed body
	cache       *ordered[*model.Slice]  // contained id -> body
	paths       *ordered[string]        // contained id -> path it was read from
	writes      *ordered[*model.Slice]
	deleted     map[string]bool
	loaded      bool
}

// newSlices serves the files found at load. expectsBody reports whether the
// index marks an id has_slice: only such an id can live in a misnamed file,
// so only its miss forces a full load. Nil means every miss does.
func newSlices(files *ordered[string], boundary string, expectsBody func(string) bool) *Slices {
	return &Slices{
		files: files, boundary: boundary, expectsBody: expectsBody,
		read: map[string]*model.Slice{}, cache: newOrdered[*model.Slice](),
		paths: newOrdered[string](), writes: newOrdered[*model.Slice](),
		deleted: map[string]bool{},
	}
}

// readOne parses the file found for stem, passing the config's boundary
// marker so a legacy body without a boundary key gets one.
func (s *Slices) readOne(stem string) (*model.Slice, error) {
	if sl, ok := s.read[stem]; ok {
		return sl, nil
	}
	path, _ := s.files.get(stem)
	data, err := jsonio.Read(path)
	if errors.Is(err, fs.ErrNotExist) {
		// The path map was built at load; a file moved or removed since
		// then is a corrupt tree, not a raw OS error.
		return nil, sliceGone(path)
	}
	if err != nil {
		return nil, err
	}
	sl, err := usable(path, func() (*model.Slice, error) { return model.SliceFromDict(data, s.boundary) })
	if err != nil {
		return nil, err
	}
	s.read[stem] = sl
	return sl, nil
}

func (s *Slices) loadAll() error {
	if s.loaded {
		return nil
	}
	cache, paths := newOrdered[*model.Slice](), newOrdered[string]()
	for _, stem := range s.files.keys {
		sl, err := s.readOne(stem)
		if err != nil {
			return err
		}
		path, _ := s.files.get(stem)
		cache.set(sl.ID, sl)
		paths.set(sl.ID, path)
	}
	for _, id := range s.writes.keys {
		sl, _ := s.writes.get(id)
		cache.set(id, sl)
	}
	for id := range s.deleted {
		cache.del(id)
	}
	s.cache, s.paths, s.loaded = cache, paths, true
	return nil
}

// Get returns the slice with contained id, and false when there is none. A
// file whose id differs from its name forces a full load, as does a miss on
// an id the index marks has_slice; a row-only or unknown id never does, so a
// corrupt historical body cannot block it.
func (s *Slices) Get(id string) (*model.Slice, bool, error) {
	if s.deleted[id] {
		return nil, false, nil
	}
	if sl, ok := s.cache.get(id); ok {
		return sl, true, nil
	}
	if _, found := s.files.get(id); !s.loaded && found {
		sl, err := s.readOne(id)
		if err != nil {
			return nil, false, err
		}
		if sl.ID != id {
			if err := s.loadAll(); err != nil {
				return nil, false, err
			}
		} else {
			path, _ := s.files.get(id)
			s.cache.set(id, sl)
			s.paths.set(id, path)
		}
	}
	if _, ok := s.cache.get(id); !ok && !s.loaded && (s.expectsBody == nil || s.expectsBody(id)) {
		// A has_slice id with no file of its name may live in a misnamed
		// file; one full load settles it.
		if err := s.loadAll(); err != nil {
			return nil, false, err
		}
	}
	sl, ok := s.cache.get(id)
	return sl, ok, nil
}

// Set records a body for id, to be enumerated with the loaded ones.
func (s *Slices) Set(id string, sl *model.Slice) {
	delete(s.deleted, id)
	s.writes.set(id, sl)
	s.cache.set(id, sl)
}

// Delete drops id and reports whether it was there.
func (s *Slices) Delete(id string) (bool, error) {
	if _, ok, err := s.Get(id); err != nil || !ok {
		return false, err
	}
	s.deleted[id] = true
	s.writes.del(id)
	s.cache.del(id)
	return true, nil
}

// Keys loads every slice and returns the ids in folder order, then ids
// first set after the load.
func (s *Slices) Keys() ([]string, error) {
	if err := s.loadAll(); err != nil {
		return nil, err
	}
	return slices.Clone(s.cache.keys), nil
}

// Len loads every slice and counts them.
func (s *Slices) Len() (int, error) {
	if err := s.loadAll(); err != nil {
		return 0, err
	}
	return len(s.cache.keys), nil
}

// Values loads every slice and returns the bodies in Keys order.
func (s *Slices) Values() ([]*model.Slice, error) {
	if err := s.loadAll(); err != nil {
		return nil, err
	}
	out := make([]*model.Slice, 0, len(s.cache.keys))
	for _, id := range s.cache.keys {
		sl, _ := s.cache.get(id)
		out = append(out, sl)
	}
	return out, nil
}

// relocated follows a completed rename without parsing the body it moved.
func (s *Slices) relocated(src, dst string) {
	name := stem(src)
	s.files.set(name, dst)
	if sl, ok := s.read[name]; ok {
		s.paths.set(sl.ID, dst)
	}
}

// SliceFiles maps each slice's contained id to the file it was read from,
// kept in step with the bodies, so verify can tell a file whose id disagrees
// with its name.
type SliceFiles struct{ s *Slices }

// Get returns the file id was read from, and false when there is none.
func (f SliceFiles) Get(id string) (string, bool, error) {
	if !f.s.loaded {
		if _, ok, err := f.s.Get(id); err != nil || !ok {
			return "", false, err
		}
	}
	path, ok := f.s.paths.get(id)
	return path, ok, nil
}

// Keys loads every slice and returns the contained ids in folder order.
func (f SliceFiles) Keys() ([]string, error) {
	if err := f.s.loadAll(); err != nil {
		return nil, err
	}
	return slices.Clone(f.s.paths.keys), nil
}
