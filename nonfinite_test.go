package pyjson

import (
	"encoding/json"

	"math"

	"testing"
)

// The non-finite literals and the placeholder form that carries them: what stays text when a document
// spells a marker by hand, and what becomes a float when it writes the literal itself. Each block
// names the interpreter its expectation was read off.

// DecodeValue/DecodeOne are the json.loads of one document: standalone literals
// are floats, a quoted spelling of the sentinel stays text.
func TestDecodeNonFiniteShapes(t *testing.T) {
	for _, tc := range []struct {
		text  string
		check func(float64) bool
	}{
		{"NaN", math.IsNaN},
		{"Infinity", func(v float64) bool { return math.IsInf(v, 1) }},
		{"-Infinity", func(v float64) bool { return math.IsInf(v, -1) }},
	} {
		value, err := DecodeValue(tc.text)
		if err != nil {
			t.Fatalf("DecodeValue(%q): %v", tc.text, err)
		}
		number, ok := value.(float64)
		if !ok || !tc.check(number) {
			t.Fatalf("%q must decode to a float, got %#v", tc.text, value)
		}
	}

	list, err := DecodeValue(`[0,-Infinity]`)
	if err != nil {
		t.Fatalf("DecodeValue array: %v", err)
	}
	items, ok := list.([]any)
	if !ok || len(items) != 2 {
		t.Fatalf("[0,-Infinity] became %#v", list)
	}
	if head, isNumber := items[0].(json.Number); !isNumber || head.String() != "0" {
		t.Fatalf("array head changed: %#v", items[0])
	}
	if tail, isFloat := items[1].(float64); !isFloat || !math.IsInf(tail, -1) {
		t.Fatalf("array element after a comma lost: %#v", items[1])
	}

	// A minus that does not start a value is not a token; the document fails.
	if _, err := DecodeOne(`1-Infinity`); err == nil {
		t.Fatal("1-Infinity must not decode")
	}

	// Quoted text spelling an internal sentinel stays a string: nothing was
	// substituted, so no quoted content may be reinterpreted.
	const quotedSentinel = "\"\\u0000gb:nan\\u0000\""
	kept, err := DecodeValue(quotedSentinel)
	if err != nil {
		t.Fatalf("DecodeValue quoted sentinel: %v", err)
	}
	if text, ok := kept.(string); !ok || text != "\x00gb:nan\x00" {
		t.Fatalf("quoted sentinel text changed: %#v", kept)
	}

	mixed, err := DecodeValue(`{"real":NaN,"text":` + quotedSentinel + `}`)
	if err != nil {
		t.Fatalf("mixed document: %v", err)
	}
	object, ok := mixed.(map[string]any)
	if !ok {
		t.Fatalf("mixed became %#v", mixed)
	}
	if _, isFloat := object["real"].(float64); !isFloat {
		t.Fatalf("a bare literal in a mixed document: %#v", object["real"])
	}
	if quoted, isText := object["text"].(string); !isText || quoted != "\x00gb:nan\x00" {
		t.Fatalf("the quoted sentinel must stay text: %#v", object["text"])
	}
}

// A document may hold a string that spells a placeholder of this decoder. The
// scan picks a NUL run no string of the file uses, so the text keeps its type:
// CPython has no such marker and never turns it into a float. Measured with
// json.loads on 3.12, which hands back ['\x00gb:nf:0\x00', nan].
func TestPlaceholderSpelledByHandStaysText(t *testing.T) {
	cases := []struct {
		name string
		text string
	}{
		{"index form", `["\u0000gb:nf:0\u0000",NaN]`},
		{"longer run", `["\u0000\u0000gb:nf:1\u0000",NaN,Infinity]`},
		{"old spelling", `["\u0000gb:nan\u0000",-Infinity]`},
	}
	for _, tc := range cases {
		value, err := DecodeOne(tc.text)
		if err != nil {
			t.Fatalf("%s: %v", tc.name, err)
		}
		list, ok := value.([]any)
		if !ok || len(list) == 0 {
			t.Fatalf("%s: unexpected shape %#v", tc.name, value)
		}
		text, isString := list[0].(string)
		if !isString || text[0] != 0 {
			t.Errorf("%s: the quoted text became %#v", tc.name, list[0])
		}
		last, isFloat := list[len(list)-1].(float64)
		if !isFloat || !math.IsNaN(last) && last != math.Inf(1) && last != math.Inf(-1) {
			t.Errorf("%s: the bare literal became %#v", tc.name, list[len(list)-1])
		}
	}
	// And a real non-finite value still resolves in every position.
	value, err := DecodeOne(`{"a":[NaN],"b":{"c":Infinity}}`)
	if err != nil {
		t.Fatal(err)
	}
	if number, ok := value.(map[string]any)["a"].([]any)[0].(float64); !ok || !math.IsNaN(number) {
		t.Errorf("nested NaN lost: %#v", value)
	}
}

// An escaped "g" or "0" makes "\u0067b:nf:..."/"\u0030" read back as the
// placeholder shape, so the salt scan must judge tokens by their decoded value
// rather than by literal bytes. CPython keeps the quoted text unchanged and
// the bare NaN after it must not swallow the string: measured with json.loads
// on 3.12, which returns ['\x00gb:nf:0\x00', nan], first item still a str.
func TestEscapedMarkerSpellingStaysText(t *testing.T) {
	// The six text characters of a \u escape for NUL, built here without one
	// appearing in this source file: JSON documents may spell placeholders
	// partly with escapes, and this scan must judge such tokens by value.
	zero := `\` + "u0000"
	cases := []struct {
		name string
		text string
		want string // what the first element must stay
	}{
		{"escaped g", `["` + zero + `\u0067b:nf:0` + zero + `",NaN]`, "\x00gb:nf:0\x00"},
		{"escaped digit", `["` + zero + `gb:nf:\u0030` + zero + `",NaN,-Infinity]`, "\x00gb:nf:0\x00"},
		{"literal spelling still seen", `["` + zero + `gb:nf:0` + zero + `",NaN]`, "\x00gb:nf:0\x00"},
	}
	for _, tc := range cases {
		value, err := DecodeOne(tc.text)
		if err != nil {
			t.Fatalf("%s: %v", tc.name, err)
		}
		list, ok := value.([]any)
		if !ok || len(list) < 2 {
			t.Fatalf("%s: unexpected shape %#v", tc.name, value)
		}
		if got, isString := list[0].(string); !isString || got != tc.want {
			t.Errorf("%s: the quoted text became %#v, want %q", tc.name, list[0], tc.want)
		}
		last, isFloat := list[len(list)-1].(float64)
		if !isFloat || !math.IsNaN(last) && last != math.Inf(-1) {
			t.Errorf("%s: the bare literal became %#v", tc.name, list[len(list)-1])
		}
	}
}
