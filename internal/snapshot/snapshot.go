// Package snapshot builds the dashboard view of one project: independently
// revisioned parts, as Python's snapshot module does. It reads and never
// writes.
package snapshot

import (
	"crypto/sha256"
	"encoding/hex"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"sync"

	"github.com/squalor-xyz/slicer-go/internal/check"
	"github.com/squalor-xyz/slicer-go/internal/jsonio"
	"github.com/squalor-xyz/slicer-go/internal/store"
	"github.com/squalor-xyz/slicer-go/internal/vcs"
)

// Schema is the reply's `snapshot` key.
const Schema = 2

// Parts are the part names a snapshot may hold.
var Parts = []string{"items", "goals", "runs", "status", "health", "deps"}

// Revision is the short hash of a part's value.
func Revision(value jsonio.Value) (string, error) {
	data, err := jsonio.Encode(value)
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])[:12], nil
}

// Fingerprint is a cheap stand-in for a part's revision, known before the
// project at root is loaded: a hash of the slicer version, the part name and
// the path, modification time, size and file number of every file the part
// reads. There is none for a part that is always built (`runs` depends on the
// clock and on git, `health` on git) or when a file cannot be examined.
func Fingerprint(root, version, name string) (string, bool) {
	return fingerprint(root, version, name, func() []string { return siblingFiles(root) })
}

func fingerprint(root, version, name string, siblings func() []string) (string, bool) {
	paths := []string{
		filepath.Join(root, store.DirName, store.ConfigName),
		filepath.Join(root, store.DirName, store.IndexName),
	}
	switch name {
	case "goals":
	case "deps":
		paths = append(paths, itemFiles(root)...)
	case "items", "status":
		paths = append(paths, itemFiles(root)...)
		paths = append(paths, sliceFiles(root)...)
		paths = append(paths, siblings()...)
	default:
		return "", false
	}
	slices.Sort(paths)
	files := jsonio.Array{}
	for _, path := range slices.Compact(paths) {
		info, err := os.Stat(path)
		if err != nil {
			return "", false
		}
		files = append(files, jsonio.Array{jsonio.String(path), jsonio.Int(info.ModTime().UnixNano()),
			jsonio.Int(info.Size()), jsonio.Int(fileNumber(info))})
	}
	print, err := Revision(jsonio.Array{jsonio.String(version), jsonio.String(name), files})
	return print, err == nil
}

// sliceFiles is every file under the project's slice directory, however deep.
// The directory itself may be a link, which the load follows. A directory that
// cannot be listed adds nothing.
func sliceFiles(root string) []string {
	// Resolved first: WalkDir, unlike Python's os.walk, does not enter a top
	// that is a link.
	top, err := filepath.EvalSymlinks(filepath.Join(root, store.DirName, store.SlicesDirName))
	if err != nil {
		return nil
	}
	var files []string
	filepath.WalkDir(top, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return nil
		}
		// A link to a directory below the top is not a file, and is not
		// entered.
		if d.Type()&fs.ModeSymlink != 0 {
			if info, err := os.Stat(path); err == nil && info.IsDir() {
				return nil
			}
		}
		files = append(files, path)
		return nil
	})
	return files
}

// itemFiles is every item file of the project: the rows of a split index. A
// folder that cannot be listed adds nothing.
func itemFiles(root string) []string {
	entries, _ := os.ReadDir(filepath.Join(root, store.DirName, store.ItemsDirName))
	var files []string
	for _, e := range entries {
		if !e.IsDir() {
			files = append(files, filepath.Join(root, store.DirName, store.ItemsDirName, e.Name()))
		}
	}
	return files
}

// siblingFiles is each other checkout's config, index and item files. A
// directory inside some other checkout has no siblings.
func siblingFiles(root string) []string {
	if !vcs.AtWorktreeRoot(root) {
		return nil
	}
	var files []string
	for _, sibling := range vcs.SiblingWorktrees(root) {
		files = append(files, filepath.Join(sibling, store.DirName, store.ConfigName),
			filepath.Join(sibling, store.DirName, store.IndexName))
		files = append(files, itemFiles(sibling)...)
	}
	return files
}

// Held is what a caller holds for one project: part name to revision and to
// fingerprint.
type Held struct {
	Revisions    map[string]string
	Fingerprints map[string]string
}

// HeldBy reads what a snapshot reply holds, by project root. A project with an
// error, and any entry not shaped like a reply's, holds nothing. It reports
// false when reply has no `projects` list.
func HeldBy(reply jsonio.Value) (map[string]Held, bool) {
	top, _ := reply.(jsonio.Object)
	projects, ok := member(top, "projects").(jsonio.Array)
	if !ok {
		return nil, false
	}
	held := map[string]Held{}
	for _, entry := range projects {
		project, ok := entry.(jsonio.Object)
		if !ok {
			continue
		}
		if e := member(project, "error"); e != nil && e != (jsonio.Null{}) {
			continue
		}
		root, isString := member(project, "root").(jsonio.String)
		parts, isObject := member(project, "parts").(jsonio.Object)
		if !isString || !isObject {
			continue
		}
		h := Held{Revisions: map[string]string{}, Fingerprints: map[string]string{}}
		for _, m := range parts {
			part, _ := m.Value.(jsonio.Object)
			if s, ok := member(part, "revision").(jsonio.String); ok {
				h.Revisions[m.Key] = string(s)
			}
			if s, ok := member(part, "fingerprint").(jsonio.String); ok {
				h.Fingerprints[m.Key] = string(s)
			}
		}
		held[string(root)] = h
	}
	return held, true
}

// member returns the value of key in o, or nil when o has no such key. A
// missing key may be a nil Object's.
func member(o jsonio.Object, key string) jsonio.Value {
	for _, m := range o {
		if m.Key == key {
			return m.Value
		}
	}
	return nil
}

// Sources is how Build reads one project.
type Sources struct {
	Version string
	// State loads the project when first called, so a part answered from its
	// fingerprint costs no load.
	State func() (*store.State, error)
	// Read gives what `slicer ARGV... --json` prints for the project.
	Read func(argv ...string) (jsonio.Value, error)
}

// Build returns the reply entry of the project at root, which is resolved,
// holding parts in order. A part whose fingerprint matches held is answered as
// unchanged without being built; otherwise it is built and answered as
// unchanged when its revision matches. Either way the value is left out.
func Build(root string, src Sources, parts []string, held Held) (jsonio.Object, error) {
	siblings := sync.OnceValue(func() []string { return siblingFiles(root) })
	result := jsonio.Object{}
	revisions := jsonio.Object{}
	for _, name := range parts {
		// Taken before the part is read: a file that moves during the read
		// costs the next call a rebuild and never a stale answer.
		var print jsonio.Value = jsonio.Null{}
		fp, ok := fingerprint(root, src.Version, name, siblings)
		if ok {
			print = jsonio.String(fp)
		}
		rev, has := held.Revisions[name]
		var value jsonio.Value
		unchanged := ok && has && held.Fingerprints[name] == fp
		if !unchanged {
			built, err := src.build(root, name)
			if err != nil {
				return nil, err
			}
			current, err := Revision(built)
			if err != nil {
				return nil, err
			}
			unchanged = has && rev == current
			rev, value = current, built
		}
		part := jsonio.Object{{Key: "revision", Value: jsonio.String(rev)}, {Key: "fingerprint", Value: print}}
		if unchanged {
			part = append(part, jsonio.Member{Key: "unchanged", Value: jsonio.Bool(true)})
		} else {
			part = append(part, jsonio.Member{Key: "value", Value: value})
		}
		result = append(result, jsonio.Member{Key: name, Value: part})
		revisions = append(revisions, jsonio.Member{Key: name, Value: jsonio.String(rev)})
	}
	total, err := Revision(revisions)
	if err != nil {
		return nil, err
	}
	return jsonio.Object{
		{Key: "root", Value: jsonio.String(root)},
		{Key: "revision", Value: jsonio.String(total)},
		{Key: "parts", Value: result},
		{Key: "error", Value: jsonio.Null{}},
	}, nil
}

// build computes the value of one part.
func (src Sources) build(root, name string) (jsonio.Value, error) {
	switch name {
	case "items":
		return src.Read("list", "--lean")
	case "runs":
		return src.Read("relay-run", "list", "--active")
	case "status":
		return src.status()
	case "health":
		st, err := src.State()
		if err != nil {
			return nil, err
		}
		report, _, _, err := check.Run(st)
		if err != nil {
			return nil, err
		}
		return jsonio.Object{
			{Key: "render_stale", Value: jsonio.Bool(len(report.StaleRender)+len(report.OrphanRender) > 0)},
			{Key: "merge_in_progress", Value: jsonio.Bool(vcs.MergeInProgress(root))},
		}, nil
	default: // goals and deps are the commands of the same name
		return src.Read(name)
	}
}

// status reduces what `status --json` prints to item ids.
func (src Sources) status() (jsonio.Value, error) {
	value, err := src.Read("status")
	if err != nil {
		return nil, err
	}
	status, _ := value.(jsonio.Object)
	id := func(entry jsonio.Value) jsonio.Value {
		o, _ := entry.(jsonio.Object)
		if v := member(o, "id"); v != nil {
			return v
		}
		return jsonio.Null{}
	}
	ids := func(key string) jsonio.Array {
		out := jsonio.Array{}
		entries, _ := member(status, key).(jsonio.Array)
		for _, e := range entries {
			out = append(out, id(e))
		}
		return out
	}
	return jsonio.Object{
		{Key: "next", Value: id(member(status, "next"))},
		{Key: "blocked", Value: ids("blocked")},
		{Key: "held", Value: ids("held")},
	}, nil
}
