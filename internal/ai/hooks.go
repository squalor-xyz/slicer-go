package ai

import (
	"slices"
	"strconv"
	"strings"

	"github.com/squalor-xyz/slicer-go/internal/jsonio"
)

// HookMerge is the result of merging the hooks snippet into a settings file.
type HookMerge struct {
	// Settings is the merged settings. When Conflicts is not empty and the
	// merge was not forced, it holds the groups as they were.
	Settings jsonio.Object
	// Changed reports whether Settings differs from the settings given.
	Changed bool
	// Conflicts lists the events that hold a slicer hook group other than the
	// snippet's, in the snippet's event order.
	Conflicts []string
}

// HookError says that an event's groups in the settings are not a list.
type HookError struct{ Event string }

func (e *HookError) Error() string { return "hooks." + e.Event + " must be a list" }

// MergeHooks puts the hooks snippet into existing, as Python's `ai hooks
// --install` does, and leaves existing as it was. An event's other groups stay,
// and the snippet's group goes last, unless a group already has the snippet's
// handlers. A group that holds a slicer handler but is not the snippet's
// handler list conflicts: without force the groups stay as they were; with it
// each conflicting group loses only its slicer handlers, and the snippet's
// group takes the first one's place.
func MergeHooks(existing jsonio.Object, force bool) (HookMerge, *HookError) {
	settings := cloneObject(existing)
	hooksValue := lookup(settings, "hooks")
	hooks, _ := hooksValue.(jsonio.Object)
	if hooksValue == nil {
		hooks = jsonio.Object{}
	}
	snippet := lookup(HooksSettings(), "hooks").(jsonio.Object)
	var conflicts []string
	for _, event := range snippet {
		wanted := event.Value.(jsonio.Array)[0].(jsonio.Object)
		var groups jsonio.Array
		switch value := lookup(hooks, event.Key).(type) {
		case nil:
			groups = jsonio.Array{}
		case jsonio.Array:
			groups = value
		default:
			return HookMerge{}, &HookError{Event: event.Key}
		}
		groups, conflict := mergeGroup(groups, wanted, force)
		if conflict {
			conflicts = append(conflicts, event.Key)
		}
		hooks = setMember(hooks, event.Key, groups)
	}
	settings = setMember(settings, "hooks", hooks)
	if len(conflicts) > 0 && !force {
		return HookMerge{Settings: existing, Conflicts: conflicts}, nil
	}
	return HookMerge{Settings: settings, Changed: !equal(settings, existing), Conflicts: conflicts}, nil
}

// slicerHandler reports whether a hook handler runs one of slicer's two
// commands.
func slicerHandler(handler jsonio.Value) bool {
	o, ok := handler.(jsonio.Object)
	if !ok {
		return false
	}
	command, ok := lookup(o, "command").(jsonio.String)
	return ok && (strings.Contains(string(command), "slicer ai getting-started") ||
		strings.Contains(string(command), "slicer ai guard"))
}

// handlersOf is a group's hooks, or an empty list for anything that is not a
// group with them.
func handlersOf(group jsonio.Value) jsonio.Value {
	if o, ok := group.(jsonio.Object); ok {
		if h := lookup(o, "hooks"); h != nil {
			return h
		}
	}
	return jsonio.Array{}
}

// mergeGroup puts the snippet's group wanted into one event's groups and says
// whether a conflicting slicer group was there (Python _merge_hook_groups).
func mergeGroup(groups jsonio.Array, wanted jsonio.Object, force bool) (jsonio.Array, bool) {
	wantedHandlers := lookup(wanted, "hooks")
	exact := false
	var conflicting []int
	for i, group := range groups {
		handlers := handlersOf(group)
		if equal(handlers, wantedHandlers) {
			exact = true
			continue
		}
		if list, ok := handlers.(jsonio.Array); ok && slices.ContainsFunc(list, slicerHandler) {
			conflicting = append(conflicting, i)
		}
	}
	if len(conflicting) == 0 {
		if !exact {
			groups = append(groups, cloneValue(wanted))
		}
		return groups, false
	}
	if !force {
		return groups, true
	}
	merged := jsonio.Array{}
	for i, group := range groups {
		if slices.Contains(conflicting, i) {
			var kept jsonio.Array
			for _, h := range handlersOf(group).(jsonio.Array) {
				if !slicerHandler(h) {
					kept = append(kept, h)
				}
			}
			if len(kept) > 0 {
				merged = append(merged, setMember(group.(jsonio.Object), "hooks", kept))
			}
		} else {
			merged = append(merged, group)
		}
		if i == conflicting[0] && !exact {
			merged = append(merged, cloneValue(wanted))
		}
	}
	return merged, true
}

// setMember gives key the value v: an existing key keeps its position, a new
// one goes last. It returns a new object.
func setMember(o jsonio.Object, key string, v jsonio.Value) jsonio.Object {
	out := slices.Clone(o)
	for i := range out {
		if out[i].Key == key {
			out[i].Value = v
			return out
		}
	}
	return append(out, jsonio.Member{Key: key, Value: v})
}

func cloneObject(o jsonio.Object) jsonio.Object { return cloneValue(o).(jsonio.Object) }

func cloneValue(v jsonio.Value) jsonio.Value {
	switch v := v.(type) {
	case jsonio.Object:
		out := make(jsonio.Object, len(v))
		for i, m := range v {
			out[i] = jsonio.Member{Key: m.Key, Value: cloneValue(m.Value)}
		}
		return out
	case jsonio.Array:
		out := make(jsonio.Array, len(v))
		for i, e := range v {
			out[i] = cloneValue(e)
		}
		return out
	}
	return v
}

// equal is Python's == on two JSON values: objects are equal whatever their
// key order, lists by position, and numbers by value.
func equal(a, b jsonio.Value) bool {
	switch a := a.(type) {
	case jsonio.Object:
		b, ok := b.(jsonio.Object)
		if !ok || len(a) != len(b) {
			return false
		}
		for _, m := range a {
			other := lookup(b, m.Key)
			if other == nil || !equal(m.Value, other) {
				return false
			}
		}
		return true
	case jsonio.Array:
		b, ok := b.(jsonio.Array)
		if !ok || len(a) != len(b) {
			return false
		}
		for i := range a {
			if !equal(a[i], b[i]) {
				return false
			}
		}
		return true
	case jsonio.Int, jsonio.Float, jsonio.Number:
		x, ok1 := numberValue(a)
		y, ok2 := numberValue(b)
		return ok1 && ok2 && x == y
	}
	return a == b
}

// numberValue is a JSON number as a float; Python compares an int and a float
// by value.
func numberValue(v jsonio.Value) (float64, bool) {
	switch v := v.(type) {
	case jsonio.Int:
		return float64(v), true
	case jsonio.Float:
		return float64(v), true
	case jsonio.Number:
		f, err := strconv.ParseFloat(string(v), 64)
		return f, err == nil
	}
	return 0, false
}
