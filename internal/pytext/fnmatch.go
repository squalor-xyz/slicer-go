package pytext

import (
	"regexp"
	"strings"
	"sync"
)

var (
	fnmatchMu    sync.Mutex
	fnmatchCache = map[string]*regexp.Regexp{}
)

// FnMatch is Python's fnmatch.fnmatchcase: shell-style matching in which *
// matches any run of characters (a slash and a newline included), ? one
// character, [seq] and [!seq] a set. A pattern that makes no valid regular
// expression matches nothing.
func FnMatch(name, pattern string) bool {
	fnmatchMu.Lock()
	re, ok := fnmatchCache[pattern]
	if !ok {
		re, _ = regexp.Compile(fnmatchRegexp(pattern))
		fnmatchCache[pattern] = re
	}
	fnmatchMu.Unlock()
	return re != nil && re.MatchString(name)
}

// neverMatches is a Go class that holds no character.
const neverMatches = `[^\x00-\x{10FFFF}]`

// fnmatchRegexp is fnmatch.translate for Go's regexp syntax. A set's [ and ]
// are always escaped, so Go never reads a POSIX class in it.
func fnmatchRegexp(pat string) string {
	chars := []rune(pat)
	n := len(chars)
	var out strings.Builder
	out.WriteString(`(?s:`)
	star := false
	for i := 0; i < n; {
		c := chars[i]
		i++
		if c == '*' {
			if !star {
				out.WriteString(`.*`) // consecutive stars are one
			}
			star = true
			continue
		}
		star = false
		switch c {
		case '?':
			out.WriteString(`.`)
		case '[':
			j := i
			if j < n && chars[j] == '!' {
				j++
			}
			if j < n && chars[j] == ']' {
				j++
			}
			for j < n && chars[j] != ']' {
				j++
			}
			if j >= n {
				out.WriteString(`\[`)
				continue
			}
			stuff := fnmatchSet(chars, i, j)
			i = j + 1
			switch {
			case stuff == "":
				out.WriteString(neverMatches)
			case stuff == "!":
				out.WriteString(`.`)
			default:
				if stuff[0] == '!' {
					stuff = "^" + stuff[1:]
				} else if stuff[0] == '^' {
					stuff = `\` + stuff
				}
				out.WriteString("[" + stuff + "]")
			}
		default:
			out.WriteString(regexp.QuoteMeta(string(c)))
		}
	}
	out.WriteString(`)\z`)
	return out.String()
}

// fnmatchSet is the inside of the Go class for the set chars[i:j]: hyphens
// that make ranges stay, ranges that run backwards are merged away as
// translate does, and everything else that a class reads specially is escaped.
func fnmatchSet(chars []rune, i, j int) string {
	chunks := [][]rune{chars[i:j]}
	if indexRune(chars, '-', i, j) >= 0 {
		chunks = nil
		k := i + 1
		if chars[i] == '!' {
			k = i + 2
		}
		for {
			if k = indexRune(chars, '-', k, j); k < 0 {
				break
			}
			chunks = append(chunks, chars[i:k])
			i = k + 1
			k += 3
		}
		if chunk := chars[i:j]; len(chunk) > 0 {
			chunks = append(chunks, chunk)
		} else {
			last := len(chunks) - 1
			chunks[last] = append(append([]rune{}, chunks[last]...), '-')
		}
		for k := len(chunks) - 1; k > 0; k-- {
			prev, next := chunks[k-1], chunks[k]
			if len(prev) > 0 && len(next) > 0 && prev[len(prev)-1] > next[0] {
				chunks[k-1] = append(append([]rune{}, prev[:len(prev)-1]...), next[1:]...)
				chunks = append(chunks[:k], chunks[k+1:]...)
			}
		}
	}
	parts := make([]string, len(chunks))
	for n, chunk := range chunks {
		var b strings.Builder
		for _, r := range chunk {
			if strings.ContainsRune(`\-[]&~|`, r) {
				b.WriteByte('\\')
			}
			b.WriteRune(r)
		}
		parts[n] = b.String()
	}
	return strings.Join(parts, "-")
}

func indexRune(chars []rune, r rune, from, to int) int {
	for k := from; k < to && k < len(chars); k++ {
		if chars[k] == r {
			return k
		}
	}
	return -1
}
