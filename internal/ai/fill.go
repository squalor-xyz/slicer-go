package ai

import (
	"regexp"
	"strings"
	"unicode/utf8"
)

// wrapFill is Python's textwrap.fill(text, width=width, break_long_words=False,
// break_on_hyphens=False). Each tab, newline, vertical tab, form feed and
// carriage return counts as a space, runs of spaces are kept, a word longer
// than the width sits on a line of its own, and the whitespace at the end of a
// line and at the start of a later one is dropped. Width counts characters.
func wrapFill(text string, width int) string {
	text = strings.Map(func(r rune) rune {
		switch r {
		case '\t', '\n', '\v', '\f', '\r':
			return ' '
		}
		return r
	}, text)
	// Chunks alternate words and runs of spaces, as textwrap's simple splitter
	// makes them.
	var chunks []string
	for len(text) > 0 {
		end := 0
		space := text[0] == ' '
		for end < len(text) && (text[end] == ' ') == space {
			end++
		}
		chunks = append(chunks, text[:end])
		text = text[end:]
	}
	var lines []string
	for len(chunks) > 0 {
		if strings.TrimSpace(chunks[0]) == "" && len(lines) > 0 {
			chunks = chunks[1:]
		}
		var line []string
		length := 0
		for len(chunks) > 0 {
			n := utf8.RuneCountInString(chunks[0])
			if length+n > width {
				break
			}
			line = append(line, chunks[0])
			length += n
			chunks = chunks[1:]
		}
		if len(chunks) > 0 && utf8.RuneCountInString(chunks[0]) > width && len(line) == 0 {
			line = append(line, chunks[0])
			chunks = chunks[1:]
		}
		if len(line) > 0 && strings.TrimSpace(line[len(line)-1]) == "" {
			line = line[:len(line)-1]
		}
		if len(line) > 0 {
			lines = append(lines, strings.Join(line, ""))
		}
	}
	return strings.Join(lines, "\n")
}

var backtickSpan = regexp.MustCompile("`[^`]*`")

// fill is Python's ai._fill: wrapFill at 88 columns with no space inside a
// backticked span broken.
func fill(text string, width int) string {
	masked := backtickSpan.ReplaceAllStringFunc(text, func(span string) string {
		return strings.ReplaceAll(span, " ", "\x00")
	})
	return strings.ReplaceAll(wrapFill(masked, width), "\x00", " ")
}
