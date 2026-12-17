package pyjson

import (
	"encoding/json"
	"testing"
)

// What repr() and str() answer for the shapes a caller's message can name, and for the values web.py
// puts through str() (:837-838 of its journal guard). Every expected spelling here is the exact octets
// the application's own interpreter answered: evidence/gb_probe_unit17b.txt carries those
// answers twice, once as escaped text and once as UTF-8 hexadecimal, so a console codec cannot stand
// between this file and the measurement. The rows for characters newer than that interpreter's Unicode
// come from evidence/gb_probe_unit17c_printable.txt, measured the same way. Nothing below is
// a spelling reasoned out. Which message a caller puts these words into is the caller's own business;
// what matters here is that the words are the ones CPython writes.

func TestReprOfTextEscapesWhatCPythonEscapes(t *testing.T) {
	cases := []struct {
		name string
		text string
		want string
	}{
		{name: "ordinary text", text: "abc", want: `'abc'`},
		{name: "an empty text", text: "", want: `''`},
		{
			// Measured 'a\x0bb': a control inside a text is escaped where it stands.
			name: "a control between two characters", text: "a\x0bb", want: `'a\x0bb'`,
		},
		{name: "a tab, a newline and a return have names", text: "\t\n\r", want: `'\t\n\r'`},
		{name: "the delete character", text: "\x7f", want: `'\x7f'`},
		// A NUL is named with its escape too (measured 27 5c 78 30 30 27).
		{name: "a NUL", text: "\u0000", want: `'\x00'`},
		{name: "a text around a spelled NUL", text: "a\u0000b", want: `'a\x00b'`},
		// Both of these are below U+0100, so CPython spells them \xNN rather than \uXXXX.
		{name: "a non-breaking space", text: "\u00a0", want: `'\xa0'`},
		{name: "next line", text: "\u0085", want: `'\x85'`},
		// The surrogate block is what round two's finding was about: the three octets this port keeps
		// for one unpaired surrogate must be named as that character, not as three replacements.
		{name: "a lone high surrogate", text: "\xed\xa0\x80", want: `'\ud800'`},
		{name: "a lone low surrogate", text: "\xed\xb0\x80", want: `'\udc00'`},
		{name: "the last of the block", text: "\xed\xbf\xbf", want: `'\udfff'`},
		{name: "a text around one surrogate", text: "a\xed\xa0\x80b", want: `'a\ud800b'`},
		{
			// The reader keeps both escapes as two characters (requestjson_test.go holds that), and
			// repr names each one separately: measured 27 \ud800 \udc00 27.
			name: "both halves, uncombined", text: "\xed\xa0\x80\xed\xb0\x80", want: `'\ud800\udc00'`,
		},

		// These are printable on either side of the comparison - the interpreter answered True for each,
		// and Go's tables answer True for these too - so repr writes them where they stand.
		{name: "an astral character", text: "\U0001f600", want: "'\U0001f600'"},
		{name: "a combining mark", text: "\u0300", want: "'" + "\u0300" + "'"},
		{name: "a halfwidth hangul filler", text: "\uffa0", want: "'" + "\uffa0" + "'"},
		// Not printable in either, so escaped at their own width.
		{name: "private use", text: "\ue000", want: `'\ue000'`},
		{name: "the last of the plane", text: "\uffff", want: `'\uffff'`},

		// The characters that differ only by the VERSION of the tables: unicode.IsPrint answers True for
		// every one of these (the pytext repository's pyprintable/goscan probe) while the application's
		// interpreter still counts them unassigned, and repr() of them is an escape there
		// (evidence/gb_probe_unit17c_printable.txt holds each spelling as octets). Repr asks
		// pytext.Printable, which subtracts them; a port asking IsPrint answered raw UTF-8 here.
		{name: "SHAKING FACE, assigned after the reference's Unicode", text: "\U0001fae8", want: `'\U0001fae8'`},
		{name: "that character between two ASCII ones", text: "a\U0001fae8b", want: `'a\U0001fae8b'`},
		{name: "SAUDI RIYAL SIGN, a point added in Unicode 17", text: "\u20c1", want: `'\u20c1'`},
		{name: "that currency sign inside text", text: "x\u20c1y", want: `'x\u20c1y'`},
		{name: "the first of CJK Extension J", text: "\U000323b0", want: `'\U000323b0'`},
		{name: "that character at the end of a text", text: "zz\U000323b0", want: `'zz\U000323b0'`},
		// The neighbours of those spans are old characters and keep their own answer: U+20C0 is printable
		// in both (measured literal, octets 27 e2 83 80 27), and U+20C2 is unassigned at both versions.
		{name: "the character just below an excluded one", text: "\u20c0", want: "'" + "\u20c0" + "'"},
		{name: "an unassigned point beside an excluded one", text: "\u20c2", want: `'\u20c2'`},
		// The quoting rule: double quotes only when the text holds an apostrophe and names no double
		// quote, and the chosen quote is always escaped. Three spellings measured as answered.
		{name: "a text holding an apostrophe", text: "it's", want: `"it's"`},
		{name: "a text holding a double quote", text: `say "hi"`, want: `'say "hi"'`},
		{name: "a text holding both", text: `both"'`, want: "'both\"\\''"},
		{name: "a backslash escapes itself", text: `a\b`, want: `'a\\b'`},
	}

	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			if got := Repr(testCase.text); got != testCase.want {
				t.Errorf("answered %q, expected %q - the spelling CPython's repr gives",
					got, testCase.want)
			}

			// str() of a text is that text: no quotes, no escapes (measured - str of a lone surrogate
			// equals the character itself).
			if got := Str(testCase.text); got != testCase.text {
				t.Errorf("str() answered %q, expected the text as it was given (%q)", got, testCase.text)
			}
		})
	}
}

// The container half of round two's finding: an item of a document reaches a client through these two
// functions, so each nested value has to keep its own spelling and every unpaired surrogate of it stay
// one character rather than becoming three replacement characters.
func TestReprOfDecodedContainersKeepsEachItemsSpelling(t *testing.T) {
	cases := []struct {
		name string
		text string
		want string
	}{
		{
			name: "two different unpaired surrogates as member names",
			text: `{"\ud800": 1, "\ud801": 2}`,
			want: `{'\ud800': 1, '\ud801': 2}`,
		},
		{
			// Measured {'k': ['a\ud800b'], 'n': {'z': 1.5, 'm': nan}}: the surrogate stays escaped at
			// every depth, and NaN is named the way repr names a float rather than the way json does.
			// The two members of the inner object come out sorted here - see TestReprOfAMappedObjectSorts-
			// ItsMembers for why that is all this function can answer from a decoded value.
			name: "a surrogate inside a list inside an object",
			text: `{"k": ["a\ud800b"], "n": {"z": 1.5, "m": NaN}}`,
			want: `{'k': ['a\ud800b'], 'n': {'m': nan, 'z': 1.5}}`,
		},
		{
			name: "a list of two surrogates",
			text: `["\ud800", "\ud801"]`,
			want: `['\ud800', '\ud801']`,
		},
		{
			// A repeated member name keeps the later value under the first position (measured), which is
			// what this port's second reading of a document applies too.
			name: "a repeated name holds only the later value",
			text: `{"a": "\ud800", "a": "x"}`,
			want: `{'a': 'x'}`,
		},
		{
			// Numbers keep the str() spelling round one measured, at any depth: 1e2 is named 100.0, a -0
			// is named 0, an overflowing literal is inf, and a big integer keeps every digit.
			name: "numbers inside a list",
			text: `[1e2, -0, 1e400, 12345678901234567890]`,
			want: `[100.0, 0, inf, 12345678901234567890]`,
		},
		{name: "the empty containers", text: `[{}, []]`, want: `[{}, []]`},
		{name: "null and the two booleans", text: `[null, true, false]`, want: `[None, True, False]`},
	}

	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			value, refused := DecodeOneKeepingLoneSurrogates(testCase.text)
			if refused != nil {
				t.Fatalf("the reader refused a document CPython takes: %v", refused)
			}

			if got := Str(value); got != testCase.want {
				t.Errorf("str() answered %q, expected %q", got, testCase.want)
			}

			if got := Repr(value); got != testCase.want {
				t.Errorf("repr() answered %q, expected %q", got, testCase.want)
			}
		})
	}
}

// str() and repr() of a decoded value are the same answer for everything but a text: only there does
// str() drop the quotes. That is what web.py:837-838 relies on, so both halves are pinned together.
func TestStrOfANonTextIsItsRepr(t *testing.T) {
	for _, spelling := range []string{
		`{"a": 1}`, `[1, "b"]`, `null`, `true`, `NaN`, `1e400`, `-0`, `{"a": {"b": ["\ud800"]}}`,
	} {
		value, refused := DecodeOneKeepingLoneSurrogates(spelling)
		if refused != nil {
			t.Fatalf("the reader refused %s: %v", spelling, refused)
		}

		if Str(value) != Repr(value) {
			t.Errorf("%s: str() answered %q where repr() answered %q", spelling, Str(value), Repr(value))
		}
	}

	text, refused := DecodeOneKeepingLoneSurrogates(`"a\ud800b"`)
	if refused != nil {
		t.Fatalf("the reader refused a text CPython takes: %v", refused)
	}

	if Str(text) != "a\xed\xa0\x80b" {
		t.Errorf("str() of a text answered %q, expected the three characters it holds", Str(text))
	}

	if Repr(text) != `'a\ud800b'` {
		t.Errorf("repr() of a text answered %q, expected the quoted and escaped spelling", Repr(text))
	}
}

// The one order this package cannot answer from a decoded value: a map[string]any was decoded into a Go
// map, so its members are spelled sorted while the interpreter names them in the order its text wrote
// (measured twice: {"b": 1, "a": 2} answers {'b': 1, 'a': 2}). That is documented at Repr, and it is
// pinned here rather than hidden. A reading that still holds the text spells from it instead -
// internal/webtask's strOfReadValue does exactly that for the two journal names of the shared guard.
func TestReprOfAMappedObjectSortsItsMembers(t *testing.T) {
	object := map[string]any{"b": json.Number("1"), "a": json.Number("2")}

	if got := Repr(object); got != "{'a': 2, 'b': 1}" {
		t.Fatalf("answered %q, expected the sorted spelling this function documents", got)
	}

	decoded, refused := DecodeOneKeepingLoneSurrogates(`{"b": 1, "a": 2}`)
	if refused != nil {
		t.Fatalf("the reader refused an object CPython takes: %v", refused)
	}

	if got := Str(decoded); got != "{'a': 2, 'b': 1}" {
		t.Errorf("str() of a decoded object answered %q while the interpreter answers {'b': 1, 'a': 2}"+
			" - the order lives only in its text, which is why a reading that needs it walks that text",
			got)
	}
}
