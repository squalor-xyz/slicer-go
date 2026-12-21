package check

import (
	"os"
	"path"
	"path/filepath"
	"strings"
)

// ignoredByRoot reports whether the root .gitignore under root ignores rel, a
// path under root. It reads only that file, with the standard library, and only
// plain names (at any depth), a trailing slash (a directory component), a
// leading or inner slash (anchored at the root) and * within one segment. A rel
// with a trailing slash names a directory, so its last component counts as one.
// Nested .gitignore files, negations and .git/info/exclude are not read: blank
// lines, comments and ! lines are skipped. A missing or unreadable file ignores
// nothing.
func ignoredByRoot(root, rel string) bool {
	return ignoredIn(root, rel, false)
}

// ignoredDirByRoot reports whether a trailing-slash pattern in the root
// .gitignore ignores dir, a directory under root. A pattern without a trailing
// slash, such as /*, does not count: it can match a directory, but it is not a
// directory pattern, so it does not make the directory's contents setup.
func ignoredDirByRoot(root, dir string) bool {
	return ignoredIn(root, dir+"/", true)
}

// ignoredIn is the matcher behind ignoredByRoot and ignoredDirByRoot. With
// dirPatternsOnly, only the patterns that end in a slash are tried.
func ignoredIn(root, rel string, dirPatternsOnly bool) bool {
	data, err := os.ReadFile(filepath.Join(root, ".gitignore"))
	if err != nil {
		return false
	}
	slashed := filepath.ToSlash(rel)
	parts := strings.Split(strings.Trim(path.Clean(slashed), "/"), "/")
	dirs := len(parts) - 1 // the components known to be directories
	if strings.HasSuffix(slashed, "/") {
		dirs = len(parts)
	}
	for _, line := range strings.Split(string(data), "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") || strings.HasPrefix(line, "!") {
			continue
		}
		if dirPatternsOnly && !strings.HasSuffix(line, "/") {
			continue
		}
		if patternIgnores(line, parts, dirs) {
			return true
		}
	}
	return false
}

// patternIgnores reports whether one .gitignore pattern ignores the path whose
// segments are parts, of which the first dirs are directories. A pattern with
// no slash but a trailing one matches a directory segment at any depth; one
// with a slash is matched from the first segment, and a trailing slash then
// requires the match to be a directory.
func patternIgnores(pattern string, parts []string, dirs int) bool {
	dirOnly := strings.HasSuffix(pattern, "/")
	pattern = strings.TrimSuffix(pattern, "/")
	anchored := strings.Contains(pattern, "/")
	segs := strings.Split(strings.TrimPrefix(pattern, "/"), "/")
	if !anchored {
		for i, part := range parts {
			if dirOnly && i >= dirs {
				break
			}
			if ok, _ := path.Match(pattern, part); ok {
				return true
			}
		}
		return false
	}
	if len(segs) > len(parts) || (dirOnly && len(segs) > dirs) {
		return false
	}
	for i, seg := range segs {
		if ok, _ := path.Match(seg, parts[i]); !ok {
			return false
		}
	}
	return true
}
