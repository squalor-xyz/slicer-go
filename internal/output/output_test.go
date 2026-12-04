package output

import (
	"reflect"
	"testing"

	errors "github.com/squalor-xyz/slicer-go/internal/errors"
	j "github.com/squalor-xyz/slicer-go/internal/jsonio"
)

func TestError_JSONEnvelope_MatchesPython(t *testing.T) {
	for _, command := range []*string{nil, stringPtr("show")} {
		e := &errors.SlicerError{Code: "no_such_item", Message: "missing 雪\nitem", Command: command, File: "input.json", Line: 7}
		wantCommand := "null"
		if command != nil {
			wantCommand = `"show"`
		}
		want := "{\n  \"error\": {\n    \"code\": \"no_such_item\",\n    \"message\": \"missing 雪\\nitem\",\n    \"command\": " + wantCommand + "\n  }\n}\n"
		got, err := ErrorJSON(e)
		if err != nil || string(got) != want {
			t.Fatalf("ErrorJSON = %q, %v; want %q", got, err, want)
		}
	}
}
func stringPtr(s string) *string { return &s }

func TestLean_DropsEmptyFields(t *testing.T) {
	for _, tc := range []struct {
		name  string
		input j.Value
		want  string
	}{
		{"empty string", j.Object{{Key: "x", Value: j.String("")}}, "{}\n"},
		{"empty array", j.Object{{Key: "x", Value: j.Array{}}}, "{}\n"},
		{"empty object", j.Object{{Key: "x", Value: j.Object{}}}, "{}\n"},
		{"null", j.Object{{Key: "x", Value: j.Null{}}}, "{}\n"},
		{"trees literal", j.Object{{Key: "trees_literal", Value: j.Bool(false)}}, "{}\n"},
		{"short title", j.Object{{Key: "title", Value: j.String("T")}, {Key: "short_title", Value: j.String("T")}}, "{\"title\":\"T\"}\n"},
		{"attempts int", j.Object{{Key: "attempts", Value: j.Int(0)}}, "{}\n"},
		{"attempts float", j.Object{{Key: "attempts", Value: j.Float(0)}}, "{}\n"},
		{"attempts number", j.Object{{Key: "attempts", Value: j.Number("0.0")}}, "{}\n"},
		{"attempts false", j.Object{{Key: "attempts", Value: j.Bool(false)}}, "{}\n"},
		{"item path", j.Object{{Key: "id", Value: j.String("S01")}, {Key: "title", Value: j.String("T")}, {Key: "path", Value: j.String("x")}}, "{\"id\":\"S01\",\"title\":\"T\"}\n"},
		{"recursive object", j.Object{{Key: "x", Value: j.Object{{Key: "empty", Value: j.String("")}}}}, "{}\n"},
		{"recursive array", j.Array{j.Object{{Key: "x", Value: j.String("")}}, j.Null{}, j.String("")}, "[{},null,\"\"]\n"},
		{"scalar", j.String("雪"), "\"雪\"\n"},
		{"preserved values", j.Object{{Key: "item", Value: j.Null{}}, {Key: "has_slice", Value: j.Bool(false)}, {Key: "score", Value: j.Int(0)}, {Key: "path", Value: j.String("x")}, {Key: "attempts", Value: j.Int(1)}, {Key: "short_title", Value: j.String("different")}, {Key: "trees_literal", Value: j.Bool(true)}}, "{\"item\":null,\"has_slice\":false,\"score\":0,\"path\":\"x\",\"attempts\":1,\"short_title\":\"different\",\"trees_literal\":true}\n"},
		{"note pack", j.Object{{Key: "note_pack", Value: j.Object{{Key: "empty", Value: j.Array{}}}}}, "{\"note_pack\":{\"empty\":[]}}\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := JSON(tc.input, true)
			if err != nil || string(got) != tc.want {
				t.Fatalf("JSON lean = %q, %v; want %q", got, err, tc.want)
			}
		})
	}
}

func TestOutput_FormattingAndPreservation(t *testing.T) {
	input := j.Object{{Key: "drop", Value: j.String("")}, {Key: "keep", Value: j.Array{}}, {Key: "fixed", Value: j.Object{{Key: "empty", Value: j.Array{}}}}, {Key: "n", Value: j.Int(2)}}
	before := j.Object{{Key: "drop", Value: j.String("")}, {Key: "keep", Value: j.Array{}}, {Key: "fixed", Value: j.Object{{Key: "empty", Value: j.Array{}}}}, {Key: "n", Value: j.Int(2)}}
	got, err := Emit(input, "human", Options{JSON: true, Lean: true, KeepEmpty: []string{"keep"}, KeepFields: []string{"fixed"}})
	if err != nil || string(got) != "{\"keep\":[],\"fixed\":{\"empty\":[]},\"n\":2}\n" {
		t.Fatalf("Emit preserved = %q, %v", got, err)
	}
	if !reflect.DeepEqual(input, before) {
		t.Fatalf("Emit mutated input: %v", input)
	}
	got, err = Emit(j.Object{{Key: "x", Value: j.Int(1)}}, "human", Options{JSON: true})
	if err != nil || string(got) != "{\n  \"x\": 1\n}\n" {
		t.Fatalf("Emit pretty = %q, %v", got, err)
	}
	got, err = Emit(nil, "human", Options{Lean: true})
	if err != nil || string(got) != "human\n" {
		t.Fatalf("Emit text = %q, %v", got, err)
	}
	got, err = Emit(nil, "", Options{})
	if err != nil || len(got) != 0 {
		t.Fatalf("Emit empty text = %q, %v", got, err)
	}
}

func TestOutput_EncodingErrors(t *testing.T) {
	for _, lean := range []bool{false, true} {
		if got, err := JSON(j.String("\xff"), lean); err == nil {
			t.Fatalf("JSON invalid UTF-8 = %q without error", got)
		}
	}
}
