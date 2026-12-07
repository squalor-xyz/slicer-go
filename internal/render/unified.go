package render

import (
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
)

// Unified is Python's render.unified: the unified diff of the file rel as it
// is on disk (the empty file when it is missing) against its expected text,
// with `difflib.unified_diff`'s grouping, cut to its first limit lines.
// check --diff shows it.
func Unified(expected map[string][]byte, root, rel string, limit int) (string, error) {
	want := splitLines(string(expected[rel]))
	var got []string
	path := filepath.Join(root, filepath.FromSlash(rel))
	if isFile(path) {
		data, err := os.ReadFile(path)
		if err != nil {
			return "", err
		}
		// read_text translates \r\n and \r to \n before the lines are split.
		text := strings.ReplaceAll(strings.ReplaceAll(string(data), "\r\n", "\n"), "\r", "\n")
		got = splitLines(text)
	}
	lines := unifiedDiff(got, want, rel+" (on disk)", rel+" (expected)", 3)
	if len(lines) > limit {
		lines = lines[:limit]
	}
	return strings.Join(lines, "\n"), nil
}

// splitLines is Python's str.splitlines(): it breaks at \n, \r, \r\n, \v, \f,
// the file, group and record separators, \x85,   and  , and drops
// the break; a final break does not start an empty line.
func splitLines(text string) []string {
	var out []string
	start := 0
	runes := []rune(text)
	for i := 0; i < len(runes); i++ {
		switch runes[i] {
		case '\n', '\v', '\f', '\x1c', '\x1d', '\x1e', '\u0085', ' ', ' ':
		case '\r':
			out = append(out, string(runes[start:i]))
			if i+1 < len(runes) && runes[i+1] == '\n' {
				i++
			}
			start = i + 1
			continue
		default:
			continue
		}
		out = append(out, string(runes[start:i]))
		start = i + 1
	}
	if start < len(runes) {
		out = append(out, string(runes[start:]))
	}
	return out
}

type opcode struct {
	tag            string
	i1, i2, j1, j2 int
}

// UnifiedLines is difflib.unified_diff of two lists of lines with n lines of
// context, an empty lineterm and no dates.
func UnifiedLines(a, b []string, fromFile, toFile string, n int) []string {
	return unifiedDiff(a, b, fromFile, toFile, n)
}

// unifiedDiff is difflib.unified_diff with an empty lineterm and no dates.
func unifiedDiff(a, b []string, fromFile, toFile string, n int) []string {
	var out []string
	started := false
	for _, group := range groupedOpcodes(a, b, n) {
		if !started {
			started = true
			out = append(out, "--- "+fromFile, "+++ "+toFile)
		}
		first, last := group[0], group[len(group)-1]
		out = append(out, "@@ -"+formatRange(first.i1, last.i2)+" +"+formatRange(first.j1, last.j2)+" @@")
		for _, c := range group {
			if c.tag == "equal" {
				for _, line := range a[c.i1:c.i2] {
					out = append(out, " "+line)
				}
				continue
			}
			if c.tag == "replace" || c.tag == "delete" {
				for _, line := range a[c.i1:c.i2] {
					out = append(out, "-"+line)
				}
			}
			if c.tag == "replace" || c.tag == "insert" {
				for _, line := range b[c.j1:c.j2] {
					out = append(out, "+"+line)
				}
			}
		}
	}
	return out
}

// formatRange is difflib._format_range_unified.
func formatRange(start, stop int) string {
	beginning := start + 1
	length := stop - start
	if length == 1 {
		return strconv.Itoa(beginning)
	}
	if length == 0 {
		beginning--
	}
	return strconv.Itoa(beginning) + "," + strconv.Itoa(length)
}

// groupedOpcodes is SequenceMatcher.get_grouped_opcodes.
func groupedOpcodes(a, b []string, n int) [][]opcode {
	codes := opcodes(a, b, true)
	if len(codes) == 0 {
		codes = []opcode{{"equal", 0, 1, 0, 1}}
	}
	if c := codes[0]; c.tag == "equal" {
		codes[0] = opcode{c.tag, max(c.i1, c.i2-n), c.i2, max(c.j1, c.j2-n), c.j2}
	}
	if last := len(codes) - 1; codes[last].tag == "equal" {
		c := codes[last]
		codes[last] = opcode{c.tag, c.i1, min(c.i2, c.i1+n), c.j1, min(c.j2, c.j1+n)}
	}
	var groups [][]opcode
	var group []opcode
	for _, c := range codes {
		// End the current group and start a new one whenever there is a large
		// range with no changes.
		if c.tag == "equal" && c.i2-c.i1 > 2*n {
			group = append(group, opcode{c.tag, c.i1, min(c.i2, c.i1+n), c.j1, min(c.j2, c.j1+n)})
			groups = append(groups, group)
			group = nil
			c.i1, c.j1 = max(c.i1, c.i2-n), max(c.j1, c.j2-n)
		}
		group = append(group, c)
	}
	if len(group) > 0 && !(len(group) == 1 && group[0].tag == "equal") {
		groups = append(groups, group)
	}
	return groups
}

// Hunk is one step of difflib.SequenceMatcher's get_opcodes(): a[I1:I2]
// corresponds to b[J1:J2], and the two are the same when Equal.
type Hunk struct {
	Equal          bool
	I1, I2, J1, J2 int
}

// Hunks compares two lists of lines as Python's difflib does with autojunk
// off: no line is dropped for being common. The merge driver for index.json
// places its conflict markers by them.
func Hunks(a, b []string) []Hunk {
	var out []Hunk
	for _, c := range opcodes(a, b, false) {
		out = append(out, Hunk{c.tag == "equal", c.i1, c.i2, c.j1, c.j2})
	}
	return out
}

// opcodes is SequenceMatcher.get_opcodes.
func opcodes(a, b []string, autojunk bool) []opcode {
	var out []opcode
	i, j := 0, 0
	for _, m := range matchingBlocks(a, b, autojunk) {
		tag := ""
		switch {
		case i < m.a && j < m.b:
			tag = "replace"
		case i < m.a:
			tag = "delete"
		case j < m.b:
			tag = "insert"
		}
		if tag != "" {
			out = append(out, opcode{tag, i, m.a, j, m.b})
		}
		i, j = m.a+m.size, m.b+m.size
		if m.size > 0 {
			out = append(out, opcode{"equal", i - m.size, i, j - m.size, j})
		}
	}
	return out
}

type match struct{ a, b, size int }

// matcher is difflib.SequenceMatcher(None, a, b): b2j maps each line of b to
// its indexes. With autojunk, difflib's default, the popular lines are left out
// when b has 200 or more.
type matcher struct {
	a, b []string
	b2j  map[string][]int
}

func newMatcher(a, b []string, autojunk bool) *matcher {
	m := &matcher{a: a, b: b, b2j: map[string][]int{}}
	for i, line := range b {
		m.b2j[line] = append(m.b2j[line], i)
	}
	if n := len(b); autojunk && n >= 200 {
		ntest := n/100 + 1
		for line, idxs := range m.b2j {
			if len(idxs) > ntest {
				delete(m.b2j, line)
			}
		}
	}
	return m
}

// longest is find_longest_match over a[alo:ahi] and b[blo:bhi]. No line is
// junk, so only the extension over equal neighbours (which covers the popular
// lines) applies.
func (m *matcher) longest(alo, ahi, blo, bhi int) match {
	besti, bestj, bestsize := alo, blo, 0
	j2len := map[int]int{}
	for i := alo; i < ahi; i++ {
		newj2len := map[int]int{}
		for _, j := range m.b2j[m.a[i]] {
			if j < blo {
				continue
			}
			if j >= bhi {
				break
			}
			k := j2len[j-1] + 1
			newj2len[j] = k
			if k > bestsize {
				besti, bestj, bestsize = i-k+1, j-k+1, k
			}
		}
		j2len = newj2len
	}
	for besti > alo && bestj > blo && m.a[besti-1] == m.b[bestj-1] {
		besti, bestj, bestsize = besti-1, bestj-1, bestsize+1
	}
	for besti+bestsize < ahi && bestj+bestsize < bhi && m.a[besti+bestsize] == m.b[bestj+bestsize] {
		bestsize++
	}
	return match{besti, bestj, bestsize}
}

// matchingBlocks is get_matching_blocks: the longest matches left to right,
// adjacent ones merged, ending with the (len(a), len(b), 0) sentinel.
func matchingBlocks(a, b []string, autojunk bool) []match {
	m := newMatcher(a, b, autojunk)
	type span struct{ alo, ahi, blo, bhi int }
	queue := []span{{0, len(a), 0, len(b)}}
	var blocks []match
	for len(queue) > 0 {
		s := queue[len(queue)-1]
		queue = queue[:len(queue)-1]
		x := m.longest(s.alo, s.ahi, s.blo, s.bhi)
		if x.size == 0 {
			continue
		}
		blocks = append(blocks, x)
		if s.alo < x.a && s.blo < x.b {
			queue = append(queue, span{s.alo, x.a, s.blo, x.b})
		}
		if x.a+x.size < s.ahi && x.b+x.size < s.bhi {
			queue = append(queue, span{x.a + x.size, s.ahi, x.b + x.size, s.bhi})
		}
	}
	slices.SortFunc(blocks, func(p, q match) int {
		switch {
		case p.a != q.a:
			return p.a - q.a
		case p.b != q.b:
			return p.b - q.b
		}
		return p.size - q.size
	})
	var merged []match
	var cur match
	for _, blk := range blocks {
		if cur.a+cur.size == blk.a && cur.b+cur.size == blk.b {
			cur.size += blk.size
			continue
		}
		if cur.size > 0 {
			merged = append(merged, cur)
		}
		cur = blk
	}
	if cur.size > 0 {
		merged = append(merged, cur)
	}
	return append(merged, match{len(a), len(b), 0})
}
