package ai

import (
	"os"
	"path/filepath"
	"strings"

	"github.com/squalor-xyz/slicer-go/internal/jsonio"
	"github.com/squalor-xyz/slicer-go/internal/pytext"
)

// GuardReason is what the guard tells the agent when it denies a tool call.
func GuardReason() string { return text("GUARD_REASON") }

// HooksSettings is the project-local Claude Code hooks snippet, in its printed
// key order. It is a new value on each call.
func HooksSettings() jsonio.Object {
	group := func(matcher, command string, timeout int) jsonio.Value {
		return jsonio.Array{jsonio.Object{
			{Key: "matcher", Value: jsonio.String(matcher)},
			{Key: "hooks", Value: jsonio.Array{jsonio.Object{
				{Key: "type", Value: jsonio.String("command")},
				{Key: "command", Value: jsonio.String(command)},
				{Key: "timeout", Value: jsonio.Int(timeout)},
			}}},
		}}
	}
	return jsonio.Object{{Key: "hooks", Value: jsonio.Object{
		{Key: "SessionStart", Value: group("startup|clear|compact", text("HOOK_SESSION_START"), 30)},
		{Key: "PreToolUse", Value: group("Read|Grep|Edit|Write", text("HOOK_GUARD"), 10)},
	}}}
}

// expandBraces expands `{a,b}` alternatives, nested ones included (Python
// ai._expand_braces). It reports false when there are more than limit
// alternatives or a `{` is never closed.
func expandBraces(pattern string, limit int) ([]string, bool) {
	type frame struct{ before, alternatives []string }
	var stack []frame
	current := []string{""}
	for _, char := range pattern {
		switch {
		case char == '{':
			stack = append(stack, frame{before: current})
			current = []string{""}
		case (char == ',' || char == '}') && len(stack) > 0:
			top := &stack[len(stack)-1]
			top.alternatives = append(top.alternatives, current...)
			if char == ',' {
				current = []string{""}
				break
			}
			before, alternatives := top.before, top.alternatives
			stack = stack[:len(stack)-1]
			current = nil
			for _, head := range before {
				for _, tail := range alternatives {
					current = append(current, head+tail)
				}
			}
		default:
			next := make([]string, len(current))
			for i, t := range current {
				next[i] = t + string(char)
			}
			current = next
		}
		if len(current) > limit {
			return nil, false
		}
	}
	if len(stack) > 0 {
		return nil, false
	}
	return current, true
}

// globCouldMatchJSON says whether a Grep glob could match a `.json` file,
// leaning toward yes (Python ai._glob_could_match_json). Each brace
// alternative is cut to the text after its last wildcard character; that tail
// must end with `.json` or be a suffix of it. It never lists files.
func globCouldMatchJSON(pattern string) bool {
	alternatives, ok := expandBraces(pattern, 64)
	if !ok {
		return true
	}
	for _, alternative := range alternatives {
		tail := alternative
		if i := strings.LastIndexAny(alternative, "*?[]"); i >= 0 {
			tail = alternative[i+1:]
		}
		if strings.HasSuffix(tail, ".json") || strings.HasSuffix(".json", tail) {
			return true
		}
	}
	return false
}

// realpath resolves symlinks in an absolute path the way Python's
// Path.resolve() does without strict mode: each existing component is
// resolved, `..` follows the resolved parent, and a component that does not
// exist is kept. It reports false after too many links.
func realpath(path string) (string, bool) {
	volume := filepath.VolumeName(path)
	sep := string(filepath.Separator)
	resolved := volume + sep
	queue := splitPath(path[len(volume):])
	links := 0
	for len(queue) > 0 {
		part := queue[0]
		queue = queue[1:]
		switch part {
		case ".":
			continue
		case "..":
			resolved = filepath.Dir(resolved)
			continue
		}
		next := filepath.Join(resolved, part)
		info, err := os.Lstat(next)
		if err != nil || info.Mode()&os.ModeSymlink == 0 {
			resolved = next
			continue
		}
		links++
		if links > 255 {
			return "", false
		}
		target, err := os.Readlink(next)
		if err != nil {
			resolved = next
			continue
		}
		if filepath.IsAbs(target) {
			volume = filepath.VolumeName(target)
			resolved = volume + sep
			target = target[len(volume):]
		}
		queue = append(splitPath(target), queue...)
	}
	return resolved, true
}

func splitPath(path string) []string {
	var out []string
	for _, part := range strings.FieldsFunc(path, func(r rune) bool { return r == '/' || r == filepath.Separator }) {
		out = append(out, part)
	}
	return out
}

func isFile(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.Mode().IsRegular()
}

// pathSuffix is Python's PurePath.suffix of a file name.
func pathSuffix(name string) string {
	i := strings.LastIndex(name, ".")
	if i <= 0 || i == len(name)-1 {
		return ""
	}
	return name[i:]
}

// GuardDecision judges a PreToolUse payload from a session started in root
// (Python ai.guard_decision). It returns GuardReason to deny the call and ""
// to allow it. The target's nearest project is found by whether
// .slicer/config.json is a file, never by reading state. A call is denied when
// it targets the project's tracking JSON, the history, generated render
// output, or a Grep of the .slicer directory or its slices that could reach
// them.
func GuardDecision(payload jsonio.Object, root string) string {
	tool, _ := lookup(payload, "tool_name").(jsonio.String)
	inputs, ok := lookup(payload, "tool_input").(jsonio.Object)
	if !ok || (tool != "Read" && tool != "Grep" && tool != "Edit" && tool != "Write") {
		return ""
	}
	key := "file_path"
	if tool == "Grep" {
		key = "path"
	}
	value, _ := lookup(inputs, key).(jsonio.String)
	if value == "" {
		return ""
	}
	joined := string(value)
	if !filepath.IsAbs(joined) {
		base := root
		if !filepath.IsAbs(base) {
			wd, err := os.Getwd()
			if err != nil {
				return ""
			}
			base = filepath.Join(wd, base)
		}
		joined = base + string(filepath.Separator) + joined
	}
	target, ok := realpath(joined)
	if !ok {
		return ""
	}
	relative := ""
	for project := target; ; project = filepath.Dir(project) {
		if isFile(filepath.Join(project, ".slicer", "config.json")) {
			rel, err := filepath.Rel(project, target)
			if err != nil {
				return ""
			}
			relative = rel
			break
		}
		if project == filepath.Dir(project) {
			return ""
		}
	}
	var parts []string
	if relative != "." {
		for _, part := range splitPath(relative) {
			parts = append(parts, pytext.Casefold(part))
		}
	}
	if len(parts) == 0 || parts[0] != ".slicer" {
		return ""
	}
	last := filepath.Base(relative)
	if pytext.Casefold(pathSuffix(last)) == ".json" || (len(parts) > 1 && parts[1] == "render") ||
		(len(parts) == 2 && parts[1] == "log.jsonl") {
		return GuardReason()
	}
	if tool == "Grep" {
		if len(parts) == 1 || parts[1] == "slices" || parts[1] == "items" {
			return GuardReason()
		}
		if glob, ok := lookup(inputs, "glob").(jsonio.String); ok && globCouldMatchJSON(pytext.Casefold(string(glob))) {
			return GuardReason()
		}
	}
	return ""
}

// lookup returns the value of key in o, or nil.
func lookup(o jsonio.Object, key string) jsonio.Value {
	for _, m := range o {
		if m.Key == key {
			return m.Value
		}
	}
	return nil
}
