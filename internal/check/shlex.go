package check

import (
	"errors"
	"strings"
)

// punctuationChars are Python shlex's punctuation_chars: a run of them is one
// token, and a word ends where one starts.
const punctuationChars = "();<>|&"

// ShellCommands returns the words of each command in command, cut at shell
// control operators, as Python's shell_commands does with a posix shlex that
// has punctuation_chars, whitespace_split and no comment character. A token
// made only of &, | and ; (so && || ;; |& too) ends the command; redirections
// come out as words of their own and do not cut it. An empty quoted word is a
// word. Unbalanced quotes and a trailing backslash are an error, as in
// shlex.split.
func ShellCommands(command string) ([][]string, error) {
	lx := &lexer{runes: []rune(command), state: ' '}
	commands := [][]string{{}}
	for {
		tok, ok, err := lx.read()
		if err != nil {
			return nil, err
		}
		if !ok {
			break
		}
		if tok != "" && strings.Trim(tok, "&|;") == "" {
			commands = append(commands, []string{})
		} else {
			commands[len(commands)-1] = append(commands[len(commands)-1], tok)
		}
	}
	var out [][]string
	for _, words := range commands {
		if len(words) > 0 {
			out = append(out, words)
		}
	}
	return out, nil
}

// lexer is shlex.shlex.read_token for posix mode with punctuation_chars. Its
// state is ' ' between tokens, 'a' in a word, 'c' in a run of punctuation, a
// quote character inside quotes, a backslash after an escape, and 0 at the end
// of the input.
type lexer struct {
	runes    []rune
	pos      int
	pushback []rune
	state    rune
}

func (l *lexer) next() (rune, bool) {
	if n := len(l.pushback); n > 0 {
		r := l.pushback[n-1]
		l.pushback = l.pushback[:n-1]
		return r, true
	}
	if l.pos >= len(l.runes) {
		return 0, false
	}
	r := l.runes[l.pos]
	l.pos++
	return r, true
}

func isShellSpace(r rune) bool { return r == ' ' || r == '\t' || r == '\r' || r == '\n' }
func isPunct(r rune) bool      { return strings.ContainsRune(punctuationChars, r) }
func isQuote(r rune) bool      { return r == '\'' || r == '"' }

// read returns the next token, and false at the end of the input.
func (l *lexer) read() (string, bool, error) {
	var token []rune
	quoted := false
	escaped := ' '
loop:
	for {
		ch, have := l.next()
		switch l.state {
		case 0:
			break loop
		case ' ':
			switch {
			case !have:
				l.state = 0
				break loop
			case isShellSpace(ch):
				if len(token) > 0 || quoted {
					break loop
				}
			case ch == '\\':
				escaped, l.state = 'a', ch
			case isPunct(ch):
				token, l.state = []rune{ch}, 'c'
			case isQuote(ch):
				l.state = ch
			default:
				token, l.state = []rune{ch}, 'a'
			}
		case '\'', '"':
			quoted = true
			switch {
			case !have:
				return "", false, errors.New("No closing quotation")
			case ch == l.state:
				l.state = 'a'
			case ch == '\\' && l.state == '"':
				escaped, l.state = l.state, ch
			default:
				token = append(token, ch)
			}
		case '\\':
			if !have {
				return "", false, errors.New("No escaped character")
			}
			if isQuote(escaped) && ch != l.state && ch != escaped {
				token = append(token, l.state)
			}
			token = append(token, ch)
			l.state = escaped
		default: // 'a' or 'c'
			switch {
			case !have:
				l.state = 0
				break loop
			case isShellSpace(ch):
				l.state = ' '
				if len(token) > 0 || quoted {
					break loop
				}
			case l.state == 'c':
				if isPunct(ch) {
					token = append(token, ch)
				} else {
					l.pushback = append(l.pushback, ch)
					l.state = ' '
					break loop
				}
			case isQuote(ch):
				l.state = ch
			case ch == '\\':
				escaped, l.state = 'a', ch
			case isPunct(ch):
				l.pushback = append(l.pushback, ch)
				l.state = ' '
				break loop
			default:
				token = append(token, ch)
			}
		}
	}
	if !quoted && len(token) == 0 {
		return "", false, nil
	}
	return string(token), true, nil
}
