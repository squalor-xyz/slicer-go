// Package output formats command results using jsonio ordered values.
// Lean shaping affects emitted payloads only, never canonical state.
package output

import (
	"reflect"

	errors "github.com/squalor-xyz/slicer-go/internal/errors"
	"github.com/squalor-xyz/slicer-go/internal/jsonio"
)

// ErrorJSON returns the Python error envelope, always indented, including a
// null command before parsing. Optional source context stays outside it.
func ErrorJSON(e *errors.SlicerError) ([]byte, error) {
	var command jsonio.Value = jsonio.Null{}
	if e.Command != nil {
		command = jsonio.String(*e.Command)
	}
	return jsonio.Encode(jsonio.Object{{Key: "error", Value: jsonio.Object{
		{Key: "code", Value: jsonio.String(e.Code)},
		{Key: "message", Value: jsonio.String(e.Message)},
		{Key: "command", Value: command},
	}}})
}

// JSON shapes and encodes a payload. Lean output uses compact separators;
// ordinary output uses two-space indentation. Both end with one newline.
func JSON(value jsonio.Value, lean bool) ([]byte, error) {
	if lean {
		return jsonio.EncodeCompact(Lean(value))
	}
	return jsonio.Encode(value)
}

// Options controls Emit. Lean applies only with JSON. KeepEmpty retains
// selected top-level fields after shaping; KeepFields retains their complete,
// unfiltered values, matching fixed machine contracts.
type Options struct {
	JSON       bool
	Lean       bool
	KeepEmpty  []string
	KeepFields []string
}

// Emit returns bytes for a command result. Human text receives the newline
// print would add; empty text emits nothing. It does not write to a stream.
func Emit(payload jsonio.Value, text string, options Options) ([]byte, error) {
	if !options.JSON {
		if text == "" {
			return nil, nil
		}
		return []byte(text + "\n"), nil
	}
	if options.Lean {
		return jsonio.EncodeCompact(Shape(payload, options))
	}
	return jsonio.Encode(Shape(payload, options))
}

// Shape is the value Emit encodes under JSON.
func Shape(payload jsonio.Value, options Options) jsonio.Value {
	shaped := payload
	if options.Lean {
		shaped = Lean(payload)
	}
	original, isObject := payload.(jsonio.Object)
	cleaned, shapedObject := shaped.(jsonio.Object)
	if isObject && shapedObject {
		result := make(jsonio.Object, 0, len(original))
		for _, member := range original {
			value, exists := lookup(cleaned, member.Key)
			if contains(options.KeepFields, member.Key) {
				value, exists = member.Value, true
			} else if options.Lean && contains(options.KeepEmpty, member.Key) && !exists {
				value, exists = member.Value, true
			}
			if exists {
				result = append(result, jsonio.Member{Key: member.Key, Value: value})
			}
		}
		shaped = result
	}
	return shaped
}

func contains(keys []string, key string) bool {
	for _, candidate := range keys {
		if candidate == key {
			return true
		}
	}
	return false
}
func lookup(object jsonio.Object, key string) (jsonio.Value, bool) {
	for _, member := range object {
		if member.Key == key {
			return member.Value, true
		}
	}
	return nil, false
}

// Lean returns a smaller copy using the Python model.lean rules. Array
// elements retain their positions, including empty values. note_pack is an
// opaque machine contract; item:null is a sentinel. Other nulls and empty
// object fields are dropped, along with redundant item metadata.
func Lean(value jsonio.Value) jsonio.Value {
	switch value := value.(type) {
	case jsonio.Array:
		result := make(jsonio.Array, len(value))
		for i, element := range value {
			result[i] = Lean(element)
		}
		return result
	case jsonio.Object:
		_, hasID := lookup(value, "id")
		title, hasTitle := lookup(value, "title")
		result := make(jsonio.Object, 0, len(value))
		for _, member := range value {
			key, v := member.Key, member.Value
			if key == "note_pack" {
				result = append(result, member)
				continue
			}
			if hasID && hasTitle && key == "path" {
				continue
			}
			if key == "trees_literal" && v == jsonio.Bool(false) {
				continue
			}
			if key == "short_title" && hasTitle && reflect.DeepEqual(v, title) {
				continue
			}
			if key == "attempts" && isZero(v) {
				continue
			}
			cleaned := Lean(v)
			if empty(cleaned) {
				continue
			}
			if _, null := cleaned.(jsonio.Null); null && key != "item" {
				continue
			}
			result = append(result, jsonio.Member{Key: key, Value: cleaned})
		}
		return result
	default:
		return value
	}
}

func empty(value jsonio.Value) bool {
	switch value := value.(type) {
	case jsonio.String:
		return value == ""
	case jsonio.Array:
		return len(value) == 0
	case jsonio.Object:
		return len(value) == 0
	}
	return false
}

func isZero(value jsonio.Value) bool {
	switch value := value.(type) {
	case jsonio.Int:
		return value == 0
	case jsonio.Float:
		return value == 0
	case jsonio.Bool:
		return !bool(value)
	case jsonio.Number:
		encoded, err := jsonio.EncodeCompact(value)
		return err == nil && (string(encoded) == "0\n" || string(encoded) == "0.0\n" || string(encoded) == "-0.0\n")
	}
	return false
}
